// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file is the observed-versus-derived agreement rule of SPEC
// section 5, rule 1 (issue #291, criterion M2-X6): the structured
// CDX-W-DERIVED-MISMATCH diagnostic, the committed fail-closed allowlist
// of explained divergences, and the report check that turns an unlisted
// mismatch into a failure. The design note with the expected-result
// oracle table is docs/design/m2-x6-agreement.md.
//
// The pieces fit together like this:
//
//  1. While Evaluate decides an assertion it also asks, for the party
//     and template the assertion names, whether the observed read and
//     the derived projection agree (agreement below). Every
//     disagreement becomes one Diagnostic, attached to the assertion's
//     Entry and written into the entry's evidence under "diagnostics",
//     so it travels in Report v1 (assertions[].evidence) without any
//     change to schemas/report.v1.json.
//  2. A Diagnostic is "explained" only when the caller's Allowlist has
//     an entry for exactly that corpus case, step, party, template,
//     observed state and derived state. The committed allowlist
//     (divergences.json, loaded by Committed) is empty today: M2
//     requires zero unexplained mismatches.
//  3. CheckReport reads a finished report file and fails when it holds
//     a CDX-W-DERIVED-MISMATCH that the allowlist does not explain. It
//     is the check the sdk job runs over the reports it produced, and
//     it is fail closed: a diagnostic it cannot read is an error, never
//     a skip.

import (
	"bytes"
	_ "embed" // embeds divergences.json
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// DiagnosticDerivedMismatch is the code of the warning diagnostic that
// SPEC section 5, rule 1 requires for every disagreement between what a
// party observed and what the derive engine says the party witnesses.
const DiagnosticDerivedMismatch = "CDX-W-DERIVED-MISMATCH"

// Diagnostic is one observed-versus-derived disagreement for one party
// and one template at one step. The value is built by Evaluate; its
// fields are written into the evidence of the assertion it belongs to
// (see evidence) and read back by CheckReport.
type Diagnostic struct {
	// Code is always DiagnosticDerivedMismatch today.
	Code string
	// Entry is the id of the assertion Entry the diagnostic is attached
	// to (design note m2-x3-evaluators.md, section 3).
	Entry string
	// Step is the id of the scenario step the disagreement is about. For
	// a "never" invariant it is the step the invariant looked at.
	Step string
	// Party is the symbolic party name the assertion names.
	Party string
	// Template is the template reference exactly as the assertion wrote
	// it ("Module:Entity" or "#<package name>:Module:Entity").
	Template string
	// Observed is "present" (the party's stream held an event of the
	// template) or "absent" (a complete read of a confirmed commit held
	// none).
	Observed string
	// Derived is "witness" or "non-witness" (the derive engine's view of
	// the party for the template).
	Derived string
	// Case is the corpus case id of the run (Input.Case), or "" for a
	// run outside the corpus. An empty Case can never be explained.
	Case string
	// Divergence is the id of the allowlist entry that explains this
	// diagnostic ("DV-001"), or "" when it is unexplained.
	Divergence string
}

// Explained reports whether an allowlist entry explains the diagnostic.
func (d Diagnostic) Explained() bool { return d.Divergence != "" }

// evidence returns the diagnostic as the map that is stored in an
// assertion's evidence. Only strings are used, so the encoding is
// deterministic. "case" and "divergence" are left out when empty. The
// entry id is not repeated: the diagnostic sits inside that entry.
func (d Diagnostic) evidence() map[string]any {
	m := map[string]any{
		"code": d.Code, "step": d.Step, "party": d.Party, "template": d.Template,
		"observed": d.Observed, "derived": d.Derived,
	}
	if d.Case != "" {
		m["case"] = d.Case
	}
	if d.Divergence != "" {
		m["divergence"] = d.Divergence
	}
	return m
}

// agreement decides whether the observed read and the derived
// projection agree about (party, ref) at one step, and returns the
// Diagnostic when they do not. The second result is false when they
// agree or when the two sources cannot be compared at all.
//
// Comparable means every one of these holds (design note, section 2):
//
//   - the step committed (a rejected or unrun step has nothing to
//     compare);
//   - the derived view is a definite witness or non-witness (not
//     unavailable, not ambiguous);
//   - no unverified-semantics case (C-05 to C-08) that is still open
//     affects a target node: SPEC section 5 says derived and observed
//     are compared only outside those scopes, and such an assertion is
//     already inconclusive by rule 6. The exception is a C-07 mark that
//     comes only from a Fetch or Exercise resolved by key: the
//     comparison that existed before those nodes were marked is kept,
//     while the assertion is still inconclusive;
//   - the observed view is definite: "present" is definite whatever the
//     read status (an event that was returned was seen); "absent" is
//     definite only for a complete read of a confirmed commit (rule 2),
//     because an absence from a broken read says nothing; an ambiguous
//     or missing read is not comparable.
//
// The two disagreements are observed absent with derived witness (a
// possible read bug, or a derive engine that over-reports) and
// observed present with derived non-witness (the derive engine
// under-reports: the dangerous direction, or an API behaviour the model
// does not predict).
func (e evaluator) agreement(stepID string, ev StepEvidence, party, ref string) (Diagnostic, bool) {
	if !e.cfg.agreement || ev.Status != StepCommitted {
		return Diagnostic{}, false
	}
	dv := e.derivedView(ev.Derived, party, ref)
	if dv.state != derivedWitness && dv.state != derivedNonWitness {
		return Diagnostic{}, false
	}
	// Preserve diagnostics for fetches and exercises resolved by key.
	// The assertion itself remains inconclusive C-07; only this separate
	// diagnostic comparison ignores that newly added mark.
	if e.cfg.skipUnverified && len(e.open(derivedView{cases: dv.agreementCases})) > 0 {
		return Diagnostic{}, false
	}
	ov := e.observedView(ev, party, ref)
	switch ov.state {
	case observedPresent:
	case observedAbsent:
		// An absence is only evidence when rule 2 holds.
		if e.cfg.completeness && (ov.read != string(ReadComplete) || !ev.CommitConfirmed) {
			return Diagnostic{}, false
		}
	default:
		return Diagnostic{}, false
	}
	if (ov.state == observedPresent) == (dv.state == derivedWitness) {
		return Diagnostic{}, false
	}
	return Diagnostic{Code: DiagnosticDerivedMismatch, Step: stepID, Party: party, Template: ref, Observed: ov.state, Derived: dv.state}, true
}

// explain fills in Case and Divergence of d from the evaluator's case
// id and allowlist. With the allowlist guard off (a mutation test only)
// every diagnostic counts as explained, which the oracle rows notice.
func (e evaluator) explain(d Diagnostic) Diagnostic {
	d.Case = e.caseID
	if !e.cfg.explain {
		d.Divergence = "MUTATION-EXPLAINS-ALL"
		return d
	}
	if id, ok := e.allow.lookup(d); ok {
		d.Divergence = id
	}
	return d
}

// attach records the diagnostics ds on entry ent: in ent.Diagnostics
// and, as plain maps, in ent.Evidence["diagnostics"]. With no
// diagnostics it changes nothing, so a run without a disagreement has
// exactly the evidence it had before this rule existed. Each diagnostic
// is completed with the entry id, the case and the allowlist verdict.
func (e evaluator) attach(ent *Entry, ds []Diagnostic) {
	if len(ds) == 0 {
		return
	}
	list := make([]any, 0, len(ds))
	for _, d := range ds {
		d.Entry = ent.ID
		d = e.explain(d)
		ent.Diagnostics = append(ent.Diagnostics, d)
		list = append(list, d.evidence())
	}
	if ent.Evidence == nil {
		ent.Evidence = map[string]any{}
	}
	ent.Evidence["diagnostics"] = list
}

// ----------------------------------------------------------------------
// The allowlist of explained divergences.
// ----------------------------------------------------------------------

// Limits of the allowlist file. They bound the work ParseAllowlist does
// on a file that is committed, so they are generous; they exist so a
// corrupted file is refused instead of read.
const (
	// MaxDivergences is the most entries an allowlist may hold.
	MaxDivergences = 1000
	// MaxAllowlistBytes is the largest allowlist file, in bytes.
	MaxAllowlistBytes = 1 << 20
	// MinExplanationBytes is the shortest accepted explanation after
	// trimming white space. An entry must say why the divergence is by
	// design; one word is not an explanation.
	MinExplanationBytes = 20
	// maxExplanationBytes and maxFieldBytes bound single fields.
	maxExplanationBytes = 2000
	maxFieldBytes       = 256
)

// ErrInvalidAllowlist is returned by ParseAllowlist and Committed when
// the allowlist file breaks a rule of the design note, section 4. The
// error names the entry by position only and never echoes the file.
var ErrInvalidAllowlist = errors.New("evaluate: invalid divergence allowlist")

// Divergence is one explained, by-design disagreement between observed
// and derived. It matches a Diagnostic when case, step, party,
// template, observed and derived are all equal.
type Divergence struct {
	// ID is "DV-" and three digits; unique in the list.
	ID string `json:"id"`
	// Case is the corpus case id the divergence belongs to ("C-03").
	Case string `json:"case"`
	// Step is the scenario step id.
	Step string `json:"step"`
	// Party is the symbolic party name.
	Party string `json:"party"`
	// Template is the template reference as the assertion writes it.
	Template string `json:"template"`
	// Observed is "present" or "absent".
	Observed string `json:"observed"`
	// Derived is "witness" or "non-witness"; with Observed it must be a
	// real disagreement (present with non-witness, or absent with
	// witness).
	Derived string `json:"derived"`
	// Explanation says why the divergence is by design (at least
	// MinExplanationBytes bytes of text).
	Explanation string `json:"explanation"`
}

// Allowlist is a validated list of explained divergences. The zero
// value is the empty list, which explains nothing.
type Allowlist struct {
	entries []Divergence
}

// Entries returns a copy of the list.
func (a Allowlist) Entries() []Divergence { return slices.Clone(a.entries) }

// Len is the number of entries.
func (a Allowlist) Len() int { return len(a.entries) }

// lookup returns the id of the entry that explains d. A diagnostic with
// no case is never explained.
func (a Allowlist) lookup(d Diagnostic) (string, bool) {
	if d.Case == "" {
		return "", false
	}
	for _, v := range a.entries {
		if v.Case == d.Case && v.Step == d.Step && v.Party == d.Party && v.Template == d.Template &&
			v.Observed == d.Observed && v.Derived == d.Derived {
			return v.ID, true
		}
	}
	return "", false
}

// lookupID returns the entry with the given id, if any.
func (a Allowlist) lookupID(id string) (Divergence, bool) {
	for _, v := range a.entries {
		if v.ID == id {
			return v, true
		}
	}
	return Divergence{}, false
}

var (
	divergenceIDRe = regexp.MustCompile("^DV-[0-9]{3}$")
	caseIDRe       = regexp.MustCompile("^C-[0-9]{2}$")
)

//go:embed divergences.json
var committedDivergences []byte

// Committed returns the allowlist committed in divergences.json. The
// file is empty of entries today (M2 requires zero unexplained
// mismatches); an entry is added only with its explanation, in the same
// pull request as the corpus case it belongs to. If the embedded file
// is invalid the error is returned and the caller must not run.
func Committed() (Allowlist, error) { return ParseAllowlist(committedDivergences) }

// ParseAllowlist parses and validates an allowlist file:
//
//	{"version": 1, "divergences": [ {id, case, step, party, template,
//	 observed, derived, explanation}, ... ]}
//
// It refuses (ErrInvalidAllowlist): a file over MaxAllowlistBytes;
// malformed JSON, an unknown field or trailing data; a version other
// than 1; a missing "divergences" key; more than MaxDivergences
// entries; an id not of the form DV-nnn or repeated; a case not of the
// form C-nn; an empty, over-long or control-character step or party, or
// a template that is not a template reference; an observed or derived
// word outside the vocabulary; an entry whose observed and derived
// states agree (it would explain nothing); an explanation shorter than
// MinExplanationBytes or longer than 2000 bytes; and two entries with
// the same match key. Errors name an entry by position and never echo
// the file.
func ParseAllowlist(data []byte) (Allowlist, error) {
	bad := func(format string, args ...any) (Allowlist, error) {
		return Allowlist{}, fmt.Errorf("%w: "+format, append([]any{ErrInvalidAllowlist}, args...)...)
	}
	if len(data) > MaxAllowlistBytes {
		return bad("file over %d bytes", MaxAllowlistBytes)
	}
	var f struct {
		Version     int           `json:"version"`
		Divergences *[]Divergence `json:"divergences"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return bad("not a valid allowlist document")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return bad("data after the document")
	}
	if f.Version != 1 {
		return bad("version must be 1")
	}
	if f.Divergences == nil {
		return bad("the divergences list is missing")
	}
	list := *f.Divergences
	if len(list) > MaxDivergences {
		return bad("more than %d entries", MaxDivergences)
	}
	ids := map[string]bool{}
	keys := map[string]bool{}
	for i, v := range list {
		if !divergenceIDRe.MatchString(v.ID) || ids[v.ID] {
			return bad("entry #%d: id must be DV-nnn and unique", i)
		}
		ids[v.ID] = true
		if !caseIDRe.MatchString(v.Case) {
			return bad("entry #%d: case must be C-nn", i)
		}
		if !plainText(v.Step) || !plainText(v.Party) || !validRef(v.Template) {
			return bad("entry #%d: step, party or template is empty, too long or not plain", i)
		}
		if (v.Observed != observedPresent && v.Observed != observedAbsent) ||
			(v.Derived != derivedWitness && v.Derived != derivedNonWitness) {
			return bad("entry #%d: observed or derived is outside the vocabulary", i)
		}
		if (v.Observed == observedPresent) == (v.Derived == derivedWitness) {
			return bad("entry #%d: observed and derived agree, so there is nothing to explain", i)
		}
		if n := len(strings.TrimSpace(v.Explanation)); n < MinExplanationBytes || len(v.Explanation) > maxExplanationBytes {
			return bad("entry #%d: the explanation must be %d to %d bytes", i, MinExplanationBytes, maxExplanationBytes)
		}
		key := strings.Join([]string{v.Case, v.Step, v.Party, v.Template, v.Observed, v.Derived}, "\x00")
		if keys[key] {
			return bad("entry #%d: repeats the match key of an earlier entry", i)
		}
		keys[key] = true
	}
	return Allowlist{entries: slices.Clone(list)}, nil
}

// plainText reports whether s is a non-empty, bounded string with no
// control characters and no leading or trailing white space.
func plainText(s string) bool {
	if s == "" || len(s) > maxFieldBytes || strings.TrimSpace(s) != s {
		return false
	}
	return !strings.ContainsFunc(s, unicode.IsControl)
}

// validRef reports whether ref has the shape of a template reference an
// assertion may hold: "Module:Entity" or "#<package name>:Module:Entity"
// with every part non-empty, no white space or control character, and
// at most maxFieldBytes bytes. It is the shape the scenario loader
// guarantees (internal/scenario), re-checked here because Evaluate is a
// library entry point that must not trust its caller (SPEC section 5:
// fail closed). It does not check that the module name is a legal Daml
// name; a template that cannot be matched is AMBIGUOUS-TEMPLATE.
func validRef(ref string) bool {
	if ref == "" || len(ref) > maxFieldBytes {
		return false
	}
	if strings.ContainsFunc(ref, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	rest := ref
	if strings.HasPrefix(ref, "#") {
		i := strings.Index(ref, ":")
		if i < 2 { // no colon, or an empty package name ("#:")
			return false
		}
		rest = ref[i+1:]
	}
	i := strings.Index(rest, ":")
	return i > 0 && i < len(rest)-1 && !strings.Contains(rest[i+1:], ":")
}

// ----------------------------------------------------------------------
// The report check.
// ----------------------------------------------------------------------

// ErrInvalidReport is returned by CheckReport for a report it cannot
// read: not JSON, over the report size cap, not schema cdx.report.v1,
// with no assertions list, or holding a diagnostic it cannot decode.
// An unreadable report is a failure, never a skip.
var ErrInvalidReport = errors.New("evaluate: invalid report")

// ErrUnlistedMismatch is returned by CheckReport when the report holds
// at least one CDX-W-DERIVED-MISMATCH that the allowlist does not
// explain.
var ErrUnlistedMismatch = errors.New("evaluate: unlisted CDX-W-DERIVED-MISMATCH")

// Finding is one unlisted diagnostic found by CheckReport.
type Finding struct {
	// Assertion is the id of the report assertion that carries it.
	Assertion string
	// Diagnostic is the diagnostic as the report states it.
	Diagnostic Diagnostic
}

// CheckResult is what CheckReport found.
type CheckResult struct {
	// Diagnostics counts every CDX-W-DERIVED-MISMATCH in the report.
	Diagnostics int
	// Explained counts those the allowlist explains.
	Explained int
	// Unlisted are the rest, in report order.
	Unlisted []Finding
}

// CheckReport is the sdk job's agreement check (issue #291, PASS
// evidence): it reads one Report v1 document and fails with
// ErrUnlistedMismatch when any assertion carries a
// CDX-W-DERIVED-MISMATCH diagnostic that allow does not explain.
//
// A diagnostic is explained only when it names a divergence id
// ("divergence") that is in allow AND every match field of that entry
// (case, step, party, template, observed, derived) equals the
// diagnostic's own: a report cannot explain itself by claiming an id.
// Diagnostics with another code are ignored; the report must still
// decode. The result is returned with the error so a caller can print
// the findings.
//
// Two more read rules close the independent security review follow-ups of PR #306 for
// issue #292 (design note docs/design/m2-test-runner-corpus.md,
// section 4):
//
//   - LOW-1, strict diagnostic codes: every diagnostic "code" must be
//     well formed (validDiagnosticCode) and must not be a near match of
//     CDX-W-DERIVED-MISMATCH (same code after case folding and after
//     treating white space, "_" and "." as "-"). A hand-edited or
//     buggy "cdx-w-derived-mismatch" or "CDX_W_DERIVED_MISMATCH" would
//     otherwise be skipped as "another code" and hide a mismatch, so it
//     is ErrInvalidReport instead.
//   - LOW-2, unique keys: a report in which any JSON object repeats a
//     key is ErrInvalidReport. encoding/json keeps the last value of a
//     repeated key, so a trailing "diagnostics":[] could otherwise
//     shadow an earlier list that holds a mismatch.
func CheckReport(data []byte, allow Allowlist) (CheckResult, error) {
	return checkReport(data, allow, true)
}

// reportGuards switches the read rules of checkReport for the guard
// mutation tests. Production always uses allReportGuards.
type reportGuards struct {
	// enforce reports an unlisted mismatch (the allowlist guard).
	enforce bool
	// strictCodes applies the LOW-1 rule (validDiagnosticCode and the
	// near-match refusal).
	strictCodes bool
	// uniqueKeys applies the LOW-2 rule (noDuplicateKeys).
	uniqueKeys bool
	// foldKeys makes noDuplicateKeys compare object keys after Unicode
	// simple case folding (foldKey), the way encoding/json matches a key
	// to a Go struct field, so a trailing "Assertions":[] or
	// "Evidence":{} cannot shadow the real field (independent security review of PR #307
	// LOW-1). With it off keys are compared byte for byte.
	foldKeys bool
	// strictKeys refuses a key that folds to a field CheckReport reads
	// from a map ("diagnostics" in evidence, the diagnostic fields in a
	// diagnostic) without being that exact key, so a renamed
	// "Diagnostics" list cannot silently go unread (independent security review of PR #307
	// LOW-2).
	strictKeys bool
}

// allReportGuards is the production configuration of checkReport.
var allReportGuards = reportGuards{enforce: true, strictCodes: true, uniqueKeys: true, foldKeys: true, strictKeys: true}

// checkReport is CheckReport with the allowlist guard switchable for
// the guard mutation test: with enforce false an unlisted mismatch is
// not reported, which the oracle rows must notice. The other guards
// stay on; checkReportWith switches each one.
func checkReport(data []byte, allow Allowlist, enforce bool) (CheckResult, error) {
	g := allReportGuards
	g.enforce = enforce
	return checkReportWith(data, allow, g)
}

// checkReportWith is the report check with every guard switchable.
func checkReportWith(data []byte, allow Allowlist, g reportGuards) (CheckResult, error) {
	enforce := g.enforce
	bad := func(format string, args ...any) (CheckResult, error) {
		return CheckResult{}, fmt.Errorf("%w: "+format, append([]any{ErrInvalidReport}, args...)...)
	}
	if len(data) > artifact.MaxWriteBytes {
		return bad("over the report size cap")
	}
	if g.uniqueKeys {
		if err := noDuplicateKeys(data, g.foldKeys); err != nil {
			return bad("%s", err.Error())
		}
	}
	var doc struct {
		Schema     string `json:"schema"`
		Assertions *[]struct {
			ID       string `json:"id"`
			Evidence any    `json:"evidence"`
		} `json:"assertions"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return bad("not a JSON report")
	}
	if doc.Schema != artifact.SchemaV1 {
		return bad("schema is not %s", artifact.SchemaV1)
	}
	if doc.Assertions == nil {
		return bad("no assertions list")
	}
	var res CheckResult
	for i, a := range *doc.Assertions {
		ev, ok := a.Evidence.(map[string]any)
		if !ok {
			continue // evidence is free-form; only an object can hold diagnostics
		}
		if g.strictKeys {
			if renamedKey(ev, evidenceKeys) {
				return bad("assertion #%d: an evidence key differs from %q only by case", i, "diagnostics")
			}
		}
		raw, present := ev["diagnostics"]
		if !present {
			continue
		}
		list, ok := raw.([]any)
		if !ok {
			return bad("assertion #%d: diagnostics is not a list", i)
		}
		for j, item := range list {
			if m, isMap := item.(map[string]any); isMap && g.strictKeys && renamedKey(m, diagnosticKeys) {
				return bad("assertion #%d diagnostic #%d: a key differs from a diagnostic field only by case", i, j)
			}
			d, isMismatch, ok := decodeDiagnostic(item)
			if !ok {
				return bad("assertion #%d diagnostic #%d: cannot be read", i, j)
			}
			if g.strictCodes && !isMismatch {
				// code is the diagnostic's own code; decodeDiagnostic has
				// already checked that it is a non-empty string.
				code, _ := item.(map[string]any)["code"].(string)
				if !validDiagnosticCode(code) {
					return bad("assertion #%d diagnostic #%d: malformed diagnostic code", i, j)
				}
				if nearMismatchCode(code) {
					return bad("assertion #%d diagnostic #%d: diagnostic code is a near match of %s", i, j, DiagnosticDerivedMismatch)
				}
			}
			if !isMismatch {
				continue
			}
			d.Entry = a.ID
			res.Diagnostics++
			if explainedBy(allow, d) || !enforce {
				res.Explained++
				continue
			}
			res.Unlisted = append(res.Unlisted, Finding{Assertion: a.ID, Diagnostic: d})
		}
	}
	if len(res.Unlisted) > 0 {
		return res, fmt.Errorf("%w: %d of %d diagnostics are not explained", ErrUnlistedMismatch, len(res.Unlisted), res.Diagnostics)
	}
	return res, nil
}

// decodeDiagnostic reads one element of an evidence "diagnostics" list.
// ok is false when the element is not an object with a string "code".
// For the mismatch code every match field must be a non-empty string
// (case and divergence may be absent); isMismatch is false for another
// code.
func decodeDiagnostic(item any) (d Diagnostic, isMismatch, ok bool) {
	m, isMap := item.(map[string]any)
	if !isMap {
		return d, false, false
	}
	code, isStr := m["code"].(string)
	if !isStr || code == "" {
		return d, false, false
	}
	if code != DiagnosticDerivedMismatch {
		return d, false, true
	}
	// get returns the string value of key k; a missing key is fine
	// unless required, and a value that is not a string never is.
	get := func(k string, required bool) (string, bool) {
		v, present := m[k]
		if !present {
			return "", !required
		}
		s, isStr := v.(string)
		return s, isStr && (s != "" || !required)
	}
	var good [7]bool
	d.Code = code
	d.Step, good[0] = get("step", true)
	d.Party, good[1] = get("party", true)
	d.Template, good[2] = get("template", true)
	d.Observed, good[3] = get("observed", true)
	d.Derived, good[4] = get("derived", true)
	d.Case, good[5] = get("case", false)
	d.Divergence, good[6] = get("divergence", false)
	for _, g := range good {
		if !g {
			return d, true, false
		}
	}
	return d, true, true
}

// explainedBy reports whether allow explains d as a report states it.
func explainedBy(allow Allowlist, d Diagnostic) bool {
	if d.Divergence == "" || d.Case == "" {
		return false
	}
	v, ok := allow.lookupID(d.Divergence)
	return ok && v.Case == d.Case && v.Step == d.Step && v.Party == d.Party && v.Template == d.Template &&
		v.Observed == d.Observed && v.Derived == d.Derived
}

// ----------------------------------------------------------------------
// Strict report reading (issue #292; independent security review of PR #306 LOW-1 and LOW-2).
// ----------------------------------------------------------------------

// MaxDiagnosticCodeBytes is the longest diagnostic code CheckReport
// accepts. Unit: bytes. Every code cdx writes is far shorter.
const MaxDiagnosticCodeBytes = 64

// validDiagnosticCode reports whether code has the shape every cdx
// diagnostic code has: one to MaxDiagnosticCodeBytes bytes of
// upper-case ASCII letters and digits in groups joined by single "-",
// for example "CDX-W-DERIVED-MISMATCH". Lower case, white space, "_",
// a leading, trailing or doubled "-", and any non-ASCII byte are
// refused, so a code can only ever be read one way.
func validDiagnosticCode(code string) bool {
	if code == "" || len(code) > MaxDiagnosticCodeBytes || code[0] == '-' || code[len(code)-1] == '-' {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-' && code[i-1] != '-':
		default:
			return false
		}
	}
	return true
}

// foldDiagnosticCode maps code to the form used to spot near matches:
// ASCII letters upper-cased, white space, "_" and "." turned into "-",
// and runs of "-" collapsed, with "-" trimmed at both ends.
func foldDiagnosticCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if unicode.IsSpace(r) || r == '_' || r == '.' || r == '-' {
			r = '-'
			if b.Len() == 0 || strings.HasSuffix(b.String(), "-") {
				continue
			}
		}
		b.WriteRune(r)
	}
	return strings.TrimSuffix(b.String(), "-")
}

// nearMismatchCode reports whether code is not exactly
// DiagnosticDerivedMismatch but folds to the same form.
func nearMismatchCode(code string) bool {
	return code != DiagnosticDerivedMismatch && foldDiagnosticCode(code) == DiagnosticDerivedMismatch
}

// MaxReportDepth is the deepest JSON nesting noDuplicateKeys walks.
// A Report v1 document nests far less; deeper input is refused.
const MaxReportDepth = 64

// noDuplicateKeys returns an error when any JSON object in data, at any
// depth, holds the same key twice, when nesting exceeds MaxReportDepth,
// or when data is not exactly one JSON value. The error text names no
// key, so no report text is echoed. Keys are compared after JSON
// unescaping, so "a" and "\u0061" are the same key, as encoding/json
// itself treats them. With fold true (production) keys are also
// compared after foldKey, so "Evidence", "EVIDENCE" and "\u0045vidence"
// all repeat "evidence": encoding/json matches struct fields without
// regard to case and keeps the last one, which is exactly the shadowing
// the independent security reviewer found in the PR #307 review (LOW-1). The fold applies to
// every object, also to maps such as "parties", so a report whose
// party names differ only by case is refused: a fail-closed refusal,
// never a false pass, and no cdx corpus case declares such names.
func noDuplicateKeys(data []byte, fold bool) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := walkUnique(dec, 0, fold); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing data after the report")
	}
	return nil
}

// walkUnique reads one JSON value from dec and checks every object in
// it for repeated keys. depth is the nesting of the value.
func walkUnique(dec *json.Decoder, depth int, fold bool) error {
	if depth > MaxReportDepth {
		return errors.New("report nested too deeply")
	}
	tok, err := dec.Token()
	if err != nil {
		return errors.New("not a JSON report")
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return errors.New("not a JSON report")
			}
			key, isStr := kt.(string)
			if !isStr {
				return errors.New("not a JSON report")
			}
			if fold {
				key = foldKey(key)
			}
			if seen[key] {
				return errors.New("a JSON object repeats a key")
			}
			seen[key] = true
			if err := walkUnique(dec, depth+1, fold); err != nil {
				return err
			}
		}
	case '[':
		for dec.More() {
			if err := walkUnique(dec, depth+1, fold); err != nil {
				return err
			}
		}
	default:
		return errors.New("not a JSON report")
	}
	if _, err := dec.Token(); err != nil {
		return errors.New("not a JSON report")
	}
	return nil
}

// foldKey returns key with every rune replaced by the smallest rune of
// its Unicode simple case-folding orbit (unicode.SimpleFold), so two
// keys that strings.EqualFold calls equal fold to the same string. This
// covers ASCII case and the special folds encoding/json also honours
// (for example U+017F LATIN SMALL LETTER LONG S folds with "s", and
// U+212A KELVIN SIGN with "k"), so no key that encoding/json would match
// to a struct field can escape the duplicate check by its spelling.
func foldKey(key string) string {
	var b strings.Builder
	b.Grow(len(key))
	for _, r := range key {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < least {
				least = f
			}
		}
		b.WriteRune(least)
	}
	return b.String()
}

// evidenceKeys are the keys CheckReport reads from an assertion's
// evidence object by exact map lookup.
var evidenceKeys = []string{"diagnostics"}

// diagnosticKeys are the keys decodeDiagnostic reads from one
// diagnostic object by exact map lookup.
var diagnosticKeys = []string{"code", "step", "party", "template", "observed", "derived", "case", "divergence"}

// renamedKey reports whether m holds a key that folds (foldKey) to one
// of known without being exactly it. A map lookup in Go is case
// sensitive, so evidence holding "Diagnostics" instead of "diagnostics"
// would simply not be read and a mismatch inside it would go uncounted
// (independent security review of PR #307 LOW-2); such a key is refused instead. Keys that
// fold to nothing known (any other evidence field) are left alone.
func renamedKey(m map[string]any, known []string) bool {
	for k := range m {
		fk := foldKey(k)
		for _, want := range known {
			if k != want && fk == foldKey(want) {
				return true
			}
		}
	}
	return false
}
