// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package safeio

import (
	"os"
	"syscall"
)

// linkCount returns the number of hard links to the file that info
// describes, read from the Nlink field of the [syscall.Stat_t] that the
// operating system filled in for the descriptor. known is true on every
// Unix platform: if info.Sys() is somehow not a *syscall.Stat_t, known is
// false and the caller treats the count as unchecked, never as "1".
//
// info is the result of [os.File.Stat] on the already-opened descriptor,
// not of a path lookup, so the count belongs to the inode that is about to
// be read (no path swap can change which file it describes).
//
// The conversion to uint64 is explicit because the field type differs by
// platform (uint64 on Linux amd64, uint32 on Linux arm64, uint16 on
// Darwin).
func linkCount(info os.FileInfo) (n uint64, known bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, false
	}
	return uint64(st.Nlink), true //nolint:unconvert // the field type differs by platform
}
