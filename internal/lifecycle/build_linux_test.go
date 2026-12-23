// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// pollDeadline is how long the test will wait for a child to appear
// or disappear; it is a bound, not a sleep-and-hope delay.
const pollDeadline = 5 * time.Second

// waitUntil calls ok until it is true or d elapses, and reports whether
// ok was true. It polls so the test does not depend on a fixed sleep.
//
// The first true answer is final: waitUntil returns true at once and
// never calls ok again. (The earlier version re-evaluated ok after the
// loop, so an ok that flipped true -> false between the two calls made
// a condition that had been met report failure. With the processAlive
// reap race that turned a pass into a failure after 0.01 s.) ok is
// always called at least once, even when d is zero or negative, and a
// final call is made at the deadline so a condition that became true
// during the last sleep is still seen.
func waitUntil(d time.Duration, ok func() bool) bool {
	// deadline is the last instant we will poll.
	deadline := time.Now().Add(d)
	for {
		if ok() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestBuildCancelKillsProcessGroup starts a fake dpm that forks a
// sleeping child, cancels the Build context after that child has
// written its pid, and checks the child is gone. On Linux, Build
// puts dpm in its own process group and SIGKILLs the group, so the
// child cannot outlive the cancel the way a JVM forked by dpm would
// if only dpm itself were killed.
func TestBuildCancelKillsProcessGroup(t *testing.T) {
	cfg := fakeDPM(t, `sleep 60 &
echo $! > child.pid
wait
`)
	// pidPath is where the script writes the child's pid.
	pidPath := filepath.Join(cfg.Dir, "child.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// done receives Build's result; Build runs in the background so
	// the test can wait for the child, then cancel.
	done := make(chan error, 1)
	go func() { done <- Build(ctx, cfg) }()

	var pid int
	if !waitUntil(pollDeadline, func() bool {
		b, err := os.ReadFile(pidPath)
		if err != nil {
			return false
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || n <= 0 || syscall.Kill(n, 0) != nil {
			return false
		}
		pid = n
		return true
	}) {
		t.Fatal("child pid file was not written, or the child was not alive, within the poll deadline")
	}

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Build succeeded; want a cancel error")
		}
	case <-time.After(pollDeadline):
		t.Fatal("Build did not return after cancel")
	}
	// processAlive, not syscall.Kill(pid, 0): a killed child that is left
	// as an unreaped zombie (bare container without an init) still answers
	// kill(pid, 0), but it is dead. See processAlive.
	if !waitUntil(pollDeadline, func() bool { return !processAlive(pid) }) {
		t.Fatalf("child pid %d still alive after Build canceled; the process group was not killed", pid)
	}
}
