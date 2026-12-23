// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package observe

// This file is the observe-level half of the SPEC section 5 rule 2 fault
// matrix of docs/design/m2-x5-not-visible-faults.md (issue #290): every
// failure of the paging loop ends in an InconclusiveError with the right
// Reason and Cause, the clean twin of each fault completes, and each
// completeness check is shown to be needed by switching it off. The end
// to end half, through a real HTTP client and the evaluator, is
// internal/evaluate/readpath_faults_test.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
)

// scriptLedger is a Fake (test double) whose GetUpdatesPage plays a
// script: call i (from 0) is answered by steps[i]. A call past the end of
// the script is a test bug and fails the test. It records every request.
type scriptLedger struct {
	// t reports an over-long script.
	t *testing.T
	// steps are the scripted answers, in call order.
	steps []func(UpdatesPageRequest) (*UpdatesPage, error)
	// reqs lists every request received.
	reqs []UpdatesPageRequest
}

// CreateUser is not used by collect.
func (s *scriptLedger) CreateUser(context.Context, string, string) error { return nil }

// GrantReadAs is not used by collect.
func (s *scriptLedger) GrantReadAs(context.Context, string, []string) error { return nil }

// GetUpdatesPage answers with the next scripted step.
func (s *scriptLedger) GetUpdatesPage(_ context.Context, req UpdatesPageRequest) (*UpdatesPage, error) {
	i := len(s.reqs)
	s.reqs = append(s.reqs, req)
	if i >= len(s.steps) {
		s.t.Fatalf("the script has %d steps but request %d arrived", len(s.steps), i+1)
	}
	return s.steps[i](req)
}

// page scripts a page answer: bounds lo and hi, next token tok, and the
// raw updates.
func page(lo, hi int64, tok string, updates ...json.RawMessage) func(UpdatesPageRequest) (*UpdatesPage, error) {
	return func(UpdatesPageRequest) (*UpdatesPage, error) {
		return &UpdatesPage{Updates: updates, LowestPageOffsetExclusive: lo, HighestPageOffsetInclusive: hi, NextPageToken: tok}, nil
	}
}

// fail scripts a request error.
func fail(err error) func(UpdatesPageRequest) (*UpdatesPage, error) {
	return func(UpdatesPageRequest) (*UpdatesPage, error) { return nil, err }
}

// created is a transaction update holding one create event at offset off,
// witnessed by the parties in w.
func created(off int64, w ...string) json.RawMessage {
	ws, _ := json.Marshal(w)
	return json.RawMessage(fmt.Sprintf(`{"update":{"Transaction":{"value":{"updateId":"u%d","events":[{"CreatedEvent":{"offset":%d,"nodeId":0,"witnessParties":%s}}]}}}}`, off, off, ws))
}

// faultRow is one observe-level row: a script, the window it is read
// over, and the expected verdict. An empty cause means the read is
// complete (a clean twin).
type faultRow struct {
	// name describes the row.
	name string
	// steps is the script.
	steps []func(UpdatesPageRequest) (*UpdatesPage, error)
	// before and after are the window.
	before, after int64
	// reason and cause are the expected verdict; reason is empty for a
	// complete read.
	reason Reason
	cause  Cause
	// requests is the expected number of ledger calls.
	requests int
}

// errReset is a plain transport-style error with no useful type.
var errReset = errors.New("connection reset by peer")

// timeoutNetErr is a net.Error whose Timeout reports true, the shape of
// an HTTP client timeout.
type timeoutNetErr struct{}

func (timeoutNetErr) Error() string   { return "i/o timeout" }
func (timeoutNetErr) Timeout() bool   { return true }
func (timeoutNetErr) Temporary() bool { return true }

var _ net.Error = timeoutNetErr{}

// faultRows are the observe-level rows. The window is (10, 20] and the
// party is "Charlie"; the clean read is two pages, (10, 14] then (14, 20].
func faultRows() []faultRow {
	two := func(first, second func(UpdatesPageRequest) (*UpdatesPage, error)) []func(UpdatesPageRequest) (*UpdatesPage, error) {
		return []func(UpdatesPageRequest) (*UpdatesPage, error){first, second}
	}
	return []faultRow{
		{name: "clean twin: two pages reach the end", steps: two(page(10, 14, "t1"), page(14, 20, "")), before: 10, after: 20, requests: 2},
		{name: "permission denied (HTTP 403)", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){fail(&ledger.StatusError{Status: 403})}, before: 10, after: 20, reason: IncompleteRead, cause: CausePermissionDenied, requests: 1},
		{name: "unauthenticated (HTTP 401)", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){fail(&ledger.StatusError{Status: 401})}, before: 10, after: 20, reason: IncompleteRead, cause: CauseUnauthenticated, requests: 1},
		{name: "timeout (net timeout error)", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){fail(&url.Error{Op: "Post", URL: "http://x", Err: timeoutNetErr{}})}, before: 10, after: 20, reason: IncompleteRead, cause: CauseTimeout, requests: 1},
		{name: "stream error (HTTP 500)", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){fail(&ledger.StatusError{Status: 500})}, before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 1},
		{name: "stream error in the middle of the read", steps: two(page(10, 14, "t1"), fail(errReset)), before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 2},
		{name: "pruned (error code)", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){fail(&ledger.StatusError{Status: 400, Code: "PARTICIPANT_PRUNED_DATA_ACCESSED"})}, before: 10, after: 20, reason: IncompleteRead, cause: CausePruned, requests: 1},
		{name: "pruned (first page starts late)", steps: two(page(12, 14, "t1"), page(14, 20, "")), before: 10, after: 20, reason: IncompleteRead, cause: CausePruned, requests: 1},
		{name: "a gap between pages", steps: two(page(10, 14, "t1"), page(15, 20, "")), before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 2},
		{name: "an overlap between pages", steps: two(page(10, 14, "t1"), page(12, 20, "")), before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 2},
		{name: "a second page that starts late is not pruned", steps: two(page(10, 14, "t1"), page(16, 20, "")), before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 2},
		{name: "an inverted page range", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){page(10, 8, "")}, before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 1},
		{name: "a nil page", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){func(UpdatesPageRequest) (*UpdatesPage, error) { return nil, nil }}, before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 1},
		{name: "an event outside the window", steps: two(page(10, 14, "t1"), page(14, 20, "", created(25, "Charlie"))), before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 2},
		{name: "a witness set that is not exactly the party", steps: two(page(10, 14, "t1"), page(14, 20, "", created(15, "Charlie", "Alice"))), before: 10, after: 20, reason: WrongPartyRead, cause: CauseStreamError, requests: 2},
		{name: "the last page stops short", steps: two(page(10, 14, "t1"), page(14, 18, "")), before: 10, after: 20, reason: IncompleteRead, cause: CauseNotReachedAfter, requests: 2},
		{name: "the only page stops short", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){page(10, 14, "")}, before: 10, after: 20, reason: IncompleteRead, cause: CauseNotReachedAfter, requests: 1},
		{name: "a token loop t1, t2, t1", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){page(10, 14, "t1"), page(14, 14, "t2"), page(14, 14, "t1")}, before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 3},
		{name: "an unchanged token t1, t1", steps: []func(UpdatesPageRequest) (*UpdatesPage, error){page(10, 14, "t1"), page(14, 14, "t1")}, before: 10, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 2},
		{name: "an empty window", steps: nil, before: 20, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 0},
		{name: "an inverted window", steps: nil, before: 21, after: 20, reason: IncompleteRead, cause: CauseStreamError, requests: 0},
	}
}

// TestRule2FaultRows runs every observe-level row through collect: the
// verdict (reason and cause), the number of ledger calls, and that the
// event list is nil on every failure.
func TestRule2FaultRows(t *testing.T) {
	for _, row := range faultRows() {
		t.Run(row.name, func(t *testing.T) {
			l := &scriptLedger{t: t, steps: row.steps}
			ev, reason, cause, detail := collect(context.Background(), l, "Charlie", row.before, row.after)
			if reason != row.reason || cause != row.cause {
				t.Fatalf("got reason %q cause %q (%s), want reason %q cause %q", reason, cause, detail, row.reason, row.cause)
			}
			if (detail == "") != (row.reason == "") {
				t.Errorf("detail %q does not match reason %q", detail, row.reason)
			}
			if row.reason != "" && ev != nil {
				t.Errorf("a failed read returned %d events", len(ev))
			}
			if len(l.reqs) != row.requests {
				t.Errorf("%d ledger calls, want %d", len(l.reqs), row.requests)
			}
		})
	}
}

// TestPageCapIsNotReachedAfter: a participant that answers every page
// with a fresh token and never a last page ends at the page cap, after
// exactly MaxPages requests, with CauseNotReachedAfter.
func TestPageCapIsNotReachedAfter(t *testing.T) {
	steps := make([]func(UpdatesPageRequest) (*UpdatesPage, error), MaxPages)
	for i := range steps {
		steps[i] = page(10, 10, fmt.Sprintf("fresh-%d", i))
	}
	l := &scriptLedger{t: t, steps: steps}
	_, reason, cause, _ := collect(context.Background(), l, "Charlie", 10, 20)
	if reason != IncompleteRead || cause != CauseNotReachedAfter || len(l.reqs) != MaxPages {
		t.Fatalf("reason %q cause %q after %d requests, want %q %q after %d", reason, cause, len(l.reqs), IncompleteRead, CauseNotReachedAfter, MaxPages)
	}
}

// TestObserveCarriesTheCause: Observe puts the cause on the error it
// returns, for a request failure, and a dial failure is a stream error.
func TestObserveCarriesTheCause(t *testing.T) {
	// dial opens the same scripted ledger for every token.
	l := &scriptLedger{t: t, steps: []func(UpdatesPageRequest) (*UpdatesPage, error){fail(&ledger.StatusError{Status: 403, Code: "PERMISSION_DENIED"})}}
	o, err := New(func(string) (Ledger, error) { return l, nil })
	if err != nil {
		t.Fatal(err)
	}
	o.readers = []Projection{{Party: "Alice::fp", UserID: "u"}}
	_, err = o.Observe(context.Background(), 10, 20)
	var inc *InconclusiveError
	if !errors.As(err, &inc) || inc.Cause != CausePermissionDenied || inc.Reason != IncompleteRead || inc.Party != "Alice::fp" {
		t.Fatalf("got %v, want an INCOMPLETE-READ permission_denied error for Alice::fp", err)
	}
	// A refused dial is a stream error, never a pass and never empty.
	o2, _ := New(func(string) (Ledger, error) { return nil, errors.New("dial refused") })
	o2.readers = []Projection{{Party: "Bob::fp", UserID: "u"}}
	_, err = o2.Observe(context.Background(), 10, 20)
	if !errors.As(err, &inc) || inc.Cause != CauseStreamError {
		t.Fatalf("got %v, want a stream_error", err)
	}
}

// TestClassify pins the error to cause table of the design note, section
// 3.1, including wrapped errors and the precedence of the first match.
func TestClassify(t *testing.T) {
	// wrap wraps err the way the HTTP layer does.
	wrap := func(err error) error { return fmt.Errorf("ledger: POST /x: %w", err) }
	for _, tc := range []struct {
		name string
		err  error
		want Cause
	}{
		{"403", &ledger.StatusError{Status: 403}, CausePermissionDenied},
		{"400 PERMISSION_DENIED", &ledger.StatusError{Status: 400, Code: "PERMISSION_DENIED"}, CausePermissionDenied},
		{"wrapped 403", wrap(&ledger.StatusError{Status: 403}), CausePermissionDenied},
		{"401", &ledger.StatusError{Status: 401}, CauseUnauthenticated},
		{"400 UNAUTHENTICATED", &ledger.StatusError{Status: 400, Code: "UNAUTHENTICATED"}, CauseUnauthenticated},
		{"pruned code", &ledger.StatusError{Status: 400, Code: "PARTICIPANT_PRUNED_DATA_ACCESSED"}, CausePruned},
		{"408", &ledger.StatusError{Status: 408}, CauseTimeout},
		{"504", &ledger.StatusError{Status: 504}, CauseTimeout},
		{"500", &ledger.StatusError{Status: 500}, CauseStreamError},
		{"400 other code", &ledger.StatusError{Status: 400, Code: "INVALID_ARGUMENT"}, CauseStreamError},
		{"deadline exceeded", wrap(context.DeadlineExceeded), CauseTimeout},
		{"net timeout", &url.Error{Op: "Post", URL: "http://x", Err: timeoutNetErr{}}, CauseTimeout},
		{"cancelled", wrap(context.Canceled), CauseStreamError},
		{"plain error", errReset, CauseStreamError},
		{"nil", nil, CauseStreamError},
		// A text that merely says 403 or timeout is not a status: only the
		// error's type and fields count.
		{"text only", errors.New("HTTP 403 timeout PERMISSION_DENIED"), CauseStreamError},
	} {
		if got := classify(tc.err); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestCausesAreDistinctAndNonEmpty: the exported list has six unique,
// non-empty values and returns a fresh slice each call.
func TestCausesAreDistinctAndNonEmpty(t *testing.T) {
	cs := Causes()
	if len(cs) != 6 {
		t.Fatalf("%d causes, want 6", len(cs))
	}
	seen := map[Cause]bool{}
	for _, c := range cs {
		if c == "" || seen[c] {
			t.Errorf("empty or repeated cause %q", c)
		}
		seen[c] = true
	}
	cs[0] = "changed"
	if Causes()[0] == "changed" {
		t.Error("Causes returned a shared slice")
	}
}

// TestReadGuardsAreNeeded switches each completeness check off in turn and
// requires its fault to slip through (a complete read of a view that is
// not complete) or, for the token loop, to degrade to the page-cap cause.
// It also requires the clean twin to complete under every setting, so a
// switch cannot "fix" a row by breaking everything.
func TestReadGuardsAreNeeded(t *testing.T) {
	// mutation names one row and the one check switched off for it.
	type mutation struct {
		// row is the faultRows name.
		row string
		// off returns the guards with the one check off.
		off guards
	}
	full := fullGuards
	with := func(f func(*guards)) guards { g := full; f(&g); return g }
	for _, m := range []mutation{
		{row: "an empty window", off: with(func(g *guards) { g.window = false })},
		{row: "a gap between pages", off: with(func(g *guards) { g.contiguity = false })},
		{row: "an overlap between pages", off: with(func(g *guards) { g.contiguity = false })},
		{row: "pruned (first page starts late)", off: with(func(g *guards) { g.contiguity = false })},
		{row: "the last page stops short", off: with(func(g *guards) { g.reachesAfter = false })},
		{row: "the only page stops short", off: with(func(g *guards) { g.reachesAfter = false })},
		{row: "an unchanged token t1, t1", off: with(func(g *guards) { g.repeatedToken = false })},
	} {
		// find returns the named row.
		var row faultRow
		for _, r := range faultRows() {
			if r.name == m.row {
				row = r
			}
		}
		if row.name == "" {
			t.Fatalf("no row %q", m.row)
		}
		// extend gives a script long enough for the read to run on to its
		// natural end with the check off: the row's own steps, then a
		// final complete page.
		steps := append([]func(UpdatesPageRequest) (*UpdatesPage, error){}, row.steps...)
		switch m.row {
		case "an empty window":
			// With the window check off the read is a request with an
			// empty window and the participant answers with an empty page.
			steps = []func(UpdatesPageRequest) (*UpdatesPage, error){page(row.before, row.before, "")}
		case "an unchanged token t1, t1":
			// Without the repeated-token check the loop runs on; a
			// participant that then ends properly makes the read complete.
			steps = append(steps, page(14, 20, ""))
		}
		l := &scriptLedger{t: t, steps: steps}
		_, reason, cause, _ := collectWith(context.Background(), l, "Charlie", row.before, row.after, m.off)
		switch {
		case m.row == "an empty window" && (reason != "" || cause != ""):
			// With the window check off and after == before == 20, the
			// scripted page (20, 20] counts as the whole window: the read
			// completes although nothing was proved. Reaching here means
			// the check is not the thing that stopped it.
			t.Errorf("%s: with the check off the read should complete, got %q %q", m.row, reason, cause)
		case m.row != "an empty window" && (reason != "" || cause != ""):
			t.Errorf("%s: with the check off the fault should slip through, got %q %q", m.row, reason, cause)
		}
		// The same row with every check on is inconclusive (the row table
		// proves the exact verdict); here only that it differs.
		l2 := &scriptLedger{t: t, steps: steps}
		_, reason2, _, _ := collectWith(context.Background(), l2, "Charlie", row.before, row.after, full)
		if reason2 == "" {
			t.Errorf("%s: with every check on the fault must not complete", m.row)
		}
	}
	// A token loop with the repeated-token check off degrades to the page
	// cap: still inconclusive, but labelled not_reached_after, not
	// stream_error, so the named diagnosis needs the check.
	loop := make([]func(UpdatesPageRequest) (*UpdatesPage, error), MaxPages)
	loop[0] = page(10, 14, "t1")
	for i := 1; i < MaxPages; i++ {
		loop[i] = page(14, 14, "t1")
	}
	l := &scriptLedger{t: t, steps: loop}
	_, reason, cause, _ := collectWith(context.Background(), l, "Charlie", 10, 20, with(func(g *guards) { g.repeatedToken = false }))
	if reason != IncompleteRead || cause != CauseNotReachedAfter {
		t.Errorf("token loop with the check off: got %q %q, want the page-cap verdict", reason, cause)
	}
	// The clean twin completes under every one-off setting.
	for _, g := range []guards{
		with(func(g *guards) { g.window = false }), with(func(g *guards) { g.contiguity = false }),
		with(func(g *guards) { g.reachesAfter = false }), with(func(g *guards) { g.repeatedToken = false }), full,
	} {
		clean := faultRows()[0]
		l := &scriptLedger{t: t, steps: clean.steps}
		if _, reason, cause, d := collectWith(context.Background(), l, "Charlie", clean.before, clean.after, g); reason != "" {
			t.Errorf("clean twin under %+v: %q %q %s", g, reason, cause, d)
		}
	}
	// Every row name used above exists exactly once.
	names := []string{}
	for _, r := range faultRows() {
		names = append(names, r.name)
	}
	if len(names) != len(slices.Compact(slices.Sorted(slices.Values(names)))) {
		t.Error("duplicate row names")
	}
}

// ListUserRights is not used by collect; the rights guard has its own
// tests (observe_test.go). It answers as Alice::fp's correct reader.
func (l *scriptLedger) ListUserRights(ctx context.Context, userID string) ([]Right, error) {
	return []Right{{Kind: "CanReadAs", Party: "Alice::fp"}}, nil
}
