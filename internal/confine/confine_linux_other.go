// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && !amd64 && !arm64

package confine

// Apply on Linux with an architecture other than amd64 or arm64: refuses.
// Seccomp-BPF filters are verified only for linux/amd64 and linux/arm64; an
// untested filter must not be a hard-start filter (design note 14.1). The
// caller prints line V8 and exits 2. The package still builds for these
// architectures (the guard matrix vets it); only the filter is absent.
func Apply() Outcome { return Unsupported }

// ApplyErr is [Apply] with no reason: this outcome is decided by the
// platform, not by a failure.
func ApplyErr() (Outcome, error) { return Unsupported, nil }
