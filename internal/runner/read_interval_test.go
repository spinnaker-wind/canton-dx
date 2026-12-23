// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
)

// This file tests issue #70 part 4: the report's ledger read window
// (meta.readInterval) and the run-level "run.ledger-end" result. Each row
// of TestReadIntervalOracle is one row of the oracle table in
// docs/design/m2-70-part4-read-interval.md (O1 to O16 there); the table
// was written from SPEC section 5 rules 2 to 5 before the code.

// endRead is one scripted LedgerEnd result: an offset, or an error.
type endRead struct {
	// off is the offset returned when err is nil.
	off int64
	// err, when set, is returned instead of off.
	err error
}

// scriptedEnd is a LedgerEnder test double that returns one scripted
// result per call, in order, and counts the calls. A call past the end
// of the script returns an error naming the call number, so a row that
// reads more often than its oracle row says fails loudly.
type scriptedEnd struct {
	// script holds the results, in call order.
	script []endRead
	// calls is how many times LedgerEnd was called.
	calls int
}

// LedgerEnd returns the next scripted result.
//
// The context is unused: a row that needs a cancelled-context result
// scripts the error instead.
//
// The first result is the scripted offset; the error result is the
// scripted error, or "script exhausted" past the end of the script.
func (s *scriptedEnd) LedgerEnd(context.Context) (int64, error) {
	s.calls++
	if s.calls > len(s.script) {
		return 0, fmt.Errorf("script exhausted at ledger-end call %d", s.calls)
	}
	r := s.script[s.calls-1]
	if r.err != nil {
		return 0, r.err
	}
	return r.off, nil
}

// offs builds a script of plain offsets, for readability in the table.
//
// n are the offsets, in call order.
//
// The result is one endRead per offset, none with an error.
func offs(n ...int64) []endRead {
	out := make([]endRead, len(n))
	for i, v := range n {
		out[i] = endRead{off: v}
	}
	return out
}

// intervalCase is one row of TestReadIntervalOracle.
type intervalCase struct {
	// name is the row's oracle id and a short description.
	name string
	// steps is the scenario, acting as Alice.
	steps []Step
	// rejectID, when set, is the step id the Fake ledger rejects with a
	// ledger rejection.
	rejectID string
	// noObserver leaves Deps.Observer and Deps.End unset.
	noObserver bool
	// supplied is a Deps.Meta.ReadInterval the caller passes; the runner
	// must never publish it.
	supplied *artifact.ReadInterval
	// script is the scripted ledger end, one entry per expected read.
	script []endRead
	// wantErr is true when RunWith must return an error and no report.
	wantErr bool
	// wantInterval is the expected meta.readInterval; nil means absent.
	wantInterval *artifact.ReadInterval
	// wantCalls is the exact number of ledger-end reads.
	wantCalls int
	// wantSubmits is the exact number of commands submitted.
	wantSubmits int
	// wantStatuses are Document.Steps statuses in order.
	wantStatuses []string
	// wantCases are "name:outcome" for each Suite case, in order.
	wantCases []string
	// wantAssertions are "id:outcome" for each Document assertion, in order.
	wantAssertions []string
	// wantReason, when set, is a substring of the run.ledger-end reason.
	wantReason string
	// wantExit is the code exitcode.FromOutcomes gives the assertions.
	wantExit exitcode.Code
}

// TestReadIntervalOracle runs every row of the oracle table. Rows O7 to
// O13 are the failing twins: each must fail closed with a
// run.ledger-end inconclusive result (exit code 6) and no window.
//
// t is the Go test harness.
//
// Why: a window must be published only from offsets the runner read and
// could use, and an unreadable ledger end must never look like a pass.
func TestReadIntervalOracle(t *testing.T) {
	one := stepWithFails("one", false, "")
	two := stepWithFails("two", false, "")
	three := stepWithFails("three", false, "")
	rejected := stepWithFails("two", true, "")
	soleRejected := stepWithFails("one", true, "")
	hard := stepWithFails("bad", false, "$ghost.created[Iou:Iou]")
	win := func(b, a string) *artifact.ReadInterval { return &artifact.ReadInterval{Before: b, After: a} }
	const (
		leInc = "run.ledger-end:inconclusive"
		ok1   = "one.fails:pass"
		ok2   = "two.fails:pass"
	)
	cases := []intervalCase{
		{name: "O1 one committed step", steps: []Step{one}, script: offs(10, 11),
			wantInterval: win("10", "11"), wantCalls: 2, wantSubmits: 1, wantStatuses: []string{"ok"},
			wantCases: []string{"one:pass"}, wantAssertions: []string{ok1}},
		{name: "O2 two committed steps", steps: []Step{one, two}, script: offs(10, 11, 12, 13),
			wantInterval: win("10", "13"), wantCalls: 4, wantSubmits: 2, wantStatuses: []string{"ok", "ok"},
			wantCases: []string{"one:pass", "two:pass"}, wantAssertions: []string{ok1, ok2}},
		{name: "O3 last step is an expected rejection, one trailing read", steps: []Step{one, rejected}, rejectID: "two",
			script: offs(10, 11, 12, 12), wantInterval: win("10", "12"), wantCalls: 4, wantSubmits: 2,
			wantStatuses: []string{"ok", "failed"}, wantCases: []string{"one:pass", "two:pass"}, wantAssertions: []string{ok1, ok2}},
		{name: "O4 sole step is an expected rejection, empty window", steps: []Step{soleRejected}, rejectID: "one",
			script: offs(10, 10), wantInterval: win("10", "10"), wantCalls: 2, wantSubmits: 1,
			wantStatuses: []string{"failed"}, wantCases: []string{"one:pass"}, wantAssertions: []string{ok1}},
		{name: "O5 hard failure on the last step, one trailing read", steps: []Step{one, hard},
			script: offs(10, 11, 12, 12), wantInterval: win("10", "12"), wantCalls: 4, wantSubmits: 1,
			wantStatuses: []string{"ok", "failed"}, wantCases: []string{"one:pass", "bad:fail"}, wantAssertions: []string{ok1, "bad.fails:fail"},
			wantExit: exitcode.AssertionFailed},
		{name: "O6 no observer, supplied window ignored", steps: []Step{one}, noObserver: true, supplied: win("1", "2"),
			wantCalls: 0, wantSubmits: 1, wantStatuses: []string{"ok"}, wantCases: []string{"one:pass"}, wantAssertions: []string{ok1}},
		{name: "O7 first pre-submit read fails", steps: []Step{one, two, three}, script: []endRead{{err: errors.New("ledger unreachable")}},
			wantCalls: 1, wantSubmits: 0, wantStatuses: []string{"skipped", "skipped", "skipped"},
			wantCases: []string{"run.ledger-end:inconclusive"}, wantAssertions: []string{leInc}, wantReason: "ledger unreachable", wantExit: exitcode.Inconclusive},
		{name: "O8 third pre-submit read fails", steps: []Step{one, two, three}, script: append(offs(10, 11), endRead{err: errors.New("ledger gone")}),
			wantCalls: 3, wantSubmits: 1, wantStatuses: []string{"ok", "skipped", "skipped"},
			wantCases: []string{"one:pass", "run.ledger-end:inconclusive"}, wantAssertions: []string{ok1, leInc}, wantReason: "ledger gone", wantExit: exitcode.Inconclusive},
		{name: "O9 cancelled context on a Fails step is not a pass", steps: []Step{soleRejected}, rejectID: "one",
			script: []endRead{{err: context.Canceled}}, wantCalls: 1, wantSubmits: 0, wantStatuses: []string{"skipped"},
			wantCases: []string{"run.ledger-end:inconclusive"}, wantAssertions: []string{leInc}, wantReason: "context canceled", wantExit: exitcode.Inconclusive},
		{name: "O10 negative offset before submit", steps: []Step{one}, script: offs(-1),
			wantCalls: 1, wantSubmits: 0, wantStatuses: []string{"skipped"},
			wantCases: []string{"run.ledger-end:inconclusive"}, wantAssertions: []string{leInc}, wantReason: "runner: ledger-end: negative offset", wantExit: exitcode.Inconclusive},
		{name: "O11 trailing read fails", steps: []Step{soleRejected}, rejectID: "one", script: append(offs(10), endRead{err: errors.New("trailing read failed")}),
			wantCalls: 2, wantSubmits: 1, wantStatuses: []string{"failed"},
			wantCases: []string{"one:pass", "run.ledger-end:inconclusive"}, wantAssertions: []string{ok1, leInc}, wantReason: "trailing read failed", wantExit: exitcode.Inconclusive},
		{name: "O12 trailing read below the window start", steps: []Step{one, rejected}, rejectID: "two", script: offs(10, 11, 12, 9),
			wantCalls: 4, wantSubmits: 2, wantStatuses: []string{"ok", "failed"},
			wantCases: []string{"one:pass", "two:pass", "run.ledger-end:inconclusive"}, wantAssertions: []string{ok1, ok2, leInc},
			wantReason: "runner: ledger-end moved backwards", wantExit: exitcode.Inconclusive},
		{name: "O13 post-step read below the window start", steps: []Step{one}, script: offs(10, 9),
			wantCalls: 2, wantSubmits: 1, wantStatuses: []string{"ok"},
			wantCases: []string{"one:pass", "run.ledger-end:inconclusive"}, wantAssertions: []string{ok1, leInc},
			wantReason: "runner: ledger-end moved backwards", wantExit: exitcode.Inconclusive},
		{name: "O14 post-commit read fails, error returned and no report", steps: []Step{one}, script: append(offs(10), endRead{err: errors.New("post-commit read failed")}),
			wantErr: true, wantCalls: 2, wantSubmits: 1},
		{name: "O16 supplied window is replaced by the read one", steps: []Step{one}, supplied: win("1", "2"), script: offs(10, 11),
			wantInterval: win("10", "11"), wantCalls: 2, wantSubmits: 1, wantStatuses: []string{"ok"},
			wantCases: []string{"one:pass"}, wantAssertions: []string{ok1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			led := &Fake{}
			if tc.rejectID != "" {
				led.Reject = rejectStepID(tc.rejectID)
			}
			end := &scriptedEnd{script: tc.script}
			deps := Deps{AdminUserID: "cdx"}
			if tc.supplied != nil {
				deps.Meta.ReadInterval = tc.supplied
			}
			if !tc.noObserver {
				deps.End, deps.Observer = end, &fakeDeps{}
			}
			rep, err := RunWith(context.Background(), led, Scenario{Name: "ri", Parties: []string{"Alice"}, Steps: tc.steps}, deps)
			if tc.wantErr {
				if err == nil || rep != nil {
					t.Fatalf("RunWith = (%v, %v), want an error and no report", rep, err)
				}
				if end.calls != tc.wantCalls {
					t.Errorf("ledger-end calls = %d, want %d", end.calls, tc.wantCalls)
				}
				return
			}
			if err != nil || rep == nil {
				t.Fatalf("RunWith = (%v, %v), want a report and no error", rep, err)
			}
			if end.calls != tc.wantCalls {
				t.Errorf("ledger-end calls = %d, want %d", end.calls, tc.wantCalls)
			}
			if len(led.Submits) != tc.wantSubmits {
				t.Errorf("submits = %d, want %d", len(led.Submits), tc.wantSubmits)
			}
			if got := rep.Document.Meta.ReadInterval; !reflect.DeepEqual(got, tc.wantInterval) {
				t.Errorf("meta.readInterval = %+v, want %+v", got, tc.wantInterval)
			}
			var statuses, cases, asserts []string
			for _, st := range rep.Document.Steps {
				statuses = append(statuses, st.Status)
			}
			for _, c := range rep.Suite.Cases {
				cases = append(cases, c.Name+":"+string(c.Outcome))
			}
			var outcomes []exitcode.Outcome
			for _, a := range rep.Document.Assertions {
				asserts = append(asserts, a.ID+":"+a.Outcome)
				outcomes = append(outcomes, exitcode.Outcome(a.Outcome))
			}
			for name, pair := range map[string][2][]string{"statuses": {statuses, tc.wantStatuses}, "cases": {cases, tc.wantCases}, "assertions": {asserts, tc.wantAssertions}} {
				if !reflect.DeepEqual(pair[0], pair[1]) {
					t.Errorf("%s = %v, want %v", name, pair[0], pair[1])
				}
			}
			if got := exitcode.FromOutcomes(outcomes); got != tc.wantExit {
				t.Errorf("exit code from assertions = %d, want %d", got, tc.wantExit)
			}
			if tc.wantReason != "" {
				checkLedgerEndReason(t, rep, tc.wantReason)
			}
			// Every report this runner returns must also be writable.
			if err := rep.WriteReport(&bytes.Buffer{}); err != nil {
				t.Errorf("WriteReport: %v", err)
			}
			if err := junit.Write(&bytes.Buffer{}, rep.Suite); err != nil {
				t.Errorf("junit.Write: %v", err)
			}
		})
	}
}

// checkLedgerEndReason checks that the run.ledger-end JUnit case and the
// run.ledger-end assertion both carry want as a substring of the reason,
// that the two reasons are the same text, and that the case uses the
// scenario name as its classname.
//
// t is the Go test harness. rep is the returned report. want is the
// expected substring.
func checkLedgerEndReason(t *testing.T, rep *Report, want string) {
	t.Helper()
	var caseReason, assertReason string
	var found int
	for _, c := range rep.Suite.Cases {
		if c.Name == ledgerEndAssertionID {
			found++
			caseReason = c.Reason
			if c.Classname != "ri" {
				t.Errorf("run.ledger-end classname = %q, want the scenario name", c.Classname)
			}
		}
	}
	for _, a := range rep.Document.Assertions {
		if a.ID == ledgerEndAssertionID {
			assertReason = a.Reason
		}
	}
	if found != 1 {
		t.Errorf("run.ledger-end cases = %d, want exactly 1", found)
	}
	if !strings.Contains(caseReason, want) || caseReason != assertReason {
		t.Errorf("run.ledger-end reasons: case %q, assertion %q, want both to contain %q", caseReason, assertReason, want)
	}
}

// TestReadIntervalNormalizedAndByteStable checks the normalized view of
// a run with a window (O1, O2, O4, O15): the window is symbolized as
// $read.before and $read.after, the last step's offsets share
// $read.after, earlier steps keep their own symbols, an empty window
// collapses both ends to $read.after, and two runs of one script give
// byte-identical output even though every run has different party ids.
//
// t is the Go test harness.
//
// Why: the E2 criterion compares normalized reports byte for byte, so
// the new field must be deterministic.
func TestReadIntervalNormalizedAndByteStable(t *testing.T) {
	// normalized runs one scenario and returns the normalized report.
	normalized := func(steps []Step, rejectID string, script []endRead) string {
		led := &Fake{}
		if rejectID != "" {
			led.Reject = rejectStepID(rejectID)
		}
		rep, err := RunWith(context.Background(), led, Scenario{Name: "ri", Parties: []string{"Alice"}, Steps: steps},
			Deps{AdminUserID: "cdx", End: &scriptedEnd{script: script}, Observer: &fakeDeps{}})
		if err != nil {
			t.Fatalf("RunWith: %v", err)
		}
		var buf bytes.Buffer
		if err := artifact.WriteNormalized(&buf, rep.Document); err != nil {
			t.Fatalf("WriteNormalized: %v", err)
		}
		return buf.String()
	}
	two := []Step{stepWithFails("one", false, ""), stepWithFails("two", false, "")}
	first := normalized(two, "", offs(10, 11, 12, 13))
	if second := normalized(two, "", offs(10, 11, 12, 13)); first != second {
		t.Errorf("two runs of one script differ:\n%s\n--- vs\n%s", first, second)
	}
	for _, want := range []string{
		"\"before\": \"$read.before\"", "\"after\": \"$read.after\"",
		"\"offset\": \"$one.", // step one keeps its own offset symbol
		"\"offset\": \"$read.after\"",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("normalized report lacks %s:\n%s", want, first)
		}
	}
	if strings.Count(first, "$read.after") != 2 { // the window end and the one last-step party
		t.Errorf("want \"$read.after\" twice (window end, last step's party offset):\n%s", first)
	}
	// An empty window (before == after) collapses to one symbol.
	empty := normalized([]Step{stepWithFails("one", true, "")}, "one", offs(10, 10))
	if strings.Contains(empty, "$read.before") || strings.Count(empty, "\"before\": \"$read.after\"") != 1 {
		t.Errorf("empty window: want before and after both $read.after:\n%s", empty)
	}
}
