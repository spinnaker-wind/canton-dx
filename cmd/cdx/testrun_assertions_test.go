// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// assertionScenarioBase is a one-step scenario that the real YAML
// loader accepts; each row of TestRunTestAssertionRefusals appends
// or replaces text. Its single DAR is lib/dep.dar, which the
// fixture creates, so a document that gets past the loader also
// passes Validate.
const assertionScenarioBase = "version: 1\nname: demo\ndars: [lib/dep.dar]\nparties: [Alice, Bob]\nsteps:\n  - id: a\n    actAs: [Alice]\n    create: {template: \"M:T\", args: {}}\n"

// TestRunTestAssertionRefusals pins what cdx test does with the
// assertion keys of the scenario format (criterion M2-X1, issue #287)
// when the scenario is read by the real YAML loader: every invalid
// input class exits 4 and, for a load-stage refusal, before the build
// (nothing ran), and a valid assertion is also refused with exit 4,
// before the build, because nothing evaluates it yet. The last row is
// the control: a scenario with no assertion still runs to exit 0.
func TestRunTestAssertionRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		extra  string    // text appended to assertionScenarioBase
		repl   [2]string // optional replacement in the base: old, new
		code   int
		log    []string
		stderr string // text the stderr must contain
		golden string // golden file name, when one is pinned
	}{
		// Issue #292 slice 2: a valid assertion is now evaluated. The fake
		// run records no step evidence, so the assertion is inconclusive
		// (exit 6), never a pass.
		{name: "valid expect is evaluated", extra: "    expect: {visible: {Alice: [M:T]}}\n", code: 6, log: []string{"build", "boot", "run"}},
		{name: "valid invariants are evaluated", extra: "invariants: [{never: {party: Bob, sees: M:T}}]\n", code: 6, log: []string{"build", "boot", "run"}},
		{name: "minimalActAs true", extra: "    expect: {authorizers: {exactly: [Alice], minimalActAs: true}}\n", code: 4, log: nil,
			stderr: "scenario: unsupported feature: authorizers.minimalActAs is not supported yet; use exactly or includes: line 9", golden: "test-minimal-actas"},
		{name: "unknown expect key", extra: "    expect: {visibel: {Alice: [M:T]}}\n", code: 4, log: nil,
			stderr: "scenario: unknown YAML key: \"visibel\"; allowed keys here: visible, not_visible, authorizers, fails; line 9"},
		{name: "bad fails category", extra: "    expect: {fails: {category: input}}\n", code: 4, log: nil,
			stderr: "scenario: invalid assertion: line 9"},
		{name: "undeclared party", extra: "    expect: {visible: {Dave: [M:T]}}\n", code: 4, log: nil,
			stderr: "scenario: unknown party: line 9"},
		{name: "bad template reference", extra: "    expect: {not_visible: {Bob: [no-colon]}}\n", code: 4, log: nil,
			stderr: "scenario: invalid assertion: line 9"},
		{name: "empty expect", extra: "    expect: {}\n", code: 4, log: nil,
			stderr: "scenario: invalid YAML value: line 9"},
		{name: "bad invariants shape", extra: "invariants: {never: {party: Bob, sees: M:T}}\n", code: 4, log: nil,
			stderr: "scenario: invalid YAML value: line 9"},
		// The dangling selector is refused by Validate, which runs after the build.
		{name: "dangling selector", repl: [2]string{"    create: {template: \"M:T\", args: {}}\n", "    exercise: {contract: \"$b.created[M:T]\", choice: Go, args: {}}\n  - id: b\n    actAs: [Alice]\n    create: {template: \"M:T\", args: {}}\n"},
			code: 4, log: []string{"build"}, stderr: "is not an earlier step"},
		{name: "control: no assertions still runs", code: 0, log: []string{"build", "boot", "run"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, nil, ".daml/dist/p.dar", "pass")
			f.p.loader = scenario.YAMLLoader{}
			text := assertionScenarioBase
			if tc.repl[0] != "" {
				text = strings.Replace(text, tc.repl[0], tc.repl[1], 1)
			}
			text += tc.extra
			if err := os.WriteFile(filepath.Join(f.proj, "s", "x.scenario.yaml"), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			code := f.run()
			if code != tc.code || !slices.Equal(f.log, tc.log) {
				t.Fatalf("code %d, log %v; want %d, %v\nstderr:\n%s", code, f.log, tc.code, tc.log, f.stderr.String())
			}
			if !strings.Contains(f.stderr.String(), tc.stderr) {
				t.Errorf("stderr lacks %q:\n%s", tc.stderr, f.stderr.String())
			}
			if tc.golden != "" {
				f.golden(tc.golden)
			}
		})
	}
}

// TestHasAssertionsFailingTwin checks the gate that decides whether the
// evaluator runs at all: a document with no assertion must be left
// alone (so reports without assertions stay byte-identical), and an
// expect block or an invariants list must each be evaluated.
func TestHasAssertionsFailingTwin(t *testing.T) {
	if hasAssertions(scenario.Document{Steps: []scenario.Step{{ID: "a"}}}) {
		t.Error("a document with no assertion would be evaluated")
	}
	if !hasAssertions(scenario.Document{Steps: []scenario.Step{{ID: "a"}, {ID: "b", Expect: &scenario.Expect{}}}}) {
		t.Error("an expect block would not be evaluated")
	}
	if !hasAssertions(scenario.Document{Steps: []scenario.Step{{ID: "a"}}, Invariants: []scenario.Invariant{{}}}) {
		t.Error("an invariants list would not be evaluated")
	}
}
