// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package fromprepared

// by_key_test.go: the builder carries the prepared by_key flag of Fetch and
// Exercise nodes into derive.Node.ByKey. Written before the implementation.

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
)

func TestBuildCarriesByKey(t *testing.T) {
	fetch := func(id string, byKey bool) *prepared.Node {
		return &prepared.Node{ID: id, Kind: "fetch", PackageName: "c03", TemplateID: pkgID + ":C03:Target",
			Signatories: []string{"A"}, Stakeholders: []string{"A", "B"}, ActingParties: []string{"C"}, ByKey: byKey, Children: []*prepared.Node{}}
	}
	ex := exercise("Parent", "Go", false, []string{"A"}, []string{"A"}, []string{"A"}, nil, fetch("f1", true), fetch("f2", false))
	ex.ByKey = true
	plain := exercise("Parent", "Go", false, []string{"A"}, []string{"A"}, []string{"A"}, nil)
	cs := []Committed{
		{NodeID: 0, LastDescendantNodeID: 0, TemplateID: pkgID + ":C03:Parent", Choice: "Go", ActingParties: []string{"A"}},
		{NodeID: 1, LastDescendantNodeID: 1, TemplateID: pkgID + ":C03:Parent", Choice: "Go", ActingParties: []string{"A"}},
	}
	tr, err := Build(&prepared.Tree{Roots: []*prepared.Node{ex, plain}}, cs, ident, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	var walk func(ns []derive.Node)
	walk = func(ns []derive.Node) {
		for _, n := range ns {
			got[n.ID] = n.ByKey
			walk(n.Children)
		}
	}
	walk(tr.Report.Roots)
	// Report ids are pre-order: 0 exercise by key, 1 fetch by key, 2 plain fetch, 3 plain exercise.
	for id, w := range map[string]bool{"0": true, "1": true, "2": false, "3": false} {
		if g, ok := got[id]; !ok || g != w {
			t.Errorf("report node %s: ByKey = %t (present %t), want %t", id, g, ok, w)
		}
	}
}
