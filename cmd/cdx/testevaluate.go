// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// This file is the runner-to-evaluator bridge of "cdx test" (issue
// #292 slice 2, criteria M2-X3 and M2-X4). The runner (internal/runner)
// records, per executed step, what the ledger said (runner.StepRecord);
// the evaluator (internal/evaluate) is pure and needs, per step, an
// evaluate.StepEvidence. evaluateInto builds that evidence, runs
// evaluate.Evaluate and appends one Report v1 assertion (and one JUnit
// case) per scenario assertion. The design note is
// docs/design/m2-test-runner-corpus.md (sections 2 and 7); every rule
// below cites the decision it implements.
//
// Per step the evidence is:
//
//   - Status: committed (the submit returned an update), rejected (the
//     ledger evaluated and refused it, runner isRejection), or not_run
//     (no record: the step was skipped after a stop; or it failed
//     without a ledger decision).
//   - RejectCategory: the scenario fails category of the Canton error
//     code (categoryOfCode); an unmapped code is "" (CATEGORY-UNKNOWN,
//     inconclusive), never a guess.
//   - CommitConfirmed: evaluate.CommitConfirmed(update id) (rule 2 (b)).
//   - Reads: evaluate.PartyReadsFromObserve over the step's observed
//     projections, or over the inconclusive read error (rule 2).
//   - Roots: the committed root actions, built from the committed
//     LEDGER_EFFECTS events of the submit response (Spike B), for the
//     authorizers assertion.
//   - Derived: built from the step's decoded PREPARED transaction
//     (runner.StepRecord.Prepare, M3 S10, issue #313; design note
//     docs/design/m3-s10-steps-derived.md) by
//     internal/derive/fromprepared, using only declared proto fields
//     (signatories, stakeholders, acting_parties, choice_observers, key
//     maintainers). The prepared tree must first map node by node onto
//     the committed events (a deterministic ordering rule); otherwise the
//     step has no derived view and gets the inconclusive assertion
//     "<step>.derived". This replaced, in S10, the M2 decisions D-1
//     (choice observers inferred from observation, independent security review M2 finding
//     F1) and D-2 (stakeholders learnt from an earlier created event).
//     Fetch nodes stay out of the tree the evaluator compares with the
//     observed reads, because LEDGER_EFFECTS never carries them (D-3,
//     kept); they are part of the steps[].derived report value.
//
// Party ids are mapped to the scenario's symbolic names (the inverse of
// report.parties) because assertions name symbolic parties.

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/derive/fromprepared"
	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/observe"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// runnerScenario is doc.ToRunnerWithDARs plus the expected-failure flag:
// a step whose expect block holds a fails assertion is marked Fails, so
// the runner treats its rejection as expected (the "<step>.fails" case
// passes and the run continues) and the evaluator then checks the
// category. Without this a rejected step would fail the run before its
// category could be read.
func runnerScenario(doc scenario.Document, dars []scenario.DAR) runner.Scenario {
	sc := doc.ToRunnerWithDARs(dars)
	for i := range sc.Steps {
		if i < len(doc.Steps) && doc.Steps[i].Expect != nil && doc.Steps[i].Expect.Fails != nil {
			sc.Steps[i].Fails = true
		}
	}
	return sc
}

// hasAssertions reports whether doc holds any expect block or invariant.
func hasAssertions(doc scenario.Document) bool {
	if len(doc.Invariants) > 0 {
		return true
	}
	for _, st := range doc.Steps {
		if st.Expect != nil {
			return true
		}
	}
	return false
}

// errEvaluate is the exit 10 line for evidence the evaluator refused:
// the evidence is built by cdx itself, so a refusal is a cdx bug.
var errEvaluate = errors.New("internal error: the assertion evaluator refused the run's evidence; this is a bug in cdx")

// evaluateInto evaluates doc's assertions against rep and appends the
// results to rep.Document.Assertions and rep.Suite.Cases. A document
// without assertions is not touched, so every report without
// assertions stays byte-identical. The error is errEvaluate (wrapping
// nothing from the ledger) when the evidence or the allowlist is
// refused.
func evaluateInto(doc scenario.Document, rep *runner.Report) error {
	if rep == nil || !hasAssertions(doc) {
		return nil
	}
	in, err := buildInput(doc, rep, evidenceFull)
	if err != nil {
		return err
	}
	res, err := evaluate.Evaluate(in)
	if err != nil {
		return errEvaluate
	}
	for _, e := range res.Entries {
		rep.Suite.Cases = append(rep.Suite.Cases, junit.Case{Name: e.ID, Classname: doc.Name, Outcome: e.Outcome, Reason: e.Reason})
	}
	rep.Document.Assertions = append(rep.Document.Assertions, res.Assertions()...)
	return nil
}

// evidenceConfig switches parts of the evidence builder for the guard
// mutation tests (testevaluate_test.go). Production always uses
// evidenceFull.
type evidenceConfig struct {
	// preparedChoiceObservers takes each exercise's choice observers from
	// the prepared transaction's declared choice_observers field (M3 S10).
	// With it off every exercise is built without choice observers: the
	// "remove the prepared-tree choice-observer source" twin that issue
	// #313 requires to make a test fail (TestPreparedChoiceObserverSourceIsNeeded).
	preparedChoiceObservers bool
}

// evidenceFull is the production configuration.
var evidenceFull = evidenceConfig{preparedChoiceObservers: true}

// reasonDerivedUnmapped is the reason of the "<step>.derived" assertion
// when the step's prepared transaction does not map onto its committed
// events (design note m3-s10-steps-derived.md section 4), or when the
// prepare was refused while the submit committed. The assertion is
// inconclusive, so the run exits 6, never 0.
const reasonDerivedUnmapped = "DERIVED-UNMAPPED"

// corpusNameRe reads the corpus case id from a scenario name such as
// "c03-nested-create" (Input.Case "C-03").
var corpusNameRe = regexp.MustCompile(`^c(\d\d)-`)

// caseOf returns the corpus case id of a scenario name, or "".
func caseOf(name string) string {
	if m := corpusNameRe.FindStringSubmatch(name); m != nil {
		return "C-" + m[1]
	}
	return ""
}

// verifiedRule6Cases lists the SPEC section 5 rule 6 cases whose corpus
// case is committed and passes on the pinned SDK, and which the
// evaluator may therefore treat as verified (evaluate.Input.VerifiedCases).
// Only C-05 can ever be listed (C-06 to C-08 are deferred to product
// v0.2 and are refused). C-05 is listed because corpus/c05-divulgence
// is committed and passes in ./ci.sh corpus-golden (Spike C, PR #309);
// if that case ever regresses, corpus-golden fails on the same commit.
// Before this list was wired, cmd/cdx never set VerifiedCases, so every
// divulgence assertion stayed "inconclusive UNVERIFIED-SEMANTICS:C-05"
// (independent security review M2 verification finding F2). The list is a copy source:
// buildInput clones it so no caller can change it.
var verifiedRule6Cases = []string{"C-05"}

// buildInput builds the evaluator's input from doc and rep under cfg.
func buildInput(doc scenario.Document, rep *runner.Report, cfg evidenceConfig) (evaluate.Input, error) {
	allow, err := evaluate.Committed()
	if err != nil {
		return evaluate.Input{}, errEvaluate
	}
	symbols := symbolsOf(rep)
	records := make(map[string]runner.StepRecord, len(rep.Records))
	for _, r := range rep.Records {
		records[r.ID] = r
	}
	in := evaluate.Input{Invariants: doc.Invariants, Case: caseOf(doc.Name), Divergences: allow, VerifiedCases: slices.Clone(verifiedRule6Cases)}
	for _, st := range doc.Steps {
		evd, err := stepEvidence(records, st.ID, symbols, cfg)
		if err != nil {
			return evaluate.Input{}, err
		}
		in.Steps = append(in.Steps, evaluate.Step{ID: st.ID, Expect: st.Expect, Evidence: evd})
	}
	return in, nil
}

// symbolsOf maps every ledger party id of rep to its symbolic scenario
// name (the inverse of report.parties).
func symbolsOf(rep *runner.Report) map[string]string {
	symbols := make(map[string]string, len(rep.Document.Parties))
	for name, id := range rep.Document.Parties {
		symbols[id] = name
	}
	return symbols
}

// stepEvidence builds the evidence of step id.
func stepEvidence(records map[string]runner.StepRecord, id string, symbols map[string]string, cfg evidenceConfig) (evaluate.StepEvidence, error) {
	rec, ok := records[id]
	switch {
	case !ok:
		return evaluate.StepEvidence{Status: evaluate.StepNotRun}, nil
	case rec.Rejected:
		return evaluate.StepEvidence{Status: evaluate.StepRejected, RejectCategory: categoryOfCode(rec.RejectCode)}, nil
	case !rec.Committed:
		return evaluate.StepEvidence{Status: evaluate.StepNotRun}, nil
	}
	ev := evaluate.StepEvidence{Status: evaluate.StepCommitted, CommitConfirmed: evaluate.CommitConfirmed(rec.UpdateID)}
	if reads, err := readsOf(rec, symbols); err == nil {
		ev.Reads = reads
	}
	events, err := parseLedgerEvents(rec.Events)
	if err != nil {
		return ev, fmt.Errorf("%w: step %q: the committed events of the submit response do not decode", errMalformedEvents, id)
	}
	ev.Roots = rootsOf(events, symbols)
	ev.Derived = derivedOf(rec, events, symbols, cfg).eval
	return ev, nil
}

// stepDerived is the derived projection of one committed step (M3 S10).
type stepDerived struct {
	// eval is the evaluator's derived view (the comparison tree, symbolic
	// party names), or nil when the step has no derived view.
	eval *evaluate.Derived
	// report is the step's Report v1 steps[].derived value (the report
	// tree, ledger party ids), or nil.
	report *artifact.Derived
	// reason is "" when the view was built or no prepare was attempted;
	// otherwise the reason code of the inconclusive "<step>.derived"
	// assertion: reasonDerivedUnmapped or evaluate.ReasonDerivedUnavailable.
	reason string
}

// derivedOf builds the derived projection of a committed step from its
// prepared transaction (design note m3-s10-steps-derived.md, sections 2
// to 4). rec must be a committed record and events its decoded committed
// events.
//
// The table of section 2: no prepare attempted (rec.Prepare nil) gives no
// view and no reason; a prepare the participant refused although the
// submit committed is DERIVED-UNMAPPED; a prepare without a tree is
// DERIVED-UNAVAILABLE; a tree that does not map onto the committed events
// is DERIVED-UNMAPPED; a tree the derive engine refuses, or one with a
// node whose template cannot be read, is DERIVED-UNAVAILABLE.
func derivedOf(rec runner.StepRecord, events []ledgerEvent, symbols map[string]string, cfg evidenceConfig) stepDerived {
	pr := rec.Prepare
	switch {
	case pr == nil:
		return stepDerived{}
	case pr.Rejected:
		return stepDerived{reason: reasonDerivedUnmapped}
	case pr.Tree == nil:
		return stepDerived{reason: evaluate.ReasonDerivedUnavailable}
	}
	committed := committedOf(events)
	// raw is built with ledger ids for the report value; it always keeps
	// the choice observers (the mutation switch only affects the
	// evaluator's view).
	raw, err := fromprepared.Build(pr.Tree, committed, func(p string) string { return p }, fromprepared.Options{})
	if err != nil {
		return stepDerived{reason: reasonDerivedUnmapped}
	}
	repRes, err := derive.Derive(raw.Report)
	if err != nil {
		return stepDerived{reason: evaluate.ReasonDerivedUnavailable}
	}
	symTrees, err := fromprepared.Build(pr.Tree, committed, func(p string) string { return sym(symbols, p) }, fromprepared.Options{DropChoiceObservers: !cfg.preparedChoiceObservers})
	if err != nil || len(symTrees.Compare.Roots) == 0 {
		return stepDerived{reason: evaluate.ReasonDerivedUnavailable}
	}
	cmpRes, err := derive.Derive(symTrees.Compare)
	if err != nil {
		return stepDerived{reason: evaluate.ReasonDerivedUnavailable}
	}
	templates := make(map[string]evaluate.Template, len(symTrees.Templates))
	for id, t := range symTrees.Templates {
		if _, ok := artifact.ShortTemplate(t.ID); !ok {
			// A node whose template cannot be read gives no derived view
			// (inconclusive), rather than evidence the evaluator refuses.
			return stepDerived{reason: evaluate.ReasonDerivedUnavailable}
		}
		templates[id] = evaluate.Template{ID: t.ID, PackageName: t.PackageName}
	}
	// The report tree keeps fetch nodes; the comparison tree does not.
	// Carry the C-07 mark of every committed fetch by key into the
	// evaluator without adding the fetch as a witness. A rolled-back
	// fetch stays ignored, as every other rolled-back node is.
	var keyFetches []evaluate.Template
	for _, nr := range repRes.Nodes {
		if nr.Kind == derive.KindFetch && slices.Contains(nr.Unverified, derive.CaseKeyLookup) && !slices.Contains(nr.Unverified, derive.CaseRollback) {
			keyFetches = append(keyFetches, templates[nr.ID])
		}
	}
	// Every committed fetch (by contract id or by key) is carried with
	// its witnesses, so an absence claim never passes for a party that
	// witnesses the fetch. Rolled-back fetches are not committed.
	var fetches []evaluate.FetchWitness
	symRepRes, err := derive.Derive(symTrees.Report)
	if err != nil {
		return stepDerived{reason: evaluate.ReasonDerivedUnavailable}
	}
	type symFetch struct {
		witnesses   []string
		viaAncestor []string
		unverified  []string
		found       bool
	}
	symFetches := map[string]symFetch{}
	for _, nr := range symRepRes.Nodes {
		if nr.Kind == derive.KindFetch {
			symFetches[nr.ID] = symFetch{
				witnesses:   nr.Witnesses,
				viaAncestor: nr.ViaAncestor,
				unverified:  nr.Unverified,
				found:       true,
			}
		}
	}
	for _, nr := range repRes.Nodes {
		if nr.Kind == derive.KindFetch && !slices.Contains(nr.Unverified, derive.CaseRollback) {
			// Witnesses come from the symbolic report tree, because
			// assertions name symbolic parties. They are the tree's
			// witnesses, not parties named only by an assertion.
			sf, ok := symFetches[nr.ID]
			incomplete := !ok || len(sf.witnesses) == 0
			// Carry every reason into the evaluator, so fetchWitnessProof
			// can fail closed without relying on KeyFetches. Both reports
			// are consulted; a reason unknown here is unverified.
			var incompleteCases []string
			for _, cases := range [][]string{sf.unverified, nr.Unverified} {
				for _, c := range cases {
					if slices.Contains(incompleteCases, c) {
						continue
					}
					if c == derive.CaseInterface || c == derive.CaseKeyLookup || !slices.Contains(verifiedRule6Cases, c) {
						incomplete = true
						incompleteCases = append(incompleteCases, c)
					}
				}
			}
			fetches = append(fetches, evaluate.FetchWitness{
				Template:        templates[nr.ID],
				Witnesses:       slices.Clone(sf.witnesses),
				ViaAncestor:     slices.Clone(sf.viaAncestor),
				Incomplete:      incomplete,
				IncompleteCases: incompleteCases,
			})
		}
	}
	return stepDerived{eval: &evaluate.Derived{Result: cmpRes, Templates: templates, KeyFetches: keyFetches, Fetches: fetches}, report: repRes.ReportDerived()}
}

// committedOf converts the decoded committed events into the mapping
// input of internal/derive/fromprepared.
func committedOf(events []ledgerEvent) []fromprepared.Committed {
	out := make([]fromprepared.Committed, 0, len(events))
	for _, e := range events {
		out = append(out, fromprepared.Committed{Created: e.created, NodeID: e.NodeID, LastDescendantNodeID: e.LastDescendantNodeID,
			TemplateID: e.TemplateID, PackageName: e.PackageName, Choice: e.Choice, Consuming: e.Consuming, Interface: e.InterfaceID != "",
			ActingParties: e.ActingParties, Signatories: e.Signatories, Observers: e.Observers, HasStakeholders: e.hasStakeholders})
	}
	return out
}

// deriveInto fills steps[].derived of rep's report for every committed
// step whose prepared transaction maps onto its committed events, and
// appends one inconclusive "<step>.derived" assertion (and JUnit case)
// for every committed step that was prepared but has no derived view
// (M3 S10, issue #313: "any unmapped or extra node yields inconclusive
// (exit 6), never pass"). It runs for every cdx test report, with or
// without assertions. A committed step whose events do not decode is left
// to evaluateInto, which reports it as a hard error, and additionally
// gets the inconclusive "<step>.derived" assertion DERIVED-UNAVAILABLE
// when a prepare was attempted (independent security review of PR #331 LOW-1, see below).
func deriveInto(doc scenario.Document, rep *runner.Report) {
	if rep == nil {
		return
	}
	symbols := symbolsOf(rep)
	records := make(map[string]runner.StepRecord, len(rep.Records))
	for _, r := range rep.Records {
		records[r.ID] = r
	}
	for i := range rep.Document.Steps {
		st := &rep.Document.Steps[i]
		rec, ok := records[st.ID]
		if !ok || !rec.Committed || rec.Rejected {
			continue
		}
		events, err := parseLedgerEvents(rec.Events)
		if err != nil {
			// Independent security review of PR #331 LOW-1: the committed events do not decode, so
			// no derived view can be mapped onto them. This used to be a
			// silent "continue", which left the step with neither
			// steps[].derived nor an inconclusive assertion; a scenario
			// without assertions could then exit 0 with derived missing
			// (evaluateInto, which reports the same input as the hard error
			// errMalformedEvents, exit 10, runs only when the scenario has
			// assertions). Fail closed instead: when a prepare was attempted
			// for the step, append the inconclusive "<step>.derived"
			// assertion with reason DERIVED-UNAVAILABLE, exactly as for a
			// prepare that returned no tree, so the run exits 6, never 0.
			// A step for which no prepare was attempted (rec.Prepare nil)
			// keeps the section 2 rule of the design note: no view and no
			// reason, so runs without a Preparer are unchanged.
			if rec.Prepare != nil {
				id := st.ID + ".derived"
				rep.Document.Assertions = append(rep.Document.Assertions, artifact.Assertion{ID: id, Outcome: string(exitcode.OutcomeInconclusive), Reason: evaluate.ReasonDerivedUnavailable})
				rep.Suite.Cases = append(rep.Suite.Cases, junit.Case{Name: id, Classname: doc.Name, Outcome: exitcode.OutcomeInconclusive, Reason: evaluate.ReasonDerivedUnavailable})
			}
			continue
		}
		d := derivedOf(rec, events, symbols, evidenceFull)
		if d.report != nil {
			st.Derived = d.report
		}
		if d.reason != "" {
			id := st.ID + ".derived"
			rep.Document.Assertions = append(rep.Document.Assertions, artifact.Assertion{ID: id, Outcome: string(exitcode.OutcomeInconclusive), Reason: d.reason})
			rep.Suite.Cases = append(rep.Suite.Cases, junit.Case{Name: id, Classname: doc.Name, Outcome: exitcode.OutcomeInconclusive, Reason: d.reason})
		}
	}
}

// errMalformedEvents is independent security review of PR #308 LOW-1: a committed step whose
// submit response events array does not decode (for example a field of
// the wrong JSON type) is a hard error of the run's evidence (exit 10),
// not a silent "no derived view" (exit 6).
var errMalformedEvents = errors.New("the ledger's committed events are malformed")

// stakeholderFieldsPresent reports whether a created event body holds
// both a "signatories" and an "observers" key with a JSON array value
// (independent security review of PR #308 LOW-2). A body without them must not record an
// empty stakeholder set, which would let a not_visible claim derive
// "non-witness" for every party.
func stakeholderFieldsPresent(body json.RawMessage) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return false
	}
	for _, k := range []string{"signatories", "observers"} {
		v := strings.TrimSpace(string(m[k]))
		if !strings.HasPrefix(v, "[") {
			return false
		}
	}
	return true
}

// readsOf converts the step's observed projections, or its inconclusive
// read, into evaluate reads (rule 2). A step read without an observer
// (no projections and no error) has no reads.
func readsOf(rec runner.StepRecord, symbols map[string]string) (map[string]evaluate.PartyRead, error) {
	if rec.ObserveErr != nil {
		var inc *runner.InconclusiveError
		if errors.As(rec.ObserveErr, &inc) && inc != nil {
			return evaluate.PartyReadsFromObserve(symbols, nil, &observe.InconclusiveError{Reason: observe.Reason(inc.Reason), Party: inc.Party, Detail: inc.Detail, Cause: observe.Cause(inc.Cause)})
		}
		return nil, errEvaluate
	}
	if rec.Projections == nil {
		return nil, nil
	}
	projs := make([]observe.Projection, 0, len(rec.Projections))
	for _, p := range rec.Projections {
		op := observe.Projection{Party: p.Party, UserID: p.UserID}
		for _, e := range p.Events {
			op.Events = append(op.Events, observe.Event{UpdateID: e.UpdateID, Offset: e.Offset, NodeID: e.NodeID, Kind: e.Kind, Body: e.Body})
		}
		projs = append(projs, op)
	}
	return evaluate.PartyReadsFromObserve(symbols, projs, nil)
}

// ledgerEvent is one CreatedEvent or ExercisedEvent of a LEDGER_EFFECTS
// transaction, with the fields the tree needs.
type ledgerEvent struct {
	created bool
	// hasStakeholders is true for a created event whose body carries
	// both a "signatories" and an "observers" list (independent security review of PR #308
	// LOW-2): only then are its observers compared by the S10 mapping.
	hasStakeholders      bool
	NodeID               int64    `json:"nodeId"`
	LastDescendantNodeID int64    `json:"lastDescendantNodeId"`
	ContractID           string   `json:"contractId"`
	TemplateID           string   `json:"templateId"`
	PackageName          string   `json:"packageName"`
	Signatories          []string `json:"signatories"`
	Observers            []string `json:"observers"`
	ActingParties        []string `json:"actingParties"`
	Choice               string   `json:"choice"`
	Consuming            bool     `json:"consuming"`
	InterfaceID          string   `json:"interfaceId"`
}

// parseLedgerEvents decodes a submit response's events array, sorted by
// node id. An element that is neither event kind is skipped; an array
// that does not decode is an error (the step then has no roots and no
// derived view: inconclusive, never a pass).
func parseLedgerEvents(raw json.RawMessage) ([]ledgerEvent, error) {
	var arr []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, err
	}
	var out []ledgerEvent
	for _, el := range arr {
		for kind, body := range el {
			var e ledgerEvent
			switch kind {
			case "CreatedEvent":
				e.created = true
			case "ExercisedEvent":
			default:
				continue
			}
			if err := json.Unmarshal(body, &e); err != nil {
				return nil, err
			}
			if e.created {
				e.hasStakeholders = stakeholderFieldsPresent(body)
				e.LastDescendantNodeID = e.NodeID
			}
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].NodeID < out[j].NodeID })
	return out, nil
}

// sym maps a ledger party id to its symbolic name; an id that is not a
// scenario party is kept as it is (it can never equal a symbolic name,
// which has no "::").
func sym(symbols map[string]string, id string) string {
	if s, ok := symbols[id]; ok {
		return s
	}
	return id
}

// syms maps ids with sym, sorted and without repeats.
func syms(symbols map[string]string, ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, sym(symbols, id))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// rootsOf returns the committed root actions of one step from its
// events (sorted by node id): every event not nested in an earlier
// exercise's [nodeId, lastDescendantNodeId] range. A create root carries
// its signatories, an exercise root its acting parties and interface
// flag, as symbolic names (Spike B: the authorizers assertion reads the
// committed tree).
func rootsOf(events []ledgerEvent, symbols map[string]string) []evaluate.RootAction {
	roots := []evaluate.RootAction{}
	// last is the lastDescendantNodeId of the open root exercise, or -1.
	last := int64(-1)
	for _, e := range events {
		if e.NodeID <= last {
			continue
		}
		last = -1
		if e.created {
			roots = append(roots, evaluate.RootAction{Kind: derive.KindCreate, Signatories: syms(symbols, e.Signatories)})
			continue
		}
		roots = append(roots, evaluate.RootAction{Kind: derive.KindExercise, ActingParties: syms(symbols, e.ActingParties), Interface: e.InterfaceID != ""})
		if e.LastDescendantNodeID > e.NodeID {
			last = e.LastDescendantNodeID
		}
	}
	return roots
}

// categoryOfCode maps a Canton error code of a rejection to the
// scenario fails category (scenario.FailCategories). The table holds
// only codes whose category is certain and agrees with the built-in
// error catalog (internal/errcatalog/catalog.yaml) for every ledger
// rejection code: LOCAL_VERDICT_LOCKED_CONTRACTS maps to contention,
// CONTRACT_NOT_FOUND (the 404 answer of D-4) maps to not_found, and
// CONTRACT_NOT_ACTIVE maps to interpretation alongside the other Daml
// interpretation rejections. Any other code gives "", which the
// evaluator reports as CATEGORY-UNKNOWN (inconclusive), never as a
// guessed pass or fail.
func categoryOfCode(code string) string {
	switch code {
	case "DAML_AUTHORIZATION_ERROR":
		return "authorization"
	case "LOCAL_VERDICT_LOCKED_CONTRACTS":
		return "contention"
	case "CONTRACT_NOT_FOUND":
		return "not_found"
	case "CONTRACT_NOT_ACTIVE", "DAML_INTERPRETATION_ERROR", "UNHANDLED_EXCEPTION", "INTERPRETATION_USER_ERROR", "TEMPLATE_PRECONDITION_VIOLATED":
		return "interpretation"
	}
	return ""
}
