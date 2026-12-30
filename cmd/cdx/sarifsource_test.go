// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/sarif"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// TestSARIFLinesUseInitiallyLoadedScenario checks that SARIF and
// annotations use the scenario bytes loaded at the start of the run,
// even if the file changes or disappears during the run.
func TestSARIFLinesUseInitiallyLoadedScenario(t *testing.T) {
	for _, tc := range []struct {
		name string
		// change modifies the scenario file after it was loaded.
		change func(t *testing.T, path string)
	}{
		{"edited", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("# added\n# added\n"+lineFixtureScenario), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"removed", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
		{"oversized", func(t *testing.T, path string) {
			big := strings.Repeat("#", int(scenario.MaxScenarioBytes)+1) + "\n" + lineFixtureScenario
			if err := os.WriteFile(path, []byte(big), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"replaced by symlink", func(t *testing.T, path string) {
			other := filepath.Join(t.TempDir(), "other.yaml")
			if err := os.WriteFile(other, []byte("# added\n"+lineFixtureScenario), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, path); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, nil, "", "fail")
			path := filepath.Join(f.proj, "s", "x.scenario.yaml")
			if err := os.WriteFile(path, []byte(lineFixtureScenario), 0o600); err != nil {
				t.Fatal(err)
			}
			// Change the file during the build, which happens after
			// the initial scenario load.
			build := f.p.build
			f.p.build = func(ctx context.Context, cfg lifecycle.Config) error {
				tc.change(t, path)
				return build(ctx, cfg)
			}
			out := filepath.Join(t.TempDir(), "out.sarif")
			f.p.sarifPath = out
			f.p.githubAnnotations = true
			if code := f.run(); code != 1 {
				t.Fatalf("exit %d; stderr:\n%s", code, f.stderr.String())
			}
			raw, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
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
		})
	}
}
