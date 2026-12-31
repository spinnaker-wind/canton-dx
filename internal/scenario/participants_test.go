// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// TestParticipantsYAMLValid verifies that a strict two-participant scenario
// parses cleanly with YAMLLoader and validates against a workspace containing
// the declared DAR.
func TestParticipantsYAMLValid(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	darDir := filepath.Join(ws, ".daml", "dist")
	if err := os.MkdirAll(darDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(darDir, "mp.dar"), []byte("dar"), 0o600); err != nil {
		t.Fatal(err)
	}

	raw := []byte(`version: "1"
name: two-participant-privacy
dars:
  - .daml/dist/mp.dar
participants:
  - name: bank
    parties:
      - Alice
  - name: counterparty
    parties:
      - Bob
      - Carol
parties:
  - Alice
  - Bob
  - Carol
steps:
  - id: create-shared
    actAs:
      - Alice
    create:
      template: "#mp:MP:PrivateNote"
      args:
        owner: $Alice
        reader: $Bob
        label: "deal"
    expect:
      visible:
        Alice:
          - "MP:PrivateNote"
        Bob:
          - "MP:PrivateNote"
      not_visible:
        Carol:
          - "MP:PrivateNote"
`)
	doc, err := (scenario.YAMLLoader{}).Parse(raw)
	if err != nil {
		t.Fatalf("Parse valid multi-participant scenario failed: %v", err)
	}
	if err := scenario.Validate(*doc, ws); err != nil {
		t.Fatalf("Validate valid multi-participant scenario failed: %v", err)
	}
}

// TestParticipantsSchemaDeclaresProperty verifies that schemas/scenario.v1.json
// defines the optional top-level "participants" property so editors and MCP
// schema validation stay in sync with the Go loader.
func TestParticipantsSchemaDeclaresProperty(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("..", "..", "schemas", "scenario.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	props, _ := root["properties"].(map[string]any)
	if _, ok := props["participants"]; !ok {
		t.Fatal("schemas/scenario.v1.json is missing top-level property \"participants\"")
	}
}

// TestParticipantsInvalidCases verifies that every invalid multi-participant
// configuration fails closed at parse or validate time.
func TestParticipantsInvalidCases(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	darDir := filepath.Join(ws, ".daml", "dist")
	if err := os.MkdirAll(darDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(darDir, "mp.dar"), []byte("dar"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "single_participant_rejected",
			yaml: `version: "1"
dars: [.daml/dist/mp.dar]
participants:
  - name: onlyone
    parties: [Alice]
parties: [Alice]
steps:
  - id: s1
    actAs: [Alice]
    create: { template: "M:T" }
`,
		},
		{
			name: "over_max_participants_rejected",
			yaml: `version: "1"
dars: [.daml/dist/mp.dar]
participants:
  - name: p1
    parties: [A]
  - name: p2
    parties: [B]
  - name: p3
    parties: [C]
  - name: p4
    parties: [D]
  - name: p5
    parties: [E]
parties: [A, B, C, D, E]
steps:
  - id: s1
    actAs: [A]
    create: { template: "M:T" }
`,
		},
		{
			name: "duplicate_participant_name",
			yaml: `version: "1"
dars: [.daml/dist/mp.dar]
participants:
  - name: bank
    parties: [Alice]
  - name: bank
    parties: [Bob]
parties: [Alice, Bob]
steps:
  - id: s1
    actAs: [Alice]
    create: { template: "M:T" }
`,
		},
		{
			name: "unassigned_party",
			yaml: `version: "1"
dars: [.daml/dist/mp.dar]
participants:
  - name: p1
    parties: [Alice]
  - name: p2
    parties: [Bob]
parties: [Alice, Bob, Carol]
steps:
  - id: s1
    actAs: [Alice]
    create: { template: "M:T" }
`,
		},
		{
			name: "party_on_two_participants",
			yaml: `version: "1"
dars: [.daml/dist/mp.dar]
participants:
  - name: p1
    parties: [Alice, Bob]
  - name: p2
    parties: [Bob]
parties: [Alice, Bob]
steps:
  - id: s1
    actAs: [Alice]
    create: { template: "M:T" }
`,
		},
		{
			name: "cross_participant_actAs",
			yaml: `version: "1"
dars: [.daml/dist/mp.dar]
participants:
  - name: p1
    parties: [Alice]
  - name: p2
    parties: [Bob]
parties: [Alice, Bob]
steps:
  - id: s1
    actAs: [Alice, Bob]
    create: { template: "M:T" }
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, err := (scenario.YAMLLoader{}).Parse([]byte(tc.yaml))
			if err != nil {
				// Rejected at parse time — valid fail-closed outcome.
				return
			}
			if err := scenario.Validate(*doc, ws); err == nil {
				t.Fatalf("%s: expected parse or validate error, got nil", tc.name)
			}
		})
	}
}
