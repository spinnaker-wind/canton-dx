// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package exitcode

import "testing"

// TestFromOutcomesEmpty is the oracle table X1 to X12 of
// docs/design/m2-139-empty-outcomes-required-meta.md. It pins issue
// #139: a list with no outcome checked nothing, so it is inconclusive
// (6) and never OK (0), while every non-empty case keeps its code.
//
// Failing twins: X1 and X2 fail if the empty-set guard is removed (the
// loop would fall through to OK). X3 and X4 fail if the guard is widened
// to "any list" (a non-empty all-pass list must still be 0). X7 to X9
// fail if the guard is moved before the loop (a fail or an unknown value
// must still win). X10 fails if Resolve was changed. X11 and X12 pin how
// the new 6 combines with the precedence line.
//
// t is the Go test handle.
func TestFromOutcomesEmpty(t *testing.T) {
	// cases is the oracle table, one row per X number. in is the outcome
	// list under test; want is the code the design note expects.
	cases := []struct {
		// name is the oracle row id and a short phrase.
		name string
		// in is the outcome list handed to FromOutcomes (nil is a real case).
		in []Outcome
		// want is the code the oracle table expects.
		want Code
	}{
		{"X1 nil", nil, Inconclusive},
		{"X2 empty slice", []Outcome{}, Inconclusive},
		{"X3 one pass", []Outcome{OutcomePass}, OK},
		{"X4 two passes", []Outcome{OutcomePass, OutcomePass}, OK},
		{"X5 one fail", []Outcome{OutcomeFail}, AssertionFailed},
		{"X6 one inconclusive", []Outcome{OutcomeInconclusive}, Inconclusive},
		{"X7 pass and inconclusive", []Outcome{OutcomePass, OutcomeInconclusive}, Inconclusive},
		{"X8 inconclusive and fail", []Outcome{OutcomeInconclusive, OutcomeFail}, AssertionFailed},
		{"X9a unknown value", []Outcome{"unknown"}, Internal},
		{"X9b pass and empty string", []Outcome{OutcomePass, ""}, Internal},
	}
	for _, tc := range cases {
		if got := FromOutcomes(tc.in); got != tc.want {
			t.Errorf("%s: FromOutcomes(%v) = %d, want %d", tc.name, tc.in, got, tc.want)
		}
	}
	// X10: Resolve of no codes is still OK. It is a different function
	// with a different empty meaning (no code supplied).
	if got := Resolve(); got != OK {
		t.Errorf("X10: Resolve() = %d, want %d (must not change, issue #139)", got, OK)
	}
	// X11: the empty-evaluation code survives Resolve as 6.
	if got := Resolve(FromOutcomes(nil)); got != Inconclusive {
		t.Errorf("X11: Resolve(FromOutcomes(nil)) = %d, want %d", got, Inconclusive)
	}
	// X12: precedence is unchanged; an environment failure still beats it.
	if got := Resolve(Environment, FromOutcomes(nil)); got != Environment {
		t.Errorf("X12: Resolve(Environment, FromOutcomes(nil)) = %d, want %d", got, Environment)
	}
}
