// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// diffPkg is a 64-hex package id, the form a live JSON Ledger API v2
// event uses in templateId.
const diffPkg = "4fb8eca020ce3aaf548a142116b3209879b726a1082b9de1ce4b988e06563d98"

// created returns one live-shaped CreatedEvent body for contract cid of
// template Module:Entity tmpl at node id node.
func created(cid, tmpl string, node int64) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"contractId": cid, "templateId": diffPkg + ":" + tmpl, "nodeId": node, "offset": 7,
		"createdAt": "2026-12-09T13:38:41.902781Z", "witnessParties": []string{"P"}})
	return b
}

// exercised returns one live-shaped ExercisedEvent body: choice on
// contract cid of template tmpl at node id node, consuming or not.
func exercised(cid, tmpl, choice string, consuming bool, node int64) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"contractId": cid, "templateId": diffPkg + ":" + tmpl, "nodeId": node, "offset": 7,
		"choice": choice, "consuming": consuming, "actingParties": []string{"P"}, "exerciseResult": "ok"})
	return b
}

// wrap builds a submit response events array: one single-key object
// per event, kind then body, in the order given.
func wrap(t *testing.T, kindBody ...any) json.RawMessage {
	t.Helper()
	// arr is the events array being built.
	var arr []map[string]json.RawMessage
	for i := 0; i < len(kindBody); i += 2 {
		arr = append(arr, map[string]json.RawMessage{kindBody[i].(string): kindBody[i+1].(json.RawMessage)})
	}
	b, err := json.Marshal(arr)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ref is a short constructor for an expected diff entry.
func ref(cid, tmpl string) artifact.ContractRef {
	return artifact.ContractRef{ContractID: cid, Template: tmpl}
}

// TestDiffOf pins every rule of diffOf with one row per rule: the
// union of the submit response and the observed projections, dedup by
// (kind, contract id), node-id order, events of another update
// ignored, non-consuming exercises ignored, transient contracts listed
// in both lists, unparseable templates kept whole, and nil when the
// step changed no state.
func TestDiffOf(t *testing.T) {
	cases := []struct {
		// name states the rule as a sentence.
		name string
		// submitted is the submit response's events array.
		submitted json.RawMessage
		// projs are the observed per-party views.
		projs []Projection
		// want is the expected diff; nil means no diff.
		want *artifact.Diff
	}{
		{name: "a create seen only by the submitter is created",
			submitted: wrap(t, "CreatedEvent", created("c1", "C01:ObservedNote", 0)),
			want:      &artifact.Diff{Created: []artifact.ContractRef{ref("c1", "C01:ObservedNote")}}},
		{name: "a nested create seen only by a non-acting party joins the union",
			submitted: wrap(t, "ExercisedEvent", exercised("p1", "C10:Proposal", "Accept", true, 0)),
			projs: []Projection{
				{Party: "Alice", Events: []Event{{UpdateID: "u", Kind: "ExercisedEvent", Body: exercised("p1", "C10:Proposal", "Accept", true, 0)}}},
				{Party: "Bob", Events: []Event{{UpdateID: "u", Kind: "CreatedEvent", Body: created("a1", "C10:Agreement", 1)}}},
			},
			want: &artifact.Diff{Created: []artifact.ContractRef{ref("a1", "C10:Agreement")}, Archived: []artifact.ContractRef{ref("p1", "C10:Proposal")}}},
		{name: "the same node seen by several parties is listed once",
			submitted: wrap(t, "CreatedEvent", created("c1", "C01:ObservedNote", 0)),
			projs: []Projection{
				{Party: "Alice", Events: []Event{{UpdateID: "u", Kind: "CreatedEvent", Body: created("c1", "C01:ObservedNote", 0)}}},
				{Party: "Bob", Events: []Event{{UpdateID: "u", Kind: "CreatedEvent", Body: created("c1", "C01:ObservedNote", 0)}}},
			},
			want: &artifact.Diff{Created: []artifact.ContractRef{ref("c1", "C01:ObservedNote")}}},
		{name: "events are ordered by node id whatever the source order",
			submitted: wrap(t, "CreatedEvent", created("c3", "M:T", 3)),
			projs: []Projection{
				{Party: "Bob", Events: []Event{{UpdateID: "u", Kind: "CreatedEvent", Body: created("c1", "M:T", 1)}}},
				{Party: "Carol", Events: []Event{{UpdateID: "u", Kind: "CreatedEvent", Body: created("c2", "M:T", 2)}}},
			},
			want: &artifact.Diff{Created: []artifact.ContractRef{ref("c1", "M:T"), ref("c2", "M:T"), ref("c3", "M:T")}}},
		{name: "an event of another update in the window is ignored",
			projs: []Projection{{Party: "Bob", Events: []Event{
				{UpdateID: "other", Kind: "CreatedEvent", Body: created("x", "M:T", 0)},
				{UpdateID: "u", Kind: "CreatedEvent", Body: created("c1", "M:T", 0)},
			}}},
			want: &artifact.Diff{Created: []artifact.ContractRef{ref("c1", "M:T")}}},
		{name: "a non-consuming exercise changes no state",
			submitted: wrap(t, "ExercisedEvent", exercised("w1", "C02:Watchable", "Ping", false, 0)),
			projs:     []Projection{{Party: "Charlie", Events: []Event{{UpdateID: "u", Kind: "ExercisedEvent", Body: exercised("w1", "C02:Watchable", "Ping", false, 0)}}}},
			want:      nil},
		{name: "a consuming exercise seen only in a projection archives",
			submitted: wrap(t, "ExercisedEvent", json.RawMessage(`{"exerciseResult":"ok"}`)),
			projs:     []Projection{{Party: "Bob", Events: []Event{{UpdateID: "u", Kind: "ExercisedEvent", Body: exercised("w1", "C02:Watchable", "Close", true, 0)}}}},
			want:      &artifact.Diff{Archived: []artifact.ContractRef{ref("w1", "C02:Watchable")}}},
		{name: "a contract created and archived in the same update is in both lists",
			submitted: wrap(t,
				"ExercisedEvent", exercised("r1", "M:Root", "Run", true, 0),
				"CreatedEvent", created("t1", "M:Temp", 1),
				"ExercisedEvent", exercised("t1", "M:Temp", "Consume", true, 2)),
			want: &artifact.Diff{Created: []artifact.ContractRef{ref("t1", "M:Temp")},
				Archived: []artifact.ContractRef{ref("r1", "M:Root"), ref("t1", "M:Temp")}}},
		{name: "a template id that does not parse is kept whole",
			submitted: json.RawMessage(`[{"CreatedEvent":{"contractId":"c1","templateId":"not-a-template","nodeId":0}}]`),
			want:      &artifact.Diff{Created: []artifact.ContractRef{ref("c1", "not-a-template")}}},
		{name: "events without node ids keep first-sight order and dedup by contract",
			submitted: json.RawMessage(`[{"CreatedEvent":{"contractId":"b","templateId":"M:T"}},{"CreatedEvent":{"contractId":"a","templateId":"M:T"}}]`),
			projs:     []Projection{{Party: "Bob", Events: []Event{{UpdateID: "u", Kind: "CreatedEvent", Body: json.RawMessage(`{"contractId":"b","templateId":"M:T"}`)}}}},
			want:      &artifact.Diff{Created: []artifact.ContractRef{ref("b", "M:T"), ref("a", "M:T")}}},
		{name: "an archived event kind, an empty id, bad JSON and an empty update id add nothing",
			submitted: json.RawMessage(`[{"ArchivedEvent":{"contractId":"z","templateId":"M:T"}},{"CreatedEvent":{"contractId":"","templateId":"M:T"}},{"CreatedEvent":"bad"}]`),
			projs:     []Projection{{Party: "Bob", Events: []Event{{UpdateID: "", Kind: "CreatedEvent", Body: created("c1", "M:T", 0)}}}},
			want:      nil},
		{name: "a submit response that is not an array adds nothing",
			submitted: json.RawMessage(`{"not":"an array"}`), want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// updateID is "u" except in the empty-update-id row, where
			// diffOf must not match events whose UpdateID is "" either.
			updateID := "u"
			if tc.name == "an archived event kind, an empty id, bad JSON and an empty update id add nothing" {
				updateID = ""
			}
			if got := diffOf(updateID, tc.submitted, tc.projs); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("diffOf = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// replayObserver is an Observer test double that replays the per-party
// views a live sandbox returned for a corpus case (recorded Dec 9,
// 2026, SDK 3.7.4), with the run's own allocated party ids and the
// Fake ledger's update and contract ids filled in. It also implements
// LedgerEnder, counting up from 10.
type replayObserver struct {
	// parties are the party ids from Provision, in scenario order.
	parties []string
	// end is the last ledger end returned.
	end int64
	// calls counts Observe calls; call n (from 1) is step n, whose
	// Fake update id is "upd-n".
	calls int
	// views maps a step number (from 1) to, per party index, the event
	// kinds and bodies that party sees. Each body is built by a
	// function of the step's update id so it can carry it.
	views map[int]map[int][]func(updateID string) Event
}

// Provision records the party ids.
func (r *replayObserver) Provision(_ context.Context, _ string, parties []string) error {
	r.parties = parties
	return nil
}

// LedgerEnd returns 10, 11, 12, ...
func (r *replayObserver) LedgerEnd(context.Context) (int64, error) {
	r.end++
	return 9 + r.end, nil
}

// Observe returns, for every provisioned party, the recorded view of
// the current step, with the Fake's update id for that step.
func (r *replayObserver) Observe(_ context.Context, _, _ int64) ([]Projection, error) {
	r.calls++
	// updateID is the Fake ledger's id for this step's update.
	updateID := "upd-" + string(rune('0'+r.calls))
	var out []Projection
	for i, p := range r.parties {
		proj := Projection{Party: p, UserID: "reader-" + p}
		for _, mk := range r.views[r.calls][i] {
			proj.Events = append(proj.Events, mk(updateID))
		}
		out = append(out, proj)
	}
	return out, nil
}

// liveCreated is a recorded live CreatedEvent for contract cid of
// template tmpl, as party sees it, at node 0.
func liveCreated(cid, tmpl string) func(string) Event {
	return func(updateID string) Event {
		return Event{UpdateID: updateID, Offset: 21, Kind: "CreatedEvent", Body: created(cid, tmpl, 0)}
	}
}

// liveExercised is a recorded live ExercisedEvent on contract cid.
func liveExercised(cid, tmpl, choice string, consuming bool) func(string) Event {
	return func(updateID string) Event {
		return Event{UpdateID: updateID, Offset: 22, Kind: "ExercisedEvent", Body: exercised(cid, tmpl, choice, consuming, 0)}
	}
}

// TestRunDiffThroughNormalizeMatchesCorpusGoldens runs C-01 and C-02
// through RunWith with the in-memory Fake ledger and a replay of the
// live per-party views, writes the normalized report, and compares it
// byte for byte with the committed corpus golden. It is the unit-level
// twin of the live "cdx test --golden" run: it proves that observe,
// diffOf (including the union for C-02's close, which the Fake's
// submit response does not describe), ProjectObservedEvent and
// Normalize together produce exactly the golden, with no sandbox.
func TestRunDiffThroughNormalizeMatchesCorpusGoldens(t *testing.T) {
	// hexPkgs makes the Fake answer creates with a hex package id, as
	// a live ledger does.
	hexPkgs := map[string]string{"c01-create-observers": diffPkg, "c02-choice-observers": diffPkg}
	cases := []struct {
		// name is the corpus case directory and file stem.
		name string
		// sc is the scenario, the in-memory twin of the YAML file.
		sc Scenario
		// views is the replayed per-party view of each step.
		views map[int]map[int][]func(string) Event
	}{
		{name: "c01-create-observers",
			sc: Scenario{Name: "c01-create-observers", Parties: []string{"Alice", "Bob", "Carol"}, Steps: []Step{
				{ID: "create-note", ActAs: []string{"Alice"}, Create: &Create{Template: "#c01-create-observers:C01:ObservedNote",
					Args: map[string]any{"owner": "$Alice", "reader": "$Bob", "label": "c01-note"}}}}},
			// Alice and Bob see the create; Carol sees nothing.
			views: map[int]map[int][]func(string) Event{1: {0: {liveCreated("cid-1", "C01:ObservedNote")}, 1: {liveCreated("cid-1", "C01:ObservedNote")}}}},
		{name: "c02-choice-observers",
			sc: Scenario{Name: "c02-choice-observers", Parties: []string{"Alice", "Bob", "Charlie", "Dave"}, Steps: []Step{
				{ID: "create-watchable", ActAs: []string{"Alice"}, Create: &Create{Template: "#c02-choice-observers:C02:Watchable",
					Args: map[string]any{"owner": "$Alice", "contractObs": "$Bob", "label": "c02-watch"}}},
				{ID: "ping", ActAs: []string{"Alice"}, Exercise: &Exercise{Contract: "$create-watchable.created[C02:Watchable]", Choice: "Ping", Args: map[string]any{"watcher": "$Charlie"}}},
				{ID: "close", ActAs: []string{"Alice"}, Exercise: &Exercise{Contract: "$create-watchable.created[C02:Watchable]", Choice: "Close", Args: map[string]any{"watcher": "$Charlie"}}},
			}},
			views: map[int]map[int][]func(string) Event{
				// create: owner Alice and contract observer Bob.
				1: {0: {liveCreated("cid-1", "C02:Watchable")}, 1: {liveCreated("cid-1", "C02:Watchable")}},
				// ping (non-consuming): controller Alice and choice observer Charlie.
				2: {0: {liveExercised("cid-1", "C02:Watchable", "Ping", false)}, 2: {liveExercised("cid-1", "C02:Watchable", "Ping", false)}},
				// close (consuming): Alice, stakeholder Bob, choice observer Charlie.
				3: {0: {liveExercised("cid-1", "C02:Watchable", "Close", true)}, 1: {liveExercised("cid-1", "C02:Watchable", "Close", true)},
					2: {liveExercised("cid-1", "C02:Watchable", "Close", true)}},
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obs := &replayObserver{views: tc.views}
			rep, err := RunWith(context.Background(), &Fake{HexPackageIDs: hexPkgs}, tc.sc, Deps{AdminUserID: "cdx", End: obs, Observer: obs})
			if err != nil {
				t.Fatalf("RunWith: %v", err)
			}
			// got is the normalized report as cdx test --report writes it.
			var got bytes.Buffer
			if err := artifact.WriteNormalized(&got, rep.Document); err != nil {
				t.Fatalf("WriteNormalized: %v", err)
			}
			raw, err := os.ReadFile(filepath.Join("..", "..", "corpus", tc.name, tc.name+".normalized.golden.json"))
			if err != nil {
				t.Fatal(err)
			}
			// want is the golden without the evaluated expect assertions
			// (issue #292 slice 2): cmd/cdx appends those after the run,
			// so the runner's own report holds only the rest.
			want := runnerPartOfGolden(t, raw)
			if !bytes.Equal(got.Bytes(), want) {
				t.Errorf("normalized report differs from the %s golden:\n--- got\n%s\n--- want\n%s", tc.name, got.String(), want)
			}
		})
	}
}

// TestStepDiffOnlyForCommittedSteps checks that a step that did not
// commit gets no diff, even if its outcome carries stale events.
func TestStepDiffOnlyForCommittedSteps(t *testing.T) {
	// events would describe a create if the step had committed.
	events := wrap(t, "CreatedEvent", created("c1", "M:T", 0))
	if d := stepDiff(StepOutcome{UpdateID: "u", events: events}, nil); d != nil {
		t.Errorf("uncommitted step diff = %+v, want nil", d)
	}
	if d := stepDiff(StepOutcome{Committed: true, UpdateID: "u", events: events}, nil); d == nil || len(d.Created) != 1 {
		t.Errorf("committed step diff = %+v, want one created contract", d)
	}
}

// runnerPartOfGolden returns the golden raw re-normalized without the
// assertions whose id holds ".expect." (the evaluator's entries, added
// by cmd/cdx after the runner returns) and without steps[].derived (M3
// S10: cmd/cdx fills it from the prepared trees after the run; the
// runner alone never does).
func runnerPartOfGolden(t *testing.T, raw []byte) []byte {
	t.Helper()
	var doc artifact.Report
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	kept := doc.Assertions[:0]
	for _, a := range doc.Assertions {
		if !strings.Contains(a.ID, ".expect.") {
			kept = append(kept, a)
		}
	}
	doc.Assertions = kept
	for i := range doc.Steps {
		doc.Steps[i].Derived = nil
	}
	var out bytes.Buffer
	if err := artifact.WriteNormalized(&out, doc); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
