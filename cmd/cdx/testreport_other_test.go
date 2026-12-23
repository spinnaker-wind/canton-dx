// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

import "errors"

// mkfifo is Unix only; the case that uses it is skipped elsewhere.
func mkfifo(string) error { return errors.ErrUnsupported }
