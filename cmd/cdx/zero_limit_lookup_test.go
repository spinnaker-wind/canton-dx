// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// zeroLookupPayload encodes Alice's Ping exercise with no child node, as
// Canton 3.7.4 prepares a choice whose only lookup is lookupNByKey with n = 0.
// SDK 3.7.4's daml-stdlib 3.7.3 returns [] for that call without querying the
// ledger (DA.Internal.Template.Functions.daml lines 231-239).
func zeroLookupPayload() []byte {
	ident := shapeJoin(shapeString(1, c02Pkg), shapeString(2, "C02"), shapeString(3, "Watchable"))
	root := shapeJoin(
		shapeString(1, "2.1"), shapeString(2, "c1"), shapeString(3, "c02"), shapeBytes(4, ident),
		shapeString(5, "Alice::1"), shapeString(6, "Alice::1"), shapeString(6, "Bob::1"),
		shapeString(7, "Alice::1"), shapeString(9, "Ping"), shapeString(14, "Charlie::1"))
	tx := shapeJoin(shapeString(1, "2.1"), shapeString(2, "0"),
		shapeBytes(3, shapeJoin(shapeString(1, "0"), shapeBytes(1000, shapeBytes(3, root)))))
	metadata := shapeJoin(shapeBytes(2, shapeJoin(shapeString(1, "Alice::1"), shapeString(2, "cmd-1"))), shapeString(3, "sync::1"))
	return shapeJoin(shapeBytes(1, tx), shapeBytes(2, metadata))
}

// TestZeroLimitLookupIsDecidedByRemainingEvidence pins how cdx evaluates the
// parent-only tree of a zero-limit lookup. That lookup reveals nothing about
// the queried template, so an absence claim on it passes. An observed event
// still fails the claim, and a recorded non-exhaustive empty query still
// gives inconclusive C-07.
func TestZeroLimitLookupIsDecidedByRemainingEvidence(t *testing.T) {
	ref := "C02:Other"
	observed := `{"nodeId":1,"contractId":"c2","templateId":"` + c02Pkg + `:C02:Other","packageName":"c02","signatories":["Alice::1"],"observers":["Dave::1"]}`
	for _, scheme := range []string{"HASHING_SCHEME_VERSION_V2", "HASHING_SCHEME_VERSION_V3"} {
		for _, c := range []struct {
			name     string
			payload  []byte
			observed bool
			want     string
			cell     string
		}{
			{"zero-limit lookup leaves only the parent", zeroLookupPayload(), false, "pass/", "not visible"},
			{"zero-limit lookup and observed template", zeroLookupPayload(), true, "fail/" + evaluate.ReasonObservedPresent, "visible"},
			{"recorded non-exhaustive empty query", shapePayload(shapeCase{kind: "query_by_key", hasKey: true, maintainers: []string{"Alice::1"}}),
				false, shapeC07, "inconclusive"},
		} {
			t.Run(scheme+"/"+c.name, func(t *testing.T) {
				sc, err := prepared.ParseHashingScheme(scheme)
				if err != nil {
					t.Fatal(err)
				}
				tree, err := prepared.Decode(c.payload, sc)
				if err != nil {
					t.Fatal(err)
				}
				if len(tree.Roots) != 1 {
					t.Fatalf("got %d roots, want 1", len(tree.Roots))
				}
				doc, rep := c02Fixture(truthfulCobs)
				rep.Records[1].Prepare = &runner.PrepareResult{Tree: tree}
				if c.observed {
					for i := range rep.Records[1].Projections {
						p := &rep.Records[1].Projections[i]
						if p.Party == "Dave::1" {
							p.Events = []runner.Event{obsEvent("u2", 1, "CreatedEvent", observed)}
						}
					}
				}
				doc.Steps[1].Expect = &scenario.Expect{NotVisible: []scenario.PartyTemplates{{Party: "Dave", Templates: []string{ref}}}}
				doc.Invariants = []scenario.Invariant{{Never: &scenario.Never{Party: "Dave", Sees: ref}}}
				got := outcomes(evalFixture(t, doc, rep, evidenceFull))
				if v := got["ping.expect.not_visible[Dave]["+ref+"]"]; v != c.want {
					t.Errorf("not_visible = %q, want %q; all outcomes %v", v, c.want, got)
				}
				nevers := 0
				for id, v := range got {
					if strings.Contains(strings.ToLower(id), "never") {
						nevers++
						if v != c.want {
							t.Errorf("%s = %q, want %q", id, v, c.want)
						}
					}
				}
				if nevers != 1 {
					t.Errorf("got %d never results, want 1: %v", nevers, got)
				}
				in, err := buildInput(doc, rep, evidenceFull)
				if err != nil {
					t.Fatal(err)
				}
				cell, err := evaluate.VisibilityCell(in.Steps[1].Evidence, "Dave", ref, in.VerifiedCases)
				if err != nil {
					t.Fatal(err)
				}
				if string(cell.State) != c.cell {
					t.Errorf("matrix cell = %+v, want %s", cell, c.cell)
				}
				wantReason := ""
				if c.cell == "inconclusive" {
					wantReason = "UNVERIFIED-SEMANTICS:C-07"
				}
				if cell.Reason != wantReason {
					t.Errorf("matrix reason = %q, want %q", cell.Reason, wantReason)
				}
			})
		}
	}
}
