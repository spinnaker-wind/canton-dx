// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

const (
	MaxDARBytes           = 64 << 20
	MaxZipEntries         = 4096
	MaxDALFBytes          = 32 << 20
	MaxManifestBytes      = 1 << 20
	MaxTemplates          = 256
	MaxFieldsPerTemplate  = 128
	MaxChoicesPerTemplate = 128
	MaxInternedEntries    = 100000
	maxTypeDepth          = 8
	// MaxDottedNameSegments caps how many interned-string references one
	// interned dotted name may contain. Module, template, and interface
	// names are dotted identifiers, so 64 segments is far above any real
	// name.
	MaxDottedNameSegments = 64
	// MaxDottedNameBytes caps the expanded length of one interned dotted
	// name (segment bytes plus the '.' separators). Without it, one dotted
	// name can repeat one large interned string hundreds of thousands of
	// times and expand to gigabytes from a tiny archive.
	MaxDottedNameBytes = 1024
	// MaxExpandedNameBytes is the aggregate budget for expanded dotted-name
	// bytes across the whole package, so many names each just under
	// MaxDottedNameBytes cannot add up to a large allocation.
	MaxExpandedNameBytes = 4 << 20
	// MaxIdentifierBytes caps any single interned string used as a name
	// before it is matched against identPattern, which itself has no
	// length limit.
	MaxIdentifierBytes = 1024
	// MaxModules caps the number of modules decoded from one package.
	MaxModules = 4096
	// MaxInterfaces caps the number of interfaces kept from one package.
	// Each interface is rendered as "Module:Interface", so without a cap
	// many tiny entries that name one long module repeat that module name.
	MaxInterfaces = 1024
)

var (
	ErrInvalidDAR  = errors.New("darinit: invalid DAR archive")
	ErrNoTemplates = errors.New("darinit: no templates found in DAR main package")
	ErrExists      = errors.New("darinit: output file already exists")
	// ErrNoScaffoldableTemplate indicates every template in the DAR main
	// package has a field cdx init cannot fill with a starter value
	// (for example a record, enum, variant, or ContractId field).
	ErrNoScaffoldableTemplate = errors.New("darinit: no template can be scaffolded automatically")
	// ErrInvalidTemplate indicates that --template is empty, malformed,
	// unknown, or ambiguous. The caller writes no scenario file.
	ErrInvalidTemplate = errors.New("darinit: invalid template selection")
)

var (
	identPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_']*(\.[A-Za-z_][A-Za-z0-9_']*)*$`)
	pkgNamePattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
	// pkgVersionPattern allowlists the package version written into the
	// generated comment "# Package: name (version)". Anything else,
	// including newlines, is dropped so a crafted version cannot end the
	// comment and inject YAML lines or workflow commands.
	pkgVersionPattern = regexp.MustCompile("^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$")
)

type FieldKind string

const (
	KindParty     FieldKind = "Party"
	KindText      FieldKind = "Text"
	KindInt64     FieldKind = "Int64"
	KindBool      FieldKind = "Bool"
	KindNumeric   FieldKind = "Numeric"
	KindTimestamp FieldKind = "Timestamp"
	KindDate      FieldKind = "Date"
	KindUnit      FieldKind = "Unit"
	KindList      FieldKind = "List"
	KindOptional  FieldKind = "Optional"
	KindOther     FieldKind = "Other"
)

type Field struct {
	Name string
	Kind FieldKind
}

type Template struct {
	Module  string
	Name    string
	Fields  []Field
	Choices []string
}

func (t Template) QualifiedName() string {
	return t.Module + ":" + t.Name
}

func (t Template) CreateTemplateRef(pkgName string) string {
	return "#" + pkgName + ":" + t.Module + ":" + t.Name
}

func (t Template) HasComplexFields() bool {
	for _, f := range t.Fields {
		if f.Kind == KindOther {
			return true
		}
	}
	return false
}

type Summary struct {
	PackageName    string
	PackageVersion string
	MainDALF       string
	Templates      []Template
	Interfaces     []string
	// structured is the second-pass decode of full field types and data
	// type definitions, used to scaffold record, enum, variant, and
	// ContractId fields. It is nil when that decode failed.
	structured *structuredInfo
}

func InspectDAR(darPath string) (*Summary, error) {
	if strings.TrimSpace(darPath) == "" {
		return nil, fmt.Errorf("%w: empty DAR path", ErrInvalidDAR)
	}
	info, err := os.Lstat(darPath)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: DAR path %q must not be a symlink", ErrInvalidDAR, safeio.DisplayPath(darPath))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: DAR path %q must be a regular file", ErrInvalidDAR, safeio.DisplayPath(darPath))
	}
	if info.Size() <= 0 || info.Size() > MaxDARBytes {
		return nil, fmt.Errorf("%w: DAR size %d bytes outside allowed range (1..%d)", ErrInvalidDAR, info.Size(), MaxDARBytes)
	}
	data, err := os.ReadFile(darPath)
	if err != nil {
		return nil, err
	}
	return InspectDARBytes(data, filepath.Base(darPath))
}

func InspectDARBytes(data []byte, fallbackName string) (*Summary, error) {
	if len(data) == 0 || len(data) > MaxDARBytes {
		return nil, fmt.Errorf("%w: DAR size %d outside allowed range", ErrInvalidDAR, len(data))
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: not a valid ZIP archive: %v", ErrInvalidDAR, sanitize.String(err.Error()))
	}
	sum, err := inspectZipReader(zr, fallbackName)
	if err != nil {
		return nil, err
	}
	// Second pass: full field types and data type definitions. A failure
	// leaves sum.structured nil, which keeps the earlier behavior of
	// skipping templates with complex fields.
	attachStructured(sum, data)
	return sum, nil
}

func inspectZipReader(zr *zip.Reader, fallbackName string) (*Summary, error) {
	if len(zr.File) == 0 || len(zr.File) > MaxZipEntries {
		return nil, fmt.Errorf("%w: ZIP entry count %d outside allowed range (1..%d)", ErrInvalidDAR, len(zr.File), MaxZipEntries)
	}
	entries := make(map[string]*zip.File, len(zr.File))
	for _, zf := range zr.File {
		if err := validateZipEntryName(zf.Name); err != nil {
			return nil, err
		}
		if _, dup := entries[zf.Name]; dup {
			return nil, fmt.Errorf("%w: duplicate ZIP entry %q", ErrInvalidDAR, sanitize.String(zf.Name))
		}
		entries[zf.Name] = zf
	}

	var mainDALF, manifestName string
	if mf, ok := entries["META-INF/MANIFEST.MF"]; ok {
		mfBytes, err := readZipEntryBounded(mf, MaxManifestBytes)
		if err != nil {
			return nil, err
		}
		hdrs := parseManifest(mfBytes)
		mainDALF = hdrs["Main-Dalf"]
		manifestName = hdrs["Name"]
	}

	if mainDALF == "" {
		var dalfs []string
		for name := range entries {
			if strings.HasSuffix(name, ".dalf") {
				dalfs = append(dalfs, name)
			}
		}
		sort.Strings(dalfs)
		if len(dalfs) > 0 {
			mainDALF = dalfs[0]
		}
	}
	if mainDALF == "" {
		return nil, fmt.Errorf("%w: no Main-Dalf or .dalf entry found", ErrInvalidDAR)
	}
	dalfEntry, ok := entries[mainDALF]
	if !ok {
		return nil, fmt.Errorf("%w: Main-Dalf %q not found in archive", ErrInvalidDAR, sanitize.String(mainDALF))
	}
	dalfBytes, err := readZipEntryBounded(dalfEntry, MaxDALFBytes)
	if err != nil {
		return nil, err
	}

	sum, err := decodeArchiveDALF(dalfBytes)
	if err != nil {
		return nil, err
	}
	sum.MainDALF = mainDALF

	if sum.PackageName == "" {
		sum.PackageName = cleanPackageName(manifestName, fallbackName)
	}
	if len(sum.Templates) == 0 {
		return nil, ErrNoTemplates
	}
	sort.Slice(sum.Templates, func(i, j int) bool {
		if sum.Templates[i].Module != sum.Templates[j].Module {
			return sum.Templates[i].Module < sum.Templates[j].Module
		}
		return sum.Templates[i].Name < sum.Templates[j].Name
	})
	sort.Strings(sum.Interfaces)
	return sum, nil
}

func validateZipEntryName(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") || strings.Contains(name, "\\") {
		return fmt.Errorf("%w: unsafe ZIP entry name %q", ErrInvalidDAR, sanitize.String(name))
	}
	if strings.ContainsRune(name, 0) {
		return fmt.Errorf("%w: NUL byte in ZIP entry name", ErrInvalidDAR)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return fmt.Errorf("%w: path traversal in ZIP entry %q", ErrInvalidDAR, sanitize.String(name))
		}
	}
	return nil
}

func readZipEntryBounded(zf *zip.File, limit int64) ([]byte, error) {
	if zf.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%w: ZIP entry %q exceeds size limit (%d > %d)", ErrInvalidDAR, sanitize.String(zf.Name), zf.UncompressedSize64, limit)
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: could not open ZIP entry %q: %v", ErrInvalidDAR, sanitize.String(zf.Name), sanitize.String(err.Error()))
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: could not read ZIP entry %q: %v", ErrInvalidDAR, sanitize.String(zf.Name), sanitize.String(err.Error()))
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: ZIP entry %q exceeds size limit (%d bytes)", ErrInvalidDAR, sanitize.String(zf.Name), limit)
	}
	return data, nil
}

func parseManifest(b []byte) map[string]string {
	out := map[string]string{}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	var unfolded []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, " ") && len(unfolded) > 0 {
			unfolded[len(unfolded)-1] += strings.TrimPrefix(line, " ")
		} else {
			unfolded = append(unfolded, line)
		}
	}
	for _, line := range unfolded {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func cleanPackageName(manifestName, fallbackName string) string {
	for _, cand := range []string{manifestName, strings.TrimSuffix(fallbackName, ".dar")} {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		if idx := strings.LastIndex(cand, "-"); idx > 0 && idx+1 < len(cand) && cand[idx+1] >= '0' && cand[idx+1] <= '9' {
			cand = cand[:idx]
		}
		if pkgNamePattern.MatchString(cand) {
			return cand
		}
	}
	return "starter"
}

func decodeArchiveDALF(b []byte) (*Summary, error) {
	var payload []byte
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, fmt.Errorf("%w: malformed Archive tag", ErrInvalidDAR)
		}
		b = b[n:]
		if num == 3 && typ == protowire.BytesType {
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, fmt.Errorf("%w: malformed Archive.payload", ErrInvalidDAR)
			}
			payload = v
			b = b[m:]
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return nil, fmt.Errorf("%w: malformed Archive field", ErrInvalidDAR)
		}
		b = b[m:]
	}
	if len(payload) == 0 {
		return nil, fmt.Errorf("%w: Archive.payload is empty", ErrInvalidDAR)
	}

	var pkgBytes []byte
	var isLF2 bool
	p := payload
	for len(p) > 0 {
		num, typ, n := protowire.ConsumeTag(p)
		if n < 0 {
			return nil, fmt.Errorf("%w: malformed ArchivePayload tag", ErrInvalidDAR)
		}
		p = p[n:]
		if (num == 4 || num == 2) && typ == protowire.BytesType {
			v, m := protowire.ConsumeBytes(p)
			if m < 0 {
				return nil, fmt.Errorf("%w: malformed ArchivePayload package", ErrInvalidDAR)
			}
			pkgBytes = v
			isLF2 = (num == 4)
			p = p[m:]
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, p)
		if m < 0 {
			return nil, fmt.Errorf("%w: malformed ArchivePayload field", ErrInvalidDAR)
		}
		p = p[m:]
	}
	if len(pkgBytes) == 0 {
		return nil, fmt.Errorf("%w: ArchivePayload contains no Daml-LF 1.x or 2.x package", ErrInvalidDAR)
	}
	return decodePackage(pkgBytes, isLF2)
}

type pkgTables struct {
	isLF2         bool
	strings       []string
	dottedNames   []string
	internedTypes [][]byte
	// expandedBytes counts expanded dotted-name bytes so far, checked
	// against MaxExpandedNameBytes.
	expandedBytes int
}

func (t *pkgTables) str(idx uint64) string {
	if idx < uint64(len(t.strings)) {
		return t.strings[idx]
	}
	return ""
}

func (t *pkgTables) dname(idx uint64) string {
	if idx < uint64(len(t.dottedNames)) {
		return t.dottedNames[idx]
	}
	return ""
}

func decodePackage(b []byte, isLF2 bool) (*Summary, error) {
	var rawModules [][]byte
	var rawDotted [][]byte
	var rawMeta []byte
	tables := &pkgTables{isLF2: isLF2}

	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, fmt.Errorf("%w: malformed Package tag", ErrInvalidDAR)
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, fmt.Errorf("%w: malformed Package.modules", ErrInvalidDAR)
			}
			rawModules = append(rawModules, v)
			b = b[m:]
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return nil, fmt.Errorf("%w: malformed Package.interned_strings", ErrInvalidDAR)
			}
			if len(tables.strings) >= MaxInternedEntries {
				return nil, fmt.Errorf("%w: interned_strings exceeds limit", ErrInvalidDAR)
			}
			tables.strings = append(tables.strings, v)
			b = b[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, fmt.Errorf("%w: malformed Package.interned_dotted_names", ErrInvalidDAR)
			}
			if len(rawDotted) >= MaxInternedEntries {
				return nil, fmt.Errorf("%w: interned_dotted_names exceeds limit", ErrInvalidDAR)
			}
			rawDotted = append(rawDotted, v)
			b = b[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, fmt.Errorf("%w: malformed Package.metadata", ErrInvalidDAR)
			}
			rawMeta = v
			b = b[m:]
		case num == 5 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, fmt.Errorf("%w: malformed Package.interned_types", ErrInvalidDAR)
			}
			if len(tables.internedTypes) >= MaxInternedEntries {
				return nil, fmt.Errorf("%w: interned_types exceeds limit", ErrInvalidDAR)
			}
			tables.internedTypes = append(tables.internedTypes, v)
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return nil, fmt.Errorf("%w: malformed Package field", ErrInvalidDAR)
			}
			b = b[m:]
		}
	}

	if len(rawModules) > MaxModules {
		return nil, fmt.Errorf("%w: modules exceeds limit", ErrInvalidDAR)
	}

	tables.dottedNames = make([]string, len(rawDotted))
	for i, rd := range rawDotted {
		dn, err := decodeInternedDottedName(rd, tables)
		if err != nil {
			return nil, err
		}
		tables.dottedNames[i] = dn
	}

	sum := &Summary{}
	if len(rawMeta) > 0 {
		name, ver := decodeMetadata(rawMeta, tables)
		if pkgNamePattern.MatchString(name) {
			sum.PackageName = name
		}
		if pkgVersionPattern.MatchString(ver) {
			sum.PackageVersion = ver
		}
	}

	for _, rm := range rawModules {
		tmpls, ifaces, err := decodeModule(rm, tables)
		if err != nil {
			return nil, err
		}
		for _, t := range tmpls {
			if len(sum.Templates) >= MaxTemplates {
				break
			}
			sum.Templates = append(sum.Templates, t)
		}
		for _, in := range ifaces {
			if len(sum.Interfaces) >= MaxInterfaces {
				return nil, fmt.Errorf("%w: interfaces exceeds limit", ErrInvalidDAR)
			}
			sum.Interfaces = append(sum.Interfaces, in)
		}
	}
	return sum, nil
}

// decodeInternedDottedName expands one interned dotted name. It returns
// ErrInvalidDAR when the name has more than MaxDottedNameSegments
// segments, expands past MaxDottedNameBytes, or would push the package
// total past MaxExpandedNameBytes. The check happens before each segment
// is kept, so no oversized string is ever built.
func decodeInternedDottedName(b []byte, tables *pkgTables) (string, error) {
	var segs []string
	expanded := 0
	add := func(idx uint64) error {
		seg := tables.str(idx)
		n := len(seg)
		if len(segs) > 0 {
			n++ // the '.' separator
		}
		if len(segs)+1 > MaxDottedNameSegments || expanded+n > MaxDottedNameBytes {
			return fmt.Errorf("%w: interned dotted name exceeds expansion limit", ErrInvalidDAR)
		}
		expanded += n
		segs = append(segs, seg)
		return nil
	}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if num == 1 && typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				break
			}
			if err := add(v); err != nil {
				return "", err
			}
			b = b[m:]
		} else if num == 1 && typ == protowire.BytesType {
			packed, m := protowire.ConsumeBytes(b)
			if m < 0 {
				break
			}
			for len(packed) > 0 {
				v, k := protowire.ConsumeVarint(packed)
				if k < 0 {
					break
				}
				if err := add(v); err != nil {
					return "", err
				}
				packed = packed[k:]
			}
			b = b[m:]
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				break
			}
			b = b[m:]
		}
	}
	if tables.expandedBytes+expanded > MaxExpandedNameBytes {
		return "", fmt.Errorf("%w: expanded interned dotted names exceed total limit", ErrInvalidDAR)
	}
	tables.expandedBytes += expanded
	return strings.Join(segs, "."), nil
}

func decodeMetadata(b []byte, tables *pkgTables) (string, string) {
	var nameIdx, verIdx uint64
	var hasName, hasVer bool
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if num == 1 && typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				break
			}
			nameIdx, hasName = v, true
			b = b[m:]
		} else if num == 2 && typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				break
			}
			verIdx, hasVer = v, true
			b = b[m:]
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				break
			}
			b = b[m:]
		}
	}
	var name, ver string
	if hasName {
		name = tables.str(nameIdx)
	}
	if hasVer {
		ver = tables.str(verIdx)
	}
	return name, ver
}

func decodeModule(b []byte, tables *pkgTables) ([]Template, []string, error) {
	var modNameIdx uint64
	var rawDataTypes [][]byte
	var rawTemplates [][]byte
	var rawInterfaces [][]byte

	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, nil, fmt.Errorf("%w: malformed Module tag", ErrInvalidDAR)
		}
		b = b[n:]
		switch {
		case tables.isLF2 && num == 1 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return nil, nil, fmt.Errorf("%w: malformed Module.name", ErrInvalidDAR)
			}
			modNameIdx = v
			b = b[m:]
		case !tables.isLF2 && num == 5 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return nil, nil, fmt.Errorf("%w: malformed Module.name", ErrInvalidDAR)
			}
			modNameIdx = v
			b = b[m:]
		case ((tables.isLF2 && num == 4) || (!tables.isLF2 && num == 2)) && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, nil, fmt.Errorf("%w: malformed Module.data_types", ErrInvalidDAR)
			}
			rawDataTypes = append(rawDataTypes, v)
			b = b[m:]
		case ((tables.isLF2 && num == 6) || (!tables.isLF2 && num == 3)) && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, nil, fmt.Errorf("%w: malformed Module.templates", ErrInvalidDAR)
			}
			rawTemplates = append(rawTemplates, v)
			b = b[m:]
		case num == 8 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, nil, fmt.Errorf("%w: malformed Module.interfaces", ErrInvalidDAR)
			}
			rawInterfaces = append(rawInterfaces, v)
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return nil, nil, fmt.Errorf("%w: malformed Module field", ErrInvalidDAR)
			}
			b = b[m:]
		}
	}

	modName := tables.dname(modNameIdx)
	if len(modName) > MaxIdentifierBytes || !identPattern.MatchString(modName) {
		return nil, nil, nil
	}

	records := map[string][]Field{}
	for _, rdt := range rawDataTypes {
		name, fields := decodeDefDataType(rdt, tables)
		if name != "" {
			records[name] = fields
		}
	}

	var tmpls []Template
	for _, rt := range rawTemplates {
		tname, choices := decodeDefTemplate(rt, tables)
		if len(tname) > MaxIdentifierBytes || !identPattern.MatchString(tname) {
			continue
		}
		tmpls = append(tmpls, Template{
			Module:  modName,
			Name:    tname,
			Fields:  records[tname],
			Choices: choices,
		})
	}

	var ifaces []string
	for _, ri := range rawInterfaces {
		iname := decodeDefInterfaceName(ri, tables)
		if len(iname) <= MaxIdentifierBytes && identPattern.MatchString(iname) {
			if len(ifaces) >= MaxInterfaces {
				return nil, nil, fmt.Errorf("%w: interfaces exceeds limit", ErrInvalidDAR)
			}
			ifaces = append(ifaces, modName+":"+iname)
		}
	}
	return tmpls, ifaces, nil
}

func decodeDefDataType(b []byte, tables *pkgTables) (string, []Field) {
	var nameIdx uint64
	var recBytes []byte
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		switch {
		case tables.isLF2 && num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return "", nil
			}
			nameIdx = v
			b = b[m:]
		case !tables.isLF2 && (num == 7 || num == 1) && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return "", nil
			}
			nameIdx = v
			b = b[m:]
		case ((tables.isLF2 && num == 5) || (!tables.isLF2 && num == 3)) && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return "", nil
			}
			recBytes = v
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return "", nil
			}
			b = b[m:]
		}
	}
	if len(recBytes) == 0 {
		return "", nil
	}
	name := tables.dname(nameIdx)
	if len(name) > MaxIdentifierBytes || !identPattern.MatchString(name) {
		return "", nil
	}
	var fields []Field
	for len(recBytes) > 0 {
		num, typ, n := protowire.ConsumeTag(recBytes)
		if n < 0 {
			break
		}
		recBytes = recBytes[n:]
		if num == 1 && typ == protowire.BytesType {
			fwt, m := protowire.ConsumeBytes(recBytes)
			if m < 0 {
				break
			}
			recBytes = recBytes[m:]
			if len(fields) < MaxFieldsPerTemplate {
				if f, ok := decodeFieldWithType(fwt, tables); ok {
					fields = append(fields, f)
				}
			}
		} else {
			m := protowire.ConsumeFieldValue(num, typ, recBytes)
			if m < 0 {
				break
			}
			recBytes = recBytes[m:]
		}
	}
	return name, fields
}

func decodeFieldWithType(b []byte, tables *pkgTables) (Field, bool) {
	var nameIdx uint64
	var typeBytes []byte
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		switch {
		case (num == 3 || num == 1) && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return Field{}, false
			}
			nameIdx = v
			b = b[m:]
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return Field{}, false
			}
			typeBytes = v
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return Field{}, false
			}
			b = b[m:]
		}
	}
	fname := tables.str(nameIdx)
	if len(fname) > MaxIdentifierBytes || !identPattern.MatchString(fname) {
		return Field{}, false
	}
	return Field{Name: fname, Kind: classifyType(typeBytes, tables, 0)}, true
}

func classifyType(b []byte, tables *pkgTables, depth int) FieldKind {
	if len(b) == 0 || depth > maxTypeDepth {
		return KindOther
	}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return KindOther
		}
		b = b[n:]
		switch {
		case tables.isLF2 && num == 8 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return KindOther
			}
			if v < uint64(len(tables.internedTypes)) {
				return classifyType(tables.internedTypes[v], tables, depth+1)
			}
			return KindOther
		case !tables.isLF2 && num == 12 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return KindOther
			}
			if v < uint64(len(tables.internedTypes)) {
				return classifyType(tables.internedTypes[v], tables, depth+1)
			}
			return KindOther
		case num == 3 && typ == protowire.BytesType:
			sub, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return KindOther
			}
			return classifyBuiltin(sub, tables.isLF2)
		case tables.isLF2 && num == 9 && typ == protowire.BytesType:
			sub, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return KindOther
			}
			return classifyTypeApp(sub, tables, depth+1)
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return KindOther
			}
			b = b[m:]
		}
	}
	return KindOther
}

func classifyTypeApp(b []byte, tables *pkgTables, depth int) FieldKind {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return KindOther
		}
		b = b[n:]
		if num == 1 && typ == protowire.BytesType {
			fnBytes, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return KindOther
			}
			return classifyType(fnBytes, tables, depth+1)
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return KindOther
		}
		b = b[m:]
	}
	return KindOther
}

func classifyBuiltin(b []byte, isLF2 bool) FieldKind {
	var code uint64
	var seen bool
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return KindOther
		}
		b = b[n:]
		if num == 1 && typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return KindOther
			}
			code, seen = v, true
			b = b[m:]
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return KindOther
			}
			b = b[m:]
		}
	}
	if !seen {
		return KindUnit
	}
	if isLF2 {
		switch code {
		case 0:
			return KindUnit
		case 1:
			return KindBool
		case 2:
			return KindInt64
		case 3:
			// Daml-LF 2.x BuiltinType: 3 is DATE and 4 is TIMESTAMP
			// (verified against damlc --target=2.3 output).
			return KindDate
		case 4:
			return KindTimestamp
		case 5:
			return KindNumeric
		case 6:
			return KindParty
		case 7:
			return KindText
		case 9:
			return KindOptional
		case 10:
			return KindList
		default:
			return KindOther
		}
	}
	switch code {
	case 0:
		return KindUnit
	case 1:
		return KindBool
	case 2:
		return KindInt64
	case 4:
		return KindText
	case 5:
		return KindTimestamp
	case 6:
		return KindParty
	case 7:
		return KindList
	case 9:
		return KindDate
	case 11:
		return KindOptional
	case 14:
		return KindNumeric
	default:
		return KindOther
	}
}

func decodeDefTemplate(b []byte, tables *pkgTables) (string, []string) {
	var tyconIdx uint64
	var choices []string
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		switch {
		case (num == 1 || (!tables.isLF2 && num == 8)) && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return "", nil
			}
			tyconIdx = v
			b = b[m:]
		case ((tables.isLF2 && num == 6) || (!tables.isLF2 && num == 5)) && typ == protowire.BytesType:
			cb, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return "", nil
			}
			b = b[m:]
			if len(choices) < MaxChoicesPerTemplate {
				if cname := decodeChoiceName(cb, tables); cname != "" && cname != "Archive" {
					choices = append(choices, cname)
				}
			}
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return "", nil
			}
			b = b[m:]
		}
	}
	sort.Strings(choices)
	return tables.dname(tyconIdx), choices
}

func decodeChoiceName(b []byte, tables *pkgTables) string {
	var idx uint64
	var seen bool
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if (num == 2 || (!tables.isLF2 && num == 9)) && typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return ""
			}
			idx, seen = v, true
			b = b[m:]
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return ""
			}
			b = b[m:]
		}
	}
	if !seen {
		return ""
	}
	name := tables.str(idx)
	if len(name) > MaxIdentifierBytes || !identPattern.MatchString(name) {
		return ""
	}
	return name
}

func decodeDefInterfaceName(b []byte, tables *pkgTables) string {
	var idx uint64
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if num == 2 && typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return ""
			}
			idx = v
			b = b[m:]
		} else {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return ""
			}
			b = b[m:]
		}
	}
	return tables.dname(idx)
}
