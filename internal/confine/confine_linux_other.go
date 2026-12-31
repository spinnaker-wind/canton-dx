// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && !amd64

package confine

// Apply on Linux with an architecture other than amd64: refuses. The filter
// of this package is written for the amd64 system-call table and has never
// run anywhere else. CI on linux/arm64 does not install or test an arm64
// seccomp filter, so a hard-start filter for it would be a promise nothing
// tests (design note 14.1). The caller prints line V8 and exits 2. The package still builds for
// these architectures (the guard matrix vets it); only the filter is absent.
func Apply() Outcome { return Unsupported }

// ApplyErr is [Apply] with no reason: this outcome is decided by the
// platform, not by a failure.
func ApplyErr() (Outcome, error) { return Unsupported, nil }
