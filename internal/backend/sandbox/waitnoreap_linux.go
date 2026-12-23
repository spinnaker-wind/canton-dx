// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64 || loong64 || ppc64 || ppc64le || riscv64 || s390x)

package sandbox

import (
	"fmt"
	"syscall"
	"unsafe"
)

// exitStatusKnown: exit descriptions carry "exit status N" here.
const exitStatusKnown = true

// waitNoReap blocks until pid exits without reaping it
// (waitid(P_PID, pid, WEXITED|WNOWAIT)) and describes how it ended.
// pinned is true only when siginfo si_pid matched, so the leader's
// zombie still pins the pgid and a group signal is safe. The leader
// starttime is only needed by the fallback. waitid(WEXITED)
// reports a thread-group leader only once every thread has exited.
//
// Restricted to 64-bit Linux arches whose siginfo_t layout we have
// verified (si_code at 8, si_pid at 16, si_status at 24, with 4 bytes
// of padding after si_code so the union is 8-byte aligned). mips64
// and mips64le swap si_code and si_errno, so they use the fallback
// in waitnoreap_other_linux.go.
func waitNoReap(pid int, _ uint64) (desc string, pinned bool) {
	const pPID, wEXITED, wNOWAIT = 1, 0x4, 0x1000000
	// [16]uint64 is 128 bytes and 8-byte aligned, as siginfo_t requires.
	var buf [16]uint64
	p := unsafe.Pointer(&buf[0])
	for {
		_, _, e := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid),
			uintptr(p), wEXITED|wNOWAIT, 0, 0)
		if e == syscall.EINTR {
			continue
		}
		if e != 0 {
			return "waitid: " + e.Error(), false
		}
		break
	}
	code := *(*int32)(unsafe.Add(p, 8))
	if *(*int32)(unsafe.Add(p, 16)) != int32(pid) { // layout guard (si_pid)
		return "exited (status unknown)", false
	}
	st := *(*int32)(unsafe.Add(p, 24))
	if code == 1 { // CLD_EXITED
		return fmt.Sprintf("exit status %d", st), true
	}
	return "signal: " + syscall.Signal(st).String(), true
}
