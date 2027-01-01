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

func TestC07DecidedConformanceFixtures(t *testing.T) {
	// Decided exerciseByKey: KeyMaintainers ⊆ Signatories, non-consuming, Bob is contract observer only.
	exDecided := func(t testing.TB) *Derived {
		return mustDerive(t, iou, derive.Node{
			ID: "e", Kind: derive.KindExercise,
			Signatories: L("Alice"), Observers: L("Bob"), Actors: L("Alice"),
			KeyMaintainers: L("Alice"), ByKey: true, Consuming: false,
		})
	}
	// Visible pass for maintainer/signatory Alice.
	checkRollbackRow(t, oracleRow{id: "C07-EX-VIS", in: func(t testing.TB) Input {
		ev := with(committed(exDecided(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") })
		return Input{Steps: one(vis("Alice", "Iou:Iou"), ev)}
	}, outcome: P})
	// Not-visible pass for non-witness Charlie and observer Bob (non-consuming).
	checkRollbackRow(t, oracleRow{id: "C07-EX-NV-CHARLIE", in: func(t testing.TB) Input {
		ev := with(committed(exDecided(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "C07-EX-NV-BOB", in: func(t testing.TB) Input {
		ev := with(committed(exDecided(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") })
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), ev)}
	}, outcome: P})
	// Planted twin: Charlie observes Iou -> FAIL OBSERVED-PRESENT.
	checkRollbackRow(t, oracleRow{id: "C07-EX-TWIN", in: func(t testing.TB) Input {
		ev := with(committed(exDecided(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice", "Charlie") })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: F, reason: ReasonObservedPresent})

	// Decided fetchByKey: KeyMaintainers ⊆ Signatories.
	fetchDecided := func(t testing.TB) *Derived {
		d := mustDerive(t, iou, derive.Node{
			ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
			Children: []derive.Node{{
				ID: "f", Kind: derive.KindFetch, Signatories: L("Alice"), Observers: L("Bob"), Actors: L("Alice"),
				KeyMaintainers: L("Alice"), ByKey: true,
			}},
		})
		d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
		return d
	}
	checkRollbackRow(t, oracleRow{id: "C07-FETCH-NV-CHARLIE", in: func(t testing.TB) Input {
		ev := with(committed(fetchDecided(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc) })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "C07-FETCH-TWIN", in: func(t testing.TB) Input {
		ev := with(committed(fetchDecided(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Charlie") })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: F, reason: ReasonObservedPresent})

	// Decided exhaustive negative QueryByKey (NoSuchKey): maintainers only.
	qbkNeg := func(t testing.TB) *Derived {
		d := mustDerive(t, iou, derive.Node{
			ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
			Children: []derive.Node{{
				ID: "k", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice"),
				LookupExhaustive: true, LookupFound: false,
			}},
		})
		d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
		return d
	}
	// Non-maintainer Charlie -> not_visible PASS.
	checkRollbackRow(t, oracleRow{id: "C07-QBK-NEG-NV", in: func(t testing.TB) Input {
		ev := with(committed(qbkNeg(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc) })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: P})
	// Planted twin: Charlie observes Iou -> FAIL OBSERVED-PRESENT.
	checkRollbackRow(t, oracleRow{id: "C07-QBK-NEG-TWIN", in: func(t testing.TB) Input {
		ev := with(committed(qbkNeg(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Charlie") })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: F, reason: ReasonObservedPresent})
	// Maintainer Alice -> not_visible must NOT pass (derived witness vs absent read -> DERIVED-MISMATCH).
	checkRollbackRow(t, oracleRow{id: "C07-QBK-NEG-MAINT-NV", in: func(t testing.TB) Input {
		ev := with(committed(qbkNeg(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc) })
		return Input{Steps: one(notVis("Alice", "Iou:Iou"), ev)}
	}, outcome: I, reason: ReasonDerivedMismatch})

	// Still-inconclusive cases (UNVERIFIED-SEMANTICS:C-07):
	// 1. Positive QueryByKey.
	qbkPos := func(t testing.TB) *Derived {
		d := mustDerive(t, iou, derive.Node{
			ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
			Children: []derive.Node{{
				ID: "k", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice"),
				LookupExhaustive: true, LookupFound: true,
			}},
		})
		d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
		return d
	}
	checkRollbackRow(t, oracleRow{id: "C07-QBK-POS-INC", in: func(t testing.TB) Input {
		ev := with(committed(qbkPos(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc) })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})
	// Positive QueryByKey planted twin still fails OBSERVED-PRESENT.
	checkRollbackRow(t, oracleRow{id: "C07-QBK-POS-TWIN", in: func(t testing.TB) Input {
		ev := with(committed(qbkPos(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Charlie") })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: F, reason: ReasonObservedPresent})

	// 2. Non-exhaustive QueryByKey.
	qbkNonExh := func(t testing.TB) *Derived {
		d := mustDerive(t, iou, derive.Node{
			ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
			Children: []derive.Node{{
				ID: "k", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice"),
				LookupExhaustive: false, LookupFound: false,
			}},
		})
		d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
		return d
	}
	checkRollbackRow(t, oracleRow{id: "C07-QBK-NONEXH-INC", in: func(t testing.TB) Input {
		ev := with(committed(qbkNonExh(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc) })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})

	// 3. Keyed Exercise with by_key unset and maintainer outside signatories (#38 low).
	exBadMaint := func(t testing.TB) *Derived {
		return mustDerive(t, iou, derive.Node{
			ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
			KeyMaintainers: L("Bob"), ByKey: false,
		})
	}
	checkRollbackRow(t, oracleRow{id: "C07-UNSET-BAD-MAINT", in: func(t testing.TB) Input {
		ev := with(committed(exBadMaint(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") })
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})
}
