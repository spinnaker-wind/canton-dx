// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
)

// This file is the strict report reader used by the read-only MCP server
// (milestone M4, slice S4, tool cdx_inspect_step). It is the only place that
// parses a report FILE, which is untrusted input: a report can be written by
// anyone who can write into the workspace, and its text reaches an AI agent.
//
// Design in one paragraph for a beginner. The usual way to read JSON in Go
// is to decode it into a struct or into the empty interface and then look at
// the result. This reader never does that. It walks the document one token
// at a time (a token is one of: an opening or closing bracket, a key, a
// string, a number, true, false, null) and keeps only what the MCP tool
// is allowed to show: identifiers, small closed-vocabulary words, counts, and
// for the free-form parts (the assertion "evidence" value, the step
// "normalizedTree", "costEstimation", and each observed event) a type tag
// plus a few named keys. Everything else is read past and counted, never kept.
// Because nothing free-form is ever built into a Go value, a hostile report
// cannot make the server hold, copy or print its content, and every
// resource limit is enforced while walking, before memory is committed.
//
// What the reader enforces, with the error each failure gives:
//
//   - the input is at most [MaxReportBytes] bytes ([ErrReadTooLarge]);
//   - the text is JSON: bad syntax, empty input, or data after the top-level
//     object ([ErrReadParse]);
//   - the top level is an object that follows schemas/report.v1.json: the
//     schema and sensitivity constants, the required keys, no unknown key
//     where the schema forbids one, the closed enumerations (tier, outcome,
//     teardown), the types, no duplicate key in any structured object, no
//     duplicate step id, and every observed party declared ([ErrReadSchema]);
//   - the limits: steps, assertions, parties, events per party per step,
//     nesting depth ([MaxDepth]), the length of any one string
//     ([MaxFieldBytes]; the source text of a number counts as a string),
//     and the number of free-form nodes
//     ([MaxTreeNodes]) ([ErrReadLimit]).
//
// An error message never contains a byte of the input: it carries a fixed
// kind and a location made of fixed labels and indices ("steps[3].id").

// Report-reader limits and sentinel errors. The constants are the contract
// of the MCP tool (design note section 11.3); [Limits] lets tests use small
// ones.
const (
	// MaxReportBytes is the largest report accepted, in bytes (8 MiB; the
	// same value as the default policy limit maxReportBytes).
	MaxReportBytes = 8 << 20
	// MaxDepth is the deepest nesting of arrays and objects accepted. The
	// top-level object is depth 1.
	MaxDepth = 32
	// MaxEventsPerParty is the most observed events accepted for one party
	// in one step.
	MaxEventsPerParty = 10000
)

// Sentinel errors of the reader. Test with [errors.Is]; the MCP tool maps
// them to CDX-E-MCP-PARSE, -SCHEMA, -LIMIT and -TOO-LARGE.
var (
	// ErrReadParse: the bytes are not one JSON value, or have data after it.
	ErrReadParse = errors.New("artifact: report is not valid JSON")
	// ErrReadSchema: valid JSON that is not a cdx.report.v1 report.
	ErrReadSchema = errors.New("artifact: report does not follow the report schema")
	// ErrReadLimit: a structural limit was exceeded.
	ErrReadLimit = errors.New("artifact: report exceeds a structural limit")
	// ErrReadTooLarge: the input is over the byte limit.
	ErrReadTooLarge = errors.New("artifact: report exceeds the byte limit")
)

// Limits are the caps the reader enforces. [DefaultLimits] is production;
// tests pass smaller values to reach each cap with a tiny document.
type Limits struct {
	// Bytes is the input cap in bytes.
	Bytes int
	// Steps, Assertions and Parties cap the number of entries of the three
	// top-level collections (and of the per-step byParty maps and the
	// informee and witness lists, which are bounded by Parties).
	Steps, Assertions, Parties int
	// Depth is the nesting cap (top-level object = 1).
	Depth int
	// StringBytes caps one string, key or value, and the source text of
	// one number, in bytes.
	StringBytes int
	// Events caps the events of one party in one step.
	Events int
	// Nodes caps the free-form values (every value inside evidence,
	// normalizedTree, costEstimation and observed events) in the whole
	// report.
	Nodes int
}

// DefaultLimits returns the production limits: the Max constants of this
// package.
func DefaultLimits() Limits {
	return Limits{
		Bytes: MaxReportBytes, Steps: MaxSteps, Assertions: MaxAssertions, Parties: MaxParties,
		Depth: MaxDepth, StringBytes: MaxFieldBytes, Events: MaxEventsPerParty, Nodes: MaxTreeNodes,
	}
}

// readError is the error type of the reader. kind is one of the four
// sentinels; where is a fixed label with indices only, never input text.
type readError struct {
	kind  error
	where string
}

func (e *readError) Error() string { return e.kind.Error() + " (" + e.where + ")" }
func (e *readError) Unwrap() error { return e.kind }

// Event kinds of [EventView.Kind] (decision M4S4-D-eventkinds). Only the
// shapes the repository itself defines are recognized; there is no
// "archived" kind, because the JSON Ledger API v2 records an archive as an
// exercised event with consuming true (internal/runner/diff.go), and no
// report the repository writes carries a separate archive event.
const (
	// EventExercised is the ledger ExercisedEvent shape: "choice" and
	// "consuming" present, none of the created-only fields, a string
	// "contractId" and a long-form "templateId" (the shape
	// ProjectObservedEvent accepts).
	EventExercised = "exercised"
	// EventCreated is the ledger CreatedEvent shape only: a string
	// "contractId", a long-form "templateId", at least one created-only
	// field, no exercised field (the shape ProjectEvent accepts).
	EventCreated = "created"
	// EventUnknown is the normalized golden shape: a string "contractId"
	// and a string "template", with no "templateId", no created-only and no
	// exercised field. A normalized report writes created AND exercised
	// events in that shape (ProjectObservedEvent reduces both to
	// {contractId, template}; see the C-02 golden, whose ping and close
	// steps list the exercised contract), so the kind cannot be recovered
	// and is reported as the design note R21 fallback "unknown", never as
	// "created" (decision M4S4-D-normkind). Other keys are dropped and
	// counted (R21 leniency).
	EventUnknown = "unknown"
)

// createdOnly and exercisedOnly are the key names of project.go
// (createdOnlyFields, exercisedFields), repeated as a lookup.
func isCreatedOnlyKey(k string) bool {
	return k == "createdAt" || k == "createArgument" || k == "createdEventBlob"
}

func isExercisedKey(k string) bool {
	return k == "choice" || k == "choiceArgument" || k == "consuming" || k == "actingParties" || k == "exerciseResult"
}

// Evidence type tags of [EvidenceView.Tag].
const (
	TagAbsent  = "absent"
	TagNull    = "null"
	TagObject  = "object"
	TagArray   = "array"
	TagString  = "string"
	TagNumber  = "number"
	TagBoolean = "boolean"
)

// View is what the reader keeps of a report. It holds no free-form value.
// All strings are as in the file (not yet screened); the MCP layer applies
// the identifier grammars of design note section 6 before echoing any.
type View struct {
	// Teardown is the teardown reason code, or "" when absent (the reader
	// has already checked it against [TeardownCodes]).
	Teardown string
	// Meta holds the kept meta strings.
	Meta MetaView
	// Parties are the declared party names in file order.
	Parties []string
	// Steps are the steps in file order.
	Steps []StepView
	// Assertions are the assertions in file order.
	Assertions []AssertionView
	// Dropped counts the keys and entries that were read past and not kept
	// (offsets, update ids, payload trees, diff entries and so on).
	Dropped int
}

// MetaView is the kept part of the report meta.
type MetaView struct {
	Cdx, SDK, DPM string
	// Backend, Tier and EvidenceClass are required; Tier is T1, T2 or T3.
	Backend, Tier, EvidenceClass string
}

// StepView is one step.
type StepView struct {
	// ID and Status are the step id and status words, as in the file.
	ID, Status string
	// Informees and Witnesses are the derived party lists.
	Informees, Witnesses []string
	// Parties are the observed parties of this step, in file order.
	Parties []PartyEvents
}

// PartyEvents are the observed events of one party in one step.
type PartyEvents struct {
	Party  string
	Events []EventView
}

// EventView is one observed event reduced to what the tool shows.
type EventView struct {
	// Kind is one of the Event constants.
	Kind string
	// Template is the template as written in a normalized report, or the
	// "Module:Entity" form of a ledger templateId (package part removed).
	Template string
	// CID is the step-local contract number: 1 for the first distinct
	// contract id of the step, 2 for the next, and so on (every kept event
	// has one). The ledger contract id itself is not kept.
	CID int
}

// AssertionView is one assertion.
type AssertionView struct {
	// ID is the assertion id; Outcome is pass, fail or inconclusive.
	ID, Outcome string
	// Reason and Location are the strings of the file (reduced later).
	Reason, Location string
	// Evidence is the type tag and the few projectable keys.
	Evidence EvidenceView
}

// EvidenceView is the reduced evidence of an assertion.
type EvidenceView struct {
	// Tag is one of the Tag constants.
	Tag string
	// Party, Template, Derived and Observed are the string values of those
	// evidence keys when the value is a string, else "".
	Party, Template, Derived, Observed string
	// Visible is the value of the evidence key "visible" when it is a
	// boolean, else nil.
	Visible *bool
}

// Read reads a report with the production limits.
func Read(data []byte) (*View, error) { return ReadWith(data, DefaultLimits()) }

// ReadWith reads a report under the given limits. On any error the result
// is nil and the error wraps one of the four sentinels.
func ReadWith(data []byte, lim Limits) (*View, error) {
	if len(data) > lim.Bytes {
		return nil, &readError{ErrReadTooLarge, "report"}
	}
	s := &scanner{dec: json.NewDecoder(bytes.NewReader(data)), lim: lim}
	s.dec.UseNumber()
	v := &View{}
	first, err := s.next("report")
	if err != nil {
		return nil, err
	}
	if err := s.readReport(first, v); err != nil {
		return nil, err
	}
	// Only the end of input may follow the top-level object. A syntax error
	// and a second value are both "not one JSON value".
	if _, err := s.dec.Token(); !errors.Is(err, io.EOF) {
		return nil, &readError{ErrReadParse, "report: data after the top-level object"}
	}
	v.Dropped = s.dropped
	return v, nil
}

// scanner walks tokens. depth is the current nesting, nodes the free-form
// values seen so far, dropped the discarded keys and entries.
type scanner struct {
	dec     *json.Decoder
	lim     Limits
	depth   int
	nodes   int
	dropped int
}

func schemaErr(where string) error { return &readError{ErrReadSchema, where} }

// next returns the next token and enforces the depth and string caps.
func (s *scanner) next(where string) (json.Token, error) {
	t, err := s.dec.Token()
	if err != nil {
		return nil, &readError{ErrReadParse, where}
	}
	switch x := t.(type) {
	case json.Delim:
		if x == '{' || x == '[' {
			s.depth++
			if s.depth > s.lim.Depth {
				return nil, &readError{ErrReadLimit, where + ": nesting too deep"}
			}
		} else {
			s.depth--
		}
	case string:
		if len(x) > s.lim.StringBytes {
			return nil, &readError{ErrReadLimit, where + ": string too long"}
		}
	case json.Number:
		// UseNumber keeps a number as its source text, so a number is as
		// long as the digits that were written: the same cap applies
		// (M4-S4 follow-up, independent security review INFO; before it a 200,000-digit
		// number inside costEstimation was accepted, bounded only by the
		// 8 MiB input cap). The text is never kept or echoed.
		if len(x) > s.lim.StringBytes {
			return nil, &readError{ErrReadLimit, where + ": number too long"}
		}
	}
	return t, nil
}

// count adds one free-form value and enforces the node cap.
func (s *scanner) count(where string) error {
	s.nodes++
	if s.nodes > s.lim.Nodes {
		return &readError{ErrReadLimit, where + ": too many free-form values"}
	}
	return nil
}

// isDelim reports whether t is the delimiter d.
func isDelim(t json.Token, d json.Delim) bool {
	x, ok := t.(json.Delim)
	return ok && x == d
}

// skipFrom consumes the rest of the value whose first token t was already
// read, counting every value (not key) as a free-form node.
func (s *scanner) skipFrom(t json.Token, where string) error {
	if err := s.count(where); err != nil {
		return err
	}
	d, ok := t.(json.Delim)
	if !ok || (d != '{' && d != '[') {
		return nil
	}
	// stack holds one entry per open container: true for an object that
	// expects a key next, false otherwise. top-of-stack changes as values
	// complete.
	type frame struct{ obj, key bool }
	stack := []frame{{obj: d == '{', key: d == '{'}}
	for len(stack) > 0 {
		t, err := s.next(where)
		if err != nil {
			return err
		}
		top := &stack[len(stack)-1]
		if d, ok := t.(json.Delim); ok {
			if d == '{' || d == '[' {
				if err := s.count(where); err != nil {
					return err
				}
				top.key = false
				stack = append(stack, frame{obj: d == '{', key: d == '{'})
				continue
			}
			stack = stack[:len(stack)-1]
			if len(stack) > 0 && stack[len(stack)-1].obj {
				stack[len(stack)-1].key = true
			}
			continue
		}
		if top.obj && top.key {
			top.key = false // this token is a key, not a value
			continue
		}
		if err := s.count(where); err != nil {
			return err
		}
		if top.obj {
			top.key = true
		}
	}
	return nil
}

// skip reads and discards one value.
func (s *scanner) skip(where string) error {
	t, err := s.next(where)
	if err != nil {
		return err
	}
	return s.skipFrom(t, where)
}

// str reads one string value.
func (s *scanner) str(where string) (string, error) {
	t, err := s.next(where)
	if err != nil {
		return "", err
	}
	v, ok := t.(string)
	if !ok {
		return "", schemaErr(where + ": not a string")
	}
	return v, nil
}

// objectFrom parses an object whose first token t was already read. dup
// makes a repeated key a schema error. fn is called with each key and must
// consume exactly one value.
func (s *scanner) objectFrom(t json.Token, where string, dup bool, fn func(key string) error) error {
	if !isDelim(t, '{') {
		return schemaErr(where + ": not an object")
	}
	var seen map[string]bool
	if dup {
		seen = map[string]bool{}
	}
	for {
		t, err := s.next(where)
		if err != nil {
			return err
		}
		if isDelim(t, '}') {
			return nil
		}
		key, ok := t.(string)
		if !ok {
			return &readError{ErrReadParse, where}
		}
		if dup {
			if seen[key] {
				return schemaErr(where + ": duplicate key")
			}
			seen[key] = true
		}
		if err := fn(key); err != nil {
			return err
		}
	}
}

// object reads the next value as an object.
func (s *scanner) object(where string, dup bool, fn func(key string) error) error {
	t, err := s.next(where)
	if err != nil {
		return err
	}
	return s.objectFrom(t, where, dup, fn)
}

// array reads the next value as an array and calls fn with the first token
// of each element; fn must consume the whole element.
func (s *scanner) array(where string, fn func(i int, t json.Token) error) error {
	t, err := s.next(where)
	if err != nil {
		return err
	}
	if !isDelim(t, '[') {
		return schemaErr(where + ": not an array")
	}
	for i := 0; ; i++ {
		t, err := s.next(where)
		if err != nil {
			return err
		}
		if isDelim(t, ']') {
			return nil
		}
		if err := fn(i, t); err != nil {
			return err
		}
	}
}

// strArray reads an array of at most max strings.
func (s *scanner) strArray(where string, limit int) ([]string, error) {
	var out []string
	err := s.array(where, func(i int, t json.Token) error {
		if i >= limit {
			return &readError{ErrReadLimit, where + ": too many entries"}
		}
		v, ok := t.(string)
		if !ok {
			return schemaErr(where + ": entry is not a string")
		}
		out = append(out, v)
		return nil
	})
	return out, err
}

// strObject reads an object whose keys are all in allowed and whose values
// are strings; the values are discarded (counted as dropped).
func (s *scanner) strObject(where string, allowed ...string) error {
	return s.object(where, true, func(key string) error {
		if !slices.Contains(allowed, key) {
			return schemaErr(where + ": unknown key")
		}
		if _, err := s.str(where); err != nil {
			return err
		}
		s.dropped++
		return nil
	})
}

// readReport parses the top-level object into v.
func (s *scanner) readReport(first json.Token, v *View) error {
	var seen struct{ schema, sensitivity, meta, parties, steps, assertions bool }
	err := s.objectFrom(first, "report", true, func(key string) error {
		switch key {
		case "schema":
			x, err := s.str("schema")
			if err != nil {
				return err
			}
			if x != SchemaV1 {
				return schemaErr("schema: not cdx.report.v1")
			}
			seen.schema = true
		case "sensitivity":
			x, err := s.str("sensitivity")
			if err != nil {
				return err
			}
			if x != SensitivityCrossParty {
				return schemaErr("sensitivity: not cross-party")
			}
			seen.sensitivity = true
		case "teardown":
			x, err := s.str("teardown")
			if err != nil {
				return err
			}
			if !slices.Contains(TeardownCodes, x) {
				return schemaErr("teardown: unknown code")
			}
			v.Teardown = x
		case "meta":
			seen.meta = true
			return s.readMeta(&v.Meta)
		case "parties":
			seen.parties = true
			return s.readParties(v)
		case "steps":
			seen.steps = true
			return s.readSteps(v)
		case "assertions":
			seen.assertions = true
			return s.readAssertions(v)
		default:
			return schemaErr("report: unknown key")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !seen.schema || !seen.sensitivity || !seen.meta || !seen.parties || !seen.steps || !seen.assertions {
		return schemaErr("report: a required key is missing")
	}
	return s.crossCheck(v)
}

// crossCheck applies the rules that need the whole document: a step id is
// used once, and every observed party is declared.
func (s *scanner) crossCheck(v *View) error {
	ids := make(map[string]bool, len(v.Steps))
	for i, st := range v.Steps {
		if ids[st.ID] {
			return schemaErr("steps[" + strconv.Itoa(i) + "].id: duplicate step id")
		}
		ids[st.ID] = true
		for _, p := range st.Parties {
			if !slices.Contains(v.Parties, p.Party) {
				return schemaErr("steps[" + strconv.Itoa(i) + "].observed: party is not declared")
			}
		}
	}
	return nil
}

func (s *scanner) readMeta(m *MetaView) error {
	var haveBackend, haveTier, haveClass, haveScope bool
	// scope is the value of meta.claimsScope, checked for emptiness below.
	var scope string
	err := s.object("meta", true, func(key string) error {
		var dst *string
		switch key {
		case "cdx":
			dst = &m.Cdx
		case "sdk":
			dst = &m.SDK
		case "dpm":
			dst = &m.DPM
		case "backend":
			dst, haveBackend = &m.Backend, true
		case "tier":
			dst, haveTier = &m.Tier, true
		case "evidenceClass":
			dst, haveClass = &m.EvidenceClass, true
		case "claimsScope":
			// Required, then dropped: the result carries claims.Scope from
			// the binary instead (design note R11). The value is kept only
			// for the empty-value check below (M4-S11, independent security review S7 LOW-2).
			haveScope = true
			var err error
			if scope, err = s.str("meta.claimsScope"); err != nil {
				return err
			}
			s.dropped++
			return nil
		case "readInterval":
			s.dropped++
			return s.strObject("meta.readInterval", "before", "after")
		case "timestamps":
			s.dropped++
			return s.strObject("meta.timestamps", "started", "ended")
		default:
			return schemaErr("meta: unknown key")
		}
		x, err := s.str("meta")
		if err != nil {
			return err
		}
		*dst = x
		return nil
	})
	if err != nil {
		return err
	}
	if !haveBackend || !haveTier || !haveClass || !haveScope {
		return schemaErr("meta: a required key is missing")
	}
	if !slices.Contains(validTiers, m.Tier) {
		return schemaErr("meta.tier: not T1, T2 or T3")
	}
	// M4-S11, independent security review S7 LOW-2: a required meta string that is present
	// but empty is refused, as Write refuses it (checkMeta: backend and
	// evidenceClass must not be blank). Before this, a report with
	// "backend": "" was read as a valid view, which broke the FuzzRead
	// oracle (a view with an empty Meta.Backend).
	if m.Backend == "" {
		return schemaErr("meta.backend: empty")
	}
	if m.EvidenceClass == "" {
		return schemaErr("meta.evidenceClass: empty")
	}
	if scope == "" {
		return schemaErr("meta.claimsScope: empty")
	}
	return nil
}

func (s *scanner) readParties(v *View) error {
	return s.object("parties", true, func(key string) error {
		if len(v.Parties) >= s.lim.Parties {
			return &readError{ErrReadLimit, "parties: too many parties"}
		}
		if _, err := s.str("parties"); err != nil { // ledger hint: dropped
			return err
		}
		s.dropped++
		v.Parties = append(v.Parties, key)
		return nil
	})
}

func (s *scanner) readSteps(v *View) error {
	return s.array("steps", func(i int, t json.Token) error {
		if i >= s.lim.Steps {
			return &readError{ErrReadLimit, "steps: too many steps"}
		}
		st, err := s.readStep(t, "steps["+strconv.Itoa(i)+"]")
		if err != nil {
			return err
		}
		v.Steps = append(v.Steps, st)
		return nil
	})
}

func (s *scanner) readStep(t json.Token, where string) (StepView, error) {
	var st StepView
	var haveID, haveStatus bool
	cids := map[string]int{}
	err := s.objectFrom(t, where, true, func(key string) error {
		switch key {
		case "id":
			x, err := s.str(where + ".id")
			st.ID, haveID = x, true
			return err
		case "status":
			x, err := s.str(where + ".status")
			st.Status, haveStatus = x, true
			return err
		case "updateId", "duration":
			s.dropped++
			_, err := s.str(where + "." + key)
			return err
		case "normalizedTree", "costEstimation":
			s.dropped++
			return s.skip(where + "." + key)
		case "derived":
			return s.object(where+".derived", true, func(k string) error {
				var err error
				switch k {
				case "informees":
					st.Informees, err = s.strArray(where+".derived.informees", s.lim.Parties)
				case "witnesses":
					st.Witnesses, err = s.strArray(where+".derived.witnesses", s.lim.Parties)
				default:
					return schemaErr(where + ".derived: unknown key")
				}
				return err
			})
		case "observed":
			return s.readObserved(&st, cids, where+".observed")
		case "diff":
			return s.readDiff(where + ".diff")
		}
		return schemaErr(where + ": unknown key")
	})
	if err != nil {
		return st, err
	}
	if !haveID || !haveStatus {
		return st, schemaErr(where + ": id or status is missing")
	}
	return st, nil
}

func (s *scanner) readObserved(st *StepView, cids map[string]int, where string) error {
	return s.object(where, true, func(key string) error {
		if key != "byParty" {
			return schemaErr(where + ": unknown key")
		}
		return s.object(where+".byParty", true, func(party string) error {
			if len(st.Parties) >= s.lim.Parties {
				return &readError{ErrReadLimit, where + ": too many parties"}
			}
			pe := PartyEvents{Party: party}
			err := s.object(where+".byParty[]", true, func(k string) error {
				switch k {
				case "events":
					return s.array(where+".events", func(i int, t json.Token) error {
						if i >= s.lim.Events {
							return &readError{ErrReadLimit, where + ".events: too many events"}
						}
						ev, keep, err := s.readEvent(t, where+".events", cids)
						if keep {
							pe.Events = append(pe.Events, ev)
						}
						return err
					})
				case "offset":
					s.dropped++
					_, err := s.str(where + ".offset")
					return err
				}
				// The schema allows other keys here; they are read past.
				s.dropped++
				return s.skip(where + ".byParty[]")
			})
			st.Parties = append(st.Parties, pe)
			return err
		})
	})
}

// readEvent reduces one observed event. t is its first token. keep is
// false when the event matches no recognized shape: such an event is read
// past, counted as dropped and not listed (fail closed, never a guessed
// kind). The ledger contract id is replaced by a step-local number.
func (s *scanner) readEvent(t json.Token, where string, cids map[string]int) (ev EventView, keep bool, err error) {
	if !isDelim(t, '{') {
		s.dropped++
		return ev, false, s.skipFrom(t, where)
	}
	if err := s.count(where); err != nil {
		return ev, false, err
	}
	var hasCreatedOnly, hasExercised, hasChoice, hasConsuming, hasTemplateKey, hasTemplateIDKey bool
	var tmpl, tmplID, cid string
	// seen records the keys met so far; a repeat of any key that decides
	// the shape is a schema error (the kind would depend on the parser).
	seen := map[string]bool{}
	err = s.objectFrom(t, where, false, func(key string) error {
		decides := key == "contractId" || key == "template" || key == "templateId" || isCreatedOnlyKey(key) || isExercisedKey(key)
		if decides {
			if seen[key] {
				return schemaErr(where + ": duplicate key in event")
			}
			seen[key] = true
		}
		// take reads a string value into dst when it is a string, and
		// reads past it otherwise.
		take := func(dst *string) error {
			t, err := s.next(where)
			if err != nil {
				return err
			}
			if x, ok := t.(string); ok {
				*dst = x
				return s.count(where)
			}
			s.dropped++
			return s.skipFrom(t, where)
		}
		switch {
		case key == "contractId":
			return take(&cid)
		case key == "template":
			hasTemplateKey = true
			return take(&tmpl)
		case key == "templateId":
			hasTemplateIDKey = true
			return take(&tmplID)
		case isCreatedOnlyKey(key):
			hasCreatedOnly = true
		case isExercisedKey(key):
			hasExercised = true
			hasChoice = hasChoice || key == "choice"
			hasConsuming = hasConsuming || key == "consuming"
		default:
			s.dropped++
		}
		return s.skip(where)
	})
	if err != nil {
		return ev, false, err
	}
	// short is the Module:Entity form of a long-form templateId
	// ("<64 hex>:Mod:Ent" or "#name:Mod:Ent"); the package part is removed
	// (decision M4S4-D-tplshort).
	short, shortOK := shortTemplate(tmplID)
	switch {
	case hasChoice && hasConsuming && !hasCreatedOnly && cid != "" && shortOK && !hasTemplateKey:
		ev.Kind, ev.Template = EventExercised, short
	case hasCreatedOnly && !hasExercised && cid != "" && shortOK && !hasTemplateKey:
		ev.Kind, ev.Template = EventCreated, short
	case !hasCreatedOnly && !hasExercised && !hasTemplateIDKey && cid != "" && tmpl != "":
		ev.Kind, ev.Template = EventUnknown, tmpl
	default:
		s.dropped++
		return ev, false, nil
	}
	n, ok := cids[cid]
	if !ok {
		n = len(cids) + 1
		cids[cid] = n
	}
	ev.CID = n
	return ev, true, nil
}

// readDiff validates the diff object and counts its entries as dropped.
func (s *scanner) readDiff(where string) error {
	return s.object(where, true, func(key string) error {
		if key != "created" && key != "archived" {
			return schemaErr(where + ": unknown key")
		}
		return s.array(where+"."+key, func(i int, t json.Token) error {
			if i >= s.lim.Events {
				return &readError{ErrReadLimit, where + ": too many entries"}
			}
			s.dropped++
			return s.objectFrom(t, where+"."+key+"[]", true, func(k string) error {
				if k != "contractId" && k != "template" {
					return schemaErr(where + ": unknown key in entry")
				}
				_, err := s.str(where)
				return err
			})
		})
	})
}

func (s *scanner) readAssertions(v *View) error {
	return s.array("assertions", func(i int, t json.Token) error {
		if i >= s.lim.Assertions {
			return &readError{ErrReadLimit, "assertions: too many assertions"}
		}
		a, err := s.readAssertion(t, "assertions["+strconv.Itoa(i)+"]")
		if err != nil {
			return err
		}
		v.Assertions = append(v.Assertions, a)
		return nil
	})
}

var validOutcomes = []string{"pass", "fail", "inconclusive"}

func (s *scanner) readAssertion(t json.Token, where string) (AssertionView, error) {
	a := AssertionView{Evidence: EvidenceView{Tag: TagAbsent}}
	var haveID, haveOutcome bool
	err := s.objectFrom(t, where, true, func(key string) error {
		var err error
		switch key {
		case "id":
			a.ID, err = s.str(where + ".id")
			haveID = true
		case "outcome":
			a.Outcome, err = s.str(where + ".outcome")
			haveOutcome = true
			if err == nil && !slices.Contains(validOutcomes, a.Outcome) {
				return schemaErr(where + ".outcome: not pass, fail or inconclusive")
			}
		case "reason":
			a.Reason, err = s.str(where + ".reason")
		case "location":
			a.Location, err = s.str(where + ".location")
		case "evidence":
			a.Evidence, err = s.readEvidence(where + ".evidence")
		default:
			return schemaErr(where + ": unknown key")
		}
		return err
	})
	if err != nil {
		return a, err
	}
	if !haveID || !haveOutcome {
		return a, schemaErr(where + ": id or outcome is missing")
	}
	return a, nil
}

// readEvidence reduces an evidence value to its type tag and, for an
// object, the five projectable keys. Nothing else is kept.
func (s *scanner) readEvidence(where string) (EvidenceView, error) {
	ev := EvidenceView{}
	t, err := s.next(where)
	if err != nil {
		return ev, err
	}
	switch x := t.(type) {
	case nil:
		ev.Tag = TagNull
	case bool:
		ev.Tag = TagBoolean
	case json.Number:
		ev.Tag = TagNumber
	case string:
		ev.Tag = TagString
	case json.Delim:
		if x == '[' {
			ev.Tag = TagArray
		} else {
			ev.Tag = TagObject
		}
	}
	if !isDelim(t, '{') {
		return ev, s.skipFrom(t, where)
	}
	if err := s.count(where); err != nil {
		return ev, err
	}
	// seen records the projectable keys met so far; a repeat is a schema
	// error (the value would otherwise depend on the parser).
	seen := map[string]bool{}
	err = s.objectFrom(t, where, false, func(key string) error {
		if key == "party" || key == "template" || key == "derived" || key == "observed" || key == "visible" {
			if seen[key] {
				return schemaErr(where + ": duplicate key in evidence")
			}
			seen[key] = true
		}
		var dst *string
		switch key {
		case "party":
			dst = &ev.Party
		case "template":
			dst = &ev.Template
		case "derived":
			dst = &ev.Derived
		case "observed":
			dst = &ev.Observed
		case "visible":
			t, err := s.next(where)
			if err != nil {
				return err
			}
			if b, ok := t.(bool); ok {
				ev.Visible = &b
				return s.count(where)
			}
			s.dropped++
			return s.skipFrom(t, where)
		default:
			s.dropped++
			return s.skip(where)
		}
		t, err := s.next(where)
		if err != nil {
			return err
		}
		if x, ok := t.(string); ok {
			*dst = x
			return s.count(where)
		}
		s.dropped++
		return s.skipFrom(t, where)
	})
	return ev, err
}
