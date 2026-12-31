// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package confine

import (
	"os"
	"strconv"
	"sync"
	"syscall"
)

// The test harness is not the client. A client starts "cdx mcp" with the
// descriptors it chooses; the test binary, however, inherits whatever the
// harness above it left open. The GitHub Actions runner is known to leak
// descriptors into step processes (pipes and sockets of its own runtime,
// actions/runner-images issue 3729), and such a descriptor is inherited by
// every child of "go test". The confinement refuses to start when a
// descriptor above 2 is a socket or is open for writing (design note 14.6,
// leftover R3-7), which is correct for a real client and made every
// kernel-run test fail on the runner with "APPLY-FAILED Failed".
//
// markInheritedCloexec marks every descriptor above 2 of THIS test process
// close-on-exec, once. Children started afterwards then get only 0, 1, 2 and
// what exec.Cmd gives them explicitly, as a client would start them. Nothing
// is closed, so the test process keeps using its own descriptors, and the
// production rule is not changed: a child that is GIVEN a writable descriptor
// or a socket above 2 (ExtraFiles) is still refused, which the tests check.
var harnessOnce sync.Once

func markInheritedCloexec() {
	harnessOnce.Do(func() {
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			return
		}
		for _, e := range entries {
			n, err := strconv.Atoi(e.Name())
			if err != nil || n <= 2 {
				continue
			}
			syscall.CloseOnExec(n)
		}
	})
}
