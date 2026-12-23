// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package dryrun is the engine behind "cdx dry-run" (issue #74, M3 plan
// slice S8): it prepares ONE Daml command on the caller's throw-away
// local sandbox through the Ledger API interactive-submission "prepare"
// endpoint, decodes the prepared transaction with internal/prepared, and
// turns the answer into a sanitized report: the interpreted tree, the
// required authorizers of the root action(s), and the participant's
// cost estimation.
//
// # What it never does
//
// It never executes, submits or signs a prepared transaction. No source
// file of this package (and of cmd/cdx/dryruncmd*.go) names the execute
// endpoint or a client method that would call it;
// TestNoExecutePath greps for them and fails if one appears. The only
// ledger calls made through the Ledger seam are reads (ledger end,
// connected synchronizers) and prepare.
//
// # Ledger-end invariant
//
// Prepare reads the ledger end immediately before and immediately after
// EVERY prepare call, whatever the call returned. If the two offsets
// differ the whole dry-run fails with ErrLedgerEndMoved: a dry-run that
// moved the ledger is not a dry-run, and cdx refuses to report it as one.
//
// # Input hardening (M3 plan L-6)
//
//   - Template ids, choice names, contract ids and symbolic party names
//     are checked against the grammars in grammar.go BEFORE anything is
//     placed in JSON, so a malformed value is exit 4 before any boot.
//   - Every command sent to prepare is encoded by encoding/json from the
//     typed structs in command.go (never string concatenation). Commands
//     produced by the scenario runner are decoded strictly into those
//     structs and re-encoded, so the same grammar and shape checks apply.
//   - Argument JSON (--args) is parsed by ParseArgs: a byte cap, valid
//     UTF-8, exactly one JSON object, no duplicate keys, bounded depth.
//     An "@file.json" value is read only through safeio.ReadFile, which
//     confines the path under a root directory (no "..", no symlink
//     escape, no FIFO, size-capped).
//
// # Output
//
// Every string that came from the participant or the user is passed
// through internal/sanitize before it is printed. The report carries a
// "normalized" form (party ids replaced by symbolic names, contract ids
// by stable placeholders, volatile fields such as costEstimation, the
// ledger offsets and the hash left out) so two runs of the same command
// can be compared byte for byte (M3 plan Q-M3-4).
//
// # Package layout
//
//   - grammar.go: identifier and contract-id grammars.
//   - args.go: strict argument JSON parsing, safeio loading, $Party substitution.
//   - command.go: the typed command structs and strict re-encoding.
//   - prepare.go: the Ledger seam, Prepare with the ledger-end invariant, outcome classification.
//   - intercept.go: a runner.Ledger wrapper that commits a scenario's earlier steps and captures the target step instead of submitting it.
//   - report.go: the report, required authorizers, normalization and text rendering.
package dryrun
