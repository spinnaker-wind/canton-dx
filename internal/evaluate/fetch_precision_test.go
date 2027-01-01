// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// An incomplete carried fetch whose only reason is a verified case affects
// only the parties it names. When its witness list was read and is
// bounded, a party that list does not name is not a witness of that
// fetch. A missing or empty witness list still leaves every party
// inconclusive. fetch_proof_local_test.go covers incomplete fetches whose
// witness list is not bounded.

import "testing"

func mixedFetches(t testing.TB, incomplete FetchWitness) *Derived {
	t.Helper()
	d := fetchOnly(t, false, "Alice")
	d.Fetches = append(d.Fetches, incomplete)
	return d
}

func TestIncompleteFetchAffectsOnlyItsNamedWitnesses(t *testing.T) {
	verified := []string{"C-05"}
	// One complete fetch of Iou:Iou, witnessed by its signatory Alice,
	// and one incomplete fetch of the same template whose witness list
	// was read and names only Dave.
	mixed := func(t testing.TB) *Derived {
		return mixedFetches(t, FetchWitness{Template: iou, Witnesses: L("Dave"), Incomplete: true, IncompleteCases: L("C-05")})
	}
	checkRollbackRow(t, oracleRow{id: "FP-MIX-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(mixed(t))), VerifiedCases: verified}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "FP-MIX-OBSERVER", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), nobodySaw(mixed(t))), VerifiedCases: verified}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "FP-MIX-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Dave", "Iou:Iou"), nobodySaw(mixed(t))), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
	checkRollbackRow(t, oracleRow{id: "FP-MIX-PROVEN", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Alice", "Iou:Iou"), nobodySaw(mixed(t))), VerifiedCases: verified}
	}, outcome: F, reason: ReasonModelProvenPresent})
	// never is an absence claim too.
	checkRollbackRow(t, oracleRow{id: "FP-MIX-NEVER-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(nil, nobodySaw(mixed(t))), Invariants: never("Charlie"), VerifiedCases: verified}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "FP-MIX-NEVER-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(nil, nobodySaw(mixed(t))), Invariants: never("Dave"), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})

	// The incomplete fetch is incomplete because its template cannot be
	// matched, while its witness list names only Dave.
	unknown := func(t testing.TB) *Derived {
		return mixedFetches(t, FetchWitness{Template: Template{ID: "not a template"}, Witnesses: L("Dave")})
	}
	checkRollbackRow(t, oracleRow{id: "FP-UNKNOWN-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(unknown(t))), VerifiedCases: verified}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "FP-UNKNOWN-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Dave", "Iou:Iou"), nobodySaw(unknown(t))), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})

	// An incomplete fetch with no witness list bounds nobody.
	empty := func(t testing.TB) *Derived {
		return mixedFetches(t, FetchWitness{Template: iou, Incomplete: true})
	}
	for _, party := range []string{"Charlie", "Bob", "Dave"} {
		checkRollbackRow(t, oracleRow{id: "FP-EMPTY-" + party, in: func(t testing.TB) Input {
			return Input{Steps: one(notVis(party, "Iou:Iou"), nobodySaw(empty(t))), VerifiedCases: verified}
		}, outcome: I, reason: ReasonDerivedMismatch})
	}
	// A proven witness still fails when an unbounded fetch is also present.
	checkRollbackRow(t, oracleRow{id: "FP-EMPTY-PROVEN", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Alice", "Iou:Iou"), nobodySaw(empty(t))), VerifiedCases: verified}
	}, outcome: F, reason: ReasonModelProvenPresent})

	// A party named by an incomplete fetch is not failed by it, even
	// when that party is the signatory.
	named := fetchOnly(t, true, "Alice")
	for i := range named.Fetches {
		named.Fetches[i].Incomplete = true
		named.Fetches[i].IncompleteCases = L("C-05")
	}
	checkRollbackRow(t, oracleRow{id: "FP-NAMED-INCOMPLETE", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Alice", "Iou:Iou"), nobodySaw(named)), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
	checkRollbackRow(t, oracleRow{id: "FP-NAMED-INCOMPLETE-OTHER", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(named)), VerifiedCases: verified}
	}, outcome: P})
}

func TestActingPartyAndAncestorBesideIncompleteFetch(t *testing.T) {
	verified := []string{"C-05"}
	// Charlie is the acting party and not a signatory. Dave is named by
	// an incomplete fetch of the same template. Charlie stays proven.
	actor := fetchOnly(t, false, "Charlie")
	actor.Fetches = append(actor.Fetches, FetchWitness{Template: iou, Witnesses: L("Dave"), Incomplete: true, IncompleteCases: L("C-05")})
	checkRollbackRow(t, oracleRow{id: "FP-ACTOR", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(actor)), VerifiedCases: verified}
	}, outcome: F, reason: ReasonModelProvenPresent})
	checkRollbackRow(t, oracleRow{id: "FP-ACTOR-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Dave", "Iou:Iou"), nobodySaw(actor)), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
	checkRollbackRow(t, oracleRow{id: "FP-ACTOR-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), nobodySaw(actor)), VerifiedCases: verified}
	}, outcome: P})

	// Bob witnesses the fetch only through an ancestor.
	anc := ancestorFetch(t, false)
	anc.Fetches = append(anc.Fetches, FetchWitness{Template: iou, Witnesses: L("Dave"), Incomplete: true, IncompleteCases: L("C-05")})
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), nobodySaw(anc)), VerifiedCases: verified}
	}, outcome: F, reason: ReasonModelProvenPresent})
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR-C05", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), nobodySaw(anc))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-05"})
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Dave", "Iou:Iou"), nobodySaw(anc)), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), nobodySaw(anc)), VerifiedCases: verified}
	}, outcome: P})

	// An ancestor-only witness named by an incomplete fetch is not failed.
	ancInc := ancestorFetch(t, true)
	for i := range ancInc.Fetches {
		ancInc.Fetches[i].Incomplete = true
	}
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR-INCOMPLETE", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), nobodySaw(ancInc)), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
}
