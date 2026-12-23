// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// The helpers here are deliberately separate from project_test.go's
// (decode, created, want, hexPkg) so this file does not depend on the
// exact text of the #234 takeover it builds on.

// obsPkg is a 64-hex package id, the form a live event's templateId
// carries.
const obsPkg = "4fb8eca020ce3aaf548a142116b3209879b726a1082b9de1ce4b988e06563d98"

// obsDecode decodes JSON text into the generic value an observed event
// is stored as (map[string]any, numbers as float64).
func obsDecode(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return v
}

// liveExercisedBody is an ExercisedEvent body as the sandbox returned
// it for C-02's close step on Dec 9, 2026 (ids shortened), with the
// consuming flag given.
func liveExercisedBody(consuming string) string {
	return `{"acsDelta":true,"actingParties":["Alice"],"choice":"Close","choiceArgument":{"watcher":"Charlie"},"consuming":` + consuming +
		`,"contractId":"00cc","exerciseResult":"c02-watch","implementedInterfaces":[],"interfaceId":null,"lastDescendantNodeId":0,` +
		`"nodeId":0,"offset":23,"packageName":"c02-choice-observers","templateId":"` + obsPkg + `:C02:Watchable","witnessParties":["Bob"]}`
}

// TestProjectObservedEventProjects covers the shapes that are reduced:
// a live created event (through ProjectEvent), a consuming exercise and
// a non-consuming exercise, and the package-name template form.
func TestProjectObservedEventProjects(t *testing.T) {
	cases := []struct {
		// name states the case; in is the raw event; want is the result.
		name string
		in   string
		want map[string]any
	}{
		{"a live created event", `{"contractId":"00aa","templateId":"` + obsPkg + `:C01:ObservedNote","createdAt":"2026-12-09T13:38:41Z","createArgument":{},"offset":21,"nodeId":0,"witnessParties":["Alice"]}`,
			map[string]any{"contractId": "00aa", "template": "C01:ObservedNote"}},
		{"a consuming exercise", liveExercisedBody("true"), map[string]any{"contractId": "00cc", "template": "C02:Watchable"}},
		{"a non-consuming exercise", liveExercisedBody("false"), map[string]any{"contractId": "00cc", "template": "C02:Watchable"}},
		{"an exercise with a package-name template", `{"contractId":"00cc","templateId":"#c02-choice-observers:C02:Watchable","choice":"Ping","consuming":false}`,
			map[string]any{"contractId": "00cc", "template": "C02:Watchable"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := obsDecode(t, tc.in)
			// before is a deep copy of in, to prove in is not changed.
			before := obsDecode(t, tc.in)
			got, ok := ProjectObservedEvent(in)
			if !ok || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ProjectObservedEvent = %v, %v; want %v, true", got, ok, tc.want)
			}
			if !reflect.DeepEqual(in, before) {
				t.Errorf("ProjectObservedEvent changed its input")
			}
			// Projecting the result again is a no-op, so an already
			// normalized golden is a fixed point.
			if again, ok := ProjectObservedEvent(got); ok || !reflect.DeepEqual(again, got) {
				t.Errorf("second projection = %v, %v; want the same value and false", again, ok)
			}
		})
	}
}

// TestProjectObservedEventUnchanged covers every shape that must come
// back unchanged with false, so a golden compare fails on it visibly.
func TestProjectObservedEventUnchanged(t *testing.T) {
	cases := []struct {
		// name states the case; in is the raw event, as JSON text, or
		// "" for the non-JSON values listed in nonJSON.
		name string
		in   string
	}{
		{"an exercise without consuming", `{"contractId":"00cc","templateId":"` + obsPkg + `:C02:Watchable","choice":"Close"}`},
		{"an exercise without choice", `{"contractId":"00cc","templateId":"` + obsPkg + `:C02:Watchable","consuming":true}`},
		{"an exercise with an empty choice", `{"contractId":"00cc","templateId":"` + obsPkg + `:C02:Watchable","choice":"","consuming":true}`},
		{"an exercise with a string consuming flag", `{"contractId":"00cc","templateId":"` + obsPkg + `:C02:Watchable","choice":"Close","consuming":"true"}`},
		{"an exercise with a numeric choice", `{"contractId":"00cc","templateId":"` + obsPkg + `:C02:Watchable","choice":7,"consuming":true}`},
		{"an exercise that also has a created-only field", `{"contractId":"00cc","templateId":"` + obsPkg + `:C02:Watchable","choice":"Close","consuming":true,"createdAt":"x"}`},
		{"an exercise with an empty contract id", `{"contractId":"","templateId":"` + obsPkg + `:C02:Watchable","choice":"Close","consuming":true}`},
		{"an exercise with no contract id", `{"templateId":"` + obsPkg + `:C02:Watchable","choice":"Close","consuming":true}`},
		{"an exercise with a short template id", `{"contractId":"00cc","templateId":"C02:Watchable","choice":"Close","consuming":true}`},
		{"an exercise with no template id", `{"contractId":"00cc","choice":"Close","consuming":true}`},
		{"an archived event", `{"contractId":"00cc","templateId":"` + obsPkg + `:C02:Watchable","witnessParties":["Bob"]}`},
		{"an already projected event", `{"contractId":"00cc","template":"C02:Watchable"}`},
		{"a JSON array", `[1,2]`},
		{"a JSON string", `"text"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := obsDecode(t, tc.in)
			if got, ok := ProjectObservedEvent(in); ok || !reflect.DeepEqual(got, in) {
				t.Errorf("ProjectObservedEvent = %v, %v; want the input unchanged and false", got, ok)
			}
		})
	}
	if got, ok := ProjectObservedEvent(nil); ok || got != nil {
		t.Errorf("ProjectObservedEvent(nil) = %v, %v; want nil, false", got, ok)
	}
}

// TestShortTemplate pins the exported wrapper to the parser the event
// projection uses.
func TestShortTemplate(t *testing.T) {
	for in, want := range map[string]string{
		obsPkg + ":C01:ObservedNote":         "C01:ObservedNote",
		"#c01-create-observers:C01:Observed": "C01:Observed",
		"C01:ObservedNote":                   "",
		"":                                   "",
	} {
		if got, ok := ShortTemplate(in); got != want || ok != (want != "") {
			t.Errorf("ShortTemplate(%q) = %q, %v; want %q, %v", in, got, ok, want, want != "")
		}
	}
}

// TestNormalizeProjectsObservedEvents checks the Normalize step: raw
// live events are reduced and symbolized through diff, an unknown
// event shape is kept whole (so a compare fails on it), and the
// caller's report is not modified.
func TestNormalizeProjectsObservedEvents(t *testing.T) {
	// raw is a one-step report as the runner builds it, with one
	// created event for Alice and one unknown event for Bob.
	raw := Report{
		Meta:    Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"},
		Parties: map[string]string{"Alice": "Alice::1220", "Bob": "Bob::1220"},
		Steps: []Step{{ID: "s", Status: "ok", UpdateID: "u1",
			Observed: &Observed{ByParty: map[string]PartyObservation{
				"Alice::1220": {Offset: "21", Events: []any{obsDecode(t, `{"contractId":"00aa","templateId":"`+obsPkg+`:C01:ObservedNote","createdAt":"2026-12-09T13:38:41Z","offset":21,"nodeId":0,"witnessParties":["Alice::1220"]}`)}},
				"Bob::1220":   {Offset: "21", Events: []any{obsDecode(t, `{"mystery":true}`)}},
			}},
			Diff: &Diff{Created: []ContractRef{{ContractID: "00aa", Template: "C01:ObservedNote"}}},
		}},
	}
	// before is the raw report encoded, to prove Normalize leaves it alone.
	var before bytes.Buffer
	if err := Write(&before, raw); err != nil {
		t.Fatal(err)
	}
	n, err := Normalize(raw)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	// alice and bob are the normalized views.
	alice, bob := n.Steps[0].Observed.ByParty["Alice"], n.Steps[0].Observed.ByParty["Bob"]
	if want := []any{map[string]any{"contractId": "$s.ObservedNote#1", "template": "C01:ObservedNote"}}; !reflect.DeepEqual(alice.Events, want) {
		t.Errorf("Alice events = %v, want %v", alice.Events, want)
	}
	if want := []any{map[string]any{"mystery": true}}; !reflect.DeepEqual(bob.Events, want) {
		t.Errorf("Bob events = %v, want the unknown event kept whole", bob.Events)
	}
	var after bytes.Buffer
	if err := Write(&after, raw); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before.Bytes(), after.Bytes()) {
		t.Errorf("Normalize modified the caller's report")
	}
}
