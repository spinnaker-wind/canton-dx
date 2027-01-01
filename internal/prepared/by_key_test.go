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

func TestDecodeQueryByKeyExhaustiveAndResult(t *testing.T) {
	qbk := func(exhaustive bool, results ...string) []byte {
		keyMsg := msg(strs(2, "alice"))
		flds := []fld{
			str(1, "2"),
			str(2, "keys"),
			sub(3, ident3("pkg1", "Keys", "Asset")),
			sub(5, keyMsg),
		}
		if exhaustive {
			flds = append(flds, vint(4, 1))
		}
		if len(results) > 0 {
			flds = append(flds, strs(6, results...))
		}
		return node("0", v1node(5, msg(flds...)))
	}
	cases := []struct {
		name           string
		exhaustive     bool
		results        []string
		wantExhaustive bool
		wantFound      bool
	}{
		{"exhaustive negative", true, nil, true, false},
		{"exhaustive positive", true, []string{"#c1"}, true, true},
		{"non-exhaustive negative", false, nil, false, false},
		{"non-exhaustive positive", false, []string{"#c1", "#c2"}, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr, err := Decode(prepared(damlTx("2", []string{"0"}, qbk(c.exhaustive, c.results...)), metadata()), v3)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			n := tr.Roots[0]
			if n.Kind != "query_by_key" {
				t.Fatalf("Kind = %q, want query_by_key", n.Kind)
			}
			if n.QueryExhaustive != c.wantExhaustive || n.QueryFound != c.wantFound {
				t.Errorf("QueryExhaustive=%t QueryFound=%t, want %t %t", n.QueryExhaustive, n.QueryFound, c.wantExhaustive, c.wantFound)
			}
		})
	}
}

func TestDecodeRejectsKeyWithoutMaintainers(t *testing.T) {
	emptyKey := msg(sub(1, msg())) // GlobalKeyWithMaintainers with no field 2 (maintainers)
	fetchNoMaint := node("0", v1node(2, msg(
		str(1, "2"), str(2, "#c1"), str(3, "keys"), sub(4, ident3("pkg1", "Keys", "Asset")),
		strs(5, "alice"), strs(6, "alice"), strs(7, "alice"), sub(9, emptyKey),
	)))
	exNoMaint := node("0", v1node(3, exercise("#c1", "Touch", false, nil, sub(15, emptyKey))))
	createNoMaint := node("0", v1node(1, create("#c1", []string{"alice"}, []string{"alice", "bob"}, sub(8, emptyKey))))
	qbkNoMaint := node("0", v1node(5, msg(
		str(1, "2"), str(2, "keys"), sub(3, ident3("pkg1", "Keys", "Asset")),
		vint(4, 1), sub(5, emptyKey),
	)))
	for name, rawNode := range map[string][]byte{
		"create":       createNoMaint,
		"fetch":        fetchNoMaint,
		"exercise":     exNoMaint,
		"query_by_key": qbkNoMaint,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(prepared(damlTx("2", []string{"0"}, rawNode), metadata()), v3); err == nil {
				t.Errorf("%s with key message and empty maintainers was accepted", name)
			}
		})
	}
}
