// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

// remaining_c07_test.go pins decoder and derivation behavior for the
// remaining C-07 shapes documented in docs/scenario-format.md under
// "Contract-key lookups". The payloads are synthetic: the tests show that
// decoding accepts these hand-built shapes and that derivation keeps them
// inconclusive, and that a present key with no maintainers is rejected.

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

// remainingFixture builds one root node of kind from hand-encoded protobuf.
// key is nil when the node carries no key message.
func remainingFixture(kind string, byKey bool, key []byte) []byte {
	flag := uint64(0)
	if byKey {
		flag = 1
	}
	switch kind {
	case "fetch":
		fs := []fld{str(1, "2"), str(2, "#c1"), str(3, "iou"), sub(4, ident3("pkg1", "Iou", "Iou")),
			strs(5, "alice"), strs(6, "alice", "bob"), strs(7, "alice"), vint(10, flag)}
		if key != nil {
			fs = append(fs, sub(9, key))
		}
		return prepared(damlTx("2", []string{"0"}, node("0", v1node(2, msg(fs...)))), metadata())
	case "exercise":
		fs := []fld{vint(16, flag)}
		if key != nil {
			fs = append(fs, sub(15, key))
		}
		return prepared(damlTx("2", []string{"0"}, node("0", v1node(3, exercise("#c1", "Touch", false, nil, fs...)))), metadata())
	default: // query_by_key
		fs := []fld{str(1, "2"), str(2, "keys"), sub(3, ident3("pkg1", "Keys", "Asset"))}
		if key != nil {
			fs = append(fs, sub(5, key))
		}
		return prepared(damlTx("2", []string{"0"}, node("0", v1node(5, msg(fs...)))), metadata())
	}
}

// remainingDerive decodes a synthetic payload and derives the single node.
// The production mapping of these fields from prepared nodes is covered by
// the pipeline tests in cmd/cdx.
func remainingDerive(t *testing.T, kind string, byKey bool, key []byte) (Node, derive.NodeResult) {
	t.Helper()
	tr, err := Decode(remainingFixture(kind, byKey, key), v3)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(tr.Roots) != 1 {
		t.Fatalf("got %d roots, want 1", len(tr.Roots))
	}
	n := tr.Roots[0]
	d := derive.Node{ID: n.ID, KeyMaintainers: n.KeyMaintainers}
	switch n.Kind {
	case "fetch":
		d.Kind = derive.KindFetch
		d.Signatories, d.Actors, d.ByKey = n.Signatories, n.ActingParties, n.ByKey
	case "exercise":
		d.Kind = derive.KindExercise
		d.Signatories, d.Actors, d.ByKey = n.Signatories, n.ActingParties, n.ByKey
	case "query_by_key":
		d.Kind = derive.KindLookupByKey
		d.LookupExhaustive, d.LookupFound = n.QueryExhaustive, n.QueryFound
	}
	res, err := derive.Derive(derive.Tx{Roots: []derive.Node{d}})
	if err != nil {
		t.Fatalf("Derive: %v", err)
	}
	if len(res.Nodes) != 1 {
		t.Fatalf("got %d derived nodes, want 1", len(res.Nodes))
	}
	return *n, res.Nodes[0]
}

// TestRemainingNonExhaustiveEmptyQueryIsC07 checks that the decoder keeps a
// QueryByKey whose exhaustive flag is false and whose result is empty, and
// that derivation marks it C-07.
//
// Canton 3.7.4 citations:
//   - Node.scala:315: QueryByKey.informeesOfNode returns the key maintainers
//     regardless of the result or the exhaustive flag.
//   - SBuiltinFun.scala:2461-2470: the Canton query builtin rejects a limit
//     below one. lookupByKey asks for one contract, so a recorded miss is exhaustive.
//   - SDK 3.7.4, daml-stdlib 3.7.3 DA.Internal.Template.Functions.daml:231-239:
//     the library lookupNByKey returns [] for n = 0 without querying the
//     ledger and records no QueryByKey node. The result is the same whether
//     or not the key exists, so the missing node hides no disclosure.
//   - ContractStateMachine.scala:584-587: Canton throws if a recorded
//     QueryByKey result is empty while exhaustive is false.
//
// Only a hand-built or nonconforming payload can therefore carry this shape.
// cdx does not reject it while decoding; it keeps it fail-closed.
func TestRemainingNonExhaustiveEmptyQueryIsC07(t *testing.T) {
	n, d := remainingDerive(t, "query_by_key", false, msg(strs(2, "alice")))
	if n.Kind != "query_by_key" || n.QueryExhaustive || n.QueryFound {
		t.Fatalf("decoded kind=%s exhaustive=%t found=%t, want a non-exhaustive empty query_by_key", n.Kind, n.QueryExhaustive, n.QueryFound)
	}
	if !slices.Equal(n.KeyMaintainers, []string{"alice"}) {
		t.Errorf("maintainers = %v, want [alice]", n.KeyMaintainers)
	}
	if !slices.Equal(d.Unverified, []string{derive.CaseKeyLookup}) {
		t.Errorf("unverified = %v, want [C-07]", d.Unverified)
	}
}

// TestRemainingInvalidKeyedFetchExerciseIsC07 checks every Fetch and Exercise
// shape whose key maintainers are missing under by_key or include a party
// that is not a signatory.
//
// Canton 3.7.4 citations:
//   - AuthorizationChecker.scala:82-93: creating a contract fails unless its
//     key maintainers are a subset of its signatories.
//   - TransactionCoder.scala:223: the internal coder also requires fetch
//     maintainers to be a subset of signatories.
//   - SBuiltinFun.scala:1550-1557 and SBuiltinFun.scala:2522-2529: creating a
//     contract, and fetching or looking up by key, fail when the key has no
//     maintainers.
//   - ContractStateMachine.scala:624-626: a by-key fetch or exercise takes
//     the contract's key and fails if there is none.
//
// cdx's decoder copies signatories and key maintainers separately, so these
// hand-built payloads reach derivation, which must keep them C-07.
func TestRemainingInvalidKeyedFetchExerciseIsC07(t *testing.T) {
	cases := []struct {
		name   string
		byKey  bool
		key    []byte
		wantM  []string
		wantC7 bool
	}{
		{name: "by key with no key", byKey: true, wantC7: true},
		{name: "by key with non-signatory maintainer", byKey: true, key: msg(strs(2, "mallory")), wantM: []string{"mallory"}, wantC7: true},
		{name: "by key with mixed maintainers", byKey: true, key: msg(strs(2, "alice", "mallory")), wantM: []string{"alice", "mallory"}, wantC7: true},
		{name: "by id with non-signatory maintainer", byKey: false, key: msg(strs(2, "mallory")), wantM: []string{"mallory"}, wantC7: true},
		// Controls: conforming shapes are decided.
		{name: "by key with signatory maintainer", byKey: true, key: msg(strs(2, "alice")), wantM: []string{"alice"}},
		{name: "by id with no key", byKey: false},
	}
	for _, kind := range []string{"fetch", "exercise"} {
		for _, c := range cases {
			t.Run(kind+"/"+c.name, func(t *testing.T) {
				n, d := remainingDerive(t, kind, c.byKey, c.key)
				if n.Kind != kind || n.ByKey != c.byKey || !slices.Equal(n.KeyMaintainers, c.wantM) {
					t.Fatalf("decoded kind=%s byKey=%t maintainers=%v, want kind=%s byKey=%t maintainers=%v",
						n.Kind, n.ByKey, n.KeyMaintainers, kind, c.byKey, c.wantM)
				}
				if got := slices.Contains(d.Unverified, derive.CaseKeyLookup); got != c.wantC7 {
					t.Errorf("C-07 = %t, want %t (unverified %v)", got, c.wantC7, d.Unverified)
				}
			})
		}
	}
}

// TestRemainingEmptyKeyMaintainersRejected pins that a key message whose
// maintainers list is empty is rejected by the decoder for Fetch, Exercise
// and QueryByKey. A QueryByKey without any key is also rejected. A list that
// contains an empty party string is rejected by the decoder as well.
// Derivation independently rejects such an entry as an invalid party.
//
// Canton 3.7.4 rejects empty maintainers when creating a contract
// (SBuiltinFun.scala:1550-1557) and when fetching or looking up by key
// (SBuiltinFun.scala:2522-2529).
func TestRemainingEmptyKeyMaintainersRejected(t *testing.T) {
	for _, kind := range []string{"fetch", "exercise", "query_by_key"} {
		for _, byKey := range []bool{false, true} {
			label := kind
			if byKey {
				label += "/by key"
			}
			t.Run(label+"/no maintainers", func(t *testing.T) {
				tr, err := Decode(remainingFixture(kind, byKey, msg(sub(1, msg()))), v3)
				if err == nil || tr != nil {
					t.Fatalf("Decode accepted an empty key maintainer list: tree=%v err=%v", tr, err)
				}
				if !strings.Contains(err.Error(), "missing required key maintainers") {
					t.Errorf("error = %v, want missing required key maintainers", err)
				}
			})
		}
		t.Run(kind+"/empty party string", func(t *testing.T) {
			rejected, err := Decode(remainingFixture(kind, kind != "query_by_key", msg(strs(2, ""))), v3)
			if err == nil || rejected != nil {
				t.Fatalf("Decode accepted an empty key maintainer entry: tree=%v err=%v", rejected, err)
			}
			if !strings.Contains(err.Error(), "has an empty key maintainer") {
				t.Errorf("error = %v, want an empty key maintainer error", err)
			}
			// Decode no longer returns a tree for this input. Build the same
			// node from a valid payload and restore the empty entry, to keep
			// checking that derivation rejects it independently.
			tr, err := Decode(remainingFixture(kind, kind != "query_by_key", msg(strs(2, "alice"))), v3)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			n := tr.Roots[0]
			n.KeyMaintainers = []string{""}
			d := derive.Node{ID: n.ID, KeyMaintainers: n.KeyMaintainers}
			switch n.Kind {
			case "fetch":
				d.Kind = derive.KindFetch
				d.Signatories, d.Actors, d.ByKey = n.Signatories, n.ActingParties, n.ByKey
			case "exercise":
				d.Kind = derive.KindExercise
				d.Signatories, d.Actors, d.ByKey = n.Signatories, n.ActingParties, n.ByKey
			case "query_by_key":
				d.Kind = derive.KindLookupByKey
				d.LookupExhaustive = true
			}
			res, err := derive.Derive(derive.Tx{Roots: []derive.Node{d}})
			if !errors.Is(err, derive.ErrInvalidParty) || len(res.Nodes) != 0 {
				t.Errorf("Derive = %+v, %v; want no nodes and ErrInvalidParty", res, err)
			}
		})
	}
	t.Run("query_by_key/no key", func(t *testing.T) {
		tr, err := Decode(remainingFixture("query_by_key", false, nil), v3)
		if err == nil || tr != nil {
			t.Fatalf("Decode accepted a query_by_key without a key: tree=%v err=%v", tr, err)
		}
	})
}
