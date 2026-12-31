// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"testing"
)

// TestInterfaceExerciseSendsInterfaceAsTemplateID pins that an exercise
// step naming an interface submits an ExerciseCommand whose templateId
// is that interface identifier (the JSON Ledger API v2 rule: to exercise
// a choice on an interface, specify the interface identifier in
// template_id), normalized like a create template.
func TestInterfaceExerciseSendsInterfaceAsTemplateID(t *testing.T) {
	f := &Fake{}
	sc := iouScenario()
	sc.Steps[1].Exercise.Interface = "ledger-demo:Asset:Holding"
	if _, err := Run(context.Background(), f, sc, "admin"); err != nil {
		t.Fatal(err)
	}
	if len(f.Submits) != 2 {
		t.Fatalf("submits=%d", len(f.Submits))
	}
	var ex struct {
		ExerciseCommand struct {
			TemplateID string `json:"templateId"`
			Choice     string `json:"choice"`
		} `json:"ExerciseCommand"`
	}
	if err := json.Unmarshal(f.Submits[1].Commands[0], &ex); err != nil {
		t.Fatal(err)
	}
	if ex.ExerciseCommand.TemplateID != "#ledger-demo:Asset:Holding" || ex.ExerciseCommand.Choice != "Transfer" {
		t.Fatalf("exercise=%+v, want templateId #ledger-demo:Asset:Holding", ex.ExerciseCommand)
	}
}

// TestTemplateExerciseKeepsImplementingTemplateID pins that an exercise
// without an interface still sends the implementing template from the
// selector, so existing scenarios encode byte-identically.
func TestTemplateExerciseKeepsImplementingTemplateID(t *testing.T) {
	f := &Fake{}
	if _, err := Run(context.Background(), f, iouScenario(), "admin"); err != nil {
		t.Fatal(err)
	}
	var ex struct {
		ExerciseCommand map[string]any `json:"ExerciseCommand"`
	}
	if err := json.Unmarshal(f.Submits[1].Commands[0], &ex); err != nil {
		t.Fatal(err)
	}
	if ex.ExerciseCommand["templateId"] != "Iou:Iou" {
		t.Fatalf("templateId=%v", ex.ExerciseCommand["templateId"])
	}
}
