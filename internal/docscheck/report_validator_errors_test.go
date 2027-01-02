// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// ciFunction returns the n-th (0-based) definition of a shell function in
// ci.sh, from its "name() {" line through the matching "}" at column 0.
func ciFunction(t *testing.T, name string, n int) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "ci.sh"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	seen := 0
	for i, l := range lines {
		if l != name+"() {" {
			continue
		}
		if seen < n {
			seen++
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if lines[j] == "}" {
				return strings.Join(lines[i:j+1], "\n") + "\n"
			}
		}
	}
	t.Fatalf("ci.sh has no definition %d of %s", n, name)
	return ""
}

// runShellFunc sources one extracted function and calls it with args.
// It returns the exit code, stdout and stderr.
func runShellFunc(t *testing.T, def, call string, args ...string) (int, string, string) {
	t.Helper()
	script := "set -euo pipefail\n" + def + call + " \"$@\"\n"
	cmd := exec.Command("bash", append([]string{"-c", script, "test"}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return code, out.String(), errb.String()
}

// reportShape is one report file and what the validator must do with it.
type reportShape struct {
	name string
	body []byte
	// missing means the report file is not written at all.
	missing bool
	// wantCode is the expected exit code.
	wantCode int
	// malformed means the report is structurally malformed: exactly one
	// stderr line, starting with "L: malformed report ", and no traceback.
	malformed bool
	// wantErr is a substring the stderr must contain; empty means no check.
	wantErr string
}

// TestLiveAssertReportMalformedShapes checks both definitions of
// live_assert_report in ci.sh. Structurally malformed reports must exit 1
// with one clear line on stderr and no Python traceback. Reports that were
// already rejected while loading keep their "cannot read report" line.
// Valid reports keep their previous result.
func TestLiveAssertReportMalformedShapes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	want := "{\"assertions\":{\"a\":[\"pass\",\"\"]},\"other_assertions_pass\":true,\"meta\":{\"k\":\"v\"},\"steps\":{\"s\":\"ok\"}}"
	shapes := []reportShape{
		{name: "top-level array", body: []byte("[]"), wantCode: 1, malformed: true},
		{name: "top-level string", body: []byte("\"x\""), wantCode: 1, malformed: true},
		{name: "top-level null", body: []byte("null"), wantCode: 1, malformed: true},
		{name: "top-level number", body: []byte("3"), wantCode: 1, malformed: true},
		{name: "top-level true", body: []byte("true"), wantCode: 1, malformed: true},
		{name: "assertions object", body: []byte("{\"assertions\": {}}"), wantCode: 1, malformed: true},
		{name: "assertions string", body: []byte("{\"assertions\": \"x\"}"), wantCode: 1, malformed: true},
		{name: "assertions null", body: []byte("{\"assertions\": null}"), wantCode: 1, malformed: true},
		{name: "assertion item string", body: []byte("{\"assertions\": [\"x\"]}"), wantCode: 1, malformed: true},
		{name: "assertion item null", body: []byte("{\"assertions\": [null]}"), wantCode: 1, malformed: true},
		{name: "assertion item list", body: []byte("{\"assertions\": [[]]}"), wantCode: 1, malformed: true},
		{name: "assertion id list", body: []byte("{\"assertions\": [{\"id\": [], \"outcome\": \"pass\"}]}"), wantCode: 1, malformed: true},
		{name: "steps object", body: []byte("{\"steps\": {}}"), wantCode: 1, malformed: true},
		{name: "steps string", body: []byte("{\"steps\": \"x\"}"), wantCode: 1, malformed: true},
		{name: "steps null", body: []byte("{\"steps\": null}"), wantCode: 1, malformed: true},
		{name: "step item int", body: []byte("{\"steps\": [1]}"), wantCode: 1, malformed: true},
		{name: "step id list", body: []byte("{\"steps\": [{\"id\": [], \"status\": \"ok\"}]}"), wantCode: 1, malformed: true},
		{name: "meta list", body: []byte("{\"meta\": []}"), wantCode: 1, malformed: true},
		{name: "meta string", body: []byte("{\"meta\": \"x\"}"), wantCode: 1, malformed: true},
		{name: "meta null", body: []byte("{\"meta\": null}"), wantCode: 1, malformed: true},
		{name: "truncated JSON", body: []byte("{\"assertions\": ["), wantCode: 1, wantErr: "cannot read report"},
		{name: "non-UTF-8", body: []byte{0xff, 0xfe, '{', '}'}, wantCode: 1, wantErr: "cannot read report"},
		{name: "empty file", body: []byte{}, wantCode: 1, wantErr: "cannot read report"},
		{name: "missing file", missing: true, wantCode: 1, wantErr: "cannot read report"},
		{name: "valid report", body: []byte("{\"assertions\":[{\"id\":\"a\",\"outcome\":\"pass\"}],\"steps\":[{\"id\":\"s\",\"status\":\"ok\"}],\"meta\":{\"k\":\"v\"}}"), wantCode: 0, wantErr: "as expected"},
		{name: "valid report with mismatch", body: []byte("{\"assertions\":[{\"id\":\"a\",\"outcome\":\"fail\"}],\"steps\":[]}"), wantCode: 1, wantErr: "got"},
		{name: "empty object", body: []byte("{}"), wantCode: 1, malformed: true},
	}
	for _, def := range []int{0, 1} {
		fn := ciFunction(t, "live_assert_report", def)
		for _, sh := range shapes {
			t.Run(fmt.Sprintf("definition %d/%s", def+1, sh.name), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "report.json")
				if !sh.missing {
					if err := os.WriteFile(path, sh.body, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				code, out, errb := runShellFunc(t, fn, "live_assert_report", "L", path, want)
				if code != sh.wantCode {
					t.Errorf("exit %d, want %d; stderr: %q", code, sh.wantCode, errb)
				}
				if strings.Contains(errb, "Traceback") || strings.Contains(out, "Traceback") {
					t.Errorf("traceback printed: %q", errb)
				}
				if sh.malformed {
					lines := strings.Split(strings.TrimSuffix(errb, "\n"), "\n")
					if len(lines) != 1 || !strings.HasPrefix(lines[0], "L: malformed report ") {
						t.Errorf("stderr = %q, want one line starting with %q", errb, "L: malformed report ")
					}
				}
				if sh.wantErr != "" && !strings.Contains(errb, sh.wantErr) {
					t.Errorf("stderr = %q, want it to contain %q", errb, sh.wantErr)
				}
			})
		}
	}
}

// TestRollbackAssertDerivedSorted checks that rollback_assert_derived
// compares derived informees and witnesses regardless of order, and still
// fails closed on a missing report, step or derived view, and on a list
// with different contents.
func TestRollbackAssertDerivedSorted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	fn := ciFunction(t, "rollback_assert_derived", 0)
	cases := []struct {
		name     string
		body     string
		missing  bool
		wantCode int
	}{
		{"same order", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Alice\",\"Bob\"]}}]}", false, 0},
		{"reversed witnesses", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Bob\",\"Alice\"]}}]}", false, 0},
		{"different witnesses", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Bob\",\"Carol\"]}}]}", false, 1},
		{"duplicate entry", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Alice\",\"Alice\"]}}]}", false, 1},
		{"missing witnesses", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"]}}]}", false, 1},
		{"witnesses not a list", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":\"Alice\"}}]}", false, 1},
		{"missing report", "", true, 1},
		{"missing step", "{\"steps\":[]}", false, 1},
		{"duplicate step", "{\"steps\":[{\"id\":\"st\",\"derived\":{}},{\"id\":\"st\",\"derived\":{}}]}", false, 1},
		{"no derived view", "{\"steps\":[{\"id\":\"st\"}]}", false, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "report.json")
			if !c.missing {
				if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			code, out, errb := runShellFunc(t, fn, "rollback_assert_derived", "L", path, "st", "[\"Alice\"]", "[\"Alice\", \"Bob\"]")
			if code != c.wantCode {
				t.Errorf("exit %d, want %d; stderr: %q", code, c.wantCode, errb)
			}
			if strings.Contains(errb, "Traceback") || strings.Contains(out, "Traceback") {
				t.Errorf("traceback printed: %q", errb)
			}
		})
	}
}

// TestLiveAssertReportRequiredFields checks that reports missing the
// assertions or steps list, wrapped reports, and entries with wrongly
// typed fields fail with one "malformed report" line, under both the
// init-structured-check expectation and a full expectation.
func TestLiveAssertReportRequiredFields(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	bad := []struct{ name, body string }{
		{"empty object", "{}"},
		{"missing assertions", "{\"steps\": []}"},
		{"missing steps", "{\"assertions\": []}"},
		{"wrapped report", "{\"report\": {\"assertions\": [], \"steps\": []}}"},
		{"extra empty step", "{\"assertions\": [{\"id\": \"a\", \"outcome\": \"pass\"}], \"steps\": [{}]}"},
		{"extra assertion numeric id", "{\"assertions\": [{\"id\": \"a\", \"outcome\": \"pass\"}, {\"id\": 7, \"outcome\": \"pass\"}], \"steps\": []}"},
		{"extra assertion missing id", "{\"assertions\": [{\"id\": \"a\", \"outcome\": \"pass\"}, {\"outcome\": \"pass\"}], \"steps\": []}"},
		{"extra assertion non-string reason", "{\"assertions\": [{\"id\": \"a\", \"outcome\": \"pass\"}, {\"id\": \"b\", \"outcome\": \"pass\", \"reason\": 3}], \"steps\": []}"},
		{"assertion missing outcome", "{\"assertions\": [{\"id\": \"a\"}], \"steps\": []}"},
		{"step missing status", "{\"assertions\": [], \"steps\": [{\"id\": \"s\"}]}"},
		{"step numeric status", "{\"assertions\": [], \"steps\": [{\"id\": \"s\", \"status\": 1}]}"},
	}
	good := []struct{ name, body string }{
		{"passing assertion without reason", "{\"assertions\": [{\"id\": \"a\", \"outcome\": \"pass\"}], \"steps\": [{\"id\": \"s\", \"status\": \"ok\"}]}"},
		{"extra fields", "{\"schema\": \"x\", \"assertions\": [{\"id\": \"a\", \"outcome\": \"pass\", \"evidence\": {}}], \"steps\": [{\"id\": \"s\", \"status\": \"ok\", \"derived\": {}}]}"},
	}
	wants := []string{"{\"other_assertions_pass\": true}", "{\"assertions\": {\"a\": [\"pass\", \"\"]}, \"other_assertions_pass\": true}"}
	for _, def := range []int{0, 1} {
		fn := ciFunction(t, "live_assert_report", def)
		for _, want := range wants {
			for _, b := range bad {
				path := filepath.Join(t.TempDir(), "report.json")
				if err := os.WriteFile(path, []byte(b.body), 0o600); err != nil {
					t.Fatal(err)
				}
				code, out, errb := runShellFunc(t, fn, "live_assert_report", "L", path, want)
				lines := strings.Split(strings.TrimSuffix(errb, "\n"), "\n")
				if code != 1 || len(lines) != 1 || !strings.HasPrefix(lines[0], "L: malformed report ") || strings.Contains(errb+out, "Traceback") {
					t.Errorf("definition %d %s want %s: exit %d stderr %q, want exit 1 and one malformed-report line", def+1, b.name, want, code, errb)
				}
			}
			for _, g := range good {
				path := filepath.Join(t.TempDir(), "report.json")
				if err := os.WriteFile(path, []byte(g.body), 0o600); err != nil {
					t.Fatal(err)
				}
				code, _, errb := runShellFunc(t, fn, "live_assert_report", "L", path, want)
				if code != 0 {
					t.Errorf("definition %d %s want %s: exit %d stderr %q, want exit 0", def+1, g.name, want, code, errb)
				}
			}
		}
	}
}

// TestLiveAssertReportExceptionHandler reaches the catch-all exception
// handler with a well-formed report and an expectation whose assertions
// value is not an object. The handler must exit 1 with one line.
func TestLiveAssertReportExceptionHandler(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	for _, def := range []int{0, 1} {
		fn := ciFunction(t, "live_assert_report", def)
		for _, want := range []string{"{\"assertions\": []}", "{\"assertions\": {\"a\": 5}}"} {
			path := filepath.Join(t.TempDir(), "report.json")
			if err := os.WriteFile(path, []byte("{\"assertions\": [{\"id\": \"a\", \"outcome\": \"pass\"}], \"steps\": []}"), 0o600); err != nil {
				t.Fatal(err)
			}
			code, out, errb := runShellFunc(t, fn, "live_assert_report", "L", path, want)
			lines := strings.Split(strings.TrimSuffix(errb, "\n"), "\n")
			if code != 1 || len(lines) != 1 || !strings.HasPrefix(lines[0], "L: malformed report ") || strings.Contains(errb+out, "Traceback") {
				t.Errorf("definition %d want %s: exit %d stderr %q, want exit 1 and one malformed-report line", def+1, want, code, errb)
			}
		}
	}
}

// TestRollbackAssertDerivedFollowup checks duplicate preservation and
// one-line failures for malformed rollback reports.
func TestRollbackAssertDerivedFollowup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	fn := ciFunction(t, "rollback_assert_derived", 0)
	cases := []struct {
		name      string
		body      string
		wantCode  int
		malformed bool
	}{
		{"extra duplicate witness", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Alice\",\"Alice\",\"Bob\"]}}]}", 1, false},
		{"extra duplicate informee", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\",\"Alice\"],\"witnesses\":[\"Alice\",\"Bob\"]}}]}", 1, false},
		{"reversed witnesses still pass", "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Bob\",\"Alice\"]}}]}", 0, false},
		{"top-level array", "[]", 1, true},
		{"top-level null", "null", 1, true},
		{"top-level string", "\"x\"", 1, true},
		{"steps null", "{\"steps\": null}", 1, true},
		{"steps number", "{\"steps\": 3}", 1, true},
		{"steps string", "{\"steps\": \"st\"}", 1, true},
		{"steps object", "{\"steps\": {\"st\": 1}}", 1, true},
		{"steps scalar item", "{\"steps\": [\"st\"]}", 1, true},
		{"step id list", "{\"steps\": [{\"id\": [], \"derived\": {}}]}", 1, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "report.json")
			if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			code, out, errb := runShellFunc(t, fn, "rollback_assert_derived", "L", path, "st", "[\"Alice\"]", "[\"Alice\", \"Bob\"]")
			if code != c.wantCode {
				t.Errorf("exit %d, want %d; stderr %q", code, c.wantCode, errb)
			}
			if strings.Contains(errb+out, "Traceback") {
				t.Errorf("traceback printed: %q", errb)
			}
			if c.malformed {
				lines := strings.Split(strings.TrimSuffix(errb, "\n"), "\n")
				if len(lines) != 1 || !strings.HasPrefix(lines[0], "L: malformed report ") {
					t.Errorf("stderr = %q, want one malformed-report line", errb)
				}
			}
		})
	}
}

// TestRollbackAssertDerivedNonStringStepIDs checks that an extra step whose
// id is not a string is rejected with the same one-line error that
// live_assert_report prints, even when the expected step is present and valid.
func TestRollbackAssertDerivedNonStringStepIDs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	rollback := ciFunction(t, "rollback_assert_derived", 0)
	live := ciFunction(t, "live_assert_report", 1)
	cases := []struct {
		name  string
		extra string
		kind  string
	}{
		{"numeric", "{\"id\":7,\"status\":\"ok\"}", "int"},
		{"null", "{\"id\":null,\"status\":\"ok\"}", "NoneType"},
		{"boolean", "{\"id\":true,\"status\":\"ok\"}", "bool"},
		{"missing", "{\"status\":\"ok\"}", "NoneType"},
		{"list", "{\"id\":[],\"status\":\"ok\"}", "list"},
		{"string", "{\"id\":\"other\",\"status\":\"ok\"}", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := "{\"assertions\":[],\"steps\":[{\"id\":\"st\",\"status\":\"ok\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Alice\",\"Bob\"]}}," + c.extra + "]}"
			path := filepath.Join(t.TempDir(), "report.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			code, out, errb := runShellFunc(t, rollback, "rollback_assert_derived", "L", path, "st", "[\"Alice\"]", "[\"Alice\", \"Bob\"]")
			if c.kind == "" {
				if code != 0 {
					t.Errorf("exit %d, want 0 for an extra step with a string id; stderr %q", code, errb)
				}
				return
			}
			want := fmt.Sprintf("L: malformed report %s: steps[1] id is %s, want a string\n", path, c.kind)
			if code != 1 || errb != want || strings.Contains(errb+out, "Traceback") {
				t.Errorf("exit %d stderr %q, want exit 1 and stderr %q", code, errb, want)
			}
			liveCode, _, liveErr := runShellFunc(t, live, "live_assert_report", "L", path, "{\"other_assertions_pass\":true}")
			if liveCode != 1 || liveErr != want {
				t.Errorf("live_assert_report: exit %d stderr %q, want exit 1 and stderr %q", liveCode, liveErr, want)
			}
		})
	}
}

// TestRollbackAssertDerivedExceptionHandler checks that an unexpected
// exception during the rollback comparison exits 1 with one error line.
// The preceding shape checks reject ordinary malformed reports, so this test
// injects an exception into the extracted copy of the function, after those
// checks, using an otherwise valid report.
func TestRollbackAssertDerivedExceptionHandler(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	fn := ciFunction(t, "rollback_assert_derived", 0)
	anchor := "try:\n    steps = [s for s in doc.get(\"steps\", []) if s.get(\"id\") == sid]\n"
	if strings.Count(fn, anchor) != 1 {
		t.Fatal("rollback comparison block not found exactly once")
	}
	fn = strings.Replace(fn, anchor, "try:\n    raise RuntimeError(\"injected comparison failure\")\n    steps = [s for s in doc.get(\"steps\", []) if s.get(\"id\") == sid]\n", 1)
	path := filepath.Join(t.TempDir(), "report.json")
	body := "{\"steps\":[{\"id\":\"st\",\"derived\":{\"informees\":[\"Alice\"],\"witnesses\":[\"Alice\",\"Bob\"]}}]}"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errb := runShellFunc(t, fn, "rollback_assert_derived", "L", path, "st", "[\"Alice\"]", "[\"Alice\", \"Bob\"]")
	want := fmt.Sprintf("L: malformed report %s: injected comparison failure\n", path)
	if code != 1 || errb != want || strings.Contains(errb+out, "Traceback") {
		t.Errorf("exit %d stderr %q, want exit 1 and stderr %q", code, errb, want)
	}
}
