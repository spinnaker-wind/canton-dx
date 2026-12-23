// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package lifecycle

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureBuildCmd puts dpm in its own process group and, when the
// context ends, SIGKILLs that group so a JVM that dpm forked cannot
// outlive the cancel. Setpgid and the group kill must stay together:
// a group kill without Setpgid would signal the caller's group.
func configureBuildCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// proc is the running dpm; nil if Cancel races with a failed Start.
		proc := cmd.Process
		if proc == nil {
			return nil
		}
		return killGroup(proc.Pid)
	}
}

// killGroup SIGKILLs the whole process group led by pgid (the group
// Setpgid created, whose id equals dpm's pid) and returns nil when the
// signal was delivered.
//
// ESRCH means no process is left in the group: dpm and every child it
// forked have already exited and been reaped, so the goal of Cancel,
// "nothing of this build outlives the cancel", already holds. That is
// reported as os.ErrProcessDone, the value os/exec documents for "the
// process finished before the signal". os/exec then ignores it and
// Build returns the real outcome of the command. Returning the raw
// ESRCH instead made os/exec report a build that had exited 0 just
// before the cancel as failed, with "exec: canceling Cmd: no such
// process" in place of the real result. Every other error (EPERM,
// EINVAL) is a real failure to kill and is returned unchanged, so a
// group that could not be killed is never reported as killed.
//
// pgid must be a real group id greater than 1. kill(-1, sig) signals
// every process the caller may signal, and kill(0, sig) signals the
// caller's own group, so neither is ever sent: they return EINVAL
// instead. (os/exec only gives Cancel a started process, so this is
// a guard against a future caller bug, not a reachable path today.)
func killGroup(pgid int) error {
	if pgid <= 1 {
		return syscall.EINVAL
	}
	err := syscall.Kill(-pgid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
