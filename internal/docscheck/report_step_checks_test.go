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

// TestRollbackCallersRunBothValidators checks that the only calls to
// rollback_assert_derived in ci.sh are in step_rollback_check, and runs that
// function with stubbed setup to confirm that each report goes through both
// validators and that a failure of live_assert_report fails the check.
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
	if got := rollbackCallerPaths(string(raw)); !reflect.DeepEqual(got, wantRollbackCallerPaths) {
		t.Fatalf("paths to rollback_assert_derived = %q, want %q", got, wantRollbackCallerPaths)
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
			for report, last := range map[string]string{
				"rollback.json":        "try-lookup-then-commit",
				"rollback-mutant.json": "try-lookup-then-share",
			} {
				data, err := os.ReadFile(filepath.Join(dir, report+".expected"))
				if err != nil {
					t.Fatal(err)
				}
				var expected struct {
					Steps map[string]string `json:"steps"`
				}
				if err := json.Unmarshal(data, &expected); err != nil {
					t.Fatalf("%s expectations: %v", report, err)
				}
				wantSteps := map[string]string{"create-asset": "ok", "create-gate": "ok", last: "ok"}
				if !reflect.DeepEqual(expected.Steps, wantSteps) {
					t.Errorf("%s expected steps = %v, want %v", report, expected.Steps, wantSteps)
				}
			}
		})
	}
}
