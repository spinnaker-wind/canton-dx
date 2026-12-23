// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package sandbox

import "syscall"

func mkfifo(path string) error { return syscall.Mkfifo(path, 0o600) }
