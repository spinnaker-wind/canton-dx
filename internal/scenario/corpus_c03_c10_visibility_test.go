// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// visibleParties returns, per step id, the sorted parties whose
// observed view of that step holds at least one event.
func visibleParties(t *testing.T, name string) map[string][]string {
	t.Helper()
	var rep artifact.Report
	if err := json.Unmarshal(readFile(t, filepath.Join(corpusRoot(t), name, name+".normalized.golden.json")), &rep); err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, st := range rep.Steps {
		saw := []string{}
		for p, o := range st.Observed.ByParty {
			if len(o.Events) > 0 {
				saw = append(saw, p)
			}
		}
		slices.Sort(saw)
		got[st.ID] = saw
	}
	return got
}

// checkVisibility compares visibleParties with want, step by step.
func checkVisibility(t *testing.T, name string, want map[string][]string) {
	t.Helper()
	got := visibleParties(t, name)
	if len(got) != len(want) {
		t.Errorf("%s: %d steps in the golden, want %d", name, len(got), len(want))
	}
	for id, w := range want {
		if !slices.Equal(got[id], w) {
			t.Errorf("%s step %q: parties with events %q, want %q", name, id, got[id], w)
		}
	}
}

// TestC03ExpectedVisibility pins the C-03 visibility: Bob, the choice
// observer of SpawnChild, is informed of the exercise and is a witness
// of the nested Child create, but sees nothing of the Parent create; the
// outsider Carol never sees anything.
func TestC03ExpectedVisibility(t *testing.T) {
	checkVisibility(t, "c03-nested-create", map[string][]string{
		"create-parent": {"Alice"},
		"spawn-child":   {"Alice", "Bob"},
	})
}

// TestC10ExpectedVisibility pins the C-10 visibility: Bob, the contract
// observer, sees the Proposal create and then the consuming Accept
// (archive plus Agreement create); the outsider Carol never sees
// anything.
func TestC10ExpectedVisibility(t *testing.T) {
	checkVisibility(t, "c10-propose-accept", map[string][]string{
		"create-proposal": {"Alice", "Bob"},
		"accept":          {"Alice", "Bob"},
	})
}

// TestC04ExpectedVisibility pins the C-04 visibility: Bob, a contract
// observer of the Target, sees the Target create but is not informed of
// Charlie's fetch (the read-target step shows him nothing); Charlie
// sees the FetchGate and the ReadTarget exercise, never the Target
// create, because the Target reaches him only by disclosure.
func TestC04ExpectedVisibility(t *testing.T) {
	checkVisibility(t, "c04-fetch-visibility", map[string][]string{
		"create-target": {"Alice", "Bob"},
		"create-gate":   {"Alice", "Charlie"},
		"read-target":   {"Alice", "Charlie"},
	})
}
