// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

// Structured field support for cdx init.
//
// The original decoder in dar.go classifies each template field only as a
// primitive kind (Party, Text, Int64, ...) or KindOther. KindOther covers
// every field whose type is a named data type (record, variant, enum) or a
// ContractId. This file decodes the same main DALF a second time and keeps
// the full type of every template field plus every data type definition in
// the main package. The renderer then builds starter values for records,
// enums, and variants, and fills a ContractId field with a selector that
// names a contract created by an earlier step of the same scenario.
//
// The first decoder is left unchanged, so Field.Kind keeps its old meaning
// and templates that cdx init already scaffolded render exactly as before.
//
// Every loop and recursion here is bounded: type nesting by
// MaxStructuredDepth, interned-type indirections by maxTypeDepth, the number
// of data types, fields, and constructors by fixed caps, and the rendered
// output by MaxStructuredOutputLines. Anything malformed, unknown, imported
// from another package, or over a bound makes the field unfillable, and the
// template is skipped with a reason instead of producing a guess.

import (
	"archive/zip"
	"bytes"
	"fmt"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

const (
	// MaxStructuredDepth bounds how many nested record, variant, or
	// ContractId levels cdx init expands while building starter values.
	MaxStructuredDepth = 8
	// MaxDataTypes caps the number of data type definitions kept from the
	// main package.
	MaxDataTypes = 8192
	// MaxConstructors caps the constructors kept for one variant or enum.
	MaxConstructors = 256
	// MaxStructuredOutputLines caps the YAML lines generated for the args of
	// one scenario, so a small archive with wide records cannot expand into
	// a huge scenario file.
	MaxStructuredOutputLines = 2000
	// MaxDependencySteps caps the earlier create steps added for ContractId
	// fields.
	MaxDependencySteps = 16
	// MaxStructuredTypeNodes caps how many type nodes the structured decoder
	// and the starter-value substitution may visit in one package. Interned
	// types are resolved once and shared, so a valid package stays far below
	// this cap; the cap is a backstop against any remaining expansion of a
	// shared type graph into a tree.
	MaxStructuredTypeNodes = 1 << 20
)

// typeForm says what a decoded Daml-LF type expression is.
type typeForm int

const (
	formUnknown typeForm = iota
	formPrim             // builtin scalar: prim holds the existing FieldKind
	formList
	formOptional
	formContractID
	formCon // named data type defined in this package
	formVar // type variable of a generic data type
	formTextMap
	formGenMap
	formApp // TApp wrapper: args[0] applied to args[1]
)

// typeNode is one decoded type expression.
type typeNode struct {
	form typeForm
	prim FieldKind
	args []*typeNode // builtin arguments, constructor arguments, or interned forwarding
	// module and name identify a formCon data type ("Module", "Name").
	module string
	name   string
	// foreign is true when a formCon refers to an imported package.
	foreign bool
	// varName is the type variable for formVar.
	varName string
	// interned is the interned type index while decoding; resolved later.
	interned int
	bad      bool
	// resolved is set once typeResolver has replaced every interned
	// reference inside this node, so a shared node is not resolved twice.
	resolved bool
}

// dataForm says what a data type definition is.
type dataForm int

const (
	dataUnknown dataForm = iota
	dataRecord
	dataVariant
	dataEnum
)

// typedField is a field or variant constructor with its full type.
type typedField struct {
	name string
	typ  *typeNode
}

// dataDef is one record, variant, or enum definition.
type dataDef struct {
	module string
	name   string
	form   dataForm
	params []string
	fields []typedField // record fields or variant constructors
	ctors  []string     // enum constructors
}

// typeKey identifies a data type inside the main package.
func typeKey(module, name string) string { return module + ":" + name }

// structuredInfo holds the second-pass decode of the main package.
type structuredInfo struct {
	defs map[string]*dataDef
	// fields maps "Module:Template" to its fields with full types.
	fields map[string][]typedField
}

// attachStructured fills sum.structured from the DAR at darPath. A failure
// here never fails InspectDAR: structured stays nil and templates with
// complex fields are skipped exactly as before.
func attachStructured(sum *Summary, data []byte) {
	if sum == nil {
		return
	}
	info, err := decodeStructuredDAR(data)
	if err != nil {
		return
	}
	sum.structured = info
}

// decodeStructuredDAR finds the main DALF with the same rules as
// inspectZipReader and decodes its structured type information.
func decodeStructuredDAR(data []byte) (*structuredInfo, error) {
	if len(data) == 0 || len(data) > MaxDARBytes {
		return nil, ErrInvalidDAR
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(zr.File) == 0 || len(zr.File) > MaxZipEntries {
		return nil, ErrInvalidDAR
	}
	entries := map[string]*zip.File{}
	for _, zf := range zr.File {
		entries[zf.Name] = zf
	}
	mainDALF := ""
	if mf, ok := entries["META-INF/MANIFEST.MF"]; ok {
		b, err := readZipEntryBounded(mf, MaxManifestBytes)
		if err != nil {
			return nil, err
		}
		mainDALF = parseManifest(b)["Main-Dalf"]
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
	zf, ok := entries[mainDALF]
	if !ok {
		return nil, ErrInvalidDAR
	}
	dalf, err := readZipEntryBounded(zf, MaxDALFBytes)
	if err != nil {
		return nil, err
	}
	pkg, isLF2, err := splitArchivePackage(dalf)
	if err != nil {
		return nil, err
	}
	return decodeStructuredPackage(pkg, isLF2)
}

// pbField is one decoded protobuf field.
type pbField struct {
	num  protowire.Number
	typ  protowire.Type
	v    uint64
	data []byte
}

// pbFields splits a message into fields. ok is false on malformed input.
func pbFields(b []byte) ([]pbField, bool) {
	var out []pbField
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, false
		}
		b = b[n:]
		f := pbField{num: num, typ: typ}
		switch typ {
		case protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return nil, false
			}
			f.v = v
			b = b[m:]
		case protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return nil, false
			}
			f.data = v
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return nil, false
			}
			b = b[m:]
		}
		out = append(out, f)
		if len(out) > 1<<20 {
			return nil, false
		}
	}
	return out, true
}

// splitArchivePackage returns the Package bytes and whether it is LF 2.x.
func splitArchivePackage(b []byte) ([]byte, bool, error) {
	fs, ok := pbFields(b)
	if !ok {
		return nil, false, ErrInvalidDAR
	}
	var payload []byte
	for _, f := range fs {
		if f.num == 3 && f.typ == protowire.BytesType {
			payload = f.data
		}
	}
	pf, ok := pbFields(payload)
	if !ok {
		return nil, false, ErrInvalidDAR
	}
	for _, f := range pf {
		if f.typ != protowire.BytesType {
			continue
		}
		if f.num == 4 {
			return f.data, true, nil
		}
		if f.num == 2 {
			return f.data, false, nil
		}
	}
	return nil, false, ErrInvalidDAR
}

// decodeStructuredPackage builds the interned tables with the existing
// bounded decoder, then decodes data types and template field types.
func decodeStructuredPackage(b []byte, isLF2 bool) (*structuredInfo, error) {
	tables := &pkgTables{isLF2: isLF2}
	var rawModules, rawDotted [][]byte
	fs, ok := pbFields(b)
	if !ok {
		return nil, ErrInvalidDAR
	}
	for _, f := range fs {
		if f.typ != protowire.BytesType {
			continue
		}
		switch f.num {
		case 1:
			rawModules = append(rawModules, f.data)
		case 2:
			if len(tables.strings) >= MaxInternedEntries {
				return nil, ErrInvalidDAR
			}
			tables.strings = append(tables.strings, string(f.data))
		case 3:
			if len(rawDotted) >= MaxInternedEntries {
				return nil, ErrInvalidDAR
			}
			rawDotted = append(rawDotted, f.data)
		case 5:
			if len(tables.internedTypes) >= MaxInternedEntries {
				return nil, ErrInvalidDAR
			}
			tables.internedTypes = append(tables.internedTypes, f.data)
		}
	}
	if len(rawModules) > MaxModules {
		return nil, ErrInvalidDAR
	}
	tables.dottedNames = make([]string, len(rawDotted))
	for i, rd := range rawDotted {
		dn, err := decodeInternedDottedName(rd, tables)
		if err != nil {
			return nil, err
		}
		tables.dottedNames[i] = dn
	}

	info := &structuredInfo{defs: map[string]*dataDef{}, fields: map[string][]typedField{}}
	type tmplRef struct{ module, name string }
	var tmpls []tmplRef
	records := map[string][]typedField{}
	ndefs := 0
	for _, rm := range rawModules {
		mf, ok := pbFields(rm)
		if !ok {
			return nil, ErrInvalidDAR
		}
		var modIdx uint64
		var rawDT, rawT [][]byte
		for _, f := range mf {
			switch {
			case isLF2 && f.num == 1 && f.typ == protowire.VarintType:
				modIdx = f.v
			case !isLF2 && (f.num == 8 || f.num == 1) && f.typ == protowire.VarintType:
				modIdx = f.v
			case ((isLF2 && f.num == 4) || (!isLF2 && (f.num == 5 || f.num == 2))) && f.typ == protowire.BytesType:
				rawDT = append(rawDT, f.data)
			case ((isLF2 && f.num == 6) || (!isLF2 && (f.num == 7 || f.num == 3))) && f.typ == protowire.BytesType:
				rawT = append(rawT, f.data)
			}
		}
		modName := tables.dname(modIdx)
		if len(modName) > MaxIdentifierBytes || !identPattern.MatchString(modName) {
			continue
		}
		for _, rd := range rawDT {
			d := decodeStructuredDataType(rd, tables, modName)
			if d == nil {
				continue
			}
			ndefs++
			if ndefs > MaxDataTypes {
				return nil, ErrInvalidDAR
			}
			key := typeKey(modName, d.name)
			if _, dup := info.defs[key]; !dup {
				info.defs[key] = d
			}
			if d.form == dataRecord {
				records[key] = d.fields
			}
		}
		for _, rt := range rawT {
			name, _ := decodeDefTemplate(rt, tables)
			if len(name) <= MaxIdentifierBytes && identPattern.MatchString(name) {
				tmpls = append(tmpls, tmplRef{modName, name})
			}
		}
	}
	for _, t := range tmpls {
		info.fields[typeKey(t.module, t.name)] = records[typeKey(t.module, t.name)]
	}
	// Resolve interned types once the whole table is known.
	r := &typeResolver{tables: tables}
	for _, d := range info.defs {
		for i := range d.fields {
			d.fields[i].typ = r.resolve(d.fields[i].typ, 0, 0)
		}
	}
	if r.over {
		return nil, fmt.Errorf("%w: structured type graph exceeds %d visited nodes", ErrInvalidDAR, MaxStructuredTypeNodes)
	}
	return info, nil
}

// decodeStructuredDataType decodes one DefDataType. It returns nil when the
// definition has no usable name.
func decodeStructuredDataType(b []byte, tables *pkgTables, modName string) *dataDef {
	fs, ok := pbFields(b)
	if !ok {
		return nil
	}
	lf2 := tables.isLF2
	d := &dataDef{module: modName}
	nameIdx := uint64(0)
	haveName := false
	for _, f := range fs {
		switch {
		case lf2 && f.num == 2 && f.typ == protowire.VarintType:
			nameIdx, haveName = f.v, true
		case !lf2 && f.num == 8 && f.typ == protowire.VarintType:
			nameIdx, haveName = f.v, true
		case ((lf2 && f.num == 3) || (!lf2 && f.num == 2)) && f.typ == protowire.BytesType:
			if pf, ok := pbFields(f.data); ok {
				for _, p := range pf {
					// TypeVarWithKind names the variable in field 3 (interned);
					// accept field 1 as well for older encodings.
					if (p.num == 3 || p.num == 1) && p.typ == protowire.VarintType {
						d.params = append(d.params, tables.str(p.v))
					}
				}
			}
		case ((lf2 && f.num == 5) || (!lf2 && f.num == 3)) && f.typ == protowire.BytesType:
			d.form = dataRecord
			d.fields = decodeTypedFields(f.data, tables)
		case ((lf2 && f.num == 6) || (!lf2 && f.num == 4)) && f.typ == protowire.BytesType:
			d.form = dataVariant
			d.fields = decodeTypedFields(f.data, tables)
		case f.num == 7 && f.typ == protowire.BytesType:
			d.form = dataEnum
			if ef, ok := pbFields(f.data); ok {
				for _, c := range ef {
					if c.num == 2 && c.typ == protowire.VarintType && len(d.ctors) < MaxConstructors {
						d.ctors = append(d.ctors, tables.str(c.v))
					} else if c.num == 2 && c.typ == protowire.BytesType {
						// Packed repeated constructors, which is how damlc writes them.
						packed := c.data
						for len(packed) > 0 && len(d.ctors) < MaxConstructors {
							v, k := protowire.ConsumeVarint(packed)
							if k < 0 {
								break
							}
							d.ctors = append(d.ctors, tables.str(v))
							packed = packed[k:]
						}
					} else if !lf2 && c.num == 1 && c.typ == protowire.BytesType && len(d.ctors) < MaxConstructors {
						d.ctors = append(d.ctors, string(c.data))
					}
				}
			}
		}
	}
	if !haveName {
		return nil
	}
	d.name = tables.dname(nameIdx)
	if len(d.name) > MaxIdentifierBytes || !identPattern.MatchString(d.name) {
		return nil
	}
	return d
}

// decodeTypedFields decodes repeated FieldWithType entries (field 1).
func decodeTypedFields(b []byte, tables *pkgTables) []typedField {
	fs, ok := pbFields(b)
	if !ok {
		return nil
	}
	var out []typedField
	for _, f := range fs {
		if f.num != 1 || f.typ != protowire.BytesType {
			continue
		}
		if len(out) >= MaxFieldsPerTemplate && len(out) >= MaxConstructors {
			break
		}
		ff, ok := pbFields(f.data)
		if !ok {
			continue
		}
		var nameIdx uint64
		haveName := false
		var tb []byte
		haveType := false
		for _, x := range ff {
			if x.num == 3 && x.typ == protowire.VarintType {
				nameIdx, haveName = x.v, true
			}
			if x.num == 2 && x.typ == protowire.BytesType {
				tb, haveType = x.data, true
			}
		}
		name := tables.str(nameIdx)
		if !haveName || len(name) > MaxIdentifierBytes || !identPattern.MatchString(name) {
			// Keep a placeholder so a dropped field cannot silently
			// disappear from a record and produce an invalid value.
			out = append(out, typedField{name: "", typ: &typeNode{bad: true}})
			continue
		}
		var tn *typeNode
		if haveType {
			tn = decodeTypeNode(tb, tables, 0)
		} else {
			tn = &typeNode{bad: true}
		}
		out = append(out, typedField{name: name, typ: tn})
	}
	return out
}

// decodeTypeNode decodes one Type message. Interned references are kept as
// indexes and resolved later by typeResolver.
func decodeTypeNode(b []byte, tables *pkgTables, depth int) *typeNode {
	if depth > maxTypeDepth*2 {
		return &typeNode{bad: true}
	}
	fs, ok := pbFields(b)
	if !ok {
		return &typeNode{bad: true}
	}
	lf2 := tables.isLF2
	for _, f := range fs {
		switch {
		case ((lf2 && f.num == 8) || (!lf2 && f.num == 13)) && f.typ == protowire.VarintType:
			return &typeNode{interned: int(f.v) + 1}
		case f.num == 3 && f.typ == protowire.BytesType:
			return decodeBuiltinNode(f.data, tables, depth)
		case f.num == 2 && f.typ == protowire.BytesType:
			return decodeConNode(f.data, tables, depth)
		case f.num == 1 && f.typ == protowire.BytesType:
			vf, ok := pbFields(f.data)
			if !ok {
				return &typeNode{bad: true}
			}
			n := &typeNode{form: formVar}
			for _, x := range vf {
				if x.num == 3 && x.typ == protowire.VarintType {
					n.varName = tables.str(x.v)
				}
			}
			return n
		case lf2 && f.num == 9 && f.typ == protowire.BytesType:
			// TApp: lhs applied to rhs. Only applications whose lhs is a
			// builtin or constructor are meaningful here; flatten by
			// decoding lhs and appending rhs as an argument.
			tf, ok := pbFields(f.data)
			if !ok {
				return &typeNode{bad: true}
			}
			var lhs, rhs *typeNode
			for _, x := range tf {
				if x.typ != protowire.BytesType {
					continue
				}
				if x.num == 1 {
					lhs = decodeTypeNode(x.data, tables, depth+1)
				}
				if x.num == 2 {
					rhs = decodeTypeNode(x.data, tables, depth+1)
				}
			}
			if lhs == nil {
				return &typeNode{bad: true}
			}
			// Keep the application as a wrapper so an interned lhs is
			// resolved before the argument is attached.
			return &typeNode{form: formApp, args: []*typeNode{lhs, rhs}}
		}
	}
	return &typeNode{bad: true}
}

func decodeBuiltinNode(b []byte, tables *pkgTables, depth int) *typeNode {
	fs, ok := pbFields(b)
	if !ok {
		return &typeNode{bad: true}
	}
	code := uint64(0)
	n := &typeNode{}
	for _, f := range fs {
		if f.num == 1 && f.typ == protowire.VarintType {
			code = f.v
		}
		if f.num == 2 && f.typ == protowire.BytesType {
			n.args = append(n.args, decodeTypeNode(f.data, tables, depth+1))
		}
	}
	kind := classifyBuiltinCode(code, tables.isLF2)
	switch {
	case kind == KindList:
		n.form = formList
	case kind == KindOptional:
		n.form = formOptional
	case (tables.isLF2 && code == 8) || (!tables.isLF2 && code == 8):
		n.form = formContractID
	case (tables.isLF2 && code == 19) || (!tables.isLF2 && code == 12):
		n.form = formTextMap
	case (tables.isLF2 && code == 11) || (!tables.isLF2 && code == 10):
		n.form = formGenMap
	case kind != KindOther:
		n.form = formPrim
		n.prim = kind
	default:
		n.form = formUnknown
	}
	return n
}

// classifyBuiltinCode maps a builtin code to the existing FieldKind. It
// mirrors classifyBuiltin, which works on encoded bytes.
func classifyBuiltinCode(code uint64, isLF2 bool) FieldKind {
	if isLF2 {
		switch code {
		case 0:
			return KindUnit
		case 1:
			return KindBool
		case 2:
			return KindInt64
		case 3:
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
		}
		return KindOther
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
	}
	return KindOther
}

func decodeConNode(b []byte, tables *pkgTables, depth int) *typeNode {
	fs, ok := pbFields(b)
	if !ok {
		return &typeNode{bad: true}
	}
	n := &typeNode{form: formCon}
	for _, f := range fs {
		if f.num == 1 && f.typ == protowire.BytesType {
			cf, ok := pbFields(f.data)
			if !ok {
				return &typeNode{bad: true}
			}
			for _, x := range cf {
				if x.num == 1 && x.typ == protowire.BytesType {
					mf, ok := pbFields(x.data)
					if !ok {
						return &typeNode{bad: true}
					}
					self := false
					sawPkg := false
					sawModuleName := false
					for _, m := range mf {
						if m.num == 1 {
							self = true
							sawPkg = true
						}
						if m.num == 3 || m.num == 4 {
							sawPkg = true
						}
						if (m.num == 2 && tables.isLF2) || ((m.num == 3 || m.num == 2) && !tables.isLF2) {
							if m.typ == protowire.VarintType {
								sawModuleName = true
								n.module = tables.dname(m.v)
							}
						}
					}
					// LF1 ModuleRef: field 1 is PackageRef; an empty
					// PackageRef means the current package. Treat a
					// missing package marker as self only when no
					// imported marker was seen.
					_ = sawPkg
					if !self {
						n.foreign = true
					}
					// Proto3 omits a zero module-name index, which means
					// interned dotted name 0.
					if !sawModuleName {
						n.module = tables.dname(0)
					}
				}
				if ((x.num == 2 && tables.isLF2) || ((x.num == 3 || x.num == 2) && !tables.isLF2)) && x.typ == protowire.VarintType {
					n.name = tables.dname(x.v)
				}
			}
		}
		if f.num == 2 && f.typ == protowire.BytesType {
			n.args = append(n.args, decodeTypeNode(f.data, tables, depth+1))
		}
	}
	if n.name == "" || len(n.name) > MaxIdentifierBytes || !identPattern.MatchString(n.name) {
		n.bad = true
	}
	return n
}

// typeResolver replaces interned type references. Daml-LF requires an
// interned type to refer only to earlier entries, so a reference to its own
// or a later index is rejected, which also rules out cycles.
//
// Each interned type is resolved once and the resolved node is shared by
// every later reference. Without that sharing, an interned entry that
// refers to the previous entry many times would be expanded once per
// reference, and a small shared graph would become a tree whose size is the
// fan-out raised to the number of levels. nodes counts visited nodes and
// stops the walk at MaxStructuredTypeNodes.
type typeResolver struct {
	tables *pkgTables
	// memo[i] is the resolved form of interned type i, or nil if it has
	// not been resolved yet.
	memo []*typeNode
	// resolving[i] is true while interned type i is being resolved.
	resolving []bool
	// nodes is the number of type nodes visited so far in this package.
	nodes int
	// over is set when nodes exceeds MaxStructuredTypeNodes.
	over bool
}

// charge counts one visited node and reports whether the budget remains.
func (r *typeResolver) charge() bool {
	r.nodes++
	if r.nodes > MaxStructuredTypeNodes {
		r.over = true
		return false
	}
	return true
}

func (r *typeResolver) resolve(n *typeNode, depth, hops int) *typeNode {
	if !r.charge() {
		return &typeNode{bad: true}
	}
	if n == nil {
		return &typeNode{bad: true}
	}
	if depth > maxTypeDepth*2 {
		return &typeNode{bad: true}
	}
	if n.resolved {
		// A shared node that was already resolved is returned as is, so a
		// later parent does not walk the shared graph again.
		return n
	}
	if n.form == formApp {
		lhs := r.resolve(n.args[0], depth+1, hops)
		var rhs *typeNode
		if len(n.args) > 1 && n.args[1] != nil {
			rhs = r.resolve(n.args[1], depth+1, hops)
		}
		if lhs.form == formApp {
			// Nested applications are not needed for field types.
			return &typeNode{bad: true}
		}
		out := *lhs
		out.args = append([]*typeNode{}, lhs.args...)
		if rhs != nil {
			out.args = append(out.args, rhs)
		}
		return &out
	}
	if n.interned > 0 {
		idx := n.interned - 1
		if idx < 0 || idx >= len(r.tables.internedTypes) {
			return &typeNode{bad: true}
		}
		if hops+1 > maxTypeDepth*2 {
			// Same bound as before memoization: a chain of more than
			// maxTypeDepth*2 interned indirections is rejected.
			return &typeNode{bad: true}
		}
		return r.resolveInterned(idx, hops+1)
	}
	for i := range n.args {
		n.args[i] = r.resolve(n.args[i], depth+1, hops)
	}
	n.resolved = true
	return n
}

// resolveInterned resolves interned type idx once. The entry is resolved
// from depth 0, independent of the depth of the reference, so the cached
// result does not depend on which reference reached it first. The interned
// chain length is still bounded because each entry may only refer to
// earlier entries and decodeTypeNode bounds nesting inside one entry.
func (r *typeResolver) resolveInterned(idx, hops int) *typeNode {
	if r.memo == nil {
		r.memo = make([]*typeNode, len(r.tables.internedTypes))
		r.resolving = make([]bool, len(r.tables.internedTypes))
	}
	if r.memo[idx] != nil {
		return r.memo[idx]
	}
	if r.resolving[idx] {
		return &typeNode{bad: true}
	}
	r.resolving[idx] = true
	target := decodeTypeNode(r.tables.internedTypes[idx], r.tables, 0)
	var out *typeNode
	if target.interned > 0 && target.interned-1 >= idx {
		out = &typeNode{bad: true}
	} else {
		out = r.resolve(target, 0, hops)
	}
	r.resolving[idx] = false
	r.memo[idx] = out
	return out
}
