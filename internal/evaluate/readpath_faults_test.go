// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file is the end-to-end half of the SPEC section 5 rule 2 fault
// matrix of docs/design/m2-x5-not-visible-faults.md (issue #290,
// criterion M2-X5). Every row injects one failure into a local HTTP test
// server that plays the participant's JSON Ledger API, runs the real
// pipeline
//
//	ledger.Client (HTTP) -> observe.Observer (paging, checks, causes)
//	  -> PartyReadsFromObserve (bridge) -> Evaluate
//
// for "not_visible Charlie Iou:Iou" plus the invariant "never Charlie",
// and requires the verdict of the design note's oracle table at three
// layers: the observe error (reason, cause and the failing party), the
// evidence the bridge builds, and the final entry reasons and exit code.
// Each fault row is also run as its own clean twin (the same wiring with
// no fault) and must pass with exit 0, and the failing twin T02 shows the
// matrix can end in a fail. Nothing here contacts a network other than the
// loopback test server.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/observe"
)

// respFn is one scripted answer of the test participant to one request.
type respFn func(w http.ResponseWriter, r *http.Request)

// The parties of the fixture, as the participant knows them, and their
// symbolic names. They are read in this order (the Provision order).
const (
	alicePID, bobPID, charliePID = "Alice::fp", "Bob::fp", "Charlie::fp"
	// readTimeout is the HTTP client timeout of the reader clients: long
	// enough for a loopback reply, short enough to keep the timeout rows
	// quick.
	readTimeout = 250 * time.Millisecond
)

// symbols maps ledger party ids to symbolic names, as the runner will.
var symbols = map[string]string{alicePID: "Alice", bobPID: "Bob", charliePID: "Charlie"}

// jsonReply answers with status and a JSON body.
func jsonReply(status int, body string) respFn {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// pageReply answers 200 with one page: bounds lo and hi, next-page token
// tok (omitted when empty) and the raw updates.
func pageReply(lo, hi int64, tok string, updates ...string) respFn {
	tokField := ""
	if tok != "" {
		tokField = fmt.Sprintf(`,"nextPageToken":%q`, tok)
	}
	return jsonReply(200, fmt.Sprintf(`{"updates":[%s],"lowestPageOffsetExclusive":%d,"highestPageOffsetInclusive":%d%s}`, strings.Join(updates, ","), lo, hi, tokField))
}

// stall never answers until the client gives up (its timeout cancels the
// request context) or five seconds pass.
func stall(_ http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(5 * time.Second):
	}
}

// drop closes the connection without sending a reply.
func drop(w http.ResponseWriter, _ *http.Request) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			_ = conn.Close()
		}
	}
}

// checkpoint is an OffsetCheckpoint update at offset off.
func checkpoint(off int64) string {
	return fmt.Sprintf(`{"update":{"OffsetCheckpoint":{"value":{"offset":%d}}}}`, off)
}

// iouTx is a transaction update holding one Iou create event at offset
// off, witnessed by the parties in w (a JSON list body like "\"Alice::fp\"").
func iouTx(off int64, w ...string) string {
	q := make([]string, len(w))
	for i, p := range w {
		q[i] = fmt.Sprintf("%q", p)
	}
	return fmt.Sprintf(`{"update":{"Transaction":{"value":{"updateId":"upd-1","events":[{"CreatedEvent":{"offset":%d,"nodeId":0,"witnessParties":[%s],"templateId":"%s:Iou:Iou","packageName":"iou"}}]}}}}`, off, strings.Join(q, ","), pkgID)
}

// cleanScript is the clean read of one party over (10, 20]: two pages,
// (10, 14] with token tok, then (14, 20] with the Iou create at offset 15
// when sees is true, and a checkpoint at 20. Two pages exercise the
// paging in every row.
func cleanScript(party, tok string, sees bool) []respFn {
	second := []string{checkpoint(20)}
	if sees {
		second = []string{iouTx(15, party), checkpoint(20)}
	}
	return []respFn{pageReply(10, 14, tok), pageReply(14, 20, "", second...)}
}

// neverEnding is a script that answers every page with a fresh token and
// never a last page, for as many pages as the reader will ask for.
func neverEnding() []respFn {
	s := []respFn{pageReply(10, 14, "n0")}
	for i := 1; i < observe.MaxPages+2; i++ {
		s = append(s, pageReply(14, 14, fmt.Sprintf("n%d", i)))
	}
	return s
}

// participant is the in-process test participant: it serves the user
// calls with canned success, the updates pages from per-party scripts and
// the submission from one scripted answer.
type participant struct {
	// srv is the loopback HTTP server.
	srv *httptest.Server
	// mu guards next and overrun.
	mu sync.Mutex
	// scripts maps a party id to its page answers, in request order.
	scripts map[string][]respFn
	// next counts the page requests served per party.
	next map[string]int
	// overrun lists the parties asked for more pages than scripted; a
	// non-empty list is a test bug and fails the row.
	overrun []string
	// submit answers the submission.
	submit respFn
}

// newParticipant starts the test participant. scripts maps party ids to
// their page scripts; submit is the submission answer.
func newParticipant(t *testing.T, scripts map[string][]respFn, submit respFn) *participant {
	p := &participant{scripts: scripts, next: map[string]int{}, submit: submit}
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/users", func(w http.ResponseWriter, r *http.Request) {
		// Echo the request body: the client checks the user id in it.
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/v2/users/", jsonReply(200, `{}`))
	mux.HandleFunc("/v2/commands/submit-and-wait-for-transaction", func(w http.ResponseWriter, r *http.Request) { p.submit(w, r) })
	mux.HandleFunc("/v2/updates/get-updates-page", func(w http.ResponseWriter, r *http.Request) {
		// req is just enough of the request to find the party read.
		var req struct {
			UpdateFormat struct {
				IncludeTransactions struct {
					EventFormat struct {
						FiltersByParty map[string]json.RawMessage `json:"filtersByParty"`
					} `json:"eventFormat"`
				} `json:"includeTransactions"`
			} `json:"updateFormat"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		parties := make([]string, 0, 1)
		for k := range req.UpdateFormat.IncludeTransactions.EventFormat.FiltersByParty {
			parties = append(parties, k)
		}
		if len(parties) != 1 {
			http.Error(w, "need exactly one party", http.StatusBadRequest)
			return
		}
		p.mu.Lock()
		party := parties[0]
		i := p.next[party]
		p.next[party]++
		var fn respFn
		if i < len(p.scripts[party]) {
			fn = p.scripts[party][i]
		} else {
			p.overrun = append(p.overrun, party)
		}
		p.mu.Unlock()
		if fn == nil {
			http.Error(w, "script exhausted", http.StatusInternalServerError)
			return
		}
		fn(w, r)
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

// httpLedger adapts a *ledger.Client to observe.Ledger by plain
// conversion, exactly as cmd/cdx/testobserve.go does for production.
type httpLedger struct{ c *ledger.Client }

func (l httpLedger) CreateUser(ctx context.Context, id, party string) error {
	return l.c.CreateUser(ctx, id, party)
}

func (l httpLedger) GrantReadAs(ctx context.Context, id string, parties []string) error {
	if len(parties) == 1 {
		grantedParty.Store(id, parties[0])
	}
	return l.c.GrantReadAs(ctx, id, parties)
}

// ListUserRights answers as a correctly provisioned reader would: one
// CanReadAs right for the party recorded at grant time. The read-path
// faults under test are on the updates stream, not the rights guard
// (covered in internal/observe).
func (l httpLedger) ListUserRights(ctx context.Context, id string) ([]observe.Right, error) {
	if p, ok := grantedParty.Load(id); ok {
		return []observe.Right{{Kind: "CanReadAs", Party: p.(string)}}, nil
	}
	rs, err := l.c.ListUserRights(ctx, id)
	out := make([]observe.Right, 0, len(rs))
	for _, r := range rs {
		out = append(out, observe.Right{Kind: r.Kind, Party: r.Party})
	}
	return out, err
}

// grantedParty records, per reader user id, the party GrantReadAs gave it.
var grantedParty sync.Map

func (l httpLedger) GetUpdatesPage(ctx context.Context, req observe.UpdatesPageRequest) (*observe.UpdatesPage, error) {
	pg, err := l.c.GetUpdatesPage(ctx, ledger.UpdatesPageRequest(req))
	if err != nil {
		return nil, err
	}
	return &observe.UpdatesPage{Updates: pg.Updates, LowestPageOffsetExclusive: pg.LowestPageOffsetExclusive,
		HighestPageOffsetInclusive: pg.HighestPageOffsetInclusive, NextPageToken: pg.NextPageToken}, nil
}

// faultRow is one row of the design note's oracle table, section 4.
type faultRow struct {
	// id is the row id shared with the design note.
	id string
	// charlie, bob and alice replace the clean page script of that party
	// when non-nil. submit replaces the clean submission answer.
	charlie, bob []respFn
	submit       respFn
	// blankID makes the committed step's update id blank before it is
	// handed to the evaluator (B04).
	blankID bool
	// before and after are the window; zero values mean (10, 20].
	before, after int64
	// charlieSees makes Charlie's clean stream hold the Iou (T02).
	charlieSees bool

	// stepStatus is the step status the submission must give.
	stepStatus StepStatus
	// obsReason and obsCause are the expected observe verdict; an empty
	// reason means Observe must succeed (or must not run, for a step that
	// did not commit). failedParty is the symbolic party the bridge must
	// give the cause to, status is that cause as a ReadStatus; for a clean
	// read both are empty.
	obsReason   observe.Reason
	obsCause    observe.Cause
	failedParty string
	status      ReadStatus
	// wantOutcome, wantReason and wantCode are the expectation for BOTH
	// the not_visible entry and the never entry, and the exit code.
	wantOutcome exitcode.Outcome
	wantReason  string
	wantCode    exitcode.Code
	// neverReason, when non-empty, replaces wantReason for the never
	// entry only (B02: every step was rejected, so never has no evidence).
	neverReason string
}

// readFault builds a row for a Charlie read fault: Observe must fail on
// Charlie with cause, and both entries must be inconclusive with the
// INCOMPLETE-READ reason of that cause.
func readFault(id string, reason observe.Reason, cause observe.Cause, charlie ...respFn) faultRow {
	return faultRow{id: id, charlie: charlie, stepStatus: StepCommitted, obsReason: reason, obsCause: cause, failedParty: "Charlie",
		status: ReadStatus(cause), wantOutcome: I, wantReason: "INCOMPLETE-READ:" + strings.ToUpper(string(cause)), wantCode: exitcode.Inconclusive}
}

// submitFault builds a row for a submission fault: the step does not
// commit, so nothing is read and both entries carry reason.
func submitFault(id string, status StepStatus, reason string, submit respFn) faultRow {
	return faultRow{id: id, submit: submit, stepStatus: status, wantOutcome: I, wantReason: reason, wantCode: exitcode.Inconclusive}
}

// withNever sets the reason the never entry must carry when it differs
// from the not_visible entry's.
func withNever(r faultRow, reason string) faultRow {
	r.neverReason = reason
	return r
}

// faultRows is the oracle table of the design note, in its order.
func faultRows() []faultRow {
	denied := `{"code":"PERMISSION_DENIED"}`
	unauth := `{"code":"UNAUTHENTICATED"}`
	rows := []faultRow{
		{id: "T01", stepStatus: StepCommitted, wantOutcome: P, wantCode: exitcode.OK},
		{id: "T02", charlieSees: true, stepStatus: StepCommitted, wantOutcome: F, wantReason: ReasonObservedPresent, wantCode: exitcode.AssertionFailed},

		submitFault("B01", StepNotRun, ReasonStepNotRun, jsonReply(200, `{"events":[]}`)),
		withNever(submitFault("B02", StepRejected, ReasonStepRejected, jsonReply(409, `{"code":"LOCAL_VERDICT_LOCKED_CONTRACTS"}`)), ReasonNoEvidence),
		submitFault("B03", StepNotRun, ReasonStepNotRun, stall),
		{id: "B04", blankID: true, stepStatus: StepCommitted, wantOutcome: I, wantReason: ReasonUnconfirmedCommit, wantCode: exitcode.Inconclusive},

		readFault("C01", observe.IncompleteRead, observe.CausePermissionDenied, jsonReply(403, `{}`)),
		readFault("C02", observe.IncompleteRead, observe.CausePermissionDenied, jsonReply(400, denied)),
		readFault("C03", observe.IncompleteRead, observe.CauseUnauthenticated, jsonReply(401, `{}`)),
		readFault("C04", observe.IncompleteRead, observe.CauseUnauthenticated, jsonReply(400, unauth)),
		readFault("C05", observe.IncompleteRead, observe.CauseTimeout, stall),
		readFault("C06", observe.IncompleteRead, observe.CauseTimeout, jsonReply(504, `{}`)),
		readFault("C07", observe.IncompleteRead, observe.CauseStreamError, jsonReply(500, `{}`)),
		readFault("C08", observe.IncompleteRead, observe.CauseStreamError, drop),
		readFault("C09", observe.IncompleteRead, observe.CauseStreamError, jsonReply(200, `this is not json`)),
		readFault("C10", observe.IncompleteRead, observe.CauseStreamError, jsonReply(200, `{"updates":[]}`)),
		readFault("C11", observe.IncompleteRead, observe.CauseStreamError, pageReply(10, 14, "c1"), jsonReply(500, `{}`)),
		readFault("C12", observe.IncompleteRead, observe.CauseStreamError, pageReply(10, 14, "c1"), pageReply(14, 20, "", `{"update":{"Reassigned":{"value":{}}}}`)),
		readFault("C13", observe.IncompleteRead, observe.CauseStreamError, pageReply(10, 14, "c1"), pageReply(15, 20, "")),
		readFault("C14", observe.IncompleteRead, observe.CauseStreamError, pageReply(10, 14, "c1"), pageReply(12, 20, "")),
		readFault("C15", observe.IncompleteRead, observe.CauseStreamError, pageReply(10, 14, "c1"), pageReply(14, 20, "", iouTx(25, charliePID))),
		readFault("C16", observe.WrongPartyRead, observe.CauseStreamError, pageReply(10, 14, "c1"), pageReply(14, 20, "", iouTx(15, charliePID, alicePID))),

		readFault("P01", observe.IncompleteRead, observe.CausePruned, jsonReply(400, `{"code":"PARTICIPANT_PRUNED_DATA_ACCESSED"}`)),
		readFault("P02", observe.IncompleteRead, observe.CausePruned, pageReply(12, 14, "c1"), pageReply(14, 20, "")),

		readFault("D01", observe.IncompleteRead, observe.CauseNotReachedAfter, pageReply(10, 14, "c1"), pageReply(14, 18, "")),
		readFault("D02", observe.IncompleteRead, observe.CauseNotReachedAfter, pageReply(10, 14, "")),
		readFault("D03", observe.IncompleteRead, observe.CauseNotReachedAfter, neverEnding()...),
		readFault("D04", observe.IncompleteRead, observe.CauseStreamError, pageReply(10, 14, "t1"), pageReply(14, 14, "t2"), pageReply(14, 14, "t1")),
		readFault("D05", observe.IncompleteRead, observe.CauseStreamError, pageReply(10, 14, "t1"), pageReply(14, 14, "t1")),
	}
	// E01: Bob, read before Charlie, is refused, so Charlie is never read.
	e01 := faultRow{id: "E01", bob: []respFn{jsonReply(403, denied)}, stepStatus: StepCommitted, obsReason: observe.IncompleteRead,
		obsCause: observe.CausePermissionDenied, failedParty: "Bob", status: ReadPermissionDenied,
		wantOutcome: I, wantReason: "INCOMPLETE-READ:NO_READ", wantCode: exitcode.Inconclusive}
	// E02: an empty window; no request is sent, the first party (Alice)
	// carries the stream error and Charlie is never read.
	e02 := faultRow{id: "E02", before: 20, after: 20, stepStatus: StepCommitted, obsReason: observe.IncompleteRead,
		obsCause: observe.CauseStreamError, failedParty: "Alice", status: ReadStreamError,
		wantOutcome: I, wantReason: "INCOMPLETE-READ:NO_READ", wantCode: exitcode.Inconclusive}
	return append(rows, e01, e02)
}

// rowRun is everything one execution of a row produced.
type rowRun struct {
	// stepStatus is the step status the submission produced.
	stepStatus StepStatus
	// observeErr is Observe's error (nil when it succeeded or did not run).
	observeErr error
	// reads is the bridge's result, nil when Observe did not run.
	reads map[string]PartyRead
	// in is the evaluator input built from the row.
	in Input
	// res is the evaluation under full guards.
	res Result
	// overrun lists parties asked for more pages than scripted.
	overrun []string
}

// stepFromSubmit mirrors the runner's mapping of a submission to the
// step status and rule 2 (b): no error is a commit (confirmed only by a
// non-blank update id), an HTTP 400 or 409 is a rejection, any other
// error means the step did not run.
func stepFromSubmit(upd *ledger.Update, err error) (StepStatus, string) {
	if err == nil {
		return StepCommitted, upd.ID
	}
	var se *ledger.StatusError
	if errors.As(err, &se) && (se.Status == 400 || se.Status == 409) {
		return StepRejected, ""
	}
	return StepNotRun, ""
}

// execute runs one row through the real pipeline. The evaluator input is
// returned so a test can evaluate it again under another config. twin
// removes every fault from the row (its clean twin) while keeping the
// wiring.
func execute(t *testing.T, row faultRow, twin bool) rowRun {
	t.Helper()
	if twin {
		row = faultRow{id: row.id, stepStatus: StepCommitted}
	}
	scripts := map[string][]respFn{
		alicePID:   cleanScript(alicePID, "a1", true),
		bobPID:     cleanScript(bobPID, "b1", true),
		charliePID: cleanScript(charliePID, "c1", row.charlieSees),
	}
	if row.bob != nil {
		scripts[bobPID] = row.bob
	}
	if row.charlie != nil {
		scripts[charliePID] = row.charlie
	}
	submit := row.submit
	if submit == nil {
		submit = jsonReply(200, `{"updateId":"upd-1","events":[]}`)
	}
	p := newParticipant(t, scripts, submit)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// The acting user submits the step.
	actor, err := ledger.New(p.srv.URL, ledger.WithTimeout(readTimeout))
	if err != nil {
		t.Fatal(err)
	}
	upd, subErr := actor.SubmitAndWait(ctx, ledger.SubmitRequest{CommandID: "c", UserID: "acting", ActAs: []string{alicePID}, Commands: []json.RawMessage{json.RawMessage(`{}`)}})
	status, updateID := stepFromSubmit(upd, subErr)
	if row.blankID {
		updateID = ""
	}
	run := rowRun{stepStatus: status}

	ev := StepEvidence{Status: status}
	if status == StepCommitted {
		ev.CommitConfirmed = CommitConfirmed(updateID)
		ev.Roots = []RootAction{{Kind: derive.KindCreate, Signatories: L("Alice")}}
		ev.Derived = plain(t)
		// The observer reads every party's view of the window.
		dial := func(tok string) (observe.Ledger, error) {
			c, err := ledger.New(p.srv.URL, ledger.WithAuthorization("Bearer "+tok), ledger.WithTimeout(readTimeout))
			if err != nil {
				return nil, err
			}
			return httpLedger{c}, nil
		}
		obs, err := observe.New(dial)
		if err != nil {
			t.Fatal(err)
		}
		if err := obs.Provision(ctx, "participant_admin", []string{alicePID, bobPID, charliePID}); err != nil {
			t.Fatalf("provision: %v", err)
		}
		before, after := cmpOr(row.before, 10), cmpOr(row.after, 20)
		projs, oerr := obs.Observe(ctx, before, after)
		run.observeErr = oerr
		reads, berr := PartyReadsFromObserve(symbols, projs, oerr)
		if berr != nil {
			t.Fatalf("bridge: %v", berr)
		}
		run.reads, ev.Reads = reads, reads
	}
	run.in = Input{Steps: []Step{{ID: "s1", Expect: notVis("Charlie", "Iou:Iou"), Evidence: ev}}, Invariants: never("Charlie")}
	res, err := Evaluate(run.in)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	run.res = res
	p.mu.Lock()
	run.overrun = slices.Clone(p.overrun)
	p.mu.Unlock()
	return run
}

// cmpOr returns v, or def when v is zero.
func cmpOr(v, def int64) int64 {
	if v == 0 {
		return def
	}
	return v
}

// checkRun verifies a run against its row at the three layers and
// returns every mismatch.
func checkRun(row faultRow, run rowRun) []string {
	var bad []string
	if len(run.overrun) > 0 {
		bad = append(bad, fmt.Sprintf("the reader asked for more pages than scripted: %v", run.overrun))
	}
	if run.stepStatus != row.stepStatus {
		bad = append(bad, fmt.Sprintf("step status %q, want %q", run.stepStatus, row.stepStatus))
	}
	// Layer 1: the observe verdict.
	var inc *observe.InconclusiveError
	switch {
	case row.obsReason == "" && run.observeErr != nil:
		bad = append(bad, fmt.Sprintf("Observe failed unexpectedly: %v", run.observeErr))
	case row.obsReason != "" && !errors.As(run.observeErr, &inc):
		bad = append(bad, fmt.Sprintf("Observe error %v is not an InconclusiveError", run.observeErr))
	case row.obsReason != "" && (inc.Reason != row.obsReason || inc.Cause != row.obsCause):
		bad = append(bad, fmt.Sprintf("Observe reason %q cause %q, want %q %q", inc.Reason, inc.Cause, row.obsReason, row.obsCause))
	}
	// Layer 2: the evidence the bridge built.
	if row.obsReason != "" && run.reads != nil {
		if len(run.reads) != 1 || run.reads[row.failedParty].Status != row.status {
			bad = append(bad, fmt.Sprintf("bridge reads %v, want only %s=%s", run.reads, row.failedParty, row.status))
		}
	}
	if row.obsReason == "" && run.stepStatus == StepCommitted {
		for _, who := range []string{"Alice", "Bob", "Charlie"} {
			if run.reads[who].Status != ReadComplete {
				bad = append(bad, who+" read is not complete")
			}
		}
	}
	// Layer 3: the entries and the exit code. Both the not_visible entry
	// and the never entry carry the same verdict.
	if len(run.res.Entries) != 2 {
		return append(bad, fmt.Sprintf("%d entries, want 2", len(run.res.Entries)))
	}
	for i, e := range run.res.Entries {
		want := row.wantReason
		if i == 1 && row.neverReason != "" {
			want = row.neverReason
		}
		if e.Outcome != row.wantOutcome || e.Reason != want {
			bad = append(bad, fmt.Sprintf("entry %s: %s %q, want %s %q", e.ID, e.Outcome, e.Reason, row.wantOutcome, want))
		}
	}
	if got := run.res.Code(); got != row.wantCode {
		bad = append(bad, fmt.Sprintf("exit code %d, want %d", got, row.wantCode))
	}
	return bad
}

// TestFaultMatrixEndToEnd runs every row of the oracle table through the
// real pipeline and its clean twin. A row that is not T01 or T02 must be
// inconclusive (exit 6); its twin must pass (exit 0).
func TestFaultMatrixEndToEnd(t *testing.T) {
	for _, row := range faultRows() {
		t.Run(row.id, func(t *testing.T) {
			run := execute(t, row, false)
			if bad := checkRun(row, run); len(bad) > 0 {
				t.Errorf("fault: %s", strings.Join(bad, "; "))
			}
			// The clean twin: same wiring, no fault, must pass with exit 0.
			twin := faultRow{id: row.id, stepStatus: StepCommitted, wantOutcome: P, wantCode: exitcode.OK}
			if bad := checkRun(twin, execute(t, row, true)); len(bad) > 0 {
				t.Errorf("clean twin: %s", strings.Join(bad, "; "))
			}
			// The never-pass rule, stated directly: no row but T01 may end
			// at exit 0, and a fault row is never a pass.
			if row.id != "T01" && run.res.Code() == exitcode.OK {
				t.Error("a faulted row ended in exit 0")
			}
		})
	}
}

// TestCompletenessGuardIsNeededEndToEnd switches the evaluator's rule 2
// completeness guard off and requires every read, commit-confirmation
// fault to turn into a pass (exit 0): with the guard on they are exit 6,
// so the guard is what stands between a broken read and a green run. The
// submission faults (B01 to B03) are decided by the step status, not by
// this guard, and T01 and T02 are not faults.
func TestCompletenessGuardIsNeededEndToEnd(t *testing.T) {
	off := fullGuards
	off.completeness = false
	for _, row := range faultRows() {
		if strings.HasPrefix(row.id, "T") || slices.Contains([]string{"B01", "B02", "B03"}, row.id) {
			continue
		}
		t.Run(row.id, func(t *testing.T) {
			run := execute(t, row, false)
			if run.res.Code() != exitcode.Inconclusive {
				t.Fatalf("guard on: exit %d, want 6", run.res.Code())
			}
			res, err := evaluate(run.in, off)
			if err != nil {
				t.Fatal(err)
			}
			if res.Code() != exitcode.OK {
				t.Errorf("guard off: exit %d, want 0 (the fault must slip through without the guard)", res.Code())
			}
		})
	}
}

// idRe finds a row id at the start of an oracle table row of the design
// note.
var idRe = regexp.MustCompile(`(?m)^\| ([A-Z][0-9]{2}) \|`)

// coverageProblems compares the design note's row ids with the tested
// rows' ids (same ids, same order), and requires every read status except
// complete to be produced by some row, every observe cause to be a valid
// non-complete ReadStatus, and every row to be unique. It returns one
// sentence per problem.
func coverageProblems(docIDs, rowIDs []string, produced []ReadStatus, causes []observe.Cause) []string {
	var bad []string
	if !slices.Equal(docIDs, rowIDs) {
		bad = append(bad, fmt.Sprintf("design note rows %v differ from test rows %v", docIDs, rowIDs))
	}
	seen := map[string]bool{}
	for _, id := range rowIDs {
		if seen[id] {
			bad = append(bad, "duplicate row "+id)
		}
		seen[id] = true
	}
	for _, st := range readStatuses {
		if st != ReadComplete && !slices.Contains(produced, st) {
			bad = append(bad, "no row produces read status "+string(st))
		}
	}
	for _, c := range causes {
		if statusOfCause(c) != ReadStatus(c) || c == observe.Cause(ReadComplete) {
			bad = append(bad, "observe cause "+string(c)+" is not an evaluator read status")
		}
	}
	for _, st := range readStatuses {
		if st != ReadComplete && !slices.Contains(causes, observe.Cause(st)) {
			bad = append(bad, "read status "+string(st)+" has no observe cause")
		}
	}
	return bad
}

// matrixFacts returns the ids and produced statuses of the real matrix.
func matrixFacts() (ids []string, produced []ReadStatus) {
	for _, r := range faultRows() {
		ids = append(ids, r.id)
		if r.status != "" {
			produced = append(produced, r.status)
		}
	}
	return ids, produced
}

// TestFaultMatrixMatchesDesignNote keeps the written oracle table and the
// tested rows in step and proves the matrix covers every non-complete
// ReadStatus and every observe cause.
func TestFaultMatrixMatchesDesignNote(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "internal", "design", "m2-x5-not-visible-faults.md"))
	if err != nil {
		t.Fatal(err)
	}
	// Only section 4 holds the oracle table; later tables reuse ids.
	text := string(b)
	from, to := strings.Index(text, "\n## 4."), strings.Index(text, "\n## 5.")
	if from < 0 || to < from {
		t.Fatal("design note sections 4 and 5 not found")
	}
	var docIDs []string
	for _, m := range idRe.FindAllStringSubmatch(text[from:to], -1) {
		docIDs = append(docIDs, m[1])
	}
	ids, produced := matrixFacts()
	if bad := coverageProblems(docIDs, ids, produced, observe.Causes()); len(bad) > 0 {
		t.Errorf("coverage: %s", strings.Join(bad, "; "))
	}
}

// TestCoverageCheckerCanFail is the failing twin of the coverage check:
// it feeds the checker a missing row, an extra row, a reordered table, a
// duplicate, an unproduced status and a cause with no status, and
// requires each to be reported, and a good input to be clean.
func TestCoverageCheckerCanFail(t *testing.T) {
	ids, produced := matrixFacts()
	causes := observe.Causes()
	if bad := coverageProblems(ids, ids, produced, causes); len(bad) != 0 {
		t.Fatalf("a good input reported problems: %v", bad)
	}
	for name, run := range map[string]func() []string{
		"doc row missing":  func() []string { return coverageProblems(ids[1:], ids, produced, causes) },
		"test row missing": func() []string { return coverageProblems(ids, ids[1:], produced, causes) },
		"reordered": func() []string {
			r := slices.Clone(ids)
			r[0], r[1] = r[1], r[0]
			return coverageProblems(ids, r, produced, causes)
		},
		"duplicate row": func() []string {
			return coverageProblems(append(slices.Clone(ids), ids[0]), append(slices.Clone(ids), ids[0]), produced, causes)
		},
		"status not produced": func() []string {
			return coverageProblems(ids, ids, slices.DeleteFunc(slices.Clone(produced), func(s ReadStatus) bool { return s == ReadPruned }), causes)
		},
		"cause without a status": func() []string { return coverageProblems(ids, ids, produced, append(slices.Clone(causes), "made_up")) },
		"status without a cause": func() []string { return coverageProblems(ids, ids, produced, causes[1:]) },
	} {
		if len(run()) == 0 {
			t.Errorf("%s: the coverage check did not notice", name)
		}
	}
}

// TestCheckRunCanFail is the failing twin of checkRun: a clean run
// judged against a fault row, and a fault run judged against the clean
// expectation, must both be reported.
func TestCheckRunCanFail(t *testing.T) {
	rows := faultRows()
	clean, fault := rows[0], rows[6] // T01 and C01
	if bad := checkRun(clean, execute(t, clean, false)); len(bad) != 0 {
		t.Fatalf("T01 reported problems: %v", bad)
	}
	if len(checkRun(fault, execute(t, clean, false))) == 0 {
		t.Error("a clean run satisfied a fault row")
	}
	if len(checkRun(clean, execute(t, fault, false))) == 0 {
		t.Error("a fault run satisfied the clean row")
	}
}
