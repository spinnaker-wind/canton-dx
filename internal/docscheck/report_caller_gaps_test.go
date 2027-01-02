// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// rollbackCallerPaths returns every reference in ci.sh that reaches
// rollback_assert_derived, directly or through another function. It follows
// references between the shell functions defined in ci.sh.
func rollbackCallerPaths(text string) []string {
	definition := regexp.MustCompile(`^(?:function\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*\(\)\s*\{\s*$`)
	word := regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	// Shell quoting does not change a command name, so remove quotes
	// and backslashes before looking for function names.
	unquote := strings.NewReplacer("\"", "", "'", "", "\\", "")
	type line struct {
		owner string
		text  string
	}
	var lines []line
	owner := "<top>"
	for _, rawLine := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if owner == "<top>" {
			if m := definition.FindStringSubmatch(rawLine); m != nil {
				owner = m[1]
				continue
			}
		} else if rawLine == "}" {
			owner = "<top>"
			continue
		}
		lines = append(lines, line{owner, trimmed})
	}
	reachable := map[string]bool{"rollback_assert_derived": true}
	var paths []string
	for changed := true; changed; {
		changed = false
		paths = nil
		for _, l := range lines {
			seen := map[string]bool{}
			for _, w := range word.FindAllString(unquote.Replace(l.text), -1) {
				if !reachable[w] || seen[w] {
					continue
				}
				seen[w] = true
				paths = append(paths, l.owner+" -> "+w)
				if !reachable[l.owner] {
					reachable[l.owner] = true
					changed = true
				}
			}
		}
	}
	sort.Strings(paths)
	return paths
}

var wantRollbackCallerPaths = []string{
	"<top> -> step_rollback_check",
	"step_rollback_check -> rollback_assert_derived",
	"step_rollback_check -> rollback_assert_derived",
}

// TestRollbackCallerPathsDetectIndirectCallers checks that the caller graph
// finds wrappers, function names stored in variables, quoted names, and
// additional paths through step_rollback_check.
func TestRollbackCallerPathsDetectIndirectCallers(t *testing.T) {
	base := "rollback_assert_derived() {\n  :\n}\n" +
		"step_rollback_check() {\n  rollback_assert_derived L a s\n  rollback_assert_derived L b s\n}\n" +
		"rollback-check) step_rollback_check ;;\n"
	if got := rollbackCallerPaths(base); !reflect.DeepEqual(got, wantRollbackCallerPaths) {
		t.Fatalf("base paths = %q, want %q", got, wantRollbackCallerPaths)
	}
	cases := []struct {
		name  string
		extra string
		want  []string
	}{
		{
			"wrapper chain",
			"wrapper() {\n  f=rollback_assert_derived\n  \"$f\" \"$@\"\n}\nouter() {\n  wrapper L c s\n}\n",
			[]string{"outer -> wrapper", "wrapper -> rollback_assert_derived"},
		},
		{
			"quoted name",
			"quoted() {\n  rollback_\"assert\"_derived L c s\n}\n",
			[]string{"quoted -> rollback_assert_derived"},
		},
		{
			"another caller of the rollback check",
			"again() {\n  step_rollback_check\n}\n",
			[]string{"again -> step_rollback_check"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := append(append([]string{}, wantRollbackCallerPaths...), c.want...)
			sort.Strings(want)
			if got := rollbackCallerPaths(base + c.extra); !reflect.DeepEqual(got, want) {
				t.Errorf("paths = %q, want %q", got, want)
			}
		})
	}
}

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
					want := fmt.Sprintf("L: malformed report %s: %s[%d] id is empty, want a non-empty string\n", path, field, index)
					if code != 1 || errb != want || strings.Contains(errb+out, "Traceback") {
						t.Errorf("exit %d stderr %q, want exit 1 and stderr %q", code, errb, want)
					}
				})
			}
		}
	}
}
