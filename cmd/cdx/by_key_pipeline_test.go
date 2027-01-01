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

func TestC07VerdictsThroughPreparedPipeline(t *testing.T) {
	const c07 = "inconclusive/UNVERIFIED-SEMANTICS:C-07"
	cases := []struct {
		name   string
		entity string
		change func(p *prepared.Node)
		want   string
	}{
		{
			name:   "decided fetch by key with valid maintainers",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
					KeyMaintainers: []string{"Alice::1"}, ByKey: true, Children: []*prepared.Node{},
				})
			},
			want: "pass/",
		},
		{
			name:   "decided exercise by key with valid maintainers",
			entity: "Watchable",
			change: func(p *prepared.Node) {
				p.KeyMaintainers = []string{"Alice::1"}
				p.ByKey = true
			},
			want: "pass/",
		},
		{
			name:   "decided exhaustive negative query_by_key",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "q", Kind: "query_by_key", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					KeyMaintainers: []string{"Alice::1"}, QueryExhaustive: true, QueryFound: false, Children: []*prepared.Node{},
				})
			},
			want: "pass/",
		},
		{
			name:   "decided exhaustive positive query_by_key",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "q", Kind: "query_by_key", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					KeyMaintainers: []string{"Alice::1"}, QueryExhaustive: true, QueryFound: true, Children: []*prepared.Node{},
				})
			},
			want: "pass/",
		},
		{
			// A non-exhaustive QueryByKey that found a contract informs only the
			// key maintainers, so a not_visible assertion by another party passes.
			name:   "decided non-exhaustive positive query_by_key",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "q", Kind: "query_by_key", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					KeyMaintainers: []string{"Alice::1"}, QueryExhaustive: false, QueryFound: true, Children: []*prepared.Node{},
				})
			},
			want: "pass/",
		},
		{
			// Canton 3.7.4: QueryByKey informs only the key maintainers
			// (Node.scala:315), but Canton cannot produce a recorded QueryByKey
			// with an empty non-exhaustive result: SBuiltinFun.scala:2461-2470
			// rejects n < 1 in the query builtin, and
			// ContractStateMachine.scala:584-587 rejects that result. In SDK
			// 3.7.4 the library lookupNByKey (daml-stdlib 3.7.3,
			// DA.Internal.Template.Functions.daml lines 231-239) returns [] for
			// n = 0 without querying the ledger or recording a node. It returns
			// the same list whether or not the key exists, so the absent node
			// hides no disclosure. cdx keeps a hand-built payload fail-closed.
			name:   "non-exhaustive query_by_key stays C-07",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "q", Kind: "query_by_key", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					KeyMaintainers: []string{"Alice::1"}, QueryExhaustive: false, QueryFound: false, Children: []*prepared.Node{},
				})
			},
			want: c07,
		},
		{
			name:   "fetch with by_key unset and maintainer outside signatories stays C-07",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
					KeyMaintainers: []string{"Bob::1"}, ByKey: false, Children: []*prepared.Node{},
				})
			},
			want: c07,
		},
		// The remaining C-07 shapes below are pinned without changing any
		// verdict. Canton 3.7.4 rejects created contracts whose maintainers
		// are not signatories (AuthorizationChecker.scala:82-93), and its
		// internal coder requires the same for fetches (TransactionCoder.scala:223).
		// Empty maintainers fail on create (SBuiltinFun.scala:1550-1557) and
		// when fetching or looking up by key (SBuiltinFun.scala:2522-2529).
		{
			name:   "fetch by key with no key remains fail-closed",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
					KeyMaintainers: nil, ByKey: true, Children: []*prepared.Node{},
				})
			},
			want: c07,
		},
		{
			name:   "fetch by key with non-signatory maintainer remains fail-closed",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
					KeyMaintainers: []string{"Bob::1"}, ByKey: true, Children: []*prepared.Node{},
				})
			},
			want: c07,
		},
		{
			name:   "fetch by key with mixed maintainers remains fail-closed",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
					KeyMaintainers: []string{"Alice::1", "Bob::1"}, ByKey: true, Children: []*prepared.Node{},
				})
			},
			want: c07,
		},
		{
			name:   "fetch by id with non-signatory maintainer remains fail-closed",
			entity: "Other",
			change: func(p *prepared.Node) {
				p.Children = append(p.Children, &prepared.Node{
					ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
					Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
					KeyMaintainers: []string{"Bob::1"}, ByKey: false, Children: []*prepared.Node{},
				})
			},
			want: c07,
		},
		{
			name:   "exercise by key with no key remains fail-closed",
			entity: "Watchable",
			change: func(p *prepared.Node) {
				p.KeyMaintainers = nil
				p.ByKey = true
			},
			want: c07,
		},
		{
			name:   "exercise by key with non-signatory maintainer remains fail-closed",
			entity: "Watchable",
			change: func(p *prepared.Node) {
				p.KeyMaintainers = []string{"Bob::1"}
				p.ByKey = true
			},
			want: c07,
		},
		{
			name:   "exercise by key with mixed maintainers remains fail-closed",
			entity: "Watchable",
			change: func(p *prepared.Node) {
				p.KeyMaintainers = []string{"Alice::1", "Bob::1"}
				p.ByKey = true
			},
			want: c07,
		},
		{
			name:   "exercise by id with non-signatory maintainer remains fail-closed",
			entity: "Watchable",
			change: func(p *prepared.Node) {
				p.KeyMaintainers = []string{"Bob::1"}
				p.ByKey = false
			},
			want: c07,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc, rep := c02Fixture(truthfulCobs)
			c.change(rep.Records[1].Prepare.Tree.Roots[0])
			ref := "C02:" + c.entity
			doc.Steps[1].Expect = &scenario.Expect{NotVisible: []scenario.PartyTemplates{{Party: "Dave", Templates: []string{ref}}}}
			id := "ping.expect.not_visible[Dave][" + ref + "]"
			if got := outcomes(evalFixture(t, doc, rep, evidenceFull))[id]; c.want == c07 && strings.HasPrefix(got, "pass") {
				t.Errorf("%s = %q; a remaining C-07 shape must never pass", id, got)
			}
			if got := outcomes(evalFixture(t, doc, rep, evidenceFull))[id]; got != c.want {
				t.Errorf("%s = %q, want %q", id, got, c.want)
			}
		})
	}
}

func TestFetchWitnessBlocksAbsencePassThroughPipeline(t *testing.T) {
	for _, byKey := range []bool{false, true} {
		name := "by id"
		if byKey {
			name = "by key"
		}
		t.Run(name, func(t *testing.T) {
			doc, rep := c02Fixture(truthfulCobs)
			p := rep.Records[1].Prepare.Tree.Roots[0]
			f := &prepared.Node{ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
				Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
				ByKey: byKey, Children: []*prepared.Node{}}
			if byKey {
				f.KeyMaintainers = []string{"Alice::1"}
			}
			p.Children = append(p.Children, f)
			doc.Steps[1].Expect = &scenario.Expect{NotVisible: []scenario.PartyTemplates{{Party: "Alice", Templates: []string{"C02:Other"}}, {Party: "Dave", Templates: []string{"C02:Other"}}}}
			got := outcomes(evalFixture(t, doc, rep, evidenceFull))
			if w := "fail/" + evaluate.ReasonModelProvenPresent; got["ping.expect.not_visible[Alice][C02:Other]"] != w {
				t.Errorf("Alice = %q, want %q", got["ping.expect.not_visible[Alice][C02:Other]"], w)
			}
			if w := "pass/"; got["ping.expect.not_visible[Dave][C02:Other]"] != w {
				t.Errorf("Dave = %q, want %q", got["ping.expect.not_visible[Dave][C02:Other]"], w)
			}
		})
	}
}
