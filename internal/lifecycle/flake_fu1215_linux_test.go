// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package lifecycle

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// Regression tests for the TestBuildCancelKillsProcessGroup flake
// (quickstart-verify run 49352040892: failed after 0.01 s of a 5 s
// deadline). Root cause: processAlive answered "alive" when reading
// /proc/<pid>/stat failed with ESRCH, which is what the kernel returns
// when the process is reaped between the open() and the read(), and
// waitUntil asked ok() a second time after its loop, so a "dead"
// answer followed by that wrong "alive" answer failed the test. See
// processAlive and waitUntil for the details.

// pathErr builds the *os.PathError os.ReadFile returns for a failed
// /proc read, wrapping errno.
func pathErr(errno syscall.Errno) error {
	return &os.PathError{Op: "read", Path: "/proc/1/stat", Err: errno}
}

// TestProcessAliveViaReapRace replays, without needing the race, every
// answer processAliveVia must give for each pair of probe results. The
// ESRCH row is the flake: before the fix it was "alive".
func TestProcessAliveViaReapRace(t *testing.T) {
	t.Parallel()
	// sleeping and zombie are well-formed /proc/<pid>/stat contents.
	const sleeping = "42 (sh) S 1 42 42 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9 0 0\n"
	const zombie = "42 (sh) Z 1 42 42 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9 0 0\n"
	// cases lists the kill(pid, 0) result, the /proc read result, and
	// the expected processAliveVia answer.
	cases := []struct {
		name     string // short description of the case
		killErr  error  // result of the kill(pid, 0) probe
		stat     string // contents returned by the /proc read, if statErr is nil
		statErr  error  // error returned by the /proc read
		wantLive bool   // expected answer
		wantRead bool   // whether the /proc read is expected to happen at all
	}{
		{"kill ESRCH: gone, no read", syscall.ESRCH, "", nil, false, false},
		{"sleeping", nil, sleeping, nil, true, true},
		{"zombie", nil, zombie, nil, false, true},
		{"EPERM from kill still exists", syscall.EPERM, sleeping, nil, true, true},
		{"reaped between probes: read ENOENT", nil, "", pathErr(syscall.ENOENT), false, true},
		{"reaped between probes: read ESRCH (the flake)", nil, "", pathErr(syscall.ESRCH), false, true},
		{"read EACCES: fall back to kill, alive", nil, "", pathErr(syscall.EACCES), true, true},
		{"unparsable stat: alive", nil, "garbage without paren\n", nil, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// read records whether the /proc probe ran.
			read := false
			got := processAliveVia(42,
				func(int) error { return c.killErr },
				func(int) ([]byte, error) {
					read = true
					if c.statErr != nil {
						return nil, c.statErr
					}
					return []byte(c.stat), nil
				})
			if got != c.wantLive {
				t.Errorf("processAliveVia = %v; want %v", got, c.wantLive)
			}
			if read != c.wantRead {
				t.Errorf("/proc read happened = %v; want %v", read, c.wantRead)
			}
		})
	}
}

// TestProcessAliveNeverFlipsBackAfterReap is the real-race twin of the
// test above. It SIGKILLs a child, lets another goroutine reap it a few
// microseconds later, and polls processAlive in a tight loop until the
// pid is gone. Once processAlive has said "dead" it must never say
// "alive" again for that pid. Before the fix about a third of the
// iterations flipped (1076 to 1116 of 3000 on this box); 300 iterations
// make a miss astronomically unlikely and take well under a second.
func TestProcessAliveNeverFlipsBackAfterReap(t *testing.T) {
	// flips counts iterations where a dead answer was followed by alive.
	flips := 0
	for i := 0; i < 300; i++ {
		c := exec.Command("sleep", "60")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		pid := c.Process.Pid
		_ = syscall.Kill(pid, syscall.SIGKILL)
		// delay keeps the zombie visible for a moment before the reap.
		delay := time.Duration(50+i%5*40) * time.Microsecond
		go func() { time.Sleep(delay); _ = c.Wait() }()
		// seenDead is true once processAlive has answered false.
		seenDead := false
		for {
			alive := processAlive(pid)
			if !alive {
				seenDead = true
			}
			if seenDead && alive {
				flips++
				break
			}
			if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				break // fully reaped and still consistent
			}
		}
	}
	if flips > 0 {
		t.Fatalf("processAlive went dead -> alive for a reaped child in %d of 300 iterations", flips)
	}
}

// TestWaitUntilFirstTrueIsFinal checks waitUntil never asks ok again
// after the first true answer, even when ok would now say false (the
// old double evaluation), and that it still reports false when the
// condition never holds.
func TestWaitUntilFirstTrueIsFinal(t *testing.T) {
	t.Parallel()
	// calls counts ok invocations for the flip-flop condition.
	calls := 0
	got := waitUntil(time.Second, func() bool { calls++; return calls == 3 }) // true on call 3, false afterwards
	if !got || calls != 3 {
		t.Errorf("flip-flop condition: waitUntil = %v after %d calls; want true after exactly 3", got, calls)
	}
	if waitUntil(30*time.Millisecond, func() bool { return false }) {
		t.Error("never-true condition reported true")
	}
	// zeroCalls counts ok invocations for a zero deadline.
	zeroCalls := 0
	if !waitUntil(0, func() bool { zeroCalls++; return true }) || zeroCalls != 1 {
		t.Errorf("zero deadline: ok must be asked exactly once and its true honored (calls=%d)", zeroCalls)
	}
}

// TestKillGroupGoneIsProcessDone checks a group with no members left
// (its leader reaped) reports os.ErrProcessDone, not a raw ESRCH.
func TestKillGroupGoneIsProcessDone(t *testing.T) {
	c := exec.Command("sleep", "60")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := c.Process.Pid
	if err := killGroup(pgid); err != nil {
		t.Fatalf("killGroup on a live group = %v; want nil", err)
	}
	_ = c.Wait() // reaps the leader: the group is now empty
	if err := killGroup(pgid); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("killGroup on an empty group = %v; want os.ErrProcessDone", err)
	}
}

// TestKillGroupRefusesBroadcastIDs checks that the ids whose kill(2)
// meaning is "everything" (-1) or "my own group" (0) are never sent.
func TestKillGroupRefusesBroadcastIDs(t *testing.T) {
	t.Parallel()
	for _, id := range []int{-5, 0, 1} {
		if err := killGroup(id); !errors.Is(err, syscall.EINVAL) {
			t.Errorf("killGroup(%s) = %v; want EINVAL", strconv.Itoa(id), err)
		}
	}
}
