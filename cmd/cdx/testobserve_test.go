// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/backend/sandbox"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/observe"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// fakeParticipant is an httptest JSON Ledger API participant that
// answers exactly the three calls the observe wiring makes: create
// user, grant rights, and get-updates-page. It records what it was
// sent so tests can check the wire, and answers each page read with
// page(party, begin, end).
type fakeParticipant struct {
	// mu guards every field below; the handler runs on server
	// goroutines.
	mu sync.Mutex
	// users are the user ids created, in order.
	users []string
	// grants maps a user id to the party ids it was granted
	// CanReadAs for.
	grants map[string][]string
	// auths are the Authorization headers of every request, in order.
	auths []string
	// reads are the parties of every page read, in order.
	reads []string
	// page builds the updates array of one page for a read of party
	// over (begin, end]. The page always claims to cover the whole
	// window, so observe's completeness check passes.
	page func(party string, begin, end int64) []any
}

// ServeHTTP routes the three endpoints and fails anything else with
// 404, so an unexpected call shows up as an error in the test.
func (f *fakeParticipant) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	// body is the decoded request JSON.
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/v2/users":
		// id is the requested user id, echoed back as the API does.
		id, _ := body["user"].(map[string]any)["id"].(string)
		f.users = append(f.users, id)
		_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"id": id}})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v2/users/") && strings.HasSuffix(r.URL.Path, "/rights"):
		// The C-12 rights listing: every CanReadAs granted, plus
		// CanReadAsAnyParty when it was planted ("*").
		user := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v2/users/"), "/rights")
		rights := []any{}
		for _, p := range f.grants[user] {
			if p == "*" {
				rights = append(rights, map[string]any{"kind": map[string]any{"CanReadAsAnyParty": map[string]any{"value": map[string]any{}}}})
				continue
			}
			rights = append(rights, map[string]any{"kind": map[string]any{"CanReadAs": map[string]any{"value": map[string]any{"party": p}}}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"rights": rights})
	case strings.HasPrefix(r.URL.Path, "/v2/users/") && strings.HasSuffix(r.URL.Path, "/rights"):
		// user is the path's user id; each right names one party.
		user := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v2/users/"), "/rights")
		for _, right := range body["rights"].([]any) {
			if _, anyParty := right.(map[string]any)["kind"].(map[string]any)["CanReadAsAnyParty"]; anyParty {
				f.grants[user] = append(f.grants[user], "*")
				continue
			}
			party := right.(map[string]any)["kind"].(map[string]any)["CanReadAs"].(map[string]any)["value"].(map[string]any)["party"].(string)
			f.grants[user] = append(f.grants[user], party)
		}
		_, _ = w.Write([]byte(`{"newlyGrantedRights":[]}`))
	case r.URL.Path == "/v2/updates/get-updates-page":
		// filters is the per-party filter map; observe reads one party.
		filters := body["updateFormat"].(map[string]any)["includeTransactions"].(map[string]any)["eventFormat"].(map[string]any)["filtersByParty"].(map[string]any)
		var party string
		for p := range filters {
			party = p
		}
		f.reads = append(f.reads, party)
		begin, end := int64(body["beginOffsetExclusive"].(float64)), int64(body["endOffsetInclusive"].(float64))
		_ = json.NewEncoder(w).Encode(map[string]any{"updates": f.page(party, begin, end), "lowestPageOffsetExclusive": begin, "highestPageOffsetInclusive": end})
	default:
		http.NotFound(w, r)
	}
}

// startParticipant serves f on loopback and returns a lifecycle.Env
// pointing at it, as lifecycle.Run would hand to the boot body.
func startParticipant(t *testing.T, f *fakeParticipant) *lifecycle.Env {
	t.Helper()
	if f.grants == nil {
		f.grants = map[string][]string{}
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	// port is the server's loopback port, the Ports.JSON value.
	_, portText, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	client, err := ledger.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &lifecycle.Env{Ledger: client, Ports: sandbox.Ports{JSON: port}}
}

// txUpdate is one get-updates-page entry: a transaction updateID with
// one CreatedEvent of contract cid at offset off, whose witness
// parties are witnesses.
func txUpdate(updateID, cid string, off int64, witnesses ...string) any {
	return map[string]any{"update": map[string]any{"Transaction": map[string]any{"value": map[string]any{
		"updateId": updateID,
		"events": []any{map[string]any{"CreatedEvent": map[string]any{
			"contractId": cid, "templateId": "4fb8eca020ce3aaf548a142116b3209879b726a1082b9de1ce4b988e06563d98:C01:ObservedNote",
			"offset": off, "nodeId": 0, "witnessParties": witnesses, "createdAt": "2026-12-09T13:38:41Z", "createArgument": map[string]any{}}}},
	}}}}
}

// TestSandboxObserverRefusesNoPort checks the fail-closed guard: an
// environment without a client or without a usable JSON port gives
// errNoJSONPort instead of a run with no observation.
func TestSandboxObserverRefusesNoPort(t *testing.T) {
	client, err := ledger.New("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	for name, env := range map[string]*lifecycle.Env{
		"nil env":       nil,
		"no client":     {Ports: sandbox.Ports{JSON: 7575}},
		"port zero":     {Ledger: client},
		"negative port": {Ledger: client, Ports: sandbox.Ports{JSON: -1}},
		"port too high": {Ledger: client, Ports: sandbox.Ports{JSON: 65536}},
	} {
		if obs, end, err := sandboxObserver(env); !errors.Is(err, errNoJSONPort) || obs != nil || end != nil {
			t.Errorf("%s: sandboxObserver = %v, %v, %v; want nil, nil, errNoJSONPort", name, obs, end, err)
		}
	}
}

// TestProductionPipelineObserves pins that the production pipeline
// has the observe seam set to sandboxObserver, so a "cdx test" run
// always fills steps[i].observed.
func TestProductionPipelineObserves(t *testing.T) {
	if osTestPipeline.observe == nil || reflect.ValueOf(osTestPipeline.observe).Pointer() != reflect.ValueOf(sandboxObserver).Pointer() {
		t.Fatal("osTestPipeline.observe is not sandboxObserver")
	}
}

// TestRunTestWiresObserver checks runTest's use of the observe seam:
// the Observer and LedgerEnder it returns reach runner.Deps, and an
// error from it stops the run before any step with exit 2.
func TestRunTestWiresObserver(t *testing.T) {
	t.Run("the seams reach the runner", func(t *testing.T) {
		f := newFixture(t, nil, "", "pass")
		// obs and end are sentinels the run must receive unchanged.
		obs, end := runnerObserver{}, e3Observer{}
		f.p.observe = func(*lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) { return obs, end, nil }
		if code := f.run(); code != 0 {
			t.Fatalf("exit %d, stderr:\n%s", code, f.stderr.String())
		}
		if !reflect.DeepEqual(f.deps.Observer, runner.Observer(obs)) || !reflect.DeepEqual(f.deps.End, runner.LedgerEnder(end)) {
			t.Errorf("deps Observer=%v End=%v, want the seam's values", f.deps.Observer, f.deps.End)
		}
	})
	t.Run("a seam error is exit 2 and runs nothing", func(t *testing.T) {
		f := newFixture(t, nil, "", "pass")
		f.p.observe = func(*lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) { return nil, nil, errNoJSONPort }
		if code := f.run(); code != int(exitcode.Environment) {
			t.Fatalf("exit %d, want 2; stderr:\n%s", code, f.stderr.String())
		}
		if slices.Contains(f.log, "run") {
			t.Errorf("the runner ran after the observe seam failed (log %v)", f.log)
		}
		if !strings.Contains(f.stderr.String(), "JSON Ledger API port") {
			t.Errorf("stderr does not name the cause:\n%s", f.stderr.String())
		}
	})
	t.Run("without the seam nothing is observed", func(t *testing.T) {
		f := newFixture(t, nil, "", "pass")
		if code := f.run(); code != 0 || f.deps.Observer != nil || f.deps.End != nil {
			t.Errorf("exit %d Observer=%v End=%v, want 0 and no seams", code, f.deps.Observer, f.deps.End)
		}
	})
}

// TestSandboxObserverEndToEnd drives the production wiring against a
// fake participant: Provision creates one user per party with
// CanReadAs for that party only, every call carries a bearer token,
// and Observe returns each party's events in the runner's types with
// the update id, offset, node id, kind and body intact.
func TestSandboxObserverEndToEnd(t *testing.T) {
	f := &fakeParticipant{page: func(party string, begin, end int64) []any {
		if party == "Carol::1220" {
			return nil // Carol sees nothing.
		}
		return []any{txUpdate("upd-1", "00aa", end, party)}
	}}
	env := startParticipant(t, f)
	obs, ender, err := sandboxObserver(env)
	if err != nil {
		t.Fatal(err)
	}
	if ender != runner.LedgerEnder(env.Ledger) {
		t.Errorf("LedgerEnder is not the sandbox client")
	}
	ctx := context.Background()
	parties := []string{"Alice::1220", "Bob::1220", "Carol::1220"}
	if err := obs.Provision(ctx, ledger.DefaultUserID, parties); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	projs, err := obs.Observe(ctx, 20, 21)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.users) != 3 {
		t.Fatalf("users created = %v, want 3", f.users)
	}
	for i, u := range f.users {
		if !reflect.DeepEqual(f.grants[u], []string{parties[i]}) {
			t.Errorf("user %s granted %v, want only %s", u, f.grants[u], parties[i])
		}
	}
	for _, a := range f.auths {
		if !strings.HasPrefix(a, "Bearer ") || len(a) < len("Bearer x.y.z") {
			t.Errorf("a request carried Authorization %q, want a bearer token", a)
		}
	}
	if !reflect.DeepEqual(f.reads, parties) {
		t.Errorf("page reads = %v, want one per party in order", f.reads)
	}
	if len(projs) != 3 || projs[0].Party != parties[0] || projs[0].UserID != f.users[0] || len(projs[2].Events) != 0 {
		t.Fatalf("projections = %+v", projs)
	}
	// ev is Alice's one event; its body must be the participant's.
	ev := projs[0].Events[0]
	if ev.UpdateID != "upd-1" || ev.Offset != 21 || ev.NodeID != 0 || ev.Kind != "CreatedEvent" || !strings.Contains(string(ev.Body), `"contractId":"00aa"`) {
		t.Errorf("event = %+v", ev)
	}
}

// TestRunnerObserverMapsInconclusive checks the error mapping: each
// inconclusive read from internal/observe reaches the runner as a
// *runner.InconclusiveError with the same reason and party, which is
// what turns it into an inconclusive assertion and exit 6 rather than
// an aborted run and exit 2.
func TestRunnerObserverMapsInconclusive(t *testing.T) {
	cases := []struct {
		// name states the fault; page is the participant's answer;
		// reason is the expected inconclusive reason.
		name   string
		page   func(party string, begin, end int64) []any
		reason string
	}{
		{"an event outside the window", func(p string, _, end int64) []any { return []any{txUpdate("u", "c", end+5, p)} }, "INCOMPLETE-READ"},
		{"an event for another party", func(_ string, _, end int64) []any { return []any{txUpdate("u", "c", end, "Mallory::1220")} }, "WRONG-PARTY-READ"},
		{"an update that is not a transaction", func(string, int64, int64) []any {
			return []any{map[string]any{"update": map[string]any{"Reassignment": map[string]any{}}}}
		}, "INCOMPLETE-READ"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := startParticipant(t, &fakeParticipant{page: tc.page})
			obs, _, err := sandboxObserver(env)
			if err != nil {
				t.Fatal(err)
			}
			if err := obs.Provision(context.Background(), ledger.DefaultUserID, []string{"Alice::1220"}); err != nil {
				t.Fatal(err)
			}
			_, err = obs.Observe(context.Background(), 20, 21)
			// inc is the mapped error.
			var inc *runner.InconclusiveError
			if !errors.As(err, &inc) || inc.Reason != tc.reason || inc.Party != "Alice::1220" || inc.Detail == "" {
				t.Fatalf("Observe error = %#v, want a *runner.InconclusiveError %s for Alice", err, tc.reason)
			}
			// The rule 2 branch must survive the mapping (issue #292):
			// the runner's Cause is exactly the observe component's.
			var oinc *observe.InconclusiveError
			if _, oerr := obs.(runnerObserver).o.Observe(context.Background(), 20, 21); !errors.As(oerr, &oinc) {
				t.Fatalf("direct observe error = %v, want an *observe.InconclusiveError", oerr)
			}
			if inc.Cause != string(oinc.Cause) {
				t.Fatalf("mapped Cause = %q, want the observe cause %q", inc.Cause, oinc.Cause)
			}
			if tc.reason == "INCOMPLETE-READ" && inc.Cause == "" {
				t.Fatal("an INCOMPLETE-READ must carry a non-empty rule 2 cause")
			}
		})
	}
	t.Run("a non-inconclusive error passes through unchanged", func(t *testing.T) {
		env := startParticipant(t, &fakeParticipant{page: func(string, int64, int64) []any { return nil }})
		obs, _, err := sandboxObserver(env)
		if err != nil {
			t.Fatal(err)
		}
		// Observe before Provision is a usage error, not a read fault.
		_, err = obs.Observe(context.Background(), 20, 21)
		var inc *runner.InconclusiveError
		if err == nil || errors.As(err, &inc) {
			t.Fatalf("Observe before Provision = %v, want a plain error", err)
		}
	})
}

// TestRunWithInconclusiveObserveExitsSix runs the real runner through
// runTest with the production adapter over a participant whose reads
// cannot be trusted, and checks the end-to-end result: exit 6
// (inconclusive), not 2.
func TestRunWithInconclusiveObserveExitsSix(t *testing.T) {
	f := newFixture(t, nil, "", "pass")
	env := startParticipant(t, &fakeParticipant{page: func(_ string, _, end int64) []any { return []any{txUpdate("u", "c", end, "Mallory::1220")} }})
	f.p.observe = func(*lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) {
		obs, _, err := sandboxObserver(env)
		return obs, e3Observer{}, err
	}
	// led is the harness's in-memory ledger, which commits every step.
	led := &e3Ledger{}
	f.p.run = func(ctx context.Context, _ runner.Ledger, sc runner.Scenario, d runner.Deps) (*runner.Report, error) {
		f.log = append(f.log, "run")
		d.Uploader = led // the fixture's Env has no real client
		return runner.RunWith(ctx, led, sc, d)
	}
	if code := f.run(); code != int(exitcode.Inconclusive) {
		t.Fatalf("exit %d, want 6; stderr:\n%s", code, f.stderr.String())
	}
}
