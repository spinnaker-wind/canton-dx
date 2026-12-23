// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

import (
	"slices"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

// UnverifiedCase is one of the semantics that SPEC section 5, rule 6
// makes inconclusive until the corpus case of the same id passes on the
// pinned SDK. The catalog below is the single list that the docs, the
// report footer and the tests read, so no place can forget a case.
type UnverifiedCase struct {
	// ID is the corpus case id: "C-05" to "C-08". An assertion on an
	// affected node is inconclusive with reason "UNVERIFIED-SEMANTICS:"
	// plus this id.
	ID string
	// Subject says which nodes are affected, in one sentence.
	Subject string
	// Verifiable is true when the case may be marked verified through
	// Input.VerifiedCases once its corpus case passes. Only C-05 is: SPEC
	// section 15 defers C-06 to C-08 to product v0.2, so they stay
	// inconclusive in v0.1.0 and the docs list them.
	Verifiable bool
}

// UnverifiedCases returns the rule 6 catalog in id order. The result is
// a fresh slice the caller may change.
func UnverifiedCases() []UnverifiedCase {
	return slices.Clone(unverifiedCatalog)
}

// unverifiedCatalog is the rule 6 list. The ids of C-06 to C-08 are the
// constants of internal/derive, so the engine's flags and this list can
// never drift apart; C-05 is caseDivulgence.
var unverifiedCatalog = []UnverifiedCase{
	{ID: caseDivulgence, Subject: "a node that a party witnesses only through an ancestor (divulgence)", Verifiable: true},
	{ID: derive.CaseInterface, Subject: "an interface exercise and its subtree"},
	{ID: derive.CaseKeyLookup, Subject: "a contract key lookup"},
	{ID: derive.CaseRollback, Subject: "a rollback node and everything inside it"},
}
