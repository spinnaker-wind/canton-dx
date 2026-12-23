// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package lifecycle

import "os/exec"

// configureBuildCmd leaves CommandContext's default Cancel, which
// signals only the dpm process.
func configureBuildCmd(*exec.Cmd) {}
