// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package parties_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/parties"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "ledger", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ledgerClient(t *testing.T, h http.HandlerFunc) *ledger.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := ledger.New(srv.URL, ledger.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAllocateUsesFixtureAndMapsName(t *testing.T) {
	var gotHint string
	c := ledgerClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/parties" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		gotHint = body["partyIdHint"]
		_, _ = w.Write(fixture(t, "allocate-party.json"))
	})
	run, err := parties.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	m := parties.NewMap()
	party, err := parties.Allocate(context.Background(), c, run, m, "Alice")
	if err != nil {
		t.Fatal(err)
	}
	wantHint, err := run.Hint("Alice")
	if err != nil {
		t.Fatal(err)
	}
	if gotHint != wantHint || !strings.HasPrefix(gotHint, "Alice-") {
		t.Fatalf("hint sent=%q want=%q", gotHint, wantHint)
	}
	if party != "Alice::fingerprint" {
		t.Fatalf("party=%q", party)
	}
	got, err := m.Party("Alice")
	if err != nil || got != party {
		t.Fatalf("map=%q err=%v", got, err)
	}
}

func TestAllocateBackToBackRunsDoNotReuseHints(t *testing.T) {
	var hints []string
	c := ledgerClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		hint := body["partyIdHint"]
		hints = append(hints, hint)
		resp := `{"partyDetails":{"party":"` + hint + `::fp","isLocal":true}}`
		_, _ = w.Write([]byte(resp))
	})
	seen := make(map[string]bool)
	for i := 0; i < 2; i++ {
		run, err := parties.NewRun()
		if err != nil {
			t.Fatal(err)
		}
		m := parties.NewMap()
		if _, err := parties.Allocate(context.Background(), c, run, m, "Alice"); err != nil {
			t.Fatal(err)
		}
		if _, err := parties.Allocate(context.Background(), c, run, m, "Bob"); err != nil {
			t.Fatal(err)
		}
	}
	if len(hints) != 4 {
		t.Fatalf("hints=%d", len(hints))
	}
	for _, h := range hints {
		if seen[h] {
			t.Fatalf("reused hint %q", h)
		}
		seen[h] = true
	}
	// same-run Alice/Bob differ; the two Alice hints from different runs differ
	if !strings.HasPrefix(hints[0], "Alice-") || !strings.HasPrefix(hints[1], "Bob-") {
		t.Fatalf("unexpected hints %q", hints)
	}
}

func TestAllocateRejectsDuplicateName(t *testing.T) {
	c := ledgerClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"partyDetails":{"party":"` + body["partyIdHint"] + `::fp"}}`))
	})
	run, err := parties.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	m := parties.NewMap()
	if _, err := parties.Allocate(context.Background(), c, run, m, "Alice"); err != nil {
		t.Fatal(err)
	}
	_, err = parties.Allocate(context.Background(), c, run, m, "Alice")
	if err == nil || !strings.Contains(err.Error(), `name "Alice" already mapped`) {
		t.Fatalf("err=%v", err)
	}
}

func TestAllocateRequiresAllocator(t *testing.T) {
	run, err := parties.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parties.Allocate(context.Background(), nil, run, parties.NewMap(), "Alice"); err == nil {
		t.Fatal("nil allocator should fail")
	}
}

func TestAllocateTypedNilClient(t *testing.T) {
	run, err := parties.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	var c *ledger.Client
	_, err = parties.Allocate(context.Background(), c, run, parties.NewMap(), "Alice")
	if err == nil || !strings.Contains(err.Error(), "allocator is required") {
		t.Fatalf("err=%v", err)
	}
}

type otherAlloc struct{}

func (*otherAlloc) AllocateParty(context.Context, string) (string, error) {
	panic("typed-nil allocator must not be called")
}

func TestAllocateTypedNilOther(t *testing.T) {
	run, err := parties.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	var a *otherAlloc
	_, err = parties.Allocate(context.Background(), a, run, parties.NewMap(), "Alice")
	if err == nil || !strings.Contains(err.Error(), "allocator is required") {
		t.Fatalf("err=%v", err)
	}
}
