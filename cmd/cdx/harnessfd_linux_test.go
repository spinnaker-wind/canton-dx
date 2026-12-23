// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"os"
	"strconv"
	"sync"
	"syscall"
)

// The test harness is not the client. The test binary inherits whatever the
// harness above it left open, and the GitHub Actions runner is known to leak
// descriptors into step processes (pipes and sockets of its own runtime,
// actions/runner-images issue 3729). Every child of "go test" inherits them
// too. "cdx mcp" refuses to start when a descriptor above 2 is a socket or is
// open for writing (design note 14.6, leftover R3-7), which is correct for a
// real client and made every process-level test of "cdx mcp" fail on the
// runner with "confinement failed; refusing to start".
//
// markInheritedCloexec marks every descriptor above 2 of THIS test process
// close-on-exec, once, before a child is started. The child then gets only
// 0, 1, 2 and what exec.Cmd gives it explicitly, as a client would start it.
// Nothing is closed, and the production rule is unchanged.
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
