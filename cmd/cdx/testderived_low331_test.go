// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Tests for the post-M3 housekeeping of independent security review of PR #331 LOW-1: deriveInto
// used to skip, silently, a committed step whose committed events do not
// decode. It now appends the inconclusive "<step>.derived" assertion with
// reason DERIVED-UNAVAILABLE when a prepare was attempted for that step, so
// a scenario without assertions can no longer exit 0 with steps[].derived
// missing. Expected values are written from the M3 S10 rule ("any unmapped
// or extra node yields inconclusive (exit 6), never pass") and from the
// section 2 table of docs/design/m3-s10-steps-derived.md (no prepare
// attempted: no view and no reason), never copied from the code's output.

import (
	"encoding/json"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// malformedEvents are committed-events arrays that parseLedgerEvents
// refuses: the array itself is not JSON, an event body has a field of the
// wrong JSON type (nodeId as a string), and an event body is not an object.
var malformedEvents = []string{
	`[{"CreatedEvent":`,
	`[{"CreatedEvent":{"nodeId":"zero","contractId":"c","templateId":"` + c02Pkg + `:M:T","packageName":"m","signatories":["Alice::1"],"observers":[]}}]`,
	`[{"ExercisedEvent":"not an object"}]`,
}

// derivedReport builds a report with one committed step "c" (a create by
// Alice) whose recorded events are the given raw JSON, and the given
// prepare answer.
func derivedReport(events string, prep *runner.PrepareResult) *runner.Report {
	return &runner.Report{
		Document: artifact.Report{Meta: fixtureMeta, Parties: map[string]string{"Alice": "Alice::1"},
			Steps: []artifact.Step{{ID: "c", Status: "ok"}}, Assertions: []artifact.Assertion{}},
		Records: []runner.StepRecord{{ID: "c", Committed: true, UpdateID: "u1", Events: json.RawMessage(events), Prepare: prep}},
	}
}

// TestDeriveIntoMalformedEventsIsUnavailable is the unit form of LOW-1: for
// every malformed events array, a committed step with a prepared tree gets
// exactly one inconclusive "c.derived" assertion (DERIVED-UNAVAILABLE), the
// matching inconclusive JUnit case, and no steps[].derived.
func TestDeriveIntoMalformedEventsIsUnavailable(t *testing.T) {
	doc := scenario.Document{Name: "x", Steps: []scenario.Step{{ID: "c"}}}
	for _, bad := range malformedEvents {
		// Guard the fixture: the input must really be undecodable.
		if _, err := parseLedgerEvents(json.RawMessage(bad)); err == nil {
			t.Fatalf("fixture %s decodes; it is not a malformed input", bad)
		}
		rep := derivedReport(bad, &runner.PrepareResult{Tree: oneCreateTree()})
		deriveInto(doc, rep)
		if rep.Document.Steps[0].Derived != nil {
			t.Errorf("events %s: a step with undecodable events carries derived %+v", bad, rep.Document.Steps[0].Derived)
		}
		var got []artifact.Assertion
		for _, a := range rep.Document.Assertions {
			if a.ID == "c.derived" {
				got = append(got, a)
			}
		}
		if len(got) != 1 || got[0].Outcome != "inconclusive" || got[0].Reason != evaluate.ReasonDerivedUnavailable {
			t.Errorf("events %s: derived assertions = %+v, want exactly one inconclusive DERIVED-UNAVAILABLE", bad, got)
		}
		cases := 0
		for _, c := range rep.Suite.Cases {
			if c.Name == "c.derived" {
				cases++
				if c.Outcome != exitcode.OutcomeInconclusive {
					t.Errorf("events %s: JUnit case outcome %v, want inconclusive", bad, c.Outcome)
				}
			}
		}
		if cases != 1 {
			t.Errorf("events %s: %d JUnit cases named c.derived, want 1", bad, cases)
		}
	}
}

// TestDeriveIntoMalformedEventsWithoutPrepare keeps the design-note rule for
// a step that was never prepared (rec.Prepare nil): no view, no reason and
// no extra assertion, even when its events do not decode.
func TestDeriveIntoMalformedEventsWithoutPrepare(t *testing.T) {
	doc := scenario.Document{Name: "x", Steps: []scenario.Step{{ID: "c"}}}
	rep := derivedReport(malformedEvents[1], nil)
	deriveInto(doc, rep)
	if len(rep.Document.Assertions) != 0 || len(rep.Suite.Cases) != 0 || rep.Document.Steps[0].Derived != nil {
		t.Fatalf("a step without a prepare was changed: %+v cases %+v", rep.Document, rep.Suite.Cases)
	}
}

// TestMalformedEventsWithoutAssertionsExits6 is LOW-1 through the real cdx
// test pipeline with a scenario that has no assertions: the committed
// step's events do not decode and its prepare returned a tree. Before the
// fix this run exited 0 with derived missing; it must now exit 6 with the
// inconclusive "c.derived" DERIVED-UNAVAILABLE assertion.
func TestMalformedEventsWithoutAssertionsExits6(t *testing.T) {
	for _, bad := range malformedEvents {
		f, rep := oneStepPipeline(t, bad, &runner.PrepareResult{Tree: oneCreateTree()})
		code := f.run()
		if code != 6 {
			t.Errorf("events %s: exit %d, want 6; stderr:\n%s", bad, code, f.stderr.String())
		}
		found := false
		for _, a := range rep.Assertions {
			if a.ID == "c.derived" && a.Outcome == "inconclusive" && a.Reason == evaluate.ReasonDerivedUnavailable {
				found = true
			}
		}
		if !found {
			t.Errorf("events %s: no inconclusive c.derived DERIVED-UNAVAILABLE assertion in %+v", bad, rep.Assertions)
		}
	}
}
