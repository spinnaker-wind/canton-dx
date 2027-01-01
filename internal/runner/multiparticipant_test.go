// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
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
	peers         []*fakeParticipant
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
	// A participant that hosts a party with events records the peer's committed submits.
	n := f.end
	if len(f.eventsByParty) > 0 {
		for _, peer := range f.peers {
			n += int64(len(peer.submitted))
		}
	}
	return n, nil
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
	p2.peers = []*fakeParticipant{p1}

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

// fixedEnd is a ledger end that never changes.
type fixedEnd struct{ n int64 }

func (f fixedEnd) LedgerEnd(context.Context) (int64, error) { return f.n, nil }

// windowObserver rejects an empty or inverted window the way the live
// observer does, and records how often Observe ran.
type windowObserver struct {
	parties      []string
	events       map[string][]Event
	observeCalls int
	emptyCalls   int
	emptyErr     error
}

func (w *windowObserver) Provision(context.Context, string, []string) error { return nil }

func (w *windowObserver) Observe(_ context.Context, before, after int64) ([]Projection, error) {
	w.observeCalls++
	if after <= before {
		return nil, &InconclusiveError{
			Reason: "INCOMPLETE-READ",
			Party:  w.parties[0],
			Detail: "the offset window is empty or inverted",
			Cause:  "stream_error",
		}
	}
	out := make([]Projection, 0, len(w.parties))
	for _, p := range w.parties {
		out = append(out, Projection{Party: p, UserID: "reader-" + p, Events: append([]Event(nil), w.events[p]...)})
	}
	return out, nil
}

// emptyWindowObserver adds ObserveEmpty. A separate type lets a test
// present an observer that does not implement it.
type emptyWindowObserver struct{ *windowObserver }

func (e emptyWindowObserver) ObserveEmpty(context.Context) ([]Projection, error) {
	e.emptyCalls++
	if e.emptyErr != nil {
		return nil, e.emptyErr
	}
	out := make([]Projection, 0, len(e.parties))
	for _, p := range e.parties {
		out = append(out, Projection{Party: p, UserID: "reader-" + p})
	}
	return out, nil
}

func shortWitnessWait(t *testing.T) {
	t.Helper()
	old := mpWitnessTimeout
	mpWitnessTimeout = 20 * time.Millisecond
	t.Cleanup(func() { mpWitnessTimeout = old })
}

func noteEvent() Event {
	return Event{Body: json.RawMessage(`{"CreatedEvent":{"templateId":"pkg:MP:PrivateNote"}}`)}
}

// TestUnchangedNonSubmittingEndIsCompleteEmptyRead: when the
// non-submitting participant's ledger end stays equal to the offset
// before the step, the read is complete and contains no events. It is
// not an inconclusive empty-window stream error.
func TestUnchangedNonSubmittingEndIsCompleteEmptyRead(t *testing.T) {
	shortWitnessWait(t)
	host := &windowObserver{parties: []string{"Alice::bank"}, events: map[string][]Event{
		"Alice::bank": {noteEvent()},
	}}
	remote := &windowObserver{parties: []string{"Bob::cp", "Carol::cp"}}
	obs, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{30}, Observer: host},
			"counterparty": {End: fixedEnd{29}, Observer: emptyWindowObserver{remote}},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp", "Carol::cp"}},
		map[string]bool{"bank": true}, true,
	)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if remote.observeCalls != 0 || remote.emptyCalls != 1 {
		t.Fatalf("counterparty calls: Observe=%d ObserveEmpty=%d, want 0 and 1", remote.observeCalls, remote.emptyCalls)
	}
	if len(obs.ByParty) != 3 {
		t.Fatalf("parties recorded = %d, want 3 (Alice, Bob, Carol)", len(obs.ByParty))
	}
	if len(obs.ByParty["Bob::cp"].Events) != 0 || len(obs.ByParty["Carol::cp"].Events) != 0 {
		t.Fatalf("Bob/Carol events = %d/%d, want 0/0", len(obs.ByParty["Bob::cp"].Events), len(obs.ByParty["Carol::cp"].Events))
	}
	if len(obs.ByParty["Alice::bank"].Events) != 1 {
		t.Fatalf("Alice events = %d, want 1", len(obs.ByParty["Alice::bank"].Events))
	}
}

// TestUnchangedNonSubmittingEndWithoutEmptyReaderFailsClosed: an observer
// that cannot produce a complete empty read still goes through Observe,
// which rejects the empty window. The absence is not treated as a pass.
func TestUnchangedNonSubmittingEndWithoutEmptyReaderFailsClosed(t *testing.T) {
	shortWitnessWait(t)
	host := &windowObserver{parties: []string{"Alice::bank"}}
	remote := &windowObserver{parties: []string{"Bob::cp"}}
	_, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{30}, Observer: host},
			"counterparty": {End: fixedEnd{29}, Observer: remote},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp"}},
		map[string]bool{"bank": true}, true,
	)
	var inc *InconclusiveError
	if !errors.As(err, &inc) {
		t.Fatalf("err = %v, want inconclusive empty-window read", err)
	}
	if remote.observeCalls != 1 {
		t.Fatalf("Observe calls = %d, want 1", remote.observeCalls)
	}
}

// TestInvertedNonSubmittingWindowStillFails: a ledger end that moved
// backwards is not an unchanged empty window, so Observe still rejects it.
func TestInvertedNonSubmittingWindowStillFails(t *testing.T) {
	shortWitnessWait(t)
	host := &windowObserver{parties: []string{"Alice::bank"}}
	remote := &windowObserver{parties: []string{"Bob::cp"}}
	_, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{30}, Observer: host},
			"counterparty": {End: fixedEnd{20}, Observer: emptyWindowObserver{remote}},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp"}},
		map[string]bool{"bank": true}, true,
	)
	if err == nil {
		t.Fatal("inverted window succeeded, want an inconclusive read")
	}
	if remote.emptyCalls != 0 || remote.observeCalls != 1 {
		t.Fatalf("counterparty calls: Observe=%d ObserveEmpty=%d, want 1 and 0", remote.observeCalls, remote.emptyCalls)
	}
}

// TestUnchangedHostWindowStillFails: the submitting participant must
// advance. An unchanged host window is not rewritten as an empty read.
func TestUnchangedHostWindowStillFails(t *testing.T) {
	shortWitnessWait(t)
	host := &windowObserver{parties: []string{"Alice::bank"}}
	remote := &windowObserver{parties: []string{"Bob::cp"}}
	_, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{29}, Observer: emptyWindowObserver{host}},
			"counterparty": {End: fixedEnd{29}, Observer: emptyWindowObserver{remote}},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp"}},
		map[string]bool{"bank": true}, true,
	)
	if err == nil {
		t.Fatal("unchanged host window succeeded, want an inconclusive read")
	}
	if host.emptyCalls != 0 || host.observeCalls != 1 {
		t.Fatalf("host calls: Observe=%d ObserveEmpty=%d, want 1 and 0", host.observeCalls, host.emptyCalls)
	}
}

// TestEmptyReadRightsFailureIsNotACompleteRead: if the rights guard
// fails while producing the empty read, the step stays inconclusive.
func TestEmptyReadRightsFailureIsNotACompleteRead(t *testing.T) {
	shortWitnessWait(t)
	host := &windowObserver{parties: []string{"Alice::bank"}}
	remote := &windowObserver{
		parties:  []string{"Bob::cp"},
		emptyErr: &InconclusiveError{Reason: "INCOMPLETE-READ", Party: "Bob::cp", Detail: "cannot list the reader's rights", Cause: "permission_denied"},
	}
	_, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{30}, Observer: host},
			"counterparty": {End: fixedEnd{29}, Observer: emptyWindowObserver{remote}},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp"}},
		map[string]bool{"bank": true}, true,
	)
	if err == nil {
		t.Fatal("rights failure was treated as a complete empty read")
	}
	if !strings.Contains(err.Error(), "before=29 after=29") {
		t.Fatalf("error %q does not include the offsets", err)
	}
}

// TestAdvancedNonSubmittingParticipantStillReadsWindow: when the
// non-submitting ledger end advances, the normal window read is used,
// so a witness event is not replaced by an empty projection.
func TestAdvancedNonSubmittingParticipantStillReadsWindow(t *testing.T) {
	shortWitnessWait(t)
	host := &windowObserver{parties: []string{"Alice::bank"}}
	remote := &windowObserver{parties: []string{"Bob::cp"}, events: map[string][]Event{
		"Bob::cp": {noteEvent()},
	}}
	obs, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{30}, Observer: host},
			"counterparty": {End: fixedEnd{30}, Observer: emptyWindowObserver{remote}},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp"}},
		map[string]bool{"bank": true}, true,
	)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if remote.emptyCalls != 0 || remote.observeCalls != 1 {
		t.Fatalf("counterparty calls: Observe=%d ObserveEmpty=%d, want 1 and 0", remote.observeCalls, remote.emptyCalls)
	}
	if len(obs.ByParty["Bob::cp"].Events) != 1 {
		t.Fatalf("Bob events = %d, want 1", len(obs.ByParty["Bob::cp"].Events))
	}
}

// TestInformeeHostWhoseEndNeverAdvancesFailsClosed: if the non-submitting
// participant hosts a witness of the submitted transaction and its ledger
// end never advances, the unchanged end is not a complete empty read.
func TestInformeeHostWhoseEndNeverAdvancesFailsClosed(t *testing.T) {
	shortWitnessWait(t)
	host := &windowObserver{parties: []string{"Alice::bank"}}
	remote := &windowObserver{parties: []string{"Bob::cp"}}
	_, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{30}, Observer: host},
			"counterparty": {End: fixedEnd{29}, Observer: emptyWindowObserver{remote}},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp"}},
		map[string]bool{"bank": true, "counterparty": true}, true,
	)
	var inc *InconclusiveError
	if !errors.As(err, &inc) {
		t.Fatalf("err = %v, want inconclusive read", err)
	}
	if remote.emptyCalls != 0 {
		t.Fatalf("ObserveEmpty calls = %d, want 0", remote.emptyCalls)
	}
	if !strings.Contains(err.Error(), "before=29 after=29") {
		t.Fatalf("error %q does not include the offsets", err)
	}
}

// TestUnknownWitnessSetDoesNotTreatUnchangedEndAsEmpty: without a prepared
// witness set, an unchanged non-submitting end stays inconclusive.
func TestUnknownWitnessSetDoesNotTreatUnchangedEndAsEmpty(t *testing.T) {
	shortWitnessWait(t)
	host := &windowObserver{parties: []string{"Alice::bank"}}
	remote := &windowObserver{parties: []string{"Bob::cp"}}
	_, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{30}, Observer: host},
			"counterparty": {End: fixedEnd{29}, Observer: emptyWindowObserver{remote}},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp"}},
		nil, false,
	)
	if err == nil {
		t.Fatal("unknown witness set treated an unchanged end as a complete empty read")
	}
	if remote.emptyCalls != 0 {
		t.Fatalf("ObserveEmpty calls = %d, want 0", remote.emptyCalls)
	}
}

// TestLaggingWitnessParticipantReadsEventsAfterAdvance: a participant
// that hosts a witness and advances within the timeout is read through
// the normal window, so its events are kept.
func TestLaggingWitnessParticipantReadsEventsAfterAdvance(t *testing.T) {
	host := &windowObserver{parties: []string{"Alice::bank"}}
	remote := &windowObserver{parties: []string{"Bob::cp"}, events: map[string][]Event{
		"Bob::cp": {noteEvent()},
	}}
	obs, _, _, err := observeMultiParticipantStep(
		context.Background(),
		map[string]ParticipantDeps{
			"bank":         {End: fixedEnd{30}, Observer: host},
			"counterparty": {End: delayedEnd{start: time.Now(), delay: 400 * time.Millisecond, before: 29}, Observer: emptyWindowObserver{remote}},
		},
		[]string{"bank", "counterparty"},
		"bank", "bank",
		map[string]int64{"bank": 29, "counterparty": 29},
		map[string][]string{"bank": {"Alice::bank"}, "counterparty": {"Bob::cp"}},
		map[string]bool{"bank": true, "counterparty": true}, true,
	)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if remote.emptyCalls != 0 || remote.observeCalls != 1 {
		t.Fatalf("counterparty calls: Observe=%d ObserveEmpty=%d, want 1 and 0", remote.observeCalls, remote.emptyCalls)
	}
	if len(obs.ByParty["Bob::cp"].Events) != 1 {
		t.Fatalf("Bob events = %d, want 1", len(obs.ByParty["Bob::cp"].Events))
	}
}

// TestWitnessHostingParticipantsUsesPreparedTree: the hosting decision
// comes from the prepared transaction's witnesses and the party mapping,
// not from scenario expectations.
func TestWitnessHostingParticipantsUsesPreparedTree(t *testing.T) {
	prep := &PrepareResult{Tree: &prepared.Tree{Roots: []*prepared.Node{{
		ID: "0", Kind: "create",
		Signatories:  []string{"Alice::bank"},
		Stakeholders: []string{"Alice::bank"},
	}}}}
	hosts, known := witnessHostingParticipants(prep, map[string][]string{
		"bank":         {"Alice::bank"},
		"counterparty": {"Bob::cp", "Carol::cp"},
	})
	if !known {
		t.Fatal("witness set should be known")
	}
	if !hosts["bank"] || hosts["counterparty"] {
		t.Fatalf("hosts = %v, want bank only", hosts)
	}

	shared := &PrepareResult{Tree: &prepared.Tree{Roots: []*prepared.Node{{
		ID: "0", Kind: "create",
		Signatories:  []string{"Alice::bank"},
		Stakeholders: []string{"Alice::bank", "Bob::cp"},
	}}}}
	hosts, known = witnessHostingParticipants(shared, map[string][]string{
		"bank":         {"Alice::bank"},
		"counterparty": {"Bob::cp", "Carol::cp"},
	})
	if !known || !hosts["bank"] || !hosts["counterparty"] {
		t.Fatalf("shared hosts = %v known=%v, want bank and counterparty", hosts, known)
	}

	if _, known = witnessHostingParticipants(nil, nil); known {
		t.Fatal("missing prepared tree must leave the witness set unknown")
	}
}

func TestWitnessHostingParticipantsEmptyWitnessSetNotKnown(t *testing.T) {
	// A rollback-only prepared tree produces zero committed witnesses; it must
	// fail closed (known=false) so an unchanged non-submitting ledger end is
	// never treated as a complete empty read.
	prep := &PrepareResult{
		Tree: &prepared.Tree{
			Roots: []*prepared.Node{
				{ID: "r", Kind: "rollback", Children: []*prepared.Node{
					{ID: "c", Kind: "create", InRollback: true, Signatories: []string{"alice::1"}, Stakeholders: []string{"alice::1"}},
				}},
			},
		},
	}
	hosts, known := witnessHostingParticipants(prep, map[string][]string{"p1": {"alice::1"}, "p2": {"bob::1"}})
	if known || len(hosts) != 0 {
		t.Fatalf("empty witness set: hosts=%v known=%t, want empty, false", hosts, known)
	}
}

func TestWitnessHostingParticipantsUndecidedKeyNodeNotKnown(t *testing.T) {
	base := func(child *prepared.Node) *PrepareResult {
		return &PrepareResult{Tree: &prepared.Tree{Roots: []*prepared.Node{{
			ID: "0", Kind: "exercise", Signatories: []string{"alice::1"}, Stakeholders: []string{"alice::1"},
			ActingParties: []string{"alice::1"}, Children: []*prepared.Node{child},
		}}}}
	}
	parts := map[string][]string{"p1": {"alice::1"}, "p2": {"bob::1"}}
	cases := []struct {
		name      string
		child     *prepared.Node
		wantKnown bool
	}{
		{"positive query_by_key", &prepared.Node{ID: "q", Kind: "query_by_key", KeyMaintainers: []string{"alice::1"}, QueryExhaustive: true, QueryFound: true}, false},
		{"non-exhaustive query_by_key", &prepared.Node{ID: "q", Kind: "query_by_key", KeyMaintainers: []string{"alice::1"}}, false},
		{"fetch by key without maintainers", &prepared.Node{ID: "f", Kind: "fetch", Signatories: []string{"alice::1"}, Stakeholders: []string{"alice::1"}, ActingParties: []string{"alice::1"}, ByKey: true}, false},
		{"exercise by key with maintainer outside signatories", &prepared.Node{ID: "x", Kind: "exercise", Signatories: []string{"alice::1"}, Stakeholders: []string{"alice::1"}, ActingParties: []string{"alice::1"}, KeyMaintainers: []string{"bob::1"}, ByKey: true}, false},
		{"fetch with by_key unset and maintainer outside signatories", &prepared.Node{ID: "f", Kind: "fetch", Signatories: []string{"alice::1"}, Stakeholders: []string{"alice::1"}, ActingParties: []string{"alice::1"}, KeyMaintainers: []string{"bob::1"}}, false},
		{"exhaustive negative query_by_key (decided)", &prepared.Node{ID: "q", Kind: "query_by_key", KeyMaintainers: []string{"alice::1"}, QueryExhaustive: true}, true},
		{"fetch by key with valid maintainers (decided)", &prepared.Node{ID: "f", Kind: "fetch", Signatories: []string{"alice::1"}, Stakeholders: []string{"alice::1"}, ActingParties: []string{"alice::1"}, KeyMaintainers: []string{"alice::1"}, ByKey: true}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, known := witnessHostingParticipants(base(c.child), parts)
			if known != c.wantKnown {
				t.Errorf("known = %t, want %t", known, c.wantKnown)
			}
		})
	}
}
