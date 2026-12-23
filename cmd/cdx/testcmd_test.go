// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// cmdRun runs the CLI with args and returns the exit code and both streams.
func cmdRun(args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = run(args, &out, &errb)
	return code, out.String(), errb.String()
}

// TestTestHelp checks that help goes to stdout with exit 0, lists
// --report (the ci.sh scenario1-golden-twice probe greps for it) and
// ends with the claims-scope sentence; -h and --help are the same, and
// help wins over a missing scenario.
func TestTestHelp(t *testing.T) {
	want := testHelp + "\n" + claims.Scope + "\n"
	for _, args := range [][]string{{"test", "--help"}, {"test", "-h"}, {"test", "--report", "r.json", "--help"}} {
		code, out, errs := cmdRun(args...)
		if code != 0 || out != want || errs != "" || !strings.Contains(out, "--report") {
			t.Errorf("run(%q) = %d, stdout %q, stderr %q", args, code, out, errs)
		}
	}
}

// TestTestUsageErrors checks that each command-line mistake exits 4,
// writes nothing to stdout, names the problem on one "cdx: test:" line
// and ends with the claims-scope footer.
func TestTestUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		line string
	}{
		{"no scenario", []string{"test"}, "cdx: test: no scenario file given."},
		{"two scenarios", []string{"test", "a.yaml", "b.yaml"}, `cdx: test: unexpected argument "b.yaml"; give one scenario file.`},
		{"unknown option", []string{"test", "--bogus", "x"}, `cdx: test: unknown option "--bogus".`},
		{"junit without value", []string{"test", "a.yaml", "--junit"}, `cdx: test: option "--junit" needs a value (a file path).`},
		{"empty junit", []string{"test", "--junit", "", "a.yaml"}, `cdx: test: option "--junit" needs a path, not "".`},
		{"report without value", []string{"test", "a.yaml", "--report"}, `cdx: test: option "--report" needs a value (a file path).`},
		{"empty report", []string{"test", "--report", "", "a.yaml"}, `cdx: test: option "--report" needs a path, not "".`},
	} {
		code, out, errs := cmdRun(tc.args...)
		if code != 4 || out != "" || !strings.HasPrefix(errs, tc.line+"\n") || !strings.HasSuffix(errs, "\n\n"+claims.Scope+"\n") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", tc.name, code, out, errs)
		}
	}
}

// TestTestUsageErrorsSanitize checks that control and bidirectional
// characters in command-line text never reach stderr raw: the extra
// operand and the unknown option carry an ESC
// sequence, a right-to-left override and a BEL.
func TestTestUsageErrorsSanitize(t *testing.T) {
	bad := "x\x1b[31m\u202e\a"
	for _, args := range [][]string{{"test", "ok.yaml", bad}, {"test", "--" + bad}} {
		code, _, errs := cmdRun(args...)
		if code != 4 {
			t.Errorf("run(%q) code %d", args, code)
		}
		for _, r := range errs {
			if r == 0x1b || r == 0x07 || r == 0x202e {
				t.Errorf("run(%q): raw control or bidi rune %U in %q", args, r, errs)
			}
		}
	}
}

// TestTestMissingScenarioFile checks the production pipeline end to
// end without a sandbox: a scenario file that does not exist, in a
// directory with no daml.yaml, is invalid input (exit 4), because the
// project check fails before dpm build. CDX_DPM points at a stand-in
// so the dpm probe passes on any machine.
func TestTestMissingScenarioFile(t *testing.T) {
	dir := t.TempDir()
	dpm := filepath.Join(dir, "dpm")
	if err := os.WriteFile(dpm, []byte("#!/bin/sh\necho 'version: 1.1.3'\n"), 0o700); err != nil {
		t.Skipf("cannot write a dpm stand-in: %v", err)
	}
	t.Setenv("CDX_DPM", dpm)
	code, out, errs := cmdRun("test", filepath.Join(dir, "none.scenario.yaml"))
	if code != 4 || out != "" || !strings.Contains(errs, "cdx: test:") || !strings.HasSuffix(errs, claims.Scope+"\n") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errs)
	}
}

// TestOSTestPipelineWiring pins the production pipeline: the strict
// YAML loader, a non-nil dpm getenv function, non-nil build,
// sandbox-boot, run and report-writer seams, and an empty report path
// (no report file unless --report sets one). The loader is checked by
// type so a nil or fake loader cannot be wired in by mistake. The test
// does not check the build deadline: production sets buildTimeout from
// defaultBuildTimeout in testrun.go.
func TestOSTestPipelineWiring(t *testing.T) {
	p := osTestPipeline
	if _, ok := p.loader.(scenario.YAMLLoader); !ok {
		t.Errorf("production loader is %T, want scenario.YAMLLoader", p.loader)
	}
	if p.dpm.getenv == nil || p.build == nil || p.boot == nil || p.run == nil || p.writeReport == nil || p.reportPath != "" {
		t.Errorf("production pipeline: %+v", p)
	}
}

// TestRunTestWritesReport checks --report behaviour on the fake
// pipeline: the report is written once, with the run's document, also
// when an assertion failed (exit 1); no path means no write; a failed
// write is exit 2 with the path quoted and sanitized; a too-large
// report is exit 4; a run that stops before the sandbox writes nothing.
func TestRunTestWritesReport(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome string
		path    string
		werr    error
		code    int
		writes  int
		stderr  string
	}{
		{"pass", "pass", "r.json", nil, 0, 1, ""},
		{"assertion failed still writes", "fail", "r.json", nil, 1, 1, ""},
		{"no flag no write", "pass", "", nil, 0, 0, ""},
		{"write failure", "pass", "bad\x1b[31m\u202e.json", errors.New("disk full\x1b[2J"), 2, 1, `could not write the report to "bad.json": disk full.`},
		{"too large", "pass", "r.json", safeio.ErrTooLarge, 4, 1, "could not write the report"},
	} {
		f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", tc.outcome)
		var got []string
		var doc artifact.Report
		f.p.reportPath = tc.path
		f.p.writeReport = func(path string, r artifact.Report) error {
			got, doc = append(got, path), r
			return tc.werr
		}
		code := f.run()
		if code != tc.code || len(got) != tc.writes || !strings.Contains(f.stderr.String(), tc.stderr) {
			t.Errorf("%s: code %d, writes %q, stderr:\n%s", tc.name, code, got, f.stderr.String())
		}
		if tc.writes == 1 && (!slices.Equal(got, []string{tc.path}) || len(doc.Assertions) != 1 || doc.Assertions[0].Outcome != tc.outcome) {
			t.Errorf("%s: wrote %q with document %+v", tc.name, got, doc)
		}
		if strings.ContainsAny(f.stderr.String(), "\x1b\u202e") {
			t.Errorf("%s: raw control or bidi text on stderr: %q", tc.name, f.stderr.String())
		}
	}

	f := newFixture(t, []string{".daml/dist/p.dar"}, "", "pass")
	writes := 0
	f.p.reportPath, f.p.writeReport = "r.json", func(string, artifact.Report) error { writes++; return nil }
	if code := f.run(); code != 4 || writes != 0 {
		t.Errorf("missing DAR: code %d, %d report writes; want 4 and none", code, writes)
	}
}

// TestTestHelpDescribesJUnitCases verifies that cdx test --help states the
// exact JUnit test-case structure verified against live cdx runs.
func TestTestHelpDescribesJUnitCases(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"test", "--help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	const want = "one test case per step, named by its step id, followed by one test case per assertion, named by its assertion id"
	if !strings.Contains(strings.Join(strings.Fields(stdout.String()), " "), want) {
		t.Errorf("cdx test --help missing %q", want)
	}
}
