// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Tests through the production bridge from a prepared transaction to the
// assertion evaluator. The evaluator reads the comparison tree, which drops
// every fetch node (decision D-3), so these tests check that a committed
// fetch by key still reaches the evaluator as C-07.

import (
	"sort"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

func TestByKeyPipelineReachesEvaluator(t *testing.T) {
	type tcase struct {
		name   string
		entity string
		change func(p *prepared.Node)
		want   string
	}
	fetch := func(p *prepared.Node, entity string, byKey bool) *prepared.Node {
		return &prepared.Node{ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:" + entity,
			Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
			ByKey: byKey, Children: []*prepared.Node{}}
	}
	addFetch := func(entity string, byKey, rolled bool) func(p *prepared.Node) {
		return func(p *prepared.Node) {
			f := fetch(p, entity, byKey)
			if rolled {
				f.InRollback = true
				p.Children = append(p.Children, &prepared.Node{ID: "r", Kind: "rollback", Children: []*prepared.Node{f}})
				return
			}
			p.Children = append(p.Children, f)
		}
	}
	const c07 = "inconclusive/UNVERIFIED-SEMANTICS:C-07"
	cases := []tcase{
		{"fetch by key, same template", "Watchable", addFetch("Watchable", true, false), c07},
		{"fetch by key, other template", "Other", addFetch("Other", true, false), c07},
		{"plain fetch", "Watchable", addFetch("Watchable", false, false), "pass/"},
		{"rolled-back fetch by key", "Watchable", addFetch("Watchable", true, true), "pass/"},
		{"rolled-back fetch by key, other template", "Other", addFetch("Other", true, true), "pass/"},
		{"exercise by key", "Watchable", func(p *prepared.Node) { p.ByKey = true }, c07},
		{"plain exercise", "Watchable", func(p *prepared.Node) {}, "pass/"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc, rep := c02Fixture(truthfulCobs)
			c.change(rep.Records[1].Prepare.Tree.Roots[0])
			ref := "C02:" + c.entity
			doc.Steps[1].Expect = &scenario.Expect{NotVisible: []scenario.PartyTemplates{{Party: "Dave", Templates: []string{ref}}}}
			id := "ping.expect.not_visible[Dave][" + ref + "]"
			if got := outcomes(evalFixture(t, doc, rep, evidenceFull))[id]; got != c.want {
				t.Errorf("%s = %q, want %q", id, got, c.want)
			}
		})
	}
}

func TestByKeyPipelineMatrixKeepsFetchedTemplate(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	p := rep.Records[1].Prepare.Tree.Roots[0]
	p.Children = append(p.Children, &prepared.Node{ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
		Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
		ByKey: true, Children: []*prepared.Node{}})
	in, err := buildInput(doc, rep, evidenceFull)
	if err != nil {
		t.Fatal(err)
	}
	g, err := evaluate.BuildGrid(in, doc.Parties)
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	found := false
	for _, st := range g.Steps {
		for _, row := range st.Rows {
			rows = append(rows, st.ID+":"+row.Template)
			if st.ID == "ping" && row.Template == "C02:Other" {
				found = true
				for _, cell := range row.Cells {
					if len(cell.Derived.Unverified) != 1 || cell.Derived.Unverified[0] != "C-07" {
						t.Errorf("matrix cell %+v: want C-07", cell.Derived)
					}
				}
			}
		}
	}
	sort.Strings(rows)
	if !found {
		t.Errorf("matrix has no row for the template fetched by key; rows: %s", strings.Join(rows, ", "))
	}
}
