// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestReportValidatorsRejectWhitespaceIDs checks that whitespace-only step
// ids are rejected like empty ids by all three validators, and that both
// live_assert_report definitions also reject empty or whitespace-only
// assertion ids.
func TestReportValidatorsRejectWhitespaceIDs(t *testing.T) {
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
		for _, field := range []string{"steps", "assertions"} {
			if v.name == "rollback_assert_derived" && field == "assertions" {
				continue
			}
			for _, id := range []string{"", " ", "\t\n", "\u00a0", "other"} {
				t.Run(fmt.Sprintf("%s_%d/%s/%q", v.name, v.def+1, field, id), func(t *testing.T) {
					steps := []any{map[string]any{"id": "st", "status": "ok", "derived": map[string]any{"informees": []string{"Alice"}, "witnesses": []string{"Alice"}}}}
					assertions := []any{}
					if field == "steps" {
						steps = append(steps, map[string]any{"id": id, "status": "ok"})
					} else {
						assertions = append(assertions, map[string]any{"id": id, "outcome": "pass"})
					}
					body, err := json.Marshal(map[string]any{"steps": steps, "assertions": assertions})
					if err != nil {
						t.Fatal(err)
					}
					path := filepath.Join(t.TempDir(), "report.json")
					if err := os.WriteFile(path, body, 0o600); err != nil {
						t.Fatal(err)
					}
					args := []string{"L", path, "{\"other_assertions_pass\":true}"}
					if v.name == "rollback_assert_derived" {
						args = []string{"L", path, "st", "[\"Alice\"]", "[\"Alice\"]"}
					}
					code, out, errb := runShellFunc(t, fn, v.name, args...)
					if id == "other" {
						if code != 0 {
							t.Errorf("exit %d, want 0; stderr %q", code, errb)
						}
						return
					}
					index := 0
					if field == "steps" {
						index = 1
					}
					want := fmt.Sprintf("L: malformed report %s: %s[%d] id is empty or whitespace-only, want a non-empty string\n", path, field, index)
					if code != 1 || errb != want || strings.Contains(errb+out, "Traceback") {
						t.Errorf("exit %d stderr %q, want exit 1 and stderr %q", code, errb, want)
					}
				})
			}
		}
	}
}
