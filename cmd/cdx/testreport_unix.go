// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import "syscall"

// reportDirWritable reports whether the process may create files in
// dir (access(2) with W_OK), without creating anything.
func reportDirWritable(dir string) error {
	return syscall.Access(dir, 2) // W_OK
}
