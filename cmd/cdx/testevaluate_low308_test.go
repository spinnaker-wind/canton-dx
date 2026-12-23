// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Independent security review of PR #308 LOW-1 and LOW-2 (issue #292 slice 3, design note
// section 9), adapted in M3 S10 to the prepared-tree evidence builder.

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// TestLow308MalformedCommittedEventsAreAnError is LOW-1: a committed
// step whose events array breaks a field type is errMalformedEvents
// (exit 10), not a silent "no derived view". Twin: well-formed and
// absent (null or empty) events stay accepted.
func TestLow308MalformedCommittedEventsAreAnError(t *testing.T) {
	rec := func(ev string) map[string]runner.StepRecord {
		return map[string]runner.StepRecord{"s": {ID: "s", Committed: true, UpdateID: "u1", Events: json.RawMessage(ev)}}
	}
	for _, bad := range []string{`[{"CreatedEvent":{"nodeId":"zero"}}]`, `[{"ExercisedEvent":{"actingParties":"Alice"}}]`, `{}`} {
		if _, err := stepEvidence(rec(bad), "s", map[string]string{}, evidenceFull); !errors.Is(err, errMalformedEvents) {
			t.Errorf("events %s: err = %v, want errMalformedEvents", bad, err)
		}
	}
	for _, ok := range []string{`[]`, `null`, `[{"CreatedEvent":{"nodeId":0,"contractId":"c","templateId":"p:M:T","signatories":["A"],"observers":[]}}]`} {
		if _, err := stepEvidence(rec(ok), "s", map[string]string{"A": "Alice"}, evidenceFull); err != nil {
			t.Errorf("events %s: err = %v, want nil", ok, err)
		}
	}
}

// TestLow308StakeholdersNeedTheirFields is LOW-2, kept for the mapping:
// a created event without "signatories" or "observers" lists is parsed
// with hasStakeholders false, and the S10 mapping then refuses the step
// (rule 5, fail closed: DERIVED-UNMAPPED), while one with both lists,
// even empty observers, is accepted.
func TestLow308StakeholdersNeedTheirFields(t *testing.T) {
	cases := []struct {
		body string
		want bool
	}{
		{`{"contractId":"c","signatories":["A"],"observers":["B"]}`, true},
		{`{"contractId":"c","signatories":["A"],"observers":[]}`, true},
		{`{"contractId":"c","signatories":["A"]}`, false},
		{`{"contractId":"c","observers":["B"]}`, false},
		{`{"contractId":"c"}`, false},
		{`{"contractId":"c","signatories":null,"observers":null}`, false},
	}
	for _, c := range cases {
		evs, err := parseLedgerEvents(json.RawMessage(`[{"CreatedEvent":` + c.body + `}]`))
		if err != nil || len(evs) != 1 || evs[0].hasStakeholders != c.want {
			t.Errorf("submit body %s: events %v (err %v), want hasStakeholders %v", c.body, evs, err, c.want)
		}
		if got := stakeholderFieldsPresent(json.RawMessage(c.body)); got != c.want {
			t.Errorf("body %s: stakeholderFieldsPresent = %v, want %v", c.body, got, c.want)
		}
	}
}
