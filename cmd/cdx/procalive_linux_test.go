// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// procStateGone reports whether a /proc/<pid>/stat state character means
// the process has already exited. "Z" is a zombie: the process has exited
// but its exit status has not been collected by its parent yet. "X" and
// "x" are dead states the kernel uses briefly while tearing a process
// down. None of these processes can run code or hold resources any more,
// so for a test that asks "was this process killed?" they count as dead.
func procStateGone(state string) bool {
	return state == "Z" || state == "X" || state == "x"
}

// procStatState returns the state character (field 3) of the contents of
// a /proc/<pid>/stat file. The format is "pid (comm) state ...". comm is
// the executable name and may itself contain spaces or parentheses, so
// the parser starts after the LAST ')' in the file, never the first.
// ok is false when the contents do not have that shape.
func procStatState(data string) (state string, ok bool) {
	// i is the index of the last ')', which closes the comm field.
	i := strings.LastIndexByte(data, ')')
	if i < 0 {
		return "", false
	}
	// fields[0] is the state character, the first field after comm.
	fields := strings.Fields(data[i+1:])
	if len(fields) == 0 {
		return "", false
	}
	return fields[0], true
}

// processAlive reports whether pid still names a process that is running
// or sleeping, as opposed to one that has exited.
//
// Why not just syscall.Kill(pid, 0)? That call returns nil for a zombie
// too, because a zombie still has an entry in the process table until its
// parent collects it. When a killed grandchild is orphaned, it is
// re-parented to PID 1. In a normal system PID 1 (an init such as systemd
// or tini) collects orphans, so the zombie disappears at once. In a bare
// container without an init (for example a Docker or CI container started
// without --init, as in the quickstart-verify workflow), PID 1 is often a
// plain program that never collects adopted children. The killed
// grandchild then stays a zombie forever, and syscall.Kill(pid, 0) keeps
// reporting it as alive. That made TestDPMVersionKillsGroup and
// TestBuildCancelKillsProcessGroup fail in quickstart-verify run
// 48958740529 even though the process-group kill itself worked.
//
// So on Linux a process counts as dead when syscall.Kill(pid, 0) fails
// with ESRCH (no such process), or when /proc/<pid>/stat shows state Z,
// X or x. If /proc/<pid>/stat cannot be read or parsed, the answer falls
// back to the kill(pid, 0) result.
func processAlive(pid int) bool {
	// err is the result of the existence probe; signal 0 sends nothing.
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return false
	}
	// data is the raw /proc/<pid>/stat line for pid.
	data, rerr := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if rerr != nil {
		// The entry vanished between the two reads: the process is gone.
		// Any other read error leaves only the kill(pid, 0) answer.
		return !errors.Is(rerr, os.ErrNotExist)
	}
	state, ok := procStatState(string(data))
	if !ok {
		return true
	}
	return !procStateGone(state)
}
