// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file implements sections 9.1 to 9.3 of
// docs/design/m2-x6-agreement.md row by row: the agreement diagnostics
// (rows D), the allowlist file (rows K) and the report check (rows R),
// plus the guard mutation tests that prove each fail-closed guard is
// needed and the test that keeps the written and tested tables in step.
// The rows were written from SPEC-cdx-v0.3.md section 5 rule 1 before
// the code; a failing row means the code is wrong, not the row.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
)

// ----------------------------------------------------------------------
// Fixtures.
// ----------------------------------------------------------------------

// bobAbsent is a plain commit where Bob's complete read holds no Iou
// although the derived view says Bob witnesses it.
func bobAbsent(t testing.TB) StepEvidence {
	return with(committed(plain(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") })
}

// charlieSaw is a plain commit where Charlie's complete read holds the
// Iou although the derived view says Charlie does not witness it.
func charlieSaw(t testing.TB) StepEvidence {
	return with(committed(plain(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice", "Bob", "Charlie") })
}

// allowFor builds a valid allowlist with one entry DV-001 whose fields
// are the arguments; it fails the test if the entry is invalid.
func allowFor(t testing.TB, cas, step, party, tmpl, observed, derived string) Allowlist {
	t.Helper()
	b, err := json.Marshal(map[string]any{"version": 1, "divergences": []any{map[string]string{
		"id": "DV-001", "case": cas, "step": step, "party": party, "template": tmpl,
		"observed": observed, "derived": derived, "explanation": "By design: the fixture explains this divergence.",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseAllowlist(b)
	if err != nil {
		t.Fatalf("fixture allowlist: %v", err)
	}
	return a
}

// ----------------------------------------------------------------------
// Rows D: agreement diagnostics.
// ----------------------------------------------------------------------

// wantDiag is the expected value of one diagnostic.
type wantDiag struct {
	step, party, observed, derived string
	// divergence is the allowlist id that must explain it, or "" when
	// it must be unexplained.
	divergence string
}

// agreeRow is one row of section 9.1.
type agreeRow struct {
	id      string
	in      func(testing.TB) Input
	outcome exitcode.Outcome
	reason  string
	diags   []wantDiag
	// evidenceJSON, when set, is the exact JSON of the entry's
	// evidence["diagnostics"] (row D27).
	evidenceJSON string
}

func d(step, party, obs, der string) wantDiag { return wantDiag{step, party, obs, der, ""} }

// d03 is the planted disagreement: Bob witnesses the Iou by derived but
// his complete read holds none.
func d03(t testing.TB) Input { return Input{Steps: one(vis("Bob", "Iou:Iou"), bobAbsent(t))} }

var agreeRows = []agreeRow{
	{id: "D01", in: func(t testing.TB) Input { return Input{Steps: one(vis("Alice", "Iou:Iou"), committed(plain(t)))} }, outcome: P},
	{id: "D02", in: func(t testing.TB) Input { return Input{Steps: one(vis("Charlie", "Iou:Iou"), committed(plain(t)))} }, outcome: F, reason: ReasonObservedAbsent},
	{id: "D03", in: d03, outcome: I, reason: ReasonDerivedMismatch, diags: []wantDiag{d("s1", "Bob", "absent", "witness")}},
	{id: "D04", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Bob", "Iou:Iou"), bobAbsent(t))} }, outcome: I, reason: ReasonDerivedMismatch,
		diags: []wantDiag{d("s1", "Bob", "absent", "witness")}},
	{id: "D05", in: func(t testing.TB) Input { return Input{Steps: one(vis("Charlie", "Iou:Iou"), charlieSaw(t))} }, outcome: P,
		diags: []wantDiag{d("s1", "Charlie", "present", "non-witness")}},
	{id: "D06", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Charlie", "Iou:Iou"), charlieSaw(t))} }, outcome: F, reason: ReasonObservedPresent,
		diags: []wantDiag{d("s1", "Charlie", "present", "non-witness")}},
	{id: "D07", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(plain(t)))} }, outcome: P},
	{id: "D08", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Bob", "Iou:Iou"), committed(plain(t)))} }, outcome: F, reason: ReasonObservedPresent},
	{id: "D09", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Bob"] = PartyRead{Status: ReadTimeout} }))}
	}, outcome: I, reason: "INCOMPLETE-READ:TIMEOUT"},
	{id: "D10", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { delete(e.Reads, "Bob") }))}
	}, outcome: I, reason: "INCOMPLETE-READ:NO_READ"},
	{id: "D11", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), with(bobAbsent(t), func(e *StepEvidence) { e.CommitConfirmed = false }))}
	}, outcome: I, reason: ReasonUnconfirmedCommit},
	{id: "D12", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Charlie", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) {
			e.Reads["Charlie"] = PartyRead{Status: ReadTimeout, Events: []Template{iou}}
		}))}
	}, outcome: P, diags: []wantDiag{d("s1", "Charlie", "present", "non-witness")}},
	{id: "D13", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(rolledBack(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice", "Bob", "Charlie") }))}
		// D13: Charlie read an Iou event, which fails the assertion. Charlie
		// witnesses no committed Iou node, so the disagreement is recorded.
	}, outcome: F, reason: ReasonObservedPresent, diags: []wantDiag{d("s1", "Charlie", "present", "non-witness")}},
	{id: "D14", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), with(committed(rolledBack(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") }))}
		// D14: Bob read completely and saw no Iou, and witnesses the Iou only
		// through the rolled-back lookup, so the assertion fails.
	}, outcome: F, reason: ReasonObservedAbsent},
	{id: "D15", in: func(t testing.TB) Input { return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(divulged(t)))} }, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-05"},
	{id: "D16", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(divulged(t))), VerifiedCases: L("C-05")}
	}, outcome: P},
	{id: "D17", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), with(committed(divulged(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") })), VerifiedCases: L("C-05")}
	}, outcome: I, reason: ReasonDerivedMismatch, diags: []wantDiag{d("s1", "Bob", "absent", "witness")}},
	{id: "D18", in: func(t testing.TB) Input { return Input{Steps: one(vis("Alice", "Iou:Iou"), committed(nil))} }, outcome: I, reason: ReasonDerivedUnavailable},
	{id: "D19", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) {
			e.Reads["Bob"] = PartyRead{Status: ReadComplete, Events: []Template{{ID: "not a template id"}}}
		}))}
	}, outcome: I, reason: ReasonAmbiguousTemplate},
	{id: "D20", in: steps(one(vis("Alice", "Iou:Iou"), rejected("authorization"))), outcome: F, reason: ReasonStepRejected},
	// D28: Charlie read an Iou event of an interface exercise, which fails
	// the assertion. The disagreement is not recorded while C-06 is open.
	{id: "D28", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(iface(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice", "Bob", "Charlie") }))}
	}, outcome: F, reason: ReasonObservedPresent, diags: []wantDiag{d("s1", "Charlie", "present", "non-witness")}},
	{id: "D21", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(committed(plain(t)), charlieSaw(t)), Invariants: never("Charlie")}
	}, outcome: F, reason: ReasonObservedPresent, diags: []wantDiag{d("s2", "Charlie", "present", "non-witness")}},
	{id: "D22", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(charlieSaw(t), charlieSaw(t)), Invariants: never("Charlie")}
	}, outcome: F, reason: ReasonObservedPresent, diags: []wantDiag{d("s1", "Charlie", "present", "non-witness"), d("s2", "Charlie", "present", "non-witness")}},
	{id: "D23", in: func(t testing.TB) Input {
		in := d03(t)
		in.Case, in.Divergences = "C-03", allowFor(t, "C-03", "s1", "Bob", "Iou:Iou", "absent", "witness")
		return in
	}, outcome: I, reason: ReasonDerivedMismatch, diags: []wantDiag{{"s1", "Bob", "absent", "witness", "DV-001"}}},
	{id: "D24", in: func(t testing.TB) Input {
		in := d03(t)
		in.Case, in.Divergences = "C-03", allowFor(t, "C-03", "s1", "Charlie", "Iou:Iou", "absent", "witness")
		return in
	}, outcome: I, reason: ReasonDerivedMismatch, diags: []wantDiag{d("s1", "Bob", "absent", "witness")}},
	{id: "D25", in: func(t testing.TB) Input {
		in := d03(t)
		in.Divergences = allowFor(t, "C-03", "s1", "Bob", "Iou:Iou", "absent", "witness")
		return in
	}, outcome: I, reason: ReasonDerivedMismatch, diags: []wantDiag{d("s1", "Bob", "absent", "witness")}},
	{id: "D26", in: func(t testing.TB) Input {
		in := d03(t)
		in.Case, in.Divergences = "C-03", allowFor(t, "C-03", "s1", "Bob", "Iou:Iou", "present", "non-witness")
		return in
	}, outcome: I, reason: ReasonDerivedMismatch, diags: []wantDiag{d("s1", "Bob", "absent", "witness")}},
	{id: "D27", in: func(t testing.TB) Input {
		in := d03(t)
		in.Case, in.Divergences = "C-03", allowFor(t, "C-03", "s1", "Bob", "Iou:Iou", "absent", "witness")
		return in
	}, outcome: I, reason: ReasonDerivedMismatch, diags: []wantDiag{{"s1", "Bob", "absent", "witness", "DV-001"}},
		evidenceJSON: `[{"case":"C-03","code":"CDX-W-DERIVED-MISMATCH","derived":"witness","divergence":"DV-001","observed":"absent","party":"Bob","step":"s1","template":"Iou:Iou"}]`},
}

// checkAgree runs one D row under cfg and returns its mismatches.
func checkAgree(t testing.TB, r agreeRow, cfg config) []string {
	res, err := evaluate(r.in(t), cfg)
	if err != nil {
		return []string{"unexpected error " + err.Error()}
	}
	if len(res.Entries) != 1 {
		return []string{"entries = " + strconv.Itoa(len(res.Entries)) + ", want 1"}
	}
	var bad []string
	e := res.Entries[0]
	if e.Outcome != r.outcome || e.Reason != r.reason {
		bad = append(bad, "got "+string(e.Outcome)+" "+e.Reason+", want "+string(r.outcome)+" "+r.reason)
	}
	got := res.Diagnostics()
	if len(got) != len(r.diags) {
		return append(bad, "diagnostics = "+strconv.Itoa(len(got))+", want "+strconv.Itoa(len(r.diags)))
	}
	unexplained := 0
	for i, w := range r.diags {
		g := got[i]
		if g.Code != DiagnosticDerivedMismatch || g.Entry != e.ID || g.Step != w.step || g.Party != w.party ||
			g.Observed != w.observed || g.Derived != w.derived || g.Divergence != w.divergence {
			bad = append(bad, "diagnostic #"+strconv.Itoa(i)+" = "+strings.Join([]string{g.Code, g.Entry, g.Step, g.Party, g.Observed, g.Derived, g.Divergence}, "|"))
		}
		if w.divergence == "" {
			unexplained++
		}
	}
	if n := len(res.Unexplained()); n != unexplained {
		bad = append(bad, "unexplained = "+strconv.Itoa(n)+", want "+strconv.Itoa(unexplained))
	}
	if len(r.diags) == 0 {
		if _, has := e.Evidence["diagnostics"]; has {
			bad = append(bad, "evidence holds diagnostics although there is no disagreement")
		}
	}
	if r.evidenceJSON != "" {
		b, _ := json.Marshal(e.Evidence["diagnostics"])
		if string(b) != r.evidenceJSON {
			bad = append(bad, "evidence diagnostics = "+string(b))
		}
	}
	return bad
}

// TestAgreementOracle runs every row of section 9.1.
func TestAgreementOracle(t *testing.T) {
	for _, r := range agreeRows {
		for _, m := range checkAgree(t, r, fullGuards) {
			t.Errorf("%s: %s", r.id, m)
		}
	}
}

// ----------------------------------------------------------------------
// Rows K: the allowlist file.
// ----------------------------------------------------------------------

// validEntry is one valid allowlist entry as JSON text, with %-free
// placeholders replaced by tests through strings.Replace.
const validEntry = `{"id":"DV-001","case":"C-03","step":"s1","party":"Bob","template":"Iou:Iou","observed":"absent","derived":"witness","explanation":"By design: the fixture explains this."}`

func doc(entries ...string) []byte {
	return []byte(`{"version":1,"divergences":[` + strings.Join(entries, ",") + `]}`)
}

// kRow is one row of section 9.2.
type kRow struct {
	id   string
	data func() []byte
	// msg is a substring the error must hold; "" means the file must be
	// valid and hold n entries.
	msg string
	n   int
}

var kRows = []kRow{
	{id: "K01", data: func() []byte { return doc() }, n: 0},
	{id: "K02", data: func() []byte { return doc(validEntry) }, n: 1},
	{id: "K03", data: func() []byte { return doc(strings.Replace(validEntry, `"id"`, `"extra":1,"id"`, 1)) }, msg: "not a valid allowlist document"},
	{id: "K04", data: func() []byte { return []byte(`{"version":2,"divergences":[]}`) }, msg: "version must be 1"},
	{id: "K05", data: func() []byte {
		return doc(validEntry, strings.Replace(validEntry, `"party":"Bob"`, `"party":"Alice"`, 1))
	}, msg: "id must be DV-nnn and unique"},
	{id: "K06", data: func() []byte { return doc(validEntry, strings.Replace(validEntry, "DV-001", "DV-002", 1)) }, msg: "repeats the match key"},
	{id: "K07", data: func() []byte { return doc(strings.Replace(validEntry, "By design: the fixture explains this.", "", 1)) }, msg: "the explanation must be"},
	{id: "K08", data: func() []byte {
		return doc(strings.Replace(validEntry, "By design: the fixture explains this.", "too short", 1))
	}, msg: "the explanation must be"},
	{id: "K09", data: func() []byte { return doc(strings.Replace(validEntry, `"observed":"absent"`, `"observed":"both"`, 1)) }, msg: "outside the vocabulary"},
	{id: "K10", data: func() []byte { return doc(strings.Replace(validEntry, "DV-001", "D-1", 1)) }, msg: "id must be DV-nnn and unique"},
	{id: "K11", data: func() []byte { return append(doc(), []byte(`{"version":1}`)...) }, msg: "data after the document"},
	{id: "K12", data: func() []byte { return doc(strings.Replace(validEntry, `"case":"C-03"`, `"case":""`, 1)) }, msg: "case must be C-nn"},
	{id: "K13", data: func() []byte { return doc(slices.Repeat([]string{"{}"}, MaxDivergences+1)...) }, msg: "more than"},
	{id: "K14", data: func() []byte { return bytes.Repeat([]byte(" "), MaxAllowlistBytes+1) }, msg: "file over"},
	{id: "K16", data: func() []byte {
		return doc(strings.Replace(strings.Replace(validEntry, `"observed":"absent"`, `"observed":"present"`, 1), `"derived":"witness"`, `"derived":"witness"`, 1))
	}, msg: "nothing to explain"},
	{id: "K17", data: func() []byte { return []byte(`{"version":1}`) }, msg: "the divergences list is missing"},
}

// TestAllowlistOracle runs every K row, and requires an error row to
// fail for the stated reason, so a row cannot pass for another reason.
func TestAllowlistOracle(t *testing.T) {
	for _, r := range kRows {
		a, err := ParseAllowlist(r.data())
		if r.msg == "" {
			if err != nil || a.Len() != r.n {
				t.Errorf("%s: err %v, len %d, want %d valid", r.id, err, a.Len(), r.n)
			}
			continue
		}
		if !errors.Is(err, ErrInvalidAllowlist) || !strings.Contains(err.Error(), r.msg) {
			t.Errorf("%s: err %v, want ErrInvalidAllowlist containing %q", r.id, err, r.msg)
		}
		if a.Len() != 0 {
			t.Errorf("%s: a partial allowlist was returned with an error", r.id)
		}
	}
}

// TestAllowlistErrorsDoNotEchoInput: a marker in every string field of
// an entry never appears in the error.
func TestAllowlistErrorsDoNotEchoInput(t *testing.T) {
	const mark = "ZZMARKZZ"
	for _, field := range []string{"id", "case", "step", "party", "template", "observed", "derived", "explanation"} {
		re := regexp.MustCompile(`"` + field + `":"[^"]*"`)
		data := doc(re.ReplaceAllString(validEntry, `"`+field+`":"`+mark+`"`))
		if field == "explanation" {
			data = doc(re.ReplaceAllString(validEntry, `"`+field+`":"`+strings.Repeat(mark, 400)+`"`))
		}
		_, err := ParseAllowlist(data)
		if err == nil {
			// the marker was a valid value for this field (for example a
			// long enough explanation is not valid, but a step is).
			continue
		}
		if strings.Contains(err.Error(), mark) {
			t.Errorf("field %s: error echoes input: %v", field, err)
		}
	}
}

// ----------------------------------------------------------------------
// Rows R: the report check.
// ----------------------------------------------------------------------

func readTestdata(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// rRow is one row of section 9.3.
type rRow struct {
	id    string
	data  func(testing.TB) []byte
	allow func(testing.TB) Allowlist
	// err is the sentinel the check must return, or nil.
	err         error
	diagnostics int
	explained   int
	unlisted    int
}

func noAllow(testing.TB) Allowlist { return Allowlist{} }

// withDiag returns a report with one assertion whose evidence holds the
// given raw JSON for "diagnostics".
func withDiag(raw string) func(testing.TB) []byte {
	return func(testing.TB) []byte {
		return []byte(`{"schema":"cdx.report.v1","assertions":[{"id":"a1","outcome":"inconclusive","evidence":{"diagnostics":` + raw + `}}]}`)
	}
}

const mismatchJSON = `{"code":"CDX-W-DERIVED-MISMATCH","step":"s1","party":"Bob","template":"Iou:Iou","observed":"absent","derived":"witness","case":"C-03","divergence":"DV-001"}`

var rRows = []rRow{
	{id: "R01", data: func(t testing.TB) []byte { return readTestdata(t, "report-clean.json") }, allow: noAllow},
	{id: "R02", data: func(t testing.TB) []byte { return readTestdata(t, "report-planted-mismatch.json") }, allow: noAllow,
		err: ErrUnlistedMismatch, diagnostics: 1, unlisted: 1},
	{id: "R03", data: func(t testing.TB) []byte { return readTestdata(t, "report-explained-mismatch.json") },
		allow: func(t testing.TB) Allowlist { return allowFor(t, "C-03", "s1", "Bob", "Iou:Iou", "absent", "witness") }, diagnostics: 1, explained: 1},
	{id: "R04", data: withDiag("[" + strings.Replace(mismatchJSON, "DV-001", "DV-002", 1) + "]"),
		allow: func(t testing.TB) Allowlist { return allowFor(t, "C-03", "s1", "Bob", "Iou:Iou", "absent", "witness") },
		err:   ErrUnlistedMismatch, diagnostics: 1, unlisted: 1},
	{id: "R05", data: withDiag("[" + mismatchJSON + "]"),
		allow: func(t testing.TB) Allowlist {
			return allowFor(t, "C-03", "s1", "Charlie", "Iou:Iou", "absent", "witness")
		},
		err: ErrUnlistedMismatch, diagnostics: 1, unlisted: 1},
	{id: "R06", data: withDiag(`"not a list"`), allow: noAllow, err: ErrInvalidReport},
	{id: "R07", data: withDiag("[" + strings.Replace(mismatchJSON, `"party":"Bob",`, "", 1) + "]"), allow: noAllow, err: ErrInvalidReport},
	{id: "R08", data: func(testing.TB) []byte { return []byte("not json") }, allow: noAllow, err: ErrInvalidReport},
	{id: "R09", data: func(testing.TB) []byte { return []byte(`{"schema":"cdx.report.v2","assertions":[]}`) }, allow: noAllow, err: ErrInvalidReport},
	{id: "R10", data: withDiag(`[{"code":"CDX-W-SOMETHING-ELSE"}]`), allow: noAllow},
	{id: "R11", data: func(testing.TB) []byte { return []byte(`{"schema":"cdx.report.v1"}`) }, allow: noAllow, err: ErrInvalidReport},
	{id: "R13", data: withDiag("[" + strings.Replace(mismatchJSON, `"case":"C-03",`, "", 1) + "]"),
		allow: func(t testing.TB) Allowlist { return allowFor(t, "C-03", "s1", "Bob", "Iou:Iou", "absent", "witness") },
		err:   ErrUnlistedMismatch, diagnostics: 1, unlisted: 1},
}

// checkR runs one R row; enforce=false is the guard mutation.
func checkR(t testing.TB, r rRow, enforce bool) []string {
	res, err := checkReport(r.data(t), r.allow(t), enforce)
	var bad []string
	if !errors.Is(err, r.err) || (r.err == nil && err != nil) {
		bad = append(bad, "error = "+errText(err))
	}
	if r.err == ErrInvalidReport {
		return bad
	}
	if res.Diagnostics != r.diagnostics || res.Explained != r.explained || len(res.Unlisted) != r.unlisted {
		bad = append(bad, "counts = "+strconv.Itoa(res.Diagnostics)+"/"+strconv.Itoa(res.Explained)+"/"+strconv.Itoa(len(res.Unlisted)))
	}
	if r.unlisted > 0 && len(res.Unlisted) > 0 && (res.Unlisted[0].Assertion == "" || res.Unlisted[0].Diagnostic.Code != DiagnosticDerivedMismatch) {
		bad = append(bad, "the finding does not name the assertion and code")
	}
	return bad
}

// TestReportCheckOracle runs every R row except R12.
func TestReportCheckOracle(t *testing.T) {
	for _, r := range rRows {
		for _, m := range checkR(t, r, true) {
			t.Errorf("%s: %s", r.id, m)
		}
	}
}

// TestReportCheckEndToEnd is row R12: D04's result goes through the real
// report writer, the check fails on it, the check passes when the
// divergence is explained, and the assertions equal the committed
// planted-mismatch report that was written by hand from the SPEC.
func TestReportCheckEndToEnd(t *testing.T) {
	write := func(in Input) []byte {
		res, err := Evaluate(in)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		err = artifact.Write(&buf, artifact.Report{
			Meta:       artifact.Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed+derived"},
			Assertions: res.Assertions(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	planted := Input{Steps: one(notVis("Bob", "Iou:Iou"), bobAbsent(t))}
	got := write(planted)
	res, err := CheckReport(got, Allowlist{})
	if !errors.Is(err, ErrUnlistedMismatch) || len(res.Unlisted) != 1 {
		t.Fatalf("planted report: %v, %+v", err, res)
	}
	assertionsOf := func(b []byte) any {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m["assertions"]
	}
	if want := assertionsOf(readTestdata(t, "report-planted-mismatch.json")); !reflect.DeepEqual(assertionsOf(got), want) {
		t.Errorf("assertions differ from the committed planted report:\n got %v\nwant %v", assertionsOf(got), want)
	}
	explained := planted
	explained.Case, explained.Divergences = "C-03", allowFor(t, "C-03", "s1", "Bob", "Iou:Iou", "absent", "witness")
	if res, err := CheckReport(write(explained), explained.Divergences); err != nil || res.Explained != 1 {
		t.Errorf("explained report: %v, %+v", err, res)
	}
	// The same explained report against an empty allowlist fails: a
	// report cannot explain itself.
	if _, err := CheckReport(write(explained), Allowlist{}); !errors.Is(err, ErrUnlistedMismatch) {
		t.Errorf("a self-explaining report passed: %v", err)
	}
	// A clean evaluation has no diagnostics and passes.
	clean := Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(plain(t)))}
	if res, err := CheckReport(write(clean), Allowlist{}); err != nil || res.Diagnostics != 0 {
		t.Errorf("clean report: %v, %+v", err, res)
	}
}

// TestCommittedAllowlist is row K15: the shipped file is valid and its
// entry count is the number the design note states, so an entry cannot
// be added without editing the note.
func TestCommittedAllowlist(t *testing.T) {
	a, err := Committed()
	if err != nil {
		t.Fatalf("committed allowlist: %v", err)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "internal", "design", "m2-x6-agreement.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`Committed entries: ([0-9]+)`).FindAllStringSubmatch(string(b), -1)
	if len(m) == 0 {
		t.Fatal("the design note does not state the committed entry count")
	}
	for _, x := range m {
		if n, _ := strconv.Atoi(x[1]); n != a.Len() {
			t.Errorf("design note says %d committed entries, file has %d", n, a.Len())
		}
	}
	if a.Len() != 0 {
		t.Errorf("M2 requires zero unexplained and, until a corpus case needs one, zero explained divergences; got %d", a.Len())
	}
}

// ----------------------------------------------------------------------
// Guard mutations and checker self-tests.
// ----------------------------------------------------------------------

func failingAgree(t testing.TB, cfg config) []string {
	var ids []string
	for _, r := range agreeRows {
		if len(checkAgree(t, r, cfg)) > 0 {
			ids = append(ids, r.id)
		}
	}
	return ids
}

// TestAgreementGuardsAreNeeded switches each guard of the agreement
// rule off in turn and requires the rows that depend on it to fail.
func TestAgreementGuardsAreNeeded(t *testing.T) {
	off := func(f func(*config)) config { c := fullGuards; f(&c); return c }
	cases := []struct {
		name string
		cfg  config
		rows []string
	}{
		{"agreement recording", off(func(c *config) { c.agreement = false }),
			L("D03", "D04", "D05", "D06", "D12", "D17", "D21", "D22", "D23", "D24", "D25", "D26", "D27")},
		{"unverified nodes excluded", off(func(c *config) { c.skipUnverified = false }), nil},
		{"rule 2 trust of an absence", off(func(c *config) { c.completeness = false }), L("D09", "D10", "D11")},
		{"allowlist lookup", off(func(c *config) { c.explain = false }), L("D03", "D04", "D05", "D06", "D21", "D22", "D24", "D25", "D26")},
	}
	for _, c := range cases {
		ids := failingAgree(t, c.cfg)
		for _, want := range c.rows {
			if !slices.Contains(ids, want) {
				t.Errorf("guard %s off: row %s still passes (failing %v)", c.name, want, ids)
			}
		}
	}
	// The unmutated rows all pass (the same check as TestAgreementOracle,
	// kept here so the failing sets above are read against a clean base).
	if ids := failingAgree(t, fullGuards); len(ids) != 0 {
		t.Errorf("rows fail with every guard on: %v", ids)
	}
}

// TestReportCheckGuardIsNeeded: with the allowlist enforcement off, the
// rows that must fail the check pass it wrongly, so the check is not
// vacuous.
func TestReportCheckGuardIsNeeded(t *testing.T) {
	for _, r := range rRows {
		if r.unlisted == 0 {
			continue
		}
		if len(checkR(t, r, false)) == 0 {
			t.Errorf("row %s: the check passes with enforcement off", r.id)
		}
	}
}

// TestAgreementCheckersCanFail feeds the row checkers wrong expectations.
func TestAgreementCheckersCanFail(t *testing.T) {
	a := agreeRows[2] // D03
	wrong := []agreeRow{a, a, a, a}
	wrong[0].outcome = P
	wrong[1].diags = nil
	wrong[2].diags = []wantDiag{d("s1", "Bob", "present", "witness")}
	wrong[3].diags = []wantDiag{{"s1", "Bob", "absent", "witness", "DV-001"}}
	for i, r := range wrong {
		if len(checkAgree(t, r, fullGuards)) == 0 {
			t.Errorf("wrong agree expectation %d not reported", i)
		}
	}
	rr := rRows[1] // R02
	bad := []rRow{rr, rr, rr}
	bad[0].err = nil
	bad[1].unlisted = 0
	bad[2].diagnostics = 2
	for i, r := range bad {
		if len(checkR(t, r, true)) == 0 {
			t.Errorf("wrong report expectation %d not reported", i)
		}
	}
}

// ----------------------------------------------------------------------
// The table in the design note and the tests agree.
// ----------------------------------------------------------------------

// testOnlyRows are rows of the design note that a named test, not a
// table, implements: K15 (TestCommittedAllowlist), R12
// (TestReportCheckEndToEnd), M13 (TestMatrixGrid), U01 to U03 (the
// catalog tests), E03 and E06 (TestEmptyAndAggregation), S15
// (TestShapeErrorsDoNotEchoInput) and B01 to B06 (TestObservedBridgeFollowUps).
var testOnlyRows = L("K15", "R12", "M13", "U01", "U02", "U03", "E03", "E06", "S15", "B01", "B02", "B03", "B04", "B05", "B06")

var m2x6RowIDRe = regexp.MustCompile(`(?m)^\| ([DKRMUESB][0-9]{2}) \|`)

// TestM2X6TableMatchesDesignNote fails if a row id exists in the design
// note and not in the tests, or the other way round, or twice.
func TestM2X6TableMatchesDesignNote(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "internal", "design", "m2-x6-agreement.md"))
	if err != nil {
		t.Fatal(err)
	}
	var inDoc, inTest []string
	for _, m := range m2x6RowIDRe.FindAllStringSubmatch(string(b), -1) {
		inDoc = append(inDoc, m[1])
	}
	for _, r := range agreeRows {
		inTest = append(inTest, r.id)
	}
	for _, r := range kRows {
		inTest = append(inTest, r.id)
	}
	for _, r := range rRows {
		inTest = append(inTest, r.id)
	}
	for _, r := range matrixRows {
		inTest = append(inTest, r.id)
	}
	for _, r := range m2x6Rows {
		inTest = append(inTest, r.id)
	}
	inTest = append(inTest, testOnlyRows...)
	sort.Strings(inDoc)
	sort.Strings(inTest)
	for i := 1; i < len(inTest); i++ {
		if inTest[i] == inTest[i-1] {
			t.Errorf("row %s is implemented twice", inTest[i])
		}
	}
	if strings.Join(inDoc, ",") != strings.Join(inTest, ",") {
		t.Fatalf("design note rows %v != test rows %v", inDoc, inTest)
	}
}
