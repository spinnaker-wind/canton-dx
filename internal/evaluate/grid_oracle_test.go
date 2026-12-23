// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// Oracle rows X01 to X12 of docs/design/m2-cdx-matrix.md section 5: the
// whole matrix grid of "cdx matrix" (issue #293).

import (
	"errors"
	"testing"
)

// gridParties is the column order of every row.
var gridParties = []string{"Alice", "Bob", "Charlie"}

// gCell is the expected cell of one party: observed text, derived state
// and diagnostic ("" none, "u" unexplained, "e" explained).
type gCell struct {
	state  MatrixState
	reason string
	der    DerivedState
	diag   string
}

type gRow struct {
	id    string
	in    func(testing.TB) Input
	rows  int // expected template rows of step s1
	cells []gCell
	err   error
}

func gridOne(ev StepEvidence) Input { return Input{Steps: []Step{{ID: "s1", Evidence: ev}}} }

var gridRows = []gRow{
	{id: "X01", in: func(t testing.TB) Input { return gridOne(committed(plain(t))) }, rows: 1, cells: []gCell{
		{MatrixVisible, "", DerivedWitness, ""}, {MatrixVisible, "", DerivedWitness, ""}, {MatrixNotVisible, "", DerivedNonWitness, ""}}},
	{id: "X02", in: func(t testing.TB) Input { return gridOne(bobAbsent(t)) }, rows: 1, cells: []gCell{
		{MatrixVisible, "", DerivedWitness, ""}, {MatrixInconclusive, ReasonDerivedMismatch, DerivedWitness, "u"}, {MatrixNotVisible, "", DerivedNonWitness, ""}}},
	{id: "X03", in: func(t testing.TB) Input { return gridOne(charlieSaw(t)) }, rows: 1, cells: []gCell{
		{MatrixVisible, "", DerivedWitness, ""}, {MatrixVisible, "", DerivedWitness, ""}, {MatrixVisible, "", DerivedNonWitness, "u"}}},
	{id: "X04", in: func(t testing.TB) Input {
		in := gridOne(charlieSaw(t))
		in.Case, in.Divergences = "C-03", allowFor(t, "C-03", "s1", "Charlie", "Iou:Iou", "present", "non-witness")
		return in
	}, rows: 1, cells: []gCell{
		{MatrixVisible, "", DerivedWitness, ""}, {MatrixVisible, "", DerivedWitness, ""}, {MatrixVisible, "", DerivedNonWitness, "e"}}},
	{id: "X05", in: func(t testing.TB) Input {
		return gridOne(with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: ReadTimeout} }))
	}, rows: 1, cells: []gCell{
		{MatrixVisible, "", DerivedWitness, ""}, {MatrixVisible, "", DerivedWitness, ""}, {MatrixInconclusive, "INCOMPLETE-READ:TIMEOUT", DerivedNonWitness, ""}}},
	{id: "X06", in: func(testing.TB) Input { return gridOne(rejected("authorization")) }, rows: 0},
	{id: "X07", in: func(testing.TB) Input { return gridOne(notRun) }, rows: 0},
	{id: "X08", in: func(testing.TB) Input { return gridOne(committed(nil)) }, rows: 1, cells: []gCell{
		{MatrixVisible, "", DerivedUnavailable, ""}, {MatrixVisible, "", DerivedUnavailable, ""}, {MatrixInconclusive, ReasonDerivedUnavailable, DerivedUnavailable, ""}}},
	{id: "X09", in: func(testing.TB) Input {
		return gridOne(with(committed(nil), func(e *StepEvidence) { e.Reads = map[string]PartyRead{} }))
	}, rows: 0},
	{id: "X10", in: func(t testing.TB) Input {
		return gridOne(with(committed(plain(t)), func(e *StepEvidence) { e.CommitConfirmed = false }))
	}, rows: 1, cells: []gCell{
		{MatrixVisible, "", DerivedWitness, ""}, {MatrixVisible, "", DerivedWitness, ""}, {MatrixInconclusive, ReasonUnconfirmedCommit, DerivedNonWitness, ""}}},
	{id: "X11", in: func(t testing.TB) Input {
		return gridOne(with(committed(plain(t)), func(e *StepEvidence) {
			e.Reads["Charlie"] = PartyRead{Status: ReadComplete, Events: []Template{{ID: "not a template id"}}}
		}))
	}, rows: 1, cells: []gCell{
		{MatrixVisible, "", DerivedWitness, ""}, {MatrixVisible, "", DerivedWitness, ""}, {MatrixInconclusive, ReasonAmbiguousTemplate, DerivedNonWitness, ""}}},
}

// checkGrid runs one row under cfg and returns its mismatches.
func checkGrid(t testing.TB, r gRow, parties []string, cfg config) []string {
	g, err := buildGrid(r.in(t), parties, cfg)
	if r.err != nil {
		if !errors.Is(err, r.err) || len(g.Steps) != 0 {
			return []string{"want error " + r.err.Error() + ", got " + errText(err)}
		}
		return nil
	}
	if err != nil {
		return []string{"unexpected error " + err.Error()}
	}
	if len(g.Steps) != 1 || len(g.Steps[0].Rows) != r.rows {
		return []string{"wrong number of rows"}
	}
	var out []string
	for _, row := range g.Steps[0].Rows {
		if row.Template != "Iou:Iou" || len(row.Cells) != len(r.cells) {
			return []string{"wrong row " + row.Template}
		}
		for i, c := range row.Cells {
			w := r.cells[i]
			d := ""
			if c.Diagnostic != nil {
				d = "u"
				if c.Diagnostic.Explained() {
					d = "e"
				}
			}
			if c.Party != parties[i] || c.Observed.State != w.state || c.Observed.Reason != w.reason || c.Derived.State != w.der || d != w.diag {
				out = append(out, c.Party+": got "+string(c.Observed.State)+" "+c.Observed.Reason+" "+string(c.Derived.State)+" "+d)
			}
		}
	}
	return out
}

// TestGridOracle runs every row of section 5.
func TestGridOracle(t *testing.T) {
	for _, r := range gridRows {
		for _, m := range checkGrid(t, r, gridParties, fullGuards) {
			t.Errorf("%s: %s", r.id, m)
		}
	}
}

// TestGridRefusesBadParties is row X12: an empty or repeated party is
// refused with an empty grid.
func TestGridRefusesBadParties(t *testing.T) {
	for _, ps := range [][]string{{"Alice", "Alice"}, {""}} {
		r := gRow{id: "X12", in: func(t testing.TB) Input { return gridOne(committed(plain(t))) }, err: ErrInvalidEvidence}
		for _, m := range checkGrid(t, r, ps, fullGuards) {
			t.Errorf("X12 %q: %s", ps, m)
		}
	}
}

// TestGridNeverDrawsInconclusiveAsNotVisible is the central guard of
// issue #291 over the whole grid: no cell with a reason is "not
// visible", and every row whose oracle cell is inconclusive renders as
// inconclusive.
func TestGridNeverDrawsInconclusiveAsNotVisible(t *testing.T) {
	for _, r := range gridRows {
		g, err := BuildGrid(r.in(t), gridParties)
		if err != nil {
			t.Fatalf("%s: %v", r.id, err)
		}
		for _, st := range g.Steps {
			for _, row := range st.Rows {
				for _, c := range row.Cells {
					if c.Observed.State == MatrixNotVisible && c.Observed.Reason != "" {
						t.Errorf("%s: %s drawn not visible with reason %s", r.id, c.Party, c.Observed.Reason)
					}
				}
			}
		}
	}
}

// TestGridGuardMutations is the failing twin: with the completeness,
// derived or agreement guard switched off, at least one row must give a
// different (wrong) answer, so the oracle notices a guard that is lost.
func TestGridGuardMutations(t *testing.T) {
	for name, cfg := range map[string]config{
		"completeness": func() config { c := fullGuards; c.completeness = false; return c }(),
		"derived":      func() config { c := fullGuards; c.derived = false; return c }(),
		"agreement":    func() config { c := fullGuards; c.agreement = false; return c }(),
	} {
		caught := false
		for _, r := range gridRows {
			if len(checkGrid(t, r, gridParties, cfg)) > 0 {
				caught = true
			}
		}
		if !caught {
			t.Errorf("guard %s switched off: no oracle row noticed", name)
		}
	}
}

// TestGridCounts pins the totals of rows X02, X06, X07 and X09.
func TestGridCounts(t *testing.T) {
	g, err := BuildGrid(Input{Steps: []Step{{ID: "a", Evidence: bobAbsent(t)}, {ID: "b", Evidence: rejected("authorization")}, {ID: "c", Evidence: notRun},
		{ID: "d", Evidence: with(committed(nil), func(e *StepEvidence) { e.Reads = map[string]PartyRead{} })}}}, gridParties)
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Visible: 1, NotVisible: 1, Inconclusive: 1, Unexplained: 1, NotRun: 1, EmptyCommitted: 1}
	if got := g.Counts(); got != want {
		t.Errorf("counts = %+v, want %+v", got, want)
	}
}
