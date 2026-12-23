// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestDPMVersionKillsGroup checks that a hung probe whose child left a
// grandchild holding the output pipe still returns soon after the
// deadline, and that the grandchild is killed with the process group.
func TestDPMVersionKillsGroup(t *testing.T) {
	dir := t.TempDir()
	p, pidFile := filepath.Join(dir, "dpm"), filepath.Join(dir, "pid")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nsleep 30 &\necho $! > "+pidFile+"\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { dpmVersionTimeout = d }(dpmVersionTimeout)
	dpmVersionTimeout = 300 * time.Millisecond
	start := time.Now()
	if _, err := runDPMVersion(context.Background(), p); !errors.Is(err, errProbeTimeout) {
		t.Errorf("err %v, want errProbeTimeout", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %v; a grandchild held the pipe", d)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	// processAlive, not syscall.Kill(pid, 0): a killed grandchild that is
	// left as an unreaped zombie (bare container without an init) still
	// answers kill(pid, 0), but it is dead. See processAlive.
	for i := 0; processAlive(pid); i++ {
		if i == 40 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("grandchild %d survived the probe's group kill", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestDPMVersionWaitDelay checks that a grandchild which left the
// probe's process group (setsid) and still holds the output pipe
// cannot stall the probe past WaitDelay after the deadline.
func TestDPMVersionWaitDelay(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid")
	}
	dir := t.TempDir()
	p, pidFile := filepath.Join(dir, "dpm"), filepath.Join(dir, "pid")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nsetsid sh -c 'echo $$ > "+pidFile+"; exec sleep 8' &\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { dpmVersionTimeout = d }(dpmVersionTimeout)
	dpmVersionTimeout = 300 * time.Millisecond
	start := time.Now()
	_, err := runDPMVersion(context.Background(), p)
	if b, rerr := os.ReadFile(pidFile); rerr == nil {
		pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	if !errors.Is(err, errProbeTimeout) {
		t.Errorf("err %v, want errProbeTimeout", err)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("took %v; the escaped grandchild stalled the probe", d)
	}
}
