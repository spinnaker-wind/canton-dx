// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Through the production bridge: one complete committed fetch and one
// carried fetch whose template cannot be matched to a package-qualified
// assertion, on the same template. The unmatched fetch has a known
// witness list, so only the parties it names stay inconclusive.

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

func TestIncompleteCarriedFetchIsPerPartyThroughPipeline(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	p := rep.Records[1].Prepare.Tree.Roots[0]
	complete := &prepared.Node{ID: "f", Kind: "fetch", PackageName: p.PackageName, TemplateID: c02Pkg + ":C02:Other",
		Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"},
		Children: []*prepared.Node{}}
	// No package name: a "#c02:C02:Other" assertion cannot tell whether
	// this fetch is that template. Its witnesses are Dave, the acting
	// party, and Alice, the signatory.
	unmatched := &prepared.Node{ID: "g", Kind: "fetch", PackageName: "", TemplateID: c02Pkg + ":C02:Other",
		Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Dave::1"},
		Children: []*prepared.Node{}}
	p.Children = append(p.Children, complete, unmatched)
	ref := "#c02:C02:Other"
	doc.Steps[1].Expect = &scenario.Expect{NotVisible: []scenario.PartyTemplates{
		{Party: "Alice", Templates: []string{ref}},
		{Party: "Dave", Templates: []string{ref}},
		{Party: "Bob", Templates: []string{ref}},
		{Party: "Charlie", Templates: []string{ref}},
	}}
	got := outcomes(evalFixture(t, doc, rep, evidenceFull))
	want := map[string]string{
		"ping.expect.not_visible[Alice][" + ref + "]":   "fail/" + evaluate.ReasonModelProvenPresent,
		"ping.expect.not_visible[Dave][" + ref + "]":    "inconclusive/" + evaluate.ReasonDerivedMismatch,
		"ping.expect.not_visible[Bob][" + ref + "]":     "pass/",
		"ping.expect.not_visible[Charlie][" + ref + "]": "fail/" + evaluate.ReasonModelProvenPresent,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s = %q, want %q", id, got[id], w)
		}
	}
}
