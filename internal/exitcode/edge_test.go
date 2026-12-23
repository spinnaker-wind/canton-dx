// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package exitcode

import (
	"fmt"
	"slices"
	"testing"
)

// TestResolveAllPairs checks all 64 ordered pairs of the eight exit
// codes (10 > 2 > 4 > 5 > 1 > 3 > 6 > 0) via "Table-driven test" and
// "Precedence table" patterns so no rank error hides a worse Continuous
// Integration (CI) failure.
//
// t is the Go test handle used to report any pair diverging from the documented precedence order.
func TestResolveAllPairs(t *testing.T) {
	// order lists the eight Code constants from highest (10) to lowest (0) per the documented precedence order.
	order := []Code{Internal, Environment, InvalidInput, PolicyDenied, AssertionFailed, LedgerRejected, Inconclusive, OK}
	// pairCase holds one ordered pair row in the 8x8 precedence table.
	type pairCase struct {
		// name is the sentence-style label shown on failure (e.g. "2 vs 1 -> 2").
		name string
		// pair holds [first, second] Code arguments passed to Resolve.
		pair [2]Code
		// want is the higher-ranked Code of pair[0] and pair[1] per the documented precedence order.
		want Code
	}
	// cases accumulates all 64 ordered pairs from order (invariant: len 64).
	cases := make([]pairCase, 0, len(order)*len(order))
	// i is rank index (0..7) of first code a; smaller index means higher rank.
	for i, a := range order {
		// j is rank index (0..7) of second code b in order (0..7).
		for j, b := range order {
			// want holds the winning Code (smaller rank index in order).
			want := a
			if j < i {
				want = b
			}
			cases = append(cases, pairCase{name: fmt.Sprintf("codes %d and %d resolve to %d", a, b, want), pair: [2]Code{a, b}, want: want})
		}
	}
	// Index unused because each row carries a sentence name; tc is the row.
	for _, tc := range cases {
		// got is the Code returned by Resolve for tc.pair; must equal tc.want.
		if got := Resolve(tc.pair[0], tc.pair[1]); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestResolveUnknownCodes checks unknown negative and positive codes map
// to [Internal] (10), alone or paired with defined codes ("Table-driven
// test" and "Fail closed" patterns).
//
// t is the Go test handle used to report any input not yielding Internal.
func TestResolveUnknownCodes(t *testing.T) {
	// cases lists undefined negative/positive codes and mixed slices (want always Internal).
	cases := []struct {
		// name describes the unknown-code scenario under test.
		name string
		// in holds the Code slice passed to Resolve (contains >=1 unknown).
		in []Code
		// want is the expected exit code, always Internal (10).
		want Code
	}{
		{name: "negative -1 maps to Internal", in: []Code{-1}, want: Internal},
		{name: "negative -99 maps to Internal", in: []Code{-99}, want: Internal},
		{name: "gap code 7 maps to Internal", in: []Code{7}, want: Internal},
		{name: "above-max 11 maps to Internal", in: []Code{11}, want: Internal},
		{name: "negative -1 after Environment fails closed", in: []Code{Environment, -1}, want: Internal},
		{name: "negative -1 before Environment fails closed", in: []Code{-1, Environment}, want: Internal},
		{name: "positive 8 before InvalidInput fails closed", in: []Code{8, InvalidInput}, want: Internal},
	}
	// Index unused because each row carries a sentence name; tc is the row.
	for _, tc := range cases {
		// got is the Code returned by Resolve(tc.in...); must equal Internal (10).
		if got := Resolve(tc.in...); got != tc.want {
			t.Errorf("%s: Resolve(%v) = %d, want %d", tc.name, tc.in, got, tc.want)
		}
	}
}

// TestFromOutcomesOrderIndependent checks [FromOutcomes] returns one
// invariant code across all permutations without mutating the slice
// ("Table-driven test" and "Scan then decide" patterns; any fail yields 1,
// else any inconclusive yields 6, else 0 for a non-empty all-pass list;
// an empty list is 6, issue #139).
//
// t is the Go test handle used to report permutation or mutation errors.
func TestFromOutcomesOrderIndependent(t *testing.T) {
	// sets holds canonical outcome multisets covering 0, 6, 1, and 10.
	sets := []struct {
		// name describes the outcome multiset under permutation.
		name string
		// in is the Outcome slice to permute (valid constants or bogus text).
		in []Outcome
		// want is the invariant Code expected for every permutation of in.
		want Code
	}{
		{name: "empty yields Inconclusive", in: []Outcome{}, want: Inconclusive},
		{name: "passes yield OK", in: []Outcome{OutcomePass, OutcomePass}, want: OK},
		{name: "pass inconclusive yield Inconclusive", in: []Outcome{OutcomePass, OutcomeInconclusive}, want: Inconclusive},
		{name: "pass fail inconclusive yield AssertionFailed", in: []Outcome{OutcomePass, OutcomeFail, OutcomeInconclusive}, want: AssertionFailed},
		{name: "unknown overrides fail", in: []Outcome{OutcomePass, OutcomeFail, "unknown"}, want: Internal},
		{name: "empty string fails closed", in: []Outcome{OutcomePass, OutcomeInconclusive, ""}, want: Internal},
	}
	// Index unused because each row carries a sentence name; tc is the row.
	for _, tc := range sets {
		// work is a cloned mutable slice so tc.in stays untouched across rows.
		work := slices.Clone(tc.in)
		// n counts visited permutations (invariant: >= 1 after traversal).
		n := 0
		// p is the current permutation slice yielded by permuteOutcomes (not retained).
		permuteOutcomes(work, func(p []Outcome) {
			n++
			// before snapshots p so we verify FromOutcomes leaves the slice unchanged.
			before := slices.Clone(p)
			// got is the Code computed for permutation p; must equal tc.want.
			if got := FromOutcomes(p); got != tc.want || !slices.Equal(p, before) {
				t.Errorf("%s: FromOutcomes(%v) = %d (want %d), mutated=%v", tc.name, p, got, tc.want, !slices.Equal(p, before))
			}
		})
		if n == 0 {
			t.Fatalf("%s: no permutations visited", tc.name)
		}
	}
}

// permuteOutcomes invokes fn with every permutation of s via Heap's algorithm.
//
// s is the [Outcome] slice to permute. It is mutated in place and is
// not generally restored on return; the caller must pass a clone if
// the original order needs to be kept.
//
// fn is the callback invoked once per permutation of s.
func permuteOutcomes(s []Outcome, fn func([]Outcome)) {
	if len(s) == 0 {
		fn(s)
		return
	}
	// rec is the recursive Heap's algorithm worker over prefix length n.
	var rec func(int)
	// n is the active prefix length in s (range 1..len(s)).
	rec = func(n int) {
		if n == 1 {
			fn(s)
			return
		}
		// i is the swap index within prefix [0, n-1].
		for i := 0; i < n; i++ {
			rec(n - 1)
			if n%2 == 1 {
				s[0], s[n-1] = s[n-1], s[0]
			} else {
				s[i], s[n-1] = s[n-1], s[i]
			}
		}
	}
	rec(len(s))
}
