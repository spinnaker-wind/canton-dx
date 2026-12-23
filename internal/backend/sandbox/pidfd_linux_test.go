// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"os"
	"testing"
)

func cleanupProcess(t *testing.T, p *os.Process, start uint64) {
	t.Helper()
	t.Cleanup(func() {
		killIfSame(p.Pid, start)
		_, _ = p.Wait()
	})
}

func cleanupPid(t *testing.T, pid int, start uint64) {
	t.Helper()
	t.Cleanup(func() { killIfSame(pid, start) })
}
