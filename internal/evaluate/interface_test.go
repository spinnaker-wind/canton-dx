// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

func ifaceNode(n derive.Node) derive.Node { n.Interface = true; return n }

// TestInterfaceVisibilityIsDecided checks visibility verdicts for the
// interface shapes exercised live. A party the ordinary exercise rules
// inform passes visible and fails not_visible only when observed; a
// party those rules do not inform passes not_visible. None of the
// verdicts is UNVERIFIED-SEMANTICS:C-06.
func TestInterfaceVisibilityIsDecided(t *testing.T) {
	absent := func(d *Derived) StepEvidence {
		return with(committed(d), func(e *StepEvidence) { e.Reads = reads(ReadComplete, []string{"Alice", "Bob", "Carol", "Dave"}) })
	}
	seen := func(d *Derived, parties ...string) StepEvidence {
		return with(committed(d), func(e *StepEvidence) {
			e.Reads = reads(ReadComplete, []string{"Alice", "Bob", "Carol", "Dave"}, parties...)
		})
	}
	check := func(t *testing.T, id string, exp *scenario.Expect, ev StepEvidence, outcome exitcode.Outcome, reason string) {
		t.Helper()
		res, err := Evaluate(Input{Steps: one(exp, ev)})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		got := res.Entries[0]
		if got.Outcome != outcome || got.Reason != reason {
			t.Errorf("%s: got %s %s, want %s %s", id, got.Outcome, got.Reason, outcome, reason)
		}
	}

	peek := mustDerive(t, iou, ifaceNode(derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"),
		Observers: L("Bob", "Dave"), Actors: L("Alice"), ChoiceObservers: L("Carol")}))
	check(t, "peek visible Carol", vis("Carol", "Iou:Iou"), seen(peek, "Alice", "Carol"), P, "")
	check(t, "peek not_visible Bob", notVis("Bob", "Iou:Iou"), absent(peek), P, "")
	check(t, "peek not_visible Dave", notVis("Dave", "Iou:Iou"), absent(peek), P, "")

	retire := mustDerive(t, iou, ifaceNode(derive.Node{ID: "e", Kind: derive.KindExercise, Consuming: true, Signatories: L("Alice"),
		Observers: L("Bob", "Dave"), Actors: L("Alice"), ChoiceObservers: L("Carol")}))
	check(t, "retire visible Bob", vis("Bob", "Iou:Iou"), seen(retire, "Alice", "Bob", "Carol", "Dave"), P, "")
	check(t, "retire visible Dave", vis("Dave", "Iou:Iou"), seen(retire, "Alice", "Bob", "Carol", "Dave"), P, "")

	delegate := mustDerive(t, iou, ifaceNode(derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"),
		Observers: L("Bob", "Dave"), Actors: L("Dave"), ChoiceObservers: L("Carol")}))
	check(t, "delegate visible Dave", vis("Dave", "Iou:Iou"), seen(delegate, "Alice", "Carol", "Dave"), P, "")
	check(t, "delegate not_visible Bob", notVis("Bob", "Iou:Iou"), absent(delegate), P, "")

	note := mustDerive(t, iou, ifaceNode(derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"),
		Observers: L("Bob", "Dave"), Actors: L("Alice"), ChoiceObservers: L("Carol"),
		Children: []derive.Node{{ID: "made", Kind: derive.KindCreate, Signatories: L("Alice"), Observers: L("Carol")}}}))
	check(t, "note visible Carol", vis("Carol", "Iou:Iou"), seen(note, "Alice", "Carol"), P, "")
	check(t, "note not_visible Bob", notVis("Bob", "Iou:Iou"), absent(note), P, "")
	check(t, "note not_visible Dave", notVis("Dave", "Iou:Iou"), absent(note), P, "")

	fetch := mustDerive(t, iou, derive.Node{ID: "gate", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
		Children: []derive.Node{{ID: "f", Kind: derive.KindFetch, Signatories: L("Alice"), Observers: L("Bob", "Dave"), Actors: L("Alice")}}})
	fetch.Templates["gate"] = Template{ID: pkgID + ":Gate:Gate"}
	check(t, "fetch not_visible Bob", notVis("Bob", "Iou:Iou"), absent(fetch), P, "")
	check(t, "fetch visible Alice", vis("Alice", "Iou:Iou"), seen(fetch, "Alice"), P, "")

	// Root interface authorizers are the acting parties.
	root := with(committed(peek), func(e *StepEvidence) {
		e.Roots = []RootAction{{Kind: derive.KindExercise, ActingParties: L("Alice"), Interface: true}}
	})
	res, err := Evaluate(Input{Steps: one(exactly("Alice"), root)})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Entries[0]; got.Outcome != P {
		t.Errorf("interface authorizers: got %s %s, want pass", got.Outcome, got.Reason)
	}
}
