// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package confine

// The Linux parts of the confinement that need only the standard library
// (design note 14.6 and 14.8): the check of inherited descriptors that runs
// before the filter is installed, and the read-back that proves after the
// install that EVERY thread of the process carries the filter. They live
// apart from the filter tables so that a failing twin of the read-back can be
// built without the filter, and so that they compile on every Linux
// architecture.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// procFd, procFdinfo and procTask are the /proc directories this file reads.
// They are variables only so that tests can point them at a fake tree; the
// production code never changes them.
var (
	procFd     = "/proc/self/fd"
	procFdinfo = "/proc/self/fdinfo"
	procTask   = "/proc/self/task"
)

// checkDescriptors refuses a start that inherited a descriptor above 2 through
// which the filtered process could still write or talk to a peer (design note
// 14.6, leftover R3-7). The filter forbids creating a writable descriptor, but
// a descriptor that already exists stays usable: "write" is allowed. So at
// start, before the filter is installed, every descriptor above 2 is looked
// at:
//
//   - a socket ("socket:[inode]") is refused: the filter forbids every socket
//     system call, and a socket inherited from the client would be a channel
//     around that rule;
//   - the Go runtime's own descriptors (the epoll descriptor and the eventfd
//     it uses to wake the poller) are accepted, identified by their link target
//     "anon_inode:[eventpoll]" and "anon_inode:[eventfd]". Any other anonymous
//     inode (io_uring, signalfd, timerfd, ...) is refused;
//   - every other descriptor is accepted only if it was opened read-only: the
//     access mode in the "flags:" line of /proc/self/fdinfo/N (octal; the low
//     two bits are 0 for O_RDONLY). A read-only descriptor such as the
//     workspace directory the server pinned cannot be used to write.
//
// Descriptors 0, 1 and 2 are the client's pipes and are always accepted.
// The error text names the descriptor number for tests; the process prints
// only the fixed line V7.
func checkDescriptors() error { return checkDescriptorsIn(procFd, procFdinfo) }

// checkDescriptorsIn is [checkDescriptors] with the two /proc directories
// given, for tests.
func checkDescriptorsIn(fdDir, infoDir string) error {
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return fmt.Errorf("list descriptors: %w", err)
	}
	for _, e := range entries {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			return fmt.Errorf("descriptor name %q is not a number", e.Name())
		}
		if n <= 2 {
			continue
		}
		target, err := os.Readlink(fdDir + "/" + e.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue // closed since the listing (the listing's own descriptor)
		}
		if err != nil {
			return fmt.Errorf("descriptor %d: %w", n, err)
		}
		if strings.HasPrefix(target, "socket:") {
			return fmt.Errorf("descriptor %d is a socket", n)
		}
		if strings.HasPrefix(target, "anon_inode:") {
			if target == "anon_inode:[eventpoll]" || target == "anon_inode:[eventfd]" {
				continue
			}
			return fmt.Errorf("descriptor %d is an unexpected anonymous inode", n)
		}
		info, err := os.ReadFile(infoDir + "/" + e.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("descriptor %d: %w", n, err)
		}
		flags, ok := fdinfoFlags(string(info))
		if !ok {
			return fmt.Errorf("descriptor %d: no flags line", n)
		}
		if flags&3 != 0 {
			return fmt.Errorf("descriptor %d is open for writing", n)
		}
	}
	return nil
}

// fdinfoFlags returns the octal number of the "flags:" line of a
// /proc/<pid>/fdinfo/<fd> file.
func fdinfoFlags(info string) (int64, bool) {
	for _, line := range strings.Split(info, "\n") {
		if v, ok := strings.CutPrefix(line, "flags:"); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 8, 64)
			return n, err == nil
		}
	}
	return 0, false
}

// VerifyAllThreads proves that every thread of this process carries a seccomp
// filter and the no-new-privileges bit: for each task in /proc/self/task it
// reads the status file and requires "Seccomp: 2" (filter mode) and
// "NoNewPrivs: 1". A task that has ended between the listing and the read is
// skipped; a process with no readable task, an unreadable /proc or any task
// without the filter is an error. This is the substitute for "install before
// any goroutine exists", which Go cannot offer (design note 14.8): the filter
// is installed with TSYNC and this read-back checks the result.
//
// It is exported so that the failing-twin helper of the tests (a filter
// installed on one thread only) can run the same check as production.
func VerifyAllThreads() error { return verifyTasks(procTask) }

// verifyTasks is [VerifyAllThreads] over a task directory given by the caller.
func verifyTasks(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("list threads: %w", err)
	}
	seen := 0
	for _, e := range entries {
		b, err := os.ReadFile(dir + "/" + e.Name() + "/status")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("thread %s: %w", e.Name(), err)
		}
		if err := statusConfined(string(b)); err != nil {
			return fmt.Errorf("thread %s: %w", e.Name(), err)
		}
		seen++
	}
	if seen == 0 {
		return errors.New("no thread could be read")
	}
	return nil
}

// statusConfined checks the text of a /proc/<pid>/task/<tid>/status file: the
// lines "Seccomp:" must be 2 and "NoNewPrivs:" must be 1, and both must be
// present.
func statusConfined(status string) error {
	var seccomp, nonew string
	for _, line := range strings.Split(status, "\n") {
		if v, ok := strings.CutPrefix(line, "Seccomp:"); ok {
			seccomp = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "NoNewPrivs:"); ok {
			nonew = strings.TrimSpace(v)
		}
	}
	if seccomp != "2" {
		return fmt.Errorf("status field Seccomp is %q, want 2", seccomp)
	}
	if nonew != "1" {
		return fmt.Errorf("NoNewPrivs is %q, want 1", nonew)
	}
	return nil
}
