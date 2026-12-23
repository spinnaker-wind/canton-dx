// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package exitcode

import (
	"bytes"
	"slices"
	"strconv"
	"testing"
)

func TestResolve(t *testing.T) {
	cases := []struct {
		in   []Code
		want Code
	}{
		{nil, OK},
		{[]Code{}, OK},
		{[]Code{Inconclusive}, Inconclusive},
		{[]Code{AssertionFailed, Inconclusive}, AssertionFailed},
		{[]Code{LedgerRejected, Inconclusive}, LedgerRejected},
		{[]Code{AssertionFailed, LedgerRejected}, AssertionFailed},
		{[]Code{PolicyDenied, AssertionFailed}, PolicyDenied},
		{[]Code{InvalidInput, PolicyDenied}, InvalidInput},
		{[]Code{Environment, InvalidInput}, Environment},
		{[]Code{Internal, Environment}, Internal},
		{[]Code{OK, AssertionFailed, Environment, LedgerRejected, InvalidInput, PolicyDenied, Inconclusive, Internal}, Internal},
		{[]Code{7}, Internal},
		{[]Code{Code(-1)}, Internal},
		{[]Code{99}, Internal},
		{[]Code{Inconclusive, 7}, Internal},
		{[]Code{OK}, OK},
	}
	for _, tc := range cases {
		got := Resolve(tc.in...)
		if got != tc.want {
			t.Errorf("Resolve(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestResolveOrderIndependent(t *testing.T) {
	sets := [][]Code{
		{OK, AssertionFailed, Environment, LedgerRejected, InvalidInput, PolicyDenied, Inconclusive, Internal},
		{AssertionFailed, LedgerRejected, Inconclusive},
		{Environment, InvalidInput, PolicyDenied},
		{OK, Inconclusive},
		{7, AssertionFailed},
	}
	for _, set := range sets {
		want := Resolve(set...)
		n := 0
		permute(slices.Clone(set), func(p []Code) {
			n++
			if got := Resolve(p...); got != want {
				t.Errorf("Resolve(%v) = %d, want %d (canonical %v)", p, got, want, set)
			}
		})
		if n == 0 {
			t.Fatalf("no permutations visited for %v", set)
		}
	}
}

func TestFromOutcomes(t *testing.T) {
	cases := []struct {
		in   []Outcome
		want Code
	}{
		// An empty or nil list evaluated nothing: inconclusive, not OK
		// (issue #139). TestFromOutcomesEmpty holds the full twin set.
		{nil, Inconclusive},
		{[]Outcome{}, Inconclusive},
		{[]Outcome{OutcomePass}, OK},
		{[]Outcome{OutcomePass, OutcomePass}, OK},
		{[]Outcome{OutcomePass, OutcomeInconclusive}, Inconclusive},
		{[]Outcome{OutcomeFail, OutcomeInconclusive}, AssertionFailed},
		{[]Outcome{OutcomeInconclusive}, Inconclusive},
		{[]Outcome{OutcomeFail}, AssertionFailed},
		{[]Outcome{OutcomeInconclusive, OutcomePass, OutcomeFail}, AssertionFailed},
		{[]Outcome{OutcomePass, OutcomeFail}, AssertionFailed},
		{[]Outcome{"unknown"}, Internal},
		{[]Outcome{OutcomePass, "bogus"}, Internal},
	}
	for _, tc := range cases {
		got := FromOutcomes(tc.in)
		if got != tc.want {
			t.Errorf("FromOutcomes(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestWriteTableListsAllCodes(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteTable(&buf); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !bytes.HasPrefix(buf.Bytes(), []byte("exit codes:\n")) {
		t.Errorf("WriteTable missing header %q; got:\n%s", "exit codes:", got)
	}
	for _, e := range Table {
		code := strconv.Itoa(int(e.Code))
		if !bytes.Contains(buf.Bytes(), []byte(code)) {
			t.Errorf("table missing code %s", code)
		}
		if !bytes.Contains(buf.Bytes(), []byte(e.Text)) {
			t.Errorf("table missing text %q", e.Text)
		}
	}
	if !bytes.Contains(buf.Bytes(), []byte(Precedence)) {
		t.Errorf("table missing precedence %q; got:\n%s", Precedence, got)
	}
}

// permute calls fn with every permutation of s (Heap's algorithm). s is
// mutated and restored; fn must not retain the slice.
func permute(s []Code, fn func([]Code)) {
	var rec func(int)
	rec = func(n int) {
		if n == 1 {
			fn(s)
			return
		}
		for i := 0; i < n; i++ {
			rec(n - 1)
			if n%2 == 1 {
				s[0], s[n-1] = s[n-1], s[0]
			} else {
				s[i], s[n-1] = s[n-1], s[i]
			}
		}
	}
	if len(s) == 0 {
		fn(s)
		return
	}
	rec(len(s))
}
