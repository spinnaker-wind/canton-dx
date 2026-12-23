// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// refsDoc returns a legal two-step document for the reference
// tests: step "issue" creates Mod:T as Alice, and step "use"
// exercises Use on contract with args. The caller chooses the
// contract string and the exercise args so each row tests one
// reference.
//
// contract is the Exercise.Contract of step "use", for example
// "$issue.created[Mod:T]".
//
// args is the Exercise.Args of step "use"; it may be nil.
//
// The result is a fresh [Document] that passes [Validate] when
// every selector in it names the earlier step "issue".
func refsDoc(contract string, args map[string]any) Document {
	return Document{
		Name:    "refs",
		Parties: []string{"Alice"},
		Steps: []Step{
			{ID: "issue", ActAs: []string{"Alice"}, Create: &runner.Create{Template: "Mod:T", Args: map[string]any{"owner": "$Alice"}}},
			{ID: "use", ActAs: []string{"Alice"}, Exercise: &runner.Exercise{Contract: contract, Choice: "Use", Args: args}},
		},
	}
}

// TestValidateStepRefs pins the E3-X03 dangling reference rule of
// issue #201 (the maintainers' #151 answer to Q4): a well-formed typed
// selector must name an earlier step, and Validate refuses one that
// names a missing step, the step itself, or a later step with
// ErrDanglingRef, before any sandbox is started (cdx test exit 4).
// The rows also pin what is deliberately not refused here: a party
// alias, a literal contract id, and a selector with a syntax typo
// stay run-time questions, so the E3-X02 rule (a substitution typo
// exits 1) is unchanged. Each row changes one reference.
func TestValidateStepRefs(t *testing.T) {
	t.Parallel()
	// later is a document whose first step reads a selector of
	// the second step, which has not run yet when the first runs.
	later := refsDoc("$issue.created[Mod:T]", nil)
	later.Steps[0].Create.Args = map[string]any{"prev": "$use.result"}
	for _, tc := range []struct {
		name   string
		doc    Document
		want   error
		detail string
	}{
		{name: "earlier step created", doc: refsDoc("$issue.created[Mod:T]", nil)},
		{name: "earlier step created with index", doc: refsDoc("$issue.created[Mod:T]#2", nil)},
		{name: "earlier step result in nested args", doc: refsDoc("$issue.created[Mod:T]",
			map[string]any{"outer": map[string]any{"list": []any{1, true, nil, "$issue.result"}}})},
		{name: "literal contract id", doc: refsDoc("00abcdef", nil)},
		{name: "party alias is not a step reference", doc: refsDoc("$issue.created[Mod:T]", map[string]any{"who": "$Alice"})},
		{name: "selector syntax typo is left to the runner (X02)", doc: refsDoc("$issue.creatd[Mod:T]", nil)},
		{name: "unknown step in contract", doc: refsDoc("$isue.created[Mod:T]", nil), want: ErrDanglingRef,
			detail: `scenario: selector refers to a step that is not an earlier step: step "use" refers to "$isue.created[Mod:T]": "isue" is not an earlier step`},
		{name: "self reference", doc: refsDoc("$use.created[Mod:T]", nil), want: ErrDanglingRef,
			detail: `scenario: selector refers to a step that is not an earlier step: step "use" refers to "$use.created[Mod:T]": "use" is not an earlier step`},
		{name: "later step in create args", doc: later, want: ErrDanglingRef,
			detail: `scenario: selector refers to a step that is not an earlier step: step "issue" refers to "$use.result": "use" is not an earlier step`},
		{name: "unknown step result deep in exercise args", doc: refsDoc("$issue.created[Mod:T]",
			map[string]any{"a": []any{map[string]any{"b": "$ghost.result"}}}), want: ErrDanglingRef,
			detail: `scenario: selector refers to a step that is not an earlier step: step "use" refers to "$ghost.result": "ghost" is not an earlier step`},
		{name: "two dangling selectors name the first in sorted key order", doc: refsDoc("$issue.created[Mod:T]",
			map[string]any{"z": "$zed.result", "a": "$alpha.result"}), want: ErrDanglingRef,
			detail: `scenario: selector refers to a step that is not an earlier step: step "use" refers to "$alpha.result": "alpha" is not an earlier step`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := Validate(tc.doc, "")
			if !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
				t.Fatalf("Validate = %v, want %v", err, tc.want)
			}
			// se is the structured error; its text is pinned so a
			// change to the operator-facing line is deliberate.
			var se *Error
			if tc.want != nil && (!errors.As(err, &se) || err.Error() != tc.detail) {
				t.Errorf("Validate text\n got %q\nwant %q", err, tc.detail)
			}
		})
	}
}

// TestValidateStepRefsOrder pins where the reference check sits in
// Validate's walk: after the step id checks, so a duplicate step id
// is reported as ErrDuplicateStep (also E3-X03, also exit 4) even
// when the same document has a dangling selector, and before the DAR
// checks, so a dangling selector is reported without a workspace
// root.
func TestValidateStepRefsOrder(t *testing.T) {
	t.Parallel()
	dup := refsDoc("$ghost.created[Mod:T]", nil)
	dup.Steps[1].ID = "issue"
	if err := Validate(dup, ""); !errors.Is(err, ErrDuplicateStep) {
		t.Errorf("duplicate id and dangling selector: got %v, want ErrDuplicateStep", err)
	}
	dars := refsDoc("$ghost.created[Mod:T]", nil)
	dars.DARs = []string{"missing.dar"}
	if err := Validate(dars, ""); !errors.Is(err, ErrDanglingRef) {
		t.Errorf("dangling selector and DARs without a root: got %v, want ErrDanglingRef", err)
	}
}
