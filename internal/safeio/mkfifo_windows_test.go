// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package safeio

import "errors"

func mkfifo(string) error { return errors.New("no FIFOs on this platform") }
