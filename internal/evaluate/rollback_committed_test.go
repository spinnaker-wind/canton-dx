// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

// Tests for rollback (C-08) verdicts on committed nodes only.
//
// A node inside a rollback is not a committed effect: the prepared tree
// marks it, and the mapping onto the committed LEDGER_EFFECTS events
// skips it. These tests pin the verdicts that follow from that, and the
// guards that must stay inconclusive.
//
// Fixture rolledBack: Alice's exercise of Iou:Iou holds a non-effectful
// rollback around a lookup by key of Iou:Iou whose maintainers are Alice
// and Bob (see evaluate_oracle_test.go). committed reads every party
// completely; Alice and Bob saw an Iou event, Charlie did not.

func checkRollbackRow(t *testing.T, r oracleRow) {
	t.Helper()
	for _, bad := range checkRow(t, r, fullGuards) {
		t.Errorf("%s: %s", r.id, bad)
	}
}

func TestRollbackVisiblePassesOnObservedPresence(t *testing.T) {
	// Bob read an Iou event. Presence is direct observation, so the
	// rollback does not make the assertion inconclusive.
	checkRollbackRow(t, oracleRow{id: "RB01", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(rolledBack(t)))}
	}, outcome: P})
}

func TestRollbackVisibleFailsWhenAbsentAndNoCommittedWitness(t *testing.T) {
	// Bob read completely and saw no Iou; he witnesses the Iou only
	// through the rolled-back lookup, so no committed node makes him a
	// witness.
	checkRollbackRow(t, oracleRow{id: "RB02", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), with(committed(rolledBack(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") }))}
	}, outcome: F, reason: ReasonObservedAbsent})
}

func TestRollbackNotVisiblePassesWhenAbsent(t *testing.T) {
	checkRollbackRow(t, oracleRow{id: "RB03", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(rolledBack(t)))}
	}, outcome: P})
}

func TestRollbackNotVisibleStillFailsOnObservedPresence(t *testing.T) {
	// If a party did read an event of the template, that is a leak
	// whatever the rollback: the verdict is fail, never pass.
	checkRollbackRow(t, oracleRow{id: "RB04", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(rolledBack(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice", "Bob", "Charlie") }))}
	}, outcome: F, reason: ReasonObservedPresent})
}

func TestRollbackAbsenceKeepsReadGuards(t *testing.T) {
	checkRollbackRow(t, oracleRow{id: "RB05", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(rolledBack(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: ReadTimeout} }))}
	}, outcome: I, reason: "INCOMPLETE-READ:TIMEOUT"})
	checkRollbackRow(t, oracleRow{id: "RB06", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(rolledBack(t)), func(e *StepEvidence) { e.CommitConfirmed = false }))}
	}, outcome: I, reason: ReasonUnconfirmedCommit})
	checkRollbackRow(t, oracleRow{id: "RB07", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(rolledBack(t)), func(e *StepEvidence) { delete(e.Reads, "Charlie") }))}
	}, outcome: I, reason: "INCOMPLETE-READ:NO_READ"})
}

func TestRollbackKeepsCommittedWitnessMismatch(t *testing.T) {
	// Alice acts on the committed outer exercise, so she is a witness of
	// a committed Iou node. If her complete read holds no Iou, the
	// sources disagree: DERIVED-MISMATCH, as without any rollback.
	checkRollbackRow(t, oracleRow{id: "RB08", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Alice", "Iou:Iou"), with(committed(rolledBack(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Bob") }))}
	}, outcome: I, reason: ReasonDerivedMismatch})
}

func TestRollbackDoesNotLiftInterfaceGate(t *testing.T) {
	// The committed outer exercise goes through an interface (C-06).
	// Leaving out the rolled-back lookup must not lift C-06.
	checkRollbackRow(t, oracleRow{id: "RB09", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(ifaceInRollback(t)))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-06"})
	checkRollbackRow(t, oracleRow{id: "RB10", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(ifaceInRollback(t)))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-06"})
}

func TestKeyLookupGateUnchanged(t *testing.T) {
	lookup := func(t testing.TB) *Derived {
		d := mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
			Children: []derive.Node{{ID: "k", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice")}}})
		d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
		return d
	}
	checkRollbackRow(t, oracleRow{id: "RB11", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(lookup(t)))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})
}

func TestRollbackMatrixCellDecided(t *testing.T) {
	cell, err := VisibilityCell(committed(rolledBack(t)), "Charlie", "Iou:Iou", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cell.State != MatrixNotVisible {
		t.Fatalf("matrix cell = %s (%s), want %s", cell.State, cell.Reason, MatrixNotVisible)
	}
}
