// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// A carried fetch whose package name is missing cannot be matched to a
// package-qualified assertion, so its proof is incomplete. Its witness
// list is still complete, and a party that list does not name is not a
// witness of that fetch. A missing or empty witness list still leaves
// every party inconclusive. fetch_proof_local_test.go covers incomplete
// fetches whose witness list is not bounded.

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// iouNoPackage is the Iou template as the production bridge carries it
// when the prepared node has no package name. A claim on iouQualified
// then cannot tell whether this fetch is of the asserted package.
var iouNoPackage = Template{ID: iou.ID}

// iouQualified is the package-qualified reference to the Iou template.
const iouQualified = "#iou:Iou:Iou"

// neverQualified is the never invariant on the package-qualified Iou template.
func neverQualified(party string) []scenario.Invariant {
	inv := never(party)
	inv[0].Never.Sees = iouQualified
	return inv
}

func mixedFetches(t testing.TB, incomplete FetchWitness) *Derived {
	t.Helper()
	d := fetchOnly(t, false, "Alice")
	d.Fetches = append(d.Fetches, incomplete)
	return d
}

func TestIncompleteFetchAffectsOnlyItsNamedWitnesses(t *testing.T) {
	verified := []string{"C-05"}
	// One complete fetch of Iou:Iou, witnessed by its signatory Alice,
	// and one fetch of Iou:Iou witnessed only by Dave. The second fetch
	// has no package name, so it cannot be matched to the package-qualified
	// claim. Dave signs and fetches that contract in a separate exercise, so Dave is its only witness.
	mixed := func(t testing.TB) *Derived {
		return mixedFetches(t, daveNoPackage(t))
	}
	checkRollbackRow(t, oracleRow{id: "FP-MIX-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", iouQualified), nobodySaw(mixed(t))), VerifiedCases: verified}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "FP-MIX-OBSERVER", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", iouQualified), nobodySaw(mixed(t))), VerifiedCases: verified}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "FP-MIX-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Dave", iouQualified), nobodySaw(mixed(t))), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
	checkRollbackRow(t, oracleRow{id: "FP-MIX-PROVEN", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Alice", iouQualified), nobodySaw(mixed(t))), VerifiedCases: verified}
	}, outcome: F, reason: ReasonModelProvenPresent})
	// never is an absence claim too.
	checkRollbackRow(t, oracleRow{id: "FP-MIX-NEVER-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(nil, nobodySaw(mixed(t))), Invariants: neverQualified("Charlie"), VerifiedCases: verified}
	}, outcome: P})
	checkRollbackRow(t, oracleRow{id: "FP-MIX-NEVER-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(nil, nobodySaw(mixed(t))), Invariants: neverQualified("Dave"), VerifiedCases: verified}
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

	// A party named by an unproven fetch is not failed by it, even when
	// that party is the signatory. The fetched template has no package
	// name, so a package-qualified claim cannot be matched to it. Alice
	// remains the only witness.
	named := fetchOnly(t, true, "Alice")
	for i := range named.Fetches {
		named.Fetches[i].Template.PackageName = ""
	}
	checkRollbackRow(t, oracleRow{id: "FP-NAMED-INCOMPLETE", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Alice", iouQualified), nobodySaw(named)), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
	checkRollbackRow(t, oracleRow{id: "FP-NAMED-INCOMPLETE-OTHER", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", iouQualified), nobodySaw(named)), VerifiedCases: verified}
	}, outcome: P})
}

func TestActingPartyAndAncestorBesideIncompleteFetch(t *testing.T) {
	verified := []string{"C-05"}
	// Charlie is the acting party and not a signatory. Charlie stays proven.
	// Dave is named by another fetch of Iou:Iou that has no package name,
	// so that fetch cannot be matched to the package-qualified claim.
	// Dave signs and fetches that contract in a separate exercise, so Dave is its only witness.
	actor := fetchOnly(t, false, "Charlie")
	actor.Fetches = append(actor.Fetches, daveNoPackage(t))
	checkRollbackRow(t, oracleRow{id: "FP-ACTOR", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", iouQualified), nobodySaw(actor)), VerifiedCases: verified}
	}, outcome: F, reason: ReasonModelProvenPresent})
	checkRollbackRow(t, oracleRow{id: "FP-ACTOR-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Dave", iouQualified), nobodySaw(actor)), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
	checkRollbackRow(t, oracleRow{id: "FP-ACTOR-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", iouQualified), nobodySaw(actor)), VerifiedCases: verified}
	}, outcome: P})

	// Bob witnesses the fetch only through an ancestor.
	// Dave is named by another fetch of Iou:Iou that has no package name,
	// so that fetch cannot be matched to the package-qualified claim.
	// Dave signs and fetches that contract in a separate exercise, so Dave is its only witness.
	anc := ancestorFetch(t, false)
	anc.Fetches = append(anc.Fetches, daveNoPackage(t))
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", iouQualified), nobodySaw(anc)), VerifiedCases: verified}
	}, outcome: F, reason: ReasonModelProvenPresent})
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR-C05", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", iouQualified), nobodySaw(anc))}
	}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-05"})
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR-AFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Dave", iouQualified), nobodySaw(anc)), VerifiedCases: verified}
	}, outcome: I, reason: ReasonDerivedMismatch})
	checkRollbackRow(t, oracleRow{id: "FP-ANCESTOR-UNAFFECTED", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", iouQualified), nobodySaw(anc)), VerifiedCases: verified}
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

// daveNoPackage derives a separate root exercise in which Dave fetches
// an Iou that Dave signs. The prepared fetch has no package name, so its
// template cannot be matched to a package-qualified claim. Its witnesses
// are derived and are Dave only.
func daveNoPackage(t testing.TB) FetchWitness {
	t.Helper()
	rep := mustDerive(t, iouNoPackage, derive.Node{ID: "de", Kind: derive.KindExercise, Signatories: L("Dave"), Actors: L("Dave"),
		Children: []derive.Node{{ID: "df", Kind: derive.KindFetch, Signatories: L("Dave"), Actors: L("Dave")}}})
	for _, n := range rep.Result.Nodes {
		if n.Kind == derive.KindFetch {
			if len(n.Unverified) != 0 {
				t.Fatalf("Dave's fetch has unverified cases: %v", n.Unverified)
			}
			return FetchWitness{Template: rep.Templates[n.ID], Witnesses: n.Witnesses, ViaAncestor: n.ViaAncestor}
		}
	}
	t.Fatal("no derived fetch by Dave")
	return FetchWitness{}
}
