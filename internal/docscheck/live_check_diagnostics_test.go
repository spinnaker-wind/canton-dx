// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// liveDiagnosticsCase is one stubbed run of the live_check_test function in
// ci.sh. The stub writes the given stdout, stderr and report and exits with
// the given code, so no Daml SDK or ledger is needed.
type liveDiagnosticsCase struct {
	name   string // subtest name
	stdout string // text the stubbed cdx writes to stdout
	stderr string // text the stubbed cdx writes to stderr
	report string // contents of the report file; empty means no report
	code   int    // exit code of the stubbed cdx
	want   string // expected summary after "first error line (scenario.yaml): "; empty for a successful run
}

// liveDiagnosticsFunctions extracts the active diagnostic helpers and
// live_check_test from ci.sh. ci.sh defines live_check_test twice; the later
// definition, which these helpers precede, is the one the live checks call.
// The extraction fails the test if the markers change, so the test cannot
// silently run an obsolete definition.
func liveDiagnosticsFunctions(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "ci.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	start := strings.Index(s, "\nlive_first_error() {\n")
	if start < 0 {
		t.Fatal("ci.sh has no live_first_error function")
	}
	end := strings.Index(s[start:], "\nlive_check_dump() {\n")
	if end < 0 {
		t.Fatal("ci.sh has no live_check_dump function after live_first_error")
	}
	end += start
	block := s[start+1 : end+1]
	for _, fn := range []string{"live_first_error", "live_report_reason", "live_check_test"} {
		def := "\n" + fn + "() {\n"
		if !strings.Contains("\n"+block, def) {
			t.Fatalf("extracted ci.sh block does not define %s", fn)
		}
		if strings.LastIndex(s, def) >= end {
			t.Fatalf("ci.sh redefines %s after the extracted block", fn)
		}
	}
	return block
}

// TestLiveCheckDiagnostics runs the actual live-check diagnostic code under
// the same strict shell options as ci.sh. It checks which line the summary
// chooses, that malformed reports fall back without a Python traceback, and
// that every run keeps the original exit code and prints the full output.
func TestLiveCheckDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	var bash string
	for _, tool := range []string{"bash", "python3", "grep"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s not available", tool)
		}
		if tool == "bash" {
			bash = path
		}
	}
	functions := liveDiagnosticsFunctions(t)
	// report is a normal cdx report shape. The first assertion was skipped
	// because an earlier one failed, so the summary must use the second.
	report := `{"assertions":[{"reason":"STEP-NOT-RUN"},{"reason":"OBSERVED-PRESENT"}]}`
	reportSummary := `report reason "OBSERVED-PRESENT"`

	cases := []liveDiagnosticsCase{
		// Preference order: stderr error, stdout error, report reason, first ordinary line.
		{name: "stderr error wins over stdout error", stdout: "error: from stdout\n", stderr: "dpm 1.1.3\nError: from stderr\n", report: report, code: 1, want: "Error: from stderr"},
		{name: "stdout error after unrelated stderr", stdout: "starting\nerror: bad scenario\n", stderr: "dpm 1.1.3\n", report: report, code: 4, want: "error: bad scenario"},
		{name: "stdout error after unrelated stderr without report", stdout: "error: bad scenario\n", stderr: "dpm 1.1.3\n", code: 4, want: "error: bad scenario"},
		{name: "stdout error with empty stderr", stdout: "error: bad scenario\n", report: report, code: 4, want: "error: bad scenario"},
		{name: "report reason when neither stream has an error", stdout: "starting\n", stderr: "dpm 1.1.3\n", report: report, code: 6, want: reportSummary},
		{name: "report reason with no output", report: report, code: 6, want: reportSummary},
		{name: "stderr fallback", stdout: "starting\n", stderr: "\ndpm 1.1.3\n", code: 1, want: "dpm 1.1.3"},
		{name: "stdout fallback", stdout: "\nstarting\n", code: 1, want: "starting"},
		{name: "no output", code: 127, want: "<no output>"},
		{name: "successful run prints no summary", stdout: "error: ignored on success\n", stderr: "dpm 1.1.3\n", report: report, code: 0},
		// Existing invalid-report fallbacks must stay unchanged.
		{name: "invalid JSON", stderr: "dpm 1.1.3\n", report: "{not json", code: 1, want: "dpm 1.1.3"},
		{name: "no assertions field", stderr: "dpm 1.1.3\n", report: `{}`, code: 1, want: "dpm 1.1.3"},
		{name: "only skipped steps", stderr: "dpm 1.1.3\n", report: `{"assertions":[{"reason":"STEP-NOT-RUN"},{"reason":""},{}]}`, code: 1, want: "dpm 1.1.3"},
		// Shell syntax and format directives are printed literally.
		{name: "literal shell syntax", stdout: "error: %s %n $(touch pwned) `touch pwned`\n", stderr: "dpm 1.1.3\n", code: 1, want: "error: %s %n $(touch pwned) `touch pwned`"},
	}
	// Every recognized error marker must be found on stdout even when
	// stderr has unrelated output.
	for i, marker := range []string{"Error:", "error:", "failed", "exited before", "cannot", "rejected"} {
		line := "cdx " + marker + " detail"
		cases = append(cases, liveDiagnosticsCase{
			name: fmt.Sprintf("stdout marker %d", i), stdout: line + "\n", stderr: "dpm 1.1.3\n",
			report: report, code: 1, want: line,
		})
	}
	// Valid JSON of the wrong shape must fall back quietly, with or
	// without captured output.
	for i, bad := range []string{
		`[]`, `null`, `"text"`, `42`, `true`,
		`{"assertions":null}`, `{"assertions":42}`, `{"assertions":{}}`,
		`{"assertions":""}`, `{"assertions":[null]}`, `{"assertions":["text"]}`,
		`{"assertions":[{"reason":"STEP-NOT-RUN"},[]]}`,
	} {
		cases = append(cases,
			liveDiagnosticsCase{name: fmt.Sprintf("malformed report %d", i), stderr: "dpm 1.1.3\n", report: bad, code: 6, want: "dpm 1.1.3"},
			liveDiagnosticsCase{name: fmt.Sprintf("malformed report %d with no output", i), report: bad, code: 6, want: "<no output>"},
		)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			// write stores one input or script file in the temporary directory.
			write := func(name, content string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write("stdout", tc.stdout)
			write("stderr", tc.stderr)
			write("report", tc.report)

			// The harness replaces only slog_run, the wrapper that runs
			// cdx and watches the sandbox log. All diagnostic selection
			// and printing is the code taken from ci.sh. Paths are passed
			// through the environment as data.
			harness := `set -euo pipefail
log() { printf '==> %s\n' "$*" >&2; }
slog_run() {
  shift 3
  cat "$DIAG_DIR/stdout"
  cat "$DIAG_DIR/stderr" >&2
  if [[ -s "$DIAG_DIR/report" ]]; then
    cp "$DIAG_DIR/report" "$3"
  fi
  return "$DIAG_CODE"
}
LIVE_BIN=unused
` + functions + `
live_check_test live-check "$DIAG_DIR/result" "$DIAG_DIR" scenario.yaml
printf '%s' "$LIVE_RC"
`
			script := filepath.Join(dir, "harness.sh")
			write("harness.sh", harness)
			cmd := exec.Command(bash, script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "DIAG_DIR="+dir, fmt.Sprintf("DIAG_CODE=%d", tc.code))
			var stdout, stderr strings.Builder
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("harness failed: %v\n%s", err, stderr.String())
			}

			// Compare the whole log, which also proves that the full
			// streams follow the summary and that nothing else (such as
			// a traceback) was printed.
			want := fmt.Sprintf("==> live-check: cdx test scenario.yaml exited %d\n", tc.code)
			if tc.code != 0 {
				want += "==> live-check: first error line (scenario.yaml): " + tc.want + "\n"
			}
			want += "----- live-check: stdout of cdx test scenario.yaml -----\n" + tc.stdout
			want += "----- live-check: full stderr of cdx test scenario.yaml -----\n" + tc.stderr
			if got := stderr.String(); got != want {
				t.Errorf("log mismatch\ngot:\n%s\nwant:\n%s", got, want)
			}
			if got := stdout.String(); got != fmt.Sprint(tc.code) {
				t.Errorf("LIVE_RC = %q, want %d", got, tc.code)
			}
			if _, err := os.Stat(filepath.Join(dir, "pwned")); !os.IsNotExist(err) {
				t.Errorf("diagnostic output executed shell syntax: stat error %v", err)
			}
		})
	}
}
