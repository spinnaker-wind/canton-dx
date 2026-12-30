// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
)

// fakeDeps is a Fake (test double) for the DARUploader, LedgerEnder,
// Observer, and TokenSource seams. It records every call so tests can check order
// and arguments. The zero value uploads, reads ledger ends 1, 2, 3, and
// so on, and observes one event per party.
type fakeDeps struct {
	// led is the ledger Fake; uploads record its AllocateParty count so
	// a test can prove DARs were uploaded before any party existed.
	led *Fake
	// uploads holds each uploaded DAR's bytes, in call order.
	uploads []string
	// allocsAtUpload is led.Allocates at each UploadDAR call.
	allocsAtUpload []int
	// deadline is the context deadline seen by the last UploadDAR call;
	// hasDeadline reports whether that context had one.
	deadline    time.Time
	hasDeadline bool
	// end is the last ledger end returned; each LedgerEnd adds one.
	end int64
	// provisions holds the admin user and party ids of each Provision.
	provisions [][]string
	// windows holds the (before, after) pair of each Observe call.
	windows [][2]int64
	// uploadErr, provisionErr, and observeErr, when set, are returned
	// by UploadDAR, Provision, and Observe.
	uploadErr, provisionErr, observeErr error
	// tokenCalls counts Token calls; RunWith must never make one.
	tokenCalls int
	// extraParty, when set, is an unprovisioned party id that Observe
	// adds a projection for; repeatFirst makes Observe add a second
	// projection for the first provisioned party.
	extraParty  string
	repeatFirst bool
	// badBody makes every observed event body invalid JSON.
	badBody bool
}

// Token counts the call and returns a fixed token, so a test can show
// RunWith never asks a TokenSource for a token.
//
// The context is unused.
//
// The first result is a fixed test token; the error is always nil.
func (f *fakeDeps) Token(context.Context) (string, error) {
	f.tokenCalls++
	return "test-token-never-read", nil
}

// UploadDAR records dar and the ledger allocate count at call time.
//
// ctx is checked for a deadline, so a test can see RunWith's bound.
//
// dar is the DAR bytes RunWith read through safeio.
//
// The error result is f.uploadErr.
func (f *fakeDeps) UploadDAR(ctx context.Context, dar []byte) error {
	f.uploads = append(f.uploads, string(dar))
	if f.led != nil {
		f.allocsAtUpload = append(f.allocsAtUpload, f.led.Allocates)
	}
	f.deadline, f.hasDeadline = ctx.Deadline()
	return f.uploadErr
}

// LedgerEnd returns the next ledger end (1, 2, 3, ...).
//
// The context is unused.
//
// The first result is the new offset; the error result is always nil.
func (f *fakeDeps) LedgerEnd(context.Context) (int64, error) {
	f.end++
	return f.end, nil
}

// Provision records adminUserID followed by parties.
//
// The context is unused.
//
// adminUserID is the caller-supplied admin user.
//
// parties are the allocated ledger party ids, in Scenario.Parties order.
//
// The error result is f.provisionErr.
func (f *fakeDeps) Provision(_ context.Context, adminUserID string, parties []string) error {
	f.provisions = append(f.provisions, append([]string{adminUserID}, parties...))
	return f.provisionErr
}

// Observe records the window and returns one event, whose body names
// the window end, for each party id given to the last Provision call,
// so tests can prove the report is keyed by the allocated party id.
//
// The context is unused.
//
// before and after are the ledger offsets bounding the read.
//
// The first result is one projection per provisioned party, or nil
// when f.observeErr is set.
//
// The error result is f.observeErr.
func (f *fakeDeps) Observe(_ context.Context, before, after int64) ([]Projection, error) {
	f.windows = append(f.windows, [2]int64{before, after})
	if f.observeErr != nil {
		return nil, f.observeErr
	}
	// body is a minimal created-event object for the window end.
	body, _ := json.Marshal(map[string]any{"offset": after, "kind": "created"})
	if f.badBody {
		body = []byte("{bad")
	}
	// projs collects one projection per provisioned party.
	var projs []Projection
	// party is each party id from the last Provision call.
	for _, party := range f.provisions[len(f.provisions)-1][1:] {
		projs = append(projs, Projection{Party: party, UserID: "reader-" + party, Events: []Event{{Offset: after, Kind: "CreatedEvent", Body: body}}})
	}
	if f.extraParty != "" {
		projs = append(projs, Projection{Party: f.extraParty, UserID: "reader-extra"})
	}
	if f.repeatFirst {
		projs = append(projs, Projection{Party: projs[0].Party, UserID: "reader-repeat"})
	}
	return projs, nil
}

// darWorkspace writes each name in names as a DAR file whose bytes are
// the name itself, under a fresh temporary directory.
//
// t is the test harness that owns the temporary directory.
//
// names are workspace-relative file names, for example "a.dar".
//
// The result is the workspace directory path.
func darWorkspace(t *testing.T, names ...string) string {
	t.Helper()
	// dir is the per-test workspace root removed by the harness.
	dir := t.TempDir()
	// name is each DAR file to create.
	for _, name := range names {
		// err is a failure to write the DAR file.
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// threeSteps is a scenario of three Alice creates, so a stop after the
// first step leaves two steps to record as skipped.
//
// first sets the first step's Fails flag.
//
// The result is a valid Scenario with one party, Alice.
func threeSteps(first bool) Scenario {
	return Scenario{Name: "dar-observe", Parties: []string{"Alice"}, Steps: []Step{stepWithFails("one", first, ""), stepWithFails("two", false, ""), stepWithFails("three", false, "")}}
}

// TestInterruptedStepIsInconclusive verifies that a Fails:true step
// ended by a deadline or cancellation, not decided by the ledger, never
// passes: its JUnit case and fails assertion are inconclusive, the run
// stops, and the later steps are recorded as skipped. It covers a bare
// context.DeadlineExceeded, a wrapped context.Canceled, and a plain
// rejection returned after the run context was cancelled.
//
// t is the Go test harness used to record failures.
//
// Why: a timed-out or cancelled run must not report expected failures
// as passes.
func TestInterruptedStepIsInconclusive(t *testing.T) {
	// submitErr is each submit error; nil means cancel the run, then reject.
	for _, submitErr := range []error{context.DeadlineExceeded, errors.Join(errors.New("submit"), context.Canceled), nil} {
		// ctx is the run context; cancel ends it for the nil row.
		ctx, cancel := context.WithCancel(context.Background())
		// led fails the first submit with submitErr.
		led := &Fake{Reject: func(ledger.SubmitRequest) error {
			if submitErr == nil {
				cancel()
				return ledgerRejection("DAML_AUTHORIZATION_ERROR")
			}
			return submitErr
		}}
		// rep is the run result; err must be nil.
		rep, err := RunWith(ctx, led, threeSteps(true), Deps{AdminUserID: "admin"})
		cancel()
		if err != nil || len(led.Submits) != 1 || rep.Suite.Cases[0].Outcome != exitcode.OutcomeInconclusive || rep.Document.Assertions[0].Outcome != string(exitcode.OutcomeInconclusive) || rep.Document.Steps[2].Status != "skipped" {
			t.Errorf("submit error %v: err=%v report=%+v, want an inconclusive case and assertion and skipped later steps", submitErr, err, rep)
		}
	}
}

// TestTransportErrorNeverPassesFailsStep is a probe-style test: after
// Alice's create, a negative step (Bob archives Alice's contract) and a
// privacy step (Bob exercises a choice on a contract only Alice sees)
// are each marked Fails, and the fake ledger refuses the connection
// for that step. The probe must be inconclusive, never a pass, and the
// run must stop with the later step skipped.
//
// t is the Go test harness used to record failures.
//
// Why: an unreachable participant is not a ledger rejection, so it
// must not satisfy an expected failure.
func TestTransportErrorNeverPassesFailsStep(t *testing.T) {
	// refused has the shape the ledger client returns for a refused
	// connection: a wrapped *url.Error around a *net.OpError.
	refused := fmt.Errorf("ledger: POST /v2/commands/submit-and-wait: %w", &url.Error{Op: "Post", URL: "http://127.0.0.1:1/v2/commands/submit-and-wait", Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}})
	// probe is the negative step, then the privacy step.
	for _, probe := range []Step{
		{ID: "negative", ActAs: []string{"Bob"}, Fails: true, Exercise: &Exercise{Contract: "$issue.created[Iou:Iou]", Choice: "Archive", Args: map[string]any{}}},
		{ID: "privacy", ActAs: []string{"Bob"}, Fails: true, Exercise: &Exercise{Contract: "$issue.created[Iou:Iou]", Choice: "Transfer", Args: map[string]any{"newOwner": "$Bob"}}},
	} {
		// led refuses the connection for the probe step only.
		led := &Fake{Reject: func(req ledger.SubmitRequest) error {
			if strings.HasSuffix(req.CommandID, "-"+probe.ID) {
				return refused
			}
			return nil
		}}
		// sc is create, probe, then a step that must be skipped.
		sc := Scenario{Name: "probe", Parties: []string{"Alice", "Bob"}, Steps: []Step{stepWithFails("issue", false, ""), probe, stepWithFails("after", false, "")}}
		// rep is the run result; err must be nil.
		rep, err := RunWith(context.Background(), led, sc, Deps{AdminUserID: "admin"})
		if err != nil || len(rep.Suite.Cases) != 2 || rep.Suite.Cases[1].Outcome != exitcode.OutcomeInconclusive || rep.Document.Assertions[1].Outcome != string(exitcode.OutcomeInconclusive) || rep.Document.Steps[2].Status != "skipped" {
			t.Errorf("probe %s: err=%v report=%+v, want an inconclusive probe and a skipped later step", probe.ID, err, rep)
		}
	}
}

// clientLedger allocates parties through Fake but submits through a
// real ledger.Client, so a test sees the client's own submit errors.
type clientLedger struct {
	// Fake allocates parties; its SubmitAndWait is not used.
	*Fake
	// client submits every command to a local test server.
	client *ledger.Client
}

// SubmitAndWait submits req through the real ledger client.
//
// ctx and req are passed to the client unchanged.
//
// The result is the client's update and error.
func (c clientLedger) SubmitAndWait(ctx context.Context, req ledger.SubmitRequest) (*ledger.Update, error) {
	return c.client.SubmitAndWait(ctx, req)
}

// answer returns a handler that answers with HTTP status and body.
//
// status is the HTTP status code to send; body is sent as JSON.
//
// The result is the test server's handler.
func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// coded returns a JSON ledger error body with code.
//
// code is the ledger error code id.
//
// The result is the body text.
func coded(code string) string {
	return `{"code":"` + code + `","cause":"refused"}`
}

// TestSubmitErrorsFromLedgerClient runs a step marked Fails against
// the real ledger client and a local server, so the runner's reading
// of the client's *ledger.StatusError is pinned end to end. Only
// an HTTP 400 or 409 answer whose body decodes as a ledger error with
// a listed rejection code, including CONTRACT_NOT_ACTIVE, counts as a
// ledger rejection and passes the step with its reason. A listed
// inconclusive code (such as INVALID_TOKEN or DUPLICATE_COMMAND), a code not
// on either list (such as CONTRACT_NOT_FOUND, or a code that only
// contains a listed code), a bare or undecodable 409 or 400, any 404
// (even with a rejection code), a 500, 503, or 429, a body over the
// client's size limit, a client timeout, a refused connection, and a
// connection dropped mid-body are inconclusive with the reason kept,
// and the run stops with the later steps skipped.
//
// t is the Go test harness used to record failures.
//
// Why: a crashed, overloaded, or misrouted ledger, a proxy in front
// of it, or a request the ledger never evaluated must never turn a
// negative test green.
func TestSubmitErrorsFromLedgerClient(t *testing.T) {
	// auth is a rejection-code body, to show the status alone decides.
	auth := coded("DAML_AUTHORIZATION_ERROR")
	// cases are the server behaviors and whether each is a rejection;
	// a nil serve means a refused connection, and timeout, when set,
	// is the client's timeout.
	cases := []struct {
		name    string
		serve   http.HandlerFunc
		pass    bool
		timeout time.Duration
	}{
		{"HTTP 400 DAML_AUTHORIZATION_ERROR", answer(http.StatusBadRequest, auth), true, 0},
		{"HTTP 400 DAML_INTERPRETATION_ERROR", answer(http.StatusBadRequest, coded("DAML_INTERPRETATION_ERROR")), true, 0},
		{"HTTP 400 UNHANDLED_EXCEPTION", answer(http.StatusBadRequest, coded("UNHANDLED_EXCEPTION")), true, 0},
		{"HTTP 400 INTERPRETATION_USER_ERROR", answer(http.StatusBadRequest, coded("INTERPRETATION_USER_ERROR")), true, 0},
		{"HTTP 400 TEMPLATE_PRECONDITION_VIOLATED", answer(http.StatusBadRequest, coded("TEMPLATE_PRECONDITION_VIOLATED")), true, 0},
		{"HTTP 409 CONTRACT_NOT_ACTIVE", answer(http.StatusConflict, coded("CONTRACT_NOT_ACTIVE")), true, 0},
		{"HTTP 400 CONTRACT_NOT_ACTIVE", answer(http.StatusBadRequest, coded("CONTRACT_NOT_ACTIVE")), true, 0},
		{"HTTP 409 LOCAL_VERDICT_LOCKED_CONTRACTS", answer(http.StatusConflict, coded("LOCAL_VERDICT_LOCKED_CONTRACTS")), true, 0},
		{"HTTP 400 LOCAL_VERDICT_LOCKED_CONTRACTS", answer(http.StatusBadRequest, coded("LOCAL_VERDICT_LOCKED_CONTRACTS")), true, 0},
		{"HTTP 409 DUPLICATE_CONTRACT_KEY", answer(http.StatusConflict, coded("DUPLICATE_CONTRACT_KEY")), true, 0},
		{"HTTP 409 INCONSISTENT_CONTRACT_KEY", answer(http.StatusConflict, coded("INCONSISTENT_CONTRACT_KEY")), true, 0},
		{"HTTP 400 INVALID_TOKEN", answer(http.StatusBadRequest, coded("INVALID_TOKEN")), false, 0},
		{"HTTP 400 INVALID_ARGUMENT", answer(http.StatusBadRequest, coded("INVALID_ARGUMENT")), false, 0},
		{"HTTP 400 INVALID_FIELD", answer(http.StatusBadRequest, coded("INVALID_FIELD")), false, 0},
		{"HTTP 400 MISSING_FIELD", answer(http.StatusBadRequest, coded("MISSING_FIELD")), false, 0},
		{"HTTP 400 COMMAND_PREPROCESSING_FAILED", answer(http.StatusBadRequest, coded("COMMAND_PREPROCESSING_FAILED")), false, 0},
		{"HTTP 400 DAML_INTERPRETER_INVALID_ARGUMENT", answer(http.StatusBadRequest, coded("DAML_INTERPRETER_INVALID_ARGUMENT")), false, 0},
		{"HTTP 400 LEDGER_TIME_OUTSIDE_BOUNDS", answer(http.StatusBadRequest, coded("LEDGER_TIME_OUTSIDE_BOUNDS")), false, 0},
		{"HTTP 409 DUPLICATE_COMMAND", answer(http.StatusConflict, coded("DUPLICATE_COMMAND")), false, 0},
		{"HTTP 400 unknown code", answer(http.StatusBadRequest, coded("SOME_LEDGER_ERROR")), false, 0},
		// CONTRACT_NOT_FOUND is not a listed rejection code, so a 400 carrying it is inconclusive.
		{"HTTP 400 CONTRACT_NOT_FOUND", answer(http.StatusBadRequest, coded("CONTRACT_NOT_FOUND")), false, 0},
		{"HTTP 400 code containing a listed code", answer(http.StatusBadRequest, coded("XDAML_AUTHORIZATION_ERROR")), false, 0},
		{"bare HTTP 409", answer(http.StatusConflict, ""), false, 0},
		{"undecodable HTTP 409", answer(http.StatusConflict, "<html>conflict</html>"), false, 0},
		{"bare HTTP 400", answer(http.StatusBadRequest, "{}"), false, 0},
		{"HTTP 500", answer(http.StatusInternalServerError, auth), false, 0},
		{"HTTP 503", answer(http.StatusServiceUnavailable, auth), false, 0},
		{"HTTP 429", answer(http.StatusTooManyRequests, auth), false, 0},
		{"HTTP 404", answer(http.StatusNotFound, auth), false, 0},
		{"HTTP 404 CONTRACT_NOT_ACTIVE", answer(http.StatusNotFound, coded("CONTRACT_NOT_ACTIVE")), false, 0},
		{"HTTP 404 LOCAL_VERDICT_LOCKED_CONTRACTS", answer(http.StatusNotFound, coded("LOCAL_VERDICT_LOCKED_CONTRACTS")), false, 0},
		{"HTTP 404 CONTRACT_KEY_NOT_FOUND", answer(http.StatusNotFound, coded("CONTRACT_KEY_NOT_FOUND")), false, 0},
		// D-4 (issue #292 slice 2): a 404 with exactly CONTRACT_NOT_FOUND is a
		// ledger rejection (category not_found), so the expected failure passes.
		{"HTTP 404 CONTRACT_NOT_FOUND", answer(http.StatusNotFound, coded("CONTRACT_NOT_FOUND")), true, 0},
		{"bare HTTP 404", answer(http.StatusNotFound, ""), false, 0},
		{"HTTP 400 body over the size limit", answer(http.StatusBadRequest, `{"code":"DAML_AUTHORIZATION_ERROR","pad":"`+strings.Repeat("x", 1<<20)+`"}`), false, 0},
		{"client timeout", func(http.ResponseWriter, *http.Request) { time.Sleep(300 * time.Millisecond) }, false, 50 * time.Millisecond},
		{"connection refused", nil, false, 0},
		{"mid-body drop", func(w http.ResponseWriter, _ *http.Request) {
			// conn and buf are the raw connection; err is a failed hijack.
			conn, buf, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"updateId\":")
			_ = buf.Flush()
			_ = conn.Close()
		}, false, 0},
	}
	// tc is the current row; the index is unused.
	for _, tc := range cases {
		// srv is the local ledger stand-in for this row; a refused row
		// closes it first so its address refuses connections.
		srv := httptest.NewServer(tc.serve)
		if tc.serve == nil {
			srv.Close()
		}
		// opts sets the client timeout for a timeout row.
		var opts []ledger.Option
		if tc.timeout > 0 {
			opts = append(opts, ledger.WithTimeout(tc.timeout))
		}
		// client is the real ledger client; err is a bad base URL.
		client, err := ledger.New(srv.URL, opts...)
		if err != nil {
			t.Fatal(err)
		}
		// rep is the run result; err must be nil.
		rep, err := RunWith(context.Background(), clientLedger{Fake: &Fake{}, client: client}, threeSteps(true), Deps{AdminUserID: "admin"})
		srv.Close()
		// want is the step's outcome; wantNext is step two's status.
		want, wantNext := exitcode.OutcomeInconclusive, "skipped"
		if tc.pass {
			want, wantNext = exitcode.OutcomePass, "failed"
		}
		if err != nil || rep.Suite.Cases[0].Outcome != want || rep.Document.Assertions[0].Outcome != string(want) || rep.Document.Assertions[0].Reason == "" || rep.Document.Steps[1].Status != wantNext {
			t.Errorf("%s: err=%v report=%+v, want %s with a reason and next step %q", tc.name, err, rep, want, wantNext)
		}
	}
}

// TestHardFailAnswersFromLedgerClient runs a step marked Fails against
// the real ledger client and a local server whose answer is a 3xx, a
// 401 or 403 whatever its body, UNAUTHENTICATED or PERMISSION_DENIED
// on a 400 or 409, or a 200 the client cannot use. Each is a hard
// failure: the JUnit case and fails assertion are "fail" with a
// "hard failure: " reason, and the run stops with the later steps
// skipped.
//
// t is the Go test harness used to record failures.
//
// Why: an auth, config, or routing problem must be loud, never a pass
// and never hidden as inconclusive.
func TestHardFailAnswersFromLedgerClient(t *testing.T) {
	// cases are the server answers that must hard-fail the step.
	cases := []struct {
		name  string
		serve http.HandlerFunc
	}{
		{"HTTP 302", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(http.StatusFound)
		}},
		{"HTTP 401 with a rejection code", answer(http.StatusUnauthorized, coded("DAML_AUTHORIZATION_ERROR"))},
		{"HTTP 401 INVALID_TOKEN", answer(http.StatusUnauthorized, coded("INVALID_TOKEN"))},
		{"bare HTTP 403", answer(http.StatusForbidden, "")},
		{"HTTP 403 with a rejection code", answer(http.StatusForbidden, coded("DAML_AUTHORIZATION_ERROR"))},
		{"HTTP 400 UNAUTHENTICATED", answer(http.StatusBadRequest, coded("UNAUTHENTICATED"))},
		{"HTTP 409 PERMISSION_DENIED", answer(http.StatusConflict, coded("PERMISSION_DENIED"))},
		{"undecodable 200", answer(http.StatusOK, "{not json")},
		{"HTTP 200 without an update id", answer(http.StatusOK, "{}")},
	}
	// tc is the current row; the index is unused.
	for _, tc := range cases {
		// srv is the local ledger stand-in for this row.
		srv := httptest.NewServer(tc.serve)
		// client is the real ledger client; err is a bad base URL.
		client, err := ledger.New(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		// rep is the run result; err must be nil.
		rep, err := RunWith(context.Background(), clientLedger{Fake: &Fake{}, client: client}, threeSteps(true), Deps{AdminUserID: "admin"})
		srv.Close()
		if err != nil || rep.Suite.Cases[0].Outcome != exitcode.OutcomeFail || rep.Document.Assertions[0].Outcome != string(exitcode.OutcomeFail) || !strings.HasPrefix(rep.Document.Assertions[0].Reason, "hard failure: ledger: ") || rep.Document.Steps[1].Status != "skipped" {
			t.Errorf("%s: err=%v report=%+v, want a hard failure and a skipped next step", tc.name, err, rep)
		}
	}
}

// TestHardFailAnswerOnStepNotMarkedFailsIsInconclusive verifies that
// a hard-failure answer, a 401 from the real ledger client, on a step
// not marked Fails is inconclusive: the JUnit case is inconclusive
// and the next step is skipped.
//
// t is the Go test harness used to record failures.
//
// Why: this is the current behaviour; a hard-failure answer is a hard
// failure only on a step marked Fails.
func TestHardFailAnswerOnStepNotMarkedFailsIsInconclusive(t *testing.T) {
	// srv answers every request with a bare 401.
	srv := httptest.NewServer(answer(http.StatusUnauthorized, ""))
	defer srv.Close()
	// client is the real ledger client; err is a bad base URL.
	client, err := ledger.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	// rep is the run result; err must be nil.
	rep, err := RunWith(context.Background(), clientLedger{Fake: &Fake{}, client: client}, threeSteps(false), Deps{AdminUserID: "admin"})
	if err != nil || rep.Suite.Cases[0].Outcome != exitcode.OutcomeInconclusive || rep.Document.Steps[1].Status != "skipped" {
		t.Errorf("err=%v report=%+v, want an inconclusive first step", err, rep)
	}
}

// TestHardFailReasonIsSanitized verifies that the reason of a step
// marked Fails that ends with a hard-failure answer has terminal
// escape sequences removed, in both the JUnit case and the fails
// assertion.
//
// t is the Go test harness used to record failures.
//
// Why: the reason carries the ledger client's error text.
func TestHardFailReasonIsSanitized(t *testing.T) {
	// led fails every submit with a hard-failure text carrying an ESC.
	led := &Fake{Reject: func(ledger.SubmitRequest) error { return errors.New("ledger: decode update: \x1b[31mbad") }}
	// rep is the run result; err must be nil.
	rep, err := RunWith(context.Background(), led, threeSteps(true), Deps{AdminUserID: "admin"})
	if err != nil || rep.Suite.Cases[0].Outcome != exitcode.OutcomeFail || !strings.HasPrefix(rep.Suite.Cases[0].Reason, "hard failure: ") || strings.Contains(rep.Suite.Cases[0].Reason, "\x1b") || strings.Contains(rep.Document.Assertions[0].Reason, "\x1b") {
		t.Errorf("err=%v report=%+v, want a sanitized hard-failure reason", err, rep)
	}
}

// TestUntypedLedgerTextIsInconclusive verifies that an untyped error
// carrying the client's exact rejection wording, alone or with a note
// or a trailing newline after its "; code=<CODE>" ending, is
// inconclusive.
//
// t is the Go test harness used to record failures.
//
// Why: the runner reads a rejection from *ledger.StatusError with
// errors.As, never from error text, so text alone cannot pass a Fails step.
func TestUntypedLedgerTextIsInconclusive(t *testing.T) {
	// suffix is the text appended after a rejection's code.
	for _, suffix := range []string{"", " (retry)", "\n"} {
		// led fails every submit with the client's wording plus suffix.
		led := &Fake{Reject: func(ledger.SubmitRequest) error {
			return errors.New("ledger: POST /v2/commands/submit-and-wait-for-transaction: HTTP 409: body content-type=application/json; bytes=27; sha256=0123456789abcdef; code=DAML_AUTHORIZATION_ERROR" + suffix)
		}}
		// rep is the run result; err must be nil.
		rep, err := RunWith(context.Background(), led, threeSteps(true), Deps{AdminUserID: "admin"})
		if err != nil || rep.Suite.Cases[0].Outcome != exitcode.OutcomeInconclusive || rep.Document.Steps[1].Status != "skipped" {
			t.Errorf("suffix %q: err=%v report=%+v, want an inconclusive first step", suffix, err, rep)
		}
	}
}

// TestNewlineInLedgerTextIsInconclusive verifies that an untyped
// rejection text with a newline before its "; code=<CODE>" ending is
// inconclusive.
//
// t is the Go test harness used to record failures.
//
// Why: only a *ledger.StatusError is a rejection, so no untyped text,
// however it is laid out, may pass a Fails step.
func TestNewlineInLedgerTextIsInconclusive(t *testing.T) {
	// text is a rejection with a newline before its code.
	text := strings.Replace(ledgerRejection("DAML_AUTHORIZATION_ERROR").Error(), "; code=", "\n; code=", 1)
	// led fails every submit with text.
	led := &Fake{Reject: func(ledger.SubmitRequest) error { return errors.New(text) }}
	// rep is the run result; err must be nil.
	rep, err := RunWith(context.Background(), led, threeSteps(true), Deps{AdminUserID: "admin"})
	if err != nil || rep.Suite.Cases[0].Outcome != exitcode.OutcomeInconclusive || rep.Document.Steps[1].Status != "skipped" {
		t.Errorf("err=%v report=%+v, want an inconclusive first step", err, rep)
	}
}

// TestPrefixedLedgerTextIsInconclusive verifies that a wrapped error
// that is not a *ledger.StatusError is inconclusive, even when its
// text reads as a ledger rejection.
//
// t is the Go test harness used to record failures.
//
// Why: only the ledger client's typed answer may pass a Fails step,
// not a wrapper or a custom Ledger that quotes its text.
func TestPrefixedLedgerTextIsInconclusive(t *testing.T) {
	// led fails every submit with a wrapped, untyped rejection text.
	led := &Fake{Reject: func(ledger.SubmitRequest) error {
		return fmt.Errorf("retry: %w", errors.New(ledgerRejection("DAML_AUTHORIZATION_ERROR").Error()))
	}}
	// rep is the run result; err must be nil.
	rep, err := RunWith(context.Background(), led, threeSteps(true), Deps{AdminUserID: "admin"})
	if err != nil || rep.Suite.Cases[0].Outcome != exitcode.OutcomeInconclusive || rep.Document.Steps[1].Status != "skipped" {
		t.Errorf("err=%v report=%+v, want an inconclusive first step", err, rep)
	}
}

// TestSelectorTypoIsHardFailure verifies that a Fails step whose
// contract names an unknown step, whose selector matches no template,
// or whose arguments name an unknown party, is a hard failure: its
// JUnit case and fails assertion are "fail", the run stops, and the
// later step is skipped.
//
// t is the Go test harness used to record failures.
//
// Why: a typo in the scenario is an authoring error, so it must never
// satisfy an expected failure or be reported as inconclusive.
func TestSelectorTypoIsHardFailure(t *testing.T) {
	// typo is a Fails step with an unknown step reference, then one
	// with a selector typo, then one with an unknown party name.
	for _, typo := range []Step{
		stepWithFails("typo", true, "$nostep.created[Iou:Iou]"),
		stepWithFails("typo", true, "$issue.created[Iou:Iuo]"),
		{ID: "typo", ActAs: []string{"Alice"}, Fails: true, Create: &Create{Template: "Iou:Iou", Args: map[string]any{"owner": "$Alcie"}}},
	} {
		// sc is a committed create, the typo, then a step to skip.
		sc := Scenario{Name: "typo", Parties: []string{"Alice"}, Steps: []Step{stepWithFails("issue", false, ""), typo, stepWithFails("after", false, "")}}
		// rep is the run result; err must be nil.
		rep, err := RunWith(context.Background(), &Fake{}, sc, Deps{AdminUserID: "admin"})
		if err != nil || len(rep.Suite.Cases) != 2 || rep.Suite.Cases[1].Outcome != exitcode.OutcomeFail || rep.Document.Assertions[1].Outcome != string(exitcode.OutcomeFail) || rep.Document.Steps[2].Status != "skipped" {
			t.Errorf("typo %+v: err=%v report=%+v, want a failing case and assertion and a skipped later step", typo, err, rep)
		}
	}
}

// garbled is a test Ledger that commits like Fake but returns events
// that are not a JSON array for the step whose id is bad.
type garbled struct {
	// Fake supplies party allocation and every other submit.
	*Fake
	// bad is the step id whose committed events are unparseable.
	bad string
}

// SubmitAndWait commits req through Fake, then replaces the events of
// the bad step with a JSON object.
//
// ctx is passed to Fake; req is the submit request.
//
// The result is Fake's update and error, with garbled events for bad.
func (g garbled) SubmitAndWait(ctx context.Context, req ledger.SubmitRequest) (*ledger.Update, error) {
	// upd is Fake's committed update; err is its error.
	upd, err := g.Fake.SubmitAndWait(ctx, req)
	if err == nil && strings.HasSuffix(req.CommandID, "-"+g.bad) {
		upd.Events = json.RawMessage(`{"not":"an array"}`)
	}
	return upd, err
}

// TestUnparseableEventsIsHardFailure verifies that a committed submit
// whose events cannot be parsed is a hard failure, even on a Fails
// step: the case and assertion are "fail" and the run stops.
//
// t is the Go test harness used to record failures.
//
// Why: the ledger accepted the command, so it did not reject it, and
// the runner cannot tell what was created.
func TestUnparseableEventsIsHardFailure(t *testing.T) {
	// sc is a Fails step with garbled events, then a step to skip.
	sc := Scenario{Name: "garbled", Parties: []string{"Alice"}, Steps: []Step{stepWithFails("bad", true, ""), stepWithFails("after", false, "")}}
	// rep is the run result; err must be nil.
	rep, err := RunWith(context.Background(), garbled{Fake: &Fake{}, bad: "bad"}, sc, Deps{AdminUserID: "admin"})
	if err != nil || len(rep.Suite.Cases) != 1 || rep.Suite.Cases[0].Outcome != exitcode.OutcomeFail || rep.Document.Assertions[0].Outcome != string(exitcode.OutcomeFail) || rep.Document.Steps[1].Status != "skipped" {
		t.Errorf("err=%v report=%+v, want a failing case and assertion and a skipped later step", err, rep)
	}
}

// TestRunWithDepsFailClosed verifies that every unsafe or incomplete
// Deps combination is rejected with an error before any party is
// allocated or any command is submitted (Fail closed), using a
// Table-driven test.
//
// t is the Go test harness used to spawn subtests.
//
// Why: a missing admin user, an empty acting user under auth, an
// escaping DAR path, or a typed-nil seam must stop the run before it
// touches the ledger, not part-way through.
func TestRunWithDepsFailClosed(t *testing.T) {
	// ws is a workspace holding valid DARs "a.dar" and "-a.dar" (a
	// flag-shaped name safeio refuses), and an empty one.
	ws := darWorkspace(t, "a.dar", "-a.dar")
	// err is a failure to write the empty DAR file.
	if err := os.WriteFile(filepath.Join(ws, "empty.dar"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// typedNil is a nil *fakeDeps that is non-nil inside an interface.
	var typedNil *fakeDeps
	// cases lists each rejected configuration.
	cases := []struct {
		// name identifies the row in subtest logs.
		name string
		// dars is Scenario.DARs for the row.
		dars []string
		// deps builds the row's Deps from a fresh fakeDeps.
		deps func(f *fakeDeps) Deps
	}{
		{"DARs without an uploader", []string{"a.dar"}, func(*fakeDeps) Deps { return Deps{AdminUserID: "admin", Workspace: ws} }},
		{"typed-nil uploader", []string{"a.dar"}, func(*fakeDeps) Deps { return Deps{AdminUserID: "admin", Workspace: ws, Uploader: typedNil} }},
		{"DAR path escaping the workspace", []string{"../a.dar"}, func(f *fakeDeps) Deps { return Deps{AdminUserID: "admin", Workspace: ws, Uploader: f} }},
		{"DAR path with a leading dash", []string{"-a.dar"}, func(f *fakeDeps) Deps { return Deps{AdminUserID: "admin", Workspace: ws, Uploader: f} }},
		{"absolute DAR path", []string{filepath.Join(ws, "a.dar")}, func(f *fakeDeps) Deps { return Deps{AdminUserID: "admin", Workspace: ws, Uploader: f} }},
		{"empty DAR file", []string{"empty.dar"}, func(f *fakeDeps) Deps { return Deps{AdminUserID: "admin", Workspace: ws, Uploader: f} }},
		{"upload error", []string{"a.dar"}, func(f *fakeDeps) Deps {
			f.uploadErr = errors.New("boom")
			return Deps{AdminUserID: "admin", Workspace: ws, Uploader: f}
		}},
		{"typed-nil observer", nil, func(f *fakeDeps) Deps { return Deps{End: f, Observer: typedNil, AdminUserID: "admin"} }},
		{"observer without a ledger end reader", nil, func(f *fakeDeps) Deps { return Deps{Observer: f, AdminUserID: "admin"} }},
		{"empty admin user without an observer", nil, func(*fakeDeps) Deps { return Deps{} }},
		{"token source with an empty acting user", nil, func(f *fakeDeps) Deps { return Deps{AdminUserID: "admin", Tokens: f} }},
		{"typed-nil token source", nil, func(*fakeDeps) Deps { return Deps{AdminUserID: "admin", ActingUserID: "alice-user", Tokens: typedNil} }},
		{"negative timeout", nil, func(*fakeDeps) Deps { return Deps{AdminUserID: "admin", Timeout: -time.Second} }},
	}
	// tc is the current row; the index is unused.
	for _, tc := range cases {
		// sub is the subtest handle for this row.
		t.Run(tc.name, func(sub *testing.T) {
			// led is the ledger Fake that must see zero calls.
			led := &Fake{}
			// sc is the three-step scenario, carrying the row's DARs.
			sc := threeSteps(false)
			sc.DARs = tc.dars
			// The report is discarded because the run must fail.
			// err must be non-nil.
			if _, err := RunWith(context.Background(), led, sc, tc.deps(&fakeDeps{led: led})); err == nil {
				sub.Fatal("RunWith succeeded, want error")
			}
			if led.Allocates != 0 || len(led.Submits) != 0 {
				sub.Errorf("ledger calls before failing: allocates=%d submits=%d", led.Allocates, len(led.Submits))
			}
		})
	}
}

// TestDARsUploadInOrderBeforeAllocate verifies that Scenario.DARs are
// read through safeio from the workspace and uploaded in order before
// the first AllocateParty, that an empty DARs list makes no upload,
// and that RunWith bounds the run with the default timeout.
//
// t is the Go test harness used to record failures.
//
// Why: a template must be on the ledger before a step can use it, and
// a hung ledger must not hold a run open without limit.
func TestDARsUploadInOrderBeforeAllocate(t *testing.T) {
	// led is the ledger Fake; f records uploads.
	led := &Fake{}
	f := &fakeDeps{led: led}
	// sc uploads b.dar, then a.dar.
	sc := threeSteps(false)
	sc.DARs = []string{"b.dar", "a.dar"}
	// start is the time before the run, for the deadline check.
	start := time.Now()
	// err must be nil for a valid run.
	if _, err := RunWith(context.Background(), led, sc, Deps{AdminUserID: "admin", Workspace: darWorkspace(t, "a.dar", "b.dar"), Uploader: f}); err != nil {
		t.Fatalf("RunWith: %v", err)
	}
	if !reflect.DeepEqual(f.uploads, []string{"b.dar", "a.dar"}) || !reflect.DeepEqual(f.allocsAtUpload, []int{0, 0}) {
		t.Errorf("uploads=%v allocsAtUpload=%v, want [b.dar a.dar] before any allocate", f.uploads, f.allocsAtUpload)
	}
	if !f.hasDeadline || f.deadline.After(start.Add(DefaultRunTimeout+time.Second)) {
		t.Errorf("upload context deadline=%v set=%v, want within %v", f.deadline, f.hasDeadline, DefaultRunTimeout)
	}
	// none records calls for a scenario without DARs.
	none := &fakeDeps{}
	// err must be nil; no DARs means no upload.
	if _, err := RunWith(context.Background(), &Fake{}, threeSteps(false), Deps{AdminUserID: "admin", Uploader: none}); err != nil || len(none.uploads) != 0 {
		t.Errorf("empty DARs: err=%v uploads=%v, want no upload", err, none.uploads)
	}
}

// TestDARDataUploadsWithoutReadingPaths verifies that Scenario.DARData
// is uploaded in order before the first AllocateParty with no path
// read (Deps.Workspace names a directory that does not exist), and
// that DARData without an uploader stops the run before any ledger
// call.
//
// t is the Go test harness used to record failures.
//
// Why: bytes a caller already read must be the bytes uploaded; the
// runner must not open a path again, and must not drop them silently.
func TestDARDataUploadsWithoutReadingPaths(t *testing.T) {
	// led is the ledger Fake; f records uploads.
	led := &Fake{}
	f := &fakeDeps{led: led}
	// sc carries two DARs as bytes and no paths.
	sc := threeSteps(false)
	sc.DARData = [][]byte{[]byte("b-bytes"), []byte("a-bytes")}
	// gone is a workspace that does not exist, so any path read fails.
	gone := filepath.Join(t.TempDir(), "no-such-workspace")
	if _, err := RunWith(context.Background(), led, sc, Deps{AdminUserID: "admin", Workspace: gone, Uploader: f}); err != nil {
		t.Fatalf("RunWith: %v", err)
	}
	if !reflect.DeepEqual(f.uploads, []string{"b-bytes", "a-bytes"}) || !reflect.DeepEqual(f.allocsAtUpload, []int{0, 0}) {
		t.Errorf("uploads=%v allocsAtUpload=%v, want [b-bytes a-bytes] before any allocate", f.uploads, f.allocsAtUpload)
	}
	// bare is a ledger that must see no call without an uploader.
	// want is the exact checkDeps text for a DARData-only scenario.
	bare := &Fake{}
	want := "runner: a DAR uploader is required when DARs or DARData are set"
	if _, err := RunWith(context.Background(), bare, sc, Deps{}); err == nil || err.Error() != want || bare.Allocates != 0 {
		t.Errorf("DARData without an uploader: err=%v allocates=%d, want %q and no allocate", err, bare.Allocates, want)
	}
}

// TestRunWithRefusesDARDataAndDARsBothSet verifies that checkDeps
// refuses a scenario that sets both DARData and DARs, before any
// upload or ledger call. It matters because silently preferring one
// would hide a caller bug.
//
// t is the Go test harness used to record failures.
func TestRunWithRefusesDARDataAndDARsBothSet(t *testing.T) {
	// led is the ledger Fake; f records uploads. Neither must be used.
	led := &Fake{}
	f := &fakeDeps{led: led}
	// sc carries both a path and already-read bytes.
	sc := threeSteps(false)
	sc.DARs = []string{"a.dar"}
	sc.DARData = [][]byte{[]byte("bytes-not-from-path")}
	// The report is discarded because the run must fail.
	if _, err := RunWith(context.Background(), led, sc, Deps{Workspace: darWorkspace(t, "a.dar"), Uploader: f}); err == nil {
		t.Fatal("RunWith succeeded with both DARData and DARs set, want error")
	}
	if led.Allocates != 0 || len(f.uploads) != 0 {
		t.Errorf("calls after both set: allocates=%d uploads=%v, want none", led.Allocates, f.uploads)
	}
}

// TestAdminUserIDRequiredAfterDARChecks verifies that checkDeps
// requires a non-empty AdminUserID after the DARData and DARs checks
// have passed. A scenario with DARData and an uploader, but an empty
// admin user id, fails with the exact required-admin error and makes
// no ledger or upload call.
//
// t is the Go test harness used to record failures.
//
// Why: an empty admin user id must fail closed once the DAR
// configuration is valid, and must not be skipped just because no
// Observer is set.
func TestAdminUserIDRequiredAfterDARChecks(t *testing.T) {
	// led is the ledger Fake; f records uploads. Neither must be used.
	led := &Fake{}
	f := &fakeDeps{led: led}
	// sc carries already-read bytes and no paths, so the DAR checks pass.
	sc := threeSteps(false)
	sc.DARData = [][]byte{[]byte("bytes")}
	want := "runner: an admin user id is required"
	if _, err := RunWith(context.Background(), led, sc, Deps{Uploader: f}); err == nil || err.Error() != want {
		t.Errorf("err=%v, want %q", err, want)
	}
	if led.Allocates != 0 || len(f.uploads) != 0 {
		t.Errorf("calls after empty admin: allocates=%d uploads=%v, want none", led.Allocates, f.uploads)
	}
}

// TestObserveCommittedStepsAndSkipRest verifies that Provision runs
// once with the admin user and allocated parties, that only committed
// steps are observed with their own ledger-end window, that projections
// land in Document.Steps[i].Observed, and that after a stop the
// remaining steps are recorded as "skipped" in Document.Steps only.
//
// t is the Go test harness used to record failures.
//
// Why: an expected rejection has no update to read, and a skipped step
// must appear in the report without inventing a JUnit or assertion
// outcome the report schema does not have.
func TestObserveCommittedStepsAndSkipRest(t *testing.T) {
	// f records provision and observe calls.
	f := &fakeDeps{}
	// sc rejects "two" (expected), commits "one", and commits "three"
	// although it was marked Fails, which stops the run.
	sc := Scenario{Name: "observe", Parties: []string{"Alice"}, Steps: []Step{stepWithFails("one", false, ""), stepWithFails("two", true, ""), stepWithFails("three", true, ""), stepWithFails("four", false, "")}}
	// rep is the run result; err must be nil.
	rep, err := RunWith(context.Background(), &Fake{Reject: rejectStepID("two")}, sc, Deps{End: f, Observer: f, AdminUserID: "admin"})
	if err != nil {
		t.Fatalf("RunWith: %v", err)
	}
	if !reflect.DeepEqual(f.provisions, [][]string{{"admin", rep.Document.Parties["Alice"]}}) {
		t.Errorf("provisions=%v, want one call with admin and Alice's allocated id", f.provisions)
	}
	if !reflect.DeepEqual(f.windows, [][2]int64{{1, 2}, {4, 5}}) {
		t.Errorf("observe windows=%v, want [[1 2] [4 5]] (steps one and three)", f.windows)
	}
	// statuses collects Document.Steps[i].Status in order.
	var statuses []string
	// s is each Report v1 step.
	for _, s := range rep.Document.Steps {
		statuses = append(statuses, s.Status)
	}
	if !reflect.DeepEqual(statuses, []string{"ok", "failed", "ok", "skipped"}) || len(rep.Suite.Cases) != 3 || len(rep.Document.Assertions) != 3 {
		t.Errorf("statuses=%v cases=%d assertions=%d, want [ok failed ok skipped], 3, 3", statuses, len(rep.Suite.Cases), len(rep.Document.Assertions))
	}
	// obs is step one's observation; alice is Alice's allocated party id.
	obs, alice := rep.Document.Steps[0].Observed, rep.Document.Parties["Alice"]
	if obs == nil || obs.ByParty[alice].Offset != "2" || len(obs.ByParty[alice].Events) != 1 {
		t.Errorf("step one observed=%+v, want one event at offset 2 keyed by %q", obs, alice)
	}
}

// TestObserveInconclusiveStopsRun verifies that an InconclusiveError
// from Observe marks the step's JUnit case inconclusive, adds an
// inconclusive Report v1 assertion with the reason, stops the run, and
// records the remaining steps as skipped; any other Observe or
// Provision error is returned to the caller.
//
// t is the Go test harness used to record failures.
//
// Why: an untrustworthy read must fail CI, never pass and never be
// mistaken for a Fails mismatch.
func TestObserveInconclusiveStopsRun(t *testing.T) {
	// f returns an inconclusive read on the first Observe.
	f := &fakeDeps{observeErr: &InconclusiveError{Reason: "INCOMPLETE-READ", Party: "Alice::fp", Detail: "short read"}}
	// led is the ledger Fake; rep is the run result; err must be nil.
	led := &Fake{}
	rep, err := RunWith(context.Background(), led, threeSteps(false), Deps{End: f, Observer: f, AdminUserID: "admin"})
	if err != nil {
		t.Fatalf("RunWith: %v", err)
	}
	if len(led.Submits) != 1 || rep.Suite.Cases[0].Outcome != exitcode.OutcomeInconclusive || rep.Document.Steps[1].Status != "skipped" {
		t.Fatalf("submits=%d cases=%+v steps=%+v, want one submit, inconclusive case, skipped rest", len(led.Submits), rep.Suite.Cases, rep.Document.Steps)
	}
	// last is the final assertion, which must carry the inconclusive read.
	last := rep.Document.Assertions[len(rep.Document.Assertions)-1]
	if last.Outcome != string(exitcode.OutcomeInconclusive) || last.Reason != "INCOMPLETE-READ" {
		t.Errorf("last assertion=%+v, want inconclusive INCOMPLETE-READ", last)
	}
	// errDeps is each fake whose Provision or Observe fails outright.
	for _, errDeps := range []*fakeDeps{{provisionErr: errors.New("no admin")}, {observeErr: errors.New("transport")}} {
		// err must be non-nil and the report nil.
		if rep, err := RunWith(context.Background(), &Fake{}, threeSteps(false), Deps{End: errDeps, Observer: errDeps, AdminUserID: "admin"}); err == nil || rep != nil {
			t.Errorf("RunWith with failing observer: rep=%v err=%v, want nil report and error", rep, err)
		}
	}
}

// escLedger is a ledger Fake whose party ids end in a terminal escape
// sequence, so a test can see one never reaches an error text.
type escLedger struct {
	// Fake supplies submits and the base party id.
	*Fake
}

// AllocateParty returns Fake's party id with an escape sequence added.
//
// ctx and hint are passed to Fake.
//
// The results are the changed party id and Fake's error.
func (e escLedger) AllocateParty(ctx context.Context, hint string) (string, error) {
	// id is Fake's party id; err is its error.
	id, err := e.Fake.AllocateParty(ctx, hint)
	return id + "\x1b[31m", err
}

// TestEventBodyErrorSanitizesParty verifies that an observed event
// body that is not JSON returns an error whose party id has terminal
// escape sequences removed.
//
// t is the Go test harness used to record failures.
//
// Why: the party id comes from the ledger, and the error may be
// printed to a terminal or a CI log.
func TestEventBodyErrorSanitizesParty(t *testing.T) {
	// f observes one event per party whose body is not JSON.
	f := &fakeDeps{badBody: true}
	// err is the RunWith error, which must not carry the escape.
	_, err := RunWith(context.Background(), escLedger{&Fake{}}, threeSteps(false), Deps{End: f, Observer: f, AdminUserID: "admin"})
	if err == nil || strings.Contains(err.Error(), "\x1b") || strings.Contains(err.Error(), `\x1b`) {
		t.Errorf("err=%q, want an event body error without the escape sequence", err)
	}
}

// TestObserveWrongPartyIsInconclusive verifies that a projection for
// a party that was not provisioned, or a second projection for the
// same party, makes the read inconclusive with reason WRONG-PARTY-READ
// and stops the run, instead of being recorded or overwriting the
// first projection.
//
// t is the Go test harness used to record failures.
//
// Why: an observer that returns the wrong party's view, or two views
// for one party, cannot be trusted to show what that party sees.
func TestObserveWrongPartyIsInconclusive(t *testing.T) {
	// f is a fake that adds an unprovisioned party, then one that
	// repeats the first provisioned party.
	for _, f := range []*fakeDeps{{extraParty: "Mallory::fp"}, {repeatFirst: true}} {
		// led is the ledger Fake for this row.
		led := &Fake{}
		// rep is the run result; err must be nil.
		rep, err := RunWith(context.Background(), led, threeSteps(false), Deps{End: f, Observer: f, AdminUserID: "admin"})
		if err != nil {
			t.Fatalf("extra=%q repeat=%v: RunWith: %v", f.extraParty, f.repeatFirst, err)
		}
		// last is the final assertion, which must carry the wrong party.
		last := rep.Document.Assertions[len(rep.Document.Assertions)-1]
		if rep.Suite.Cases[0].Outcome != exitcode.OutcomeInconclusive || last.ID != "one.observe" || last.Reason != "WRONG-PARTY-READ" || rep.Document.Steps[0].Observed != nil || rep.Document.Steps[1].Status != "skipped" {
			t.Errorf("extra=%q repeat=%v: cases=%+v last=%+v steps=%+v, want an inconclusive WRONG-PARTY-READ read and a skipped rest", f.extraParty, f.repeatFirst, rep.Suite.Cases, last, rep.Document.Steps)
		}
	}
}

// TestActingUserID verifies that submits use ledger.DefaultUserID only
// when no token source is set and no acting user is given, use
// Deps.ActingUserID whenever it is set, and never call the token source.
//
// t is the Go test harness used to record failures.
//
// Why: under auth the acting user must be the caller's choice, never a
// silent "cdx" fallback.
func TestActingUserID(t *testing.T) {
	// tokens is the token source; a set source means auth is configured.
	tokens := &fakeDeps{}
	// cases maps Deps to the userId every submit must carry.
	cases := []struct {
		// deps is the RunWith configuration for the row.
		deps Deps
		// want is the expected Commands.userId.
		want string
	}{
		{Deps{AdminUserID: "admin"}, ledger.DefaultUserID},
		{Deps{AdminUserID: "admin", ActingUserID: "alice-user"}, "alice-user"},
		{Deps{AdminUserID: "admin", ActingUserID: "alice-user", Tokens: tokens}, "alice-user"},
	}
	// tc is the current row; the index is unused.
	for _, tc := range cases {
		// led records submits for this row.
		led := &Fake{}
		// The report is discarded; err must be nil. Submits is checked
		// for length first so a failed run reports instead of panicking.
		if _, err := RunWith(context.Background(), led, threeSteps(false), tc.deps); err != nil || len(led.Submits) == 0 || led.Submits[0].UserID != tc.want {
			t.Errorf("deps=%+v: err=%v submits=%+v, want first userId %q", tc.deps, err, led.Submits, tc.want)
		}
	}
	if tokens.tokenCalls != 0 {
		t.Errorf("Token calls=%d, want 0: the runner must not read tokens", tokens.tokenCalls)
	}
}
