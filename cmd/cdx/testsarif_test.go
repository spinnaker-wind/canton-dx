// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sarif"
)

func sarifFixture(t *testing.T, outcome string) (f *fixture, report, sarifPath string) {
	t.Helper()
	f = newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", outcome)
	dir := t.TempDir()
	return f, filepath.Join(dir, "r.json"), filepath.Join(dir, "out.sarif")
}

// TestSarifAndAnnotationsExitCodesUnchanged verifies that --sarif and
// --github-annotations do not change exit codes or report bytes, emit
// valid SARIF 2.1.0 with mode 0600, and emit escaped workflow commands
// only on non-passing outcomes.
func TestSarifAndAnnotationsExitCodesUnchanged(t *testing.T) {
	for _, tc := range []struct {
		outcome   string
		code      int
		wantCount int
		wantAnn   string
	}{
		{"pass", 0, 0, ""},
		{"fail", 1, 1, "::error "},
		{"inconclusive", 6, 1, "::warning "},
	} {
		without, report, _ := sarifFixture(t, tc.outcome)
		without.p.reportPath = report
		codeWithout := without.run()
		want, err := os.ReadFile(report)
		if err != nil {
			t.Fatal(err)
		}

		with, report2, sarifPath := sarifFixture(t, tc.outcome)
		with.p.reportPath = report2
		with.p.sarifPath = sarifPath
		with.p.githubAnnotations = true
		code := with.run()
		got, err := os.ReadFile(report2)
		if err != nil {
			t.Fatal(err)
		}
		if code != tc.code || codeWithout != tc.code || !bytes.Equal(got, want) {
			t.Errorf("%s: exit %d (without %d), want %d; report equal=%v\n%s", tc.outcome, code, codeWithout, tc.code, bytes.Equal(got, want), with.stderr.String())
		}
		raw, err := os.ReadFile(sarifPath)
		if err != nil {
			t.Fatalf("%s: no SARIF file: %v", tc.outcome, err)
		}
		var doc sarif.Log
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: invalid SARIF JSON: %v", tc.outcome, err)
		}
		if doc.Version != "2.1.0" || len(doc.Runs) != 1 || len(doc.Runs[0].Results) != tc.wantCount {
			t.Errorf("%s: SARIF results = %d, want %d (doc=%+v)", tc.outcome, len(doc.Runs[0].Results), tc.wantCount, doc)
		}
		if fi, err := os.Stat(sarifPath); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: SARIF mode %v, want 0600 (%v)", tc.outcome, fi, err)
		}
		stderrStr := with.stderr.String()
		if tc.wantAnn == "" {
			if strings.Contains(stderrStr, "::error ") || strings.Contains(stderrStr, "::warning ") {
				t.Errorf("%s: unexpected annotation on stderr:\n%s", tc.outcome, stderrStr)
			}
		} else if !strings.Contains(stderrStr, tc.wantAnn) {
			t.Errorf("%s: missing %q on stderr:\n%s", tc.outcome, tc.wantAnn, stderrStr)
		}
	}
}

func TestSarifPathRefusals(t *testing.T) {
	dir := t.TempDir()
	report := filepath.Join(dir, "r.json")
	junitPath := filepath.Join(dir, "j.xml")
	golden := filepath.Join(dir, "g.json")
	if err := os.WriteFile(golden, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
		code       int
		line       string
	}{
		{"same as report", report, 4, "is also the --report, --junit or --golden path"},
		{"same as junit", junitPath, 4, "is also the --report, --junit or --golden path"},
		{"same as golden", golden, 4, "is also the --report, --junit or --golden path"},
		{"missing directory", filepath.Join(dir, "no", "out.sarif"), 2, "could not write the SARIF file to"},
		{"scenario suffix", filepath.Join(dir, "s.scenario.yaml"), 4, "could not write the SARIF file to"},
		{"dot dot", dir + "/../out.sarif", 4, "could not write the SARIF file to"},
		{"directory", dir + "/", 4, "could not write the SARIF file to"},
	} {
		f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "pass")
		f.p.reportPath, f.p.junitPath, f.p.goldenPath, f.p.sarifPath = report, junitPath, golden, tc.path
		code := f.run()
		s := f.stderr.String()
		if code != tc.code || !strings.Contains(s, tc.line) || strings.Contains(s, "write the report") || len(f.log) != 0 {
			t.Errorf("%s: exit %d, log %v, stderr:\n%s", tc.name, code, f.log, s)
		}
	}
}

func TestSarifWriteFailureExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{"too large", safeio.ErrTooLarge, 4},
		{"io error", errors.New("disk full"), 2},
	} {
		f, _, sarifPath := sarifFixture(t, "pass")
		f.p.sarifPath = sarifPath
		f.p.writeSarif = func(string, artifact.Report, string) error { return tc.err }
		if code := f.run(); code != tc.code {
			t.Errorf("%s: exit %d, want %d; stderr:\n%s", tc.name, code, tc.code, f.stderr.String())
		}
	}
}

func TestSarifScenarioURIGitRootRelative(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	sub := filepath.Join(root, "examples", "demo")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	scen := filepath.Join(sub, "main.scenario.yaml")
	got := sarifScenarioURI(scen, "main.scenario.yaml")
	want := "examples/demo/main.scenario.yaml"
	if got != want {
		t.Fatalf("sarifScenarioURI(%q) = %q, want %q", scen, got, want)
	}
}
