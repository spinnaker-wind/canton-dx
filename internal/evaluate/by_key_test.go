// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// Tests for complete contract-key (C-07) flagging. A Fetch or Exercise node
// whose prepared by_key flag is set is a key lookup (fetchByKey,
// exerciseByKey), like a query_by_key node, and must keep the verdict
// inconclusive UNVERIFIED-SEMANTICS:C-07. Written before the implementation.
//
// Fixture byKeyFetch: Alice exercises Gate:Gate, and the choice fetches
// Iou:Iou by key with acting party Bob. byKeyExercise: Bob exercises
// Iou:Iou by key. Plain twins have by_key unset.

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

func byKeyFetch(t testing.TB, byKey bool) *Derived {
	d := mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
		Children: []derive.Node{{ID: "f", Kind: derive.KindFetch, Signatories: L("Alice"), Actors: L("Bob"), ByKey: byKey}}})
	d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
	return d
}

func byKeyExercise(t testing.TB, byKey bool) *Derived {
	return mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Bob"), ByKey: byKey})
}

func TestFetchByKeyIsInconclusiveC07(t *testing.T) {
	// Bob read an Iou event: visible would pass on presence, but the key
	// lookup keeps it inconclusive.
	checkRollbackRow(t, oracleRow{id: "BK01", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(byKeyFetch(t, true)))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})
	// Charlie read nothing completely: not_visible would pass.
	checkRollbackRow(t, oracleRow{id: "BK02", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(byKeyFetch(t, true)))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})
}

func TestExerciseByKeyIsInconclusiveC07(t *testing.T) {
	checkRollbackRow(t, oracleRow{id: "BK03", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(byKeyExercise(t, true)))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})
	checkRollbackRow(t, oracleRow{id: "BK04", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(byKeyExercise(t, true)))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})
}

func TestByKeyNotVisibleStillFailsOnObservedPresence(t *testing.T) {
	// A party that read an event it must not see fails, as for query_by_key.
	checkRollbackRow(t, oracleRow{id: "BK05", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(byKeyFetch(t, true)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice", "Bob", "Charlie") }))}
	}, outcome: F, reason: ReasonObservedPresent})
}

func TestPlainFetchAndExerciseUnchanged(t *testing.T) {
	checkRollbackRow(t, oracleRow{id: "BK06", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(byKeyFetch(t, false)))}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "BK07", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(byKeyExercise(t, false)))}
	}, outcome: P})
}

func TestRolledBackByKeyKeepsCommittedOnlyBehavior(t *testing.T) {
	// A fetch by key inside a rollback is not a committed effect, so it
	// adds no C-07, exactly as a rolled-back query_by_key does not.
	rb := func(t testing.TB) *Derived {
		return mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
			Children: []derive.Node{{ID: "rb", Kind: derive.KindRollback, Children: []derive.Node{
				{ID: "f", Kind: derive.KindFetch, Signatories: L("Alice"), Actors: L("Bob"), ByKey: true}}}}})
	}
	checkRollbackRow(t, oracleRow{id: "BK08", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(rb(t)))}
	}, outcome: P})
}
