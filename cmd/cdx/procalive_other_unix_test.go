// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix && !linux

package main

import "syscall"

// processAlive reports whether pid still exists. Only Linux has
// /proc/<pid>/stat and the zombie-reaping issue of bare containers, so on
// other Unix systems this is the plain existence probe syscall.Kill(pid, 0).
func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
