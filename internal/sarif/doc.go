// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package sarif renders a cdx test report (internal/artifact.Report) as
// SARIF 2.1.0 JSON for GitHub code scanning and as GitHub Actions
// workflow command annotations for inline pull-request feedback.
//
// Both renderers consume only the sanitized, bounded fields already
// exposed in the normalized JSON report and JUnit XML (assertion ids,
// outcomes, reason codes, optional locations, run metadata, and the
// scenario path). They never read raw ledger payloads, tokens, or
// credentials, and every emitted string is passed through
// internal/sanitize.String as defense in depth.
//
// Files are written through internal/safeio.WriteFile (mode 0600,
// fsync, atomic rename, no symlink traversal) with a strict byte cap
// (MaxBytes).
package sarif
