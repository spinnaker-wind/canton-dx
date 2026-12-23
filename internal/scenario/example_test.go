// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario_test

import (
	"fmt"

	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// ExampleValidate shows [scenario.Validate] accepting an in-memory
// document with a unique legal step id and a declared party, and
// refusing a second document whose step names an undeclared party.
// No workspace is needed because neither document lists a DAR path.
func ExampleValidate() {
	// ok is a legal in-memory scenario: one declared party and
	// one step that acts as that party. It exists so the
	// example can print a success path without touching the
	// filesystem.
	ok := scenario.Document{
		Name: "demo", Parties: []string{"Alice"},
		Steps: []scenario.Step{{ID: "createNote", ActAs: []string{"Alice"}, Create: &runner.Create{Template: "Mod:T"}}},
	}
	// okErr is the result of validating ok. It must be nil for
	// this example's Output to print "ok".
	okErr := scenario.Validate(ok, "")
	if okErr != nil {
		fmt.Println(okErr)
		return
	}
	fmt.Println("ok")

	// bad is the same document with ActAs rewritten to "Bank",
	// a party that was never declared, so Validate must fail.
	bad := ok
	bad.Steps = []scenario.Step{{ID: "createNote", ActAs: []string{"Bank"}, Create: ok.Steps[0].Create}}
	// badErr is the validation failure for the unknown party.
	// The example prints the error text so Output shows the
	// unknown-party sentinel and the party name.
	badErr := scenario.Validate(bad, "")
	fmt.Println(badErr)
	// Output:
	// ok
	// scenario: unknown party: Bank
}
