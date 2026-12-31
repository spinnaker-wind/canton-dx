// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package derive

// by_key_test.go: a Fetch or Exercise node with ByKey is a contract-key
// lookup (C-07), like a lookupByKey node. Written before the implementation.

import (
	"slices"
	"testing"
)

func TestByKeyFetchAndExerciseAreC07(t *testing.T) {
	res, err := Derive(Tx{Roots: []Node{
		{ID: "e1", Kind: KindExercise, Signatories: []string{"Alice"}, Actors: []string{"Alice"}, ByKey: true,
			Children: []Node{{ID: "c1", Kind: KindCreate, Signatories: []string{"Alice"}}}},
		{ID: "e2", Kind: KindExercise, Signatories: []string{"Alice"}, Actors: []string{"Alice"}},
		{ID: "f1", Kind: KindFetch, Signatories: []string{"Alice"}, Actors: []string{"Bob"}, ByKey: true},
		{ID: "f2", Kind: KindFetch, Signatories: []string{"Alice"}, Actors: []string{"Bob"}},
		{ID: "k", Kind: KindLookupByKey, KeyMaintainers: []string{"Alice"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"e1": true, "e2": false, "f1": true, "f2": false, "k": true, "c1": false}
	for _, n := range res.Nodes {
		if got := slices.Contains(n.Unverified, CaseKeyLookup); got != want[n.ID] {
			t.Errorf("node %s: C-07 = %t, want %t (unverified %v)", n.ID, got, want[n.ID], n.Unverified)
		}
	}
}

func TestByKeyOnlyOnFetchAndExercise(t *testing.T) {
	for _, n := range []Node{
		{ID: "c", Kind: KindCreate, Signatories: []string{"Alice"}, ByKey: true},
		{ID: "k", Kind: KindLookupByKey, KeyMaintainers: []string{"Alice"}, ByKey: true},
		{ID: "r", Kind: KindRollback, ByKey: true, Children: []Node{{ID: "c", Kind: KindCreate, Signatories: []string{"Alice"}}}},
	} {
		if _, err := Derive(Tx{Roots: []Node{n}}); err == nil {
			t.Errorf("ByKey on %s was accepted", n.Kind)
		}
	}
}
