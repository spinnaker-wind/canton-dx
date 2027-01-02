// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// TestReportValidatorsRejectEmptyStepIDs checks both definitions of
// live_assert_report and rollback_assert_derived. cdx writes non-empty
// step ids, so an empty step id is a malformed report.
func TestReportValidatorsRejectEmptyStepIDs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	validators := []struct {
		name string
		def  int
	}{
		{"live_assert_report", 0},
		{"live_assert_report", 1},
		{"rollback_assert_derived", 0},
	}
	for _, v := range validators {
		fn := ciFunction(t, v.name, v.def)
		for _, extra := range []string{"", "other"} {
			t.Run(fmt.Sprintf("%s_%d/extra=%q", v.name, v.def+1, extra), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "report.json")
				body := fmt.Sprintf("{\"assertions\":[],\"steps\":[{\"id\":\"st\",\"status\":\"ok\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Alice\"]}},{\"id\":%q,\"status\":\"ok\"}]}", extra)
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				args := []string{"L", path, "{\"other_assertions_pass\":true}"}
				if v.name == "rollback_assert_derived" {
					args = []string{"L", path, "st", "[\"Alice\"]", "[\"Alice\"]"}
				}
				code, out, errb := runShellFunc(t, fn, v.name, args...)
				if extra != "" {
					if code != 0 {
						t.Errorf("exit %d, want 0; stderr %q", code, errb)
					}
					return
				}
				want := fmt.Sprintf("L: malformed report %s: steps[1] id is empty, want a non-empty string\n", path)
				if code != 1 || errb != want || strings.Contains(errb+out, "Traceback") {
					t.Errorf("exit %d stderr %q, want exit 1 and stderr %q", code, errb, want)
				}
			})
		}
	}
}

// normalizeRollbackCallerText joins lines ended by a backslash continuation,
// removes full-line comments, and then removes double quotes, single quotes
// and backslashes so that names split by shell quoting are still counted.
// Other callers of step_rollback_check are allowed because that function
// runs both validators on each report.
func normalizeRollbackCallerText(text string) string {
	text = strings.ReplaceAll(text, "\\\n", "")
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		lines = append(lines, line)
	}
	return strings.NewReplacer("\"", "", "'", "", "\\", "").Replace(strings.Join(lines, "\n"))
}

// TestRollbackCallersRunBothValidators checks that the only calls to
// rollback_assert_derived in ci.sh are in step_rollback_check, and runs that
// function with stubbed setup to confirm that each report goes through both
// validators, that live_assert_report receives the exact expected assertions,
// and that a failure of either validator fails the check.
func TestRollbackCallersRunBothValidators(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "ci.sh"))
	if err != nil {
		t.Fatal(err)
	}
	caller := ciFunction(t, "step_rollback_check", 0)
	// The whole file must contain only the definition and the two calls.
	normalized := normalizeRollbackCallerText(string(raw))
	if n := strings.Count(normalized, "rollback_assert_derived"); n != 3 {
		t.Fatalf("rollback_assert_derived occurs %d times in ci.sh, want 3 (definition and two calls)", n)
	}
	if !strings.Contains("\n"+normalized+"\n", "\nrollback_assert_derived() {\n") {
		t.Fatal("definition of rollback_assert_derived not found")
	}
	normalizedCaller := normalizeRollbackCallerText(caller)
	for _, call := range []string{
		"  rollback_assert_derived \"${label}\" \"$report\" try-lookup-then-commit '[\"Alice\"]' '[\"Alice\"]' || bad=1",
		"  rollback_assert_derived \"${label} twin\" \"$twin\" try-lookup-then-share '[\"Alice\"]' '[\"Alice\", \"Bob\"]' || bad=1",
	} {
		want := normalizeRollbackCallerText(call)
		found := 0
		for _, line := range strings.Split(normalizedCaller, "\n") {
			if line == want {
				found++
			}
		}
		if found != 1 {
			t.Fatalf("step_rollback_check contains %d copies of %q, want 1", found, call)
		}
	}

	for _, c := range []struct {
		name         string
		failLive     string
		failRollback string
	}{
		{name: "success"},
		{name: "live fails positive", failLive: "rollback.json"},
		{name: "live fails twin", failLive: "rollback-mutant.json"},
		{name: "rollback fails positive", failRollback: "rollback.json"},
		{name: "rollback fails twin", failRollback: "rollback-mutant.json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			failLive := c.failLive
			dir := t.TempDir()
			logPath := filepath.Join(dir, "calls")
			stubs := `
ROLLBACK_REL=unused
LIVE_PROJ=unused
live_check_setup() { :; }
live_check_fixture() { :; }
live_check_test() {
  printf '{}\n' > "$2.json"
  LIVE_RC=0
  if [ "$4" = rollback-mutant.scenario.yaml ]; then LIVE_RC=1; fi
}
log() { :; }
die() { exit 1; }
live_check_dump() { :; }
live_check_cleanup() { :; }
live_assert_report() {
  printf 'live %s %s\n' "$1" "${2##*/}" >> "$CALL_LOG"
  printf '%s' "$3" > "$LIVE_WORK/${2##*/}.expected"
  [ "${2##*/}" != "$FAIL_LIVE" ]
}
rollback_assert_derived() {
  printf 'rollback %s %s\n' "$1" "${2##*/}" >> "$CALL_LOG"
  [ "${2##*/}" != "$FAIL_ROLLBACK" ]
}
`
			cmd := exec.Command("bash", "-c", "set -euo pipefail\n"+stubs+caller+"step_rollback_check\n")
			cmd.Env = append(os.Environ(), "LIVE_WORK="+dir, "CALL_LOG="+logPath, "FAIL_LIVE="+failLive, "FAIL_ROLLBACK="+c.failRollback)
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &out
			err := cmd.Run()
			if err != nil {
				if _, ok := err.(*exec.ExitError); !ok {
					t.Fatal(err)
				}
			}
			if (err == nil) != (failLive == "" && c.failRollback == "") {
				t.Errorf("step_rollback_check error = %v; output %q", err, out.String())
			}
			calls, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			want := "live rollback-check rollback.json\n" +
				"rollback rollback-check rollback.json\n" +
				"live rollback-check twin rollback-mutant.json\n" +
				"rollback rollback-check twin rollback-mutant.json\n"
			if string(calls) != want {
				t.Errorf("calls = %q, want %q", string(calls), want)
			}
			for _, report := range []string{"rollback.json", "rollback-mutant.json"} {
				data, err := os.ReadFile(filepath.Join(dir, report+".expected"))
				if err != nil {
					t.Fatal(err)
				}
				var expected any
				if err := json.Unmarshal(data, &expected); err != nil {
					t.Fatalf("%s expectations: %v", report, err)
				}
				wantJSON := `{"assertions":{"try-lookup-then-commit.expect.visible[Alice][Rollback:Receipt]":["pass",""],"try-lookup-then-commit.expect.not_visible[Bob][Rollback:Receipt]":["pass",""],"try-lookup-then-commit.expect.not_visible[Bob][Rollback:Asset]":["pass",""],"try-lookup-then-commit.expect.not_visible[Carol][Rollback:Receipt]":["pass",""],"try-lookup-then-commit.expect.not_visible[Carol][Rollback:Asset]":["pass",""]},"other_assertions_pass":true,"steps":{"create-asset":"ok","create-gate":"ok","try-lookup-then-commit":"ok"}}`
				if report == "rollback-mutant.json" {
					wantJSON = `{"assertions":{"try-lookup-then-share.expect.visible[Alice][Rollback:Receipt]":["pass",""],"try-lookup-then-share.expect.not_visible[Bob][Rollback:Receipt]":["fail","OBSERVED-PRESENT"],"try-lookup-then-share.expect.not_visible[Bob][Rollback:Asset]":["pass",""],"try-lookup-then-share.expect.not_visible[Carol][Rollback:Receipt]":["pass",""],"try-lookup-then-share.expect.not_visible[Carol][Rollback:Asset]":["pass",""]},"other_assertions_pass":true,"steps":{"create-asset":"ok","create-gate":"ok","try-lookup-then-share":"ok"}}`
				}
				var wantExpected any
				if err := json.Unmarshal([]byte(wantJSON), &wantExpected); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(expected, wantExpected) {
					t.Errorf("%s expectations = %s, want %s", report, string(data), wantJSON)
				}
			}
		})
	}
}
