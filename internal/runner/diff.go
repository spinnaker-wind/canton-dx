// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"encoding/json"
	"slices"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// diffEvent is one ledger event that can enter a step's diff, decoded
// from either the submit response or a party's observed projection.
// Only the fields the diff needs are kept.
type diffEvent struct {
	// kind is "CreatedEvent" or "ExercisedEvent", the JSON Ledger API
	// v2 event wrapper key. Any other kind never enters a diff.
	kind string
	// contractID is the ledger contract id the event is about: the
	// contract created, or the contract the choice was exercised on.
	// Events with an empty id are dropped.
	contractID string
	// templateID is the raw template id from the event, for example
	// "<64-hex>:C01:ObservedNote". diffOf shortens it for the report.
	templateID string
	// nodeID is the event's node id inside its transaction, and
	// hasNode is false when the body carried none. Node ids follow the
	// transaction's own order, so they are the sort key.
	nodeID  int64
	hasNode bool
}

// diffBody is the subset of a CreatedEvent or ExercisedEvent body that
// decodeDiffEvent reads. Field names are the JSON Ledger API v2 names.
type diffBody struct {
	ContractID string `json:"contractId"`
	TemplateID string `json:"templateId"`
	Consuming  bool   `json:"consuming"`
	NodeID     *int64 `json:"nodeId"`
}

// decodeDiffEvent decodes one event body of the given kind. The second
// result is true only for a state change: a CreatedEvent, or an
// ExercisedEvent whose "consuming" flag is true (the exercise archives
// the contract). It is false when the kind is anything else, the body
// does not decode, the contract id is empty, or the exercise is
// non-consuming; such an event is skipped here (the observed view
// still records it, so nothing is hidden from the report).
func decodeDiffEvent(kind string, body json.RawMessage) (diffEvent, bool) {
	var b diffBody
	if (kind != "CreatedEvent" && kind != "ExercisedEvent") || json.Unmarshal(body, &b) != nil || b.ContractID == "" {
		return diffEvent{}, false
	}
	if kind == "ExercisedEvent" && !b.Consuming {
		return diffEvent{}, false
	}
	ev := diffEvent{kind: kind, contractID: b.ContractID, templateID: b.TemplateID}
	if b.NodeID != nil {
		ev.nodeID, ev.hasNode = *b.NodeID, true
	}
	return ev, true
}

// diffOf builds the state diff of one committed step: which contracts
// the step's update created and which it archived.
//
// Sources. The diff is the union of every view of the update the run
// has:
//
//   - submitted is the submit-and-wait response's events array, the
//     acting parties' LEDGER_EFFECTS view. It is always present for a
//     committed step, so a run without an Observer still gets a diff.
//   - projections are the per-party observed views of the step's
//     window. Only events whose UpdateID equals updateID are used, so
//     another update that happened to land in the same window cannot
//     leak into this step's diff.
//
// The union matters because no single party is guaranteed to see the
// whole transaction: a nested create whose informees do not include
// any acting party (possible in C-03 and C-10 shapes) is absent from
// the submit response but present in some other party's projection.
// Parties outside the scenario are not read, so a contract no scenario
// party is an informee of cannot appear; such a contract is outside
// what the report can claim (see claims.Scope).
//
// Dedup and order. The same node is seen by several parties. Events
// are deduplicated by (kind, contract id): a contract is created at
// most once and archived at most once, so that pair names one ledger
// node whichever source reported it, even when one source carries a
// node id and the other does not. The first copy wins, and the submit
// response is read first. The result is ordered by node id,
// which is the transaction's own order, so Normalize numbers contracts
// ($step.Template#1, #2, ...) the same way on every run. When any kept
// event has no node id (the in-memory test Fake), the order is the
// order of first sight instead, which is also deterministic.
//
// Mapping. A CreatedEvent adds its contract to Created. A consuming
// ExercisedEvent adds the contract it consumed to Archived. A
// non-consuming exercise changes no state and adds nothing
// (decodeDiffEvent drops it).
//
// Same-update create and archive. A contract created and consumed in
// the same update (a transient contract) is listed in BOTH Created and
// Archived, in node order. It is not netted out: Normalize assigns
// contract symbols only from diff (never from observed alone), so
// dropping a transient contract from diff would leave its raw,
// per-run contract id in the observed events and break byte
// stability. Listing it in both says exactly what happened in the
// update; a reader sees the same symbol created and archived in one
// step.
//
// Templates are written in the short Module:Entity form by
// artifact.ShortTemplate. A template id that does not parse is kept
// whole, so a golden compare fails on it visibly.
//
// The result is nil when nothing was created or archived, so the
// report omits "diff" for that step, as the goldens expect for a
// non-consuming exercise.
func diffOf(updateID string, submitted json.RawMessage, projections []Projection) *artifact.Diff {
	// events collects the deduplicated events in order of first sight.
	var events []diffEvent
	// seen holds the dedup key (kind, NUL, contract id) of every event
	// already in events.
	seen := map[string]bool{}
	// add appends ev unless an event with the same key is already in.
	add := func(ev diffEvent) {
		key := ev.kind + "\x00" + ev.contractID
		if !seen[key] {
			seen[key] = true
			events = append(events, ev)
		}
	}
	// wrapped is the submit response: one single-key object per event.
	var wrapped []map[string]json.RawMessage
	if json.Unmarshal(submitted, &wrapped) == nil {
		for _, w := range wrapped {
			for kind, body := range w {
				if ev, ok := decodeDiffEvent(kind, body); ok {
					add(ev)
				}
			}
		}
	}
	for _, p := range projections {
		for _, e := range p.Events {
			if e.UpdateID != updateID || updateID == "" {
				continue
			}
			if ev, ok := decodeDiffEvent(e.Kind, e.Body); ok {
				add(ev)
			}
		}
	}
	// allNodes is true when every kept event carries a node id, which
	// is always the case for a real ledger.
	allNodes := !slices.ContainsFunc(events, func(e diffEvent) bool { return !e.hasNode })
	if allNodes {
		slices.SortStableFunc(events, func(a, b diffEvent) int {
			switch {
			case a.nodeID < b.nodeID:
				return -1
			case a.nodeID > b.nodeID:
				return 1
			}
			return 0
		})
	}
	var d artifact.Diff
	for _, ev := range events {
		// ref is the report entry: raw id (Normalize symbolizes it) and
		// the short template, or the raw template when it does not parse.
		ref := artifact.ContractRef{ContractID: ev.contractID, Template: ev.templateID}
		if short, ok := artifact.ShortTemplate(ev.templateID); ok {
			ref.Template = short
		}
		if ev.kind == "CreatedEvent" {
			d.Created = append(d.Created, ref)
		} else {
			d.Archived = append(d.Archived, ref)
		}
	}
	if d.Created == nil && d.Archived == nil {
		return nil
	}
	return &d
}
