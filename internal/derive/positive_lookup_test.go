// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package derive

import (
	"slices"
	"testing"
)

// TestPositiveLookupsAreDecided checks the lookup shapes exercised live:
// an exhaustive positive QueryByKey and a non-exhaustive positive
// QueryByKey. Both use the key maintainers as informees and are not C-07.
// A non-exhaustive lookup with an empty result stays C-07.
func TestPositiveLookupsAreDecided(t *testing.T) {
	res, err := Derive(Tx{Roots: []Node{
		{ID: "pos_exh", Kind: KindLookupByKey, KeyMaintainers: []string{"Alice"}, LookupExhaustive: true, LookupFound: true},
		{ID: "pos_nonexh", Kind: KindLookupByKey, KeyMaintainers: []string{"Alice"}, LookupExhaustive: false, LookupFound: true},
		{ID: "neg_nonexh", Kind: KindLookupByKey, KeyMaintainers: []string{"Alice"}, LookupExhaustive: false, LookupFound: false},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"pos_exh": false, "pos_nonexh": false, "neg_nonexh": true}
	for _, n := range res.Nodes {
		if got := slices.Contains(n.Unverified, CaseKeyLookup); got != want[n.ID] {
			t.Errorf("%s: C-07 = %t, want %t (unverified %v)", n.ID, got, want[n.ID], n.Unverified)
		}
		if n.ID != "neg_nonexh" && !slices.Equal(n.Informees, []string{"Alice"}) {
			t.Errorf("%s informees = %v, want [Alice]", n.ID, n.Informees)
		}
	}
}
