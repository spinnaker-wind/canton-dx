// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package derive

import (
	"errors"
	"strings"
	"testing"
)

// TestDerivePartyGrammar calls Derive directly, without the decoder, and
// checks that every party list is held to the Daml-LF party grammar.
func TestDerivePartyGrammar(t *testing.T) {
	bad := []string{"", "   ", "alice\u00a0", "\u200b", "alice\u200b", "alíce", "a.b", "a@b", "a/b", strings.Repeat("p", 256)}
	good := []string{strings.Repeat("p", 255), "Alice::1220abcd", "a-b", "a_b", "a b", " Alice "}
	fields := []string{"signatories", "observers", "actors", "choiceObservers", "keyMaintainers"}
	build := func(field, v string) Tx {
		n := ex("e", true, L("Alice"), L("Bob"), L("Alice"), L("Carol"))
		n.KeyMaintainers = L("Alice")
		switch field {
		case "signatories":
			n.Signatories = L(v)
		case "observers":
			n.Observers = L(v)
		case "actors":
			n.Actors = L(v)
		case "choiceObservers":
			n.ChoiceObservers = L(v)
		case "keyMaintainers":
			n.KeyMaintainers = L(v)
		}
		return tx(n)
	}
	for _, f := range fields {
		for _, b := range bad {
			if _, err := Derive(build(f, b)); !errors.Is(err, ErrInvalidParty) {
				t.Errorf("%s %q: err = %v, want ErrInvalidParty", f, b, err)
			}
		}
		for _, g := range good {
			if _, err := Derive(build(f, g)); err != nil {
				t.Errorf("%s %q: err = %v, want accepted", f, g, err)
			}
		}
	}
	if MaxPartyLen != 255 {
		t.Errorf("MaxPartyLen = %d, want 255", MaxPartyLen)
	}
}
