// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// The production bridge carries why a fetch is incomplete, so the
// evaluator keeps an omitted maintainer inconclusive even after the
// earlier KeyFetches guard is removed from the input.
func TestBridgeCarriesC07FetchReason(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	p := rep.Records[1].Prepare.Tree.Roots[0]
	p.Children = append(p.Children, &prepared.Node{
		ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
		Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
		ByKey: true, KeyMaintainers: []string{"Dave::1"}, Children: []*prepared.Node{},
	})
	doc.Steps[1].Expect = &scenario.Expect{NotVisible: []scenario.PartyTemplates{
		{Party: "Dave", Templates: []string{"C02:Other"}},
	}}
	in, err := buildInput(doc, rep, evidenceFull)
	if err != nil {
		t.Fatal(err)
	}
	d := in.Steps[1].Evidence.Derived
	if d == nil || len(d.Fetches) != 1 {
		t.Fatalf("derived = %+v, want one carried fetch", d)
	}
	f := d.Fetches[0]
	if !f.Incomplete || !slices.Equal(f.IncompleteCases, []string{"C-07"}) {
		t.Fatalf("fetch = %+v, want incomplete C-07", f)
	}
	if slices.Contains(f.Witnesses, "Dave") {
		t.Fatalf("witnesses = %v, want Dave omitted", f.Witnesses)
	}
	d.KeyFetches = nil
	res, err := evaluate.Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	id := "ping.expect.not_visible[Dave][C02:Other]"
	if got, want := outcomes(res)[id], "inconclusive/"+evaluate.ReasonDerivedMismatch; got != want {
		t.Errorf("%s = %q, want %q", id, got, want)
	}
}
