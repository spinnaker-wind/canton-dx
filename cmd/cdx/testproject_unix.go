// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import (
	"os"
	"syscall"
)

// checkOwner refuses path unless the current user owns it and neither
// its group nor others may write to it. This covers a shared directory
// such as /tmp whether or not the sticky bit is set. It follows a
// symbolic link and judges its target. Parent directories are not
// checked, and nothing stops a swap after the check. The result is nil,
// errNotOwner, errOthersWrite, or the stat failure.
func checkOwner(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	// st holds the owner; ok is false only on an unexpected platform.
	st, ok := fi.Sys().(*syscall.Stat_t)
	switch {
	case !ok || int(st.Uid) != os.Getuid():
		return errNotOwner
	case fi.Mode().Perm()&0o022 != 0:
		return errOthersWrite
	}
	return nil
}
