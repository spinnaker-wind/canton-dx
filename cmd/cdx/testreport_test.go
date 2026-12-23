// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// dirNames returns the sorted entry names of dir, so a test can see
// that no report or temp file was left behind.
func dirNames(t *testing.T, dir string) (names []string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

// goldenIn is fixture.golden with the golden directory td given as an
// absolute path, for tests that change the working directory.
func (f *fixture) goldenIn(td, name string) {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(td, name+".stderr.txt"))
	if want := strings.NewReplacer("@SCOPE@", claims.Scope, "@TMP@", f.root).Replace(string(b)); err != nil || f.stderr.String() != want {
		f.t.Errorf("%s stderr (golden err %v):\n got %q\nwant %q", name, err, f.stderr.String(), want)
	}
}

// lstatErr is the error of os.Lstat(path).
func lstatErr(path string) error { _, err := os.Lstat(path); return err }

// scenarioFile is the fixture's scenario path.
func (f *fixture) scenarioFile() string { return filepath.Join(f.proj, "s", "x.scenario.yaml") }

// TestReportPathPreflight checks that a --report path that cannot be
// used stops runTest before dpm is probed or the build runs (the step
// log stays empty, no "using dpm" line), with the production writer
// wired in, and pins each line and exit code: 4 with the scope footer
// when the value or its last element is the problem, 2 when the
// parent directory is. Each case is a subtest, so a platform skip
// skips only that case. The test runs in an empty working directory,
// so a relative path such as "." cannot touch the source tree,
// and checks that it and the fixture root stay unchanged.
func TestReportPathPreflight(t *testing.T) {
	td, _ := filepath.Abs("testdata") // a failure shows as a missing golden
	cwd := t.TempDir()
	t.Chdir(cwd)
	named, notDir := `": it names a directory. Choose a file path.`, `": not a directory. Check the path, or choose a different one.`
	for _, tc := range []struct {
		name, path, make string // golden name or label; path with "@" for the root; what to make first
		unix             bool   // needs Unix error text, links, a FIFO or modes (and, for modes, not root)
		code             int
		want             string // part of the line, or "" to compare the golden
	}{
		{"test-report-is-scenario", "@/proj/s/x.scenario.yaml", "", false, 4, ""},
		{"test-report-scenario-suffix", "@/out/run.scenario.yaml", "dir", false, 4, ""},
		{"test-report-scenario-suffix-mixedcase", "@/out/Run.Scenario.YAML", "dir", false, 4, ""},
		{"link to a scenario name", "@/ok.json", "scnlink", true, 4, `": it is a symbolic link, and cdx does not write through links.`},
		{"linked parent", "@/lnk/new.scenario.yaml", "dirlink", true, 4, `lnk/new.scenario.yaml": its name ends in ".scenario.yaml"`},
		{"test-preflight-report-dir-missing", "@/missing/r.json", "", false, 2, ""},
		{"test-report-is-directory", "@/proj", "", false, 4, ""},
		{"test-report-dotdot", "@/proj/../r.json", "", false, 4, ""},
		{"test-report-symlink", "@/link.json", "link", true, 4, ""},
		{"test-report-not-regular", "@/out/pipe", "fifo", true, 4, ""},
		{"test-report-trailing-separator", "@/out/", "dir", false, 4, ""},
		{"test-report-dot", ".", "", false, 4, ""},
		{"test-report-dotdot-leaf", "..", "", false, 4, ""},
		{"dir/.", "@/proj/.", "", false, 4, named},
		{"dir/..", "@/proj/..", "", false, 4, named},
		{"test-report-name-too-long", "@/" + strings.Repeat("a", 256) + ".json", "", true, 2, ""},
		{"test-report-parent-not-dir", "@/f/r.json", "file", true, 2, ""},
		{"file deeper in the parent", "@/f/sub/r.json", "file", true, 2, notDir},
		{"test-report-permission", "@/ro/r.json", "0500", true, 2, ""},
		{"directory not searchable", "@/ro/r.json", "0000", true, 2, `": permission denied in the directory "`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unix && (runtime.GOOS == "windows" || os.Geteuid() == 0 && strings.HasPrefix(tc.make, "0")) {
				t.Skip("not enforced or not the same here")
			}
			f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "pass")
			path := strings.Replace(filepath.FromSlash(tc.path), "@", f.root, 1)
			var err error
			switch at := filepath.Join(f.root, strings.Split(tc.path+"/", "/")[1]); tc.make {
			case "link", "scnlink", "dirlink": // to a missing file, the scenario file, its directory
				err = os.Symlink(map[string]string{"link": filepath.Join(f.root, "target.json"), "scnlink": f.scenarioFile(), "dirlink": filepath.Join(f.proj, "s")}[tc.make], at)
			case "dir", "fifo":
				if err = os.Mkdir(at, 0o700); err == nil && tc.make == "fifo" {
					err = mkfifo(path)
				}
			case "file":
				writeFile(t, at)
			case "0500", "0000":
				mode, _ := strconv.ParseUint(tc.make, 8, 32)
				err = os.Mkdir(at, os.FileMode(mode))
				t.Cleanup(func() { _ = os.Chmod(at, 0o700) })
			}
			if err != nil {
				t.Fatal(err)
			}
			before := dirNames(t, f.root)
			f.p.reportPath, f.p.writeReport = path, osTestPipeline.writeReport
			code := f.run()
			errs := f.stderr.String()
			if code != tc.code || len(f.log) != 0 || strings.Contains(errs, "using dpm") || (tc.want != "" && !strings.Contains(errs, tc.want)) {
				t.Errorf("%q: code %d (want %d), steps %q, stderr:\n%s", path, code, tc.code, f.log, errs)
			}
			if tc.want == "" {
				f.goldenIn(td, tc.name)
			}
			b, _ := os.ReadFile(f.scenarioFile())
			if after, left := dirNames(t, f.root), dirNames(t, cwd); !slices.Equal(before, after) || len(left) != 0 || string(b) != "x" {
				t.Errorf("files %q -> %q, working directory holds %q, scenario file holds %q", before, after, left, b)
			}
		})
	}
}

// TestReportIsScenarioFile is the --report data-loss case: a report
// path that resolves to the SCENARIO file is refused with exit 4
// before anything runs, and the scenario bytes are unchanged, whether
// it is the same relative path, a ./ or // spelling, an absolute
// path, a path through a symbolically linked directory or a hard
// link (a symbolic link to it is refused as a link; see
// TestReportPathPreflight). A hard link made during the run is caught
// by the second check just before the late write. On a build without
// the check, the same-path cases exit 0 and the scenario file is
// replaced by the report JSON.
func TestReportIsScenarioFile(t *testing.T) {
	sep := string(filepath.Separator)
	for _, name := range []string{"same relative path", "./ relative", "// spelling", "absolute", "linked directory", "hard link", "hard link made during the run"} {
		f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "pass")
		t.Chdir(f.proj)
		scen, alias, plink := filepath.Join("s", "x.scenario.yaml"), filepath.Join(f.root, "alias.json"), filepath.Join(f.root, "plink")
		report := map[string]string{"same relative path": scen, "./ relative": "." + sep + scen, "// spelling": "s" + sep + sep + "x.scenario.yaml",
			"absolute": f.scenarioFile(), "linked directory": filepath.Join(plink, scen), "hard link": alias, "hard link made during the run": alias}[name]
		steps, err := 0, error(nil)
		switch name {
		case "linked directory":
			err = os.Symlink(f.proj, plink)
		case "hard link":
			err = os.Link(f.scenarioFile(), alias)
		case "hard link made during the run":
			build := f.p.build
			steps = 3
			f.p.build = func(ctx context.Context, cfg lifecycle.Config) error {
				if err := os.Link(f.scenarioFile(), alias); err != nil {
					t.Skipf("hard links not supported: %v", err)
				}
				return build(ctx, cfg)
			}
		}
		if err != nil {
			t.Logf("%s: skipped: %v", name, err)
			continue
		}
		f.p.reportPath, f.p.writeReport = report, osTestPipeline.writeReport
		code := runTest(context.Background(), f.p, scen, &f.stderr)
		errs := f.stderr.String()
		if code != 4 || len(f.log) != steps || !strings.Contains(errs, "is the scenario file. Choose a different path for --report.") || !strings.HasSuffix(errs, claims.Scope+"\n") {
			t.Errorf("%s: code %d (want 4), steps %q, stderr:\n%s", name, code, f.log, errs)
		}
		if b, err := os.ReadFile(f.scenarioFile()); err != nil || string(b) != "x" {
			t.Errorf("%s: scenario file now holds %q (err %v)", name, b, err)
		}
	}
}

// TestReportPathAccepted pins paths the check must not refuse: a file
// name that only starts with "-" is written, and so is "-" itself, as
// a file named "-" (as on main).
func TestReportPathAccepted(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, p := range []string{"-x.json", "-"} {
		f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "pass")
		f.p.reportPath, f.p.writeReport = p, osTestPipeline.writeReport
		if code, err := f.run(), lstatErr(p); code != 0 || len(f.log) != 3 || err != nil {
			t.Errorf("%s: code %d, steps %q, report %v, stderr:\n%s", p, code, f.log, err, f.stderr.String())
		}
	}
}

// TestReportEmptyValueUsage pins the exit code and the whole stderr of
// "cdx test --report \"\" SCENARIO" byte for byte: exit 4, the usage
// line, the hint and the claims-scope footer. runTestCmd refuses the
// empty value before runTest starts.
func TestReportEmptyValueUsage(t *testing.T) {
	code, out, errs := cmdRun("test", "--report", "", "a.yaml")
	want := "cdx: test: option \"--report\" needs a path, not \"\".\n" + testHint + "\n\n" + claims.Scope + "\n"
	if code != 4 || out != "" || errs != want {
		t.Errorf("code %d, stdout %q, stderr:\n got %q\nwant %q", code, out, errs, want)
	}
}

// TestReportPathProblemEmpty checks that reportPathProblem refuses an
// empty path with exit 4 and a line instead of indexing past its end.
// runTestCmd refuses an empty --report first, so this pins the guard,
// not a line users see.
func TestReportPathProblemEmpty(t *testing.T) {
	code, err := reportPathProblem("", "s.yaml")
	if want := `could not write the report to "": the path is empty. Choose a file path.`; code != 4 || err == nil || err.Error() != want {
		t.Errorf("code %d, err %v, want 4 and %q", code, err, want)
	}
}

// TestReportSuffixResolved checks the check run before the late write:
// a report path that has become a symbolic link to a ".scenario.yaml"
// file (other than the scenario) is refused by its resolved name.
func TestReportSuffixResolved(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "y.scenario.yaml"))
	if err := os.Symlink(filepath.Join(dir, "y.scenario.yaml"), filepath.Join(dir, "ok.json")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, err := reportNotScenario(filepath.Join(dir, "ok.json"), filepath.Join(dir, "x.scenario.yaml"))
	if code != 4 || err == nil || !strings.Contains(err.Error(), `ok.json": its name ends in ".scenario.yaml"`) {
		t.Errorf("code %d, err %v", code, err)
	}
}

// TestReportPreflightCreatesNothing checks that the preflight leaves
// the report's directory as it found it, for a new file and for an
// existing one (which the write after the run replaces).
func TestReportPreflightCreatesNothing(t *testing.T) {
	out := t.TempDir()
	old := filepath.Join(out, "old.json")
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(out, "r.json"), old} {
		code, err := checkReportPath(p, filepath.Join(out, "s.yaml"))
		if b, _ := os.ReadFile(old); code != 0 || err != nil || string(b) != "old" || !slices.Equal(dirNames(t, out), []string{"old.json"}) {
			t.Errorf("%s: code %d, err %v, old.json %q, entries %q", p, code, err, b, dirNames(t, out))
		}
	}
}

// TestReportCauseTrailingPeriod pins the line for a directory error
// that is neither "missing" nor "permission denied": the cause is
// sanitized and loses its own closing periods, so the line ends with
// one period.
func TestReportCauseTrailingPeriod(t *testing.T) {
	err := reportDirErr("r.json", ".", &fs.PathError{Op: "open", Path: "r.json", Err: errors.New("disk \x1b[31mon fire..")})
	if want := `could not write the report to "r.json": disk on fire. Check the path, or choose a different one.`; err.Error() != want {
		t.Errorf("got %q\nwant %q", err, want)
	}
}

// TestReportMissingScenarioStaysUsage checks that a missing scenario
// file is still exit 4 with the scope footer when --report names a
// usable path, and that no report is written.
func TestReportMissingScenarioStaysUsage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dpm"), []byte("#!/bin/sh\necho 'version: 1.1.3'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CDX_DPM", filepath.Join(dir, "dpm"))
	report := filepath.Join(dir, "r.json")
	code, out, errs := cmdRun("test", "--report", report, filepath.Join(dir, "none.scenario.yaml"))
	if _, err := os.Lstat(report); code != 4 || out != "" || !strings.HasSuffix(errs, claims.Scope+"\n") || err == nil {
		t.Errorf("code %d, stdout %q, stderr %q, report written: %v", code, out, errs, err == nil)
	}
}

// TestTestHelpGolden pins the "cdx test --help" bytes, including the
// --report rules, and keeps its prose within 72 columns (the two
// example command lines quote a real path and are exempt).
func TestTestHelpGolden(t *testing.T) {
	code, out, errs := cmdRun("test", "--help")
	if want := golden(t, "test-help.stdout.txt"); code != 0 || out != want || errs != "" {
		t.Errorf("code %d, stderr %q, stdout:\n got %q\nwant %q", code, errs, out, want)
	}
	for _, line := range strings.Split(testHelp, "\n") {
		if len([]rune(line)) > 72 && !strings.HasPrefix(line, "  cdx test ") {
			t.Errorf("help line over 72 columns: %q", line)
		}
	}
}

// TestRunTestWritesRealReport runs runTest with the production report
// writer (osTestPipeline.writeReport, and the nil fallback) and reads
// the real file. Its bytes equal artifact.WriteNormalized of the run's
// document, it is valid JSON, it replaces an older file, a failed
// assertion still writes it (exit 1), and nothing else is left in the
// directory. The run's document holds a tool version and a timestamp,
// which only the raw view keeps, so a raw writer cannot pass for the
// normalized one.
func TestRunTestWritesRealReport(t *testing.T) {
	doc := artifact.Report{Meta: artifact.Meta{Cdx: "9.9.9-e2e", Backend: fixtureMeta.Backend, Tier: fixtureMeta.Tier, EvidenceClass: fixtureMeta.EvidenceClass, Timestamps: &artifact.Timestamps{Started: "2026-12-08T00:00:00Z"}},
		Assertions: []artifact.Assertion{{ID: "c.fails", Outcome: "fail"}}}
	var want bytes.Buffer
	if err := artifact.WriteNormalized(&want, doc); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"production writer", "nil writer fallback"} {
		f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "fail")
		out := filepath.Join(f.root, "out")
		writeFile(t, filepath.Join(out, "r.json"))
		f.p.reportPath, f.p.writeReport = filepath.Join(out, "r.json"), osTestPipeline.writeReport
		if name == "nil writer fallback" {
			f.p.writeReport = nil
		}
		f.p.run = func(context.Context, runner.Ledger, runner.Scenario, runner.Deps) (*runner.Report, error) {
			f.log = append(f.log, "run")
			return &runner.Report{Document: doc}, nil
		}
		if code := f.run(); code != 1 || !slices.Equal(f.log, []string{"build", "boot", "run"}) {
			t.Errorf("%s: code %d, steps %q, stderr:\n%s", name, code, f.log, f.stderr.String())
		}
		got, err := os.ReadFile(f.p.reportPath)
		if err != nil || !bytes.Equal(got, want.Bytes()) || !json.Valid(got) || !bytes.Contains(got, []byte(`"c.fails"`)) || bytes.Contains(got, []byte("9.9.9-e2e")) {
			t.Errorf("%s: report %q (err %v), want %q", name, got, err, want.Bytes())
		}
		if names := dirNames(t, out); !slices.Equal(names, []string{"r.json"}) {
			t.Errorf("%s: directory holds %q, want only r.json", name, names)
		}
	}
}
