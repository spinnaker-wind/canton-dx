// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || 386 || arm64 || loong64 || ppc64 || ppc64le || riscv64 || s390x)

package sandbox

import (
	"syscall"
	"testing"
)

// Linux generic syscall numbers for pidfd_open and pidfd_send_signal
// (asm-generic / the arches listed in the build constraint). Other
// arches (mips, and the rest) use the fallback in
// pidfd_linux_other_test.go and never issue these numbers.
const (
	sysPidfdSendSignal = 424
	sysPidfdOpen       = 434
)

func pidfdOpen(pid int) (int, error) {
	r, _, err := syscall.RawSyscall(sysPidfdOpen, uintptr(pid), 0, 0)
	if err != 0 {
		return -1, err
	}
	return int(r), nil
}

func pidfdSendSignal(fd int, sig syscall.Signal) error {
	_, _, err := syscall.RawSyscall6(sysPidfdSendSignal, uintptr(fd), uintptr(sig), 0, 0, 0, 0)
	if err != 0 {
		return err
	}
	return nil
}

// killIfSame SIGKILLs pid only if /proc starttime still matches start,
// and only through a pidfd. A pid reused after a reap is not
// signalled: starttime is checked before and after pidfd_open.
func killIfSame(pid int, start uint64) {
	if pid <= 0 || start == 0 {
		return
	}
	st, ok := readStat(pid)
	if !ok || st.start != start {
		return
	}
	fd, err := pidfdOpen(pid)
	if err != nil {
		return
	}
	defer func() { _ = syscall.Close(fd) }()
	st, ok = readStat(pid)
	if !ok || st.start != start {
		return
	}
	_ = pidfdSendSignal(fd, syscall.SIGKILL)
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
	fd, err := pidfdOpen(pid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Close(fd) }()
	st, ok = readStat(pid)
	if !ok || st.start != start {
		t.Fatalf("pid %d reused before pidfd signal", pid)
	}
	if err := pidfdSendSignal(fd, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
}
