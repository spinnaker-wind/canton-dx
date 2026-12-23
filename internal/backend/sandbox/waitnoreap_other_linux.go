// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && !(amd64 || arm64 || loong64 || ppc64 || ppc64le || riscv64 || s390x)

package sandbox

import (
	"errors"
	"os"
	"strconv"
	"time"
)

// exitStatusKnown: the fallback cannot read the status without reaping.
const exitStatusKnown = false

// waitNoReap skips waitid(WNOWAIT): this arch's siginfo_t layout is
// not the verified 64-bit one. It polls /proc/<pid>
// until the process has fully exited, without reaping, and reports the
// status as unknown. pinned is true only when /proc shows our own
// unreaped child (ppid == os.Getpid(), starttime == start) as a zombie
// with no thread left: nothing else can reap it, so it pins the pgid
// and teardown can still SIGKILL leftover members. A Z
// leader whose other threads still run is not treated as exited, so
// teardown never calls cmd.Wait on a live process. A vanished pid or
// a zombie we cannot prove is ours gives pinned=false (never
// group-signal when leader status is unknown).
func waitNoReap(pid int, start uint64) (desc string, pinned bool) {
	path := "/proc/" + strconv.Itoa(pid)
	for {
		// Re-check the task list once after 20 ms before pinning.
		if exited, pinned := confirmExitedZombie(pid, start); exited {
			return "exited (status unknown)", pinned
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return "exited (status unknown)", false
		}
		time.Sleep(20 * time.Millisecond)
	}
}
