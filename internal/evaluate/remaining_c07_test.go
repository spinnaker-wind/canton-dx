// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

// TestRemainingC07Oracle pins the committed contract-key shapes that stay
// inconclusive. According to the Canton 3.7.4 source, a conforming
// participant does not produce them:
//   - Node.scala:315 defines QueryByKey informees as the key maintainers,
//     while SBuiltinFun.scala:2461-2470 rejects a lookup limit below one in
//     the Canton query builtin and ContractStateMachine.scala:584-587 rejects
//     an empty non-exhaustive QueryByKey. In SDK 3.7.4 the library function
//     lookupNByKey (daml-stdlib 3.7.3, DA.Internal.Template.Functions.daml
//     lines 231-239) returns [] for n = 0 without querying or recording a
//     node. That result reveals nothing about the queried template.
//   - AuthorizationChecker.scala:82-93 rejects created contracts whose key
//     maintainers are not signatories, and TransactionCoder.scala:223
//     requires the same when the internal coder encodes a fetch.
//   - SBuiltinFun.scala:1550-1557 and SBuiltinFun.scala:2522-2529 reject
//     empty maintainers on create and on fetch or lookup by key.
//
// The decoder still passes these hand-built shapes through, so the evaluator
// must report them as inconclusive unless the reader observed the template.
func TestRemainingC07Oracle(t *testing.T) {
	keyed := func(kind derive.Kind, byKey bool, maintainers ...string) derive.Node {
		return derive.Node{
			ID: "k", Kind: kind, Signatories: L("Alice"), Actors: L("Alice"),
			KeyMaintainers: maintainers, ByKey: byKey,
		}
	}
	rows := []struct {
		id   string
		node derive.Node
	}{
		{"C07-REM-QBK-NONEXH-EMPTY", derive.Node{ID: "k", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice")}},
		{"C07-REM-FETCH-NO-KEY", keyed(derive.KindFetch, true)},
		{"C07-REM-FETCH-BAD-MAINT", keyed(derive.KindFetch, true, "Bob")},
		{"C07-REM-FETCH-MIXED-MAINT", keyed(derive.KindFetch, true, "Alice", "Bob")},
		{"C07-REM-FETCH-ID-BAD-MAINT", keyed(derive.KindFetch, false, "Bob")},
		{"C07-REM-EX-NO-KEY", keyed(derive.KindExercise, true)},
		{"C07-REM-EX-BAD-MAINT", keyed(derive.KindExercise, true, "Bob")},
		{"C07-REM-EX-MIXED-MAINT", keyed(derive.KindExercise, true, "Alice", "Bob")},
		{"C07-REM-EX-ID-BAD-MAINT", keyed(derive.KindExercise, false, "Bob")},
	}
	for _, row := range rows {
		t.Run(row.id, func(t *testing.T) {
			// derived places the node under an exercise of another template,
			// performed by Alice, so the parent does not decide Iou:Iou.
			derived := func(t testing.TB) *Derived {
				d := mustDerive(t, iou, derive.Node{
					ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
					Children: []derive.Node{row.node},
				})
				d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
				return d
			}
			checkRollbackRow(t, oracleRow{id: row.id, in: func(t testing.TB) Input {
				ev := with(committed(derived(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc) })
				return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
			}, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-07"})
			// An observed event is still a failure, reported before C-07.
			checkRollbackRow(t, oracleRow{id: row.id + "-OBSERVED", in: func(t testing.TB) Input {
				ev := with(committed(derived(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Charlie") })
				return Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)}
			}, outcome: F, reason: ReasonObservedPresent})
		})
	}
}
