// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package errcatalog

import (
	_ "embed" // required by the go:embed directive below.
	"slices"
	"sync"
)

// embeddedYAML is the text of catalog.yaml, compiled into the binary.
// Nothing writes to it; Embedded parses it once.
//
//go:embed catalog.yaml
var embeddedYAML []byte

// Limits of the catalog format. Each is a hard cap: a value over it makes
// [Load] fail closed.
const (
	// MaxCatalogBytes is the largest catalog accepted, in bytes. It is the
	// same 256 KiB as SPEC maxScenarioBytes. The real catalog is about 14
	// KiB; raising the cap lets one input cost more memory and time.
	MaxCatalogBytes = 256 << 10

	// MaxInputBytes is the largest raw text [Catalog.Match] accepts, in
	// bytes (M-4 item 2: the same 256 KiB cap as scenario files).
	MaxInputBytes = 256 << 10

	// MaxEntries is the most entries a catalog may hold. Product v0.1.0
	// ships 10 and v0.2 plans about 30, so 100 leaves room and bounds the
	// lookup tables.
	MaxEntries = 100

	// MaxDisplayChars is the longest code [DisplayCode] shows, in
	// characters before quoting (M-4 item 3).
	MaxDisplayChars = 128
)

// Category is a cdx error category, the "category" of SPEC section 9.
type Category string

// The cdx error categories of SPEC section 9, in the order the SPEC
// lists them. A catalog entry must use one of them.
const (
	CategoryInput          Category = "input"
	CategoryEnvironment    Category = "environment"
	CategoryAuthorization  Category = "authorization"
	CategoryContention     Category = "contention"
	CategoryNotFound       Category = "not_found"
	CategoryInterpretation Category = "interpretation"
	CategoryPolicy         Category = "policy"
	CategoryInternal       Category = "internal"
)

// categories is the closed set of valid [Category] values.
var categories = []Category{
	CategoryInput, CategoryEnvironment, CategoryAuthorization, CategoryContention,
	CategoryNotFound, CategoryInterpretation, CategoryPolicy, CategoryInternal,
}

// Categories returns the valid cdx categories in SPEC order. The result is
// a fresh slice the caller may change.
func Categories() []Category { return slices.Clone(categories) }

// Entry is one catalog entry: everything cdx shows for one Canton error
// code. All strings are printable ASCII (0x20 to 0x7E), single line and
// without leading or trailing space; the loader enforces it, so an Entry
// is safe to print.
//
// The yaml tags are the keys of catalog.yaml.
type Entry struct {
	// Code is the Canton error id and the lookup key, for example
	// "CONTRACT_NOT_FOUND". Pattern ^[A-Z][A-Z0-9_]{2,63}$.
	Code string `yaml:"code"`

	// Category is the cdx category (SPEC section 9). One of [Categories].
	Category Category `yaml:"category"`

	// CantonCategory is the name of the Canton ErrorCategory of the code,
	// for example "InvalidGivenCurrentSystemStateResourceMissing".
	CantonCategory string `yaml:"canton_category"`

	// CantonCategoryID is the numeric id of that Canton category (11 for
	// the example). It travels in the "errorCategory" field of a
	// JsCantonError, and the loader checks it against CantonCategory.
	CantonCategoryID int `yaml:"canton_category_id"`

	// GRPCStatus is the gRPC status name Canton maps the category to, for
	// example "NOT_FOUND". The loader checks it against CantonCategory.
	GRPCStatus string `yaml:"grpc_status"`

	// Summary is the one line explanation, at most 200 characters.
	Summary string `yaml:"summary"`

	// Cause is the likely Daml or system cause, at most 600 characters.
	Cause string `yaml:"cause"`

	// Remediation lists what to try, in order: 1 to 6 items of at most 300
	// characters.
	Remediation []string `yaml:"remediation"`

	// DocsURL is a link to the Canton documentation. It is static text,
	// validated against an https host allowlist at load time, and never
	// fetched.
	DocsURL string `yaml:"docs_url"`

	// SourceURL is a link to the Canton source file that defines the code,
	// at the pinned release tag. Same rules as DocsURL.
	SourceURL string `yaml:"source_url"`

	// Signals are literal phrases (12 to 120 characters, case sensitive)
	// that identify the code in raw server text when the code itself is
	// missing. They are never patterns and are unique across the catalog.
	// May be empty.
	Signals []string `yaml:"signals"`

	// Corpus names corpus/<name> cases of this repository that show the
	// code, for example "c05-divulgence". May be empty.
	Corpus []string `yaml:"corpus"`
}

// clone returns a copy of e that shares no slice with it, so a caller can
// never change the catalog through a returned Entry.
func (e Entry) clone() Entry {
	e.Remediation = slices.Clone(e.Remediation)
	e.Signals = slices.Clone(e.Signals)
	e.Corpus = slices.Clone(e.Corpus)
	return e
}

// signalRef points a signal phrase at the entry that owns it.
type signalRef struct {
	// phrase is the literal text to search for.
	phrase string
	// index is the position of the owning entry in Catalog.entries.
	index int
}

// Catalog is a loaded, validated, immutable error catalog. It is safe for
// concurrent use: nothing changes it after [Load] returns, and every
// method that returns an [Entry] returns a copy.
type Catalog struct {
	// entries are the validated entries in file order.
	entries []Entry
	// byCode maps a code to its position in entries.
	byCode map[string]int
	// signals lists every signal phrase of every entry.
	signals []signalRef
}

// Len returns the number of entries.
func (c *Catalog) Len() int { return len(c.entries) }

// Entries returns a copy of every entry, in file order.
func (c *Catalog) Entries() []Entry {
	out := make([]Entry, len(c.entries))
	for i, e := range c.entries {
		out[i] = e.clone()
	}
	return out
}

// Codes returns every code, in file order.
func (c *Catalog) Codes() []string {
	out := make([]string, len(c.entries))
	for i, e := range c.entries {
		out[i] = e.Code
	}
	return out
}

// embedded holds the one parse of the embedded catalog.
var embedded struct {
	once sync.Once
	cat  *Catalog
	err  error
}

// Embedded returns the catalog compiled into the binary (catalog.yaml in
// this directory). It parses once; later calls return the same value. The
// error is nil unless the binary was built with a broken catalog, which
// TestEmbeddedCatalog keeps from happening; callers must still treat it
// as an internal error (exit code 2 territory), never as bad user input.
func Embedded() (*Catalog, error) {
	embedded.once.Do(func() {
		embedded.cat, embedded.err = Load(embeddedYAML)
	})
	if embedded.err != nil {
		return nil, embedded.err
	}
	return embedded.cat, nil
}

// Error is the error type of this package. Err is one of the sentinels
// in load.go or match.go. Detail is at most an entry number, a field name
// or a line number, never catalog or input text, so an Error is safe to
// print.
type Error struct {
	// Err classifies the failure; test it with errors.Is.
	Err error
	// Detail locates the failure, for example "entry 3: field summary" or
	// "line 12". May be empty.
	Detail string
}

// Error implements error.
func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Err.Error()
	}
	return e.Err.Error() + ": " + e.Detail
}

// Unwrap lets errors.Is and errors.As see the sentinel.
func (e *Error) Unwrap() error { return e.Err }
