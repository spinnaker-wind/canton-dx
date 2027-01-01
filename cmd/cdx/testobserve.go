// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// This file connects the per-party observe component
// (internal/observe) to the scenario runner (internal/runner) for
// "cdx test". It is the Adapter (backend interface) pattern twice
// over: internal/observe talks to a participant only through its own
// narrow observe.Ledger interface, and the runner talks to an observer
// only through runner.Observer. Neither package imports the other or
// the JSON Ledger API client, so all three meet here, in the CLI, and
// only here.
//
// What the wiring gives a report: after each committed step, the
// runner reads the ledger end, asks the Observer for every scenario
// party's view of the offsets (before, after], and stores each view in
// steps[i].observed.byParty. internal/observe proves each view is
// complete (pages reach the window end, no repeated page token) and
// that every event's witness parties are exactly the party read; a
// view it cannot prove becomes an inconclusive "<step>.observe"
// assertion and exit 6, never a pass.
//
// Authentication. lifecycle.Run starts the sandbox without
// authentication today. The Observer still provisions one Ledger API
// user per party holding only CanReadAs for that party, and still
// sends a short-lived per-run HS256 token on every read, so the code
// path is the one an authenticated participant will use. An
// unauthenticated sandbox accepts the token without checking it, so on
// this backend a party's view is scoped by the party filter of each
// read and by observe's witness check, not by the user's rights. That
// limit is tracked on #151; it does not widen what a view contains.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/observe"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// errNoJSONPort is returned by sandboxObserver when the booted sandbox
// reports no usable JSON Ledger API port. lifecycle.Run always fills
// Ports.JSON for a real sandbox, so this is a fail-closed guard: a run
// without an observer would silently produce a report with no observed
// views, which a golden compare would then flag only indirectly.
var errNoJSONPort = errors.New("observe: the sandbox reported no JSON Ledger API port, so the per-party views cannot be read")

// sandboxObserver is the production value of testPipeline.observe. It
// builds the Observer and LedgerEnder that runner.RunWith needs from
// the sandbox environment lifecycle.Run hands to the boot body.
//
// env is the booted sandbox: env.Ledger is the unauthenticated client
// the runner submits through, and env.Ports.JSON is the JSON Ledger
// API port the sandbox actually bound on 127.0.0.1.
//
// The first result is the Observer (one internal/observe Observer with
// its own per-run token Minter, adapted to runner.Observer). The second
// is env.Ledger, which reads the ledger end before and after each step
// with the same client the runner submits through. The error result is
// errNoJSONPort for a missing or out-of-range port, a nil env or
// client, or observe.New's error (the per-run secret could not be
// drawn from the system random source); the caller treats it as an
// environment failure (exit 2).
func sandboxObserver(env *lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) {
	if env == nil || env.Ledger == nil || env.Ports.JSON <= 0 || env.Ports.JSON > 65535 {
		return nil, nil, errNoJSONPort
	}
	// baseURL is the JSON Ledger API root on loopback, built the same
	// way lifecycle.Run builds env.Ledger's own base URL.
	baseURL := "http://127.0.0.1:" + strconv.Itoa(env.Ports.JSON)
	obs, err := newRunnerObserver(jsonDialer(baseURL))
	if err != nil {
		return nil, nil, err
	}
	return obs, env.Ledger, nil
}

// jsonDialer returns an observe.Dialer that opens one JSON Ledger API
// client per bearer token against baseURL.
//
// baseURL is the participant's JSON Ledger API root, for example
// "http://127.0.0.1:7575". internal/ledger validates it and refuses
// redirects and proxies.
//
// The Dialer it returns is called by internal/observe once per admin
// connection and once per party read, each time with a freshly minted
// token. The token is set as "Authorization: Bearer <token>" through
// ledger.WithAuthorization; internal/ledger redacts that header value
// from every error it returns, and internal/observe redacts the token
// again from any error it wraps. The token is never logged here.
func jsonDialer(baseURL string) observe.Dialer {
	return func(bearerToken string) (observe.Ledger, error) {
		c, err := ledger.New(baseURL, ledger.WithAuthorization("Bearer "+bearerToken))
		if err != nil {
			return nil, err
		}
		return observeLedger{c: c}, nil
	}
}

// observeLedger adapts a *ledger.Client to observe.Ledger. The two
// packages define page request and page types with the same fields in
// the same order (observe/doc.go explains why), so every method is a
// plain conversion with no logic of its own.
type observeLedger struct {
	// c is the JSON Ledger API client for one bearer token.
	c *ledger.Client
}

// CreateUser creates a Ledger API user; see ledger.Client.CreateUser.
func (l observeLedger) CreateUser(ctx context.Context, userID, primaryParty string) error {
	return l.c.CreateUser(ctx, userID, primaryParty)
}

// GrantReadAs grants CanReadAs rights; see ledger.Client.GrantReadAs.
func (l observeLedger) GrantReadAs(ctx context.Context, userID string, parties []string) error {
	return l.c.GrantReadAs(ctx, userID, parties)
}

// ListUserRights lists a user's rights; see ledger.Client.ListUserRights.
func (l observeLedger) ListUserRights(ctx context.Context, userID string) ([]observe.Right, error) {
	rs, err := l.c.ListUserRights(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]observe.Right, 0, len(rs))
	for _, r := range rs {
		out = append(out, observe.Right{Kind: r.Kind, Party: r.Party})
	}
	return out, nil
}

// GetUpdatesPage reads one page of updates; see
// ledger.Client.GetUpdatesPage. The request converts directly because
// observe.UpdatesPageRequest and ledger.UpdatesPageRequest have
// identical fields; if either type ever changes, this conversion stops
// compiling, which is the intended tripwire.
func (l observeLedger) GetUpdatesPage(ctx context.Context, req observe.UpdatesPageRequest) (*observe.UpdatesPage, error) {
	pg, err := l.c.GetUpdatesPage(ctx, ledger.UpdatesPageRequest(req))
	if err != nil {
		return nil, err
	}
	return &observe.UpdatesPage{Updates: pg.Updates, LowestPageOffsetExclusive: pg.LowestPageOffsetExclusive,
		HighestPageOffsetInclusive: pg.HighestPageOffsetInclusive, NextPageToken: pg.NextPageToken}, nil
}

// runnerObserver adapts an *observe.Observer to runner.Observer.
type runnerObserver struct {
	// o is the observe component: one per cdx test run, holding the
	// run's token Minter and, after Provision, one reader per party.
	o *observe.Observer
	// plantParty and planter are set only by plantingObserver (C-12
	// fault injection): after Provision, the reader of the party whose
	// symbolic name is plantParty is granted CanReadAsAnyParty through
	// planter. Production leaves both empty.
	plantParty string
	planter    *ledger.Client
}

// newRunnerObserver makes a fresh observe.Observer over dial and wraps
// it. The error result is observe.New's error.
func newRunnerObserver(dial observe.Dialer) (runnerObserver, error) {
	o, err := observe.New(dial)
	if err != nil {
		return runnerObserver{}, fmt.Errorf("observe: %w", err)
	}
	return runnerObserver{o: o}, nil
}

// Provision creates one read-only user per party; see
// observe.Observer.Provision.
//
// After provisioning, the C-12 rights guard runs once (CheckRights), so
// a reader with rights other than exactly CanReadAs for its own party is
// refused before any step is submitted (exit 5). Observe runs it again
// before every read.
func (r runnerObserver) Provision(ctx context.Context, adminUserID string, parties []string) error {
	if err := r.o.Provision(ctx, adminUserID, parties); err != nil {
		return err
	}
	if r.plantParty != "" {
		if err := r.plant(ctx, parties); err != nil {
			return err
		}
	}
	return r.o.CheckRights(ctx)
}

// plant grants CanReadAsAnyParty to the reader of the one party id whose
// hint (the part before "::") is plantParty, optionally followed by
// "-" and lower-case hex (the runner's per-run suffix, for example
// "Carol-35cd...::1220"). Exactly one party must match.
func (r runnerObserver) plant(ctx context.Context, parties []string) error {
	var match []string
	for _, id := range parties {
		hint, _, _ := strings.Cut(id, "::")
		if rest, ok := strings.CutPrefix(hint, r.plantParty); ok && (rest == "" || strings.HasPrefix(rest, "-") && len(rest) > 1 && strings.Trim(rest[1:], "0123456789abcdef") == "") {
			match = append(match, id)
		}
	}
	if len(match) != 1 || r.planter == nil {
		return fmt.Errorf("--plant-any-party-reader: party %q does not name exactly one scenario party", r.plantParty)
	}
	return r.planter.GrantReadAsAnyParty(ctx, r.o.ReaderUserID(match[0]))
}

// plantingObserver returns a testPipeline.observe that builds the
// production observer and arms the C-12 plant for party (see
// runnerObserver.plantParty).
func plantingObserver(party string) func(*lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) {
	return func(env *lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) {
		obs, end, err := sandboxObserver(env)
		if err != nil {
			return nil, nil, err
		}
		ro, ok := obs.(runnerObserver)
		if !ok {
			return nil, nil, errors.New("observe: unexpected observer type")
		}
		ro.plantParty, ro.planter = party, env.Ledger
		return ro, end, nil
	}
}

// Observe reads every provisioned party's view of (before, after] and
// converts the result to the runner's types.
//
// The error mapping is the part that matters: an
// *observe.InconclusiveError (INCOMPLETE-READ or WRONG-PARTY-READ)
// becomes a *runner.InconclusiveError with the same reason, party,
// detail and cause (the rule 2 branch, issue #292), because the runner recognizes only its own type with
// errors.As. Without this mapping an untrusted read would reach the
// runner as a plain error, abort the run and exit 2 instead of
// producing the inconclusive "<step>.observe" assertion and exit 6
// that SPEC section 5 rule 2 requires. Any other error is returned
// unchanged.
func (r runnerObserver) Observe(ctx context.Context, before, after int64) ([]runner.Projection, error) {
	projs, err := r.o.Observe(ctx, before, after)
	// inc is the observe component's inconclusive error, if that is
	// what err is.
	var inc *observe.InconclusiveError
	if errors.As(err, &inc) {
		return nil, &runner.InconclusiveError{Reason: string(inc.Reason), Party: inc.Party, Detail: inc.Detail, Cause: string(inc.Cause)}
	} else if err != nil {
		return nil, err
	}
	// out is projs in the runner's types, same order and same events.
	out := make([]runner.Projection, 0, len(projs))
	for _, p := range projs {
		rp := runner.Projection{Party: p.Party, UserID: p.UserID}
		for _, e := range p.Events {
			rp.Events = append(rp.Events, runner.Event{UpdateID: e.UpdateID, Offset: e.Offset, NodeID: e.NodeID, Kind: e.Kind, Body: e.Body})
		}
		out = append(out, rp)
	}
	return out, nil
}

// ObserveEmpty returns a complete empty projection for every provisioned
// party on this participant, after the rights guard. See
// observe.Observer.EmptyProjections.
func (r runnerObserver) ObserveEmpty(ctx context.Context) ([]runner.Projection, error) {
	projs, err := r.o.EmptyProjections(ctx)
	var inc *observe.InconclusiveError
	if errors.As(err, &inc) {
		return nil, &runner.InconclusiveError{Reason: string(inc.Reason), Party: inc.Party, Detail: inc.Detail, Cause: string(inc.Cause)}
	} else if err != nil {
		return nil, err
	}
	out := make([]runner.Projection, 0, len(projs))
	for _, p := range projs {
		out = append(out, runner.Projection{Party: p.Party, UserID: p.UserID})
	}
	return out, nil
}
