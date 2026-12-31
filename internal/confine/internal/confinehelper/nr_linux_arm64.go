// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && arm64

package main

// Literal linux/arm64 system-call numbers used by confinehelper so the test
// helper never shares the production allowlist's constants.
const (
	nrOpenat  = 56
	nrTgkill  = 131
	nrPrctl   = 167
	nrSeccomp = 277
)
