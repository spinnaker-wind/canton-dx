// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// TestMultiParticipantCrossChecksScenarios loads the checked-in
// three-participant cross-check scenarios without a ledger. Both files must
// validate, use the same logical participant topology, and contain the step
// IDs whose results the live CI check verifies.
func TestMultiParticipantCrossChecksScenarios(t *testing.T) {
	t.Parallel()
	wantParticipants := []runmodel.Participant{
		{Name: "issuer", Parties: []string{"Alice"}},
		{Name: "counterparty", Parties: []string{"Bob"}},
		{Name: "outsider", Parties: []string{"Carol"}},
	}
	cases := []struct {
		file  string
		steps []string
	}{
		{"three-participant-cross-checks.scenario.yaml", []string{
			"create-asset", "create-gate", "create-coin", "create-bob-asset", "create-bob-gate",
			"fetch-by-key", "exercise-by-key", "lookup-by-key-hit", "lookup-by-key-miss",
			"counterparty-fetch-by-key", "interface-peek", "interface-delegate",
			"rolled-back-fetch-by-key", "interface-retire",
		}},
		{"three-participant-cross-checks-mutant.scenario.yaml", []string{
			"create-asset", "create-gate", "create-coin",
			"fetch-by-key", "exercise-by-key", "interface-peek", "rolled-back-fetch-by-key",
		}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "multi-participant-privacy", "scenarios", c.file))
			if err != nil {
				t.Fatal(err)
			}
			ws := t.TempDir()
			dist := filepath.Join(ws, ".daml", "dist")
			if err := os.MkdirAll(dist, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dist, "multi-participant-privacy-0.0.1.dar"), []byte("dar"), 0o600); err != nil {
				t.Fatal(err)
			}
			doc, err := (scenario.YAMLLoader{}).Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := scenario.Validate(*doc, ws); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(doc.Participants, wantParticipants) {
				t.Errorf("participants = %+v, want %+v", doc.Participants, wantParticipants)
			}
			var ids []string
			for _, st := range doc.Steps {
				ids = append(ids, st.ID)
			}
			if !reflect.DeepEqual(ids, c.steps) {
				t.Errorf("steps = %v, want %v", ids, c.steps)
			}
		})
	}
}
