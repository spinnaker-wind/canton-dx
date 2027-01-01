// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

import (
	"slices"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

// fetchWitnessProof itself must leave every party inconclusive when the
// witness list of an incomplete fetch may omit a witness. These tests
// call it directly, with KeyFetches empty, so no earlier guard helps.
func TestFetchWitnessProofFailsClosedOnPartialWitnessLists(t *testing.T) {
	e := evaluator{cfg: fullGuards, verified: map[string]bool{"C-05": true}}

	// A by-key fetch whose maintainer Charlie is not a signatory is C-07.
	// Charlie is not in the derived witness list.
	res, err := derive.Derive(derive.Tx{Roots: []derive.Node{{
		ID: "f", Kind: derive.KindFetch, Signatories: L("Alice"), Actors: L("Alice"),
		ByKey: true, KeyMaintainers: L("Charlie"),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	n := res.Nodes[0]
	if !slices.Contains(n.Unverified, derive.CaseKeyLookup) {
		t.Fatalf("fetch unverified = %v, want C-07", n.Unverified)
	}
	if len(n.Witnesses) == 0 || slices.Contains(n.Witnesses, "Charlie") {
		t.Fatalf("witnesses = %v, want a non-empty list without Charlie", n.Witnesses)
	}
	c07 := FetchWitness{Template: iou, Witnesses: slices.Clone(n.Witnesses), Incomplete: true, IncompleteCases: slices.Clone(n.Unverified)}

	cases := []struct {
		name  string
		fetch FetchWitness
		party string
		want  fetchProof
	}{
		{"C-07 omitted maintainer", c07, "Charlie", fetchProofIncomplete},
		{"C-07 other unnamed party", c07, "Bob", fetchProofIncomplete},
		{"C-07 named witness", c07, "Alice", fetchProofIncomplete},
		{"C-07 with unknown template", FetchWitness{Template: Template{ID: "not a template"}, Witnesses: L("Alice"), Incomplete: true, IncompleteCases: L("C-07")}, "Charlie", fetchProofIncomplete},
		{"C-06", FetchWitness{Template: iou, Witnesses: L("Alice"), Incomplete: true, IncompleteCases: L("C-06")}, "Charlie", fetchProofIncomplete},
		{"non-rule-6 reason", FetchWitness{Template: iou, Witnesses: L("Alice"), Incomplete: true, IncompleteCases: L("witness-list-partial")}, "Charlie", fetchProofIncomplete},
		{"no recorded reason", FetchWitness{Template: iou, Witnesses: L("Alice"), Incomplete: true}, "Charlie", fetchProofIncomplete},
		{"verified and unverified reasons", FetchWitness{Template: iou, Witnesses: L("Alice"), Incomplete: true, IncompleteCases: L("C-05", "C-07")}, "Charlie", fetchProofIncomplete},
		{"reason without incomplete flag", FetchWitness{Template: iou, Witnesses: L("Alice"), IncompleteCases: L("C-07")}, "Charlie", fetchProofIncomplete},
		{"verified C-05 unnamed party", FetchWitness{Template: iou, Witnesses: L("Alice"), Incomplete: true, IncompleteCases: L("C-05")}, "Charlie", fetchProofNone},
		{"verified C-05 named party", FetchWitness{Template: iou, Witnesses: L("Alice"), Incomplete: true, IncompleteCases: L("C-05")}, "Alice", fetchProofIncomplete},
		{"unknown template only, unnamed party", FetchWitness{Template: Template{ID: "not a template"}, Witnesses: L("Alice")}, "Charlie", fetchProofNone},
		{"C-07 on another template", FetchWitness{Template: Template{ID: pkgID + ":Gate:Gate"}, Witnesses: L("Alice"), Incomplete: true, IncompleteCases: L("C-07")}, "Charlie", fetchProofNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := &Derived{Fetches: []FetchWitness{c.fetch}}
			if len(d.KeyFetches) != 0 {
				t.Fatal("KeyFetches must be empty")
			}
			if got := e.fetchWitnessProof(d, c.party, "Iou:Iou"); got != c.want {
				t.Errorf("fetchWitnessProof(%s) = %d, want %d", c.party, got, c.want)
			}
		})
	}

	// C-05 bounds the list only when this evaluator has verified it.
	unverified := evaluator{cfg: fullGuards, verified: map[string]bool{}}
	d := &Derived{Fetches: []FetchWitness{{Template: iou, Witnesses: L("Alice"), Incomplete: true, IncompleteCases: L("C-05")}}}
	if got := unverified.fetchWitnessProof(d, "Charlie", "Iou:Iou"); got != fetchProofIncomplete {
		t.Errorf("unverified C-05 = %d, want incomplete", got)
	}

	// Marking C-07 verified on an evaluator still does not bound C-07.
	forged := evaluator{cfg: fullGuards, verified: map[string]bool{"C-05": true, "C-07": true}}
	if got := forged.fetchWitnessProof(&Derived{Fetches: []FetchWitness{c07}}, "Charlie", "Iou:Iou"); got != fetchProofIncomplete {
		t.Errorf("C-07 marked verified = %d, want incomplete", got)
	}

	// A separate complete fetch naming the party still proves it.
	d = &Derived{Fetches: []FetchWitness{c07, {Template: iou, Witnesses: L("Charlie")}}}
	if got := e.fetchWitnessProof(d, "Charlie", "Iou:Iou"); got != fetchProofProven {
		t.Errorf("proven with C-07 = %d, want proven", got)
	}
}

// A direct evaluation without KeyFetches also stays inconclusive.
func TestEvaluateC07FetchWithoutKeyFetchesStaysInconclusive(t *testing.T) {
	for i, reasons := range [][]string{{"C-07"}, {"witness-list-partial"}, nil} {
		d := mixedFetches(t, FetchWitness{Template: iou, Witnesses: L("Dave"), Incomplete: true, IncompleteCases: reasons})
		d.KeyFetches = nil
		checkRollbackRow(t, oracleRow{id: "FPL-DIRECT-" + string(rune('A'+i)), in: func(t testing.TB) Input {
			return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(d)), VerifiedCases: []string{"C-05"}}
		}, outcome: I, reason: ReasonDerivedMismatch})
	}
}
