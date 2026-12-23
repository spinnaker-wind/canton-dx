// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package artifact implements the cdx report v1 document and its
// normalized golden view (volatile fields omitted, ids replaced by
// stable symbols).
//
// Beginners can treat a Report as the structured record of one
// scenario run: who the parties were, what each step did, and
// how each assertion turned out. The raw view keeps tool
// versions and timestamps for humans. The normalized view drops
// those volatiles, replaces party, contract, update, and offset
// ids with stable symbols, and sorts maps and slices so two
// equivalent runs compare byte-for-byte as golden files.
//
// # Role in the architecture
//
// The runner fills a Report after a scenario completes. Write
// and WriteFile emit the raw document; WriteNormalized and
// WriteNormalizedFile emit the golden view. Both file writers
// go through safeio; string and JSON content is sanitized first.
// Size caps (MaxSteps, MaxAssertions, MaxParties, MaxFieldBytes,
// MaxWriteBytes, MaxTreeNodes) are applied before encoding.
// Exceeding a cap returns safeio.ErrTooLarge (CLI exit 4).
//
// # Design and why
//
// Normalization is a pure copy: the input Report is not mutated.
// Volatile fields (tool versions, timestamps, durations,
// costEstimation) are omitted so a golden file does not churn
// when the clock or a pin changes. Symbolic ids make the same
// scenario comparable across ledgers. Encoding is deterministic
// JSON (two-space indent, no HTML escaping, trailing newline)
// so diffs stay readable. prepare fills schema, sensitivity,
// claimsScope, and nil slices with their defaults so a short
// test report still encodes as a complete document.
//
// SchemaV1 ("cdx.report.v1") is the schema identifier.
// SensitivityCrossParty marks a report that combines per-party
// projections. Report.Teardown is an optional run-level reason
// code, left out of the JSON when empty: it is set only when the
// sandbox did not stop cleanly after the run, holds one of the
// fixed TeardownCodes (never free text), is placed before Meta,
// and is kept in the normalized view. Write and Normalize reject
// any other value with ErrTeardownCode. Meta is the report header (backend, tier,
// evidenceClass, claimsScope, optional tool versions,
// timestamps, and the ledger read window). Step, Derived,
// Observed, PartyObservation, Diff, and ContractRef describe
// one executed step and its created or archived contracts.
// Assertion is one scenario assertion result. Timestamps and
// ReadInterval are UTC instants and a (before, after] ledger
// window; both are omitted or symbolized in the normalized view
// as the Normalize comment describes. The runner fills ReadInterval
// with the ledger offsets it read around the run (decimal strings,
// "$read.before" and "$read.after" once normalized); see
// docs/design/m2-70-part4-read-interval.md.
//
// # Required header
//
// Write, WriteNormalized, WriteFile and WriteNormalizedFile refuse a
// report whose Meta.Backend or Meta.EvidenceClass is empty, or whose
// Meta.Tier is not exactly "T1", "T2" or "T3", and write nothing
// (ErrBackendRequired, ErrTierRequired, ErrEvidenceClassRequired; issue
// #139). A report that does not say what produced it, at what tier and
// with what kind of evidence cannot be read as a claim. The runner fills
// "sandbox", "T2" and "observed" when its caller leaves them empty, so
// a production report passes; a test that builds a bare Report{} must
// supply a valid Meta. A report with valid Meta and empty Parties, Steps
// and Assertions still encodes. See
// docs/design/m2-139-empty-outcomes-required-meta.md.
//
// # What this package does not do
//
// It does not run a scenario, talk to a ledger, or choose an
// output path. The destination passed to WriteFile must be
// trusted and must never come from a scenario file (see
// docs/output-paths.md).
package artifact
