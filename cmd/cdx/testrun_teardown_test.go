// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// loopbackStopErr is the Stop error the Linux sandbox start code
// produces when the loopback check made just before stop fails: the
// sandbox's own text, marked with lifecycle.ErrLoopbackViolation.
var loopbackStopErr = errors.Join(lifecycle.ErrLoopbackViolation,
	errors.New("sandbox: teardown incomplete: cdx-test: before stop: sandbox: non-loopback socket: tcp 0.0.0.0:21000"))

// bootThenTeardownFails is a boot seam that runs the body, as
// lifecycle.Run does, and then reports a failed Stop the way Run
// reports it: joined into the result as a *lifecycle.TeardownError.
func bootThenTeardownFails(stopErr error) func(context.Context, lifecycle.Config, func(context.Context, *lifecycle.Env) error) error {
	return func(ctx context.Context, _ lifecycle.Config, body func(context.Context, *lifecycle.Env) error) error {
		return errors.Join(body(ctx, &lifecycle.Env{}), &lifecycle.TeardownError{Err: stopErr})
	}
}

// teardownRun is the result of one pipeline run under a failing
// teardown: the exit code, how many times the report was written, and
// the last document written.
type teardownRun struct {
	code   int
	writes int
	doc    artifact.Report
}

// runTeardown runs a fixture whose single assertion has outcome and
// whose sandbox stop fails with stopErr. reportPath is the --report
// value (empty for none) and werr the error the fake report writer
// returns.
func runTeardown(t *testing.T, outcome string, stopErr error, reportPath string, werr error) (*fixture, teardownRun) {
	t.Helper()
	f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", outcome)
	f.p.boot = bootThenTeardownFails(stopErr)
	f.p.reportPath = reportPath
	var res teardownRun
	f.p.writeReport = func(_ string, r artifact.Report) error {
		res.writes++
		res.doc = r
		return werr
	}
	res.code = f.run()
	return f, res
}

// TestTeardownFailureBothFail is the Q33 case (issue #151, comment
// 7537140130): assertions failed and teardown then failed. Exit 2 wins
// (exitcode.Precedence 2 over 1), the report is still written with the
// teardown reason code in its run-level field and the assertion outcome
// intact, and the code is on stderr.
func TestTeardownFailureBothFail(t *testing.T) {
	f, res := runTeardown(t, "fail", loopbackStopErr, "r.json", nil)
	if res.code != 2 || res.code != int(exitcode.Resolve(exitcode.AssertionFailed, exitcode.Environment)) {
		t.Errorf("exit %d, want 2 (precedence 2 > 1)\n%s", res.code, f.stderr.String())
	}
	if res.writes != 1 || res.doc.Teardown != artifact.TeardownLoopbackViolation {
		t.Errorf("%d report writes, teardown %q; want one write with %q", res.writes, res.doc.Teardown, artifact.TeardownLoopbackViolation)
	}
	if len(res.doc.Assertions) != 1 || res.doc.Assertions[0].Outcome != "fail" {
		t.Errorf("assertion outcomes were lost: %+v", res.doc.Assertions)
	}
	f.golden("test-teardown-loopback")
}

// TestTeardownFailureWithOtherOutcomes checks a teardown failure is
// exit 2 whatever the assertions said (pass, fail or inconclusive),
// and that the report is written each time.
func TestTeardownFailureWithOtherOutcomes(t *testing.T) {
	for _, outcome := range []string{"pass", "fail", "inconclusive"} {
		f, res := runTeardown(t, outcome, loopbackStopErr, "r.json", nil)
		if res.code != 2 || res.writes != 1 || res.doc.Teardown != artifact.TeardownLoopbackViolation {
			t.Errorf("%s: exit %d, %d writes, teardown %q; want 2, 1, %q\n%s", outcome, res.code, res.writes, res.doc.Teardown, artifact.TeardownLoopbackViolation, f.stderr.String())
		}
	}
}

// TestTeardownFailureWithoutReportFlag checks that without --report no
// file is written, the exit is still 2, and the reason code is still
// printed on stderr.
func TestTeardownFailureWithoutReportFlag(t *testing.T) {
	f, res := runTeardown(t, "fail", loopbackStopErr, "", nil)
	if res.code != 2 || res.writes != 0 {
		t.Errorf("exit %d, %d writes; want 2 and none", res.code, res.writes)
	}
	f.golden("test-teardown-loopback")
}

// TestTeardownFailureWithoutAgreedCode checks a teardown failure that
// has no agreed reason code. It is still exit 2 and still prints its
// cause (sanitized, without the package prefix), and the report is
// still written, but its teardown field stays empty: the field never
// carries free text, and a new code needs agreement on #151 first.
func TestTeardownFailureWithoutAgreedCode(t *testing.T) {
	stop := fmt.Errorf("sandbox: teardown incomplete: cdx-test: leader 7 alive after SIGKILL\x1b[31m\u202e")
	f, res := runTeardown(t, "fail", stop, "r.json", nil)
	if res.code != 2 || res.writes != 1 || res.doc.Teardown != "" {
		t.Errorf("exit %d, %d writes, teardown %q; want 2, 1, empty", res.code, res.writes, res.doc.Teardown)
	}
	if strings.ContainsAny(f.stderr.String(), "\x1b\u202e") {
		t.Errorf("raw control or bidi text on stderr: %q", f.stderr.String())
	}
	f.golden("test-teardown-other")
}

// TestTeardownFailureReportWriteFails checks the exit code when the
// report write also fails: a teardown failure is exit 2 and beats both
// the write failure (2) and the size cap (4), by exitcode.Precedence.
func TestTeardownFailureReportWriteFails(t *testing.T) {
	for name, werr := range map[string]error{"write failure": errors.New("disk full"), "too large": safeio.ErrTooLarge} {
		f, res := runTeardown(t, "pass", loopbackStopErr, "r.json", werr)
		if res.code != 2 || res.writes != 1 {
			t.Errorf("%s: exit %d, %d writes; want 2 and 1", name, res.code, res.writes)
		}
		if out := f.stderr.String(); !strings.Contains(out, "LOOPBACK-VIOLATION") || !strings.Contains(out, "could not write the report") {
			t.Errorf("%s: stderr lacks the teardown code or the write failure:\n%s", name, out)
		}
	}
}

// TestTeardownFailureIsNotARunFailure checks the two cases that are not
// teardown-only failures keep the old behavior: exit 2 with the
// sandbox-failed line and no report. They are a run that returned an
// error (no usable report) and a sandbox that exited under the body.
func TestTeardownFailureIsNotARunFailure(t *testing.T) {
	// runFails makes the run return an error and no report.
	runFails := func(f *fixture) {
		f.p.run = func(context.Context, runner.Ledger, runner.Scenario, runner.Deps) (*runner.Report, error) {
			return nil, errors.New("runner: step c failed")
		}
	}
	// exited makes the boot seam report the sandbox exiting under the body.
	exited := func(f *fixture) {
		f.p.boot = func(ctx context.Context, _ lifecycle.Config, body func(context.Context, *lifecycle.Env) error) error {
			return errors.Join(lifecycle.ErrSandboxExited, body(ctx, &lifecycle.Env{}), &lifecycle.TeardownError{Err: loopbackStopErr})
		}
	}
	for name, mod := range map[string]func(*fixture){"run error": runFails, "sandbox exited": exited} {
		f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "fail")
		f.p.boot = bootThenTeardownFails(loopbackStopErr)
		mod(f)
		writes := 0
		f.p.reportPath, f.p.writeReport = "r.json", func(string, artifact.Report) error { writes++; return nil }
		if code := f.run(); code != 2 || writes != 0 || !strings.Contains(f.stderr.String(), "the sandbox ") {
			t.Errorf("%s: exit %d, %d writes; want 2 and none\n%s", name, code, writes, f.stderr.String())
		}
		if strings.Contains(f.stderr.String(), "did not stop cleanly") {
			t.Errorf("%s: reported as a teardown-only failure:\n%s", name, f.stderr.String())
		}
	}
}

// TestCleanTeardownLeavesNoField checks the regression side: when the
// sandbox stops cleanly the report has no teardown code and a failed
// assertion is still exit 1.
func TestCleanTeardownLeavesNoField(t *testing.T) {
	f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "fail")
	var doc artifact.Report
	f.p.reportPath, f.p.writeReport = "r.json", func(_ string, r artifact.Report) error { doc = r; return nil }
	if code := f.run(); code != 1 || doc.Teardown != "" {
		t.Errorf("exit %d, teardown %q; want 1 and empty", code, doc.Teardown)
	}
}

// TestTeardownFailureWritesRealReport runs the real normalized report
// writer: the file on disk has the teardown code at the top level
// (next to schema and sensitivity), still lists the failed assertion, and
// is written with owner-only access.
func TestTeardownFailureWritesRealReport(t *testing.T) {
	f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "fail")
	f.p.boot = bootThenTeardownFails(loopbackStopErr)
	f.p.reportPath = filepath.Join(t.TempDir(), "report.json")
	f.p.writeReport = nil
	if code := f.run(); code != 2 {
		t.Fatalf("exit %d, want 2\n%s", code, f.stderr.String())
	}
	b, err := os.ReadFile(f.p.reportPath)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Teardown   string `json:"teardown"`
		Assertions []struct {
			ID      string `json:"id"`
			Outcome string `json:"outcome"`
		} `json:"assertions"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("report is not JSON: %v\n%s", err, b)
	}
	if got.Teardown != "LOOPBACK-VIOLATION" || len(got.Assertions) != 1 || got.Assertions[0].Outcome != "fail" {
		t.Errorf("report content: %+v\n%s", got, b)
	}
	if !slices.Contains(strings.Split(string(b), "\n"), `  "teardown": "LOOPBACK-VIOLATION",`) {
		t.Errorf("teardown is not a top-level field:\n%s", b)
	}
}

// TestTeardownCodeMapping pins teardownCode: only a failure that carries
// lifecycle.ErrLoopbackViolation gets the code; any other, and one that
// merely mentions it in text, gets none.
func TestTeardownCodeMapping(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"loopback violation", loopbackStopErr, artifact.TeardownLoopbackViolation},
		{"wrapped violation", fmt.Errorf("outer: %w", loopbackStopErr), artifact.TeardownLoopbackViolation},
		{"other failure", errors.New("leader alive after SIGKILL"), ""},
		{"text only", errors.New("LOOPBACK-VIOLATION"), ""},
	} {
		if got := teardownCode(&lifecycle.TeardownError{Err: tc.err}); got != tc.want {
			t.Errorf("%s: code %q, want %q", tc.name, got, tc.want)
		}
	}
}
