// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// corpusCases lists the corpus directories this test covers. Each
// directory under corpus/ holds <name>.scenario.yaml and
// <name>.normalized.golden.json, where <name> is the directory name,
// and a Daml project (daml.yaml plus daml/*.daml). Add a case here
// when its files land.
var corpusCases = []string{"c01-create-observers", "c02-choice-observers", "c03-nested-create", "c04-fetch-visibility", "c10-propose-accept"}

// corpusRoot returns the corpus directory. The environment variable
// CDX_CORPUS_DIR overrides it (an absolute path to a corpus tree);
// otherwise the test walks up from its working directory to the
// directory holding go.mod and uses its corpus/ child, so no machine
// path is hard-coded.
func corpusRoot(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("CDX_CORPUS_DIR"); v != "" {
		return v
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "corpus")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory; set CDX_CORPUS_DIR")
		}
		dir = parent
	}
}

// damlField returns the value of a top-level "key: value" line of a
// daml.yaml (a one-line scalar, no YAML parse needed for name or version).
func damlField(t *testing.T, yamlText, key string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + key + `:\s*(\S+)\s*$`).FindStringSubmatch(yamlText)
	if m == nil {
		t.Fatalf("daml.yaml has no %q line", key)
	}
	return m[1]
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestCorpusScenariosLoad parses each corpus scenario with the real
// YAMLLoader and checks it against its Daml project: no Fails step
// (the M1 happy-path rule from #151), a project-relative DAR path
// that matches daml.yaml, templates and choices that exist in the
// Daml source, selectors that point at an earlier create step, and
// that scenario.Validate accepts it once the DAR file exists.
func TestCorpusScenariosLoad(t *testing.T) {
	root := corpusRoot(t)
	for _, name := range corpusCases {
		t.Run(name, func(t *testing.T) {
			proj := filepath.Join(root, name)
			doc, err := scenario.LoadFile(proj, name+".scenario.yaml", scenario.YAMLLoader{})
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if doc.Name != name {
				t.Errorf("name = %q, want %q", doc.Name, name)
			}
			daml := string(readFile(t, filepath.Join(proj, "daml.yaml")))
			if pkg := damlField(t, daml, "name"); pkg != name {
				t.Errorf("daml.yaml name = %q, want %q", pkg, name)
			}
			wantDAR := ".daml/dist/" + name + "-" + damlField(t, daml, "version") + ".dar"
			if !slices.Equal(doc.DARs, []string{wantDAR}) {
				t.Errorf("dars = %q, want [%q]", doc.DARs, wantDAR)
			}
			// src is all Daml source text of the project, searched for names.
			var src strings.Builder
			files, _ := filepath.Glob(filepath.Join(proj, "daml", "*.daml"))
			for _, f := range files {
				src.Write(readFile(t, f))
			}
			created := map[string]bool{} // ids of create steps seen so far
			for _, st := range doc.Steps {
				if st.Fails {
					t.Errorf("step %q has Fails set; M1 corpus scenarios are happy-path only", st.ID)
				}
				switch {
				case st.Create != nil:
					// Template looks like #<package>:<Module>:<Entity>.
					parts := strings.Split(strings.TrimPrefix(st.Create.Template, "#"), ":")
					if len(parts) != 3 || parts[0] != name {
						t.Fatalf("step %q template %q is not #%s:Module:Entity", st.ID, st.Create.Template, name)
					}
					if !strings.Contains(src.String(), "module "+parts[1]+" where") || !strings.Contains(src.String(), "template "+parts[2]) {
						t.Errorf("step %q: %s:%s not found in the Daml source", st.ID, parts[1], parts[2])
					}
					created[st.ID] = true
				case st.Exercise != nil:
					sel, err := selector.Parse(st.Exercise.Contract)
					if err != nil || sel.Kind != selector.KindCreated || !created[sel.Step] {
						t.Errorf("step %q contract %q is not a selector for an earlier create step (err %v)", st.ID, st.Exercise.Contract, err)
					}
					if !strings.Contains(src.String(), "choice "+st.Exercise.Choice) {
						t.Errorf("step %q: choice %q not found in the Daml source", st.ID, st.Exercise.Choice)
					}
				default:
					t.Errorf("step %q has neither create nor exercise", st.ID)
				}
			}
			// Validate wants the DAR to exist; create an empty stand-in in a temp workspace.
			ws := t.TempDir()
			if err := os.MkdirAll(filepath.Join(ws, filepath.Dir(wantDAR)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(ws, wantDAR), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := scenario.Validate(*doc, ws); err != nil {
				t.Errorf("Validate: %v", err)
			}
		})
	}
}

// TestCorpusGoldensAreFixedPoints checks each committed golden: it
// decodes as a Report, WriteNormalized of it reproduces the file byte
// for byte (the E2-FIXED row), and its parties, step ids and
// assertion ids agree with the scenario file, so a renamed step or
// party cannot drift from its golden unnoticed.
func TestCorpusGoldensAreFixedPoints(t *testing.T) {
	root := corpusRoot(t)
	for _, name := range corpusCases {
		t.Run(name, func(t *testing.T) {
			proj := filepath.Join(root, name)
			doc, err := scenario.LoadFile(proj, name+".scenario.yaml", scenario.YAMLLoader{})
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			raw := readFile(t, filepath.Join(proj, name+".normalized.golden.json"))
			var rep artifact.Report
			if err := json.Unmarshal(raw, &rep); err != nil {
				t.Fatalf("decode golden: %v", err)
			}
			var out bytes.Buffer
			if err := artifact.WriteNormalized(&out, rep); err != nil {
				t.Fatalf("WriteNormalized: %v", err)
			}
			if !bytes.Equal(out.Bytes(), raw) {
				t.Errorf("golden is not a WriteNormalized fixed point")
			}
			var keys []string
			for k := range rep.Parties {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			want := slices.Sorted(slices.Values(doc.Parties))
			if !slices.Equal(keys, want) {
				t.Errorf("golden parties %q, scenario parties %q", keys, want)
			}
			// The first len(doc.Steps) assertions are the runner's
			// "<step>.fails" cases; the rest are the evaluated expect
			// assertions (issue #292 slice 2), one per party and template.
			if len(rep.Steps) != len(doc.Steps) || len(rep.Assertions) != len(doc.Steps)+expectedEntries(doc) {
				t.Fatalf("golden has %d steps and %d assertions, scenario has %d steps", len(rep.Steps), len(rep.Assertions), len(doc.Steps))
			}
			for i, st := range doc.Steps {
				if rep.Steps[i].ID != st.ID || rep.Assertions[i].ID != st.ID+".fails" {
					t.Errorf("step %d: golden %q/%q, scenario %q", i, rep.Steps[i].ID, rep.Assertions[i].ID, st.ID)
				}
				// every declared party appears in each step's observation.
				got := rep.Steps[i].Observed.ByParty
				for _, p := range doc.Parties {
					if _, ok := got[p]; !ok {
						t.Errorf("step %q: party %q missing from observed.byParty", st.ID, p)
					}
				}
			}
		})
	}
}

// TestC02ExpectedVisibility pins the C-02 visibility the approved
// golden brief states: Bob (contract observer) is not informed of the
// non-consuming Ping; the outsider Dave never sees anything.
func TestC02ExpectedVisibility(t *testing.T) {
	name := "c02-choice-observers"
	var rep artifact.Report
	if err := json.Unmarshal(readFile(t, filepath.Join(corpusRoot(t), name, name+".normalized.golden.json")), &rep); err != nil {
		t.Fatal(err)
	}
	// want maps step id to the parties that see an event in it.
	want := map[string][]string{
		"create-watchable": {"Alice", "Bob"},
		"ping":             {"Alice", "Charlie"},
		"close":            {"Alice", "Bob", "Charlie"},
	}
	for _, st := range rep.Steps {
		var saw []string
		for p, o := range st.Observed.ByParty {
			if len(o.Events) > 0 {
				saw = append(saw, p)
			}
		}
		slices.Sort(saw)
		if !slices.Equal(saw, want[st.ID]) {
			t.Errorf("step %q: parties with events %q, want %q", st.ID, saw, want[st.ID])
		}
	}
}

// expectedEntries counts the evaluated assertions a scenario's expect
// blocks produce: one per (party, template) pair of visible and
// not_visible, one per authorizers and one per fails assertion.
func expectedEntries(doc *scenario.Document) int {
	n := 0
	for _, st := range doc.Steps {
		if st.Expect == nil {
			continue
		}
		for _, pt := range st.Expect.Visible {
			n += len(pt.Templates)
		}
		for _, pt := range st.Expect.NotVisible {
			n += len(pt.Templates)
		}
		if st.Expect.Authorizers != nil {
			n++
		}
		if st.Expect.Fails != nil {
			n++
		}
	}
	return n
}
