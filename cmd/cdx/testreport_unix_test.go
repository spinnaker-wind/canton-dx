// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import "syscall"

// mkfifo makes a named pipe, for the non-regular report path case.
func mkfifo(path string) error { return syscall.Mkfifo(path, 0o600) }
