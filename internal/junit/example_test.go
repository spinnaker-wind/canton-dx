// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package junit_test

import (
	"fmt"
	"os"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
)

// ExampleWrite shows [junit.Write] encoding a JUnit Extensible Markup
// Language (XML) suite with a passing and an inconclusive case so
// Continuous Integration (CI) sees inconclusive as failure type="inconclusive"
// rather than skipped.
func ExampleWrite() {
	// suite holds one pass case and one inconclusive case for deterministic XML.
	suite := junit.Suite{
		Name: "corpus",
		Cases: []junit.Case{
			{Classname: "C-01", Name: "visible Alice", Outcome: exitcode.OutcomePass},
			{Classname: "C-02", Name: "rollback node", Outcome: exitcode.OutcomeInconclusive, Reason: "UNVERIFIED-SEMANTICS:C-08"},
		},
	}
	// err is why junit.Write could not finish writing the suite, or nil
	// when the full document reached standard output. A non-nil value is
	// printed as "error: ..." so a write failure is not discarded.
	if err := junit.Write(os.Stdout, suite); err != nil {
		fmt.Println("error:", err)
	}
	// Output:
	// <?xml version="1.0" encoding="UTF-8"?>
	// <testsuite name="corpus" tests="2" failures="1">
	//   <properties>
	//     <property name="claimsScope" value="Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit."></property>
	//   </properties>
	//   <testcase classname="C-01" name="visible Alice"></testcase>
	//   <testcase classname="C-02" name="rollback node">
	//     <failure type="inconclusive" message="UNVERIFIED-SEMANTICS:C-08">UNVERIFIED-SEMANTICS:C-08</failure>
	//   </testcase>
	// </testsuite>
}
