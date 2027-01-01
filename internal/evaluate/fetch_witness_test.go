// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// Tests for the D-3 revisit: a committed Fetch node is dropped from the
// comparison tree, but it must never support an absence pass (not_visible,
// never, matrix cell) for a party that witnesses it. Fetch informees are
// the fetched contract's signatories and the fetch's acting parties
// (Canton Node.Fetch.informeesOfNode = signatories | actingParties).
// LEDGER_EFFECTS carries no fetch event, so such an absence claim stays
// fails MODEL-PROVEN-PRESENT when the tree proves the witness, and stays inconclusive DERIVED-MISMATCH when the proof is incomplete.

import (
	"slices"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

// fetchOnly builds the evaluator input of a step in which Alice exercises
// Gate:Gate and the choice fetches Iou:Iou. The fetch's signatory is
// Alice and its acting party is actor. Bob is a contract observer of the
// Iou only, so Bob is not a fetch informee. The comparison tree, as
// fromprepared builds it, has no fetch node.
func fetchOnly(t testing.TB, byKey bool, actor string) *Derived {
	t.Helper()
	fetch := derive.Node{ID: "f", Kind: derive.KindFetch, Signatories: L("Alice"), Observers: L("Bob"), Actors: L(actor), ByKey: byKey}
	if byKey {
		fetch.KeyMaintainers = L("Alice")
	}
	rep := mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
		Children: []derive.Node{fetch}})
	cmp := mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice")})
	cmp.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
	for _, n := range rep.Result.Nodes {
		if n.Kind == derive.KindFetch {
			cmp.Fetches = append(cmp.Fetches, FetchWitness{Template: iou, Witnesses: n.Witnesses})
		}
	}
	return cmp
}

// nobodySaw is a confirmed commit in which no party read an Iou event.
func nobodySaw(d *Derived) StepEvidence {
	return with(committed(d), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc) })
}

func TestFetchNeverSupportsAbsencePassForItsWitnesses(t *testing.T) {
	for _, byKey := range []bool{false, true} {
		name := "by id"
		if byKey {
			name = "by key"
		}
		t.Run(name, func(t *testing.T) {
			// Signatory Alice witnesses the fetch: not_visible fails MODEL-PROVEN-PRESENT.
			checkRollbackRow(t, oracleRow{id: "FW-SIG", in: func(t testing.TB) Input {
				return Input{Steps: one(notVis("Alice", "Iou:Iou"), nobodySaw(fetchOnly(t, byKey, "Alice")))}
			}, outcome: F, reason: ReasonModelProvenPresent})
			// Acting party Charlie (not a stakeholder) witnesses the fetch.
			checkRollbackRow(t, oracleRow{id: "FW-ACTOR", in: func(t testing.TB) Input {
				return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(fetchOnly(t, byKey, "Charlie")))}
			}, outcome: F, reason: ReasonModelProvenPresent})
			// never invariant of the signatory is an absence claim too.
			checkRollbackRow(t, oracleRow{id: "FW-NEVER", in: func(t testing.TB) Input {
				return Input{Steps: one(nil, nobodySaw(fetchOnly(t, byKey, "Alice"))), Invariants: never("Alice")}
			}, outcome: F, reason: ReasonModelProvenPresent})
			// Contract observer Bob is not a fetch informee: unaffected.
			checkRollbackRow(t, oracleRow{id: "FW-OBS", in: func(t testing.TB) Input {
				return Input{Steps: one(notVis("Bob", "Iou:Iou"), nobodySaw(fetchOnly(t, byKey, "Alice")))}
			}, outcome: P})
			// Non-stakeholder Charlie, when not the actor: unaffected.
			checkRollbackRow(t, oracleRow{id: "FW-NONSTK", in: func(t testing.TB) Input {
				return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(fetchOnly(t, byKey, "Alice")))}
			}, outcome: P})
			// Observed presence still fails OBSERVED-PRESENT for a witness.
			checkRollbackRow(t, oracleRow{id: "FW-PRESENT", in: func(t testing.TB) Input {
				ev := with(committed(fetchOnly(t, byKey, "Alice")), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") })
				return Input{Steps: one(notVis("Alice", "Iou:Iou"), ev)}
			}, outcome: F, reason: ReasonObservedPresent})
			// visible assertions are unchanged by the carried fetch.
			checkRollbackRow(t, oracleRow{id: "FW-VISIBLE", in: func(t testing.TB) Input {
				return Input{Steps: one(vis("Alice", "Iou:Iou"), nobodySaw(fetchOnly(t, byKey, "Alice")))}
			}, outcome: F, reason: ReasonObservedAbsent})
		})
	}
}

func TestFetchWitnessOnAnotherTemplateDoesNotBlock(t *testing.T) {
	d := fetchOnly(t, false, "Alice")
	checkRollbackRow(t, oracleRow{id: "FW-OTHER", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Alice", "Gate:Gate"), nobodySaw(d))}
	}, outcome: I, reason: ReasonDerivedMismatch}) // Alice witnesses the Gate exercise itself.
	checkRollbackRow(t, oracleRow{id: "FW-OTHER-CHARLIE", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Gate:Gate"), nobodySaw(d))}
	}, outcome: P})
}

func TestMatrixCellNeverShowsNotVisibleForFetchWitness(t *testing.T) {
	cell, err := VisibilityCell(nobodySaw(fetchOnly(t, true, "Alice")), "Alice", "Iou:Iou", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cell.State != MatrixInconclusive || cell.Reason != ReasonModelProvenPresent {
		t.Errorf("Alice cell = %+v, want inconclusive MODEL-PROVEN-PRESENT", cell)
	}
	cell, err = VisibilityCell(nobodySaw(fetchOnly(t, true, "Alice")), "Charlie", "Iou:Iou", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cell.State != MatrixNotVisible {
		t.Errorf("Charlie cell = %+v, want not visible", cell)
	}
}

// ancestorFetch builds a step in which Bob exercises Gate:Gate and the
// choice fetches an Iou signed and fetched by Alice. Bob is not a
// signatory or acting party of the fetch. He witnesses it only because
// he witnesses the ancestor exercise.
func ancestorFetch(t testing.TB, byKey bool) *Derived {
	t.Helper()
	fetch := derive.Node{ID: "f", Kind: derive.KindFetch, Signatories: L("Alice"), Observers: L("Carol"), Actors: L("Alice"), ByKey: byKey}
	if byKey {
		fetch.KeyMaintainers = L("Alice")
	}
	rep := mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Bob"), Actors: L("Bob"),
		Children: []derive.Node{fetch}})
	cmp := mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Bob"), Actors: L("Bob")})
	cmp.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
	for _, n := range rep.Result.Nodes {
		if n.Kind == derive.KindFetch {
			if !slices.Contains(n.ViaAncestor, "Bob") {
				t.Fatalf("Bob is not an ancestor-only witness of the fetch: witnesses=%v via=%v informees=%v", n.Witnesses, n.ViaAncestor, n.Informees)
			}
			if slices.Contains(n.Informees, "Bob") {
				t.Fatalf("Bob is an informee of the fetch, want ancestor-only: %v", n.Informees)
			}
			cmp.Fetches = append(cmp.Fetches, FetchWitness{Template: iou, Witnesses: n.Witnesses, ViaAncestor: n.ViaAncestor})
		}
	}
	return cmp
}

func TestAncestorOnlyFetchWitnessFailsAbsenceClaim(t *testing.T) {
	for _, byKey := range []bool{false, true} {
		name := "by id"
		if byKey {
			name = "by key"
		}
		t.Run(name, func(t *testing.T) {
			d := ancestorFetch(t, byKey)
			// Production verifies divulgence (C-05), so the ancestor
			// witness is a proven tree witness and the claim fails.
			checkRollbackRow(t, oracleRow{id: "FW-ANCESTOR", in: func(t testing.TB) Input {
				return Input{Steps: one(notVis("Bob", "Iou:Iou"), nobodySaw(d)), VerifiedCases: []string{"C-05"}}
			}, outcome: F, reason: ReasonModelProvenPresent})
			// Without verified C-05, ancestor witness semantics stay
			// inconclusive UNVERIFIED-SEMANTICS:C-05.
			checkRollbackRow(t, oracleRow{id: "FW-ANCESTOR-C05", in: func(t testing.TB) Input {
				return Input{Steps: one(notVis("Bob", "Iou:Iou"), nobodySaw(d))}
			}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-05"})
			// A non-stakeholder who is not an ancestor witness still passes.
			checkRollbackRow(t, oracleRow{id: "FW-ANCESTOR-OTHER", in: func(t testing.TB) Input {
				return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(d)), VerifiedCases: []string{"C-05"}}
			}, outcome: P})
		})
	}
}

func TestIncompleteFetchWitnessStaysInconclusive(t *testing.T) {
	d := fetchOnly(t, true, "Alice")
	for i := range d.Fetches {
		d.Fetches[i].Incomplete = true
	}
	checkRollbackRow(t, oracleRow{id: "FW-INCOMPLETE", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Alice", "Iou:Iou"), nobodySaw(d)), VerifiedCases: []string{"C-05"}}
	}, outcome: I, reason: ReasonDerivedMismatch})
}
