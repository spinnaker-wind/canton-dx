// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package fromprepared

// Tests of the prepared-tree mapping and builder (M3 S10, issue #313;
// design note docs/design/m3-s10-steps-derived.md sections 3, 4 and 7).
// Every expected value below is written from the SPEC and the corpus
// Daml templates, not from the code's output. Each rejecting row of the
// mapping is a one-change twin of the accepted C-03 tree.

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
)

const pkgID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// create builds a prepared create node of template entity in module C03.
func create(entity string, sigs, stakeholders []string) *prepared.Node {
	return &prepared.Node{ID: "n-" + entity, Kind: "create", PackageName: "c03", TemplateID: pkgID + ":C03:" + entity,
		Signatories: sigs, Stakeholders: stakeholders, Children: []*prepared.Node{}}
}

// exercise builds a prepared exercise node.
func exercise(entity, choice string, consuming bool, sigs, stakeholders, acting, cobs []string, kids ...*prepared.Node) *prepared.Node {
	return &prepared.Node{ID: "n-" + choice, Kind: "exercise", PackageName: "c03", TemplateID: pkgID + ":C03:" + entity, Choice: choice, Consuming: consuming,
		Signatories: sigs, Stakeholders: stakeholders, ActingParties: acting, ChoiceObservers: cobs, Children: kids}
}

// c03Tree is C-03 spawn-child: non-consuming SpawnChild (sig Alice, act
// Alice, choice observer Bob) with a child create (sig Alice).
func c03Tree() *prepared.Tree {
	return &prepared.Tree{Roots: []*prepared.Node{
		exercise("Parent", "SpawnChild", false, []string{"A"}, []string{"A"}, []string{"A"}, []string{"B"}, create("Child", []string{"A"}, []string{"A"})),
	}}
}

// c03Events are the committed events of the same transaction.
func c03Events() []Committed {
	return []Committed{
		{Created: false, NodeID: 0, LastDescendantNodeID: 1, TemplateID: pkgID + ":C03:Parent", PackageName: "c03", Choice: "SpawnChild", ActingParties: []string{"A"}},
		{Created: true, NodeID: 1, LastDescendantNodeID: 1, TemplateID: pkgID + ":C03:Child", PackageName: "c03", Signatories: []string{"A"}, Observers: []string{}, HasStakeholders: true},
	}
}

var ident = func(p string) string { return p }

// TestMappingAccepts is the passing twin of every rejecting row: the
// C-03 tree maps, in any order of the committed events, and a mapped
// node takes its committed node id.
func TestMappingAccepts(t *testing.T) {
	ids, err := Map(c03Tree(), c03Events())
	if err != nil || len(ids) != 2 {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	rev := c03Events()
	slices.Reverse(rev)
	if _, err := Map(c03Tree(), rev); err != nil {
		t.Fatalf("committed events in another order: %v", err)
	}
	tr, err := Build(c03Tree(), c03Events(), ident, Options{})
	if err != nil || tr.Report.Roots[0].ID != "0" || tr.Report.Roots[0].Children[0].ID != "1" {
		t.Fatalf("ids: %+v %v", tr.Report.Roots, err)
	}
}

// TestOracleMapping covers rows M06 to M09 of the design note: every
// way the two trees can differ is ErrUnmapped with its rule number, and
// nothing is ever a pass by default.
func TestOracleMapping(t *testing.T) {
	cases := []struct {
		name string
		rule int
		edit func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed)
	}{
		{"M06 extra committed node", 0, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			return t, append(c, Committed{Created: true, NodeID: 2, LastDescendantNodeID: 2, TemplateID: pkgID + ":C03:Child", Signatories: []string{"A"}, HasStakeholders: true})
		}},
		{"M07 extra prepared node", 0, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			t.Roots = append(t.Roots, create("Child", []string{"A"}, []string{"A"}))
			return t, c
		}},
		{"M08 rule 1 kind", 1, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[1].Created = false
			return t, c
		}},
		{"M08 rule 2 template", 2, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[1].TemplateID = pkgID + ":C03:Other"
			return t, c
		}},
		{"M08 rule 2 unreadable template", 2, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[1].TemplateID = "not-a-template"
			return t, c
		}},
		{"M08 rule 2 package name", 2, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[0].PackageName = "other"
			return t, c
		}},
		{"M08 rule 3 parent (child committed as a second root)", 3, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[0].LastDescendantNodeID = 0
			return t, c
		}},
		{"M08 rule 4 choice", 4, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[0].Choice = "Other"
			return t, c
		}},
		{"M08 rule 4 consuming", 4, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[0].Consuming = true
			return t, c
		}},
		{"M08 rule 4 interface", 4, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[0].Interface = true
			return t, c
		}},
		{"M08 rule 4 acting parties", 4, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[0].ActingParties = []string{"A", "B"}
			return t, c
		}},
		{"M08 rule 5 signatories", 5, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[1].Signatories = []string{"B"}
			return t, c
		}},
		{"M08 rule 5 observers", 5, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[1].Observers = []string{"B"}
			return t, c
		}},
		{"M08 rule 5 stakeholder lists missing (fail closed)", 5, func(t *prepared.Tree, c []Committed) (*prepared.Tree, []Committed) {
			c[1].HasStakeholders = false
			return t, c
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, cs := tc.edit(c03Tree(), c03Events())
			_, err := Map(tr, cs)
			if !errors.Is(err, ErrUnmapped) {
				t.Fatalf("err = %v, want ErrUnmapped", err)
			}
			if want := "rule " + string(rune('0'+tc.rule)); !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %q, want it to name %q", err, want)
			}
			if _, err := Build(tr, cs, ident, Options{}); !errors.Is(err, ErrUnmapped) {
				t.Fatalf("Build did not refuse: %v", err)
			}
		})
	}
	if _, err := Map(nil, c03Events()); !errors.Is(err, ErrNoTree) {
		t.Fatalf("nil tree: %v", err)
	}
	if _, err := Map(&prepared.Tree{}, nil); !errors.Is(err, ErrNoTree) {
		t.Fatalf("empty tree: %v", err)
	}
}

// TestContractIDsAreNotCompared: a contract created in the same
// transaction has a local id when prepared and a suffixed one when
// committed, so the mapping must not look at ids (design note section 4).
func TestContractIDsAreNotCompared(t *testing.T) {
	tr := c03Tree()
	tr.Roots[0].ContractID = "00local"
	tr.Roots[0].Children[0].ContractID = "00local2"
	if _, err := Map(tr, c03Events()); err != nil {
		t.Fatal(err)
	}
}

// TestMappingIgnoresPreparedNodeIDs is the second half of row M14: the
// prepared node_id strings do not decide the mapping or the result.
func TestMappingIgnoresPreparedNodeIDs(t *testing.T) {
	a, err := Build(c03Tree(), c03Events(), ident, Options{})
	if err != nil {
		t.Fatal(err)
	}
	renamed := c03Tree()
	renamed.Roots[0].ID = "zzz"
	renamed.Roots[0].Children[0].ID = "aaa"
	b, err := Build(renamed, c03Events(), ident, Options{})
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("renaming prepared node ids changed the result: %v\n%+v\n%+v", err, a, b)
	}
}

// TestRollbackAndFetchAreSkipped is row M09: a fetch, a rollback and the
// create inside it have no committed counterpart and are skipped by the
// mapping; the report tree keeps them; the comparison tree drops the
// fetch and keeps the rollback while it still has a child.
func TestRollbackAndFetchAreSkipped(t *testing.T) {
	inner := create("Child", []string{"A"}, []string{"A", "B"})
	inner.InRollback = true
	fetch := &prepared.Node{ID: "f", Kind: "fetch", PackageName: "c03", TemplateID: pkgID + ":C03:Target", Signatories: []string{"A"}, Stakeholders: []string{"A", "B"}, ActingParties: []string{"C"}, Children: []*prepared.Node{}}
	rb := &prepared.Node{ID: "rb", Kind: "rollback", Children: []*prepared.Node{inner}}
	onlyFetchRb := &prepared.Node{ID: "rb2", Kind: "rollback", Children: []*prepared.Node{func() *prepared.Node {
		f := *fetch
		f.InRollback = true
		return &f
	}()}}
	root := exercise("Parent", "Go", false, []string{"A"}, []string{"A"}, []string{"A"}, nil, fetch, rb, onlyFetchRb)
	tree := &prepared.Tree{Roots: []*prepared.Node{root}}
	cs := []Committed{{Created: false, NodeID: 0, LastDescendantNodeID: 0, TemplateID: pkgID + ":C03:Parent", Choice: "Go", ActingParties: []string{"A"}}}
	tr, err := Build(tree, cs, ident, Options{})
	if err != nil {
		t.Fatal(err)
	}
	kinds := func(n derive.Node) []derive.Kind {
		var k []derive.Kind
		for _, c := range n.Children {
			k = append(k, c.Kind)
		}
		return k
	}
	if got := kinds(tr.Report.Roots[0]); !slices.Equal(got, []derive.Kind{derive.KindFetch, derive.KindRollback, derive.KindRollback}) {
		t.Fatalf("report tree children %v", got)
	}
	if got := kinds(tr.Compare.Roots[0]); !slices.Equal(got, []derive.Kind{derive.KindRollback}) {
		t.Fatalf("comparison tree children %v, want one rollback (the fetch and the fetch-only rollback are dropped)", got)
	}
	// Both trees must be accepted by the derive engine, and the rolled
	// back create must be C-08 unverified.
	res, err := derive.Derive(tr.Compare)
	if err != nil {
		t.Fatal(err)
	}
	last := res.Nodes[len(res.Nodes)-1]
	if last.Kind != derive.KindCreate || !slices.Equal(last.Unverified, []string{derive.CaseRollback}) {
		t.Fatalf("inner create = %+v", last)
	}
	if _, err := derive.Derive(tr.Report); err != nil {
		t.Fatal(err)
	}
	// Non-mapped nodes take p<pre-order index>.
	if id := tr.Report.Roots[0].Children[0].ID; id != "p1" {
		t.Fatalf("fetch id = %q, want p1", id)
	}
}

// TestBuildTrees is the section 3 table: which proto fields feed which
// derive.Node field, for C-03 (create, exercise) and a C-04 style fetch
// and key query. Expected values are the SPEC section 5 informee sets.
func TestBuildTrees(t *testing.T) {
	tr, err := Build(c03Tree(), c03Events(), ident, Options{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := derive.Derive(tr.Compare)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.RootInformees, []string{"A", "B"}) || !slices.Equal(res.Witnesses, []string{"A", "B"}) {
		t.Fatalf("C-03 spawn-child: informees %v witnesses %v, want [A B] [A B]", res.RootInformees, res.Witnesses)
	}
	if tr.Templates["0"].ID != pkgID+":C03:Parent" || tr.Templates["1"].PackageName != "c03" {
		t.Fatalf("templates %+v", tr.Templates)
	}
	// The mutation option removes the choice observers.
	cut, err := Build(c03Tree(), c03Events(), ident, Options{DropChoiceObservers: true})
	if err != nil {
		t.Fatal(err)
	}
	res, _ = derive.Derive(cut.Compare)
	if !slices.Equal(res.RootInformees, []string{"A"}) {
		t.Fatalf("without choice observers informees %v, want [A]", res.RootInformees)
	}
	// Party names pass through the mapping function, sorted and without repeats.
	sym, err := Build(c03Tree(), c03Events(), func(p string) string { return "S" + p }, Options{})
	if err != nil || !slices.Equal(sym.Report.Roots[0].ChoiceObservers, []string{"SB"}) {
		t.Fatalf("symbolic build: %+v %v", sym.Report.Roots[0], err)
	}
	// A key query contributes its maintainers only.
	q := &prepared.Node{ID: "q", Kind: "query_by_key", PackageName: "c03", TemplateID: pkgID + ":C03:Keyed", KeyMaintainers: []string{"A"}, Children: []*prepared.Node{}}
	root := exercise("Parent", "Go", false, []string{"A"}, []string{"A"}, []string{"A"}, nil, q)
	kt, err := Build(&prepared.Tree{Roots: []*prepared.Node{root}}, []Committed{{NodeID: 0, LastDescendantNodeID: 0, TemplateID: pkgID + ":C03:Parent", Choice: "Go", ActingParties: []string{"A"}}}, ident, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if k := kt.Compare.Roots[0].Children[0]; k.Kind != derive.KindLookupByKey || !slices.Equal(k.KeyMaintainers, []string{"A"}) || len(k.Signatories) != 0 {
		t.Fatalf("key query node %+v", k)
	}
}

// allowedNodeFields and allowedTreeFields are the declared proto-derived
// fields the builder may read (design note section 3). Everything else on
// prepared.Node and prepared.Tree is forbidden.
var (
	allowedNodeFields = []string{"Kind", "PackageName", "TemplateID", "InterfaceID", "Choice", "Consuming", "Signatories", "Stakeholders",
		"ActingParties", "ChoiceObservers", "KeyMaintainers", "InRollback", "ByKey", "QueryExhaustive", "QueryFound", "Children"}
	allowedTreeFields = []string{"Roots"}
)

// forbiddenSelectors parses Go source and returns every selector
// expression X.Sel whose Sel is a prepared.Node or prepared.Tree field
// name that is not allowed, plus any use of a participant-computed list
// or observation name.
func forbiddenSelectors(t *testing.T, src string) []string {
	t.Helper()
	forbidden := map[string]bool{}
	for _, ty := range []struct {
		v       any
		allowed []string
	}{{prepared.Node{}, allowedNodeFields}, {prepared.Tree{}, allowedTreeFields}} {
		rt := reflect.TypeOf(ty.v)
		for i := 0; i < rt.NumField(); i++ {
			if n := rt.Field(i).Name; !slices.Contains(ty.allowed, n) {
				forbidden[n] = true
			}
		}
	}
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	// banned names participant-computed or observed data; they are looked
	// for in identifiers and string literals, not in comments.
	banned := []string{"witnessParties", "WitnessParties", "observedBy", "Projections"}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if forbidden[x.Sel.Name] {
				out = append(out, x.Sel.Name)
			}
		case *ast.Ident:
			if slices.Contains(banned, x.Name) {
				out = append(out, x.Name)
			}
		case *ast.BasicLit:
			for _, b := range banned {
				if x.Kind == token.STRING && strings.Contains(x.Value, b) {
					out = append(out, b)
				}
			}
		}
		return true
	})
	return out
}

// TestDeclaredFieldsOnly is row M16: the builder reads only declared
// fields of the decoded prepared tree. It scans this package's own
// source with go/ast. The failing twins are sources that read a
// forbidden field or a participant-computed list; the scanner must flag
// each.
func TestDeclaredFieldsOnly(t *testing.T) {
	b, err := readSource("fromprepared.go")
	if err != nil {
		t.Fatal(err)
	}
	if bad := forbiddenSelectors(t, b); len(bad) != 0 {
		t.Fatalf("fromprepared.go reads fields outside the declared set: %v", bad)
	}
	for _, twin := range []string{
		"package x\nfunc f(n *prepared.Node) string { return n.ContractID }",
		"package x\nfunc f(n *prepared.Node) string { return n.LFVersion }",
		"package x\nfunc f(t *prepared.Tree) string { return t.CommandID }",
		"package x\nvar witnessParties = 1",
	} {
		if len(forbiddenSelectors(t, twin)) == 0 {
			t.Errorf("the scanner missed: %s", twin)
		}
	}
}
