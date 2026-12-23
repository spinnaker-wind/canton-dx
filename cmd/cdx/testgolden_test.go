// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
)

// writeGolden writes content to name under dir and returns its path.
func writeGolden(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// fixtureMeta is the required report header every fake run in this
// package supplies. artifact.Write refuses a report without backend,
// tier and evidenceClass (issue #139), and a real run always has them
// (the runner fills these defaults), so a fake run that wants its
// report written must carry them too.
var fixtureMeta = artifact.Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"}

// fixtureReport is the normalized report the fixture's fake run
// produces for outcome, exactly as --report would write it, so a test
// can use it as a matching golden.
func fixtureReport(t *testing.T, outcome string) string {
	t.Helper()
	b, err := normalizedBytes(artifact.Report{Meta: fixtureMeta, Steps: []artifact.Step{{ID: "c", Status: "ok"}}, Assertions: []artifact.Assertion{{ID: "c.fails", Outcome: outcome}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestReadGolden pins every readGolden result: no path, a good file,
// and each refusal with its exit code.
func TestReadGolden(t *testing.T) {
	dir := t.TempDir()
	good := writeGolden(t, dir, "g.json", "{}\n")
	empty := writeGolden(t, dir, "empty.json", "")
	if err := os.Symlink(good, filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(good, filepath.Join(dir, "hard.json")); err != nil {
		t.Fatal(err)
	}
	// big is one byte over the largest report cdx writes; Truncate
	// makes it sparse, so the test does not write 8 MiB.
	big := filepath.Join(dir, "big.json")
	if f, err := os.Create(big); err != nil {
		t.Fatal(err)
	} else if err := f.Truncate(artifact.MaxWriteBytes + 1); err != nil {
		t.Fatal(err)
	} else {
		_ = f.Close()
	}
	cases := []struct {
		// name states the case; path and report are readGolden's
		// arguments; code is the expected exit code (0 for success);
		// msg is a substring the error must contain.
		name, path, report string
		code               int
		msg                string
	}{
		{"a regular file is read", good, "", 0, ""},
		{"a regular file next to a different report is read", good, filepath.Join(dir, "r.json"), 0, ""},
		{"a missing file is invalid input", filepath.Join(dir, "none.json"), "", 4, "does not exist"},
		{"a missing directory is invalid input", filepath.Join(dir, "no", "g.json"), "", 4, "does not exist"},
		{"an empty file is invalid input", empty, "", 4, "is empty"},
		{"a directory is invalid input", dir, "", 4, "not a regular file"},
		{"a symbolic link is invalid input", filepath.Join(dir, "link.json"), "", 4, "not a regular file"},
		{"a file over the size cap is invalid input", big, "", 4, "larger than"},
		{"the same path as --report is invalid input", good, good, 4, "also the --report path"},
		{"a hard link to --report is invalid input", good, filepath.Join(dir, "hard.json"), 4, "also the --report path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, code, err := readGolden(tc.path, tc.report)
			if tc.code == 0 {
				if err != nil || code != 0 || string(data) != "{}\n" {
					t.Fatalf("readGolden = %q, %d, %v; want the file content", data, code, err)
				}
				return
			}
			if err == nil || code != tc.code || data != nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("readGolden = %q, %d, %v; want exit %d and %q", data, code, err, tc.code, tc.msg)
			}
		})
	}
	if data, code, err := readGolden("", ""); data != nil || code != 0 || err != nil {
		t.Errorf("readGolden(\"\") = %q, %d, %v; want nothing", data, code, err)
	}
	t.Run("an unreadable file is an environment failure", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs Unix permissions and a non-root user")
		}
		p := writeGolden(t, t.TempDir(), "locked.json", "{}\n")
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		if _, code, err := readGolden(p, ""); code != 2 || err == nil {
			t.Fatalf("readGolden = %d, %v; want exit 2", code, err)
		}
	})
}

// TestGoldenDiff pins the stderr summary: counts, line numbers, signs,
// the cap with its closing line, and the cleaning of hostile text.
func TestGoldenDiff(t *testing.T) {
	// golden is a small report-like file; each row edits a copy.
	golden := "{\n  \"a\": 1,\n  \"b\": [\n    2\n  ],\n  \"c\": 3\n}\n"
	cases := []struct {
		// name states the change; got is the report; removed and
		// added are the expected counts; lines are the summary.
		name           string
		got            string
		removed, added int
		lines          []string
	}{
		{"identical files", golden, 0, 0, nil},
		{"a removed block", "{\n  \"a\": 1,\n  \"c\": 3\n}\n", 3, 0,
			[]string{`line 3: -   "b": [`, "line 4: -     2", "line 5: -   ],"}},
		{"an added line", strings.Replace(golden, "  \"c\": 3\n", "  \"c\": 3,\n  \"d\": 4\n", 1), 1, 2,
			[]string{`line 6: -   "c": 3`, `line 6: +   "c": 3,`, `line 7: +   "d": 4`}},
		{"a missing final newline is a changed last line", strings.TrimSuffix(golden, "\n") + "x", 1, 1,
			[]string{"line 7: - }", "line 7: + }x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			removed, added, lines := goldenDiff([]byte(golden), []byte(tc.got))
			if removed != tc.removed || added != tc.added || !slices.Equal(lines, tc.lines) {
				t.Errorf("goldenDiff = %d, %d, %q; want %d, %d, %q", removed, added, lines, tc.removed, tc.added, tc.lines)
			}
		})
	}
	t.Run("the summary is capped", func(t *testing.T) {
		var a, b strings.Builder
		for i := 0; i < 20; i++ {
			fmt.Fprintf(&a, "a%d\n", i)
			fmt.Fprintf(&b, "b%d\n", i)
		}
		removed, added, lines := goldenDiff([]byte(a.String()), []byte(b.String()))
		if removed != 20 || added != 20 || len(lines) != maxGoldenDiffLines+1 || lines[maxGoldenDiffLines] != "... 32 more changed line(s)" {
			t.Errorf("goldenDiff = %d, %d, %q", removed, added, lines)
		}
	})
	t.Run("hostile text is cleaned and clipped", func(t *testing.T) {
		// evil has an ANSI escape, a bidi override and an over-long tail.
		evil := "\x1b[31mred\u202e" + strings.Repeat("é", 200)
		_, _, lines := goldenDiff([]byte(evil+"\n"), []byte("ok\n"))
		if len(lines) != 2 || strings.ContainsAny(lines[0], "\x1b\u202e") || !strings.HasSuffix(lines[0], "...") || len(lines[0]) > maxGoldenLineBytes+len("line 1: - ...") {
			t.Errorf("summary line not cleaned or clipped: %q", lines)
		}
	})
	t.Run("files too large for the line table fall back to the first difference", func(t *testing.T) {
		// n lines on each side make the table just over the cell cap.
		n := 2001
		var a, b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&a, "line%d\n", i)
			if i == 1500 {
				b.WriteString("changed\n")
			} else {
				fmt.Fprintf(&b, "line%d\n", i)
			}
		}
		if (n+1)*(n+1) <= maxGoldenLCSCells {
			t.Fatal("test input is not over the cell cap")
		}
		removed, added, lines := goldenDiff([]byte(a.String()), []byte(b.String()))
		if removed != n-1500 || added != n-1500 || lines[0] != "line 1501: - line1500" {
			t.Errorf("fallback = %d, %d, %q", removed, added, lines[:2])
		}
	})
}

// TestRunTestGolden runs the pipeline with --golden through the test
// fixture: a match keeps the run's own exit code and says so, a
// mismatch is exit 1 (also over an inconclusive run), and a golden
// that cannot be read is exit 4 before anything runs.
func TestRunTestGolden(t *testing.T) {
	cases := []struct {
		// name states the case; outcome is the fake run's assertion;
		// golden is the golden content, or "" for a missing file;
		// want is the exit code; say is a stderr substring; ran says
		// whether dpm and the run were reached.
		name, outcome, golden string
		want                  exitcode.Code
		say                   string
		ran                   bool
	}{
		{"a matching golden passes", "pass", "match", exitcode.OK, "matches the golden file", true},
		{"a mismatch fails", "pass", "{}\n", exitcode.AssertionFailed, "does not match the golden file", true},
		{"a mismatch outranks an inconclusive run", "inconclusive", "{}\n", exitcode.AssertionFailed, "does not match", true},
		{"a match keeps an inconclusive run inconclusive", "inconclusive", "match", exitcode.Inconclusive, "matches the golden file", true},
		{"a match keeps a failed run failed", "fail", "match", exitcode.AssertionFailed, "matches the golden file", true},
		{"a missing golden is exit 4 before anything runs", "pass", "", exitcode.InvalidInput, "does not exist", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, nil, "", tc.outcome)
			f.p.goldenPath = filepath.Join(f.root, "g.json")
			switch tc.golden {
			case "":
			case "match":
				writeGolden(t, f.root, "g.json", fixtureReport(t, tc.outcome))
			default:
				writeGolden(t, f.root, "g.json", tc.golden)
			}
			code := f.run()
			if code != int(tc.want) || !strings.Contains(f.stderr.String(), tc.say) {
				t.Fatalf("exit %d, want %d with %q; stderr:\n%s", code, tc.want, tc.say, f.stderr.String())
			}
			if ran := slices.Contains(f.log, "run"); ran != tc.ran {
				t.Errorf("run reached = %v, want %v (log %v)", ran, tc.ran, f.log)
			}
			if !tc.ran && (!strings.HasSuffix(f.stderr.String(), claims.Scope+"\n") || strings.Contains(f.stderr.String(), "using dpm")) {
				t.Errorf("a golden refusal must be a usage error before dpm:\n%s", f.stderr.String())
			}
		})
	}
	t.Run("the report and the golden are compared as written", func(t *testing.T) {
		f := newFixture(t, nil, "", "pass")
		f.p.reportPath = filepath.Join(f.root, "r.json")
		f.p.goldenPath = writeGolden(t, f.root, "g.json", fixtureReport(t, "pass"))
		f.p.writeReport = artifact.WriteNormalizedFile
		if code := f.run(); code != 0 {
			t.Fatalf("exit %d; stderr:\n%s", code, f.stderr.String())
		}
		report, _ := os.ReadFile(f.p.reportPath)
		golden, _ := os.ReadFile(f.p.goldenPath)
		if !bytes.Equal(report, golden) {
			t.Errorf("the written report differs from the golden it matched:\n%s\n---\n%s", report, golden)
		}
	})
}

// TestTestCmdGoldenFlag pins the command-line rules for --golden: an
// empty value and a missing value are exit 4 with the scope footer.
func TestTestCmdGoldenFlag(t *testing.T) {
	for _, args := range [][]string{{"test", "--golden", "", "x.scenario.yaml"}, {"test", "x.scenario.yaml", "--golden"}} {
		code, out, errs := cmdRun(args...)
		if code != 4 || out != "" || !strings.Contains(errs, `"--golden"`) || !strings.HasSuffix(errs, claims.Scope+"\n") {
			t.Errorf("%q: code %d, stdout %q, stderr %q", args, code, out, errs)
		}
	}
}
