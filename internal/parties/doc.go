// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package parties builds run-unique party hints and maps scenario
// names (Alice) to ledger party ids in memory.
//
// # Role in the architecture
//
// A canton-dx scenario talks about parties by short names. The
// ledger, however, requires a unique hint per allocation so two
// suites can share one sandbox without colliding. This package is
// the name layer between the runner and the JSON API v2 client
// (internal/ledger):
//
//   - Run is a per-suite 16-byte identifier, exposed as 32 hex
//     characters. Hint(name) is name + "-" + id, length-capped
//     so it stays under a conservative LedgerString bound.
//   - Map records name → party id after a successful allocate.
//     The runner later resolves $Alice from this map.
//   - Allocate reserves the name, calls Allocator.AllocateParty
//     (implemented by *ledger.Client and by the runner's Fake),
//     and binds the returned id. A defer'd release drops the
//     reservation on failure or panic and is a no-op after a
//     successful bind.
//
// The public Put is for tests and for callers that already have a
// party id; it rejects a name that is reserved, so it cannot finish
// an in-flight Allocate (L-27).
//
// # What this package does not do
//
// It does not speak HTTP, parse selectors, or walk a scenario. It
// does not persist the map: ids live only for the process. JWT
// minting and per-party ActAs/CanReadAs users are M1-f.
//
// Hints and names are ASCII-only by design, stricter than Canton's
// PartyIdString, to avoid lookalikes. Errors mention names, never
// party ids. A typed-nil Allocator is rejected without panicking
// (I-AM), using reflect.Pointer so govet's inline analyzer stays
// clean.
package parties
