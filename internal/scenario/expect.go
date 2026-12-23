// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// This file holds the assertion half of the scenario format: the Go
// types a parsed `expect` block and a parsed `invariants` list are
// stored in, and the pre-boot check that refuses a malformed one. It
// is criterion M2-X1 (issue #287). Nothing here evaluates an
// assertion. Evaluating them needs an observed ledger view and is
// the job of the evaluator issues that follow this one; until those
// land, `cdx test` refuses a scenario that holds any assertion (see
// noAssertions in cmd/cdx/testrun.go), so an unevaluated assertion can
// never be mistaken for a passing one.
//
// The accepted shapes come from SPEC-cdx-v0.3.md section 6 and are
// published as schemas/scenario.v1.json. The design note
// docs/design/m2-x1-scenario-schema.md holds the expected-result
// oracle table that the tests in expect_test.go implement.

// ErrInvalidAssertion is returned by [Validate] and by [YAMLLoader]
// when an `expect` block or an `invariants` entry is well-formed
// YAML but breaks a rule of the assertion format: an expect block
// with no assertion in it, a fails category that is not on
// [FailCategories], a fails assertion combined with another
// assertion on the same step, a template reference that is not a
// legal Daml template name, a repeated entry, a party and template
// that appear under both visible and not_visible, an authorizers
// block that has neither or both of exactly and includes, or an
// invariant with no rule. The author should fix the assertion.
var ErrInvalidAssertion = errors.New("scenario: invalid assertion")

// errMinimalActAs is the refusal of `authorizers.minimalActAs: true`.
// It wraps [ErrUnsupported] so a caller can test for the whole class
// with errors.Is. The reason is a decision from the M2 Day-1 Spike B:
// the spec defines minimalActAs by re-running a prepare with each
// acting party removed, which needs the dry-run work that is
// scheduled for a later milestone. Accepting the key and ignoring it
// would turn a check the author asked for into a silent pass, so the
// loader refuses it. The text carries no input.
var errMinimalActAs = fmt.Errorf("%w: authorizers.minimalActAs is not supported yet; use exactly or includes", ErrUnsupported)

// failCategories is the closed list of words allowed in
// `fails.category`. Each names a way the ledger can reject a
// submission, taken from the error categories in SPEC-cdx-v0.3.md
// section 9. The cdx-only categories in that section (input,
// environment, policy, internal) are left out on purpose: they
// describe a cdx failure, never a rejection by the ledger of a step
// in a scenario, so a scenario that expected one could never be
// satisfied. The exact ledger error code behind each word is pinned
// in the corpus when the evaluator is built; this list fixes only
// the vocabulary. The slice is read-only: [FailCategories] hands out
// a copy.
var failCategories = []string{"authorization", "contention", "not_found", "interpretation"}

// FailCategories returns the words that `fails.category` accepts, in
// the order the documentation lists them. The result is a fresh
// slice the caller may change. It exists so the schema-versus-loader
// test and the documentation checks read the list from one place.
func FailCategories() []string { return slices.Clone(failCategories) }

// templateRefPattern is the text of [templateRefRe]. It is a
// constant so that the test that compares the loader with
// schemas/scenario.v1.json can check that the schema's `pattern`
// is the very same string. Shape: an optional "#package-name:"
// prefix, then a dotted Daml module name, a colon, and a template
// name. Examples that match: "Iou:Iou", "Finance.Iou:Iou",
// "#c01-create-observers:C01:ObservedNote". Examples that do not:
// "Iou", "Iou:", ":Iou", "a b:C", "Iou:Iou:Iou".
const templateRefPattern = `^(#[A-Za-z0-9_-]+:)?[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*$`

// maxTemplateRefBytes is the longest template reference an assertion
// may hold. Unit: bytes. It bounds the work of one regular-expression
// match on untrusted text; no real reference comes near it.
const maxTemplateRefBytes = 256

// templateRefRe is the compiled [templateRefPattern].
var templateRefRe = regexp.MustCompile(templateRefPattern)

// validTemplateRef reports whether s is a legal template reference
// for an assertion: at most [maxTemplateRefBytes] bytes and a match
// of [templateRefRe]. It does not look the template up in a DAR;
// the loader never reads one.
func validTemplateRef(s string) bool {
	return len(s) <= maxTemplateRefBytes && templateRefRe.MatchString(s)
}

// Expect holds the assertions of one step: the step-local
// `expect` block of the scenario format. A non-nil Expect always
// holds at least one assertion once it has passed [Validate]. The
// zero value holds none and is refused.
//
// The loader stores what the author wrote and does not evaluate it.
// [Document.ToRunner] does not copy it.
type Expect struct {
	// Visible lists, per party, the templates that party must see
	// after this step commits. Valid values: nil (no visible
	// assertion), or one entry per party with a non-empty,
	// duplicate-free template list. Order is the file order.
	Visible []PartyTemplates

	// NotVisible lists, per party, the templates that party must
	// not see after this step commits. Same shape as Visible. A
	// party and template pair may not appear in both lists.
	NotVisible []PartyTemplates

	// Authorizers is the assertion about the parties whose
	// authority the step's root action requires (SPEC section 6).
	// Nil means no authorizers assertion.
	Authorizers *Authorizers

	// Fails says the step is expected to be rejected by the ledger
	// with the named category. Nil means no fails assertion. When
	// set it must be the only assertion on the step: a rejected
	// step commits nothing, so a visibility or authorizers
	// assertion about it has nothing to measure.
	Fails *FailsExpect
}

// PartyTemplates is one entry of a visible or not_visible list: a
// party and the templates the assertion names for it.
type PartyTemplates struct {
	// Party is a name declared in [Document.Parties], written
	// without the "$" that args use. Valid values: any declared
	// party name.
	Party string

	// Templates are template references in the form
	// [templateRefPattern] accepts. Valid values: one or more,
	// no repeats.
	Templates []string
}

// Authorizers is the `authorizers` assertion. Exactly one of Exactly
// and Includes is non-empty once the value has passed [Validate].
// The `minimalActAs` key of the format is not represented: it is
// refused when true (see errMinimalActAs) and is a no-op when false,
// so the loader drops it.
type Authorizers struct {
	// Exactly is the list the root authorizer set must equal.
	// Valid values: nil, or one or more declared party names with
	// no repeats.
	Exactly []string

	// Includes is the list the root authorizer set must contain
	// (a superset test). Same shape as Exactly. Exactly and
	// Includes are mutually exclusive in this milestone.
	Includes []string
}

// FailsExpect is the `fails` assertion of a step.
type FailsExpect struct {
	// Category is the expected rejection category. Valid values:
	// one of [FailCategories].
	Category string
}

// Invariant is one entry of the top-level `invariants` list. Today
// the only rule is Never; the struct leaves room for more rules
// without changing the list's type.
type Invariant struct {
	// Never is the "never sees" rule. A non-nil Never is the only
	// rule an entry may hold; an entry with none is refused.
	Never *Never
}

// Never says that a party must not see a template at any step of the
// scenario: `never: { party: Charlie, sees: Iou:Iou }`.
type Never struct {
	// Party is a declared party name, without a leading "$".
	Party string

	// Sees is a template reference in the form
	// [templateRefPattern] accepts.
	Sees string
}

// HasAssertions reports whether d holds any expect block or any
// invariant. It is the question cdx test asks before it refuses to
// run a scenario whose assertions it cannot evaluate yet.
func (d Document) HasAssertions() bool {
	if len(d.Invariants) > 0 {
		return true
	}
	for i := range d.Steps {
		if d.Steps[i].Expect != nil {
			return true
		}
	}
	return false
}

// checkAssertions is the [Validate] step for assertions: it returns
// the first rule broken by any step's Expect or by the Invariants
// list, or nil. A document with no assertions always passes, which
// is what keeps every M1 scenario valid.
func checkAssertions(doc Document) error {
	_, err := assertionsProblem(doc)
	return err
}

// assertionsProblem is checkAssertions that also says where the
// problem is, so the YAML loader can attach a source line to it.
//
// doc is the document to check. Its Parties give the declared names.
//
// The index result is the position in doc.Steps of the step whose
// Expect is wrong, or -1 when the problem is in doc.Invariants. It
// has no meaning when the error result is nil.
//
// The error result is nil when every assertion is well formed, or an
// [*Error] wrapping [ErrInvalidAssertion] or [ErrUnknownParty]. Its
// Detail names the step id and the cleaned offending text.
func assertionsProblem(doc Document) (int, error) {
	// declared is the set of party names the assertions may name.
	declared := make(map[string]struct{}, len(doc.Parties))
	for _, p := range doc.Parties {
		declared[p] = struct{}{}
	}
	for i := range doc.Steps {
		if doc.Steps[i].Expect == nil {
			continue
		}
		if err := checkExpect(doc.Steps[i].ID, doc.Steps[i].Expect, declared); err != nil {
			return i, err
		}
	}
	for n := range doc.Invariants {
		if err := checkInvariant(n, doc.Invariants[n], declared); err != nil {
			return -1, err
		}
	}
	return 0, nil
}

// assertErr builds the [*Error] for a broken assertion rule.
//
// sentinel is [ErrInvalidAssertion] or [ErrUnknownParty].
//
// where names the place, for example `step "issue"` or
// `invariants[0]`.
//
// format and args are the explanation. The whole detail passes
// through [safeio.DisplayPath] so control characters in a hostile
// name cannot split a log line.
func assertErr(sentinel error, where, format string, args ...any) error {
	return &Error{Err: sentinel, Detail: safeio.DisplayPath(where + ": " + fmt.Sprintf(format, args...))}
}

// checkExpect checks one step's Expect: the rules listed on
// [Expect], [PartyTemplates], [Authorizers] and [FailsExpect].
//
// id is the step id, for the error detail.
//
// e is the block to check; it must be non-nil.
//
// declared is the set of declared party names.
//
// The result is nil, or the first problem found, in this order:
// empty block, fails rules, visible, not_visible, the visible and
// not_visible overlap, then authorizers.
func checkExpect(id string, e *Expect, declared map[string]struct{}) error {
	where := fmt.Sprintf("step %q", id)
	hasFails := e.Fails != nil
	// others counts the assertions on the step other than fails.
	others := 0
	if len(e.Visible) > 0 {
		others++
	}
	if len(e.NotVisible) > 0 {
		others++
	}
	if e.Authorizers != nil {
		others++
	}
	switch {
	case others == 0 && !hasFails:
		return assertErr(ErrInvalidAssertion, where, "expect holds no assertion")
	case hasFails && others > 0:
		return assertErr(ErrInvalidAssertion, where, "fails cannot be combined with another assertion: a rejected step commits nothing")
	case hasFails && !slices.Contains(failCategories, e.Fails.Category):
		return assertErr(ErrInvalidAssertion, where, "fails.category %q is not one of %v", e.Fails.Category, failCategories)
	}
	if err := checkPartyTemplates(where, "visible", e.Visible, declared); err != nil {
		return err
	}
	if err := checkPartyTemplates(where, "not_visible", e.NotVisible, declared); err != nil {
		return err
	}
	// A pair named both visible and not_visible contradicts itself,
	// so no ledger could satisfy the step.
	for _, v := range e.Visible {
		for _, nv := range e.NotVisible {
			if v.Party != nv.Party {
				continue
			}
			for _, t := range v.Templates {
				if slices.Contains(nv.Templates, t) {
					return assertErr(ErrInvalidAssertion, where, "party %q and template %q are both visible and not_visible", v.Party, t)
				}
			}
		}
	}
	if e.Authorizers != nil {
		return checkAuthorizers(where, e.Authorizers, declared)
	}
	return nil
}

// checkPartyTemplates checks a visible or not_visible list: each
// party is declared and appears once, and each template list is
// non-empty, made of legal references, and free of repeats.
//
// where is the place text for errors. key is "visible" or
// "not_visible". list is the list; nil or empty passes. declared is
// the declared party set.
func checkPartyTemplates(where, key string, list []PartyTemplates, declared map[string]struct{}) error {
	// seen holds the parties already met in this list.
	seen := make(map[string]struct{}, len(list))
	for _, pt := range list {
		if _, ok := declared[pt.Party]; !ok {
			return assertErr(ErrUnknownParty, where, "%s names party %q, which is not declared", key, pt.Party)
		}
		if _, dup := seen[pt.Party]; dup {
			return assertErr(ErrInvalidAssertion, where, "%s names party %q twice", key, pt.Party)
		}
		seen[pt.Party] = struct{}{}
		if len(pt.Templates) == 0 {
			return assertErr(ErrInvalidAssertion, where, "%s for party %q lists no template", key, pt.Party)
		}
		for i, t := range pt.Templates {
			if !validTemplateRef(t) {
				return assertErr(ErrInvalidAssertion, where, "%s for party %q: %q is not a template reference such as Module:Template", key, pt.Party, t)
			}
			if slices.Contains(pt.Templates[:i], t) {
				return assertErr(ErrInvalidAssertion, where, "%s for party %q lists %q twice", key, pt.Party, t)
			}
		}
	}
	return nil
}

// checkAuthorizers checks an authorizers assertion: exactly one of
// exactly and includes, and in it declared, non-repeated parties.
func checkAuthorizers(where string, a *Authorizers, declared map[string]struct{}) error {
	hasExactly, hasIncludes := len(a.Exactly) > 0, len(a.Includes) > 0
	switch {
	case !hasExactly && !hasIncludes:
		return assertErr(ErrInvalidAssertion, where, "authorizers needs exactly or includes")
	case hasExactly && hasIncludes:
		return assertErr(ErrInvalidAssertion, where, "authorizers takes exactly or includes, not both")
	}
	list, key := a.Exactly, "exactly"
	if hasIncludes {
		list, key = a.Includes, "includes"
	}
	for i, p := range list {
		if _, ok := declared[p]; !ok {
			return assertErr(ErrUnknownParty, where, "authorizers.%s names party %q, which is not declared", key, p)
		}
		if slices.Contains(list[:i], p) {
			return assertErr(ErrInvalidAssertion, where, "authorizers.%s lists %q twice", key, p)
		}
	}
	return nil
}

// checkInvariant checks one invariants entry.
//
// n is its position in the list, for the error detail. inv is the
// entry. declared is the declared party set.
func checkInvariant(n int, inv Invariant, declared map[string]struct{}) error {
	where := fmt.Sprintf("invariants[%d]", n)
	if inv.Never == nil {
		return assertErr(ErrInvalidAssertion, where, "the entry holds no rule")
	}
	if _, ok := declared[inv.Never.Party]; !ok {
		return assertErr(ErrUnknownParty, where, "never.party %q is not declared", inv.Never.Party)
	}
	if !validTemplateRef(inv.Never.Sees) {
		return assertErr(ErrInvalidAssertion, where, "never.sees %q is not a template reference such as Module:Template", inv.Never.Sees)
	}
	return nil
}
