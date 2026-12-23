// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

import "os/exec"

// configureProbe does nothing here: without Unix process groups only
// dpm itself is killed at the deadline, and WaitDelay bounds the wait
// for its output pipes.
func configureProbe(*exec.Cmd) {}
