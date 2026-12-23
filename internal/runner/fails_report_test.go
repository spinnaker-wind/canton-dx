// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
)

// failsCase describes one row in TestFailsExpectations covering how a
// step's Fails expectation interacts with ledger commit or rejection.
// The zero value is invalid because name and steps must be populated.
type failsCase struct {
	// name identifies this row in subtest logs, for example
	// "expected failure rejects and continues". Must be unique in table.
	name string
	// steps defines the in-memory sequence to run against the fake
	// ledger. At least one step is required so RunWith accepts it.
	steps []Step
	// reject decides whether SubmitAndWait returns a ledger error for
	// a given command; nil means every submit commits.
	reject func(ledger.SubmitRequest) error
	// wantCommitted lists the expected Committed state for each
	// executed step, in execution order; length equals executed steps.
	wantCommitted []bool
	// wantStatus lists the expected Report v1 step status ("ok" or
	// "failed") for each executed step, in execution order.
	wantStatus []string
	// wantOutcomes lists the expected pass or fail outcome for each
	// executed step's JUnit case and Report v1 assertion.
	wantOutcomes []exitcode.Outcome
	// wantReason reports whether each executed step must carry a
	// non-empty Reason on both its JUnit case and Report v1 assertion.
	wantReason []bool
}

// ledgerRejection returns the typed error *ledger.Client gives an HTTP
// 409 answer whose body is a ledger error with code, which the runner
// reads as a ledger rejection.
//
// code is the ledger error code id, such as "DAML_AUTHORIZATION_ERROR".
//
// The result wraps a *ledger.StatusError, as the client's redaction
// does, so only errors.As finds it.
func ledgerRejection(code string) error {
	return errors.Join(&ledger.StatusError{Status: 409, Code: code})
}

// rejectStepID builds a SubmitAndWait rejection predicate for Fake
// ledgers that fails any command whose CommandID ends with "-" + stepID.
//
// stepID is the scenario step identifier to reject, for example "first"
// or "steal". Valid values: non-empty valid step identifiers.
//
// The result is a rejection function returning ledgerRejection's error
// when req.CommandID targets stepID, or nil so earlier or later steps commit.
func rejectStepID(stepID string) func(ledger.SubmitRequest) error {
	// Return a closure bound to stepID so each test row stays self-contained.
	// req is the outgoing ledger submission whose CommandID has "<run>-<step>".
	return func(req ledger.SubmitRequest) error {
		if strings.HasSuffix(req.CommandID, "-"+stepID) {
			return ledgerRejection("DAML_AUTHORIZATION_ERROR")
		}
		return nil
	}
}

// stepWithFails constructs a single-party Step acting as Alice for
// TestFailsExpectations, either a template create or an Archive exercise.
//
// id is the step identifier placed in Step.ID (for example "first").
// fails sets Step.Fails to mark whether failure is expected.
// contract, when empty, produces a Create step on Iou:Iou; when
// non-empty, produces an Archive Exercise on that contract or selector.
//
// The result is a valid in-memory Step ready for RunWith.
func stepWithFails(id string, fails bool, contract string) Step {
	if contract == "" {
		return Step{
			ID:     id,
			ActAs:  []string{"Alice"},
			Fails:  fails,
			Create: &Create{Template: "Iou:Iou", Args: map[string]any{"owner": "$Alice"}},
		}
	}
	return Step{
		ID:       id,
		ActAs:    []string{"Alice"},
		Fails:    fails,
		Exercise: &Exercise{Contract: contract, Choice: "Archive", Args: map[string]any{}},
	}
}

// TestFailsExpectations verifies all four combinations of Step.Fails
// and ledger commit/rejection (expected success, unexpected failure,
// expected failure, unexpected success), plus substitution failure and
// continuation vs. stop behavior, using a Table-driven test and a
// Fake (test double).
//
// t is the Go test harness used to spawn subtests and record failures.
//
// Why: protects the contract that expected failures pass and continue
// while any mismatch fails with a non-empty reason and stops the run.
func TestFailsExpectations(t *testing.T) {
	// cases holds one row for each expectation outcome and stop rule.
	cases := []failsCase{
		{
			name:          "expected success commits and continues",
			steps:         []Step{stepWithFails("first", false, ""), stepWithFails("second", false, "")},
			wantCommitted: []bool{true, true},
			wantStatus:    []string{"ok", "ok"},
			wantOutcomes:  []exitcode.Outcome{exitcode.OutcomePass, exitcode.OutcomePass},
			wantReason:    []bool{false, false},
		},
		{
			name:          "expected success rejects and stops",
			steps:         []Step{stepWithFails("first", false, ""), stepWithFails("second", false, "")},
			reject:        rejectStepID("first"),
			wantCommitted: []bool{false},
			wantStatus:    []string{"failed"},
			wantOutcomes:  []exitcode.Outcome{exitcode.OutcomeFail},
			wantReason:    []bool{true},
		},
		{
			name:          "expected failure rejects, keeps its reason, and continues",
			steps:         []Step{stepWithFails("first", true, ""), stepWithFails("second", false, "")},
			reject:        rejectStepID("first"),
			wantCommitted: []bool{false, true},
			wantStatus:    []string{"failed", "ok"},
			wantOutcomes:  []exitcode.Outcome{exitcode.OutcomePass, exitcode.OutcomePass},
			wantReason:    []bool{true, false},
		},
		{
			name:          "expected failure commits and stops with non-empty reason",
			steps:         []Step{stepWithFails("first", true, ""), stepWithFails("second", false, "")},
			wantCommitted: []bool{true},
			wantStatus:    []string{"ok"},
			wantOutcomes:  []exitcode.Outcome{exitcode.OutcomeFail},
			wantReason:    []bool{true},
		},
		{
			name:          "substitution error in a Fails step is a hard failure and stops",
			steps:         []Step{stepWithFails("first", true, "$missing.result"), stepWithFails("second", false, "")},
			wantCommitted: []bool{false},
			wantStatus:    []string{"failed"},
			wantOutcomes:  []exitcode.Outcome{exitcode.OutcomeFail},
			wantReason:    []bool{true},
		},
	}

	// tc is the current scenario row; the slice index is discarded because
	// tc.name uniquely identifies the subtest.
	for _, tc := range cases {
		// sub is the subtest handle isolated to this table row.
		t.Run(tc.name, func(sub *testing.T) {
			// fake is an in-memory ledger double isolated to this row.
			fake := &Fake{Reject: tc.reject}
			// sc is the single-party scenario constructed from tc.steps.
			sc := Scenario{Name: "fails-check", Parties: []string{"Alice"}, Steps: tc.steps}
			// rep holds the executed steps, JUnit suite, and Report v1 doc.
			// err must be nil because step rejections surface in rep, not err.
			rep, err := RunWith(context.Background(), fake, sc, Deps{AdminUserID: "admin"})
			if err != nil {
				sub.Fatalf("RunWith returned error: %v", err)
			}
			// wantN is the expected number of executed steps for this row.
			wantN := len(tc.wantCommitted)
			if len(rep.Steps) != wantN || len(rep.Suite.Cases) != wantN || len(rep.Document.Steps) != len(tc.steps) || len(rep.Document.Assertions) != wantN {
				sub.Fatalf("counts mismatch: steps=%d cases=%d docSteps=%d docAssertions=%d, want %d",
					len(rep.Steps), len(rep.Suite.Cases), len(rep.Document.Steps), len(rep.Document.Assertions), wantN)
			}
			// skipped is each step after a stop; it must be recorded as skipped.
			for _, skipped := range rep.Document.Steps[wantN:] {
				if skipped.Status != "skipped" {
					sub.Errorf("doc step %q Status=%q, want skipped", skipped.ID, skipped.Status)
				}
			}
			// i indexes each executed step in execution order (0..wantN-1).
			for i := range wantN {
				if rep.Steps[i].Committed != tc.wantCommitted[i] {
					sub.Errorf("step[%d] Committed=%v, want %v", i, rep.Steps[i].Committed, tc.wantCommitted[i])
				}
				if rep.Document.Steps[i].Status != tc.wantStatus[i] {
					sub.Errorf("doc step[%d] Status=%q, want %q", i, rep.Document.Steps[i].Status, tc.wantStatus[i])
				}
				if rep.Suite.Cases[i].Outcome != tc.wantOutcomes[i] {
					sub.Errorf("junit case[%d] Outcome=%q, want %q", i, rep.Suite.Cases[i].Outcome, tc.wantOutcomes[i])
				}
				if rep.Document.Assertions[i].Outcome != string(tc.wantOutcomes[i]) {
					sub.Errorf("assertion[%d] Outcome=%q, want %q", i, rep.Document.Assertions[i].Outcome, tc.wantOutcomes[i])
				}
				// hasCaseReason and hasAssertReason verify both outputs carry
				// a diagnostic whenever the step did not commit, including an
				// expected failure that passes, and when an expected failure
				// commits; they are empty when an expected success commits.
				hasCaseReason := strings.TrimSpace(rep.Suite.Cases[i].Reason) != ""
				hasAssertReason := strings.TrimSpace(rep.Document.Assertions[i].Reason) != ""
				if hasCaseReason != tc.wantReason[i] || hasAssertReason != tc.wantReason[i] {
					sub.Errorf("step[%d] reason presence case=%v assert=%v, want %v (case=%q assert=%q)",
						i, hasCaseReason, hasAssertReason, tc.wantReason[i], rep.Suite.Cases[i].Reason, rep.Document.Assertions[i].Reason)
				}
			}
		})
	}
}

// TestReportV1DocumentAndWriteReport verifies that Run and RunWith
// populate Report v1 metadata defaults, honor Deps.Meta overrides while
// leaving ReadInterval nil, record allocated party ids for Normalization,
// emit valid Report v1 JSON via WriteReport, produce byte-identical
// normalized output across runs, and fail closed on nil receiver/writer.
//
// t is the Go test harness used to assert every Report v1 invariant.
//
// Why: guarantees downstream Report v1 consumers and golden comparisons
// work without duplicating artifact serialization in runner.
func TestReportV1DocumentAndWriteReport(t *testing.T) {
	// sc is a two-party scenario with one committed create and one
	// expected failure so normalized comparison covers both outcomes.
	sc := Scenario{
		Name:    "report-v1",
		Parties: []string{"Alice", "Bob"},
		Steps: []Step{
			{ID: "issue", ActAs: []string{"Alice"}, Create: &Create{Template: "Iou:Iou", Args: map[string]any{"owner": "$Alice"}}},
			{ID: "steal", ActAs: []string{"Bob"}, Fails: true, Exercise: &Exercise{Contract: "$issue.created[Iou:Iou]", Choice: "Archive", Args: map[string]any{}}},
		},
	}

	// firstRep captures the first run's Report; err must be nil.
	firstRep, err := Run(context.Background(), &Fake{Reject: rejectStepID("steal")}, sc, "admin")
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	// secondRep captures an independent second run with new party ids.
	// err must be nil so both Documents can be compared after Normalize.
	secondRep, err := Run(context.Background(), &Fake{Reject: rejectStepID("steal")}, sc, "admin")
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}

	if firstRep.Document.Schema != artifact.SchemaV1 || firstRep.Document.Sensitivity != artifact.SensitivityCrossParty {
		t.Fatalf("unexpected header: schema=%q sensitivity=%q", firstRep.Document.Schema, firstRep.Document.Sensitivity)
	}
	// wantMeta is the default metadata expected when Deps.Meta is zero.
	wantMeta := artifact.Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed", ClaimsScope: claims.Scope}
	if !reflect.DeepEqual(firstRep.Document.Meta, wantMeta) {
		t.Fatalf("default Meta=%+v, want %+v", firstRep.Document.Meta, wantMeta)
	}
	if !strings.HasPrefix(firstRep.Document.Parties["Alice"], "Alice-") || !strings.HasPrefix(firstRep.Document.Parties["Bob"], "Bob-") {
		t.Fatalf("unexpected allocated Parties map: %+v", firstRep.Document.Parties)
	}

	// rawBuf holds the JSON emitted by WriteReport.
	var rawBuf bytes.Buffer
	// err must be nil on valid Report.
	if err := firstRep.WriteReport(&rawBuf); err != nil {
		t.Fatalf("WriteReport: %v", err)
	}
	// decoded verifies required JSON keys matching schemas/report.v1.json.
	var decoded map[string]any
	// err must be nil for valid JSON.
	if err := json.Unmarshal(rawBuf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal report json: %v", err)
	}
	// reqKey checks each top-level required key in Report v1.
	for _, reqKey := range []string{"schema", "sensitivity", "meta", "parties", "steps", "assertions"} {
		// ok is whether reqKey is present; the map value is discarded
		// because only key presence matters.
		if _, ok := decoded[reqKey]; !ok {
			t.Errorf("report JSON missing key %q", reqKey)
		}
	}

	// normA and normB store normalized bytes from the two independent runs.
	var normA, normB bytes.Buffer
	// err must be nil.
	if err := artifact.WriteNormalized(&normA, firstRep.Document); err != nil {
		t.Fatalf("WriteNormalized first: %v", err)
	}
	// err must be nil.
	if err := artifact.WriteNormalized(&normB, secondRep.Document); err != nil {
		t.Fatalf("WriteNormalized second: %v", err)
	}
	if !bytes.Equal(normA.Bytes(), normB.Bytes()) {
		t.Fatalf("normalized reports differ across runs:\nA:\n%s\nB:\n%s", normA.String(), normB.String())
	}

	// customRep verifies Deps.Meta overrides while keeping ReadInterval nil.
	// err must be nil for a valid override run.
	customRep, err := RunWith(context.Background(), &Fake{Reject: rejectStepID("steal")}, sc, Deps{
		AdminUserID: "admin",
		Meta:        artifact.Meta{Cdx: "0.1.0-dev", Backend: "custom", ReadInterval: &artifact.ReadInterval{Before: "1", After: "2"}},
	})
	if err != nil {
		t.Fatalf("RunWith override: %v", err)
	}
	if customRep.Document.Meta.Backend != "custom" || customRep.Document.Meta.Cdx != "0.1.0-dev" || customRep.Document.Meta.Tier != "T2" || customRep.Document.Meta.ReadInterval != nil {
		t.Fatalf("override Meta=%+v", customRep.Document.Meta)
	}

	// nilRep checks WriteReport fails closed on a nil Report receiver.
	var nilRep *Report
	// err must be non-nil.
	if err := nilRep.WriteReport(&rawBuf); err == nil {
		t.Error("WriteReport on nil Report succeeded, want error")
	}
	// err must be non-nil.
	if err := firstRep.WriteReport(nil); err == nil {
		t.Error("WriteReport with nil writer succeeded, want error")
	}
}

// TestRunTypedNilLedgerFailsClosed verifies that Run and RunWith reject
// a typed-nil *Fake stored in the Ledger interface before touching any
// scenario state (Fail closed).
//
// t is the Go test harness used to report missing errors.
//
// Why: passing (*Fake)(nil) in a Ledger interface is non-nil as an
// interface value and would panic on AllocateParty without isTypedNil.
func TestRunTypedNilLedgerFailsClosed(t *testing.T) {
	// typedNil is a nil *Fake wrapped in a non-nil Ledger interface.
	var typedNil *Fake
	// sc is a minimal valid scenario so failure comes strictly from led.
	sc := Scenario{
		Name:    "typed-nil",
		Parties: []string{"Alice"},
		Steps:   []Step{{ID: "s1", ActAs: []string{"Alice"}, Create: &Create{Template: "Iou:Iou"}}},
	}
	// First *Report result is discarded because typedNil must fail closed.
	// errRun must be non-nil from Run.
	if _, errRun := Run(context.Background(), typedNil, sc, "admin"); errRun == nil {
		t.Error("Run with typed-nil Ledger succeeded, want error")
	}
	// First *Report result is discarded because typedNil must fail closed.
	// errWith must be non-nil from RunWith.
	if _, errWith := RunWith(context.Background(), typedNil, sc, Deps{}); errWith == nil {
		t.Error("RunWith with typed-nil Ledger succeeded, want error")
	}
}

// assertReasonClean reports whether reason is a sanitized, rune-safe
// clipped diagnostic: valid UTF-8, no ESC or control bytes (tab and
// newline are allowed, matching sanitize.String), and a kept prefix of
// at most maxReason bytes. When clip truncated, the stored value may
// also end with a Unicode ellipsis.
//
// t is the test harness used to record a failure on this field.
//
// name identifies which Reason field is being checked, for example
// "Steps[0].Reason".
//
// reason is the in-memory diagnostic string under test.
func assertReasonClean(t *testing.T, name, reason string) {
	t.Helper()
	if !utf8.ValidString(reason) {
		t.Errorf("%s is not valid UTF-8: %q", name, reason)
	}
	// r is each Unicode code point in reason; ESC, C0 (except tab and
	// newline), DEL, and C1 controls must not appear after sanitize.String.
	for _, r := range reason {
		if r == 0x1b || r == 0x7f || (r < 0x20 && r != 0x09 && r != 0x0a) || (r >= 0x80 && r <= 0x9f) {
			t.Errorf("%s contains control or ESC rune %U: %q", name, r, reason)
			break
		}
	}
	// prefix is the kept text before a clip ellipsis, or the whole
	// reason when clip did not truncate. Unit: bytes. It must not
	// exceed maxReason (256).
	prefix := reason
	if strings.HasSuffix(reason, "…") {
		prefix = strings.TrimSuffix(reason, "…")
	}
	if len(prefix) > maxReason {
		t.Errorf("%s kept prefix is %d bytes, want at most %d: %q", name, len(prefix), maxReason, reason)
	}
}

// runUnexpectedReject runs a one-step expected-success scenario whose
// only submit fails with errText, which the runner does not read as a
// ledger rejection, so the step is inconclusive with the error as its
// reason. It returns the Report. It fails the test if Run itself
// errors, the step committed, or the JUnit and assertion slices are
// the wrong length.
//
// t is the test harness used to fail fast on a setup mismatch.
//
// errText is the Error() string returned by the fake ledger's
// SubmitAndWait. It may be empty.
//
// The result is the populated Report for the failed step.
func runUnexpectedReject(t *testing.T, errText string) *Report {
	t.Helper()
	// fake is an in-memory ledger that fails the only submit with errText.
	// req is the outgoing submit; the command id is unused here.
	fake := &Fake{Reject: func(req ledger.SubmitRequest) error {
		return errors.New(errText)
	}}
	// sc is a one-step expected-success scenario, so the failure is
	// recorded as an inconclusive step; report Reason fields are always
	// populated, while Steps[0].Reason stays empty when the sanitized
	// error is empty.
	sc := Scenario{Name: "sanitize-reason", Parties: []string{"Alice"}, Steps: []Step{stepWithFails("issue", false, "")}}
	// rep is the run result whose Reason fields are under test.
	// err must be nil because a failed submit is recorded in rep.
	rep, err := Run(context.Background(), fake, sc, "admin")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rep.Steps) != 1 || rep.Steps[0].Committed || len(rep.Suite.Cases) != 1 || len(rep.Document.Assertions) != 1 {
		t.Fatalf("unexpected report: steps=%+v cases=%+v assertions=%+v", rep.Steps, rep.Suite.Cases, rep.Document.Assertions)
	}
	return rep
}

// TestFailReasonSanitizesAndClipsRunes verifies that a ledger error
// containing ESC/CSI sequences, other control bytes, and a multibyte
// rune that a raw 256-byte slice would split is stored as a clean,
// valid-UTF-8 Reason on the step outcome, the JUnit case, and the
// Report v1 assertion, after sanitize.String and a rune-boundary clip
// (Fail closed). Table-driven subtests also cover an exact 256-byte
// cap (kept verbatim, no ellipsis) and an empty error (nonEmptyReason
// fallback on the JUnit case and Report v1 assertion).
//
// t is the Go test harness used to record failures.
//
// Why: callers read these Reason fields in memory before junit.Write
// or artifact.Write sanitize on serialization, and a mid-rune slice
// would leave invalid UTF-8 in the report; exact-cap and empty inputs
// must not be truncated or left without a fallback diagnostic.
func TestFailReasonSanitizesAndClipsRunes(t *testing.T) {
	// dirty is a ledger error body that starts with an ANSI CSI color
	// sequence and a C0 control byte, then 249 ASCII "a"s so a 2-byte
	// "é" sits across byte 256 of the unsanitized string, then four
	// "b"s and a 3-byte euro sign "€" so that after sanitizing, "€"
	// still straddles the 256-byte cap.
	dirty := "\x1b[31m" + "\x01" + strings.Repeat("a", 249) + "é" + strings.Repeat("b", 4) + "€" + "TAIL"
	// rep is the run result whose Reason fields must be clean.
	rep := runUnexpectedReject(t, dirty)
	assertReasonClean(t, "Steps[0].Reason", rep.Steps[0].Reason)
	assertReasonClean(t, "Suite.Cases[0].Reason", rep.Suite.Cases[0].Reason)
	assertReasonClean(t, "Document.Assertions[0].Reason", rep.Document.Assertions[0].Reason)
	// reason is the shared in-memory diagnostic; all three fields
	// should carry the same sanitized, clipped text.
	reason := rep.Steps[0].Reason
	if rep.Suite.Cases[0].Reason != reason || rep.Document.Assertions[0].Reason != reason {
		t.Errorf("Reason fields differ: step=%q case=%q assertion=%q", reason, rep.Suite.Cases[0].Reason, rep.Document.Assertions[0].Reason)
	}
	if strings.Contains(reason, "\x1b") || strings.Contains(reason, "\x01") || strings.Contains(reason, "TAIL") || strings.Contains(reason, "€") {
		t.Errorf("reason still holds unsanitized or unclipped text: %q", reason)
	}
	if !strings.Contains(reason, "é") || !strings.HasSuffix(reason, "…") {
		t.Errorf("reason=%q, want sanitized prefix ending in é and a clip ellipsis", reason)
	}

	// ascii256 is a sanitized error of exactly maxReason ASCII bytes.
	ascii256 := strings.Repeat("a", maxReason)
	// accent256 is a sanitized error of exactly maxReason bytes ending in é.
	accent256 := strings.Repeat("a", maxReason-2) + "é"
	// cases covers exact-cap and empty-error boundaries of fail and clip
	// (Table-driven test).
	cases := []struct {
		// name identifies this row in subtest logs.
		name string
		// errText is the Error() string the fake ledger returns.
		errText string
		// wantStep is the expected Steps[0].Reason after sanitize and clip.
		wantStep string
		// wantReport is the expected JUnit and Report v1 assertion Reason.
		wantReport string
	}{
		{"exact 256 ASCII bytes are kept verbatim", ascii256, ascii256, ascii256},
		{"exact 256-byte prefix ending in é is kept verbatim", accent256, accent256, accent256},
		{"empty error uses the run interrupted fallback on report reasons", "", "", "run interrupted"},
	}
	// tc is the current boundary row; the slice index is discarded
	// because tc.name uniquely identifies the subtest.
	for _, tc := range cases {
		// sub is the subtest handle isolated to this table row.
		t.Run(tc.name, func(sub *testing.T) {
			// got is the report for a reject whose Error() is tc.errText.
			got := runUnexpectedReject(sub, tc.errText)
			if got.Steps[0].Reason != tc.wantStep || got.Suite.Cases[0].Reason != tc.wantReport || got.Document.Assertions[0].Reason != tc.wantReport {
				sub.Errorf("reasons step=%q case=%q assertion=%q, want step %q report %q", got.Steps[0].Reason, got.Suite.Cases[0].Reason, got.Document.Assertions[0].Reason, tc.wantStep, tc.wantReport)
			}
		})
	}
}
