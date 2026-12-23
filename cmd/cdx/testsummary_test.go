// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// TestSaySummary checks the exact stderr lines for each step result and
// the totals line.
func TestSaySummary(t *testing.T) {
	doc := artifact.Report{
		Steps: []artifact.Step{
			{ID: "a", Status: "ok"},
			{ID: "b", Status: "ok"},
			{ID: "c", Status: "ok"},
			{ID: "d", Status: "failed"},
			{ID: "e", Status: "skipped"},
		},
		Assertions: []artifact.Assertion{
			{ID: "a.fails", Outcome: "pass"},
			{ID: "b.fails", Outcome: "fail"},
			{ID: "c.fails", Outcome: "pass"},
			{ID: "c.observe", Outcome: "inconclusive"},
			{ID: "d.fails", Outcome: "pass"},
		},
	}
	var got bytes.Buffer
	saySummary(&got, doc)
	want := `cdx: test: step "a": pass
cdx: test: step "b": fail
cdx: test: step "c": inconclusive
cdx: test: step "d": fail
cdx: test: step "e": skipped
cdx: test: 5 step(s): 1 pass, 2 fail, 1 inconclusive, 1 skipped
`
	if got.String() != want {
		t.Errorf("summary:\n got %q\nwant %q", got.String(), want)
	}
}

// TestSaySummaryFailBeatsInconclusive checks that a failed assertion and an
// inconclusive read on one step print "fail", whatever their order.
func TestSaySummaryFailBeatsInconclusive(t *testing.T) {
	for _, order := range [][2]string{{"fails:fail", "observe:inconclusive"}, {"observe:inconclusive", "fails:fail"}} {
		doc := artifact.Report{Steps: []artifact.Step{{ID: "s", Status: "ok"}}}
		for _, o := range order {
			kind, outcome, _ := strings.Cut(o, ":")
			doc.Assertions = append(doc.Assertions, artifact.Assertion{ID: "s." + kind, Outcome: outcome})
		}
		var got bytes.Buffer
		saySummary(&got, doc)
		if !strings.HasPrefix(got.String(), "cdx: test: step \"s\": fail\n") {
			t.Errorf("%v: %q", order, got.String())
		}
	}
}

// TestSaySummaryCleansStepID checks that a step id with control or bidi
// characters is cleaned before it reaches stderr.
func TestSaySummaryCleansStepID(t *testing.T) {
	doc := artifact.Report{Steps: []artifact.Step{{ID: "x\x1b[31m\u202ey", Status: "ok"}}}
	var got bytes.Buffer
	saySummary(&got, doc)
	if strings.ContainsAny(got.String(), "\x1b\u202e") {
		t.Errorf("raw control or bidi text on stderr: %q", got.String())
	}
}

// TestSaySummaryEmpty checks a report with no steps still prints the totals.
func TestSaySummaryEmpty(t *testing.T) {
	var got bytes.Buffer
	saySummary(&got, artifact.Report{})
	if want := "cdx: test: 0 step(s): 0 pass, 0 fail, 0 inconclusive, 0 skipped\n"; got.String() != want {
		t.Errorf("got %q want %q", got.String(), want)
	}
}

// TestRunTestSummaryKeepsExitCodes runs the pipeline with each outcome and
// checks the exit code is the one the outcome had before the summary
// existed (pass 0, fail 1, inconclusive 6) and that stderr carries the
// matching step line and totals line, once, before any golden line.
func TestRunTestSummaryKeepsExitCodes(t *testing.T) {
	for _, tc := range []struct {
		outcome string
		code    int
		line    string
		totals  string
	}{
		{"pass", 0, `step "c": pass`, "1 step(s): 1 pass, 0 fail, 0 inconclusive, 0 skipped"},
		{"fail", 1, `step "c": fail`, "1 step(s): 0 pass, 1 fail, 0 inconclusive, 0 skipped"},
		{"inconclusive", 6, `step "c": inconclusive`, "1 step(s): 0 pass, 0 fail, 1 inconclusive, 0 skipped"},
	} {
		f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", tc.outcome)
		if code := f.run(); code != tc.code {
			t.Errorf("%s: exit %d, want %d\n%s", tc.outcome, code, tc.code, f.stderr.String())
		}
		s := f.stderr.String()
		if strings.Count(s, "cdx: test: "+tc.line+"\n") != 1 || strings.Count(s, "cdx: test: "+tc.totals+"\n") != 1 {
			t.Errorf("%s: stderr lacks the summary lines once:\n%s", tc.outcome, s)
		}
	}
}
