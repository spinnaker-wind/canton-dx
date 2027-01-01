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

func TestByKeyDecidedWhenMaintainersSubsetOfSignatories(t *testing.T) {
	res, err := Derive(Tx{Roots: []Node{
		// Decided exerciseByKey: KeyMaintainers ⊆ Signatories -> no C-07.
		{ID: "e_ok", Kind: KindExercise, Signatories: []string{"Alice"}, Actors: []string{"Alice"},
			KeyMaintainers: []string{"Alice"}, ByKey: true},
		// Decided fetchByKey: KeyMaintainers ⊆ Signatories -> no C-07.
		{ID: "f_ok", Kind: KindFetch, Signatories: []string{"Alice"}, Actors: []string{"Bob"},
			KeyMaintainers: []string{"Alice"}, ByKey: true},
		// Plain by-id fetch of a keyed contract: KeyMaintainers ⊆ Signatories, ByKey false -> no C-07.
		{ID: "f_byid_keyed", Kind: KindFetch, Signatories: []string{"Alice"}, Actors: []string{"Bob"},
			KeyMaintainers: []string{"Alice"}, ByKey: false},
		// Fail closed: ByKey true with maintainer not in Signatories -> C-07.
		{ID: "e_bad_maint", Kind: KindExercise, Signatories: []string{"Alice"}, Actors: []string{"Alice"},
			KeyMaintainers: []string{"Mallory"}, ByKey: true},
		// Fail closed (#38 low): ByKey false but maintainer not in Signatories -> C-07.
		{ID: "f_unset_bad_maint", Kind: KindFetch, Signatories: []string{"Alice"}, Actors: []string{"Alice"},
			KeyMaintainers: []string{"Mallory"}, ByKey: false},
		// Decided exhaustive negative lookupByKey -> no C-07, informees = KeyMaintainers.
		{ID: "k_neg_exh", Kind: KindLookupByKey, KeyMaintainers: []string{"Alice"},
			LookupExhaustive: true, LookupFound: false},
		// Exhaustive positive lookupByKey -> decided, informees = KeyMaintainers.
		{ID: "k_pos_exh", Kind: KindLookupByKey, KeyMaintainers: []string{"Alice"},
			LookupExhaustive: true, LookupFound: true},
		// Non-exhaustive negative lookupByKey -> stays C-07.
		{ID: "k_neg_nonexh", Kind: KindLookupByKey, KeyMaintainers: []string{"Alice"},
			LookupExhaustive: false, LookupFound: false},
	}})
	if err != nil {
		t.Fatal(err)
	}
	wantC07 := map[string]bool{
		"e_ok":              false,
		"f_ok":              false,
		"f_byid_keyed":      false,
		"e_bad_maint":       true,
		"f_unset_bad_maint": true,
		"k_neg_exh":         false,
		"k_pos_exh":         false,
		"k_neg_nonexh":      true,
	}
	for _, n := range res.Nodes {
		if got := slices.Contains(n.Unverified, CaseKeyLookup); got != wantC07[n.ID] {
			t.Errorf("node %s: C-07 = %t, want %t (unverified %v)", n.ID, got, wantC07[n.ID], n.Unverified)
		}
		if n.ID == "k_neg_exh" && !slices.Equal(n.Informees, []string{"Alice"}) {
			t.Errorf("k_neg_exh informees = %v, want [Alice]", n.Informees)
		}
	}
}

func TestLookupFlagsOnlyOnLookupByKey(t *testing.T) {
	for _, n := range []Node{
		{ID: "c", Kind: KindCreate, Signatories: []string{"Alice"}, LookupExhaustive: true},
		{ID: "f", Kind: KindFetch, Signatories: []string{"Alice"}, Actors: []string{"Alice"}, LookupFound: true},
		{ID: "e", Kind: KindExercise, Signatories: []string{"Alice"}, Actors: []string{"Alice"}, LookupExhaustive: true},
	} {
		if _, err := Derive(Tx{Roots: []Node{n}}); err == nil {
			t.Errorf("lookup flag on %s was accepted", n.Kind)
		}
	}
}
