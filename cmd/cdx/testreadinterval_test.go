// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// This file pins, through the real runner.RunWith and the cdx test
// command, issue #70 part 4: the report's ledger read window and the
// exit code of a run whose ledger end could not be read. Everything is
// in memory: no sandbox, no network.

// riLedger is a runner.Ledger that allocates one party and commits every
// create with one created event.
type riLedger struct{}

// AllocateParty returns a fixed-suffix party id for hint.
func (riLedger) AllocateParty(_ context.Context, hint string) (string, error) {
	return hint + "::fp", nil
}

// SubmitAndWait commits the command and returns one created event.
func (riLedger) SubmitAndWait(context.Context, ledger.SubmitRequest) (*ledger.Update, error) {
	return &ledger.Update{ID: "upd-1", Events: json.RawMessage(`[{"CreatedEvent":{"contractId":"cid-1","templateId":"M:T"}}]`)}, nil
}

// riObserver is a runner.Observer that sees one empty view per party.
type riObserver struct{ parties []string }

// Provision remembers the party ids.
func (o *riObserver) Provision(_ context.Context, _ string, parties []string) error {
	o.parties = parties
	return nil
}

// Observe returns one projection per provisioned party with no events.
func (o *riObserver) Observe(context.Context, int64, int64) ([]runner.Projection, error) {
	var out []runner.Projection
	for _, p := range o.parties {
		out = append(out, runner.Projection{Party: p, UserID: "reader-" + p})
	}
	return out, nil
}

// riEnd is a runner.LedgerEnder that returns the offsets in offs, then
// failErr when it has run out.
type riEnd struct {
	offs    []int64
	failErr error
}

// LedgerEnd returns the next offset, or failErr when none is left.
func (e *riEnd) LedgerEnd(context.Context) (int64, error) {
	if len(e.offs) == 0 {
		return 0, e.failErr
	}
	off := e.offs[0]
	e.offs = e.offs[1:]
	return off, nil
}

// riFixture builds a pipeline that runs the real runner.RunWith against
// the in-memory seams above, with end as the ledger end.
func riFixture(t *testing.T, end *riEnd) (f *fixture, report, junitFile string) {
	f = newFixture(t, nil, "", "pass")
	f.p.observe = func(*lifecycle.Env) (runner.Observer, runner.LedgerEnder, error) {
		return &riObserver{}, end, nil
	}
	// A real (never called) client satisfies the typed-nil check on Deps.Uploader.
	cl, err := ledger.New("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	f.p.boot = func(ctx context.Context, _ lifecycle.Config, body func(context.Context, *lifecycle.Env) error) error {
		return body(ctx, &lifecycle.Env{Ledger: cl})
	}
	f.p.run = func(ctx context.Context, _ runner.Ledger, sc runner.Scenario, d runner.Deps) (*runner.Report, error) {
		return runner.RunWith(ctx, riLedger{}, sc, d)
	}
	report = filepath.Join(f.root, "report.json")
	junitFile = filepath.Join(f.root, "junit.xml")
	f.p.reportPath, f.p.junitPath = report, junitFile
	return f, report, junitFile
}

// TestCdxTestWritesReadInterval runs a one-step scenario with offsets 10
// and 11: the command exits 0 and the normalized report has the window
// as symbols, with the step's offset sharing the window-end symbol.
func TestCdxTestWritesReadInterval(t *testing.T) {
	f, report, _ := riFixture(t, &riEnd{offs: []int64{10, 11}})
	if code := f.run(); code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, f.stderr.String())
	}
	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\"readInterval\"", "\"before\": \"$read.before\"", "\"after\": \"$read.after\"", "\"offset\": \"$read.after\""} {
		if !strings.Contains(string(b), want) {
			t.Errorf("report lacks %s:\n%s", want, b)
		}
	}
}

// TestCdxTestLedgerEndFailureExitsInconclusive is the failing twin: the
// first ledger-end read fails, so no step runs. The command must exit 6
// (inconclusive), not 0, and still leave the report and the JUnit file,
// which name run.ledger-end and list the step as skipped.
func TestCdxTestLedgerEndFailureExitsInconclusive(t *testing.T) {
	f, report, junitFile := riFixture(t, &riEnd{failErr: errors.New("ledger unreachable")})
	if code := f.run(); code != 6 {
		t.Fatalf("exit = %d, want 6; stderr:\n%s", code, f.stderr.String())
	}
	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\"status\": \"skipped\"", "\"id\": \"run.ledger-end\"", "\"outcome\": \"inconclusive\""} {
		if !strings.Contains(string(b), want) {
			t.Errorf("report lacks %s:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "readInterval") {
		t.Errorf("report must not claim a window:\n%s", b)
	}
	x, err := os.ReadFile(junitFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(x), "run.ledger-end") || !strings.Contains(string(x), "ledger unreachable") {
		t.Errorf("JUnit lacks the run.ledger-end case and reason:\n%s", x)
	}
	if !strings.Contains(f.stderr.String(), "skipped") {
		t.Errorf("stderr summary does not say the step was skipped:\n%s", f.stderr.String())
	}
}
