// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParsePortFile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		in     string
		ledger int
		all    []int
		notYet bool
	}{
		{"ci10 shape", `{"sandbox":{"ledgerApi":18701,"adminApi":18702,"jsonApi":18706}}`, 18701, []int{18701, 18702, 18706}, false},
		{"list", `[{"x":{"ledgerApi":6865}},{"jsonApi":7575}]`, 6865, []int{6865, 7575}, false},
		{"empty", ``, 0, nil, true},
		{"partial", `{"sandbox":{"ledgerApi":187`, 0, nil, true},
		{"no ledger", `{"adminApi":18702}`, 0, nil, true},
		{"float ledger", `{"ledgerApi":6865.5}`, 0, nil, true},
		{"bool and string ignored", `{"ledgerApi":true,"a":"6865","b":{"ledgerApi":6865},"c":0,"d":70000}`, 6865, []int{6865}, false},
	} {
		pf, err := ParsePortFile([]byte(tc.in))
		if tc.notYet {
			if !errors.Is(err, errNotYet) {
				t.Errorf("%s: err = %v, want errNotYet", tc.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if pf.LedgerAPI != tc.ledger || len(pf.All) != len(tc.all) {
			t.Errorf("%s: got %+v", tc.name, pf)
			continue
		}
		for i := range tc.all {
			if pf.All[i] != tc.all[i] {
				t.Errorf("%s: All = %v, want %v", tc.name, pf.All, tc.all)
			}
		}
	}
}

func TestReadPortFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadPortFile(filepath.Join(dir, "missing.json")); !errors.Is(err, errNotYet) {
		t.Fatalf("missing: %v", err)
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, make([]byte, maxPortFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPortFile(big); err == nil || errors.Is(err, errNotYet) {
		t.Fatalf("oversize: %v", err)
	}
}

// The reader never follows a symlink and never blocks on a FIFO.
func TestReadPortFileRefusesSymlinkAndFIFO(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.json")
	if err := os.WriteFile(real, []byte(`{"ledgerApi":6865}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if pf, err := ReadPortFile(real); err != nil || pf.LedgerAPI != 6865 {
		t.Fatalf("regular file: %+v, %v", pf, err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPortFile(link); !errors.Is(err, errNotRegular) {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := ReadPortFile(dir); !errors.Is(err, errNotRegular) {
		t.Fatalf("directory: %v", err)
	}
	fifo := filepath.Join(dir, "fifo.json")
	if err := mkfifo(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	done := make(chan error, 1)
	go func() { _, err := ReadPortFile(fifo); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, errNotRegular) {
			t.Fatalf("fifo: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ReadPortFile blocked on a FIFO")
	}
}
