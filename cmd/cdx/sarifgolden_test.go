// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/sarif"
)

const lineFixtureScenario = "version: 1\nsteps:\n  - id: c\n    expect:\n      fails: x\n"

// TestGoldenMismatchAppearsInSARIFAndAnnotations checks that a --golden
// mismatch, which makes cdx test exit 1, is also an error result in the
// SARIF file and an ::error annotation, even when every assertion passed.
func TestGoldenMismatchAppearsInSARIFAndAnnotations(t *testing.T) {
	for _, tc := range []struct {
		name, golden string
		wantCode     int
		wantGolden   bool
	}{
		{"mismatch", "{}\n", 1, true},
		{"match", "match", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, nil, "", "pass")
			scenario := filepath.Join(f.proj, "s", "x.scenario.yaml")
			if err := os.WriteFile(scenario, []byte(lineFixtureScenario), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.golden == "match" {
				f.p.goldenPath = writeGolden(t, f.root, "g.json", fixtureReport(t, "pass"))
			} else {
				f.p.goldenPath = writeGolden(t, f.root, "g.json", tc.golden)
			}
			out := filepath.Join(t.TempDir(), "out.sarif")
			f.p.sarifPath = out
			f.p.githubAnnotations = true
			code := f.run()
			if code != tc.wantCode {
				t.Fatalf("exit %d, want %d; stderr:\n%s", code, tc.wantCode, f.stderr.String())
			}
			raw, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			var doc sarif.Log
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, r := range doc.Runs[0].Results {
				if r.RuleID == "cdx/GOLDEN-MISMATCH" && r.Level == "error" {
					found = true
				}
			}
			if found != tc.wantGolden {
				t.Errorf("SARIF golden result = %v, want %v: %s", found, tc.wantGolden, raw)
			}
			ann := strings.Contains(f.stderr.String(), "title=cdx/GOLDEN-MISMATCH::")
			if ann != tc.wantGolden {
				t.Errorf("annotation golden = %v, want %v; stderr:\n%s", ann, tc.wantGolden, f.stderr.String())
			}
			if tc.wantGolden && !strings.Contains(f.stderr.String(), "does not match the golden file") {
				t.Errorf("golden diff line missing; stderr:\n%s", f.stderr.String())
			}
		})
	}
}

// TestSARIFUsesScenarioLineNumbers checks the pipeline fills line
// numbers from the scenario file for SARIF and annotations.
func TestSARIFUsesScenarioLineNumbers(t *testing.T) {
	f := newFixture(t, nil, "", "fail")
	scenario := filepath.Join(f.proj, "s", "x.scenario.yaml")
	if err := os.WriteFile(scenario, []byte(lineFixtureScenario), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out.sarif")
	f.p.sarifPath = out
	f.p.githubAnnotations = true
	if code := f.run(); code != 1 {
		t.Fatalf("exit %d; stderr:\n%s", code, f.stderr.String())
	}
	raw, _ := os.ReadFile(out)
	var doc sarif.Log
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Runs[0].Results) != 1 || doc.Runs[0].Results[0].Locations[0].PhysicalLocation.Region.StartLine != 3 {
		t.Errorf("SARIF results = %s, want one result at line 3", raw)
	}
	if !strings.Contains(f.stderr.String(), ",line=3,") {
		t.Errorf("annotation line missing; stderr:\n%s", f.stderr.String())
	}
}
