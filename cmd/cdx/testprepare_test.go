// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/dryrun"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

type fakeSettleLedger struct {
	ends     []int64
	endCalls int
	prep     *ledger.PreparedSubmission
	prepErr  error
	prepN    int
}

func (f *fakeSettleLedger) LedgerEnd(context.Context) (int64, error) {
	i := f.endCalls
	f.endCalls++
	if i < len(f.ends) {
		return f.ends[i], nil
	}
	if len(f.ends) == 0 {
		return 0, nil
	}
	return f.ends[len(f.ends)-1], nil
}

func (f *fakeSettleLedger) ConnectedSynchronizer(context.Context, string) (string, error) {
	return "sync::1", nil
}

func (f *fakeSettleLedger) PrepareSubmission(context.Context, ledger.PrepareRequest) (*ledger.PreparedSubmission, error) {
	f.prepN++
	if f.prepErr != nil {
		return nil, f.prepErr
	}
	return f.prep, nil
}

func loadPrepareFixture(t *testing.T) *ledger.PreparedSubmission {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "prepared", "testdata", "real", "sdk-3.7.4", "single-actas-v2.response.json"))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		PreparedTransaction     []byte `json:"preparedTransaction"`
		PreparedTransactionHash []byte `json:"preparedTransactionHash"`
		HashingSchemeVersion    string `json:"hashingSchemeVersion"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	var hash [32]byte
	copy(hash[:], body.PreparedTransactionHash)
	return &ledger.PreparedSubmission{Transaction: body.PreparedTransaction, Hash: hash, HashingSchemeVersion: body.HashingSchemeVersion}
}

func withNoSleep(t *testing.T) *int {
	t.Helper()
	orig := prepareSettleSleep
	sleeps := 0
	prepareSettleSleep = func(ctx context.Context, _ time.Duration) error {
		sleeps++
		return ctx.Err()
	}
	t.Cleanup(func() { prepareSettleSleep = orig })
	return &sleeps
}

func TestPrepareSettledRecoversFromTransientTick(t *testing.T) {
	sleeps := withNoSleep(t)
	led := &fakeSettleLedger{
		// Attempt 1: 26 -> 27 (background topology tick); Attempt 2: 27 -> 27 (settled).
		ends: []int64{26, 27, 27, 27},
		prep: loadPrepareFixture(t),
	}
	ans, err := prepareSettled(context.Background(), led, ledger.PrepareRequest{})
	if err != nil {
		t.Fatalf("prepareSettled returned unexpected error: %v", err)
	}
	if ans == nil || ans.Tree == nil || ans.LedgerEndBefore != 27 || ans.LedgerEndAfter != 27 {
		t.Fatalf("unexpected answer: %+v", ans)
	}
	if led.prepN != 2 || *sleeps != 1 {
		t.Errorf("prepN=%d sleeps=%d, want 2 and 1", led.prepN, *sleeps)
	}
}

func TestPrepareSettledFailsClosedOnPersistentMovement(t *testing.T) {
	sleeps := withNoSleep(t)
	led := &fakeSettleLedger{
		// Every prepare call advances the ledger end.
		ends: []int64{10, 11, 11, 12, 12, 13},
		prep: loadPrepareFixture(t),
	}
	_, err := prepareSettled(context.Background(), led, ledger.PrepareRequest{})
	if !errors.Is(err, dryrun.ErrLedgerEndMoved) {
		t.Fatalf("err = %v, want dryrun.ErrLedgerEndMoved", err)
	}
	wantAttempts := 1 + len(prepareSettleDelays)
	if led.prepN != wantAttempts || *sleeps != len(prepareSettleDelays) {
		t.Errorf("prepN=%d sleeps=%d, want %d and %d", led.prepN, *sleeps, wantAttempts, len(prepareSettleDelays))
	}
}

func TestPrepareSettledDoesNotRetryOtherErrors(t *testing.T) {
	sleeps := withNoSleep(t)
	led := &fakeSettleLedger{
		ends:    []int64{5, 5},
		prepErr: errors.New("connection refused"),
	}
	_, err := prepareSettled(context.Background(), led, ledger.PrepareRequest{})
	if err == nil || errors.Is(err, dryrun.ErrLedgerEndMoved) {
		t.Fatalf("err = %v, want non-movement error", err)
	}
	if led.prepN != 1 || *sleeps != 0 {
		t.Errorf("prepN=%d sleeps=%d, want 1 and 0", led.prepN, *sleeps)
	}
}

func TestPrepareSettledStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	orig := prepareSettleSleep
	prepareSettleSleep = func(c context.Context, _ time.Duration) error {
		cancel()
		return c.Err()
	}
	t.Cleanup(func() { prepareSettleSleep = orig })

	led := &fakeSettleLedger{
		ends: []int64{26, 27, 27, 27},
		prep: loadPrepareFixture(t),
	}
	_, err := prepareSettled(ctx, led, ledger.PrepareRequest{})
	if !errors.Is(err, dryrun.ErrLedgerEndMoved) {
		t.Fatalf("err = %v, want dryrun.ErrLedgerEndMoved", err)
	}
	if led.prepN != 1 {
		t.Errorf("prepN=%d, want 1 (stopped after cancel)", led.prepN)
	}
}

func TestSandboxPreparerMapsPersistentMovement(t *testing.T) {
	withNoSleep(t)
	led := &fakeSettleLedger{
		ends: []int64{1, 2, 2, 3, 3, 4},
		prep: loadPrepareFixture(t),
	}
	cmd := json.RawMessage(`{"CreateCommand":{"templateId":"#pkg:Mod:T","createArguments":{"owner":"Alice::1"}}}`)
	_, err := (sandboxPreparer{led: led}).Prepare(context.Background(), ledger.SubmitRequest{
		CommandID: "cmd-1",
		ActAs:     []string{"Alice::1"},
		Commands:  []json.RawMessage{cmd},
	})
	if !errors.Is(err, runner.ErrPrepareMovedLedger) {
		t.Fatalf("err = %v, want runner.ErrPrepareMovedLedger", err)
	}
}
