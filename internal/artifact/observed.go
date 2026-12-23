// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

// This file reduces observed events to the golden subset. It builds on
// ProjectEvent (project.go, #200), which handles created events only,
// and adds the exercised-event branch the C-02 golden needs, plus the
// Normalize step that applies both to every observed event.
//
// Design: the exercised branch lives here rather than inside
// ProjectEvent so that ProjectEvent keeps its documented contract
// ("an exercised event comes back unchanged with false") and its own
// tests. Callers that want both shapes call ProjectObservedEvent.

// exercisedRequiredFields are the fields an event must carry to be
// projected as an exercised event: the choice name and the consuming
// flag. Both are required in the JSON Ledger API v2 ExercisedEvent
// schema (Canton 3.7.4 OpenAPI) and absent from CreatedEvent and
// ArchivedEvent. Requiring both, rather than any one of
// exercisedFields, keeps a half-formed body from being projected on a
// guess. Verified against live sandbox output on Dec 9, 2026 (C-02
// ping and close steps, SDK 3.7.4).
var exercisedRequiredFields = []string{"choice", "consuming"}

// ProjectObservedEvent reduces one raw observed event to the golden
// subset, a map with exactly "contractId" and "template" (the short
// Module:Entity form). It is the function Normalize applies to every
// entry of observed.byParty[*].events.
//
// Two shapes are recognized:
//
//   - A created event, by ProjectEvent: the result names the contract
//     that was created.
//   - An exercised event: a JSON object that has every field in
//     exercisedRequiredFields, none of createdOnlyFields, a non-empty
//     string "contractId" and a "templateId" that ShortTemplate
//     accepts. The result names the contract the choice was exercised
//     on, which is what the C-02 golden lists for its ping (a
//     non-consuming choice) and close (a consuming choice) steps. The
//     choice name, its argument, the acting parties and the result are
//     dropped, as the golden format has no field for them.
//
// Anything else, including an already projected event (so projecting
// twice equals projecting once), comes back as the same value with
// false. A byte compare against a golden then fails visibly instead of
// passing on a guess.
//
// event is one decoded observed event (map[string]any from JSON, with
// numbers as float64). Any other type, including nil, is returned
// unchanged with false.
//
// The first result is a new two-key map when the second is true, and
// event itself when the second is false. ProjectObservedEvent never
// changes event.
func ProjectObservedEvent(event any) (any, bool) {
	// created is the created-event projection, when event is one.
	if created, ok := ProjectEvent(event); ok {
		return created, true
	}
	// body is event as a JSON object; ok is false for any other type.
	body, ok := event.(map[string]any)
	if !ok || hasAny(body, createdOnlyFields) || !hasAll(body, exercisedRequiredFields) {
		return event, false
	}
	// choice must be a non-empty string and consuming a boolean, the
	// types the API schema gives them; anything else is not trusted.
	choice, _ := body["choice"].(string)
	_, isBool := body["consuming"].(bool)
	// id is the contract the choice was exercised on.
	id, _ := body["contractId"].(string)
	// tmpl is the raw template id; short is its Module:Entity form.
	tmpl, _ := body["templateId"].(string)
	short, ok := shortTemplate(tmpl)
	if choice == "" || !isBool || id == "" || !ok {
		return event, false
	}
	return map[string]any{"contractId": id, "template": short}, true
}

// ShortTemplate returns the Module:Entity form of a ledger template id
// written as <64-hex package id>:Module:Entity or
// #<package name>:Module:Entity, with true. Any other text, including
// an already short Module:Entity, returns "" and false.
//
// It is the exported form of shortTemplate (project.go) so the runner
// can write diff.created and diff.archived in the same short form the
// goldens use, from the same parser the event projection uses. Two
// parsers could drift apart; one cannot.
func ShortTemplate(templateID string) (string, bool) { return shortTemplate(templateID) }

// hasAll reports whether body has every one of the named keys,
// whatever their values. It is the counterpart of hasAny (project.go).
//
// body is a decoded JSON object; keys are the field names required.
func hasAll(body map[string]any, keys []string) bool {
	for _, k := range keys {
		if _, ok := body[k]; !ok {
			return false
		}
	}
	return true
}

// projectObserved returns r with every observed event passed through
// ProjectObservedEvent. It is a Normalize step and runs after
// sanitizeReport, so events are JSON-generic values, and before
// assignSymbols, so the dropped fields (offset, nodeId, witnessParties,
// createdAt and so on) never reach the symbol walk: a raw "createdAt"
// differs on every run and would break byte stability.
//
// An event that ProjectObservedEvent does not recognize is kept whole.
// That is deliberate: the golden compare must fail on an unknown shape
// rather than hide it.
//
// r is not modified: the steps slice, each Observed value and each
// events slice are copied before they are changed, because the
// caller's report (for example a runner.Report) may still be in use.
func projectObserved(r Report) Report {
	// steps is the copy of r.Steps this function may change.
	steps := make([]Step, len(r.Steps))
	copy(steps, r.Steps)
	for i, st := range steps {
		if st.Observed == nil {
			continue
		}
		// o is the new observation for this step, keyed as before.
		o := Observed{ByParty: make(map[string]PartyObservation, len(st.Observed.ByParty))}
		for party, obs := range st.Observed.ByParty {
			if obs.Events != nil {
				// events is the projected copy of obs.Events, same order.
				events := make([]any, len(obs.Events))
				for j, ev := range obs.Events {
					events[j], _ = ProjectObservedEvent(ev)
				}
				obs.Events = events
			}
			o.ByParty[party] = obs
		}
		steps[i].Observed = &o
	}
	r.Steps = steps
	return r
}
