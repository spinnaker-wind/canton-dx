// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

// decode_test.go: synthetic, hand-encoded PreparedTransaction payloads (protowire, field numbers
// from the vendored protos) for the H-1 cases. Expected outputs are written from the command each
// fixture stands for (template, signatories, acting parties, choice), never from decoder output.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive"
)

// ---- hand encoder -------------------------------------------------------------------------

type fld []byte

func msg(fs ...fld) []byte {
	var b []byte
	for _, f := range fs {
		b = append(b, f...)
	}
	return b
}
func str(n protowire.Number, s string) fld {
	b := protowire.AppendTag(nil, n, protowire.BytesType)
	return protowire.AppendString(b, s)
}
func sub(n protowire.Number, m []byte) fld {
	b := protowire.AppendTag(nil, n, protowire.BytesType)
	return protowire.AppendBytes(b, m)
}
func vint(n protowire.Number, v uint64) fld {
	b := protowire.AppendTag(nil, n, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}
func strs(n protowire.Number, ss ...string) fld {
	var b []byte
	for _, s := range ss {
		b = append(b, str(n, s)...)
	}
	return b
}

const v2 = interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V2
const v3 = interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V3

// Identifier: package_id=1, module_name=2, entity_name=3.
func ident3(pkg, mod, ent string) []byte { return msg(str(1, pkg), str(2, mod), str(3, ent)) }

// v1.Create: lf_version=1 contract_id=2 package_name=3 template_id=4 signatories=6 stakeholders=7.
func create(cid string, sigs, stks []string, extra ...fld) []byte {
	return msg(append([]fld{str(1, "2.1"), str(2, cid), str(3, "iou"), sub(4, ident3("pkg1", "Iou", "Iou")), strs(6, sigs...), strs(7, stks...)}, extra...)...)
}

// v1.Exercise: 1 lf_version, 2 contract_id, 3 package_name, 4 template_id, 5 signatories,
// 6 stakeholders, 7 acting_parties, 9 choice_id, 11 consuming, 12 children, 14 choice_observers.
func exercise(cid, choice string, consuming bool, children []string, extra ...fld) []byte {
	c := uint64(0)
	if consuming {
		c = 1
	}
	return msg(append([]fld{str(1, "2.1"), str(2, cid), str(3, "iou"), sub(4, ident3("pkg1", "Iou", "Iou")),
		strs(5, "alice"), strs(6, "alice", "bob"), strs(7, "bob"), str(9, choice), vint(11, c), strs(12, children...), strs(14, "carol")}, extra...)...)
}

// v1.Node arms: create=1 fetch=2 exercise=3 rollback=4 query_by_key=5.
func v1node(arm protowire.Number, body []byte) []byte { return msg(sub(arm, body)) }

// DamlTransaction.Node: node_id=1, v1=1000.
func node(id string, v1 []byte) []byte { return msg(str(1, id), sub(1000, v1)) }

// DamlTransaction: version=1 roots=2 nodes=3.
func damlTx(version string, roots []string, nodes ...[]byte) []byte {
	fs := []fld{str(1, version), strs(2, roots...)}
	for _, n := range nodes {
		fs = append(fs, sub(3, n))
	}
	return msg(fs...)
}

// Metadata: submitter_info=2 (act_as=1, command_id=2), synchronizer_id=3.
func metadata(extra ...fld) []byte {
	si := msg(strs(1, "alice"), str(2, "cmd-1"))
	return msg(append([]fld{sub(2, si), str(3, "sync::1")}, extra...)...)
}

// PreparedTransaction: transaction=1, metadata=2.
func prepared(tx, md []byte) []byte { return msg(sub(1, tx), sub(2, md)) }

func createNode(id, cid string) []byte {
	return node(id, v1node(1, create(cid, []string{"alice"}, []string{"alice", "bob"})))
}
func exerciseNode(id, cid string, children ...string) []byte {
	return node(id, v1node(3, exercise(cid, "Transfer", true, children)))
}
func rollbackNode(id string, children ...string) []byte {
	return node(id, v1node(4, msg(strs(1, children...))))
}

// The "submitted command" for the main fixture: bob exercises consuming choice Transfer on
// alice's Iou #c1 (choice observer carol); the choice creates a new Iou #c2 signed by alice with
// stakeholders alice and bob, and a rolled-back try-block that created #c3.
func goodFixture() []byte {
	return prepared(damlTx("2.1", []string{"0"},
		exerciseNode("0", "#c1", "1", "2"),
		createNode("1", "#c2"),
		rollbackNode("2", "3"),
		createNode("3", "#c3"),
	), metadata())
}

// expected is written by hand from the command above.
const expectedGood = "prepared transaction: decoded, hash not verified\n" +
	"hashing scheme: HASHING_SCHEME_VERSION_V2\n" +
	"transaction version: 2.1\n" +
	"command id: cmd-1\n" +
	"act as: [alice]\n" +
	"- exercise 0 template=pkg1:Iou:Iou choice=Transfer consuming=true contract=#c1\n" +
	"    signatories: [alice]\n" +
	"    stakeholders: [alice, bob]\n" +
	"    acting parties: [bob]\n" +
	"    choice observers: [carol]\n" +
	"  - create 1 template=pkg1:Iou:Iou contract=#c2\n" +
	"      signatories: [alice]\n" +
	"      stakeholders: [alice, bob]\n" +
	"  - rollback 2\n" +
	"    - create 3 template=pkg1:Iou:Iou contract=#c3 rolled-back\n" +
	"        signatories: [alice]\n" +
	"        stakeholders: [alice, bob]\n"

func render(t *testing.T, tr *Tree) string {
	t.Helper()
	var b bytes.Buffer
	if err := Render(&b, tr); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestDecodeGoodFixtureMatchesCommand(t *testing.T) {
	for _, sc := range []interactive.HashingSchemeVersion{v2, v3} {
		tr, err := Decode(goodFixture(), sc)
		if err != nil {
			t.Fatalf("%v: %v", sc, err)
		}
		want := strings.Replace(expectedGood, "HASHING_SCHEME_VERSION_V2", sc.String(), 1)
		if got := render(t, tr); got != want {
			t.Fatalf("%v: got\n%s\nwant\n%s", sc, got, want)
		}
	}
	// Base64 entry point and two-decode determinism (H-1 item 6).
	b64 := base64.StdEncoding.EncodeToString(goodFixture())
	a, err1 := DecodeBase64(b64, v2)
	b, err2 := DecodeBase64(b64, v2)
	if err1 != nil || err2 != nil || render(t, a) != render(t, b) {
		t.Fatalf("base64 decode not deterministic: %v %v", err1, err2)
	}
}

// H-1 item 4 / #68: the hashing scheme is an explicit input; V2 and V3 only.
func TestHashingSchemeAllowlist(t *testing.T) {
	for _, v := range []int32{0, 1, 4, 5, 99, -1} {
		if _, err := Decode(goodFixture(), interactive.HashingSchemeVersion(v)); err == nil {
			t.Errorf("scheme %d accepted", v)
		}
	}
	for _, s := range []string{"HASHING_SCHEME_VERSION_V4", "HASHING_SCHEME_VERSION_UNSPECIFIED", "V2", "", "hashing_scheme_version_v2"} {
		if _, err := ParseHashingScheme(s); err == nil {
			t.Errorf("ParseHashingScheme(%q) accepted", s)
		}
	}
	for _, s := range []string{"HASHING_SCHEME_VERSION_V2", "HASHING_SCHEME_VERSION_V3"} {
		if _, err := ParseHashingScheme(s); err != nil {
			t.Errorf("ParseHashingScheme(%q): %v", s, err)
		}
	}
}

// adversarial returns the H-1 failing twins: name -> payload. Each must fail to decode.
func adversarial() map[string][]byte {
	md := metadata()
	c := func(id string) []byte { return createNode(id, "#"+id) }
	unk := vint(999, 1)
	return map[string][]byte{
		"cycle-self":           prepared(damlTx("2.1", []string{"0"}, exerciseNode("0", "#0", "0")), md),
		"cycle-ancestor":       prepared(damlTx("2.1", []string{"0"}, exerciseNode("0", "#0", "1"), exerciseNode("1", "#1", "0")), md),
		"dag-fan-out":          prepared(damlTx("2.1", []string{"0"}, exerciseNode("0", "#0", "1", "2"), exerciseNode("1", "#1", "3"), exerciseNode("2", "#2", "3"), c("3")), md),
		"root-also-child":      prepared(damlTx("2.1", []string{"0", "1"}, exerciseNode("0", "#0", "1"), c("1")), md),
		"dangling-child":       prepared(damlTx("2.1", []string{"0"}, exerciseNode("0", "#0", "9")), md),
		"dangling-root":        prepared(damlTx("2.1", []string{"9"}, c("0")), md),
		"duplicate-id":         prepared(damlTx("2.1", []string{"0"}, c("0"), c("0")), md),
		"empty-id":             prepared(damlTx("2.1", []string{""}, c("")), md),
		"orphan":               prepared(damlTx("2.1", []string{"0"}, c("0"), c("1")), md),
		"empty-roots":          prepared(damlTx("2.1", nil, c("0")), md),
		"empty-nodes":          prepared(damlTx("2.1", []string{"0"}), md),
		"empty-rollback":       prepared(damlTx("2.1", []string{"0"}, rollbackNode("0")), md),
		"no-transaction":       msg(sub(2, md)),
		"no-metadata":          msg(sub(1, damlTx("2.1", []string{"0"}, c("0")))),
		"no-act-as":            prepared(damlTx("2.1", []string{"0"}, c("0")), msg(str(3, "s"))),
		"tx-version-dev":       prepared(damlTx("2.dev", []string{"0"}, c("0")), md),
		"tx-version-unknown":   prepared(damlTx("9.9", []string{"0"}, c("0")), md),
		"node-lf-version":      prepared(damlTx("2.1", []string{"0"}, node("0", v1node(1, msg(str(1, "2.dev"), str(2, "#0"), sub(4, ident3("p", "M", "T")), strs(6, "a"), strs(7, "a"))))), md),
		"create-no-signatory":  prepared(damlTx("2.1", []string{"0"}, node("0", v1node(1, create("#0", nil, []string{"a"})))), md),
		"exercise-no-choice":   prepared(damlTx("2.1", []string{"0"}, node("0", v1node(3, exercise("#0", "", true, nil)))), md),
		"external-call":        prepared(damlTx("2.1", []string{"0"}, node("0", v1node(3, exercise("#0", "C", true, nil, sub(17, msg(str(1, "ext"))))))), md),
		"no-node-type":         prepared(damlTx("2.1", []string{"0"}, node("0", nil)), md),
		"no-versioned-node":    prepared(damlTx("2.1", []string{"0"}, msg(str(1, "0"))), md),
		"unknown-oneof-v1node": prepared(damlTx("2.1", []string{"0"}, node("0", msg(sub(6, msg(str(1, "x")))))), md),
		"unknown-oneof-node":   prepared(damlTx("2.1", []string{"0"}, msg(str(1, "0"), sub(1001, v1node(1, create("#0", []string{"a"}, []string{"a"}))))), md),
		"unknown-top":          append(goodFixture(), unk...),
		"unknown-metadata":     prepared(damlTx("2.1", []string{"0"}, c("0")), metadata(unk)),
		"unknown-submitter":    prepared(damlTx("2.1", []string{"0"}, c("0")), msg(sub(2, msg(strs(1, "a"), unk)))),
		"unknown-daml-tx":      prepared(msg(str(1, "2.1"), strs(2, "0"), sub(3, c("0")), unk), md),
		"unknown-node-wrapper": prepared(damlTx("2.1", []string{"0"}, msg(str(1, "0"), sub(1000, v1node(1, create("#0", []string{"a"}, []string{"a"}))), unk)), md),
		"unknown-v1-node":      prepared(damlTx("2.1", []string{"0"}, node("0", msg(sub(1, create("#0", []string{"a"}, []string{"a"})), unk))), md),
		"unknown-create":       prepared(damlTx("2.1", []string{"0"}, node("0", v1node(1, create("#0", []string{"a"}, []string{"a"}, unk)))), md),
		"unknown-identifier":   prepared(damlTx("2.1", []string{"0"}, node("0", v1node(1, msg(str(1, "2.1"), str(2, "#0"), sub(4, msg(str(1, "p"), unk)), strs(6, "a"), strs(7, "a"))))), md),
		"reserved-1001-input":  prepared(damlTx("2.1", []string{"0"}, c("0")), metadata(sub(7, msg(sub(1, create("#9", []string{"a"}, []string{"a"})), sub(1001, []byte("x")))))),
		"malformed-varint":     {0x08, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01},
		"wrong-wire-type":      msg(vint(1, 5), sub(2, md)),
		"bad-utf8":             prepared(damlTx("2.1", []string{"\xff"}, c("\xff")), md),
	}
}

func TestAdversarialFailingTwins(t *testing.T) {
	for name, b := range adversarial() {
		t.Run(name, func(t *testing.T) {
			tr, err := Decode(b, v2)
			if err == nil || tr != nil {
				t.Fatalf("decoded without error (tree %v)", tr != nil)
			}
		})
	}
}

// chain builds a linear exercise chain of the given depth (root depth 1).
func chain(depth int) []byte {
	var nodes [][]byte
	for i := 0; i < depth-1; i++ {
		nodes = append(nodes, exerciseNode(fmt.Sprint(i), "#x", fmt.Sprint(i+1)))
	}
	nodes = append(nodes, createNode(fmt.Sprint(depth-1), "#y"))
	return prepared(damlTx("2.1", []string{"0"}, nodes...), metadata())
}

// wide builds roots creates each with no children, or one exercise with n children.
func manyRoots(n int) []byte {
	var nodes [][]byte
	var roots []string
	for i := 0; i < n; i++ {
		id := fmt.Sprint(i)
		roots = append(roots, id)
		nodes = append(nodes, createNode(id, "#"+id))
	}
	return prepared(damlTx("2.1", roots, nodes...), metadata())
}
func manyChildren(n int) []byte {
	var kids []string
	var nodes [][]byte
	for i := 1; i <= n; i++ {
		kids = append(kids, fmt.Sprint(i))
		nodes = append(nodes, createNode(fmt.Sprint(i), "#k"))
	}
	return prepared(damlTx("2.1", []string{"0"}, append([][]byte{exerciseNode("0", "#0", kids...)}, nodes...)...), metadata())
}

// manyNodes: r root exercises with k create children each (r + r*k nodes).
func manyNodes(r, k int) []byte {
	var nodes [][]byte
	var roots []string
	id := 0
	for i := 0; i < r; i++ {
		root := fmt.Sprint(id)
		id++
		roots = append(roots, root)
		var kids []string
		var kn [][]byte
		for j := 0; j < k; j++ {
			kids = append(kids, fmt.Sprint(id))
			kn = append(kn, createNode(fmt.Sprint(id), "#k"))
			id++
		}
		nodes = append(nodes, exerciseNode(root, "#r", kids...))
		nodes = append(nodes, kn...)
	}
	return prepared(damlTx("2.1", roots, nodes...), metadata())
}

// H-1 item 1: every cap at cap (accepted) and cap+1 (rejected).
func TestCaps(t *testing.T) {
	cases := []struct {
		name     string
		ok, over []byte
	}{
		{"depth", chain(MaxDepth), chain(MaxDepth + 1)},
		{"roots", manyRoots(MaxRoots), manyRoots(MaxRoots + 1)},
		{"children", manyChildren(MaxChildren), manyChildren(MaxChildren + 1)},
		{"nodes", manyNodes(10, 999), manyNodes(10, 999)[:0]},
	}
	for _, c := range cases {
		if _, err := Decode(c.ok, v2); err != nil {
			t.Errorf("%s at cap rejected: %v", c.name, err)
		}
		if c.name == "nodes" {
			continue
		}
		if _, err := Decode(c.over, v2); err == nil {
			t.Errorf("%s at cap+1 accepted", c.name)
		}
	}
	// Node count cap+1: 10001 nodes (the cap check runs before the graph walk).
	if _, err := Decode(manyNodes(1, MaxNodes), v2); err == nil || !strings.Contains(err.Error(), "exceeds the cap") {
		t.Errorf("node count cap+1: %v", err)
	}
	if n := 10 + 10*999; n != MaxNodes {
		t.Fatalf("manyNodes(10, 999) builds %d nodes, want MaxNodes", n)
	}
}

// H-1 item 1: size caps; oversize says "prepared transaction too large".
func TestSizeCaps(t *testing.T) {
	if _, err := Decode(make([]byte, MaxBinaryLen+1), v2); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("binary cap+1: %v", err)
	}
	if _, err := Decode(make([]byte, MaxBinaryLen), v2); err == nil || errors.Is(err, ErrTooLarge) {
		t.Fatalf("binary at cap must reach the decoder (and fail as garbage): %v", err)
	}
	if _, err := DecodeBase64(strings.Repeat("A", MaxEncodedLen+1), v2); !errors.Is(err, ErrTooLarge) || err.Error() != "prepared transaction too large" {
		t.Fatalf("encoded cap+1: %v", err)
	}
	if _, err := DecodeBase64("not base64!", v2); err == nil {
		t.Fatal("bad base64 accepted")
	}
}

// H-1 item 5: truncation at every byte boundary errors and never panics.
func TestTruncationEveryByte(t *testing.T) {
	b := goodFixture()
	for i := 0; i < len(b); i++ {
		if tr, err := Decode(b[:i], v2); err == nil || tr != nil {
			t.Fatalf("truncated at %d of %d decoded", i, len(b))
		}
	}
}

// H-1 item 7: untrusted strings are sanitized in Render.
func TestRenderSanitizes(t *testing.T) {
	evil := "x\x1b[31mred\u202e"
	b := prepared(damlTx("2.1", []string{"0"}, node("0", v1node(1, create("#"+evil, []string{evil}, []string{evil})))), msg(sub(2, msg(strs(1, evil), str(2, evil)))))
	// The decoder now refuses a party holding control or format
	// characters, so such a payload never reaches Render through Decode.
	if tr, err := Decode(b, v2); err == nil || tr != nil {
		t.Fatalf("hostile party must be refused by the decoder: %v", err)
	}
	// Render must still sanitize every string of any tree it is given,
	// so the same hostile strings are rendered from a tree built here.
	tr := &Tree{TransactionVersion: "2.1", CommandID: evil, ActAs: []string{evil}, Roots: []*Node{{
		ID: "0", Kind: "create", ContractID: "#" + evil, Signatories: []string{evil}, Stakeholders: []string{evil}, Children: []*Node{},
	}}}
	out := render(t, tr)
	if strings.ContainsAny(out, "\x1b\u202e") {
		t.Fatalf("unsanitized output: %q", out)
	}
	if !strings.HasPrefix(out, "prepared transaction: decoded, hash not verified\n") {
		t.Fatal("output does not say decoded, hash not verified")
	}
}

// H-1 item 5: seed corpus runs in plain go test; the fuzz body asserts no panic, all-or-nothing
// results, and deterministic output.
func FuzzDecode(f *testing.F) {
	f.Add(goodFixture())
	for _, b := range adversarial() {
		f.Add(b)
	}
	f.Add(chain(MaxDepth + 1))
	f.Add(manyChildren(3))
	f.Fuzz(func(t *testing.T, b []byte) {
		tr, err := Decode(b, v2)
		if (err == nil) == (tr == nil) {
			t.Fatalf("err=%v tree=%v: must be exactly one", err, tr != nil)
		}
		if err == nil {
			tr2, err2 := Decode(b, v2)
			if err2 != nil || render(t, tr) != render(t, tr2) {
				t.Fatal("non-deterministic decode")
			}
		}
	})
}
