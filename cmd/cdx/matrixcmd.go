// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// This file implements "cdx matrix <scenario>" (issue #293, criterion
// M2-X7; design note docs/design/m2-cdx-matrix.md). The command runs the
// scenario exactly as "cdx test" does (same pipeline, same sandbox, same
// per-party reads), then prints the visibility matrix (party x step x
// template) to standard output instead of evaluating the assertions.
//
// Exit codes (SPEC section 7 row "cdx matrix": 0 and 1; the other codes
// are the global table and SPEC section 5 rule 5, see the design note):
//
//   - 0: every cell is decided and observed and derived agree (or every
//     disagreement is explained by the committed allowlist);
//   - 1: at least one unexplained CDX-W-DERIVED-MISMATCH is flagged;
//   - 6: no unexplained disagreement, but at least one cell (or a step
//     that did not run) is inconclusive: rule 5, inconclusive fails CI;
//   - 2, 4, 5, 10: environment, invalid input, policy (C-12 reader
//     guard) and internal error, exactly as for cdx test.
//
// An inconclusive cell is printed as "inconclusive (<reason>)" and never
// as "not visible" (issue #291); the derived view has no "not visible"
// value at all.

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// matrixHelp is the help text of "cdx matrix", without the closing
// scope sentence (runMatrixCmd appends it, as the other commands do).
// Changing it changes what users see: testdata/matrix-help.stdout.txt
// must change with it.
const matrixHelp = `usage: cdx matrix [--derived] SCENARIO

Build the Daml project that holds SCENARIO, start one local sandbox, run
the scenario against it, and print the visibility matrix (party x step x
template) to standard output. The observed view is the default: each
cell is "visible" (the party's stream held an event of the template),
"not visible" (a complete read of a confirmed commit held none, and the
derived ledger model agrees), or "inconclusive (<reason>)". An
inconclusive cell is never shown as "not visible". A cell where observed
and derived disagree is marked "*" and listed after the table
(CDX-W-DERIVED-MISMATCH).

Exit codes: 0 every cell decided, observed and derived agree; 1 an
unexplained disagreement was flagged; 6 a cell is inconclusive; 2
environment; 4 invalid input; 5 policy denied; 10 internal error.
Progress goes to standard error. The scenario's expect blocks are not
evaluated; use "cdx test" for them.

Examples:
  cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx matrix --derived corpus/c01-create-observers/c01-create-observers.scenario.yaml

Flags:
  --derived    print the derived view (witness, non-witness, unavailable,
               ambiguous) instead of the observed view; disagreements are
               flagged and the exit code is the same
  -h, --help   show this help
`

// matrixHint is the closing line of a "cdx matrix" usage error.
const matrixHint = `Run "cdx matrix --help" for options.`

// matrixOpts switches runTest into matrix mode (testPipeline.matrix).
type matrixOpts struct {
	// derived selects the derived view.
	derived bool
	// stdout receives the matrix text.
	stdout io.Writer
}

// runMatrixCmd implements "cdx matrix [--derived] SCENARIO". args is the
// argument list after "matrix". The result is the process exit code.
func runMatrixCmd(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("matrix", flag.ContinueOnError)
	// derived is the value of --derived.
	derived := flags.Bool("derived", false, "print the derived view")
	// hide is the value of --plant-hide-observed: fault injection for the
	// live disagreement twin only (design note section 6). Every event of
	// that party's observed read is dropped while the read still counts
	// as complete, so the derived witness disagrees with an observed
	// absence: the cell must be inconclusive (DERIVED-MISMATCH), flagged,
	// and the run must exit 1. It can never make a cell "not visible":
	// the derived view still says witness.
	hide := flags.String("plant-hide-observed", "", "fault injection: drop this party's observed events (the run must flag a disagreement)")
	operands, err := parseFlags(flags, args)
	var oe *optionError
	switch {
	case errors.Is(err, flag.ErrHelp):
		return emit(stdout, stderr, matrixHelp+"\n"+claims.Scope+"\n")
	case errors.As(err, &oe):
		token := safeio.DisplayPath(oe.Token)
		if oe.MissingValue {
			return usageError(stderr, fmt.Sprintf("cdx: matrix: option %q needs a value.\n%s", token, matrixHint))
		}
		return usageError(stderr, fmt.Sprintf("cdx: matrix: unknown option %q.\n%s", token, matrixHint))
	case err != nil:
		return usageError(stderr, "cdx: matrix: "+safeio.DisplayPath(err.Error()))
	case len(operands) == 0:
		return usageError(stderr, "cdx: matrix: no scenario file given.\n"+matrixHint)
	case len(operands) > 1:
		return usageError(stderr, fmt.Sprintf("cdx: matrix: unexpected argument %q; give one scenario file.\n%s", safeio.DisplayPath(operands[1]), matrixHint))
	}
	p := osTestPipeline
	p.matrix = &matrixOpts{derived: *derived, stdout: stdout}
	if *hide != "" {
		p.observe = hidingObserver(p.observe, *hide)
	}
	return runTest(context.Background(), p, operands[0], matrixStderr{w: stderr})
}

// matrixStderr rewrites the "cdx: test: " prefix of the shared pipeline's
// lines to "cdx: matrix: ". Every pipeline line is written in one call
// (testSay, usageError), so a per-write prefix check is exact.
type matrixStderr struct{ w io.Writer }

func (m matrixStderr) Write(b []byte) (int, error) {
	if rest, ok := bytes.CutPrefix(b, []byte("cdx: test: ")); ok {
		if _, err := m.w.Write(append([]byte("cdx: matrix: "), rest...)); err != nil {
			return 0, err
		}
		return len(b), nil
	}
	return m.w.Write(b)
}

// hidingObserver wraps the observe seam so the reads of the scenario
// party whose hint is party (see runnerObserver.plant for the matching
// rule) come back with no events. Fault injection only.
func hidingObserver(base func(*lifecycle.Env) (runner.Observer, runner.LedgerEnder, error), party string) func(*lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) {
	return func(env *lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) {
		obs, end, err := base(env)
		if err != nil {
			return nil, nil, err
		}
		return hideObserver{Observer: obs, party: party}, end, nil
	}
}

// hideObserver is the observer of hidingObserver.
type hideObserver struct {
	runner.Observer
	party string
}

// Observe drops every event of the hidden party's projection.
func (h hideObserver) Observe(ctx context.Context, before, after int64) ([]runner.Projection, error) {
	projs, err := h.Observer.Observe(ctx, before, after)
	for i := range projs {
		if partyHintIs(projs[i].Party, h.party) {
			projs[i].Events = nil
		}
	}
	return projs, err
}

// partyHintIs reports whether the ledger party id has the hint name,
// optionally followed by "-" and lower-case hex (the per-run suffix).
func partyHintIs(id, name string) bool {
	hint, _, _ := strings.Cut(id, "::")
	rest, ok := strings.CutPrefix(hint, name)
	return ok && (rest == "" || strings.HasPrefix(rest, "-") && len(rest) > 1 && strings.Trim(rest[1:], "0123456789abcdef") == "")
}

// runMatrixMode is the matrix tail of runTest: build the grid from the
// run's evidence, print it, and return the exit code. codes holds the
// codes already known (a teardown failure, exit 2).
func runMatrixMode(doc scenario.Document, rep *runner.Report, m *matrixOpts, codes []exitcode.Code, stderr io.Writer) int {
	in, err := buildInput(doc, rep, evidenceFull)
	if err != nil {
		return testFail(stderr, int(exitcode.Resolve(append(codes, exitcode.Internal)...)), err)
	}
	g, err := evaluate.BuildGrid(in, doc.Parties)
	if err != nil {
		return testFail(stderr, int(exitcode.Resolve(append(codes, exitcode.Internal)...)), errEvaluate)
	}
	if c := emit(m.stdout, stderr, renderMatrix(doc.Name, g, m.derived)); c != 0 {
		return int(exitcode.Resolve(append(codes, exitcode.Code(c))...))
	}
	return int(exitcode.Resolve(append(codes, matrixExit(g))...))
}

// matrixExit maps a grid to its exit code (design note section 3):
// an unexplained disagreement is 1; else an inconclusive cell, a step
// that did not run, a committed step with nothing to show, or a grid
// with no cell at all is 6; else 0.
func matrixExit(g evaluate.Grid) exitcode.Code {
	c := g.Counts()
	var outcomes []exitcode.Outcome
	if c.Unexplained > 0 {
		outcomes = append(outcomes, exitcode.OutcomeFail)
	}
	if c.Inconclusive > 0 || c.NotRun > 0 || c.EmptyCommitted > 0 {
		outcomes = append(outcomes, exitcode.OutcomeInconclusive)
	}
	if c.Visible+c.NotVisible > 0 {
		outcomes = append(outcomes, exitcode.OutcomePass)
	}
	return exitcode.FromOutcomes(outcomes)
}

// observedText is the text of an observed cell. An inconclusive cell
// always carries the word "inconclusive" and its reason.
func observedText(c evaluate.MatrixCell) string {
	switch c.State {
	case evaluate.MatrixVisible:
		return "visible"
	case evaluate.MatrixNotVisible:
		return "not visible"
	}
	if c.Reason == "" {
		return "inconclusive"
	}
	return "inconclusive (" + c.Reason + ")"
}

// derivedText is the text of a derived cell.
func derivedText(c evaluate.DerivedCell) string {
	s := string(c.State)
	if len(c.Unverified) > 0 {
		s += " (UNVERIFIED-SEMANTICS:" + strings.Join(c.Unverified, ",") + ")"
	}
	return s
}

// renderMatrix renders the grid as text. The layout is fixed by the
// design note, section 4: a title line, then per step a status line and,
// for a committed step, a table whose columns are padded to their widest
// entry and separated by two spaces (no trailing space), then the totals,
// the disagreements and the claims scope. All scenario and ledger text
// passes through safeio.DisplayPath.
func renderMatrix(name string, g evaluate.Grid, derived bool) string {
	var b strings.Builder
	view := "observed view"
	if derived {
		view = "derived view"
	}
	fmt.Fprintf(&b, "cdx matrix: %q: %s\n", safeio.DisplayPath(name), view)
	var flagged []evaluate.Diagnostic
	for _, st := range g.Steps {
		b.WriteString("\n")
		id := safeio.DisplayPath(st.ID)
		switch st.Status {
		case evaluate.StepRejected:
			fmt.Fprintf(&b, "step %q: rejected; nothing was committed, so the step has no cells\n", id)
			continue
		case evaluate.StepNotRun:
			fmt.Fprintf(&b, "step %q: not run: inconclusive (%s)\n", id, evaluate.ReasonStepNotRun)
			continue
		}
		if len(st.Rows) == 0 {
			fmt.Fprintf(&b, "step %q: committed: inconclusive (%s); no template could be shown\n", id, evaluate.ReasonNoEvidence)
			continue
		}
		fmt.Fprintf(&b, "step %q: committed\n", id)
		table := [][]string{append([]string{"template"}, displayAll(g.Parties)...)}
		for _, r := range st.Rows {
			line := []string{safeio.DisplayPath(r.Template)}
			for _, c := range r.Cells {
				t := observedText(c.Observed)
				if derived {
					t = derivedText(c.Derived)
				}
				if c.Diagnostic != nil {
					t += "*"
					flagged = append(flagged, *c.Diagnostic)
				}
				line = append(line, t)
			}
			table = append(table, line)
		}
		writeTable(&b, table)
	}
	c := g.Counts()
	fmt.Fprintf(&b, "\ncells: %d (%d visible, %d not visible, %d inconclusive)\n", c.Visible+c.NotVisible+c.Inconclusive, c.Visible, c.NotVisible, c.Inconclusive)
	if len(flagged) == 0 {
		b.WriteString("disagreements: none\n")
	} else {
		fmt.Fprintf(&b, "disagreements: %d (%d unexplained, %d explained)\n", len(flagged), c.Unexplained, c.Explained)
		for _, d := range flagged {
			verdict := "unexplained"
			if d.Explained() {
				verdict = "explained by " + d.Divergence
			}
			fmt.Fprintf(&b, "  * step %q, party %s, template %s: observed %s, derived %s: %s, %s\n", safeio.DisplayPath(d.Step), safeio.DisplayPath(d.Party), safeio.DisplayPath(d.Template), d.Observed, d.Derived, evaluate.DiagnosticDerivedMismatch, verdict)
		}
	}
	b.WriteString("\n" + claims.Scope + "\n")
	return b.String()
}

// displayAll applies safeio.DisplayPath to every element.
func displayAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = safeio.DisplayPath(s)
	}
	return out
}

// writeTable writes rows indented by two spaces, each column padded to
// its widest entry (in runes) and separated by two spaces; the last
// column is not padded, so no line ends in a space.
func writeTable(b *strings.Builder, rows [][]string) {
	var width []int
	for _, r := range rows {
		for i, s := range r {
			if i >= len(width) {
				width = append(width, 0)
			}
			width[i] = max(width[i], len([]rune(s)))
		}
	}
	for _, r := range rows {
		b.WriteString("  ")
		for i, s := range r {
			b.WriteString(s)
			if i < len(r)-1 {
				b.WriteString(strings.Repeat(" ", width[i]-len([]rune(s))+2))
			}
		}
		b.WriteString("\n")
	}
}
