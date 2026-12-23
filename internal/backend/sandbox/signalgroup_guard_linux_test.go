// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"syscall"
	"testing"
)

// TestSignalGroupRefusesPgidAtMostOne (Refs: CI-RUNNER-KILLS): signalGroup must not
// call killGroup for pid 0 or 1, and must still call it for a normal pid. The
// recorder here only records; it never sends a signal.
func TestSignalGroupRefusesPgidAtMostOne(t *testing.T) {
	for _, tc := range []struct {
		pid  int
		want int
	}{{0, 0}, {1, 0}, {-1, 0}, {4242, 1}} {
		var got []int
		s := &Sandbox{verified: true, pid: tc.pid, exited: make(chan struct{})}
		s.cfg.killGroup = func(pgid int, sig syscall.Signal) error {
			got = append(got, pgid)
			return nil
		}
		s.signalGroup(syscall.SIGINT)
		if len(got) != tc.want {
			t.Errorf("pid %d: killGroup called %d times, want %d", tc.pid, len(got), tc.want)
		}
	}
}
