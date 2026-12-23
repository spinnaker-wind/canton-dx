// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package derive

// This file implements the expected-result oracle table of
// docs/design/m2-x2-derive-engine.md, section 5, row by row, and the
// failing twins of section 6. The rows were written from
// SPEC-cdx-v0.3.md section 5 before the engine; a failing row means the
// engine is wrong, not the row.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// L is a short constructor for a party list.
func L(p ...string) []string { return p }

// want is the expected projection of one node: informees, witnesses,
// via-ancestor parties and unverified cases. Nil and empty are equal.
type want struct{ I, W, V, U []string }

// oracleRow is one row of the design-note table.
type oracleRow struct {
	// id is "D" or "R" plus two digits, shared with the design note.
	id string
	// tx is the input tree.
	tx Tx
	// err, when set, is the sentinel Derive must return (an R row).
	err error
	// nodes is the expected projection per node id (a D row); every
	// node of the tree must be listed.
	nodes map[string]want
	// stepI and stepW are the expected ReportDerived lists.
	stepI, stepW []string
}

func cr(id string, sig, ob []string) Node {
	return Node{ID: id, Kind: KindCreate, Signatories: sig, Observers: ob}
}

func ex(id string, consuming bool, sig, ob, act, cobs []string, kids ...Node) Node {
	return Node{ID: id, Kind: KindExercise, Consuming: consuming, Signatories: sig, Observers: ob,
		Actors: act, ChoiceObservers: cobs, Children: kids}
}

func fe(id string, sig, ob, act []string) Node {
	return Node{ID: id, Kind: KindFetch, Signatories: sig, Observers: ob, Actors: act}
}

func tx(roots ...Node) Tx { return Tx{Roots: roots} }

// deep builds an exercise chain of n nodes ending in a create.
func deep(n int) Tx {
	node := cr(fmt.Sprintf("n%d", n), L("Alice"), nil)
	for i := n - 1; i >= 1; i-- {
		node = ex(fmt.Sprintf("n%d", i), false, L("Alice"), nil, L("Alice"), nil, node)
	}
	return tx(node)
}

// wide builds one exercise with n-1 create children (n nodes).
func wide(n int) Tx {
	kids := make([]Node, n-1)
	for i := range kids {
		kids[i] = cr(fmt.Sprintf("c%d", i), L("Alice"), nil)
	}
	return tx(ex("root", false, L("Alice"), nil, L("Alice"), nil, kids...))
}

var long = strings.Repeat("p", MaxPartyLen+1)

var oracleRows = []oracleRow{
	{id: "D01", tx: tx(cr("c", L("Alice"), L("Bob"))),
		nodes: map[string]want{"c": {I: L("Alice", "Bob"), W: L("Alice", "Bob")}},
		stepI: L("Alice", "Bob"), stepW: L("Alice", "Bob")},
	{id: "D02", tx: tx(cr("c", L("Alice", "Bank"), nil)),
		nodes: map[string]want{"c": {I: L("Alice", "Bank"), W: L("Alice", "Bank")}},
		stepI: L("Alice", "Bank"), stepW: L("Alice", "Bank")},
	{id: "D03", tx: tx(ex("e", true, L("Alice"), L("Bob"), L("Alice"), L("Charlie"))),
		nodes: map[string]want{"e": {I: L("Alice", "Bob", "Charlie"), W: L("Alice", "Bob", "Charlie")}},
		stepI: L("Alice", "Bob", "Charlie"), stepW: L("Alice", "Bob", "Charlie")},
	{id: "D04", tx: tx(ex("e", false, L("Alice"), L("Bob"), L("Alice"), L("Charlie"))),
		nodes: map[string]want{"e": {I: L("Alice", "Charlie"), W: L("Alice", "Charlie")}},
		stepI: L("Alice", "Charlie"), stepW: L("Alice", "Charlie")},
	{id: "D05", tx: tx(ex("e", true, L("Alice"), L("Bob"), L("Dave"), nil)),
		nodes: map[string]want{"e": {I: L("Alice", "Bob", "Dave"), W: L("Alice", "Bob", "Dave")}},
		stepI: L("Alice", "Bob", "Dave"), stepW: L("Alice", "Bob", "Dave")},
	{id: "D06", tx: tx(ex("e", false, L("Alice"), L("Bob"), L("Dave"), nil)),
		nodes: map[string]want{"e": {I: L("Alice", "Dave"), W: L("Alice", "Dave")}},
		stepI: L("Alice", "Dave"), stepW: L("Alice", "Dave")},
	{id: "D07", tx: tx(fe("f", L("Alice"), L("Bob"), L("Charlie"))),
		nodes: map[string]want{"f": {I: L("Alice", "Charlie"), W: L("Alice", "Charlie")}},
		stepI: L("Alice", "Charlie"), stepW: L("Alice", "Charlie")},
	{id: "D08", tx: tx(ex("spawn", false, L("Alice"), nil, L("Alice"), L("Bob"), cr("child", L("Alice"), nil))),
		nodes: map[string]want{
			"spawn": {I: L("Alice", "Bob"), W: L("Alice", "Bob")},
			"child": {I: L("Alice"), W: L("Alice", "Bob"), V: L("Bob")}},
		stepI: L("Alice", "Bob"), stepW: L("Alice", "Bob")},
	{id: "D09", tx: tx(ex("transfer", true, L("Bank"), L("Alice"), L("Alice"), nil, cr("iou", L("Bank"), L("Bob")))),
		nodes: map[string]want{
			"transfer": {I: L("Alice", "Bank"), W: L("Alice", "Bank")},
			"iou":      {I: L("Bank", "Bob"), W: L("Alice", "Bank", "Bob"), V: L("Alice")}},
		stepI: L("Alice", "Bank"), stepW: L("Alice", "Bank", "Bob")},
	{id: "D10", tx: tx(ex("top", false, L("Alice"), nil, L("Alice"), L("Eve"),
		ex("mid", false, L("Alice"), nil, L("Alice"), nil, cr("leaf", L("Alice"), nil)))),
		nodes: map[string]want{
			"top":  {I: L("Alice", "Eve"), W: L("Alice", "Eve")},
			"mid":  {I: L("Alice"), W: L("Alice", "Eve"), V: L("Eve")},
			"leaf": {I: L("Alice"), W: L("Alice", "Eve"), V: L("Eve")}},
		stepI: L("Alice", "Eve"), stepW: L("Alice", "Eve")},
	{id: "D11", tx: tx(ex("use", false, L("Charlie"), nil, L("Charlie"), nil, fe("fetch", L("Alice"), L("Bob"), L("Charlie")))),
		nodes: map[string]want{
			"use":   {I: L("Charlie"), W: L("Charlie")},
			"fetch": {I: L("Alice", "Charlie"), W: L("Alice", "Charlie")}},
		stepI: L("Charlie"), stepW: L("Alice", "Charlie")},
	{id: "D12", tx: tx(ex("accept", true, L("Alice"), L("Bob"), L("Bob"), nil, cr("agreement", L("Alice", "Bob"), nil))),
		nodes: map[string]want{
			"accept":    {I: L("Alice", "Bob"), W: L("Alice", "Bob")},
			"agreement": {I: L("Alice", "Bob"), W: L("Alice", "Bob")}},
		stepI: L("Alice", "Bob"), stepW: L("Alice", "Bob")},
	{id: "D13", tx: tx(ex("try", false, L("Alice"), nil, L("Alice"), nil,
		Node{ID: "rb", Kind: KindRollback, Children: []Node{cr("inner", L("Alice"), L("Bob"))}})),
		nodes: map[string]want{
			"try":   {I: L("Alice"), W: L("Alice")},
			"rb":    {W: L("Alice"), V: L("Alice"), U: L(CaseRollback)},
			"inner": {I: L("Alice", "Bob"), W: L("Alice", "Bob"), U: L(CaseRollback)}},
		stepI: L("Alice"), stepW: L("Alice", "Bob")},
	{id: "D14", tx: tx(ex("look", false, L("Alice"), nil, L("Alice"), nil,
		Node{ID: "lk", Kind: KindLookupByKey, KeyMaintainers: L("Bank")})),
		nodes: map[string]want{
			"look": {I: L("Alice"), W: L("Alice")},
			"lk":   {I: L("Bank"), W: L("Alice", "Bank"), V: L("Alice"), U: L(CaseKeyLookup)}},
		stepI: L("Alice"), stepW: L("Alice", "Bank")},
	{id: "D15", tx: tx(Node{ID: "iface", Kind: KindExercise, Interface: true, Signatories: L("Alice"),
		Actors: L("Alice"), ChoiceObservers: L("Bob"), Children: []Node{cr("made", L("Alice"), nil)}}),
		nodes: map[string]want{
			"iface": {I: L("Alice", "Bob"), W: L("Alice", "Bob"), U: L(CaseInterface)},
			"made":  {I: L("Alice"), W: L("Alice", "Bob"), V: L("Bob"), U: L(CaseInterface)}},
		stepI: L("Alice", "Bob"), stepW: L("Alice", "Bob")},
	{id: "D16", tx: tx(cr("one", L("Alice"), L("Bob")), cr("two", L("Charlie"), nil)),
		nodes: map[string]want{
			"one": {I: L("Alice", "Bob"), W: L("Alice", "Bob")},
			"two": {I: L("Charlie"), W: L("Charlie")}},
		stepI: L("Alice", "Bob", "Charlie"), stepW: L("Alice", "Bob", "Charlie")},
	{id: "D17", tx: tx(ex("e", true, L("Alice"), L("Bob"), L("Alice"), L("Alice", "Bob"))),
		nodes: map[string]want{"e": {I: L("Alice", "Bob"), W: L("Alice", "Bob")}},
		stepI: L("Alice", "Bob"), stepW: L("Alice", "Bob")},
	{id: "D18", tx: tx(ex("e", true, L("Alice", "Bob"), nil, L("Alice", "Bob"), nil)),
		nodes: map[string]want{"e": {I: L("Alice", "Bob"), W: L("Alice", "Bob")}},
		stepI: L("Alice", "Bob"), stepW: L("Alice", "Bob")},

	{id: "R01", tx: Tx{}, err: ErrInvalidTx},
	{id: "R02", tx: tx(cr("", L("Alice"), nil)), err: ErrInvalidNode},
	{id: "R03", tx: tx(cr("x", L("Alice"), nil), cr("x", L("Alice"), nil)), err: ErrInvalidNode},
	{id: "R04", tx: tx(Node{ID: "x", Kind: "archive", Signatories: L("Alice")}), err: ErrInvalidNode},
	{id: "R05", tx: tx(cr("x", nil, L("Bob"))), err: ErrInvalidNode},
	{id: "R06", tx: tx(Node{ID: "x", Kind: KindCreate, Signatories: L("Alice"), Children: []Node{cr("y", L("Alice"), nil)}}), err: ErrInvalidNode},
	{id: "R07", tx: tx(Node{ID: "x", Kind: KindCreate, Signatories: L("Alice"), Actors: L("Alice")}), err: ErrInvalidNode},
	{id: "R08", tx: tx(ex("x", true, L("Alice"), nil, nil, nil)), err: ErrInvalidNode},
	{id: "R09", tx: tx(ex("x", true, nil, nil, L("Alice"), nil)), err: ErrInvalidNode},
	{id: "R10", tx: tx(fe("x", L("Alice"), nil, nil)), err: ErrInvalidNode},
	{id: "R11", tx: tx(Node{ID: "x", Kind: KindFetch, Signatories: L("Alice"), Actors: L("Alice"), Children: []Node{cr("y", L("Alice"), nil)}}), err: ErrInvalidNode},
	{id: "R12", tx: tx(Node{ID: "x", Kind: KindFetch, Signatories: L("Alice"), Actors: L("Alice"), ChoiceObservers: L("Bob")}), err: ErrInvalidNode},
	{id: "R13", tx: tx(ex("e", false, L("Alice"), nil, L("Alice"), nil, Node{ID: "x", Kind: KindLookupByKey})), err: ErrInvalidNode},
	{id: "R14", tx: tx(ex("e", false, L("Alice"), nil, L("Alice"), nil, Node{ID: "x", Kind: KindRollback})), err: ErrInvalidNode},
	{id: "R15", tx: tx(Node{ID: "x", Kind: KindRollback, Children: []Node{cr("y", L("Alice"), nil)}}), err: ErrInvalidTx},
	{id: "R16", tx: tx(ex("e", false, L("Alice"), nil, L("Alice"), nil,
		Node{ID: "x", Kind: KindRollback, Signatories: L("Alice"), Children: []Node{cr("y", L("Alice"), nil)}})), err: ErrInvalidNode},
	{id: "R17", tx: tx(cr("x", L(""), nil)), err: ErrInvalidParty},
	{id: "R18", tx: tx(cr("x", L("Alice"), L("Bob", "Bob"))), err: ErrInvalidParty},
	{id: "R19", tx: tx(cr("x", L("Ali\nce"), nil)), err: ErrInvalidParty},
	{id: "R20", tx: deep(MaxDepth + 1), err: ErrTooLarge},
	{id: "R21", tx: wide(MaxNodes + 1), err: ErrTooLarge},
	{id: "R22", tx: tx(Node{ID: "x", Kind: KindCreate, Signatories: L("Alice"), Consuming: true}), err: ErrInvalidNode},
	{id: "R23", tx: tx(Node{ID: "x", Kind: KindFetch, Signatories: L("Alice"), Actors: L("Alice"), Interface: true}), err: ErrInvalidNode},
	{id: "R24", tx: tx(Node{ID: "x", Kind: KindCreate, Signatories: L("Alice"), KeyMaintainers: L("Alice")}), err: ErrInvalidNode},
	{id: "R25", tx: tx(ex("e", false, L("Alice"), nil, L("Alice"), parties("cobs", MaxParties+1))), err: ErrTooLarge},
	{id: "R26", tx: tx(cr("a", parties("p", MaxParties/2+1), nil), cr("b", parties("q", MaxParties/2), nil)), err: ErrTooLarge},
}

// parties returns n distinct party names prefix0 .. prefix(n-1).
func parties(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return out
}

// extraTwins are refusals that share a design-note row with another
// input: R19 also covers an overlong party, R07 choice observers.
var extraTwins = []oracleRow{
	{id: "R19b", tx: tx(cr("x", L(long), nil)), err: ErrInvalidParty},
	{id: "R07b", tx: tx(Node{ID: "x", Kind: KindCreate, Signatories: L("Alice"), ChoiceObservers: L("Bob")}), err: ErrInvalidNode},
}

func eq(a, b []string) bool { return slices.Equal(nonNil(a), nonNil(b)) }

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// checkRow runs one row under cfg and returns its mismatches.
func checkRow(r oracleRow, cfg config) []string {
	res, err := derive(r.tx, cfg)
	var bad []string
	if r.err != nil {
		if !errors.Is(err, r.err) {
			bad = append(bad, fmt.Sprintf("error = %v, want %v", err, r.err))
		}
		if len(res.Nodes) != 0 || res.RootInformees != nil || res.Witnesses != nil {
			bad = append(bad, "partial result returned with an error")
		}
		return bad
	}
	if err != nil {
		return []string{fmt.Sprintf("unexpected error %v", err)}
	}
	if len(res.Nodes) != len(r.nodes) {
		bad = append(bad, fmt.Sprintf("%d nodes, want %d", len(res.Nodes), len(r.nodes)))
	}
	for _, nr := range res.Nodes {
		w, ok := r.nodes[nr.ID]
		if !ok {
			bad = append(bad, "unexpected node "+nr.ID)
			continue
		}
		for _, c := range []struct {
			what      string
			got, want []string
		}{{"informees", nr.Informees, w.I}, {"witnesses", nr.Witnesses, w.W}, {"viaAncestor", nr.ViaAncestor, w.V}, {"unverified", nr.Unverified, w.U}} {
			if !eq(c.got, c.want) {
				bad = append(bad, fmt.Sprintf("%s %s = %v, want %v", nr.ID, c.what, c.got, c.want))
			}
		}
	}
	d := res.ReportDerived()
	if !eq(d.Informees, r.stepI) || !eq(d.Witnesses, r.stepW) {
		bad = append(bad, fmt.Sprintf("step = %v / %v, want %v / %v", d.Informees, d.Witnesses, r.stepI, r.stepW))
	}
	return bad
}

var defaultCfg = config{rules: rules, closure: true}

// TestOracle runs every row of the design-note table.
func TestOracle(t *testing.T) {
	for _, r := range append(slices.Clone(oracleRows), extraTwins...) {
		for _, m := range checkRow(r, defaultCfg) {
			t.Errorf("%s: %s", r.id, m)
		}
	}
}

var oracleRowIDRe = regexp.MustCompile(`(?m)^\| ([DR][0-9]{2}) \|`)

// TestOracleTableMatchesDesignNote keeps the written and tested tables
// in step: same ids, same order.
func TestOracleTableMatchesDesignNote(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "internal", "design", "m2-x2-derive-engine.md"))
	if err != nil {
		t.Fatal(err)
	}
	var inDoc, inTest []string
	for _, m := range oracleRowIDRe.FindAllStringSubmatch(string(b), -1) {
		inDoc = append(inDoc, m[1])
	}
	for _, r := range oracleRows {
		inTest = append(inTest, r.id)
	}
	if strings.Join(inDoc, ",") != strings.Join(inTest, ",") {
		t.Fatalf("design note rows %v != test rows %v", inDoc, inTest)
	}
}

// failingRows returns the ids of the D rows that fail under cfg.
func failingRows(cfg config) []string {
	var ids []string
	for _, r := range oracleRows {
		if r.err == nil && len(checkRow(r, cfg)) > 0 {
			ids = append(ids, r.id)
		}
	}
	return ids
}

// TestEveryRuleIsNeeded removes each rule in turn: some D row must fail.
func TestEveryRuleIsNeeded(t *testing.T) {
	if len(rules) != 9 {
		t.Fatalf("rule table has %d rows; update the design note and this test", len(rules))
	}
	for i := range rules {
		cut := slices.Delete(slices.Clone(rules), i, i+1)
		if ids := failingRows(config{rules: cut, closure: true}); len(ids) == 0 {
			t.Errorf("removing rule %s fails no oracle row", rules[i].name)
		}
	}
}

// TestWitnessClosureIsNeeded switches closure off: the closure rows fail.
func TestWitnessClosureIsNeeded(t *testing.T) {
	ids := failingRows(config{rules: rules, closure: false})
	for _, id := range []string{"D08", "D09", "D10"} {
		if !slices.Contains(ids, id) {
			t.Errorf("closure off: %s still passes (failing rows %v)", id, ids)
		}
	}
}

// TestMutatedRuleCanBeCaught widens rules beyond the SPEC: a rule that
// informs too many parties must be caught too.
func TestMutatedRuleCanBeCaught(t *testing.T) {
	widen := func(name string) []rule {
		out := slices.Clone(rules)
		for i, r := range out {
			if r.name == name {
				out[i].applies = func(n Node) bool { return n.Kind == KindExercise || n.Kind == KindFetch }
			}
		}
		return out
	}
	cases := []struct{ rule, row string }{
		{"exercise.consuming.observers", "D04"},
		{"exercise.consuming.observers", "D07"},
	}
	for _, c := range cases {
		ids := failingRows(config{rules: widen(c.rule), closure: true})
		if !slices.Contains(ids, c.row) {
			t.Errorf("widened %s: %s still passes", c.rule, c.row)
		}
	}
}

// TestOracleCheckerCanFail feeds checkRow wrong expectations.
func TestOracleCheckerCanFail(t *testing.T) {
	base := oracleRows[8] // D09
	if base.id != "D09" {
		t.Fatal("row order changed")
	}
	mut := func(f func(r *oracleRow)) oracleRow {
		r := base
		r.nodes = map[string]want{}
		for k, v := range base.nodes {
			r.nodes[k] = v
		}
		f(&r)
		return r
	}
	wrong := []oracleRow{
		mut(func(r *oracleRow) { w := r.nodes["iou"]; w.I = L("Bank"); r.nodes["iou"] = w }),
		mut(func(r *oracleRow) { w := r.nodes["iou"]; w.W = L("Bank", "Bob"); r.nodes["iou"] = w }),
		mut(func(r *oracleRow) { w := r.nodes["iou"]; w.V = nil; r.nodes["iou"] = w }),
		mut(func(r *oracleRow) { w := r.nodes["iou"]; w.U = L(CaseRollback); r.nodes["iou"] = w }),
		mut(func(r *oracleRow) { r.stepW = L("Alice", "Bank") }),
		mut(func(r *oracleRow) { r.err = ErrInvalidNode }),
		mut(func(r *oracleRow) { delete(r.nodes, "iou") }),
	}
	for i, r := range wrong {
		if len(checkRow(r, defaultCfg)) == 0 {
			t.Errorf("wrong expectation %d not reported", i)
		}
	}
}

// TestErrorsDoNotEchoInput marks every id and party of refused trees.
func TestErrorsDoNotEchoInput(t *testing.T) {
	const mark = "ZZMARKZZ"
	trees := []Tx{
		tx(cr(mark, nil, L(mark))),
		tx(cr(mark, L(mark), L(mark+"b", mark+"b"))),
		tx(cr(mark, L(mark), nil), cr(mark, L(mark), nil)),
		tx(Node{ID: mark, Kind: Kind(mark), Signatories: L(mark)}),
		tx(ex(mark, true, L(mark), nil, nil, nil)),
		tx(cr(mark, L(mark+"\x00"), nil)),
	}
	for i, tr := range trees {
		_, err := Derive(tr)
		if err == nil {
			t.Fatalf("tree %d accepted", i)
		}
		if strings.Contains(err.Error(), mark) {
			t.Errorf("tree %d: error echoes input: %q", i, err)
		}
	}
}

// TestRefusalHasNoPartialResult: every R row yields an empty Result
// (checked inside checkRow); this pins it for the public entry point.
func TestRefusalHasNoPartialResult(t *testing.T) {
	for _, r := range oracleRows {
		if r.err == nil {
			continue
		}
		res, err := Derive(r.tx)
		if err == nil || len(res.Nodes) != 0 || res.Witnesses != nil || res.RootInformees != nil {
			t.Errorf("%s: err=%v, result=%+v", r.id, err, res)
		}
	}
}

// TestLimitsAreInclusive: exactly MaxDepth and MaxNodes are accepted,
// the twins of R20 and R21.
func TestLimitsAreInclusive(t *testing.T) {
	if _, err := Derive(deep(MaxDepth)); err != nil {
		t.Errorf("depth %d: %v", MaxDepth, err)
	}
	if _, err := Derive(wide(MaxNodes)); err != nil {
		t.Errorf("%d nodes: %v", MaxNodes, err)
	}
}

// TestResultDoesNotAliasInput: changing the input after Derive does not
// change the result.
func TestResultDoesNotAliasInput(t *testing.T) {
	sig := L("Alice")
	in := tx(cr("c", sig, nil))
	res, err := Derive(in)
	if err != nil {
		t.Fatal(err)
	}
	sig[0] = "Mallory"
	if res.Nodes[0].Informees[0] != "Alice" || res.ReportDerived().Informees[0] != "Alice" {
		t.Fatalf("result aliases input: %+v", res)
	}
}

// TestMaxPartiesIsInclusive is the passing twin of R25 and R26:
// exactly MaxParties parties, in one list or spread over nodes, are
// accepted.
func TestMaxPartiesIsInclusive(t *testing.T) {
	if _, err := Derive(tx(ex("e", false, L("cobs0"), nil, L("cobs0"), parties("cobs", MaxParties)))); err != nil {
		t.Errorf("one list of %d parties: %v", MaxParties, err)
	}
	if _, err := Derive(tx(cr("a", parties("p", MaxParties/2), nil), cr("b", parties("q", MaxParties/2), nil))); err != nil {
		t.Errorf("%d distinct parties over two nodes: %v", MaxParties, err)
	}
}

// TestMaxPartiesRefusesBeforeWork: the PR #303 review input (400
// choice observers on a root with 9,999 children) is refused, and a
// list far larger than the cap is refused without its entries being
// examined: an empty string at the end of the list would be
// ErrInvalidParty if the entries were checked first.
func TestMaxPartiesRefusesBeforeWork(t *testing.T) {
	kids := make([]Node, MaxNodes-1)
	for i := range kids {
		kids[i] = cr(fmt.Sprintf("c%d", i), L("Alice"), nil)
	}
	_, err := Derive(tx(ex("root", false, L("Alice"), nil, L("Alice"), parties("o", 400), kids...)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("400 choice observers x 9,999 children: err = %v, want ErrTooLarge", err)
	}
	huge := append(parties("h", 100000), "")
	if _, err := Derive(tx(cr("x", huge, nil))); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized list: err = %v, want ErrTooLarge before the entries are checked", err)
	}
}

// TestMaxPartiesBoundsWork runs the worst case the caps allow for
// witness closure (MaxParties choice observers on a root with
// MaxNodes-1 children) and requires it to stay well under the
// measured pre-cap cost (about 567 MB). The bound is generous so the
// test is not flaky on a slow CI runner; it exists to catch a change
// that removes or raises the cap without re-measuring.
func TestMaxPartiesBoundsWork(t *testing.T) {
	if testing.Short() {
		t.Skip("allocation measurement skipped in -short mode")
	}
	kids := make([]Node, MaxNodes-1)
	for i := range kids {
		kids[i] = cr(fmt.Sprintf("c%d", i), L("cobs0"), nil)
	}
	in := tx(ex("root", false, L("cobs0"), nil, L("cobs0"), parties("cobs", MaxParties), kids...))
	var res Result
	var err error
	allocs := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			res, err = Derive(in)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(res.Nodes[1].Witnesses); got != MaxParties {
		t.Fatalf("child witnesses = %d, want %d", got, MaxParties)
	}
	const maxBytes = 128 << 20
	if b := allocs.AllocedBytesPerOp(); b > maxBytes {
		t.Fatalf("worst case allocates %d bytes per Derive, want <= %d", b, maxBytes)
	}
	t.Logf("worst case: %d bytes, %d allocs, %s per Derive", allocs.AllocedBytesPerOp(), allocs.AllocsPerOp(), allocs.T/time.Duration(max(allocs.N, 1)))
}
