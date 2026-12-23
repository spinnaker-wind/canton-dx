// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Unit tests of "cdx matrix" (issue #293): the renderer against the
// spec-first corpus goldens, the exit mapping (design note section 3),
// the command line, the stderr prefix and the fault-injection party match.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
)

// cell builds one grid cell.
func cell(p string, st evaluate.MatrixState, reason string, d evaluate.DerivedState, diag *evaluate.Diagnostic) evaluate.GridCell {
	return evaluate.GridCell{Party: p, Observed: evaluate.MatrixCell{State: st, Reason: reason}, Derived: evaluate.DerivedCell{State: d}, Diagnostic: diag}
}

// oneStepGrid is a one-step, one-template grid over Alice, Bob, Carol.
func oneStepGrid(step, tmpl string, cells ...evaluate.GridCell) evaluate.Grid {
	return evaluate.Grid{Parties: []string{"Alice", "Bob", "Carol"}, Steps: []evaluate.GridStep{{ID: step, Status: evaluate.StepCommitted,
		Rows: []evaluate.GridRow{{Template: tmpl, Cells: cells}}}}}
}

// c01Grid is the C-01 oracle (design note section 5, row C01-M).
func c01Grid() evaluate.Grid {
	return oneStepGrid("create-note", "C01:ObservedNote",
		cell("Alice", evaluate.MatrixVisible, "", evaluate.DerivedWitness, nil),
		cell("Bob", evaluate.MatrixVisible, "", evaluate.DerivedWitness, nil),
		cell("Carol", evaluate.MatrixNotVisible, "", evaluate.DerivedNonWitness, nil))
}

// hiddenBobGrid is the planted disagreement twin of C-01 (row C01-H).
func hiddenBobGrid() evaluate.Grid {
	d := &evaluate.Diagnostic{Code: evaluate.DiagnosticDerivedMismatch, Step: "create-note", Party: "Bob", Template: "C01:ObservedNote", Observed: "absent", Derived: "witness", Case: "C-01"}
	return oneStepGrid("create-note", "C01:ObservedNote",
		cell("Alice", evaluate.MatrixVisible, "", evaluate.DerivedWitness, nil),
		cell("Bob", evaluate.MatrixInconclusive, evaluate.ReasonDerivedMismatch, evaluate.DerivedWitness, d),
		cell("Carol", evaluate.MatrixNotVisible, "", evaluate.DerivedNonWitness, nil))
}

// c11Grid is the C-11 oracle; mutant adds Carol as a stakeholder.
func c11Grid(mutant bool) evaluate.Grid {
	carol := cell("Carol", evaluate.MatrixNotVisible, "", evaluate.DerivedNonWitness, nil)
	if mutant {
		carol = cell("Carol", evaluate.MatrixVisible, "", evaluate.DerivedWitness, nil)
	}
	return oneStepGrid("create-guarded", "C11:Guarded",
		cell("Alice", evaluate.MatrixVisible, "", evaluate.DerivedWitness, nil),
		cell("Bob", evaluate.MatrixVisible, "", evaluate.DerivedWitness, nil), carol)
}

func readCorpus(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "corpus", rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestMatrixRenderMatchesSpecFirstGoldens renders the oracle grids and
// compares them byte for byte with the committed spec-first goldens
// (the same files the sdk job compares live output with).
func TestMatrixRenderMatchesSpecFirstGoldens(t *testing.T) {
	cases := []struct {
		name, golden string
		g            evaluate.Grid
		derived      bool
		exit         exitcode.Code
	}{
		{"c01-create-observers", "c01-create-observers/c01-create-observers.matrix.golden.txt", c01Grid(), false, exitcode.OK},
		{"c01-create-observers", "c01-create-observers/c01-create-observers.matrix-derived.golden.txt", c01Grid(), true, exitcode.OK},
		{"c01-create-observers", "c01-create-observers/c01-create-observers.matrix-hidden-bob.golden.txt", hiddenBobGrid(), false, exitcode.AssertionFailed},
		{"c11-mutation", "c11-mutation/c11-mutation.matrix.golden.txt", c11Grid(false), false, exitcode.OK},
		{"c11-mutation", "c11-mutation/c11-mutation.matrix-derived.golden.txt", c11Grid(false), true, exitcode.OK},
		{"c11-mutation-mutant", "c11-mutation/c11-mutation-mutant.matrix.golden.txt", c11Grid(true), false, exitcode.OK},
	}
	for _, c := range cases {
		if got, want := renderMatrix(c.name, c.g, c.derived), readCorpus(t, c.golden); got != want {
			t.Errorf("%s: render differs from the golden:\n%s\nwant\n%s", c.golden, got, want)
		}
		if got := matrixExit(c.g); got != c.exit {
			t.Errorf("%s: exit %d, want %d", c.golden, got, c.exit)
		}
	}
}

// TestMatrixExitMapping is section 3 of the design note, rows E1 to E7.
func TestMatrixExitMapping(t *testing.T) {
	timeout := c01Grid()
	timeout.Steps[0].Rows[0].Cells[2] = cell("Carol", evaluate.MatrixInconclusive, "INCOMPLETE-READ:TIMEOUT", evaluate.DerivedNonWitness, nil)
	explained := hiddenBobGrid()
	explained.Steps[0].Rows[0].Cells[1].Diagnostic.Divergence = "DV-001"
	both := hiddenBobGrid()
	both.Steps[0].Rows[0].Cells[2] = timeout.Steps[0].Rows[0].Cells[2]
	notRun := c01Grid()
	notRun.Steps = append(notRun.Steps, evaluate.GridStep{ID: "x", Status: evaluate.StepNotRun})
	rejected := c01Grid()
	rejected.Steps = append(rejected.Steps, evaluate.GridStep{ID: "x", Status: evaluate.StepRejected})
	empty := evaluate.Grid{Parties: []string{"Alice"}, Steps: []evaluate.GridStep{{ID: "x", Status: evaluate.StepCommitted}}}
	for _, r := range []struct {
		id   string
		g    evaluate.Grid
		want exitcode.Code
	}{
		{"E1 agreement", c01Grid(), exitcode.OK},
		{"E2 unexplained disagreement", hiddenBobGrid(), exitcode.AssertionFailed},
		{"E3 explained disagreement", explained, exitcode.Inconclusive},
		{"E4 inconclusive cell", timeout, exitcode.Inconclusive},
		{"E5 disagreement and inconclusive", both, exitcode.AssertionFailed},
		{"E6 step not run", notRun, exitcode.Inconclusive},
		{"E7 rejected step adds nothing", rejected, exitcode.OK},
		{"E8 committed step with nothing to show", empty, exitcode.Inconclusive},
		{"E9 no step at all", evaluate.Grid{}, exitcode.Inconclusive},
	} {
		if got := matrixExit(r.g); got != r.want {
			t.Errorf("%s: exit %d, want %d", r.id, got, r.want)
		}
	}
}

// TestMatrixNeverPrintsInconclusiveAsNotVisible: every inconclusive
// reason renders with the word inconclusive and never as not visible;
// the derived view has no "not visible" text at all.
func TestMatrixNeverPrintsInconclusiveAsNotVisible(t *testing.T) {
	for _, reason := range []string{"", evaluate.ReasonDerivedMismatch, "INCOMPLETE-READ:TIMEOUT", evaluate.ReasonUnconfirmedCommit, evaluate.ReasonDerivedUnavailable, "UNVERIFIED-SEMANTICS:C-05", evaluate.ReasonAmbiguousTemplate} {
		txt := observedText(evaluate.MatrixCell{State: evaluate.MatrixInconclusive, Reason: reason})
		if !strings.HasPrefix(txt, "inconclusive") || strings.Contains(txt, "not visible") {
			t.Errorf("reason %q renders as %q", reason, txt)
		}
	}
	g := c01Grid()
	g.Steps[0].Rows[0].Cells[2] = cell("Carol", evaluate.MatrixInconclusive, "INCOMPLETE-READ:TIMEOUT", evaluate.DerivedNonWitness, nil)
	out := renderMatrix("x", g, false)
	if strings.Contains(out, "not visible\n") || !strings.Contains(out, "inconclusive (INCOMPLETE-READ:TIMEOUT)") {
		t.Errorf("an inconclusive Carol rendered wrongly:\n%s", out)
	}
	if d := renderMatrix("x", c01Grid(), true); strings.Contains(d, "not visible ") || strings.Contains(d, " not visible\n") {
		t.Errorf("derived view says not visible:\n%s", d)
	}
}

// TestMatrixRenderStatusLines pins the rejected, not run and empty step
// lines, and that untrusted names are cleaned.
func TestMatrixRenderStatusLines(t *testing.T) {
	g := evaluate.Grid{Parties: []string{"Alice"}, Steps: []evaluate.GridStep{{ID: "r", Status: evaluate.StepRejected}, {ID: "n", Status: evaluate.StepNotRun}, {ID: "e\x1b[31m", Status: evaluate.StepCommitted}}}
	out := renderMatrix("s\u202e", g, false)
	for _, want := range []string{
		"step \"r\": rejected; nothing was committed, so the step has no cells\n",
		"step \"n\": not run: inconclusive (STEP-NOT-RUN)\n",
		"committed: inconclusive (NO-EVIDENCE); no template could be shown\n",
		"\n" + claims.Scope + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.ContainsAny(out, "\x1b\u202e") {
		t.Errorf("control or bidi character reached the output: %q", out)
	}
}

// TestMatrixHelp pins the help text (testdata/matrix-help.stdout.txt).
func TestMatrixHelp(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"matrix", "--help"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d", code)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "matrix-help.stdout.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != string(want) {
		t.Errorf("help =\n%s\nwant\n%s", out.String(), want)
	}
	var h2 bytes.Buffer
	if run([]string{"help", "matrix"}, &h2, &errb); h2.String() != string(want) {
		t.Errorf("cdx help matrix differs from cdx matrix --help")
	}
	if !strings.Contains(usageText(), "  matrix    ") {
		t.Errorf("top-level help does not list matrix")
	}
}

// TestMatrixUsageErrors: every command-line error is exit 4 with the
// scope sentence and nothing on stdout.
func TestMatrixUsageErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"a.yaml", "b.yaml"}, {"--nope", "a.yaml"}, {"--plant-hide-observed"}} {
		var out, errb bytes.Buffer
		code := run(append([]string{"matrix"}, args...), &out, &errb)
		if code != int(exitcode.InvalidInput) || out.Len() != 0 || !strings.HasPrefix(errb.String(), "cdx: matrix: ") || !strings.HasSuffix(errb.String(), claims.Scope+"\n") {
			t.Errorf("%q: exit %d stdout %q stderr %q", args, code, out.String(), errb.String())
		}
	}
}

// TestMatrixStderrPrefix: pipeline lines are relabelled, others pass.
func TestMatrixStderrPrefix(t *testing.T) {
	var b bytes.Buffer
	w := matrixStderr{w: &b}
	for _, s := range []string{"cdx: test: dpm 1.1.3\n", "other\n"} {
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("write %q: %d %v", s, n, err)
		}
	}
	if b.String() != "cdx: matrix: dpm 1.1.3\nother\n" {
		t.Errorf("got %q", b.String())
	}
}

// TestPartyHintIs pins the fault-injection party match.
func TestPartyHintIs(t *testing.T) {
	for id, want := range map[string]bool{"Bob::1220": true, "Bob-35cd::1220": true, "Bobby::1220": false, "Bob-XY::1220": false, "Bob-::1220": false, "Alice::1220": false} {
		if got := partyHintIs(id, "Bob"); got != want {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
}
