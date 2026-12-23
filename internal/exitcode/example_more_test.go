// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package exitcode_test

import (
	"fmt"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
)

// ExampleResolve shows [exitcode.Resolve] applying the documented
// exit-code precedence table (10 > 2 > 4 > 5 > 1 > 3 > 6 > 0) and failing closed
// to [exitcode.Internal] (10) on unknown codes ("Fail closed" pattern).
func ExampleResolve() {
	// Empty args return OK (0); higher rank wins; unknown code fails closed (10).
	fmt.Println(exitcode.Resolve())
	fmt.Println(exitcode.Resolve(exitcode.Inconclusive, exitcode.AssertionFailed))
	fmt.Println(exitcode.Resolve(exitcode.InvalidInput, exitcode.Environment))
	fmt.Println(exitcode.Resolve(exitcode.Code(99), exitcode.Environment))
	// Output:
	// 0
	// 1
	// 2
	// 10
}

// ExampleFromOutcomes shows [exitcode.FromOutcomes] aggregating verdicts
// (any fail yields 1, else any inconclusive yields 6, else 0; "Scan then
// decide" and "Fail closed" patterns) so inconclusive verdicts always fail
// Continuous Integration (CI).
func ExampleFromOutcomes() {
	fmt.Println(exitcode.FromOutcomes([]exitcode.Outcome{exitcode.OutcomePass, exitcode.OutcomePass}))
	fmt.Println(exitcode.FromOutcomes([]exitcode.Outcome{exitcode.OutcomePass, exitcode.OutcomeInconclusive}))
	fmt.Println(exitcode.FromOutcomes([]exitcode.Outcome{exitcode.OutcomeInconclusive, exitcode.OutcomeFail}))
	// An empty or nil list checked nothing, so it is inconclusive (6),
	// not a pass (issue #139).
	fmt.Println(exitcode.FromOutcomes(nil))
	fmt.Println(exitcode.FromOutcomes([]exitcode.Outcome{}))
	fmt.Println(exitcode.FromOutcomes([]exitcode.Outcome{"unknown"}))
	// Output:
	// 0
	// 6
	// 1
	// 6
	// 6
	// 10
}
