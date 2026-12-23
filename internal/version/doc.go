// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package version reports build and toolchain-pin information for
// the cdx binary.
//
// # Role in the architecture
//
// `cdx version` is the pre-alpha CLI's main command. Operators and
// CI use it to confirm which canton-dx build they are running and
// which Daml SDK and DPM versions that build was developed against.
// The pins live here as PinnedSDK and PinnedDPM and must match
// tooling/versions.env (enforced by TestPinsMatchVersionsEnv) so a
// bump of the env file without a matching bump here fails the test
// rather than shipping a silent drift.
//
// The version string itself defaults to "0.0.0-dev" for local
// builds. Release builds override the Version variable at link
// time with -ldflags. Current copies that string, plus the two
// pins, into an Info value; Write prints it as a one-line text
// form or as indented JSON.
//
// This package does not contact a ledger, does not read the
// versions.env file at runtime (tests do that), and has no
// dependencies beyond the standard library.
package version
