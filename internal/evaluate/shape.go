// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

import (
	"fmt"
	"slices"

	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// checkShape re-validates the shape of every assertion in in. The
// scenario loader (internal/scenario) already guarantees all of this
// for a loaded document, but Evaluate is a library entry point and its
// caller could build an Input by hand: an authorizers assertion with no
// list would be decided as "includes nothing" and pass for any root, and
// an empty template reference would match nothing and make a
// not_visible assertion pass for any party. Both are the fail-open
// failures SPEC section 5 forbids, so they are refused with
// ErrInvalidEvidence instead (the first two follow-ups of the independent security reviewer
// review of PR #304, issue #291).
//
// It refuses: a visible or not_visible entry with an empty party or a
// template reference that validRef does not accept; an authorizers
// assertion with neither list or with both lists; a fails assertion
// with a category outside scenario.FailCategories; a never invariant
// with an empty party or a bad template reference. The error names the
// step or invariant by position only and never echoes its text.
func checkShape(in Input) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalidEvidence}, args...)...)
	}
	lists := func(i int, key string, l []scenario.PartyTemplates) error {
		for j, pt := range l {
			if pt.Party == "" {
				return bad("step #%d %s entry #%d: empty party", i, key, j)
			}
			for k, t := range pt.Templates {
				if !validRef(t) {
					return bad("step #%d %s entry #%d template #%d: not a template reference", i, key, j, k)
				}
			}
		}
		return nil
	}
	for i, st := range in.Steps {
		x := st.Expect
		if x == nil {
			continue
		}
		if err := lists(i, "visible", x.Visible); err != nil {
			return err
		}
		if err := lists(i, "not_visible", x.NotVisible); err != nil {
			return err
		}
		if a := x.Authorizers; a != nil && (len(a.Exactly) == 0) == (len(a.Includes) == 0) {
			return bad("step #%d authorizers: exactly one of exactly and includes must be set", i)
		}
		if f := x.Fails; f != nil && !slices.Contains(scenario.FailCategories(), f.Category) {
			return bad("step #%d fails: unknown category", i)
		}
	}
	for n, inv := range in.Invariants {
		if inv.Never == nil {
			continue
		}
		if inv.Never.Party == "" || !validRef(inv.Never.Sees) {
			return bad("invariant #%d never: empty party or not a template reference", n)
		}
	}
	return nil
}
