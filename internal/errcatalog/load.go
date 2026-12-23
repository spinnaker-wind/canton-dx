// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package errcatalog

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Limits of the YAML node pass. They mirror the scenario loader's
// pattern (maxYAMLDepth, maxYAMLNodes in internal/scenario/yaml.go) with
// values sized for this format.
const (
	// maxYAMLDepth is the deepest a node may sit, counted as the number of
	// nodes on its path with the root mapping at level 1. Unit: levels.
	// The format nests 5 levels (root, entries list, entry, value list,
	// item), so 8 leaves slack without letting hostile input recurse.
	maxYAMLDepth = 8

	// maxYAMLNodes is the most nodes (mappings, sequences, scalars and
	// mapping keys) one catalog may hold. Unit: nodes. The real catalog
	// holds under 500; 30 entries (product v0.2) stay under 2,000.
	maxYAMLNodes = 5000

	// supportedVersion is the only value of the top-level "version" key.
	supportedVersion = 1
)

// Sentinel errors of [Load]. Each is wrapped in an [*Error] whose Detail
// is at most an entry number, a field name or a line number. None carries
// catalog text. Every one means the catalog is malformed and cdx must not
// use it.
var (
	// ErrTooLarge is returned for a catalog over [MaxCatalogBytes].
	ErrTooLarge = errors.New("errcatalog: catalog is too large")

	// ErrEncoding is returned for a byte that is not printable ASCII, a
	// line feed or a carriage return: NUL, another control byte (so ANSI
	// escapes), a tab, DEL, a byte order mark, invalid UTF-8, or any
	// non-ASCII text.
	ErrEncoding = errors.New("errcatalog: catalog is not plain ASCII text")

	// ErrEmpty is returned when the input holds no YAML document.
	ErrEmpty = errors.New("errcatalog: catalog is empty")

	// ErrUnparsable is returned for a YAML syntax error or a parser panic.
	// The parser's own message is dropped because it can quote input.
	ErrUnparsable = errors.New("errcatalog: YAML could not be parsed")

	// ErrMultipleDocuments is returned when a second YAML document
	// follows the first, even an empty or a malformed one.
	ErrMultipleDocuments = errors.New("errcatalog: more than one YAML document")

	// ErrAnchor is returned for any anchor (&name).
	ErrAnchor = errors.New("errcatalog: YAML anchors are not allowed")

	// ErrAlias is returned for an alias node (*name). Through [Load] the
	// anchor it points at is reported first (as [ErrAnchor]); ErrAlias is
	// defense in depth for a hand-built tree.
	ErrAlias = errors.New("errcatalog: YAML aliases are not allowed")

	// ErrMergeKey is returned for a << merge key or value.
	ErrMergeKey = errors.New("errcatalog: YAML merge keys are not allowed")

	// ErrExplicitTag is returned for any explicit tag (!!str, !!binary,
	// !custom).
	ErrExplicitTag = errors.New("errcatalog: explicit YAML tags are not allowed")

	// ErrTooDeep is returned for a node deeper than 8 levels.
	ErrTooDeep = errors.New("errcatalog: YAML nesting is too deep")

	// ErrTooManyNodes is returned for more than 5,000 nodes.
	ErrTooManyNodes = errors.New("errcatalog: YAML document has too many nodes")

	// ErrUnknownField is returned for a mapping key the format does not
	// define at that position.
	ErrUnknownField = errors.New("errcatalog: unknown YAML key")

	// ErrDuplicateKey is returned when a mapping repeats a key.
	ErrDuplicateKey = errors.New("errcatalog: duplicate YAML key")

	// ErrInvalidValue is returned when a node has the wrong shape or
	// type: a null, a scalar of the wrong type, a mapping where a list is
	// expected, a non-string key, or a missing required key.
	ErrInvalidValue = errors.New("errcatalog: invalid YAML value")

	// ErrBadVersion is returned when "version" is not 1.
	ErrBadVersion = errors.New("errcatalog: unsupported catalog version")

	// ErrInvalidEntry is returned when an entry breaks a field rule: an
	// empty or over-long text, a character outside printable ASCII, a bad
	// code, category or URL, or a Canton category that disagrees with its
	// id or gRPC status.
	ErrInvalidEntry = errors.New("errcatalog: invalid catalog entry")

	// ErrDuplicateCode is returned when two entries share a code.
	ErrDuplicateCode = errors.New("errcatalog: duplicate error code")

	// ErrDuplicateSignal is returned when a signal phrase appears twice,
	// in one entry or two.
	ErrDuplicateSignal = errors.New("errcatalog: duplicate signal phrase")

	// ErrTooManyEntries is returned for more than [MaxEntries] entries.
	ErrTooManyEntries = errors.New("errcatalog: too many catalog entries")
)

// fieldKind says what node shape a key's value must have.
type fieldKind int

const (
	// kindString is a scalar the YAML parser resolves to a string.
	kindString fieldKind = iota
	// kindInt is a scalar the YAML parser resolves to an integer.
	kindInt
	// kindList is a sequence whose items are all string scalars.
	kindList
	// kindEntries is the sequence of entry mappings (only "errors").
	kindEntries
)

// rootFields are the only keys of the top-level mapping (default deny).
var rootFields = map[string]fieldKind{"version": kindInt, "errors": kindEntries}

// entryFields are the only keys of an entry mapping (default deny). The
// keys match the yaml tags of [Entry]; a test compares the two.
var entryFields = map[string]fieldKind{
	"code": kindString, "category": kindString, "canton_category": kindString,
	"canton_category_id": kindInt, "grpc_status": kindString,
	"summary": kindString, "cause": kindString, "remediation": kindList,
	"docs_url": kindString, "source_url": kindString,
	"signals": kindList, "corpus": kindList,
}

// requiredFields are the entry keys that must be present. signals and
// corpus may be left out.
var requiredFields = []string{
	"code", "category", "canton_category", "canton_category_id", "grpc_status",
	"summary", "cause", "remediation", "docs_url", "source_url",
}

// fileDoc is the typed decode target of a catalog file. Its yaml tags are
// the root keys.
type fileDoc struct {
	// Version is the format version; only 1 is accepted.
	Version int `yaml:"version"`
	// Errors are the entries, in file order.
	Errors []Entry `yaml:"errors"`
}

// Load parses and validates a catalog under the rules in the package
// comment and returns it, or an [*Error] (never a partial catalog).
//
// data is the catalog text: ASCII YAML of at most [MaxCatalogBytes]
// bytes. Load does not keep or modify data.
//
// A panic inside the parse is recovered and returned as [ErrUnparsable],
// because an unrecovered panic would end the process with status 2.
func Load(data []byte) (*Catalog, error) {
	return loadGuarded(load, data)
}

// loadGuarded runs load and turns a panic into [ErrUnparsable]. The real
// work stays in a function without recover so a fuzz target can call it
// directly and still see a panic as a failure.
//
// load is the unguarded loader, normally [load].
//
// data is passed to load unchanged. The recovered panic value is dropped
// because it may quote input.
func loadGuarded(load func([]byte) (*Catalog, error), data []byte) (cat *Catalog, err error) {
	defer func() {
		if recover() != nil {
			cat, err = nil, &Error{Err: ErrUnparsable}
		}
	}()
	return load(data)
}

// load is the unguarded body of [Load]. Stages, in order, each on the same
// bytes so nothing hostile reaches a later stage: byte check, node pass,
// strict typed decode, entry validation, cross-entry checks.
func load(data []byte) (*Catalog, error) {
	// The cap is checked here too, so Load called directly is bounded.
	if len(data) > MaxCatalogBytes {
		return nil, &Error{Err: ErrTooLarge}
	}
	if err := checkBytes(data); err != nil {
		return nil, err
	}
	// tree is the whole input as one document node from the node pass.
	var tree yaml.Node
	if err := decodeOne(data, &tree, ErrUnparsable); err != nil {
		return nil, err
	}
	// The root of the format is always a mapping.
	if tree.Kind != yaml.DocumentNode || len(tree.Content) != 1 || tree.Content[0].Kind != yaml.MappingNode {
		return nil, &Error{Err: ErrInvalidValue}
	}
	if err := (&walker{}).root(tree.Content[0]); err != nil {
		return nil, err
	}
	// raw is the strict typed decode, made only after the node pass
	// accepted the same bytes.
	var raw fileDoc
	if err := decodeOne(data, &raw, ErrInvalidValue); err != nil {
		return nil, err
	}
	return build(raw)
}

// checkBytes refuses any byte that is not printable ASCII (0x20-0x7E), a
// line feed or a carriage return. That one rule covers NUL, every other C0
// control (including ESC, so ANSI escape sequences), a tab, DEL, every C1
// control, bidi controls, a byte order mark and invalid UTF-8, because all
// of those need a byte below 0x20 or above 0x7E.
func checkBytes(data []byte) error {
	for _, b := range data {
		if b == '\n' || b == '\r' || (b >= 0x20 && b <= 0x7e) {
			continue
		}
		return &Error{Err: ErrEncoding}
	}
	return nil
}

// decodeOne decodes the first YAML document of data into v with a fresh
// decoder, then requires the stream to end, so a second document cannot
// hide behind a valid first one.
//
// v is a *yaml.Node for the node pass or a *fileDoc for the typed pass.
// fail is the sentinel for a failed first decode: [ErrUnparsable] for the
// node pass (syntax) and [ErrInvalidValue] for the typed pass (shape).
func decodeOne(data []byte, v any, fail error) error {
	// KnownFields refuses a key with no struct field in the typed pass;
	// it has no effect on a yaml.Node target.
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); errors.Is(err, io.EOF) {
		return &Error{Err: ErrEmpty}
	} else if err != nil {
		return &Error{Err: fail}
	}
	// extra receives a second document, if any. A null second document
	// decodes without error, so only io.EOF passes.
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return &Error{Err: ErrMultipleDocuments}
	}
	return nil
}

// lineErr wraps sentinel in an [*Error] whose Detail is the node's source
// line, the only input-derived fact an error may carry.
func lineErr(sentinel error, n *yaml.Node) error {
	if n == nil || n.Line <= 0 {
		return &Error{Err: sentinel}
	}
	return &Error{Err: sentinel, Detail: fmt.Sprintf("line %d", n.Line)}
}

// walker is the node pass over one parsed tree. The zero value is ready
// for one walk; it is not safe for concurrent use.
type walker struct {
	// nodes counts the nodes entered so far, keys included. It only grows,
	// and the walk stops with [ErrTooManyNodes] past maxYAMLNodes.
	nodes int
}

// enter applies the checks every node must pass, before anything is read
// from it: depth, node budget, alias, anchor, explicit tag, merge key and
// null. It never follows an alias, so a self-referencing anchor cannot
// loop, and it checks depth before the caller descends, so recursion never
// passes maxYAMLDepth+1 frames.
//
// n is the node to check, depth its level (root mapping at 1).
func (w *walker) enter(n *yaml.Node, depth int) error {
	w.nodes++
	switch {
	case depth > maxYAMLDepth:
		return lineErr(ErrTooDeep, n)
	case w.nodes > maxYAMLNodes:
		return lineErr(ErrTooManyNodes, n)
	case n.Kind == yaml.AliasNode:
		return lineErr(ErrAlias, n)
	case n.Anchor != "":
		return lineErr(ErrAnchor, n)
	// The parser sets TaggedStyle for every explicit tag except the bare
	// non-specific "!", which it resolves like an untagged node, so that
	// form cannot change a type.
	case n.Style&yaml.TaggedStyle != 0:
		return lineErr(ErrExplicitTag, n)
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!merge":
		return lineErr(ErrMergeKey, n)
	// A null would silently become an empty string or list.
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null":
		return lineErr(ErrInvalidValue, n)
	case n.Kind != yaml.ScalarNode && n.Kind != yaml.MappingNode && n.Kind != yaml.SequenceNode:
		return lineErr(ErrUnparsable, n)
	}
	return nil
}

// root walks the top-level mapping (level 1).
func (w *walker) root(n *yaml.Node) error {
	if err := w.enter(n, 1); err != nil {
		return err
	}
	return w.mapping(n, 1, rootFields, []string{"version", "errors"}, func(key string, v *yaml.Node, depth int) error {
		if rootFields[key] == kindEntries {
			return w.entries(v, depth)
		}
		return w.scalar(v, depth, kindInt)
	})
}

// entries walks the sequence of entry mappings.
func (w *walker) entries(n *yaml.Node, depth int) error {
	if err := w.enter(n, depth); err != nil {
		return err
	}
	if n.Kind != yaml.SequenceNode {
		return lineErr(ErrInvalidValue, n)
	}
	for _, c := range n.Content {
		if err := w.enter(c, depth+1); err != nil {
			return err
		}
		if c.Kind != yaml.MappingNode {
			return lineErr(ErrInvalidValue, c)
		}
		err := w.mapping(c, depth+1, entryFields, requiredFields, func(key string, v *yaml.Node, d int) error {
			if entryFields[key] == kindList {
				return w.list(v, d)
			}
			return w.scalar(v, d, entryFields[key])
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// mapping checks a mapping node's keys and hands each value to value. Each
// key must be an untagged string scalar, unique in the mapping and on the
// allowed list; every key in required must be present.
//
// n is the mapping, already passed through enter at level depth. Keys and
// values sit at depth+1.
func (w *walker) mapping(n *yaml.Node, depth int, allowed map[string]fieldKind, required []string, value func(key string, v *yaml.Node, depth int) error) error {
	// seen holds the keys already met in n, to find repeats.
	seen := make(map[string]bool, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if err := w.enter(k, depth+1); err != nil {
			return err
		}
		switch {
		case k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str":
			return lineErr(ErrInvalidValue, k)
		case seen[k.Value]:
			return lineErr(ErrDuplicateKey, k)
		}
		if _, ok := allowed[k.Value]; !ok {
			return lineErr(ErrUnknownField, k)
		}
		seen[k.Value] = true
		if err := value(k.Value, v, depth+1); err != nil {
			return err
		}
	}
	for _, r := range required {
		if !seen[r] {
			return lineErr(ErrInvalidValue, n)
		}
	}
	return nil
}

// scalar checks a value that must be a scalar of the given kind.
func (w *walker) scalar(n *yaml.Node, depth int, kind fieldKind) error {
	if err := w.enter(n, depth); err != nil {
		return err
	}
	want := "!!str"
	if kind == kindInt {
		want = "!!int"
	}
	if n.Kind != yaml.ScalarNode || n.ShortTag() != want {
		return lineErr(ErrInvalidValue, n)
	}
	return nil
}

// list checks a value that must be a sequence of string scalars.
func (w *walker) list(n *yaml.Node, depth int) error {
	if err := w.enter(n, depth); err != nil {
		return err
	}
	if n.Kind != yaml.SequenceNode {
		return lineErr(ErrInvalidValue, n)
	}
	for _, c := range n.Content {
		if err := w.scalar(c, depth+1, kindString); err != nil {
			return err
		}
	}
	return nil
}

// Field patterns and limits. The patterns are constants compiled once; Go
// regular expressions run in time linear in the input, and they only ever
// see catalog text that is already capped.
var (
	// codePattern is the shape of a Canton error id.
	codePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{2,63}$`)
	// corpusPattern is the shape of a corpus case directory name.
	corpusPattern = regexp.MustCompile(`^c[0-9]{2}-[a-z0-9]+(-[a-z0-9]+)*$`)
)

// Text limits, in characters (all text is ASCII, so bytes equal
// characters).
const (
	maxSummary     = 200
	maxCause       = 600
	maxRemediation = 300
	maxItems       = 6
	maxSignals     = 5
	maxCorpus      = 5
	maxCorpusName  = 64
	minSignal      = 12
	maxSignal      = 120
	maxURL         = 300
)

// cantonCategories is the table of Canton ErrorCategory values this
// format knows, copied from ErrorCategory.scala of the pinned Canton
// release: name to numeric id and gRPC status. An entry's canton_category,
// canton_category_id and grpc_status must agree with one row, which
// catches a typo in any of the three.
var cantonCategories = map[string]struct {
	id   int
	grpc string
}{
	"TransientServerFailure":                          {1, "UNAVAILABLE"},
	"ContentionOnSharedResources":                     {2, "ABORTED"},
	"DeadlineExceededRequestStateUnknown":             {3, "DEADLINE_EXCEEDED"},
	"SystemInternalAssumptionViolated":                {4, "INTERNAL"},
	"SecurityAlert":                                   {5, "INVALID_ARGUMENT"},
	"UnredactedSecurityAlert":                         {5, "INVALID_ARGUMENT"},
	"AuthInterceptorInvalidAuthenticationCredentials": {6, "UNAUTHENTICATED"},
	"InsufficientPermission":                          {7, "PERMISSION_DENIED"},
	"InvalidIndependentOfSystemState":                 {8, "INVALID_ARGUMENT"},
	"InvalidGivenCurrentSystemStateOther":             {9, "FAILED_PRECONDITION"},
	"InvalidGivenCurrentSystemStateResourceExists":    {10, "ALREADY_EXISTS"},
	"InvalidGivenCurrentSystemStateResourceMissing":   {11, "NOT_FOUND"},
	"InvalidGivenCurrentSystemStateSeekAfterEnd":      {12, "OUT_OF_RANGE"},
	"InternalUnsupportedOperation":                    {14, "UNIMPLEMENTED"},
}

// urlHosts is the https allowlist for docs_url and source_url: host to
// the path prefix every URL on that host must start with. URLs are static
// text that cdx prints and never fetches.
var urlHosts = map[string]string{
	"docs.canton.network": "/",
	"github.com":          "/digital-asset/",
}

// fieldErr builds the Detail-only error for a bad field of entry i
// (zero based; shown one based, as a person counts).
func fieldErr(sentinel error, i int, field string) error {
	return &Error{Err: sentinel, Detail: fmt.Sprintf("entry %d: field %s", i+1, field)}
}

// printable reports whether s is non-empty (when need is true), at most
// limit characters, free of leading and trailing space, and made only of
// printable ASCII (0x20 to 0x7E). Anything else, including a control
// character a YAML escape such as "\x1b" produced, is false.
func printable(s string, limit int, need bool) bool {
	if (need && s == "") || len(s) > limit || s != strings.TrimSpace(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// validURL reports whether raw is an https URL on an allowlisted host: no
// credentials, port, query, fragment, percent escape or dot segment, and
// a path made of letters, digits and . _ - / only, under the host's
// required prefix. It parses by hand so this package needs no URL
// package.
func validURL(raw string) bool {
	const scheme = "https://"
	if !printable(raw, maxURL, true) || !strings.HasPrefix(raw, scheme) {
		return false
	}
	rest := raw[len(scheme):]
	host, path, found := strings.Cut(rest, "/")
	if !found {
		return false
	}
	path = "/" + path
	prefix, ok := urlHosts[host]
	if !ok || !strings.HasPrefix(path, prefix) {
		return false
	}
	for i := 0; i < len(path); i++ {
		if !isPathByte(path[i]) {
			return false
		}
	}
	return !strings.Contains(path, "..") && !strings.Contains(path, "//")
}

// isPathByte reports whether c may appear in the path of an allowlisted
// URL: a letter, a digit, or one of . _ - /.
func isPathByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return c == '.' || c == '_' || c == '-' || c == '/'
}

// validateEntry applies the per field rules to entry i.
func validateEntry(i int, e Entry) error {
	switch {
	case !codePattern.MatchString(e.Code):
		return fieldErr(ErrInvalidEntry, i, "code")
	case !slices.Contains(categories, e.Category):
		return fieldErr(ErrInvalidEntry, i, "category")
	case !printable(e.Summary, maxSummary, true):
		return fieldErr(ErrInvalidEntry, i, "summary")
	case !printable(e.Cause, maxCause, true):
		return fieldErr(ErrInvalidEntry, i, "cause")
	case !validURL(e.DocsURL):
		return fieldErr(ErrInvalidEntry, i, "docs_url")
	case !validURL(e.SourceURL):
		return fieldErr(ErrInvalidEntry, i, "source_url")
	}
	cc, ok := cantonCategories[e.CantonCategory]
	switch {
	case !ok:
		return fieldErr(ErrInvalidEntry, i, "canton_category")
	case cc.id != e.CantonCategoryID:
		return fieldErr(ErrInvalidEntry, i, "canton_category_id")
	case cc.grpc != e.GRPCStatus:
		return fieldErr(ErrInvalidEntry, i, "grpc_status")
	case len(e.Remediation) < 1 || len(e.Remediation) > maxItems:
		return fieldErr(ErrInvalidEntry, i, "remediation")
	case len(e.Signals) > maxSignals:
		return fieldErr(ErrInvalidEntry, i, "signals")
	case len(e.Corpus) > maxCorpus:
		return fieldErr(ErrInvalidEntry, i, "corpus")
	}
	for _, r := range e.Remediation {
		if !printable(r, maxRemediation, true) {
			return fieldErr(ErrInvalidEntry, i, "remediation")
		}
	}
	for _, s := range e.Signals {
		if len(s) < minSignal || !printable(s, maxSignal, true) {
			return fieldErr(ErrInvalidEntry, i, "signals")
		}
	}
	for j, c := range e.Corpus {
		if len(c) > maxCorpusName || !corpusPattern.MatchString(c) || slices.Contains(e.Corpus[:j], c) {
			return fieldErr(ErrInvalidEntry, i, "corpus")
		}
	}
	return nil
}

// build validates the typed document and assembles the [Catalog]: the
// version, the entry count, every entry, then the cross-entry rules
// (unique codes and signal phrases).
func build(raw fileDoc) (*Catalog, error) {
	switch {
	case raw.Version != supportedVersion:
		return nil, &Error{Err: ErrBadVersion}
	case len(raw.Errors) == 0:
		return nil, &Error{Err: ErrInvalidValue, Detail: "no entries"}
	case len(raw.Errors) > MaxEntries:
		return nil, &Error{Err: ErrTooManyEntries}
	}
	c := &Catalog{entries: make([]Entry, 0, len(raw.Errors)), byCode: make(map[string]int, len(raw.Errors))}
	// seenSignal holds the signal phrases met so far.
	seenSignal := make(map[string]bool)
	for i, e := range raw.Errors {
		if err := validateEntry(i, e); err != nil {
			return nil, err
		}
		if _, dup := c.byCode[e.Code]; dup {
			return nil, fieldErr(ErrDuplicateCode, i, "code")
		}
		c.byCode[e.Code] = len(c.entries)
		for _, s := range e.Signals {
			if seenSignal[s] {
				return nil, fieldErr(ErrDuplicateSignal, i, "signals")
			}
			seenSignal[s] = true
			c.signals = append(c.signals, signalRef{phrase: s, index: len(c.entries)})
		}
		c.entries = append(c.entries, e.clone())
	}
	return c, nil
}
