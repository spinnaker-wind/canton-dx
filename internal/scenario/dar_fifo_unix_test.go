// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package scenario

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestReadDARsDoesNotBlockOnFIFOSwap checks a leaf swapped for a
// FIFO after the walk. A hook replaces the walked leaf with a FIFO
// (a named pipe). Opening a FIFO for reading normally waits for a
// writer forever, so a plain open would hang the run. ReadDARs must
// open non-blocking and return [ErrInvalidDAR] within the timeout.
// What this test proves is that the open does not hang: removing
// O_NONBLOCK makes it time out. It does not isolate the handle
// checks: the FIFO has no writer, so a read returns no bytes and the
// empty-file refusal also gives [ErrInvalidDAR]. It matters because
// a hang here would stall a whole CI job. The test is Unix-only: a
// FIFO and O_NONBLOCK semantics are not claimed on Windows, and the
// build tag keeps this file out of a windows build.
func TestReadDARsDoesNotBlockOnFIFOSwap(t *testing.T) {
	// dir is the workspace root; leaf is the walked file the hook
	// replaces with a FIFO.
	dir := darWorkspace(t)
	leaf := filepath.Join(dir, "lib", "app.dar")
	withDARHook(t, func(string) {
		if err := os.Remove(leaf); err != nil {
			t.Errorf("remove: %v", err)
			return
		}
		if err := syscall.Mkfifo(leaf, 0o600); err != nil {
			t.Errorf("mkfifo: %v", err)
		}
	})
	// done carries ReadDARs' error; it is buffered so a late
	// goroutine can finish after a timeout without blocking.
	done := make(chan error, 1)
	go func() {
		_, err := ReadDARs(darDoc("lib/app.dar"), dir)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrInvalidDAR) {
			t.Errorf("ReadDARs on a FIFO = %v, want ErrInvalidDAR", err)
		}
	case <-time.After(3 * time.Second):
		// Unblock the stuck open by giving the FIFO a writer, so the
		// goroutine does not outlive the test, then fail.
		if w, err := os.OpenFile(leaf, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
		t.Fatal("ReadDARs blocked on a FIFO swapped in after the walk")
	}
}
