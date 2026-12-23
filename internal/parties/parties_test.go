// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package parties

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
)

func seed(b byte) *bytes.Reader {
	buf := bytes.Repeat([]byte{b}, runIDBytes)
	return bytes.NewReader(buf)
}

func TestHintDeterministicAndSeedable(t *testing.T) {
	r1, err := newRunFrom(seed(0xab))
	if err != nil {
		t.Fatal(err)
	}
	r2, err := newRunFrom(seed(0xab))
	if err != nil {
		t.Fatal(err)
	}
	if r1.ID() != r2.ID() || len(r1.ID()) != runIDHexLen {
		t.Fatalf("id %q vs %q", r1.ID(), r2.ID())
	}
	h1, err := r1.Hint("Alice")
	if err != nil {
		t.Fatal(err)
	}
	h2, err := r1.Hint("Alice")
	if err != nil {
		t.Fatal(err)
	}
	h3, err := r2.Hint("Alice")
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h2 || h1 != h3 {
		t.Fatalf("hints not stable: %q %q %q", h1, h2, h3)
	}
	if h1 != "Alice-"+r1.ID() {
		t.Fatalf("hint=%q", h1)
	}
	for i := 0; i < len(h1); i++ {
		if !isHintByte(h1[i]) {
			t.Fatalf("invalid hint byte in %q", h1)
		}
	}
}

func TestHintUniquePerName(t *testing.T) {
	r, err := newRunFrom(seed(0x11))
	if err != nil {
		t.Fatal(err)
	}
	alice, err := r.Hint("Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := r.Hint("Bob")
	if err != nil {
		t.Fatal(err)
	}
	if alice == bob {
		t.Fatalf("Alice and Bob share hint %q", alice)
	}
}

func TestBackToBackRunsDoNotReuseHints(t *testing.T) {
	a, err := NewRun()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewRun()
	if err != nil {
		t.Fatal(err)
	}
	ha, err := a.Hint("Alice")
	if err != nil {
		t.Fatal(err)
	}
	hb, err := b.Hint("Alice")
	if err != nil {
		t.Fatal(err)
	}
	if ha == hb {
		t.Fatalf("back-to-back runs reused hint %q", ha)
	}
}

func TestSeededRunErrors(t *testing.T) {
	if _, err := newRunFrom(nil); err == nil {
		t.Fatal("nil reader should fail")
	}
	if _, err := newRunFrom(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Fatal("short reader should fail")
	}
	if _, err := (*Run)(nil).Hint("Alice"); err == nil {
		t.Fatal("nil run should fail")
	}
}

func TestHintNameValidation(t *testing.T) {
	r, err := newRunFrom(seed(0x01))
	if err != nil {
		t.Fatal(err)
	}
	longOK := "A" + strings.Repeat("x", MaxHintLen-1-runIDHexLen-len(hintSep))
	longBad := longOK + "x"
	cases := []struct {
		name    string
		wantErr string
	}{
		{"Alice", ""},
		{"Bank_1", ""},
		{"A-b", ""},
		{longOK, ""},
		{"", "name is required"},
		{"1Alice", "invalid name"},
		{"-Alice", "invalid name"},
		{"Alice:Bob", "invalid name"},
		{"Alice.Bob", "invalid name"},
		{"Alice Bob", "invalid name"},
		{"Alice::x", "invalid name"},
		{"Alçe", "invalid name"},
		{longBad, "name too long"},
	}
	for _, tc := range cases {
		h, err := r.Hint(tc.name)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("name %q: %v", tc.name, err)
				continue
			}
			if len(h) > MaxHintLen {
				t.Errorf("hint len %d > %d", len(h), MaxHintLen)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("name %q: err=%v, want %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestMapStableAndRejects(t *testing.T) {
	m := NewMap()
	if err := m.Put("Alice", "Alice::fp"); err != nil {
		t.Fatal(err)
	}
	p, err := m.Party("Alice")
	if err != nil || p != "Alice::fp" {
		t.Fatalf("party=%q err=%v", p, err)
	}
	if err := m.Put("Bob", "Bob::fp"); err != nil {
		t.Fatal(err)
	}
	p, err = m.Party("Alice")
	if err != nil || p != "Alice::fp" {
		t.Fatalf("Alice mapping changed: %q err=%v", p, err)
	}
	err = m.Put("Alice", "Alice::other")
	if err == nil || !strings.Contains(err.Error(), `name "Alice" already mapped`) {
		t.Fatalf("dup name err=%v", err)
	}
	if strings.Contains(err.Error(), "::") {
		t.Fatalf("duplicate-name error leaked a party id: %v", err)
	}
	err = m.Put("Carol", "Alice::fp")
	if err == nil || !strings.Contains(err.Error(), `party id already mapped to "Alice"`) {
		t.Fatalf("dup party err=%v", err)
	}
	if strings.Contains(err.Error(), "::") || strings.Contains(err.Error(), "Alice::fp") {
		t.Fatalf("duplicate-party error leaked a party id: %v", err)
	}
	_, err = m.Party("Unknown")
	if err == nil || !strings.Contains(err.Error(), `unknown name "Unknown"`) {
		t.Fatalf("unknown err=%v", err)
	}
	if err := m.Put("Dave", ""); err == nil || !strings.Contains(err.Error(), "party id is required") {
		t.Fatalf("empty party err=%v", err)
	}
	if err := m.Put("", "x"); err == nil || !strings.Contains(err.Error(), "name is required") {
		t.Fatalf("empty name err=%v", err)
	}
}

func TestMapRace(t *testing.T) {
	m := NewMap()
	names := []string{"Alice", "Bob", "Carol", "Dave", "Eve", "Fay", "Gus", "Han"}
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func(n, party string) {
			defer wg.Done()
			if err := m.Put(n, party); err != nil {
				t.Errorf("Put %s: %v", n, err)
			}
			got, err := m.Party(n)
			if err != nil || got != party {
				t.Errorf("Party %s: %q %v", n, got, err)
			}
		}(n, n+"::fp"+string(rune('0'+i)))
	}
	wg.Wait()
}

type countingAlloc struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (c *countingAlloc) AllocateParty(ctx context.Context, hint string) (string, error) {
	c.mu.Lock()
	c.calls++
	err := c.err
	c.mu.Unlock()
	if err != nil {
		return "", err
	}
	return hint + "::fp", nil
}

func (c *countingAlloc) n() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func testRun(t *testing.T) *Run {
	t.Helper()
	r, err := newRunFrom(seed(0x44))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAllocateDuplicateMakesZeroLedgerCalls(t *testing.T) {
	a := &countingAlloc{}
	m := NewMap()
	run := testRun(t)
	if _, err := Allocate(context.Background(), a, run, m, "Alice"); err != nil {
		t.Fatal(err)
	}
	if a.n() != 1 {
		t.Fatalf("calls=%d want 1", a.n())
	}
	_, err := Allocate(context.Background(), a, run, m, "Alice")
	if err == nil || !strings.Contains(err.Error(), `name "Alice" already mapped`) {
		t.Fatalf("err=%v", err)
	}
	if a.n() != 1 {
		t.Fatalf("duplicate made %d ledger calls, want 1 total", a.n())
	}
}

func TestAllocateFailedCallFreesName(t *testing.T) {
	a := &countingAlloc{err: errLedger}
	m := NewMap()
	run := testRun(t)
	_, err := Allocate(context.Background(), a, run, m, "Alice")
	if err == nil || !strings.Contains(err.Error(), "ledger down") {
		t.Fatalf("err=%v", err)
	}
	if a.n() != 1 {
		t.Fatalf("calls=%d", a.n())
	}
	if _, err := m.Party("Alice"); err == nil || !strings.Contains(err.Error(), `unknown name "Alice"`) {
		t.Fatalf("name was not freed: %v", err)
	}
	a.err = nil
	if _, err := Allocate(context.Background(), a, run, m, "Alice"); err != nil {
		t.Fatal(err)
	}
	if a.n() != 2 {
		t.Fatalf("retry calls=%d want 2", a.n())
	}
}

func TestAllocateConcurrentSameNameOneLedgerCall(t *testing.T) {
	a := &countingAlloc{}
	m := NewMap()
	run := testRun(t)
	const n = 16
	var start, done sync.WaitGroup
	start.Add(n)
	done.Add(n)
	var ok, already int
	var mu sync.Mutex
	for i := 0; i < n; i++ {
		go func() {
			defer done.Done()
			start.Done()
			start.Wait()
			_, err := Allocate(context.Background(), a, run, m, "Alice")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
				return
			}
			if strings.Contains(err.Error(), `name "Alice" already mapped`) {
				already++
				return
			}
			t.Errorf("err=%v", err)
		}()
	}
	done.Wait()
	if a.n() != 1 {
		t.Fatalf("ledger calls=%d want 1", a.n())
	}
	if ok != 1 || already != n-1 {
		t.Fatalf("ok=%d already=%d", ok, already)
	}
}

func TestAllocateNilMapOrRunMakesZeroCalls(t *testing.T) {
	a := &countingAlloc{}
	run := testRun(t)
	_, err := Allocate(context.Background(), a, run, nil, "Alice")
	if err == nil || !strings.Contains(err.Error(), "map is required") {
		t.Fatalf("nil map err=%v", err)
	}
	_, err = Allocate(context.Background(), a, nil, NewMap(), "Alice")
	if err == nil || !strings.Contains(err.Error(), "run is required") {
		t.Fatalf("nil run err=%v", err)
	}
	if a.n() != 0 {
		t.Fatalf("calls=%d want 0", a.n())
	}
}

func TestZeroValueMapDoesNotPanic(t *testing.T) {
	var m Map
	if err := m.Put("Alice", "Alice::fp"); err != nil {
		t.Fatal(err)
	}
	p, err := m.Party("Alice")
	if err != nil || p != "Alice::fp" {
		t.Fatalf("party=%q err=%v", p, err)
	}
	var empty Map
	_, err = empty.Party("Alice")
	if err == nil || !strings.Contains(err.Error(), `unknown name "Alice"`) {
		t.Fatalf("empty Party err=%v", err)
	}
}

var errLedger = &staticError{"ledger down"}

type staticError struct{ s string }

func (e *staticError) Error() string { return e.s }

func TestPutRejectsReservedName(t *testing.T) {
	m := NewMap()
	if err := m.reserve("Alice"); err != nil {
		t.Fatal(err)
	}
	err := m.Put("Alice", "Alice::fp")
	if err == nil || !strings.Contains(err.Error(), `name "Alice" is reserved`) {
		t.Fatalf("Put reserved err=%v", err)
	}
	if err := m.Put("Alice", ""); err == nil || !strings.Contains(err.Error(), "party id is required") {
		t.Fatalf("empty party on reserved err=%v", err)
	}
	if _, err := m.Party("Alice"); err == nil {
		t.Fatal("reserved name should not resolve")
	}
	if err := m.bind("Alice", "Alice::fp"); err != nil {
		t.Fatal(err)
	}
	p, err := m.Party("Alice")
	if err != nil || p != "Alice::fp" {
		t.Fatalf("bind party=%q err=%v", p, err)
	}
}

func TestAllocateReleaseOnPanic(t *testing.T) {
	m := NewMap()
	run := testRun(t)
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
		if err := m.reserve("Alice"); err != nil {
			t.Fatalf("reservation leaked: %v", err)
		}
		m.release("Alice")
	}()
	_, _ = Allocate(context.Background(), panicAlloc{}, run, m, "Alice")
}

type panicAlloc struct{}

func (panicAlloc) AllocateParty(context.Context, string) (string, error) {
	panic("allocator panic")
}

func TestBindRequiresReserve(t *testing.T) {
	m := NewMap()
	if err := m.bind("Alice", "Alice::fp"); err == nil || !strings.Contains(err.Error(), "is not reserved") {
		t.Fatalf("bind without reserve err=%v", err)
	}
	if err := m.Put("Alice", "Alice::fp"); err != nil {
		t.Fatal(err)
	}
	if err := m.bind("Alice", "Alice::other"); err == nil {
		t.Fatal("bind must not overwrite a completed mapping")
	}
}
