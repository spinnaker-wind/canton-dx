// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package claims

// Scope is the exact claims-scope wording that the cdx specification
// fixes. Callers must print this string as-is in the CLI footer
// and in every report. Do not edit the text here to "improve"
// clarity: a change is a spec change, not a comment fix. The
// sentence about a passing run not being an audit is part of the
// required text, not a package-doc remark.
const Scope = "Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit."
