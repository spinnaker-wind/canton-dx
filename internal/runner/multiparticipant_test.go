// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
)

// fakeParticipant simulates one Canton participant's ledger, uploader,
// ledger-end reader, party lister, and per-party observer.
type fakeParticipant struct {
	name       string
	darUploads int
	allocated  []string
	submitted  []ledger.SubmitRequest
	end        int64
	known      []string
	// eventsByParty holds raw JSON event bodies returned by Observe for
	// each party ID hosted on this participant.
	eventsByParty map[string][]json.RawMessage
	provisioned   []string
}

func (f *fakeParticipant) UploadDAR(_ context.Context, _ []byte) error {
	f.darUploads++
	return nil
}

func (f *fakeParticipant) AllocateParty(_ context.Context, hint string) (string, error) {
	pid := fmt.Sprintf("%s::%s", hint, f.name)
	f.allocated = append(f.allocated, pid)
	return pid, nil
}

func (f *fakeParticipant) SubmitAndWait(_ context.Context, req ledger.SubmitRequest) (*ledger.Update, error) {
	f.submitted = append(f.submitted, req)
	f.end++
	eventsJSON := fmt.Sprintf("[{\"CreatedEvent\":{\"contractId\":\"cid-%d\",\"templateId\":\"pkg:MP:PrivateNote\"}}]", f.end)
	return &ledger.Update{
		ID:     fmt.Sprintf("upd-%s-%d", f.name, f.end),
		Events: json.RawMessage(eventsJSON),
	}, nil
}

func (f *fakeParticipant) LedgerEnd(_ context.Context) (int64, error) {
	return f.end, nil
}

func (f *fakeParticipant) ListKnownParties(_ context.Context) ([]string, error) {
	return f.known, nil
}

func (f *fakeParticipant) Provision(_ context.Context, _ string, parties []string) error {
	f.provisioned = append([]string(nil), parties...)
	return nil
}

func (f *fakeParticipant) Observe(_ context.Context, _, _ int64) ([]Projection, error) {
	out := make([]Projection, 0, len(f.provisioned))
	for _, pid := range f.provisioned {
		var evs []Event
		for prefix, bodies := range f.eventsByParty {
			if strings.HasPrefix(pid, prefix) {
				for _, body := range bodies {
					evs = append(evs, Event{Body: body})
				}
			}
		}
		out = append(out, Projection{Party: pid, Events: evs})
	}
	return out, nil
}

func TestRunMultiParticipantEndToEnd(t *testing.T) {
	oldWitness := mpWitnessTimeout
	mpWitnessTimeout = 20 * time.Millisecond
	t.Cleanup(func() { mpWitnessTimeout = oldWitness })

	p1 := &fakeParticipant{name: "bank", eventsByParty: map[string][]json.RawMessage{}}
	p2 := &fakeParticipant{name: "counterparty", eventsByParty: map[string][]json.RawMessage{}}

	// Pre-populate topology knowledge once parties are allocated: use a
	// dynamic wrapper or let both know all allocated parties.
	allKnown := func() []string {
		return append(append([]string(nil), p1.allocated...), p2.allocated...)
	}
	p1Known := partyListerFunc(func(context.Context) ([]string, error) { return allKnown(), nil })
	p2Known := partyListerFunc(func(context.Context) ([]string, error) { return allKnown(), nil })

	// Step 1 creates a note visible to Alice (bank) and Bob (counterparty),
	// NOT visible to Carol (counterparty).
	p1.eventsByParty["Alice-"] = []json.RawMessage{
		json.RawMessage("{\"CreatedEvent\":{\"contractId\":\"cid-1\",\"templateId\":\"pkg:MP:PrivateNote\"}}"),
	}
	p2.eventsByParty["Bob-"] = []json.RawMessage{
		json.RawMessage("{\"CreatedEvent\":{\"contractId\":\"cid-1\",\"templateId\":\"pkg:MP:PrivateNote\"}}"),
	}

	sc := Scenario{
		Name: "mp-unit",
		Participants: []runmodel.Participant{
			{Name: "bank", Parties: []string{"Alice"}},
			{Name: "counterparty", Parties: []string{"Bob", "Carol"}},
		},
		Parties: []string{"Alice", "Bob", "Carol"},
		DARData: [][]byte{[]byte("fake-dar")},
		Steps: []Step{
			{
				ID:    "create-shared",
				ActAs: []string{"Alice"},
				Create: &Create{
					Template: "MP:PrivateNote",
					Args:     map[string]any{"owner": "$Alice", "watchers": []any{"$Bob"}},
				},
			},
		},
	}

	deps := Deps{
		AdminUserID:  ledger.DefaultUserID,
		ActingUserID: ledger.DefaultUserID,
		Participants: map[string]ParticipantDeps{
			"bank":         {Ledger: p1, Uploader: p1, End: p1, Observer: p1, KnownParties: p1Known},
			"counterparty": {Ledger: p2, Uploader: p2, End: p2, Observer: p2, KnownParties: p2Known},
		},
	}

	rep, err := RunWith(context.Background(), p1, sc, deps)
	if err != nil {
		t.Fatalf("RunWith multi-participant failed: %v", err)
	}
	if p1.darUploads != 1 || p2.darUploads != 1 {
		t.Fatalf("DAR uploads: bank=%d counterparty=%d, want 1 each", p1.darUploads, p2.darUploads)
	}
	if len(p1.allocated) != 1 || len(p2.allocated) != 2 {
		t.Fatalf("allocated: bank=%v counterparty=%v", p1.allocated, p2.allocated)
	}
	if len(p1.submitted) != 1 || len(p2.submitted) != 0 {
		t.Fatalf("submitted: bank=%d counterparty=%d, want 1 and 0", len(p1.submitted), len(p2.submitted))
	}
	if rep.Document.Meta.Backend != "sandbox-multi-participant" || rep.Document.Meta.Tier != "T3" {
		t.Fatalf("meta = %+v, want backend=sandbox-multi-participant tier=T3", rep.Document.Meta)
	}
	obs := rep.Document.Steps[0].Observed
	if obs == nil || len(obs.ByParty) != 3 {
		t.Fatalf("observed byParty = %+v, want 3 parties", obs)
	}
	if len(obs.ByParty[rep.Document.Parties["Alice"]].Events) != 1 {
		t.Fatalf("Alice should see 1 event")
	}
	if len(obs.ByParty[rep.Document.Parties["Bob"]].Events) != 1 {
		t.Fatalf("Bob on counterparty should see 1 event")
	}
	if len(obs.ByParty[rep.Document.Parties["Carol"]].Events) != 0 {
		t.Fatalf("Carol on counterparty should see 0 events")
	}
}

func TestRunMultiParticipantMissingDepsFailsClosed(t *testing.T) {
	sc := Scenario{
		Name: "mp-missing",
		Participants: []runmodel.Participant{
			{Name: "p1", Parties: []string{"Alice"}},
			{Name: "p2", Parties: []string{"Bob"}},
		},
		Parties: []string{"Alice", "Bob"},
		Steps:   []Step{{ID: "s1", ActAs: []string{"Alice"}, Create: &Create{Template: "M:T"}}},
	}
	_, err := RunWith(context.Background(), &fakeParticipant{name: "p1"}, sc, Deps{AdminUserID: ledger.DefaultUserID})
	if err == nil || !strings.Contains(err.Error(), "Deps.Participants") {
		t.Fatalf("expected missing Deps.Participants error, got %v", err)
	}
}

type partyListerFunc func(context.Context) ([]string, error)

func (fn partyListerFunc) ListKnownParties(ctx context.Context) ([]string, error) { return fn(ctx) }

var _ = time.Millisecond

// delayedEnd is a ledger-end reader whose offset stays at before until
// delay has passed, then advances by one. It models a late divulgence
// indexed on a non-submitting participant after the old 250 ms settle.
type delayedEnd struct {
	start  time.Time
	delay  time.Duration
	before int64
}

func (d delayedEnd) LedgerEnd(context.Context) (int64, error) {
	if time.Since(d.start) >= d.delay {
		return d.before + 1, nil
	}
	return d.before, nil
}

// TestNonSubmittingParticipantWaitsForLateAdvance fails if a
// non-submitting participant is read after only the old 250 ms settle.
// The ledger end advances at 400 ms, which is after 250 ms and before
// the 5 s witness timeout. The wait must observe that advance.
func TestNonSubmittingParticipantWaitsForLateAdvance(t *testing.T) {
	end := delayedEnd{start: time.Now(), delay: 400 * time.Millisecond, before: 7}
	after, err := syncNonSubmittingParticipant(context.Background(), end, 7)
	if err != nil {
		t.Fatal(err)
	}
	if after <= 7 {
		t.Fatalf("ledger end = %d, want an advance past 7 after the late update", after)
	}
}
