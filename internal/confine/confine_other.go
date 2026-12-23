// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package confine

import "runtime/debug"

// Apply on an operating system without seccomp (darwin, windows, ...): it can
// only set the soft memory limit; it reports [Unavailable], and the caller
// prints line V9 and continues. There is no kernel confinement here, by the
// owner's decision (design note 14.1): on these platforms the no-spawn and
// no-write properties rest on the code guards and tests alone.
func Apply() Outcome {
	debug.SetMemoryLimit(SoftMemoryLimit)
	return Unavailable
}

// ApplyErr is [Apply] with no reason: this outcome is decided by the
// platform, not by a failure.
func ApplyErr() (Outcome, error) { return Apply(), nil }
