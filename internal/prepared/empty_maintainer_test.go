// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

// emptyMaintainerPayload builds a synthetic prepared transaction with one
// node of the given kind. key is the encoded GlobalKeyWithMaintainers
// message; nil means the node has no key. When rolledBack is true, the node
// is placed inside a rollback under a root exercise, which shows that the
// decoder checks rolled-back subtrees too. All versions are 2.1, which both
// hashing schemes accept.
func emptyMaintainerPayload(kind string, byKey bool, key []byte, rolledBack bool) []byte {
	flag := uint64(0)
	if byKey {
		flag = 1
	}
	var arm, keyField protowire.Number
	var fs []fld
	switch kind {
	case "create":
		arm, keyField = 1, 8
		fs = []fld{str(1, "2.1"), str(2, "#c1"), str(3, "keys"), sub(4, ident3("pkg1", "Keys", "Asset")),
			strs(6, "alice", "bob"), strs(7, "alice", "bob")}
	case "fetch":
		arm, keyField = 2, 9
		fs = []fld{str(1, "2.1"), str(2, "#c1"), str(3, "keys"), sub(4, ident3("pkg1", "Keys", "Asset")),
			strs(5, "alice", "bob"), strs(6, "alice", "bob"), strs(7, "alice"), vint(10, flag)}
	case "exercise":
		arm, keyField = 3, 15
		fs = []fld{str(1, "2.1"), str(2, "#c1"), str(3, "keys"), sub(4, ident3("pkg1", "Keys", "Asset")),
			strs(5, "alice", "bob"), strs(6, "alice", "bob"), strs(7, "alice"), str(9, "Touch"), vint(16, flag)}
	case "query_by_key":
		arm, keyField = 5, 5
		fs = []fld{str(1, "2.1"), str(2, "keys"), sub(3, ident3("pkg1", "Keys", "Asset")), vint(4, 1)}
	default:
		panic("unknown node kind " + kind)
	}
	if key != nil {
		fs = append(fs, sub(keyField, key))
	}
	body := v1node(arm, msg(fs...))
	if !rolledBack {
		return prepared(damlTx("2.1", []string{"0"}, node("0", body)), metadata())
	}
	return prepared(damlTx("2.1", []string{"0"},
		exerciseNode("0", "#root", "1"),
		rollbackNode("1", "2"),
		node("2", body)), metadata())
}

// emptyMaintainerKey encodes GlobalKeyWithMaintainers: field 1 is the key
// and field 2 is the repeated maintainer list.
func emptyMaintainerKey(maintainers ...string) []byte {
	return msg(sub(1, msg()), strs(2, maintainers...))
}

// TestDecodeRejectsEmptyKeyMaintainerEntry checks every node kind that can
// carry a contract key, under both hashing schemes, as a root and inside a
// rollback. An empty maintainer entry must fail decoding and return no tree,
// wherever it appears in the list. Non-empty maintainers, and nodes without
// a key, must still decode.
func TestDecodeRejectsEmptyKeyMaintainerEntry(t *testing.T) {
	// kindCase lists one node kind and whether it is resolved by key.
	type kindCase struct {
		kind  string
		byKey bool
	}
	kinds := []kindCase{
		{kind: "create"},
		{kind: "fetch"}, {kind: "fetch", byKey: true},
		{kind: "exercise"}, {kind: "exercise", byKey: true},
		{kind: "query_by_key"},
	}
	invalid := []struct {
		name        string
		maintainers []string
	}{
		{name: "only empty", maintainers: []string{""}},
		{name: "two empty", maintainers: []string{"", ""}},
		{name: "empty first", maintainers: []string{"", "alice"}},
		{name: "empty middle", maintainers: []string{"alice", "", "bob"}},
		{name: "empty last", maintainers: []string{"alice", "bob", ""}},
	}
	for _, scheme := range []string{"V2", "V3"} {
		hs := v2
		if scheme == "V3" {
			hs = v3
		}
		for _, k := range kinds {
			for _, rolledBack := range []bool{false, true} {
				prefix := fmt.Sprintf("%s/%s/byKey=%t/rollback=%t", scheme, k.kind, k.byKey, rolledBack)
				for _, c := range invalid {
					t.Run(prefix+"/"+c.name, func(t *testing.T) {
						tr, err := Decode(emptyMaintainerPayload(k.kind, k.byKey, emptyMaintainerKey(c.maintainers...), rolledBack), hs)
						if err == nil || tr != nil {
							t.Fatalf("Decode accepted maintainers %q: tree=%v err=%v", c.maintainers, tr, err)
						}
						id := "0"
						if rolledBack {
							id = "2"
						}
						want := fmt.Sprintf("node %q has an empty key maintainer", id)
						if !strings.Contains(err.Error(), want) {
							t.Errorf("error = %v, want it to contain %q", err, want)
						}
					})
				}
				t.Run(prefix+"/non-empty control", func(t *testing.T) {
					tr, err := Decode(emptyMaintainerPayload(k.kind, k.byKey, emptyMaintainerKey("bob", "alice"), rolledBack), hs)
					if err != nil || tr == nil {
						t.Fatalf("Decode of non-empty maintainers: tree=%v err=%v", tr, err)
					}
					n := tr.Roots[0]
					if rolledBack {
						n = n.Children[0].Children[0]
					}
					if n.Kind != k.kind || !slices.Equal(n.KeyMaintainers, []string{"alice", "bob"}) {
						t.Errorf("decoded kind=%s maintainers=%q, want kind=%s maintainers=[alice bob]", n.Kind, n.KeyMaintainers, k.kind)
					}
				})
				// A QueryByKey always requires a key; the other kinds may omit it.
				if k.kind != "query_by_key" && !k.byKey {
					t.Run(prefix+"/no key control", func(t *testing.T) {
						tr, err := Decode(emptyMaintainerPayload(k.kind, false, nil, rolledBack), hs)
						if err != nil || tr == nil {
							t.Fatalf("Decode of a node without a key: tree=%v err=%v", tr, err)
						}
					})
				}
			}
		}
	}
}

// TestDecodeEmptyMaintainerAddedBySplitKeyMessage checks that the decoder
// also rejects an empty maintainer when two occurrences of the key message
// are merged by protobuf. Checking the converted node covers both parts.
func TestDecodeEmptyMaintainerAddedBySplitKeyMessage(t *testing.T) {
	first := sub(8, emptyMaintainerKey("alice"))
	second := sub(8, msg(strs(2, "")))
	c := create("#c1", []string{"alice"}, []string{"alice"}, first, second)
	tr, err := Decode(prepared(damlTx("2.1", []string{"0"}, node("0", v1node(1, c))), metadata()), v3)
	if err == nil || tr != nil {
		t.Fatalf("Decode accepted a split key message with an empty maintainer: tree=%v err=%v", tr, err)
	}
	if !strings.Contains(err.Error(), "has an empty key maintainer") {
		t.Errorf("error = %v, want an empty key maintainer error", err)
	}
}
