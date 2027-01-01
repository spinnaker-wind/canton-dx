// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package derive

import (
	"slices"
	"testing"
)

// nodeOf returns the derived result of the node with the given id.
func nodeOf(t *testing.T, res Result, id string) NodeResult {
	t.Helper()
	for _, n := range res.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("node %s missing", id)
	return NodeResult{}
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) && (len(got) != 0 || len(want) != 0) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// TestInterfaceExercisesUseOrdinaryInformeeRules checks the interface
// shapes exercised live: a non-consuming Peek, a consuming Retire, a
// delegated Peek whose actor is not a signatory, a child create under a
// non-consuming MakeNote, and a fetch of an interface contract id.
// None of them is marked C-06, and the witnesses follow the same rules
// as a template exercise or an ordinary fetch.
func TestInterfaceExercisesUseOrdinaryInformeeRules(t *testing.T) {
	iface := func(n Node) Node { n.Interface = true; return n }

	t.Run("non-consuming Peek", func(t *testing.T) {
		res, err := Derive(tx(iface(ex("peek", false, L("Alice"), L("Bob", "Dave"), L("Alice"), L("Carol")))))
		if err != nil {
			t.Fatal(err)
		}
		n := nodeOf(t, res, "peek")
		same(t, "informees", n.Informees, L("Alice", "Carol"))
		same(t, "witnesses", n.Witnesses, L("Alice", "Carol"))
		same(t, "unverified", n.Unverified, nil)
	})

	t.Run("consuming Retire", func(t *testing.T) {
		res, err := Derive(tx(iface(ex("retire", true, L("Alice"), L("Bob", "Dave"), L("Alice"), L("Carol")))))
		if err != nil {
			t.Fatal(err)
		}
		n := nodeOf(t, res, "retire")
		same(t, "informees", n.Informees, L("Alice", "Bob", "Carol", "Dave"))
		same(t, "unverified", n.Unverified, nil)
	})

	t.Run("delegated Peek", func(t *testing.T) {
		res, err := Derive(tx(iface(ex("delegate", false, L("Alice"), L("Bob", "Dave"), L("Dave"), L("Carol")))))
		if err != nil {
			t.Fatal(err)
		}
		n := nodeOf(t, res, "delegate")
		same(t, "informees", n.Informees, L("Alice", "Carol", "Dave"))
		same(t, "unverified", n.Unverified, nil)
	})

	t.Run("child create under MakeNote", func(t *testing.T) {
		res, err := Derive(tx(iface(ex("note", false, L("Alice"), L("Bob", "Dave"), L("Alice"), L("Carol"),
			cr("made", L("Alice"), L("Carol"))))))
		if err != nil {
			t.Fatal(err)
		}
		parent := nodeOf(t, res, "note")
		child := nodeOf(t, res, "made")
		same(t, "parent informees", parent.Informees, L("Alice", "Carol"))
		same(t, "child witnesses", child.Witnesses, L("Alice", "Carol"))
		same(t, "parent unverified", parent.Unverified, nil)
		same(t, "child unverified", child.Unverified, nil)
	})

	t.Run("interface fetch", func(t *testing.T) {
		// A fetch through an interface contract id is an ordinary fetch:
		// its informees are the signatories and the acting parties.
		// Contract observers are not fetch informees.
		res, err := Derive(tx(ex("gate", false, L("Alice"), nil, L("Alice"), nil,
			fe("fetch", L("Alice"), L("Bob", "Dave"), L("Alice")))))
		if err != nil {
			t.Fatal(err)
		}
		n := nodeOf(t, res, "fetch")
		same(t, "informees", n.Informees, L("Alice"))
		same(t, "unverified", n.Unverified, nil)
	})
}
