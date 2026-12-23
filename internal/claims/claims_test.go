// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package claims

import "testing"

// specScope is an independent copy of the exact claims-scope wording
// from the cdx specification. It is kept apart from Scope so that an
// edit to Scope fails TestScopeMatchesSpec instead of passing silently.
const specScope = "Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit."

func TestScopeMatchesSpec(t *testing.T) {
	if Scope == "" {
		t.Fatal("Scope is empty")
	}
	if Scope != specScope {
		t.Errorf("Scope does not match spec §5 text\n got: %q\nwant: %q", Scope, specScope)
	}
}

func TestScopeNonEmpty(t *testing.T) {
	if Scope == "" {
		t.Fatal("Scope is empty")
	}
}
