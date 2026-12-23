// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && !(amd64 || 386 || arm64 || loong64 || ppc64 || ppc64le || riscv64 || s390x)

package sandbox

import (
	"syscall"
	"testing"
)

// killIfSame SIGKILLs pid only if /proc starttime still matches start.
// This fallback is for arches whose pidfd syscall numbers are
// not the Linux generic 424/434 values; it never issues those numbers.
func killIfSame(pid int, start uint64) {
	if pid <= 0 || start == 0 {
		return
	}
	st, ok := readStat(pid)
	if !ok || st.start != start {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func mustKillIfSame(t *testing.T, pid int, start uint64) {
	t.Helper()
	if pid <= 0 || start == 0 {
		t.Fatalf("mustKillIfSame: pid=%d start=%d", pid, start)
	}
	st, ok := readStat(pid)
	if !ok || st.start != start {
		t.Fatalf("pid %d starttime changed or gone, not signalling", pid)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
}
