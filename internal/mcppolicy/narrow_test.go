// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcppolicy

// Tests of the reader wrapper that narrows roots and file-size limits, and
// of the link between the loader's defaults and the server's default policy.

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
)

// recorder is an inner reader that records the cap it was given.
type recorder struct{ cap int64 }

func (r *recorder) read(root, rel string, maxBytes int64) ([]byte, error) {
	r.cap = maxBytes
	return []byte("ok"), nil
}

// TestReaderRoots checks which paths a roots list allows.
func TestReaderRoots(t *testing.T) {
	n, err := Parse([]byte(`{"version":1,"roots":["sub","reports/run1"]}`))
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	rd := n.Reader(rec.read)
	for _, rel := range []string{"sub/a.scenario.yaml", "sub", "sub/deep/x.json", "reports/run1/r.json"} {
		if _, err := rd("/ws", rel, 10); err != nil {
			t.Errorf("%s refused: %v", rel, err)
		}
	}
	for _, rel := range []string{"sub2/a.scenario.yaml", "other.json", "reports/run2/r.json", "reports/run1x.json", "reports"} {
		if _, err := rd("/ws", rel, 10); !errors.Is(err, mcpfs.ErrPath) {
			t.Errorf("%s not refused: %v", rel, err)
		}
	}
	// An empty roots list allows no file.
	n, _ = Parse([]byte(`{"version":1,"roots":[]}`))
	if _, err := n.Reader(rec.read)("/ws", "a.json", 10); !errors.Is(err, mcpfs.ErrPath) {
		t.Error("empty roots allowed a file")
	}
	// No roots key: every path passes.
	n, _ = Parse([]byte(`{"version":1}`))
	if _, err := n.Reader(rec.read)("/ws", "a.json", 10); err != nil {
		t.Error("no roots key refused a file")
	}
}

// TestReaderCaps checks that the wrapper lowers the cap of the matching
// kind of read and leaves other caps alone.
func TestReaderCaps(t *testing.T) {
	n, _ := Parse([]byte(`{"version":1,"limits":{"maxScenarioBytes":1000,"maxReportBytes":2000}}`))
	if !n.NeedsReader() {
		t.Fatal("lowered file caps should need a reader wrapper")
	}
	rec := &recorder{}
	rd := n.Reader(rec.read)
	for _, c := range []struct{ in, want int64 }{
		{int64(DefaultMaxScenarioBytes), 1000},
		{int64(DefaultMaxReportBytes), 2000},
		{123, 123},
	} {
		rec.cap = -1
		if _, err := rd("/ws", "a", c.in); err != nil || rec.cap != c.want {
			t.Errorf("cap %d: inner got %d, err %v, want %d", c.in, rec.cap, err, c.want)
		}
	}
}

// TestLoadFIFO refuses a named pipe without blocking on it.
func TestLoadFIFO(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skipf("SKIPPED: mkfifo: %v", err)
	}
	if n, err := load(p); n != nil || !errors.Is(err, ErrRejected) {
		t.Errorf("FIFO accepted: %v", err)
	}
	_ = os.Remove(p)
}
