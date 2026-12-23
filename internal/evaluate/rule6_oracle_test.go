// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file implements sections 9.5 and 9.6 of
// docs/design/m2-x6-agreement.md: the unverified-semantics rows (U), the
// empty-evaluation and aggregation rows (E), the assertion-shape
// refusals (S) and the read-bridge follow-ups (B), with their failing
// twins and guard mutations. The rows were written from SPEC section 5
// rules 5 and 6 and from the independent security review follow-ups of PR #304 and #305.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/observe"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// ifaceInRollback is an interface exercise with a rollback inside it:
// the create is affected by two open cases, C-06 and C-08.
func ifaceInRollback(t testing.TB) *Derived {
	return mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Interface: true, Signatories: L("Alice"), Actors: L("Alice"),
		Children: []derive.Node{{ID: "rb", Kind: derive.KindRollback, Children: []derive.Node{
			{ID: "c", Kind: derive.KindCreate, Signatories: L("Alice"), Observers: L("Bob")}}}}})
}

// bobAbsentDivulged is a divulged commit where Bob's complete read holds
// no Iou.
func bobAbsentDivulged(t testing.TB) StepEvidence {
	return with(committed(divulged(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") })
}

// m2x6Rows are the rows of sections 9.5 and 9.6 that are table driven.
// They use the oracleRow type and checkRow of the evaluator tests.
var m2x6Rows = []oracleRow{
	// unverified semantics
	{id: "U04", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(ifaceInRollback(t)))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-06"},
	{id: "U05", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(ifaceInRollback(t))), VerifiedCases: L("C-05")}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-06"},
	{id: "U06", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Bob", "Iou:Iou"), bobAbsentDivulged(t))} }, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-05"},
	{id: "U07", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), bobAbsentDivulged(t)), VerifiedCases: L("C-05")}
	}, outcome: I, reason: ReasonDerivedMismatch},
	{id: "U08", in: func(t testing.TB) Input { return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(divulged(t)))} }, hasCode: true, code: exitcode.Inconclusive},
	{id: "U09", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(divulged(t))), VerifiedCases: L("C-07")}
	}, err: ErrInvalidEvidence},
	{id: "U10", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(divulged(t))), VerifiedCases: L("C-08")}
	}, err: ErrInvalidEvidence},
	{id: "U11", in: func(t testing.TB) Input {
		return Input{Steps: []Step{{ID: "s1", Evidence: bobAbsentDivulged(t)}}, Invariants: never("Bob")}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-05"},

	// empty evaluations and aggregation
	{id: "E01", in: func(testing.TB) Input { return Input{} }, hasCode: true, code: exitcode.Inconclusive},
	{id: "E02", in: func(t testing.TB) Input { return Input{Steps: twoSteps(committed(plain(t)), committed(plain(t)))} }, hasCode: true, code: exitcode.Inconclusive},
	{id: "E04", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(rejected("authorization"), rejected("not_found")), Invariants: never("Charlie")}
	}, hasCode: true, code: exitcode.Inconclusive},
	{id: "E05", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(plain(t)))} }, hasCode: true, code: exitcode.OK},

	// assertion shape (independent security review LOW-1 and LOW-2 of the PR #304 review)
	{id: "S01", in: func(t testing.TB) Input {
		return Input{Steps: one(&scenario.Expect{Authorizers: &scenario.Authorizers{}}, committed(plain(t)))}
	}, err: ErrInvalidEvidence},
	{id: "S02", in: func(t testing.TB) Input {
		return Input{Steps: one(&scenario.Expect{Authorizers: &scenario.Authorizers{Exactly: L("Alice"), Includes: L("Bob")}}, committed(plain(t)))}
	}, err: ErrInvalidEvidence},
	{id: "S03", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Charlie", ""), committed(plain(t)))} }, err: ErrInvalidEvidence},
	{id: "S04", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Charlie", "#:Iou"), committed(plain(t)))} }, err: ErrInvalidEvidence},
	{id: "S05", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Charlie", "#iou"), committed(plain(t)))} }, err: ErrInvalidEvidence},
	{id: "S06", in: func(t testing.TB) Input { return Input{Steps: one(vis("Alice", "Iou"), committed(plain(t)))} }, err: ErrInvalidEvidence},
	{id: "S07", in: func(t testing.TB) Input { return Input{Steps: one(vis("", "Iou:Iou"), committed(plain(t)))} }, err: ErrInvalidEvidence},
	{id: "S08", in: func(t testing.TB) Input {
		return Input{Steps: one(nil, committed(plain(t))), Invariants: []scenario.Invariant{{Never: &scenario.Never{Party: "Charlie", Sees: ""}}}}
	}, err: ErrInvalidEvidence},
	{id: "S09", in: func(t testing.TB) Input {
		return Input{Steps: one(nil, committed(plain(t))), Invariants: []scenario.Invariant{{Never: &scenario.Never{Party: "", Sees: "Iou:Iou"}}}}
	}, err: ErrInvalidEvidence},
	{id: "S10", in: func(t testing.TB) Input {
		return Input{Steps: one(nil, committed(plain(t))), Invariants: []scenario.Invariant{{Never: &scenario.Never{Party: "Charlie", Sees: "#:Iou:Iou"}}}}
	}, err: ErrInvalidEvidence},
	{id: "S11", in: steps(one(failsAs("timeout"), rejected("authorization"))), err: ErrInvalidEvidence},
	{id: "S12", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(nil), func(e *StepEvidence) { e.Derived = &Derived{} }))}
	}, err: ErrInvalidEvidence},
	{id: "S13", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Alice", "Iou:Iou"), with(rejected("authorization"), func(e *StepEvidence) { e.Derived = &Derived{} }))}
	}, outcome: F, reason: ReasonStepRejected},
	{id: "S14", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Finance.Iou:Iou"), committed(plain(t)))}
	}, outcome: P},
}

// TestRule6AndShapeOracle runs every row of this file's tables.
func TestRule6AndShapeOracle(t *testing.T) {
	for _, r := range m2x6Rows {
		for _, m := range checkRow(t, r, fullGuards) {
			t.Errorf("%s: %s", r.id, m)
		}
	}
}

// TestShapeGuardIsNeeded: with the shape re-check off, every refusal row
// of section 9.6 stops refusing, so the re-check is not vacuous.
func TestShapeGuardIsNeeded(t *testing.T) {
	cfg := fullGuards
	cfg.shape = false
	for _, r := range m2x6Rows {
		if !strings.HasPrefix(r.id, "S") || r.err == nil {
			continue
		}
		if len(checkRow(t, r, cfg)) == 0 {
			t.Errorf("row %s still refuses with the shape guard off", r.id)
		}
	}
}

// TestRule6GuardIsNeeded: with rule 6 off the divulged and interface
// rows stop being inconclusive.
func TestRule6GuardIsNeeded(t *testing.T) {
	cfg := fullGuards
	cfg.unverified = false
	failing := map[string]bool{}
	for _, r := range m2x6Rows {
		failing[r.id] = len(checkRow(t, r, cfg)) > 0
	}
	for _, id := range L("U04", "U05", "U06", "U08", "U11") {
		if !failing[id] {
			t.Errorf("row %s still passes with rule 6 off", id)
		}
	}
	for _, r := range agreeRows {
		if r.id == "D15" || r.id == "D14" {
			if len(checkAgree(t, r, cfg)) == 0 {
				t.Errorf("row %s still passes with rule 6 off", r.id)
			}
		}
	}
}

// TestUnverifiedEvidenceListsEveryOpenCase: rows U04 and U05 name the
// smallest open case and list all of them, and verifying C-05 hides none.
func TestUnverifiedEvidenceListsEveryOpenCase(t *testing.T) {
	for _, verified := range [][]string{nil, L("C-05")} {
		res, err := Evaluate(Input{Steps: one(vis("Bob", "Iou:Iou"), committed(ifaceInRollback(t))), VerifiedCases: verified})
		if err != nil {
			t.Fatal(err)
		}
		got, _ := res.Entries[0].Evidence["unverified"].([]string)
		if !slices.Equal(got, L("C-06", "C-08")) {
			t.Errorf("verified %v: evidence.unverified = %v, want [C-06 C-08]", verified, got)
		}
	}
}

// TestUnverifiedCatalog covers rows U01, U02 and U03.
func TestUnverifiedCatalog(t *testing.T) {
	cat := UnverifiedCases()
	var ids []string
	for _, c := range cat {
		ids = append(ids, c.ID)
		if strings.TrimSpace(c.Subject) == "" {
			t.Errorf("%s: no subject", c.ID)
		}
		if c.Verifiable != (c.ID == "C-05") {
			t.Errorf("%s: Verifiable = %v", c.ID, c.Verifiable)
		}
	}
	if strings.Join(ids, ",") != "C-05,C-06,C-07,C-08" {
		t.Fatalf("catalog ids %v", ids)
	}
	// U02: the result is a copy.
	cat[0].ID = "X-99"
	if UnverifiedCases()[0].ID != "C-05" {
		t.Error("the catalog was changed through its result")
	}
	// The derive engine's flags are in the catalog, so a new flag cannot
	// be forgotten here; and only catalog cases can be marked verified.
	for _, c := range []string{derive.CaseInterface, derive.CaseKeyLookup, derive.CaseRollback} {
		if !slices.Contains(ids, c) {
			t.Errorf("derive flag %s is not in the catalog", c)
		}
	}
	// U03: the docs name every case.
	for _, f := range []string{filepath.Join("..", "..", "docs", "scenario-format.md"), filepath.Join("..", "..", "docs", "internal", "design", "m2-x6-agreement.md")} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			if !strings.Contains(string(b), id) {
				t.Errorf("%s does not name %s", f, id)
			}
		}
	}
}

// TestEmptyAndAggregation covers rows E03 and E06.
func TestEmptyAndAggregation(t *testing.T) {
	if got := (Result{}).Code(); got != exitcode.Inconclusive {
		t.Errorf("E03: the zero Result exits %d, want 6", got)
	}
	res, err := Evaluate(Input{Steps: one(vis("Charlie", "Iou:Iou"), charlieSaw(t))})
	if err != nil {
		t.Fatal(err)
	}
	if res.Code() != exitcode.OK || len(res.Unexplained()) != 1 || len(res.Diagnostics()) != 1 {
		t.Errorf("E06: code %d, %d unexplained, %d diagnostics", res.Code(), len(res.Unexplained()), len(res.Diagnostics()))
	}
}

// TestShapeErrorsDoNotEchoInput is row S15.
func TestShapeErrorsDoNotEchoInput(t *testing.T) {
	const mark = "ZZMARKZZ"
	ins := []Input{
		{Steps: one(notVis("Charlie", mark), committed(plain(t)))},
		{Steps: one(notVis(mark, mark+":"), committed(plain(t)))},
		{Steps: one(&scenario.Expect{Fails: &scenario.FailsExpect{Category: mark}}, rejected("authorization"))},
		{Steps: one(nil, committed(plain(t))), Invariants: []scenario.Invariant{{Never: &scenario.Never{Party: mark, Sees: mark}}}},
	}
	for i, in := range ins {
		_, err := Evaluate(in)
		if err == nil {
			t.Fatalf("input %d accepted", i)
		}
		if strings.Contains(err.Error(), mark) {
			t.Errorf("input %d: error echoes input: %q", i, err)
		}
	}
	if _, err := VisibilityCell(committed(plain(t)), mark, mark, nil); err == nil || strings.Contains(err.Error(), mark) {
		t.Errorf("matrix cell error: %v", err)
	}
}

// TestObservedBridgeFollowUps covers rows B01 to B06 (independent security review LOW-1
// and LOW-2 of the PR #305 review).
func TestObservedBridgeFollowUps(t *testing.T) {
	syms := map[string]string{"Alice::fp": "Alice"}
	// B01: a typed nil is refused, and does not panic.
	var typedNil *observe.InconclusiveError
	if _, err := PartyReadsFromObserve(syms, nil, error(typedNil)); !errors.Is(err, ErrInvalidEvidence) {
		t.Errorf("B01: err = %v", err)
	}
	// B02 to B04: blank symbols are refused.
	for id, sym := range map[string]string{"B02": "", "B03": "   ", "B04": "\t\n"} {
		if _, err := PartyReadsFromObserve(map[string]string{"Alice::fp": sym}, nil, nil); !errors.Is(err, ErrInvalidEvidence) {
			t.Errorf("%s: symbol %q: err = %v", id, sym, err)
		}
	}
	// B05: a name with spaces around it is accepted unchanged.
	got, err := PartyReadsFromObserve(map[string]string{"Alice::fp": " Alice "}, []observe.Projection{{Party: "Alice::fp"}}, nil)
	if err != nil || got[" Alice "].Status != ReadComplete {
		t.Errorf("B05: %v, %v", got, err)
	}
	// B06: a real verdict still names its party and cause.
	inc := &observe.InconclusiveError{Reason: observe.IncompleteRead, Party: "Alice::fp", Cause: observe.Cause("timeout")}
	got, err = PartyReadsFromObserve(syms, nil, inc)
	if err != nil || len(got) != 1 || got["Alice"].Status != ReadTimeout {
		t.Errorf("B06: %v, %v", got, err)
	}
	// The refusals never echo the symbol.
	if _, err := PartyReadsFromObserve(map[string]string{"Alice::fp": "  "}, nil, nil); err == nil || strings.Contains(err.Error(), "Alice::fp") {
		t.Errorf("error echoes the party id: %v", err)
	}
}

// TestDiagnosticEvidenceIsJSONSafe: the evidence of an entry with
// diagnostics encodes to JSON and decodes to the same list, so it can
// travel through the report writer.
func TestDiagnosticEvidenceIsJSONSafe(t *testing.T) {
	res, err := Evaluate(d03(t))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(res.Assertions()[0].Evidence)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	list, ok := back["diagnostics"].([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("diagnostics = %v", back["diagnostics"])
	}
}
