// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// junitFixture is a pipeline fixture with a --report and a --junit path in
// a fresh directory.
func junitFixture(t *testing.T, outcome string) (f *fixture, report, junitPath string) {
	t.Helper()
	f = newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", outcome)
	dir := t.TempDir()
	return f, filepath.Join(dir, "r.json"), filepath.Join(dir, "j.xml")
}

// TestJUnitWrittenAndExitCodesUnchanged runs each outcome with and without
// --junit: the exit code and the report bytes are the same, and the XML has
// one testcase named after the step, with a failure element only when the
// step did not pass.
func TestJUnitWrittenAndExitCodesUnchanged(t *testing.T) {
	for _, tc := range []struct {
		outcome string
		code    int
		fail    bool
	}{{"pass", 0, false}, {"fail", 1, true}, {"inconclusive", 6, true}} {
		without, report, _ := junitFixture(t, tc.outcome)
		without.p.reportPath = report
		codeWithout := without.run()
		want, err := os.ReadFile(report)
		if err != nil {
			t.Fatal(err)
		}
		with, report2, junitPath := junitFixture(t, tc.outcome)
		with.p.reportPath, with.p.junitPath = report2, junitPath
		code := with.run()
		got, err := os.ReadFile(report2)
		if err != nil {
			t.Fatal(err)
		}
		if code != tc.code || codeWithout != tc.code || !bytes.Equal(got, want) {
			t.Errorf("%s: exit %d (without %d), want %d; report bytes equal: %v\n%s", tc.outcome, code, codeWithout, tc.code, bytes.Equal(got, want), with.stderr.String())
		}
		raw, err := os.ReadFile(junitPath)
		if err != nil {
			t.Fatalf("%s: no JUnit file: %v", tc.outcome, err)
		}
		var suite struct {
			Cases []struct {
				Name    string   `xml:"name,attr"`
				Failure []string `xml:"failure"`
			} `xml:"testcase"`
		}
		if err := xml.Unmarshal(raw, &suite); err != nil || len(suite.Cases) != 1 || suite.Cases[0].Name != "c" || (len(suite.Cases[0].Failure) > 0) != tc.fail {
			t.Errorf("%s: JUnit XML wrong (%v): %s", tc.outcome, err, raw)
		}
		if fi, err := os.Stat(junitPath); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: JUnit file mode %v, want 0600 (%v)", tc.outcome, fi, err)
		}
	}
}

// TestJUnitWithoutReport checks --junit works alone.
func TestJUnitWithoutReport(t *testing.T) {
	f, _, junitPath := junitFixture(t, "pass")
	f.p.junitPath = junitPath
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d\n%s", code, f.stderr.String())
	}
	if _, err := os.Stat(junitPath); err != nil {
		t.Errorf("no JUnit file: %v", err)
	}
}

// TestJUnitPathRefusals checks the preflight: each refusal is exit 4 or 2
// before anything builds, no file is written, and the line says --junit or
// "JUnit file", never "the report".
func TestJUnitPathRefusals(t *testing.T) {
	dir := t.TempDir()
	report := filepath.Join(dir, "r.json")
	golden := filepath.Join(dir, "g.json")
	if err := os.WriteFile(golden, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
		code       int
		line       string
	}{
		{"same as report", report, 4, "is also the --report or --golden path"},
		{"same as golden", golden, 4, "is also the --report or --golden path"},
		{"missing directory", filepath.Join(dir, "no", "j.xml"), 2, "could not write the JUnit file to"},
		{"scenario suffix", filepath.Join(dir, "j.scenario.yaml"), 4, "could not write the JUnit file to"},
		{"dot dot", dir + "/../j.xml", 4, "could not write the JUnit file to"},
		{"directory", dir + "/", 4, "could not write the JUnit file to"},
	} {
		f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "pass")
		f.p.reportPath, f.p.goldenPath, f.p.junitPath = report, golden, tc.path
		code := f.run()
		s := f.stderr.String()
		if code != tc.code || !strings.Contains(s, tc.line) || strings.Contains(s, "write the report") || len(f.log) != 0 {
			t.Errorf("%s: exit %d, log %v, stderr:\n%s", tc.name, code, f.log, s)
		}
	}
	if _, err := os.Stat(report); err == nil {
		t.Errorf("a refused --junit run still wrote the report")
	}
}

// TestJUnitWriteFailure checks a failed JUnit write is exit 2 whatever the
// assertions said (precedence 2 over 1), exit 4 over the size cap, and that
// the report is still written.
func TestJUnitWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		outcome string
		code    int
	}{
		{"disk full, pass", errors.New("disk full"), "pass", 2},
		{"disk full, fail", errors.New("disk full"), "fail", 2},
		{"too large, pass", safeio.ErrTooLarge, "pass", 4},
		{"too large, fail", safeio.ErrTooLarge, "fail", 4},
	} {
		f, report, junitPath := junitFixture(t, tc.outcome)
		f.p.reportPath, f.p.junitPath = report, junitPath
		f.p.writeJUnit = func(string, junit.Suite) error { return tc.err }
		code := f.run()
		if _, err := os.Stat(report); err != nil || code != tc.code || !strings.Contains(f.stderr.String(), "could not write the JUnit file to") {
			t.Errorf("%s: exit %d, want %d (report written: %v)\n%s", tc.name, code, tc.code, err == nil, f.stderr.String())
		}
	}
}

// TestJUnitSuiteIsTheRunners checks the suite handed to the writer is the
// runner's own (step order), untouched by cdx.
func TestJUnitSuiteIsTheRunners(t *testing.T) {
	f, _, junitPath := junitFixture(t, "fail")
	f.p.junitPath = junitPath
	var got junit.Suite
	f.p.writeJUnit = func(_ string, s junit.Suite) error { got = s; return nil }
	_ = f.run()
	if got.Name != "demo" || !got.PreserveOrder || len(got.Cases) != 1 || got.Cases[0].Outcome != "fail" {
		t.Errorf("suite %+v", got)
	}
}
