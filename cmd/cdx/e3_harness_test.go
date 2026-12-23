// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// This file is the M1-E3 harness of issue #201: one table, one row
// per case of the approved E3 matrix (E3-X01 to E3-X08, plus the
// E3-X09 pin), each run through the same entry point "cdx test"
// uses. The matrix, the expected exit codes, and the precedence
// 10 > 2 > 4 > 5 > 1 > 3 > 6 > 0 come from #201; how runner
// outcomes map to exits comes from the maintainers' answers on #151. The
// user-facing description of the same contract is
// docs/cdx-test-exit-codes.md; keep the two in step.
//
// How a row runs. Every cdx test row calls runTest with a
// testPipeline that is real except at its two outer edges:
//
//   - The loader is the production strict YAML loader
//     (scenario.YAMLLoader), reading a real scenario file written
//     into a temporary Daml project, so unknown keys and every
//     other loader rule are exercised for real.
//   - dpm, "dpm build" and the sandbox boot are fakes from the
//     existing fixture (newFixture in testrun_test.go): no JVM, no
//     network, no dpm binary. This is the "testPipeline seam" the
//     issue asks for.
//   - The run step is the real runner (runner.RunWith) driving an
//     in-memory ledger (e3Ledger, below) whose answers each row
//     chooses. So the assertion outcomes, and therefore the exit
//     codes 0, 1 and 6, are produced by the runner's own rules, not
//     made up by the test. A few rows also replace the run step
//     with a fixed report ("seam" rows) to pin the outcome-to-exit
//     mapping independently of the runner.
//
// The harness adds no production code path: everything it drives
// is what "cdx test <file>" runs, minus the real dpm and sandbox.
// It needs no build tag, so the untagged "go test ./..." that
// ci.sh runs includes it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// e3Answer is how e3Ledger answers the submit of one step.
type e3Answer int

const (
	// e3Commit commits the command: a create returns one
	// CreatedEvent for its template, an exercise returns one
	// ExercisedEvent whose result is the string "ok". This is the
	// zero value, so a step the row does not name commits.
	e3Commit e3Answer = iota
	// e3Reject answers with a typed ledger rejection the runner
	// recognises (HTTP 400, code DAML_INTERPRETATION_ERROR): the
	// ledger evaluated the command and refused it. On a step not
	// marked fails this is a failed assertion (exit 1, never 3).
	e3Reject
	// e3Unavailable answers with an HTTP 503 that is not a ledger
	// rejection: the runner cannot tell what happened, so the step
	// is inconclusive and the run stops (exit 6 if nothing failed).
	e3Unavailable
)

// e3Ledger is the in-memory ledger behind the harness's real
// runner. It implements runner.Ledger and runner.DARUploader. It
// keeps no state between rows: each row builds a new one.
type e3Ledger struct {
	// answers maps a step id to how its submit is answered. A step
	// that is not in the map commits (e3Commit).
	answers map[string]e3Answer
	// mu guards n and submitted; the runner is sequential, but the
	// race detector CI uses should have nothing to report.
	mu sync.Mutex
	// n numbers committed updates and created contract ids.
	n int
	// submitted lists the step ids submitted, in order, so a row
	// can check that a pre-boot failure submitted nothing.
	submitted []string
}

// AllocateParty returns "<hint>::e3" as the ledger party id.
func (l *e3Ledger) AllocateParty(_ context.Context, hint string) (string, error) {
	return hint + "::e3", nil
}

// UploadDAR accepts every DAR (the harness scenarios list the
// fixture's one-byte lib/dep.dar).
func (l *e3Ledger) UploadDAR(context.Context, []byte) error { return nil }

// SubmitAndWait answers one command as answers says for its step.
// The step id is read from the command id, which the runner builds
// as "<runID>-<stepID>" (runner.commandID); the run id is 32 hex
// characters, so everything after the first 33 bytes is the step id.
func (l *e3Ledger) SubmitAndWait(_ context.Context, req ledger.SubmitRequest) (*ledger.Update, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	step := req.CommandID
	if len(step) > 33 {
		step = step[33:]
	}
	l.submitted = append(l.submitted, step)
	switch l.answers[step] {
	case e3Reject:
		return nil, &ledger.StatusError{Status: 400, Code: "DAML_INTERPRETATION_ERROR"}
	case e3Unavailable:
		return nil, &ledger.StatusError{Status: 503}
	}
	l.n++
	// wrap is the one command, keyed by its JSON API v2 kind.
	var wrap map[string]struct {
		TemplateID string `json:"templateId"`
	}
	if len(req.Commands) != 1 || json.Unmarshal(req.Commands[0], &wrap) != nil {
		return nil, errors.New("e3Ledger: want exactly one JSON command")
	}
	var ev any
	if c, ok := wrap["CreateCommand"]; ok {
		ev = map[string]any{"CreatedEvent": map[string]any{"contractId": fmt.Sprintf("cid-%d", l.n), "templateId": c.TemplateID}}
	} else {
		ev = map[string]any{"ExercisedEvent": map[string]any{"exerciseResult": "ok"}}
	}
	events, err := json.Marshal([]any{ev})
	return &ledger.Update{ID: fmt.Sprintf("upd-%d", l.n), Events: events}, err
}

// e3Observer is a runner.Observer whose every read is untrusted
// (*runner.InconclusiveError), and a runner.LedgerEnder fixed at 0.
// cdx test itself does not wire an observer yet (#151, observe
// finding); the harness uses one only for E3-X06, because a
// per-party read that cannot be trusted is the one runner path that
// records an inconclusive assertion next to a failed one in the
// same run (the runner stops at the first failed or inconclusive
// step otherwise).
type e3Observer struct{}

// Provision prepares nothing.
func (e3Observer) Provision(context.Context, string, []string) error { return nil }

// Observe returns an inconclusive read for party "Alice::e3".
func (e3Observer) Observe(context.Context, int64, int64) ([]runner.Projection, error) {
	return nil, &runner.InconclusiveError{Reason: "e3-untrusted-read", Party: "Alice::e3", Detail: "harness"}
}

// LedgerEnd returns offset 0.
func (e3Observer) LedgerEnd(context.Context) (int64, error) { return 0, nil }

// e3Case is one row of the E3 matrix.
type e3Case struct {
	// id is the matrix id from #201, for example "E3-X05", followed
	// by a short name; it is the subtest name.
	id string
	// yaml is the scenario file content. Empty means e3Base.
	yaml string
	// failsStep, when set, names a step to mark Fails (expected to
	// be rejected). The strict YAML loader on main has no key for
	// that flag yet (a step mapping may hold only id, actAs, create
	// and exercise; "expect" is reserved for later), so such a row
	// loads e3Doc, the in-memory twin of e3Base, through docLoader,
	// with that one step marked. Everything after the loader is the
	// same as for a YAML row.
	failsStep string
	// answers is how the in-memory ledger answers each step.
	answers map[string]e3Answer
	// observe wires e3Observer into the real runner (E3-X06 only).
	observe bool
	// outcomes, when not nil, replaces the real runner with a run
	// step that returns one assertion per outcome, in order (a
	// "seam" row).
	outcomes []string
	// mod changes the fixture before the run, for example to make
	// dpm missing or to remove daml.yaml.
	mod func(*fixture)
	// want is the expected process exit code.
	want exitcode.Code
	// booted is true when the sandbox boot is expected to run. A
	// pre-boot failure (E3-X03, X04, X05, X09) must not boot.
	booted bool
	// stderr, when set, is a substring the stderr must contain, so
	// the row also pins which failure was reported.
	stderr string
	// golden, when set, is written to <fixture root>/x.golden.json
	// and passed as --golden, so the row runs the golden compare
	// (testgolden.go) after the real runner. goldenMissing passes the
	// same --golden path without creating the file.
	golden        string
	goldenMissing bool
}

// e3Base is a legal two-step scenario: Alice creates a Note, then
// exercises Touch on it, reading the contract through a typed
// selector of the earlier step. It lists the one DAR the fixture
// project holds (lib/dep.dar; the loader requires an explicit list),
// which the real runner uploads to e3Ledger. The rows below derive every other
// scenario from it by one textual change.
const e3Base = `version: "1"
name: e3
dars:
  - lib/dep.dar
parties:
  - Alice
steps:
  - id: issue
    actAs:
      - Alice
    create:
      template: "Mod:Note"
      args:
        owner: $Alice
  - id: touch
    actAs:
      - Alice
    exercise:
      contract: "$issue.created[Mod:Note]"
      choice: Touch
      args:
        by: $Alice
`

// e3Doc is e3Base as an in-memory scenario.Document, for the rows
// that need a step marked Fails (see e3Case.failsStep). failsStep is
// the id of the step to mark; the other step is not marked.
func e3Doc(failsStep string) scenario.Document {
	doc := scenario.Document{Version: "1", Name: "e3", DARs: []string{"lib/dep.dar"}, Parties: []string{"Alice"},
		Steps: []scenario.Step{
			{ID: "issue", ActAs: []string{"Alice"}, Create: &runner.Create{Template: "Mod:Note", Args: map[string]any{"owner": "$Alice"}}},
			{ID: "touch", ActAs: []string{"Alice"}, Exercise: &runner.Exercise{Contract: "$issue.created[Mod:Note]", Choice: "Touch",
				Args: map[string]any{"by": "$Alice"}}},
		}}
	for i := range doc.Steps {
		doc.Steps[i].Fails = doc.Steps[i].ID == failsStep
	}
	return doc
}

// e3With returns e3Base with old replaced by repl exactly once. It
// panics when old is not in e3Base, so a typo in a row cannot turn
// it into a silent copy of the passing scenario.
func e3With(old, repl string) string {
	if strings.Count(e3Base, old) != 1 {
		panic("e3With: " + old + " is not in e3Base exactly once")
	}
	return strings.Replace(e3Base, old, repl, 1)
}

// e3Matrix is the E3 matrix of issue #201, one or more rows per
// case. Codes 3 (ledger rejected when success was expected; for
// cdx dry-run --expect-success) and 5 (policy denied; M4) are not
// cdx test cases, and no row may produce them
// (TestE3HarnessCoversMatrix checks this).
func e3Matrix() []e3Case {
	return []e3Case{
		// E3-X01: a passing scenario exits 0.
		{id: "E3-X01 passing scenario", want: exitcode.OK, booted: true},

		// E3-X02: a failing assertion exits 1. Three ways a step
		// fails: a step marked fails that commits, an unexpected
		// ledger rejection on a step not marked fails (exit 1, not
		// 3: #73 pin, restated on #201), and substitution typos,
		// which the runner treats as hard failures (#189) and which
		// also exit 1, not 3 and not 4.
		{id: "E3-X02 fails step commits", failsStep: "touch",
			want: exitcode.AssertionFailed, booted: true},
		{id: "E3-X02 unexpected rejection is 1 not 3", answers: map[string]e3Answer{"touch": e3Reject},
			want: exitcode.AssertionFailed, booted: true},
		{id: "E3-X02 selector syntax typo", yaml: e3With("$issue.created[Mod:Note]", "$issue.creatd[Mod:Note]"),
			want: exitcode.AssertionFailed, booted: true},
		{id: "E3-X02 selector template typo", yaml: e3With("$issue.created[Mod:Note]", "$issue.created[Mod:Nite]"),
			want: exitcode.AssertionFailed, booted: true},
		{id: "E3-X02 party alias typo", yaml: e3With("        by: $Alice\n", "        by: $Alcie\n"),
			want: exitcode.AssertionFailed, booted: true},
		// A golden mismatch is a failed assertion too: every step
		// passes, but the normalized report differs from --golden.
		// TestE3GoldenMatchesOwnReport below is the matching twin.
		{id: "E3-X02 golden mismatch", golden: "{}\n",
			want: exitcode.AssertionFailed, booted: true, stderr: "does not match the golden file"},

		// E3-X03: invalid input found before boot exits 4, and no
		// sandbox starts. Unknown key (the strict YAML loader),
		// duplicate step id and dangling reference (scenario.Validate;
		// the dangling check is checkStepRefs, the maintainers' #151 Q4 pin).
		{id: "E3-X03 unknown key", yaml: e3With("      choice: Touch\n", "      choice: Touch\n      choise: Touch\n"),
			want: exitcode.InvalidInput, stderr: "unknown YAML key"},
		{id: "E3-X03 duplicate step id", yaml: e3With("  - id: touch\n", "  - id: issue\n"),
			want: exitcode.InvalidInput, stderr: "duplicate step id"},
		{id: "E3-X03 dangling reference to a missing step", yaml: e3With("$issue.created[Mod:Note]", "$isue.created[Mod:Note]"),
			want: exitcode.InvalidInput, stderr: `"isue" is not an earlier step`},
		{id: "E3-X03 dangling reference to a later step", yaml: e3With("        owner: $Alice\n", "        owner: $Alice\n        prev: $touch.result\n"),
			want: exitcode.InvalidInput, stderr: `"touch" is not an earlier step`},
		// A --golden file that cannot be read is invalid input found
		// before anything runs, like a bad --report path.
		{id: "E3-X03 golden file missing", goldenMissing: true,
			want: exitcode.InvalidInput, stderr: "does not exist"},

		// E3-X04: dpm missing or not executable exits 2.
		{id: "E3-X04 dpm missing", mod: func(f *fixture) { f.p.dpm = fakeEnv("", "", "", nil) },
			want: exitcode.Environment, stderr: "dpm not found"},
		{id: "E3-X04 dpm not executable", mod: func(f *fixture) {
			if err := os.Chmod(filepath.Join(f.root, "bin", "dpm"), 0o600); err != nil {
				f.t.Fatal(err)
			}
		}, want: exitcode.Environment, stderr: "not executable"},

		// E3-X05: invalid input and an environment failure in the
		// same run exit 2, because 2 outranks 4. Each row breaks the
		// scenario (exit 4 on its own) and the environment (exit 2
		// on its own) at once. cdx test checks the environment
		// (dpm, then the build) before it trusts the scenario, so
		// the environment failure is the one reported.
		{id: "E3-X05 dpm missing and unknown key", yaml: e3With("      choice: Touch\n", "      choice: Touch\n      choise: Touch\n"),
			mod: func(f *fixture) { f.p.dpm = fakeEnv("", "", "", nil) }, want: exitcode.Environment, stderr: "dpm not found"},
		{id: "E3-X05 dpm missing and dangling reference", yaml: e3With("$issue.created[Mod:Note]", "$isue.created[Mod:Note]"),
			mod: func(f *fixture) { f.p.dpm = fakeEnv("", "", "", nil) }, want: exitcode.Environment, stderr: "dpm not found"},
		{id: "E3-X05 build cannot start and duplicate step id", yaml: e3With("  - id: touch\n", "  - id: issue\n"),
			mod: func(f *fixture) {
				f.p.build = func(context.Context, lifecycle.Config) error {
					return fmt.Errorf("%w: %w", lifecycle.ErrBuild, &os.PathError{Op: "fork/exec", Path: "dpm", Err: os.ErrPermission})
				}
			}, want: exitcode.Environment, stderr: "could not start"},

		// E3-X06: a failed assertion and an inconclusive one in the
		// same run exit 1 (1 outranks 6). The real-runner row gets
		// both from one step: it is marked fails but commits (fail),
		// and its per-party read is untrusted (inconclusive). The
		// step is the first one, "issue", because the runner stops
		// after the first step whose read is untrusted.
		{id: "E3-X06 fail and inconclusive from the runner", failsStep: "issue",
			observe: true, want: exitcode.AssertionFailed, booted: true},
		{id: "E3-X06 seam fail then inconclusive", outcomes: []string{"pass", "fail", "inconclusive"},
			want: exitcode.AssertionFailed, booted: true},
		{id: "E3-X06 seam inconclusive then fail", outcomes: []string{"inconclusive", "fail"},
			want: exitcode.AssertionFailed, booted: true},

		// E3-X07: only passes plus an inconclusive exit 6. The
		// real-runner row passes "issue" and gets an HTTP 503 (not a
		// rejection) on "touch".
		{id: "E3-X07 pass and inconclusive from the runner", answers: map[string]e3Answer{"issue": e3Commit, "touch": e3Unavailable},
			want: exitcode.Inconclusive, booted: true},
		{id: "E3-X07 seam pass and inconclusive", outcomes: []string{"pass", "inconclusive", "pass"},
			want: exitcode.Inconclusive, booted: true},
		// A run that evaluated no assertion at all checked nothing, so
		// it is inconclusive (exit 6), never a pass (issue #139). The
		// empty, non-nil slice is the report with zero assertions; its
		// passing twin is the E3-X01 row.
		{id: "E3-X07 seam no assertions", outcomes: []string{},
			want: exitcode.Inconclusive, booted: true},

		// E3-X09: no daml.yaml found. Pinned by the maintainers in this
		// harness against the landed project walk (#190): a walk
		// that completes and finds no daml.yaml in the scenario's
		// directory or any directory above it is invalid input,
		// exit 4, before dpm build or the sandbox. A walk that
		// cannot complete (a directory on the way cannot be read)
		// is exit 2; TestRunTestProjectErrors (testrun_unix_test.go)
		// keeps that case.
		{id: "E3-X09 no daml.yaml found", mod: func(f *fixture) {
			if err := os.Remove(filepath.Join(f.proj, "daml.yaml")); err != nil {
				f.t.Fatal(err)
			}
		}, want: exitcode.InvalidInput, stderr: "no daml.yaml found"},
	}
}

// runE3 runs one cdx test row and returns its exit code, the
// fixture (for its log and stderr) and the in-memory ledger.
func runE3(t *testing.T, tc e3Case) (int, *fixture, *e3Ledger) {
	t.Helper()
	f := newFixture(t, nil, "", "pass")
	src := tc.yaml
	if src == "" {
		src = e3Base
	}
	if err := os.WriteFile(filepath.Join(f.proj, "s", "x.scenario.yaml"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	f.p.loader = scenario.YAMLLoader{}
	if tc.failsStep != "" {
		f.p.loader = docLoader{e3Doc(tc.failsStep)}
	}
	led := &e3Ledger{answers: tc.answers}
	f.p.run = func(ctx context.Context, _ runner.Ledger, sc runner.Scenario, d runner.Deps) (*runner.Report, error) {
		f.log = append(f.log, "run")
		if tc.outcomes != nil {
			// rep is the fixed report of a seam row: one assertion
			// per outcome, in the order given.
			rep := &runner.Report{}
			for i, o := range tc.outcomes {
				rep.Document.Assertions = append(rep.Document.Assertions, artifact.Assertion{ID: fmt.Sprintf("s%d.fails", i), Outcome: o})
			}
			return rep, nil
		}
		d.Uploader = led
		if tc.observe {
			d.Observer, d.End = e3Observer{}, e3Observer{}
		}
		return runner.RunWith(ctx, led, sc, d)
	}
	if tc.golden != "" || tc.goldenMissing {
		f.p.goldenPath = filepath.Join(f.root, "x.golden.json")
	}
	if tc.golden != "" {
		if err := os.WriteFile(f.p.goldenPath, []byte(tc.golden), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if tc.mod != nil {
		tc.mod(f)
	}
	return f.run(), f, led
}

// TestE3Harness runs every row of the E3 matrix through runTest and
// checks the exit code, whether the sandbox was booted, and, where a
// row names one, the stderr text that says which failure won.
func TestE3Harness(t *testing.T) {
	for _, tc := range e3Matrix() {
		t.Run(tc.id, func(t *testing.T) {
			code, f, led := runE3(t, tc)
			if code != int(tc.want) {
				t.Fatalf("exit %d, want %d; stderr:\n%s", code, tc.want, f.stderr.String())
			}
			if booted := slices.Contains(f.log, "boot"); booted != tc.booted {
				t.Errorf("sandbox booted = %v, want %v (log %v)", booted, tc.booted, f.log)
			}
			if !tc.booted && len(led.submitted) != 0 {
				t.Errorf("a pre-boot failure submitted %v", led.submitted)
			}
			// A real-runner row that booted must have reached the
			// ledger, so its exit code came from the runner's own
			// outcomes and not from an early runner error.
			if tc.booted && tc.outcomes == nil && len(led.submitted) == 0 {
				t.Errorf("the real runner submitted nothing; stderr:\n%s", f.stderr.String())
			}
			if tc.stderr != "" && !strings.Contains(f.stderr.String(), tc.stderr) {
				t.Errorf("stderr does not contain %q:\n%s", tc.stderr, f.stderr.String())
			}
		})
	}
}

// TestE3GoldenMatchesOwnReport is the passing twin of the
// "E3-X02 golden mismatch" row: run E3-X01 once with --report, then
// again in a fresh fixture with that report as --golden. The second
// run must exit 0 and say the report matches, which shows the compare
// is byte-exact against exactly what --report writes and that the
// real runner's normalized report is stable across runs.
func TestE3GoldenMatchesOwnReport(t *testing.T) {
	// first is the passing row, run with a report file.
	first := e3Matrix()[0]
	// report is the first run's normalized report path.
	var report string
	first.mod = func(f *fixture) {
		report = filepath.Join(f.root, "first.json")
		f.p.reportPath, f.p.writeReport = report, artifact.WriteNormalizedFile
	}
	if code, f, _ := runE3(t, first); code != 0 {
		t.Fatalf("first run exit %d; stderr:\n%s", code, f.stderr.String())
	}
	want, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	second := e3Matrix()[0]
	second.golden = string(want)
	code, f, _ := runE3(t, second)
	if code != 0 || !strings.Contains(f.stderr.String(), "matches the golden file") {
		t.Fatalf("second run exit %d; stderr:\n%s", code, f.stderr.String())
	}
}

// TestE3HarnessCoversMatrix checks the harness itself: every case
// E3-X01 to E3-X09 has at least one row, X08 is covered by
// TestE3X08StdoutUnwritable below, and no row expects exit 3 or 5,
// which are not cdx test exits in M1 (#201 acceptance: "No required
// case emits 3 or 5 from cdx test").
func TestE3HarnessCoversMatrix(t *testing.T) {
	// seen counts the rows of each case id.
	seen := map[string]int{"E3-X08": 1}
	for _, tc := range e3Matrix() {
		seen[strings.Fields(tc.id)[0]]++
		if tc.want == exitcode.LedgerRejected || tc.want == exitcode.PolicyDenied {
			t.Errorf("%s expects exit %d, which cdx test must not produce", tc.id, tc.want)
		}
	}
	for i := 1; i <= 9; i++ {
		if id := fmt.Sprintf("E3-X%02d", i); seen[id] == 0 {
			t.Errorf("%s has no harness row", id)
		}
	}
}

// TestE3X05Precedence ties the X05 rows to the library: the exit
// the pipeline reports when invalid input and an environment failure
// meet is the one exitcode.Resolve picks for {4, 2} in either order.
// If the pipeline order ever changed so that a scenario error was
// reported first, the X05 rows above would fail, and this test
// documents the rule they enforce.
func TestE3X05Precedence(t *testing.T) {
	for _, codes := range [][]exitcode.Code{{exitcode.InvalidInput, exitcode.Environment}, {exitcode.Environment, exitcode.InvalidInput}} {
		if got := exitcode.Resolve(codes...); got != exitcode.Environment {
			t.Errorf("Resolve(%v) = %d, want 2", codes, got)
		}
	}
}

// TestE3X08StdoutUnwritable is E3-X08 in the harness: when stdout
// cannot be written (as with /dev/full), help and version exit 2 and
// print exactly one stderr line (#184). TestStdoutWriteFailureExitsTwo
// in main_test.go pins the full set of argument forms and the exact
// line; this row keeps the case visible in the E3 matrix.
func TestE3X08StdoutUnwritable(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"version"}} {
		var errb strings.Builder
		if code := run(args, errWriter{errNoSpace}, &errb); code != int(exitcode.Environment) || strings.Count(errb.String(), "\n") != 1 {
			t.Errorf("run(%q) = %d with stderr %q, want 2 and one line", args, code, errb.String())
		}
	}
}
