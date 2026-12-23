// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package exitcode implements the canton-dx process exit-code model
// and the rule that turns assertion outcomes into one exit code.
//
// # Role in the architecture
//
// The cdx process returns one of a small, documented set of codes
// so a CI job or a script can tell a model assertion failure from
// a sandbox that would not start, a ledger rejection, bad input, a
// policy denial, or an inconclusive run. This package is the single
// definition of those codes, their help text, and the precedence
// used when more than one applies. cmd/cdx prints the table from
// WriteTable; later runner and report slices map their results
// through Resolve and FromOutcomes rather than inventing numbers.
//
// # Codes
//
//   - 0  OK: the process finished and every applicable check passed (at
//     least one check ran; see FromOutcomes for the empty case).
//   - 1  AssertionFailed: a scenario assertion did not hold.
//   - 2  Environment: a prerequisite was missing (sandbox, tool pin,
//     path). Distinguished from invalid input so operators can retry
//     after fixing the machine.
//   - 3  LedgerRejected: the ledger rejected a command that the
//     scenario expected to commit.
//   - 4  InvalidInput: a typo, a bad flag, or a malformed scenario.
//   - 5  PolicyDenied: a local policy refused the request.
//   - 6  Inconclusive: the run could not decide pass or fail, or no
//     assertion was evaluated at all.
//   - 10 Internal: a bug or an unrecognized value. Fail closed.
//
// # Precedence and outcomes
//
// When several codes apply, the highest in this order wins:
// 10 > 2 > 4 > 5 > 1 > 3 > 6 > 0. Resolve implements that order.
// An empty list is OK; a code that is not in Table is Internal.
//
// FromOutcomes is the narrower rule over assertion results:
// any "fail" yields 1, else any "inconclusive" yields 6, else 0 for a
// non-empty list in which every outcome is "pass". An empty or nil list
// yields 6: a run that evaluated no assertion checked nothing, so it
// never exits 0 (issue #139). This differs on purpose from Resolve,
// where an empty list of codes is OK because no code was supplied. There
// is no flag that downgrades an inconclusive result to a pass and no
// allow-empty flag. An unrecognized outcome string is Internal, not a
// skipped row.
//
// The package has no I/O except WriteTable, and no dependencies
// beyond the standard library.
package exitcode
