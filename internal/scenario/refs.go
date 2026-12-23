// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// ErrDanglingRef is returned by [Validate] when a step uses a
// well-formed typed selector ($step.created[Template],
// $step.created[Template]#N, or $step.result) whose step id does
// not name an earlier step of the same document: the id is not in
// the document at all, it is the step's own id, or it is the id of
// a later step. A selector can only read what an earlier step has
// already recorded, so such a reference can never resolve at run
// time.
//
// It is the E3-X03 "dangling reference" case of issue #201, pinned
// by the maintainers on #151 (question Q4): the check runs inside [Validate],
// before any sandbox is started, and cdx test maps it to exit 4
// (invalid input). Before this check existed the same scenario
// booted a sandbox and failed at run time as a hard failure (exit
// 1). The caller should change the selector so it names a step that
// appears above the step that uses it, or move the steps.
//
// The [Error].Detail names the using step and the selector, both
// passed through [safeio.DisplayPath], for example
// `step "transfer" refers to "$issue.created[Iou:Iou]": "issue" is
// not an earlier step`.
var ErrDanglingRef = errors.New("scenario: selector refers to a step that is not an earlier step")

// checkStepRefs reports the first well-formed typed selector that
// names a step which is not an earlier step of doc. It is part of
// the in-memory pre-boot checks in [Validate] and runs after
// checkSteps, so every step id here is already known to be legal and
// unique.
//
// Which strings are checked: [Step.Exercise] Contract, and every
// string leaf, at any depth, of [Step.Create] Args and
// [Step.Exercise] Args (maps and lists are walked; numbers, booleans
// and nulls are skipped). These are exactly the strings the runner
// substitutes before it submits a command (runner.runStep:
// substValue for Args, resolveContract for Contract).
//
// Which strings count as a typed selector: a string that starts
// with '$', contains a '.', and is accepted by [selector.Parse].
// This is the same split the runner makes in substToken: a '$'
// string with no '.' is a party alias such as "$Alice" and is not
// checked here, and a string the selector parser refuses (for
// example "$issue.creatd[Iou:Iou]", a typo in the selector syntax)
// is also left alone. Both of those stay run-time hard failures,
// which cdx test maps to exit 1. That keeps the E3-X02 rule of
// issue #201 ("a typo in a substitution is a hard failure and
// exits 1, not 3") unchanged: only a selector that parses but names
// a step that cannot have run yet is refused before boot.
//
// A selector whose step id names an earlier step is accepted even
// when that earlier step is marked Fails or would create no
// contract of the named template; whether the selector resolves is
// a run-time question that only the ledger can answer.
//
// doc is the document being checked. A document with no steps is
// already refused by checkSteps before this check runs.
//
// The error result is nil when every typed selector names an
// earlier step, or an [*Error] wrapping [ErrDanglingRef] whose
// Detail names the using step, the selector, and the step id it
// names.
func checkStepRefs(doc Document) error {
	// earlier is the set of step ids that appear above the step
	// under check, keyed by the exact id. A step is added only
	// after its own references are checked, so a step can never
	// refer to itself.
	earlier := make(map[string]struct{}, len(doc.Steps))
	for i := range doc.Steps {
		// st is the step whose selectors are checked, in file
		// order.
		st := doc.Steps[i]
		// refs are the strings of st that the runner substitutes.
		var refs []string
		if st.Create != nil {
			refs = appendStrings(refs, st.Create.Args)
		}
		if st.Exercise != nil {
			refs = append(refs, st.Exercise.Contract)
			refs = appendStrings(refs, st.Exercise.Args)
		}
		refs = append(refs, st.Disclose...)
		for _, ref := range refs {
			// ref is one substituted string. Only a string the
			// runner would resolve as a typed selector is
			// looked at; see the function comment.
			if !strings.HasPrefix(ref, "$") || !strings.Contains(ref, ".") {
				continue
			}
			sel, err := selector.Parse(ref)
			if err != nil {
				continue
			}
			if _, ok := earlier[sel.Step]; !ok {
				return &Error{Err: ErrDanglingRef, Detail: fmt.Sprintf("step %q refers to %q: %q is not an earlier step",
					safeio.DisplayPath(st.ID), safeio.DisplayPath(ref), safeio.DisplayPath(sel.Step))}
			}
		}
		earlier[st.ID] = struct{}{}
	}
	return nil
}

// appendStrings appends every string leaf of v to out, in a
// depth-first walk, and returns the extended slice. Maps
// (map[string]any) are walked in sorted key order and lists ([]any)
// in index order, so the walk is deterministic: when one step holds
// two dangling selectors, checkStepRefs always names the same one.
// Any other value (a number, a boolean, nil, or an unexpected type)
// adds nothing.
//
// out is the slice to extend; it may be nil.
//
// v is a JSON-like value as the YAML loader builds it.
func appendStrings(out []string, v any) []string {
	switch x := v.(type) {
	case string:
		out = append(out, x)
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			out = appendStrings(out, x[k])
		}
	case []any:
		for _, child := range x {
			out = appendStrings(out, child)
		}
	}
	return out
}
