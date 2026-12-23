// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package exitcode

import (
	"fmt"
	"io"
)

// Code is a cdx process exit code. Only the values in
// Table are defined; Resolve maps any other Code to Internal so a
// typo cannot silently become OK.
type Code int

// Process exit codes. Keep the numeric values stable: scripts
// and CI match on the number, not the Go identifier. See the
// package comment for the meaning of each code.
const (
	OK              Code = 0
	AssertionFailed Code = 1
	Environment     Code = 2
	LedgerRejected  Code = 3
	InvalidInput    Code = 4
	PolicyDenied    Code = 5
	Inconclusive    Code = 6
	Internal        Code = 10
)

// Outcome is an assertion or case result. The allowed
// values are the Outcome* constants. FromOutcomes is the only
// supported way to turn a list of outcomes into a Code.
type Outcome string

// Allowed outcome values. These are the only strings FromOutcomes
// treats as known; any other value is Internal (fail closed).
const (
	OutcomePass         Outcome = "pass"
	OutcomeFail         Outcome = "fail"
	OutcomeInconclusive Outcome = "inconclusive"
)

// Entry is one row of the exit-code table as printed by
// WriteTable and by `cdx help`. Text is the short human label, not
// a full diagnosis.
type Entry struct {
	// Code is the numeric process exit code for this row.
	Code Code
	// Text is the stable, one-line label shown next to Code.
	Text string
}

// Table is the exit-code table, in numeric order. It is the
// source of the help text; do not print ad-hoc synonyms.
var Table = []Entry{
	{OK, "ok"},
	{AssertionFailed, "assertion failed"},
	{Environment, "environment/prerequisite"},
	{LedgerRejected, "ledger rejected when success was expected"},
	{InvalidInput, "invalid input"},
	{PolicyDenied, "policy denied"},
	{Inconclusive, "inconclusive"},
	{Internal, "internal error"},
}

// Precedence is the published order, printed verbatim by WriteTable: when
// several codes apply, the highest in this list wins. The string
// must stay in sync with rank.
const Precedence = "10 > 2 > 4 > 5 > 1 > 3 > 6 > 0"

// rank is the precedence used by Resolve. A higher value wins.
// The mapping is 10 > 2 > 4 > 5 > 1 > 3 > 6 > 0, encoded as 8..1
// so a simple integer compare is enough. OK is 1, not 0, so an
// uninitialized bestRank of 0 cannot accidentally beat it.
var rank = map[Code]int{
	Internal:        8,
	Environment:     7,
	InvalidInput:    6,
	PolicyDenied:    5,
	AssertionFailed: 4,
	LedgerRejected:  3,
	Inconclusive:    2,
	OK:              1,
}

// Resolve returns the highest-precedence code in codes per the
// order (see rank). An empty list returns OK. Any code that is not
// a key in rank returns Internal immediately, even if a later
// argument would have been a defined, higher-precedence code: the
// function fails closed on a typo rather than skipping it.
func Resolve(codes ...Code) Code {
	if len(codes) == 0 {
		return OK
	}
	best := OK
	bestRank := rank[OK]
	for _, c := range codes {
		r, ok := rank[c]
		if !ok {
			return Internal
		}
		if r > bestRank {
			best, bestRank = c, r
		}
	}
	return best
}

// FromOutcomes aggregates assertion outcomes:
// any fail yields AssertionFailed; otherwise any inconclusive yields
// Inconclusive; otherwise OK, but only when at least one outcome is
// present and every outcome is a pass. A nil or empty list yields
// Inconclusive, not OK: an evaluation that checked nothing proved
// nothing, and SPEC section 5 rule 5 says inconclusive fails CI (issue
// #139). There is no option that downgrades inconclusive and no
// allow-empty flag. An unrecognized outcome yields Internal (fail
// closed).
//
// This is not the empty rule of Resolve. Resolve of no codes is OK
// because no code was supplied; here no assertion was evaluated.
func FromOutcomes(outcomes []Outcome) Code {
	var hasFail, hasInconclusive bool
	for _, o := range outcomes {
		switch o {
		case OutcomePass:
		case OutcomeFail:
			hasFail = true
		case OutcomeInconclusive:
			hasInconclusive = true
		default:
			return Internal
		}
	}
	if hasFail {
		return AssertionFailed
	}
	if hasInconclusive {
		return Inconclusive
	}
	// An empty list reaches here with no fail and no inconclusive. It
	// must not fall through to OK. The check is after the loop on
	// purpose: the loop already returned Internal for an unknown value
	// and AssertionFailed for a fail, so neither can be hidden by it.
	if len(outcomes) == 0 {
		return Inconclusive
	}
	return OK
}

// WriteTable writes the exit-code table and the precedence line
// to w, as used by `cdx help` and by run when it prints usage after
// an error. The format is part of the CLI contract: a leading
// heading, one indented "code text" line per Table row, a blank
// line, then "precedence (highest wins): " and Precedence.
func WriteTable(w io.Writer) error {
	if _, err := fmt.Fprintln(w, "exit codes:"); err != nil {
		return err
	}
	for _, e := range Table {
		if _, err := fmt.Fprintf(w, "  %-3d %s\n", e.Code, e.Text); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "\nprecedence (highest wins): %s\n", Precedence)
	return err
}
