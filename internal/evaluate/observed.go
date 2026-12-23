// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file is the bridge from the read path to the evaluator's
// evidence (issue #290, criterion M2-X5). internal/observe reads each
// party's view of a step's window and either returns every projection or
// stops at the first party whose read it cannot trust;
// PartyReadsFromObserve turns that result into the Reads map of a
// StepEvidence, and CommitConfirmed names SPEC section 5 rule 2 (b) in
// one place. Both are fail closed: nothing here can turn a failed or
// missing read into a complete one. The runner wiring (issue #292) calls
// them; today the fault-injection matrix in readpath_faults_test.go does.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/observe"
)

// CommitConfirmed is SPEC section 5 rule 2 (b): the target update is
// confirmed committed only when the acting user's completion carried an
// update id. updateID is that id as the submission returned it. The
// result is true for any id that is not blank; it is false for the empty
// string and for a string of only white space, so a missing id can never
// confirm a commit. The id's value is not interpreted.
func CommitConfirmed(updateID string) bool { return strings.TrimSpace(updateID) != "" }

// PartyReadsFromObserve converts the result of observe.Observer.Observe
// into the Reads map of a StepEvidence, keyed by the symbolic party name.
//
// symbols maps each ledger party id the Observer was provisioned with
// (for example "Alice::1220ab") to its symbolic scenario name (for
// example "Alice"). Valid values: every value non-empty and no value
// repeated or made of white space only; an invalid map is refused with
// ErrInvalidEvidence.
//
// projs and err are Observe's two results, passed through unchanged.
//
// With a nil err, every projection becomes a PartyRead with status
// ReadComplete and the template of each of its events; a projection of
// a party that has no symbol is refused with ErrInvalidEvidence.
//
// With an *observe.InconclusiveError, the result holds exactly one
// entry: the party the error names, with the error's Cause as its
// status (an empty or unknown cause becomes ReadStreamError, and
// ReadComplete can never result). Observe stops at the first untrusted
// party and discards the projections it had read, so no other party has
// an entry, and the evaluator reports INCOMPLETE-READ:NO_READ for each of
// them. This is deliberate: one untrusted view makes the whole
// observation untrusted. A named party with no symbol is refused with
// ErrInvalidEvidence.
//
// Any other non-nil err (for example Observe called before Provision)
// is not a verdict about the ledger; it is refused with
// ErrInvalidEvidence and no entries. The error text never echoes err or
// a party id.
//
// The template of an event is read from the "templateId" and
// "packageName" fields of its JSON body. A body that is not JSON or has
// no template id gives a Template with an empty ID, which the evaluator
// treats as an event of unknown template (AMBIGUOUS-TEMPLATE), never as
// an absent one.
func PartyReadsFromObserve(symbols map[string]string, projs []observe.Projection, err error) (map[string]PartyRead, error) {
	// used records the symbolic names seen in symbols, to refuse empty
	// and repeated ones.
	used := map[string]bool{}
	for _, sym := range symbols {
		// A name of only white space is as unusable as an empty one: it
		// cannot be told from another blank name and no scenario declares
		// it (independent security review LOW-2 of the PR #305 review).
		if strings.TrimSpace(sym) == "" || used[sym] {
			return nil, fmt.Errorf("%w: the party symbol map has an empty, blank or repeated name", ErrInvalidEvidence)
		}
		used[sym] = true
	}
	if err != nil {
		// inc is the observe component's verdict, when err is one.
		var inc *observe.InconclusiveError
		if !errors.As(err, &inc) {
			return nil, fmt.Errorf("%w: the read produced neither projections nor an inconclusive verdict", ErrInvalidEvidence)
		}
		// errors.As also succeeds for a typed nil pointer
		// ((*observe.InconclusiveError)(nil) stored in an error), and
		// reading inc.Party would then panic. A nil verdict names no party
		// and is not a verdict at all (independent security review LOW-1 of the PR #305
		// review).
		if inc == nil {
			return nil, fmt.Errorf("%w: the inconclusive verdict is a nil pointer", ErrInvalidEvidence)
		}
		sym, ok := symbols[inc.Party]
		if !ok {
			return nil, fmt.Errorf("%w: an inconclusive read names a party with no symbol", ErrInvalidEvidence)
		}
		return map[string]PartyRead{sym: {Status: statusOfCause(inc.Cause)}}, nil
	}
	// out collects one complete read per projection.
	out := make(map[string]PartyRead, len(projs))
	for _, p := range projs {
		sym, ok := symbols[p.Party]
		if !ok {
			return nil, fmt.Errorf("%w: a projection names a party with no symbol", ErrInvalidEvidence)
		}
		if _, dup := out[sym]; dup {
			return nil, fmt.Errorf("%w: two projections for one party", ErrInvalidEvidence)
		}
		// events is the template of every event the party saw.
		events := make([]Template, 0, len(p.Events))
		for _, e := range p.Events {
			events = append(events, templateOfEvent(e.Body))
		}
		out[sym] = PartyRead{Status: ReadComplete, Events: events}
	}
	return out, nil
}

// statusOfCause maps an observe.Cause to the evaluator's ReadStatus. The
// two vocabularies share their spelling (a test proves it), so a known
// cause converts directly; an empty, unknown or "complete" value is
// ReadStreamError, so a malformed cause can only make the read less
// trusted, never more.
func statusOfCause(c observe.Cause) ReadStatus {
	for _, st := range readStatuses {
		if st != ReadComplete && string(c) == string(st) {
			return st
		}
	}
	return ReadStreamError
}

// templateOfEvent reads the template of one event from its JSON body: the
// "templateId" and "packageName" fields. A body it cannot decode, or one
// without a template id, gives the zero Template (unknown).
func templateOfEvent(body json.RawMessage) Template {
	// ev holds the two fields; both are plain strings in the JSON Ledger
	// API v2 event objects.
	var ev struct {
		// TemplateID is "<package id>:Module:Entity" or
		// "#<package name>:Module:Entity".
		TemplateID string `json:"templateId"`
		// PackageName is the package's name, when the ledger sent it.
		PackageName string `json:"packageName"`
	}
	if json.Unmarshal(body, &ev) != nil {
		return Template{}
	}
	return Template{ID: ev.TemplateID, PackageName: ev.PackageName}
}
