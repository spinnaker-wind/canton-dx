// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file implements section 9.4 of docs/design/m2-x6-agreement.md
// (rows M): what one cell of the visibility matrix may say. The central
// rule, from issue #291: a cell the evidence cannot decide is never drawn
// as "not visible".

import (
	"errors"
	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"slices"
	"testing"
)

// mRow is one row of section 9.4.
type mRow struct {
	id       string
	ev       func(testing.TB) StepEvidence
	party    string
	ref      string
	verified []string
	state    MatrixState
	reason   string
	err      error
}

var matrixRows = []mRow{
	{id: "M01", ev: func(t testing.TB) StepEvidence { return committed(plain(t)) }, party: "Charlie", ref: "Iou:Iou", state: MatrixNotVisible},
	{id: "M02", ev: func(t testing.TB) StepEvidence { return committed(plain(t)) }, party: "Alice", ref: "Iou:Iou", state: MatrixVisible},
	{id: "M03", ev: bobAbsent, party: "Bob", ref: "Iou:Iou", state: MatrixInconclusive, reason: ReasonDerivedMismatch},
	{id: "M04", ev: func(t testing.TB) StepEvidence {
		return with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: ReadTimeout} })
	}, party: "Charlie", ref: "Iou:Iou", state: MatrixInconclusive, reason: "INCOMPLETE-READ:TIMEOUT"},
	{id: "M05", ev: func(t testing.TB) StepEvidence {
		return with(committed(plain(t)), func(e *StepEvidence) { e.CommitConfirmed = false })
	}, party: "Charlie", ref: "Iou:Iou", state: MatrixInconclusive, reason: ReasonUnconfirmedCommit},
	{id: "M06", ev: func(testing.TB) StepEvidence { return rejected("authorization") }, party: "Charlie", ref: "Iou:Iou", state: MatrixInconclusive, reason: ReasonStepRejected},
	{id: "M07", ev: func(testing.TB) StepEvidence { return notRun }, party: "Charlie", ref: "Iou:Iou", state: MatrixInconclusive, reason: ReasonStepNotRun},
	{id: "M08", ev: func(testing.TB) StepEvidence { return committed(nil) }, party: "Charlie", ref: "Iou:Iou", state: MatrixInconclusive, reason: ReasonDerivedUnavailable},
	// M09: Charlie read completely and saw no Iou, and witnesses no
	// committed Iou node (the Iou lookup by key is inside a rollback).
	{id: "M09", ev: func(t testing.TB) StepEvidence { return committed(rolledBack(t)) }, party: "Charlie", ref: "Iou:Iou", state: MatrixNotVisible},
	{id: "M10", ev: func(t testing.TB) StepEvidence { return committed(iface(t)) }, party: "Bob", ref: "Iou:Iou", state: MatrixVisible},
	{id: "M11", ev: func(t testing.TB) StepEvidence {
		return with(committed(plain(t)), func(e *StepEvidence) {
			e.Reads["Charlie"] = PartyRead{Status: ReadComplete, Events: []Template{{ID: "not a template id"}}}
		})
	}, party: "Charlie", ref: "Iou:Iou", state: MatrixInconclusive, reason: ReasonAmbiguousTemplate},
	// M15: Charlie read completely and saw no Iou, but the Iou node is an
	// interface exercise, which stays inconclusive (C-06).
	{id: "M15", ev: func(t testing.TB) StepEvidence { return committed(iface(t)) }, party: "Charlie", ref: "Iou:Iou", state: MatrixNotVisible},
	{id: "M12", ev: func(t testing.TB) StepEvidence {
		return with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: "partial"} })
	}, party: "Charlie", ref: "Iou:Iou", err: ErrInvalidEvidence},
	{id: "M14", ev: func(t testing.TB) StepEvidence { return committed(plain(t)) }, party: "", ref: "Iou:Iou", err: ErrInvalidEvidence},
}

// checkMatrix runs one row under cfg and returns its mismatches.
func checkMatrix(t testing.TB, r mRow, cfg config) []string {
	got, err := visibilityCell(r.ev(t), r.party, r.ref, r.verified, cfg)
	if r.err != nil {
		if !errors.Is(err, r.err) {
			return []string{"error = " + errText(err) + ", want " + r.err.Error()}
		}
		if got != (MatrixCell{}) {
			return []string{"a cell was returned with an error"}
		}
		return nil
	}
	if err != nil {
		return []string{"unexpected error " + err.Error()}
	}
	if got.State != r.state || got.Reason != r.reason {
		return []string{"got " + string(got.State) + " " + got.Reason + ", want " + string(r.state) + " " + r.reason}
	}
	return nil
}

// TestMatrixOracle runs every row of section 9.4.
func TestMatrixOracle(t *testing.T) {
	for _, r := range matrixRows {
		for _, m := range checkMatrix(t, r, fullGuards) {
			t.Errorf("%s: %s", r.id, m)
		}
	}
	// The exported function is the fully guarded one.
	cell, err := VisibilityCell(committed(plain(t)), "Charlie", "Iou:Iou", nil)
	if err != nil || cell.State != MatrixNotVisible {
		t.Errorf("VisibilityCell = %+v, %v", cell, err)
	}
}

// TestMatrixGuardsAreNeeded switches the guards that the matrix relies
// on off in turn and requires named rows to fail.
func TestMatrixGuardsAreNeeded(t *testing.T) {
	off := func(f func(*config)) config { c := fullGuards; f(&c); return c }
	cases := []struct {
		name string
		cfg  config
		rows []string
	}{
		{"completeness (rule 2)", off(func(c *config) { c.completeness = false }), L("M04", "M05")},
		{"derived agreement (rule 1)", off(func(c *config) { c.derived = false }), L("M03", "M08")},
		// M09 no longer depends on rule 6 (rollback nodes are judged on
		// committed nodes only), and M15 no longer does either (an
		// interface exercise is decided by the ordinary exercise rules).
		// The grid below still requires that switching rule 6 off changes
		// at least one cell, which keeps the guard tested.
		{"unverified semantics (rule 6)", off(func(c *config) { c.unverified = false }), nil},
		{"shape", off(func(c *config) { c.shape = false }), L("M14")},
	}
	for _, c := range cases {
		var ids []string
		for _, r := range matrixRows {
			if len(checkMatrix(t, r, c.cfg)) > 0 {
				ids = append(ids, r.id)
			}
		}
		for _, want := range c.rows {
			if !slices.Contains(ids, want) {
				t.Errorf("guard %s off: row %s still passes (failing %v)", c.name, want, ids)
			}
		}
	}
}

// qbkPos is a non-exhaustive QueryByKey of the Iou, which stays unverified
// (C-07). The grid uses it so that switching rule 6 off is still
// visible now that interface exercises and exhaustive positive lookups
// are decided.
func qbkPos(t testing.TB) *Derived {
	d := mustDerive(t, iou, derive.Node{
		ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
		Children: []derive.Node{{
			ID: "k", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice"),
			LookupExhaustive: false, LookupFound: false,
		}},
	})
	d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
	return d
}

// gridViolations walks every combination of step status, read state,
// commit confirmation, derived view and party, and returns the
// combinations where the cell differs from an independent statement of
// the rule: "not visible" exactly when a not_visible assertion would
// pass (the step committed, the party's read is complete and holds no
// event, the commit is confirmed, the derived view is a non-witness and
// no case is unverified), and "visible" exactly when the step committed
// and the party's read holds the event.
func gridViolations(t *testing.T, cfg config) (violations, cells int) {
	t.Helper()
	statuses := []StepStatus{StepCommitted, StepRejected, StepNotRun}
	readStates := append([]ReadStatus{""}, readStatuses...) // "" = party not read
	derivations := map[string]func(testing.TB) *Derived{"none": func(testing.TB) *Derived { return nil }, "plain": plain, "rolledBack": rolledBack, "iface": iface, "qbkPos": qbkPos}
	for _, st := range statuses {
		for _, rs := range readStates {
			for _, seen := range []bool{false, true} {
				for _, confirmed := range []bool{false, true} {
					for dname, mk := range derivations {
						for _, party := range []string{"Bob", "Charlie"} {
							ev := StepEvidence{Status: st, CommitConfirmed: confirmed, Derived: mk(t), Reads: map[string]PartyRead{}}
							if rs != "" {
								r := PartyRead{Status: rs}
								if seen {
									r.Events = []Template{iou}
								}
								ev.Reads[party] = r
							}
							cell, err := visibilityCell(ev, party, "Iou:Iou", nil, cfg)
							if err != nil {
								t.Fatalf("unexpected error: %v", err)
							}
							cells++
							committed := st == StepCommitted
							read := rs != ""
							wantNot := committed && read && rs == ReadComplete && !seen && confirmed && ((dname == "plain" && party == "Charlie") || dname == "rolledBack" || (dname == "iface" && party == "Charlie"))
							wantVis := committed && read && seen
							want := MatrixInconclusive
							if wantNot {
								want = MatrixNotVisible
							} else if wantVis {
								want = MatrixVisible
							}
							if cell.State != want {
								violations++
							}
							if cell.State == MatrixInconclusive && cell.Reason == "" {
								violations++
							}
						}
					}
				}
			}
		}
	}
	return violations, cells
}

// TestMatrixGrid is row M13: the full grid agrees with the independent
// statement of the rule, and every guard that is switched off produces
// at least one violation, so the grid is not vacuous.
func TestMatrixGrid(t *testing.T) {
	if v, n := gridViolations(t, fullGuards); v != 0 || n < 400 {
		t.Fatalf("grid: %d violations in %d cells", v, n)
	}
	for _, c := range []struct {
		name string
		f    func(*config)
	}{
		{"completeness", func(c *config) { c.completeness = false }},
		{"derived", func(c *config) { c.derived = false }},
		{"unverified", func(c *config) { c.unverified = false }},
	} {
		cfg := fullGuards
		c.f(&cfg)
		if v, _ := gridViolations(t, cfg); v == 0 {
			t.Errorf("guard %s off: the grid sees no violation", c.name)
		}
	}
}
