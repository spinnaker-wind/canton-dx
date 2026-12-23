// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sandbox

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestBlockAtAndFlags(t *testing.T) {
	p, err := BlockAt(18701)
	if err != nil {
		t.Fatal(err)
	}
	want := Ports{18701, 18702, 18703, 18704, 18705, 18706}
	if p != want {
		t.Fatalf("BlockAt = %+v", p)
	}
	got := p.flags()
	wantFlags := []string{"--ledger-api-port", "18701", "--admin-api-port", "18702",
		"--sequencer-public-port", "18703", "--sequencer-admin-port", "18704",
		"--mediator-admin-port", "18705", "--json-api-port", "18706"}
	if len(got) != len(wantFlags) {
		t.Fatalf("flags = %v", got)
	}
	for i := range got {
		if got[i] != wantFlags[i] {
			t.Fatalf("flags[%d] = %q, want %q", i, got[i], wantFlags[i])
		}
	}
}

func TestPortsValidate(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    Ports
		ok   bool
	}{
		{"ok", Ports{2000, 2001, 2002, 2003, 2004, 2005}, true},
		{"zero", Ports{}, false},
		{"privileged", Ports{80, 2001, 2002, 2003, 2004, 2005}, false},
		{"too high", Ports{65536, 2001, 2002, 2003, 2004, 2005}, false},
		{"dup", Ports{2000, 2000, 2002, 2003, 2004, 2005}, false},
	} {
		err := tc.p.Validate()
		if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrPorts)) {
			t.Errorf("%s: Validate = %v", tc.name, err)
		}
	}
	if _, err := BlockAt(65531); err == nil {
		t.Error("BlockAt(65531) should overflow")
	}
}

func TestAllocatorDisjointConcurrent(t *testing.T) {
	if _, err := NewAllocator(18700, 5); !errors.Is(err, ErrPorts) {
		t.Fatalf("stride 5: %v", err)
	}
	a, err := NewAllocator(18700, 100)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []Ports
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := a.Next()
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			got = append(got, p)
			mu.Unlock()
		}()
	}
	wg.Wait()
	for i := range got {
		for j := i + 1; j < len(got); j++ {
			if got[i].Overlaps(got[j]) {
				t.Fatalf("blocks overlap: %+v %+v", got[i], got[j])
			}
		}
	}
	b, _ := NewAllocator(65530, 6)
	if _, err := b.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Next(); !errors.Is(err, ErrPorts) {
		t.Fatalf("exhausted allocator: %v", err)
	}
}

func TestCheckFree(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	busy := l.Addr().(*net.TCPAddr).Port
	err = CheckFree([]int{busy})
	if !errors.Is(err, ErrPortInUse) {
		t.Fatalf("CheckFree(busy) = %v", err)
	}
	if want := strconv.Itoa(busy); !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not name port %s", err, want)
	}
}
