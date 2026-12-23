// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Tests of the C-12 observer rights guard as cdx test wires it (issue
// #292 slice 3, design note m2-test-runner-corpus.md D-5, rows C12-1
// and C12-2): the corpus-only plant flag grants a reader
// CanReadAsAnyParty, and the guard must refuse before any read.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/observe"
)

// provisionWith provisions Alice and Carol through the production
// adapter over a fake participant, with plant ("" for none).
func provisionWith(t *testing.T, plant string) (*fakeParticipant, runnerObserver, error) {
	t.Helper()
	f := &fakeParticipant{page: func(string, int64, int64) []any { return nil }}
	env := startParticipant(t, f)
	obs, _, err := sandboxObserver(env)
	if err != nil {
		t.Fatal(err)
	}
	ro := obs.(runnerObserver)
	if plant != "" {
		ro.plantParty, ro.planter = plant, env.Ledger
	}
	ids := []string{"Alice-35cd66673712e40782a8df94082e0650::1220", "Carol-35cd66673712e40782a8df94082e0650::1220"}
	return f, ro, ro.Provision(context.Background(), "participant_admin", ids)
}

// TestC12ExactReadersProceed is row C12-2: readers holding exactly
// CanReadAs(party) pass the guard, and a read is then made.
func TestC12ExactReadersProceed(t *testing.T) {
	f, ro, err := provisionWith(t, "")
	if err != nil {
		t.Fatalf("Provision with exact readers: %v", err)
	}
	if _, err := ro.Observe(context.Background(), 4, 6); err != nil {
		t.Fatalf("Observe with exact readers: %v", err)
	}
	if len(f.reads) != 2 {
		t.Fatalf("reads = %v, want one per party", f.reads)
	}
}

// TestC12AnyPartyReaderRefused is row C12-1: a planted
// CanReadAsAnyParty reader is refused (OBSERVER-RIGHTS), no read is
// made, and cdx test words it as the exit 5 line.
func TestC12AnyPartyReaderRefused(t *testing.T) {
	f, ro, err := provisionWith(t, "Carol")
	if !errors.Is(err, observe.ErrObserverRights) {
		t.Fatalf("Provision with a planted any-party reader: err = %v, want ErrObserverRights", err)
	}
	if len(f.reads) != 0 {
		t.Fatalf("reads = %v, want none", f.reads)
	}
	// The guard also runs before every read: Observe refuses too.
	if _, err = ro.Observe(context.Background(), 4, 6); !errors.Is(err, observe.ErrObserverRights) {
		t.Fatalf("Observe after the plant: err = %v, want ErrObserverRights", err)
	}
	if len(f.reads) != 0 {
		t.Fatalf("reads = %v after Observe, want none", f.reads)
	}
	line := observerRightsErr(err).Error()
	if !strings.HasPrefix(line, "OBSERVER-RIGHTS: observer refused: the reader of Carol-") || !strings.Contains(line, "holds CanReadAsAnyParty") {
		t.Fatalf("exit 5 line = %q", line)
	}
}

// TestC12PlantNeedsOneParty pins that the plant flag must name exactly
// one scenario party (no prefix matches like "Car" for "Carol").
func TestC12PlantNeedsOneParty(t *testing.T) {
	for _, p := range []string{"Car", "Dave", "Carol-x"} {
		if _, _, err := provisionWith(t, p); err == nil || errors.Is(err, observe.ErrObserverRights) {
			t.Errorf("plant %q: err = %v, want a refusal of the flag", p, err)
		}
	}
}
