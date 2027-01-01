// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package evaluate decides the outcome of every scenario assertion:
// the step-local "visible", "not_visible", "authorizers" and "fails"
// keys and the top-level "never" invariant. It is criteria M2-X3 and
// M2-X5 (issue #289).
//
// Evaluate is pure. It receives, per step, what the runner already
// knows (whether the step committed or was rejected, each party's
// observed read of the step's offset window, the committed root
// actions, and the derived projection from internal/derive) and
// returns one Entry per assertion with an outcome, a reason code and
// structured evidence. It starts no sandbox, reads no file and makes
// no network call, so every branch is reachable from a table-driven
// test.
//
// Issue #291 (criterion M2-X6) adds, in agreement.go, shape.go,
// unverified.go and matrix.go: the structured CDX-W-DERIVED-MISMATCH
// diagnostic for every observed-versus-derived disagreement, the
// committed allowlist of explained divergences and CheckReport (the
// check that fails a report holding an unexplained one), the catalog of
// unverified semantics, the matrix cell rule (an inconclusive result is
// never "not visible") and the re-validation of assertion shapes. See
// docs/design/m2-x6-agreement.md.
//
// The decision rules come from SPEC-cdx-v0.3.md section 5:
//
//   - rule 1 (observed is the oracle; absence needs agreement of
//     observed and derived),
//   - rule 2 (not_visible passes only on a complete read window of a
//     confirmed commit; every read failure is inconclusive),
//   - rule 5 (inconclusive fails CI: there is no warn or skip mode,
//     and an evaluation that checked nothing is inconclusive), and
//   - rule 6 (an assertion whose target node is affected by a
//     not-yet-verified semantic, C-05 to C-08, is inconclusive with
//     reason UNVERIFIED-SEMANTICS:<case>),
//
// plus the section 6 definitions of authorizers and fails. The design
// note docs/design/m2-x3-evaluators.md holds the expected-result
// oracle table, written from the SPEC before this code, that
// evaluate_oracle_test.go implements row by row, and the guard
// mutation tests that prove each fail-closed guard is needed.
//
// Evaluate is fail closed in two ways. Evidence that is malformed
// (an unknown status word, a derived node without a template, a
// verified-case list that claims more than C-05) is refused with
// ErrInvalidEvidence and no partial result, because it is a caller
// bug, not a claim about the ledger. Evidence that is well formed but
// insufficient to decide (a read that stopped early, a derived view
// that is missing, a template that cannot be told apart) gives the
// outcome "inconclusive", never "pass".
package evaluate

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// ErrInvalidEvidence is returned by Evaluate when its input breaks a
// rule of the evidence contract (see the design note, section 4). The
// error names the offending step or party only by its position, so no
// ledger- or scenario-supplied text is echoed. The result is empty.
var ErrInvalidEvidence = errors.New("evaluate: invalid evidence")

// StepStatus says what happened to a step on the ledger.
type StepStatus string

// The step statuses. Any other value is refused.
const (
	// StepCommitted: the step's command was accepted and committed.
	StepCommitted StepStatus = "committed"
	// StepRejected: the ledger evaluated the command and rejected it,
	// so nothing was committed.
	StepRejected StepStatus = "rejected"
	// StepNotRun: the step did not run, or its outcome could not be
	// read (skipped after an earlier stop, interrupted, timed out).
	StepNotRun StepStatus = "not_run"
)

// ReadStatus is how one party's read of a step's offset window ended.
// The values other than ReadComplete are the SPEC section 5 rule 2
// branches that make an absence claim inconclusive.
type ReadStatus string

// The read statuses. Any other value is refused.
const (
	// ReadComplete: the stream reached the window's "after" offset
	// (rule 2 (d)) with no error.
	ReadComplete ReadStatus = "complete"
	// ReadPermissionDenied: the ledger answered PERMISSION_DENIED.
	ReadPermissionDenied ReadStatus = "permission_denied"
	// ReadUnauthenticated: the ledger answered UNAUTHENTICATED.
	ReadUnauthenticated ReadStatus = "unauthenticated"
	// ReadTimeout: the read did not finish in time.
	ReadTimeout ReadStatus = "timeout"
	// ReadStreamError: the stream broke with any other error.
	ReadStreamError ReadStatus = "stream_error"
	// ReadPruned: the ledger was pruned past the window's "before".
	ReadPruned ReadStatus = "pruned"
	// ReadNotReachedAfter: the stream ended without an event or an
	// offset checkpoint at or past the window's "after" offset.
	ReadNotReachedAfter ReadStatus = "not_reached_after"
)

// readStatuses is the closed list of ReadStatus values, used by the
// evidence check.
var readStatuses = []ReadStatus{ReadComplete, ReadPermissionDenied, ReadUnauthenticated, ReadTimeout, ReadStreamError, ReadPruned, ReadNotReachedAfter}

// Template names the template of an observed event or a derived node.
type Template struct {
	// ID is the ledger template id: "<package id>:Module:Entity" or
	// "#<package name>:Module:Entity". artifact.ShortTemplate must
	// accept it for a derived node; an observed event whose id it does
	// not accept counts as an event of unknown template (ambiguous).
	ID string
	// PackageName is the event's package name when the ledger sent one
	// (JSON Ledger API v2 events carry packageName). It is only needed
	// to match an assertion written "#<package name>:Module:Entity"
	// against an id written with a package id.
	PackageName string
}

// PartyRead is one party's observed read of a step's window.
type PartyRead struct {
	// Status is how the read ended.
	Status ReadStatus
	// Events lists the template of every event the party's stream
	// returned in the window (created and exercised events). Order and
	// repeats do not matter.
	Events []Template
}

// RootAction is one root node of the committed transaction of a step,
// as the committed LEDGER_EFFECTS tree reports it (Spike B).
type RootAction struct {
	// Kind is derive.KindCreate or derive.KindExercise; any other kind
	// is refused (a command's root is always one of the two).
	Kind derive.Kind
	// Signatories are the created contract's signatories (a create).
	Signatories []string
	// ActingParties are the exercise's acting parties, the authority
	// the controllers used (an exercise).
	ActingParties []string
	// Interface says the root exercise went through an interface
	// (SPEC rule 6: C-06).
	Interface bool
}

// Derived is the derived projection of a step: the derive engine's
// result plus the template of every node, which the engine does not
// carry.
type Derived struct {
	// Result is derive.Derive's result for the step's transaction.
	Result derive.Result
	// Templates maps a node id to its template. Every node except a
	// rollback node (which has no template) must have an entry.
	Templates map[string]Template
	// KeyFetches lists the templates of committed Fetch nodes resolved
	// by key (fetchByKey). The comparison tree drops every fetch node
	// (decision D-3), so these are carried beside it. Each entry adds
	// C-07 to assertions on its template and adds no witness. Fetches
	// inside a rollback are not listed.
	KeyFetches []Template
	// Fetches lists every committed Fetch node (by contract id or by
	// key) of the step, with its template and the parties that witness
	// it (its informees, signatories and acting parties, plus parties
	// that witness it through an ancestor). The comparison tree drops
	// every fetch node (decision D-3) because LEDGER_EFFECTS never
	// carries fetch events. These entries add no witness to the derived
	// view, so visible assertions and agreement diagnostics are
	// unchanged; they only decide an absence claim (not_visible, never,
	// and a matrix cell) for a party that witnesses the fetch. When the
	// tree proves that witness, the absence claim fails
	// MODEL-PROVEN-PRESENT. When the proof is incomplete, the claim
	// stays inconclusive DERIVED-MISMATCH. Fetches inside a rollback
	// are not listed.
	Fetches []FetchWitness
}

// FetchWitness is one committed Fetch node carried beside the
// comparison tree.
type FetchWitness struct {
	// Template is the fetched contract's template.
	Template Template
	// Witnesses are the fetch's witnesses: signatories and acting
	// parties, plus parties that witness it through an ancestor.
	// They come from the prepared transaction tree, never from an
	// assertion.
	Witnesses []string
	// ViaAncestor are the witnesses that are not informees of the
	// fetch itself: parties that witness it only through an ancestor.
	ViaAncestor []string
	// Incomplete is true when the fetch node still carries an
	// unverified case (C-06 or C-07), or when its witness list could
	// not be read. The tree then does not prove who witnesses the
	// fetch, so an absence claim stays inconclusive.
	Incomplete bool
	// IncompleteCases lists why the fetch is Incomplete. fetchWitnessProof
	// trusts the witness list of an Incomplete fetch only when this list
	// is non-empty and every case in it is a verified case (C-05). An
	// empty list, a C-07 case, or any other unverified or unknown case
	// leaves every party inconclusive.
	IncompleteCases []string
}

// StepEvidence is everything Evaluate knows about one step.
type StepEvidence struct {
	// Status is the step's ledger outcome.
	Status StepStatus
	// RejectCategory is, for a rejected step, the category of the
	// ledger error (one of scenario.FailCategories), or "" when the
	// error code could not be mapped to one. It must be "" otherwise.
	RejectCategory string
	// CommitConfirmed is rule 2 (b): the acting user's completion
	// carried the committed update id.
	CommitConfirmed bool
	// Reads maps a symbolic party name to that party's read. A party
	// with no entry was not read (inconclusive for an absence claim).
	Reads map[string]PartyRead
	// Roots are the committed root actions; nil means the committed
	// tree could not be read.
	Roots []RootAction
	// Derived is the derived projection; nil means it is unavailable
	// (no derived tree for this step).
	Derived *Derived
}

// Step is one scenario step with its assertions and its evidence.
type Step struct {
	// ID is the scenario step id; it must be non-empty and unique.
	ID string
	// Expect is the step's assertions, as the scenario loader stored
	// them; nil means the step has none.
	Expect *scenario.Expect
	// Evidence is what happened.
	Evidence StepEvidence
}

// Input is one scenario run to evaluate.
type Input struct {
	// Steps are the scenario steps in file order.
	Steps []Step
	// Invariants are the scenario's top-level invariants.
	Invariants []scenario.Invariant
	// VerifiedCases lists the SPEC rule 6 cases whose corpus case has
	// passed on the pinned SDK. Only "C-05" may appear: C-06, C-07 and
	// C-08 are deferred to product v0.2 and stay unverified in
	// v0.1.0 by SPEC, so listing one is refused.
	VerifiedCases []string
	// Case is the corpus case id of the run ("C-03"), or "" for a run
	// outside the corpus. It is part of the key that matches a
	// diagnostic to the allowlist, so a run with no Case can never have
	// an explained divergence (issue #291).
	Case string
	// Divergences is the allowlist of explained observed-versus-derived
	// divergences. The zero value is empty and explains nothing; the
	// corpus runner passes Committed().
	Divergences Allowlist
}

// Entry is the result of one assertion.
type Entry struct {
	// ID names the assertion; see the design note, section 3.
	ID string
	// Outcome is pass, fail or inconclusive.
	Outcome exitcode.Outcome
	// Reason is empty on a pass and a reason code otherwise.
	Reason string
	// Evidence is what the decision was based on. Values are strings,
	// booleans and string slices only, so it encodes deterministically.
	Evidence map[string]any
	// Diagnostics are the CDX-W-DERIVED-MISMATCH diagnostics of this
	// assertion (SPEC section 5, rule 1). The same values are in
	// Evidence["diagnostics"] as plain maps, so they reach the report.
	// Nil when observed and derived agree or cannot be compared.
	Diagnostics []Diagnostic
}

// Result is the evaluation of a whole run.
type Result struct {
	// Entries are the assertion results: steps in order, and in each
	// step visible, not_visible, authorizers, fails; then invariants.
	Entries []Entry
}

// Outcomes returns the outcome of every entry, in order.
func (r Result) Outcomes() []exitcode.Outcome {
	out := make([]exitcode.Outcome, len(r.Entries))
	for i, e := range r.Entries {
		out[i] = e.Outcome
	}
	return out
}

// Code is the exit code of the evaluation: exitcode.FromOutcomes of
// Outcomes, so any fail is 1, else any inconclusive is 6, else 0 only
// when at least one assertion passed; no assertion at all is 6
// (issue #139). There is no way to downgrade inconclusive (rule 5).
func (r Result) Code() exitcode.Code { return exitcode.FromOutcomes(r.Outcomes()) }

// Diagnostics returns the CDX-W-DERIVED-MISMATCH diagnostics of every
// entry, in entry order.
func (r Result) Diagnostics() []Diagnostic {
	var out []Diagnostic
	for _, e := range r.Entries {
		out = append(out, e.Diagnostics...)
	}
	return out
}

// Unexplained returns the diagnostics that the run's allowlist does not
// explain. M2 requires this to be empty for every corpus run (issue
// #291); CheckReport enforces it on finished reports. It does not
// change Code: SPEC rule 1 decides each assertion's outcome from the
// two sources, and the disagreement is reported next to it.
func (r Result) Unexplained() []Diagnostic {
	var out []Diagnostic
	for _, d := range r.Diagnostics() {
		if !d.Explained() {
			out = append(out, d)
		}
	}
	return out
}

// Assertions returns the entries as Report v1 assertions[] values.
func (r Result) Assertions() []artifact.Assertion {
	out := make([]artifact.Assertion, len(r.Entries))
	for i, e := range r.Entries {
		out[i] = artifact.Assertion{ID: e.ID, Outcome: string(e.Outcome), Reason: e.Reason, Evidence: e.Evidence}
	}
	return out
}

// Reason codes. Each one is documented in the design note, section 3.
const (
	ReasonStepNotRun         = "STEP-NOT-RUN"
	ReasonStepRejected       = "STEP-REJECTED"
	ReasonStepCommitted      = "STEP-COMMITTED"
	ReasonDerivedUnavailable = "DERIVED-UNAVAILABLE"
	ReasonDerivedMismatch    = "DERIVED-MISMATCH"
	ReasonAmbiguousTemplate  = "AMBIGUOUS-TEMPLATE"
	ReasonIncompleteRead     = "INCOMPLETE-READ"
	ReasonUnconfirmedCommit  = "UNCONFIRMED-COMMIT"
	ReasonUnverified         = "UNVERIFIED-SEMANTICS"
	ReasonObservedAbsent     = "OBSERVED-ABSENT"
	ReasonObservedPresent    = "OBSERVED-PRESENT"
	// ReasonModelProvenPresent is a failed absence claim: the prepared
	// transaction tree proves that the party witnesses a committed
	// fetch of the template. It does not say that the party's read
	// held an event. LEDGER_EFFECTS carries no fetch event.
	ReasonModelProvenPresent = "MODEL-PROVEN-PRESENT"
	ReasonOutcomeUnread      = "OUTCOME-UNREAD"
	ReasonAuthorizers        = "AUTHORIZERS-MISMATCH"
	ReasonCategoryUnknown    = "CATEGORY-UNKNOWN"
	ReasonCategoryMismatch   = "CATEGORY-MISMATCH"
	ReasonNoEvidence         = "NO-EVIDENCE"
)

// caseDivulgence is the SPEC rule 6 case for a party that witnesses a
// node only via an ancestor (divulgence), gated by corpus case C-05.
const caseDivulgence = "C-05"

// config switches the fail-closed guards. Production always uses
// fullGuards; the guard mutation tests switch one guard off at a time
// and require an oracle row to fail, which proves the guard is needed.
type config struct {
	// completeness applies rule 2: an absence claim needs a complete
	// read of a confirmed commit.
	completeness bool
	// derived applies rule 1 agreement: an absence claim needs a
	// derived view that says non-witness.
	derived bool
	// unverified applies rule 6.
	unverified bool
	// packages makes a "#<package name>:" assertion compare package
	// names, not only Module:Entity.
	packages bool
	// agreement records a CDX-W-DERIVED-MISMATCH diagnostic for every
	// comparable observed-versus-derived disagreement (rule 1).
	agreement bool
	// skipUnverified keeps nodes affected by an open unverified case
	// (C-05 to C-08) out of the agreement comparison.
	skipUnverified bool
	// explain consults the allowlist; with it off every diagnostic would
	// count as explained.
	explain bool
	// shape re-validates the shape of the assertions and of the derived
	// view (design note m2-x6-agreement.md, section 5).
	shape bool
}

var fullGuards = config{completeness: true, derived: true, unverified: true, packages: true,
	agreement: true, skipUnverified: true, explain: true, shape: true}

// Evaluate checks in and returns one Entry per assertion, or
// ErrInvalidEvidence and an empty Result.
func Evaluate(in Input) (Result, error) { return evaluate(in, fullGuards) }

func evaluate(in Input, cfg config) (Result, error) {
	if err := checkInput(in, cfg); err != nil {
		return Result{}, err
	}
	e := evaluator{cfg: cfg, verified: map[string]bool{}, caseID: in.Case, allow: in.Divergences}
	for _, c := range in.VerifiedCases {
		e.verified[c] = true
	}
	var out []Entry
	for _, st := range in.Steps {
		if st.Expect == nil {
			continue
		}
		for _, pt := range st.Expect.Visible {
			for _, t := range pt.Templates {
				ent := e.visible(st, pt.Party, t)
				e.attach(&ent, e.stepDiagnostics(st, pt.Party, t))
				out = append(out, ent)
			}
		}
		for _, pt := range st.Expect.NotVisible {
			for _, t := range pt.Templates {
				id := fmt.Sprintf("%s.expect.not_visible[%s][%s]", st.ID, pt.Party, t)
				o, reason, ev := e.absent(st.Evidence, pt.Party, t)
				ent := Entry{ID: id, Outcome: o, Reason: reason, Evidence: ev}
				e.attach(&ent, e.stepDiagnostics(st, pt.Party, t))
				out = append(out, ent)
			}
		}
		if st.Expect.Authorizers != nil {
			out = append(out, e.authorizers(st, *st.Expect.Authorizers))
		}
		if st.Expect.Fails != nil {
			out = append(out, e.fails(st, *st.Expect.Fails))
		}
	}
	for n, inv := range in.Invariants {
		if inv.Never != nil {
			ent := e.never(n, *inv.Never, in.Steps)
			var ds []Diagnostic
			for _, st := range in.Steps {
				ds = append(ds, e.stepDiagnostics(st, inv.Never.Party, inv.Never.Sees)...)
			}
			e.attach(&ent, ds)
			out = append(out, ent)
		}
	}
	return Result{Entries: out}, nil
}

// evaluator holds the configuration of one evaluation.
type evaluator struct {
	cfg      config
	verified map[string]bool
	// caseID and allow come from Input.Case and Input.Divergences; they
	// only decide whether a diagnostic is explained.
	caseID string
	allow  Allowlist
}

// stepDiagnostics returns the agreement diagnostic of (party, ref) at
// step st, as a list of zero or one values, for attach.
func (e evaluator) stepDiagnostics(st Step, party, ref string) []Diagnostic {
	if d, ok := e.agreement(st.ID, st.Evidence, party, ref); ok {
		return []Diagnostic{d}
	}
	return nil
}

func pass(ev map[string]any) (exitcode.Outcome, string, map[string]any) {
	return exitcode.OutcomePass, "", ev
}

func fail(reason string, ev map[string]any) (exitcode.Outcome, string, map[string]any) {
	return exitcode.OutcomeFail, reason, ev
}

func inconclusive(reason string, ev map[string]any) (exitcode.Outcome, string, map[string]any) {
	return exitcode.OutcomeInconclusive, reason, ev
}

// visible decides one (party, template) pair of a visible assertion
// (SPEC rule 1, first row): observed presence passes; observed absence
// fails only when the read is complete and derived agrees the party is
// not a witness; everything else is inconclusive. Rule 6 is applied
// before presence, so a pass is never given on an unverified node.
func (e evaluator) visible(st Step, party, ref string) Entry {
	id := fmt.Sprintf("%s.expect.visible[%s][%s]", st.ID, party, ref)
	ev := st.Evidence
	ent := func(o exitcode.Outcome, r string, m map[string]any) Entry {
		return Entry{ID: id, Outcome: o, Reason: r, Evidence: m}
	}
	m := map[string]any{"party": party, "template": ref, "step": string(ev.Status)}
	switch ev.Status {
	case StepNotRun:
		return ent(inconclusive(ReasonStepNotRun, m))
	case StepRejected:
		return ent(fail(ReasonStepRejected, m))
	}
	dv := e.derivedView(ev.Derived, party, ref)
	m["derived"] = dv.state
	if dv.state == derivedUnavailable {
		return ent(inconclusive(ReasonDerivedUnavailable, m))
	}
	if dv.state == derivedAmbiguous {
		return ent(inconclusive(ReasonAmbiguousTemplate, m))
	}
	if r, ok := e.unverifiedReason(dv, m); ok {
		return ent(inconclusive(r, m))
	}
	ov := e.observedView(ev, party, ref)
	m["observed"], m["read"] = ov.state, ov.read
	switch ov.state {
	case observedPresent:
		return ent(pass(m))
	case observedAmbiguous:
		return ent(inconclusive(ReasonAmbiguousTemplate, m))
	}
	if r, ok := e.incomplete(ev, ov); ok {
		return ent(inconclusive(r, m))
	}
	if dv.state == derivedWitness {
		return ent(inconclusive(ReasonDerivedMismatch, m))
	}
	return ent(fail(ReasonObservedAbsent, m))
}

// absent decides one (party, template) pair of a not_visible assertion
// or of one step of a never invariant (SPEC rules 1 and 2). Observed
// presence fails at once: it is a real leak, and a fail can never be
// mistaken for a pass, so it is reported even on an unverified node.
// A pass needs every guard: a definite non-match in a complete read of
// a confirmed commit, a derived view that says non-witness, and no
// unverified semantic on any node of the template.
func (e evaluator) absent(ev StepEvidence, party, ref string) (exitcode.Outcome, string, map[string]any) {
	m := map[string]any{"party": party, "template": ref, "step": string(ev.Status)}
	switch ev.Status {
	case StepNotRun:
		return inconclusive(ReasonStepNotRun, m)
	case StepRejected:
		return inconclusive(ReasonStepRejected, m)
	}
	ov := e.observedView(ev, party, ref)
	m["observed"], m["read"] = ov.state, ov.read
	if ov.state == observedPresent {
		return fail(ReasonObservedPresent, m)
	}
	dv := e.derivedView(ev.Derived, party, ref)
	m["derived"] = dv.state
	if e.cfg.derived {
		if dv.state == derivedUnavailable {
			return inconclusive(ReasonDerivedUnavailable, m)
		}
		if dv.state == derivedAmbiguous {
			return inconclusive(ReasonAmbiguousTemplate, m)
		}
	}
	if r, ok := e.unverifiedReason(dv, m); ok {
		return inconclusive(r, m)
	}
	switch e.fetchWitnessProof(ev.Derived, party, ref) {
	case fetchProofProven:
		// The prepared tree proves that the party witnesses a committed
		// fetch of this template: the fetched contract's signatories,
		// the fetch's acting parties, or a party that witnesses the
		// fetch through an ancestor. Under the ledger model the party
		// is informed of the fetch, so an absence claim is false.
		// The reason does not claim that the read held an event.
		// Observed presence was already reported above. An open
		// unverified case was already reported above, so C-05, C-06
		// and C-07 keep their precedence.
		m["derived"] = derivedWitness
		m["fetchWitness"] = true
		return fail(ReasonModelProvenPresent, m)
	case fetchProofIncomplete:
		// The tree does not prove the witness set of the fetch, so the
		// absence claim stays inconclusive and never passes.
		m["derived"] = derivedWitness
		m["fetchWitness"] = true
		return inconclusive(ReasonDerivedMismatch, m)
	case fetchProofAncestorUnverified:
		// The party witnesses the fetch only through an ancestor, and
		// divulgence (C-05) is not verified. Keep the C-05 reason.
		m["unverified"] = []string{caseDivulgence}
		m["fetchWitness"] = true
		return inconclusive(ReasonUnverified+":"+caseDivulgence, m)
	}
	if ov.state == observedAmbiguous {
		return inconclusive(ReasonAmbiguousTemplate, m)
	}
	if r, ok := e.incomplete(ev, ov); ok {
		return inconclusive(r, m)
	}
	if e.cfg.derived && dv.state == derivedWitness {
		return inconclusive(ReasonDerivedMismatch, m)
	}
	return pass(m)
}

// never evaluates invariant n over every step. A rejected step commits
// nothing and is skipped; a step that did not run makes the invariant
// inconclusive; a committed step is judged like a not_visible pair.
// The first fail wins, then the first inconclusive; a pass needs at
// least one committed step, because a run that committed nothing
// proved nothing (rule 5, issue #139).
func (e evaluator) never(n int, nv scenario.Never, steps []Step) Entry {
	id := fmt.Sprintf("invariants[%d].never", n)
	var firstInc *Entry
	checked := 0
	for _, st := range steps {
		if st.Evidence.Status == StepRejected {
			continue
		}
		o, r, m := e.absent(st.Evidence, nv.Party, nv.Sees)
		m["stepId"] = st.ID
		ent := Entry{ID: id, Outcome: o, Reason: r, Evidence: m}
		switch o {
		case exitcode.OutcomeFail:
			return ent
		case exitcode.OutcomeInconclusive:
			if firstInc == nil {
				firstInc = &ent
			}
		default:
			checked++
		}
	}
	if firstInc != nil {
		return *firstInc
	}
	m := map[string]any{"party": nv.Party, "template": nv.Sees}
	if checked == 0 {
		return Entry{ID: id, Outcome: exitcode.OutcomeInconclusive, Reason: ReasonNoEvidence, Evidence: m}
	}
	return Entry{ID: id, Outcome: exitcode.OutcomePass, Evidence: m}
}

// authorizers decides an authorizers assertion (SPEC section 6 and
// Spike B): the root authorizer set is the union, over the committed
// root actions, of a create's signatories and an exercise's acting
// parties. exactly needs set equality; includes needs a superset.
func (e evaluator) authorizers(st Step, a scenario.Authorizers) Entry {
	id := st.ID + ".expect.authorizers"
	ev := st.Evidence
	m := map[string]any{"step": string(ev.Status)}
	ent := func(o exitcode.Outcome, r string, m map[string]any) Entry {
		return Entry{ID: id, Outcome: o, Reason: r, Evidence: m}
	}
	switch ev.Status {
	case StepNotRun:
		return ent(inconclusive(ReasonStepNotRun, m))
	case StepRejected:
		return ent(fail(ReasonStepRejected, m))
	}
	if ev.Roots == nil {
		return ent(inconclusive(ReasonOutcomeUnread, m))
	}
	set := map[string]bool{}
	for _, r := range ev.Roots {
		// A root interface exercise has the same authorizers as a
		// template exercise: its acting parties, which the prepared
		// tree records. It is not held at C-06.
		parties := r.Signatories
		if r.Kind == derive.KindExercise {
			parties = r.ActingParties
		}
		for _, p := range parties {
			set[p] = true
		}
	}
	got := sortedKeys(set)
	m["observed"] = got
	if len(a.Exactly) > 0 {
		want := slices.Clone(a.Exactly)
		slices.Sort(want)
		m["exactly"] = want
		if slices.Equal(got, want) {
			return ent(pass(m))
		}
		return ent(fail(ReasonAuthorizers, m))
	}
	want := slices.Clone(a.Includes)
	slices.Sort(want)
	m["includes"] = want
	for _, p := range want {
		if !set[p] {
			return ent(fail(ReasonAuthorizers, m))
		}
	}
	return ent(pass(m))
}

// fails decides a fails assertion: the step must be rejected with the
// named category.
func (e evaluator) fails(st Step, f scenario.FailsExpect) Entry {
	id := st.ID + ".expect.fails"
	ev := st.Evidence
	m := map[string]any{"step": string(ev.Status), "category": f.Category}
	ent := func(o exitcode.Outcome, r string, m map[string]any) Entry {
		return Entry{ID: id, Outcome: o, Reason: r, Evidence: m}
	}
	switch ev.Status {
	case StepCommitted:
		return ent(fail(ReasonStepCommitted, m))
	case StepNotRun:
		return ent(inconclusive(ReasonStepNotRun, m))
	}
	m["rejectedAs"] = ev.RejectCategory
	switch ev.RejectCategory {
	case "":
		return ent(inconclusive(ReasonCategoryUnknown, m))
	case f.Category:
		return ent(pass(m))
	}
	return ent(fail(ReasonCategoryMismatch, m))
}

// The states of an observed view.
const (
	observedPresent   = "present"
	observedAbsent    = "absent"
	observedAmbiguous = "ambiguous"
	observedUnread    = "unread"
)

// observedView is what one party's read says about one template.
type observedView struct {
	// state is one of the observed* constants.
	state string
	// read is the read status, or "none" when the party was not read.
	read string
}

// observedView looks for ref in the party's read. A definite match is
// "present" whatever the read status, because an event that was
// returned was seen; otherwise a match that cannot be decided is
// "ambiguous", no read at all is "unread", and the rest is "absent".
func (e evaluator) observedView(ev StepEvidence, party, ref string) observedView {
	r, ok := ev.Reads[party]
	if !ok {
		return observedView{state: observedUnread, read: "none"}
	}
	state := observedAbsent
	for _, t := range r.Events {
		switch e.match(ref, t) {
		case matchYes:
			return observedView{state: observedPresent, read: string(r.Status)}
		case matchUnknown:
			state = observedAmbiguous
		}
	}
	return observedView{state: state, read: string(r.Status)}
}

// incomplete applies rule 2 to an absence: the party must have been
// read, the read must be complete, and the commit confirmed. It
// returns the reason when the absence cannot be trusted.
func (e evaluator) incomplete(ev StepEvidence, ov observedView) (string, bool) {
	if !e.cfg.completeness {
		return "", false
	}
	if ov.state == observedUnread {
		return ReasonIncompleteRead + ":NO_READ", true
	}
	if ov.read != string(ReadComplete) {
		return ReasonIncompleteRead + ":" + strings.ToUpper(ov.read), true
	}
	if !ev.CommitConfirmed {
		return ReasonUnconfirmedCommit, true
	}
	return "", false
}

// The states of a derived view.
const (
	derivedWitness     = "witness"
	derivedNonWitness  = "non-witness"
	derivedUnavailable = "unavailable"
	derivedAmbiguous   = "ambiguous"
)

// derivedView is what the derived projection says about one party and
// one template.
type derivedView struct {
	// state is one of the derived* constants.
	state string
	// cases are the rule 6 cases on any committed node of the
	// template, plus C-05 when the party witnesses such a node only
	// via an ancestor.
	cases []string
	// agreementCases are the cases that exclude this view from the
	// observed-versus-derived agreement comparison. They are the same as
	// cases except for the C-07 marks that come only from Fetch or
	// Exercise nodes resolved by key: those nodes were compared before
	// they were marked C-07, and their mismatch diagnostics are kept.
	// A committed query_by_key on the same template still excludes it.
	agreementCases []string
}

// derivedView finds every node of template ref and collects whether
// the party witnesses one and which unverified cases affect them.
func (e evaluator) derivedView(d *Derived, party, ref string) derivedView {
	if d == nil {
		return derivedView{state: derivedUnavailable}
	}
	dv := derivedView{state: derivedNonWitness}
	cases := map[string]bool{}
	agreementCases := map[string]bool{}
	for _, nr := range d.Result.Nodes {
		if nr.Kind == derive.KindRollback {
			continue
		}
		switch e.match(ref, d.Templates[nr.ID]) {
		case matchUnknown:
			return derivedView{state: derivedAmbiguous}
		case matchNo:
			continue
		}
		if slices.Contains(nr.Unverified, derive.CaseRollback) {
			// A node inside a rollback is not a committed effect, so it
			// is no evidence that the party witnessed the template in
			// this update, and its rule 6 cases (C-08, and any C-06 or
			// C-07 inherited inside the rollback) do not apply to the
			// committed nodes. It was still matched above, so an
			// unreadable template on it stays AMBIGUOUS-TEMPLATE.
			continue
		}
		for _, c := range nr.Unverified {
			cases[c] = true
			// Fetch and Exercise nodes mark C-07 only through ByKey; an
			// exercise does not pass C-07 down to its children. Keep the
			// earlier agreement comparison for these nodes only.
			if c == derive.CaseKeyLookup && nr.ByKey && (nr.Kind == derive.KindFetch || nr.Kind == derive.KindExercise) {
				continue
			}
			agreementCases[c] = true
		}
		if slices.Contains(nr.Witnesses, party) {
			dv.state = derivedWitness
		}
		if slices.Contains(nr.ViaAncestor, party) {
			cases[caseDivulgence] = true
			agreementCases[caseDivulgence] = true
		}
	}
	for _, t := range d.KeyFetches {
		switch e.match(ref, t) {
		case matchUnknown:
			return derivedView{state: derivedAmbiguous}
		case matchYes:
			cases[derive.CaseKeyLookup] = true
		}
	}
	dv.cases = sortedKeys(cases)
	dv.agreementCases = sortedKeys(agreementCases)
	return dv
}

// fetchProof is what the carried committed fetches say about an
// absence claim by one party on one template.
type fetchProof int

const (
	// fetchProofNone: no carried fetch blocks the claim.
	fetchProofNone fetchProof = iota
	// fetchProofProven: the tree proves that the party witnesses a
	// committed fetch of the template.
	fetchProofProven
	// fetchProofIncomplete: a carried fetch may witness the party, but
	// the tree does not prove it.
	fetchProofIncomplete
	// fetchProofAncestorUnverified: the only proof is an ancestor
	// witness, and divulgence (C-05) is not verified.
	fetchProofAncestorUnverified
)

// fetchWitnessesBounded reports whether the witness list of f bounds
// every party that may witness f. A fetch that is incomplete for C-07,
// for an unknown reason, or for any case this evaluator has not
// verified is not bounded, independent of KeyFetches and of the earlier
// unverified-case check in absent. An unknown template match alone does
// not remove a witness.
func (e evaluator) fetchWitnessesBounded(f FetchWitness) bool {
	if !f.Incomplete && len(f.IncompleteCases) == 0 {
		return true
	}
	if len(f.IncompleteCases) == 0 {
		return false
	}
	for _, c := range f.IncompleteCases {
		// C-05 is the only rule 6 case that can be verified.
		if c != caseDivulgence || !e.verified[c] {
			return false
		}
	}
	return true
}

// fetchWitnessProof classifies an absence claim against the committed
// fetches carried in d.Fetches. Witnesses are those of the prepared
// tree. A fetch whose witness list was read and is bounded affects only
// the parties named in that list: a party the list does not name is
// not a witness of that fetch (see fetchWitnessesBounded). A missing or
// empty witness list, or an incomplete fetch whose witness list is not
// bounded, leaves every party inconclusive. An unreadable template on a
// fetch is not a proof, so a named party stays incomplete. A proven witness wins over
// an incomplete one. An ancestor-only witness is a proof only when
// C-05 is verified.
func (e evaluator) fetchWitnessProof(d *Derived, party, ref string) fetchProof {
	if d == nil {
		return fetchProofNone
	}
	out := fetchProofNone
	for _, f := range d.Fetches {
		m := e.match(ref, f.Template)
		if m == matchNo {
			continue
		}
		if len(f.Witnesses) == 0 || !e.fetchWitnessesBounded(f) {
			// The witness list is missing or empty, or the fetch is
			// incomplete for a reason that does not establish that the
			// list is complete (for example C-07, where a non-signatory
			// maintainer may be missing). Every party on this template
			// may be a witness. None is failed, and none passes because
			// of this fetch.
			if out == fetchProofNone {
				out = fetchProofIncomplete
			}
			continue
		}
		if !slices.Contains(f.Witnesses, party) {
			// The witness list was read and is complete, and does not
			// name the party, so this fetch does not witness the party.
			// An unknown template match does not add a witness.
			continue
		}
		if f.Incomplete || len(f.IncompleteCases) > 0 || m == matchUnknown {
			// The party is named, but this fetch is not fully proven,
			// so the party stays inconclusive unless another fetch
			// proves it. The party is never failed by this fetch.
			if out == fetchProofNone {
				out = fetchProofIncomplete
			}
			continue
		}
		if slices.Contains(f.ViaAncestor, party) && !e.verified[caseDivulgence] {
			if out != fetchProofProven {
				out = fetchProofAncestorUnverified
			}
			continue
		}
		out = fetchProofProven
	}
	return out
}

// unverifiedReason applies rule 6: it returns the reason for the first
// (sorted) case that is not verified, and records every such case in
// the evidence. Only C-05 can be verified (see Input.VerifiedCases).
func (e evaluator) unverifiedReason(dv derivedView, m map[string]any) (string, bool) {
	if !e.cfg.unverified {
		return "", false
	}
	open := e.open(dv)
	if len(open) == 0 {
		return "", false
	}
	m["unverified"] = open
	return ReasonUnverified + ":" + open[0], true
}

// open returns the rule 6 cases of dv that are not verified, sorted.
// Both the rule 6 guard and the agreement comparison use it, so the two
// can never disagree about which nodes are unverified.
func (e evaluator) open(dv derivedView) []string {
	var open []string
	for _, c := range dv.cases {
		if !e.verified[c] {
			open = append(open, c)
		}
	}
	return open
}

// matchResult is the answer of match.
type matchResult int

const (
	matchNo matchResult = iota
	matchYes
	matchUnknown
)

// match compares an assertion's template reference ("Module:Entity"
// or "#<package name>:Module:Entity") with a ledger template. The
// Module:Entity parts must be equal. A package-qualified reference
// also needs the package name, taken from t.PackageName or from a
// "#<package name>:" id; when neither is known the answer is
// matchUnknown, never a guess. An id that artifact.ShortTemplate does
// not accept is matchUnknown too.
func (e evaluator) match(ref string, t Template) matchResult {
	short, ok := artifact.ShortTemplate(t.ID)
	if !ok {
		return matchUnknown
	}
	pkg, refShort := "", ref
	if strings.HasPrefix(ref, "#") {
		// The loader guarantees a colon after "#<package name>"; a
		// reference without one cannot be matched and is unknown.
		i := strings.Index(ref, ":")
		if i < 0 {
			return matchUnknown
		}
		pkg, refShort = ref[1:i], ref[i+1:]
	}
	if short != refShort {
		return matchNo
	}
	if pkg == "" || !e.cfg.packages {
		return matchYes
	}
	name := t.PackageName
	if name == "" && strings.HasPrefix(t.ID, "#") {
		name = t.ID[1:strings.Index(t.ID, ":")]
	}
	switch name {
	case "":
		return matchUnknown
	case pkg:
		return matchYes
	}
	return matchNo
}

// checkInput refuses evidence that breaks the contract of section 4
// of the design note. Errors name steps and parties by position only.
func checkInput(in Input, cfg config) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalidEvidence}, args...)...)
	}
	for i, c := range in.VerifiedCases {
		if c != caseDivulgence {
			return bad("verified case #%d: only C-05 can be verified", i)
		}
	}
	if cfg.shape {
		if err := checkShape(in); err != nil {
			return err
		}
	}
	ids := map[string]bool{}
	for i, st := range in.Steps {
		if st.ID == "" || ids[st.ID] {
			return bad("step #%d: empty or repeated id", i)
		}
		ids[st.ID] = true
		ev := st.Evidence
		switch ev.Status {
		case StepCommitted, StepNotRun:
			if ev.RejectCategory != "" {
				return bad("step #%d: a reject category on a step that was not rejected", i)
			}
		case StepRejected:
			if ev.RejectCategory != "" && !slices.Contains(scenario.FailCategories(), ev.RejectCategory) {
				return bad("step #%d: unknown reject category", i)
			}
		default:
			return bad("step #%d: unknown step status", i)
		}
		for p, r := range ev.Reads {
			if p == "" || !slices.Contains(readStatuses, r.Status) {
				return bad("step #%d: a read with an empty party or an unknown status", i)
			}
		}
		for j, r := range ev.Roots {
			if r.Kind != derive.KindCreate && r.Kind != derive.KindExercise {
				return bad("step #%d root #%d: kind is not create or exercise", i, j)
			}
		}
		if cfg.shape && ev.Status == StepCommitted && ev.Derived != nil && len(ev.Derived.Result.Nodes) == 0 {
			// A committed step always has at least one node. A derived view
			// with none would make every party a non-witness and let a
			// not_visible assertion pass on an empty view (independent security review LOW-2
			// of the PR #304 review).
			return bad("step #%d: the derived view of a committed step has no nodes", i)
		}
		if ev.Derived != nil {
			for j, nr := range ev.Derived.Result.Nodes {
				if nr.Kind == derive.KindRollback {
					continue
				}
				if _, ok := artifact.ShortTemplate(ev.Derived.Templates[nr.ID].ID); !ok {
					return bad("step #%d derived node #%d: no usable template", i, j)
				}
			}
		}
	}
	return nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
