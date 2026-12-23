// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// stepSummary is what the summary lines say about one step.
const (
	summaryPass         = "pass"
	summaryFail         = "fail"
	summaryInconclusive = "inconclusive"
	summarySkipped      = "skipped"
)

// stepResult is the one-word result of the step id in doc: "skipped" when
// the runner did not run it, otherwise the worst of its assertions
// ("<id>.fails" and "<id>.observe"): fail beats inconclusive beats pass. A
// step with a failed status and no failing assertion is still a fail.
func stepResult(doc artifact.Report, st artifact.Step) string {
	if st.Status == "skipped" {
		return summarySkipped
	}
	res := summaryPass
	if st.Status == "failed" {
		res = summaryFail
	}
	for _, a := range doc.Assertions {
		if a.ID != st.ID+".fails" && a.ID != st.ID+".observe" {
			continue
		}
		switch exitcode.Outcome(a.Outcome) {
		case exitcode.OutcomeFail:
			res = summaryFail
		case exitcode.OutcomeInconclusive:
			if res != summaryFail {
				res = summaryInconclusive
			}
		}
	}
	return res
}

// saySummary prints one "cdx: test:" line per step of the run and then one
// line with the counts, all on stderr. It reads only the report, never the
// ledger, so it cannot change an exit code. Step ids go through
// sanitize.String and %q like every other value on a stderr line. The
// lines are, for example:
//
//	cdx: test: step "create-note": pass
//	cdx: test: step "bob-sees": fail
//	cdx: test: 2 step(s): 1 pass, 1 fail, 0 inconclusive, 0 skipped
func saySummary(stderr io.Writer, doc artifact.Report) {
	counts := map[string]int{}
	for _, st := range doc.Steps {
		res := stepResult(doc, st)
		counts[res]++
		testSay(stderr, fmt.Sprintf("step %q: %s", sanitize.String(st.ID), res))
	}
	testSay(stderr, fmt.Sprintf("%d step(s): %d pass, %d fail, %d inconclusive, %d skipped",
		len(doc.Steps), counts[summaryPass], counts[summaryFail], counts[summaryInconclusive], counts[summarySkipped]))
}
