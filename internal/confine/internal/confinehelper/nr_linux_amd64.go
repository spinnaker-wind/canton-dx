// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && amd64

package main

// Literal linux/amd64 system-call numbers used by confinehelper so the test
// helper never shares the production allowlist's constants.
const (
	nrPrctl   = 157
	nrTgkill  = 234
	nrOpenat  = 257
	nrSeccomp = 317
)
