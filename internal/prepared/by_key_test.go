// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

// by_key_test.go: the by_key flag of Fetch and Exercise nodes (fetchByKey and
// exerciseByKey). Written before the implementation. Fixtures are synthetic
// and hand-encoded, like decode_test.go.

import (
	"testing"
)

func TestDecodeKeepsByKeyOnFetchAndExercise(t *testing.T) {
	fetch := func(byKey bool) []byte {
		extra := []fld{strs(5, "alice"), strs(6, "alice", "bob"), strs(7, "bob")}
		if byKey {
			extra = append(extra, vint(10, 1))
		}
		body := msg(append([]fld{str(1, "2.1"), str(2, "#c1"), str(3, "iou"), sub(4, ident3("pkg1", "Iou", "Iou"))}, extra...)...)
		return node("0", v1node(2, body))
	}
	exByKey := node("0", v1node(3, exercise("#c1", "Transfer", true, nil, vint(16, 1))))
	cases := []struct {
		name string
		n    []byte
		want bool
	}{
		{"fetch by key", fetch(true), true},
		{"fetch by contract id", fetch(false), false},
		{"exercise by key", exByKey, true},
		{"exercise by contract id", exerciseNode("0", "#c1"), false},
		{"create", createNode("0", "#c1"), false},
	}
	for _, c := range cases {
		tr, err := Decode(prepared(damlTx("2.1", []string{"0"}, c.n), metadata()), v2)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(tr.Roots) != 1 {
			t.Fatalf("%s: %d roots", c.name, len(tr.Roots))
		}
		if got := tr.Roots[0].ByKey; got != c.want {
			t.Errorf("%s: ByKey = %t, want %t", c.name, got, c.want)
		}
	}
}
