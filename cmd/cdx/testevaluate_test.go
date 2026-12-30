// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Tests of the runner-to-evaluator bridge (testevaluate.go). Since M3
// S10 (issue #313) the derived view comes from each step's prepared
// transaction; the M2 guard tests of decisions D-1 (choice observers
// inferred from observation) and D-2 (stakeholders learnt from earlier
// events) were replaced by the S10 tests in testderived_test.go, which
// implement docs/design/m3-s10-steps-derived.md sections 6 and 7.

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// evParties is the party map of the fixtures: symbol to ledger id.
var evParties = map[string]string{"Alice": "Alice::1", "Bob": "Bob::1", "Charlie": "Charlie::1", "Dave": "Dave::1"}

// obsEvent is one observed event of the fixture update u at node n.
func obsEvent(u string, n int64, kind, body string) runner.Event {
	return runner.Event{UpdateID: u, NodeID: n, Kind: kind, Body: json.RawMessage(body)}
}

// c02Pkg is the package id of the C-02 fixture's template ids.
const c02Pkg = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const (
	createBody = `{"nodeId":0,"contractId":"c1","templateId":"` + c02Pkg + `:C02:Watchable","packageName":"c02","signatories":["Alice::1"],"observers":["Bob::1"]}`
	pingBody   = `{"nodeId":0,"lastDescendantNodeId":0,"contractId":"c1","templateId":"` + c02Pkg + `:C02:Watchable","packageName":"c02","choice":"Ping","actingParties":["Alice::1"],"consuming":false}`
)

// preparedC02 returns the prepared trees of the two C-02 steps, written
// from the Daml template (corpus/c02-choice-observers): Watchable has
// signatory owner (Alice) and observer contractObs (Bob); Ping is
// non-consuming with controller owner and choice observer watcher.
// pingCobs are the choice observers the prepared Ping node carries.
func preparedC02(pingCobs []string) (create, ping *prepared.Tree) {
	tmpl := c02Pkg + ":C02:Watchable"
	create = &prepared.Tree{Roots: []*prepared.Node{{ID: "0", Kind: "create", PackageName: "c02", TemplateID: tmpl,
		Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1", "Bob::1"}, Children: []*prepared.Node{}}}}
	ping = &prepared.Tree{Roots: []*prepared.Node{{ID: "0", Kind: "exercise", PackageName: "c02", TemplateID: tmpl, Choice: "Ping",
		Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1", "Bob::1"}, ActingParties: []string{"Alice::1"},
		ChoiceObservers: pingCobs, Children: []*prepared.Node{}}}}
	return create, ping
}

// c02Fixture is a C-02-like run: Alice creates a Watchable with Bob as
// observer, then exercises the non-consuming Ping naming Charlie as
// choice observer; Charlie and Alice observed the Ping. pingCobs are the
// choice observers of the PREPARED Ping node: [Charlie::1] is the
// truthful tree, anything else is a planted disagreement (F1).
func c02Fixture(pingCobs []string) (scenario.Document, *runner.Report) {
	doc := scenario.Document{Name: "c02-choice-observers", Parties: []string{"Alice", "Bob", "Charlie", "Dave"}, Steps: []scenario.Step{
		{ID: "create-watchable"},
		{ID: "ping", Expect: &scenario.Expect{
			Visible:    []scenario.PartyTemplates{{Party: "Charlie", Templates: []string{"C02:Watchable"}}},
			NotVisible: []scenario.PartyTemplates{{Party: "Bob", Templates: []string{"C02:Watchable"}}, {Party: "Dave", Templates: []string{"C02:Watchable"}}},
		}},
	}}
	pc, pp := preparedC02(pingCobs)
	rep := &runner.Report{}
	rep.Document = artifact.Report{Schema: artifact.SchemaV1, Sensitivity: artifact.SensitivityCrossParty, Meta: fixtureMeta, Parties: evParties,
		Steps: []artifact.Step{{ID: "create-watchable", Status: "ok"}, {ID: "ping", Status: "ok"}}, Assertions: []artifact.Assertion{}}
	rep.Records = append(rep.Records, runner.StepRecord{ID: "create-watchable", Committed: true, UpdateID: "u1",
		Events:  json.RawMessage(`[{"CreatedEvent":` + createBody + "}]"),
		Prepare: &runner.PrepareResult{Tree: pc},
		Projections: []runner.Projection{
			{Party: "Alice::1", Events: []runner.Event{obsEvent("u1", 0, "CreatedEvent", createBody)}},
			{Party: "Bob::1", Events: []runner.Event{obsEvent("u1", 0, "CreatedEvent", createBody)}},
			{Party: "Charlie::1"}, {Party: "Dave::1"},
		}})
	rep.Records = append(rep.Records, runner.StepRecord{ID: "ping", Committed: true, UpdateID: "u2",
		Events:  json.RawMessage(`[{"ExercisedEvent":` + pingBody + "}]"),
		Prepare: &runner.PrepareResult{Tree: pp},
		Projections: []runner.Projection{
			{Party: "Alice::1", Events: []runner.Event{obsEvent("u2", 0, "ExercisedEvent", pingBody)}},
			{Party: "Bob::1"},
			{Party: "Charlie::1", Events: []runner.Event{obsEvent("u2", 0, "ExercisedEvent", pingBody)}},
			{Party: "Dave::1"},
		}})
	return doc, rep
}

// truthfulCobs is the prepared Ping node's choice observer list that
// agrees with the Daml template and with what the readers observed.
var truthfulCobs = []string{"Charlie::1"}

// evalFixture builds the input under cfg and evaluates it.
func evalFixture(t *testing.T, doc scenario.Document, rep *runner.Report, cfg evidenceConfig) evaluate.Result {
	t.Helper()
	in, err := buildInput(doc, rep, cfg)
	if err != nil {
		t.Fatal(err)
	}
	res, err := evaluate.Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// outcomes is the outcome of every entry, keyed by id.
func outcomes(res evaluate.Result) map[string]string {
	m := map[string]string{}
	for _, e := range res.Entries {
		m[e.ID] = string(e.Outcome) + "/" + e.Reason
	}
	return m
}

// TestEvaluateC02Fixture: with every rule on, the C-02 rows (C02-1 and
// C02-2 of the design note) pass with no unexplained diagnostic.
func TestEvaluateC02Fixture(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	res := evalFixture(t, doc, rep, evidenceFull)
	if res.Code() != exitcode.OK || len(res.Entries) != 3 || len(res.Unexplained()) != 0 {
		t.Fatalf("code %d, entries %v, unexplained %v", res.Code(), outcomes(res), res.Unexplained())
	}
}

// TestEvaluateIntoAppendsAssertions: evaluateInto appends one report
// assertion and one JUnit case per entry, and leaves a document without
// assertions untouched.
func TestEvaluateIntoAppendsAssertions(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	if err := evaluateInto(doc, rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Document.Assertions) != 3 || len(rep.Suite.Cases) != 3 || rep.Document.Assertions[0].ID != "ping.expect.visible[Charlie][C02:Watchable]" {
		t.Fatalf("assertions %+v", rep.Document.Assertions)
	}
	plain, rep2 := c02Fixture(truthfulCobs)
	plain.Steps[1].Expect = nil
	if err := evaluateInto(plain, rep2); err != nil || len(rep2.Document.Assertions) != 0 {
		t.Fatalf("a document without assertions was changed: %v %+v", err, rep2.Document.Assertions)
	}
}

// TestNoPrepareMeansNoDerivedView (design note section 2, last row): a
// step without a prepare answer has no derived view, so every absence
// claim is DERIVED-UNAVAILABLE (inconclusive), never a pass. This is the
// replacement of the D-2 guard: the evidence is missing, not guessed.
func TestNoPrepareMeansNoDerivedView(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	rep.Records[1].Prepare = nil
	got := outcomes(evalFixture(t, doc, rep, evidenceFull))
	if got["ping.expect.not_visible[Bob][C02:Watchable]"] != "inconclusive/"+evaluate.ReasonDerivedUnavailable {
		t.Fatalf("got %v", got)
	}
}

// TestRejectedAndNotRunSteps: a rejected step's code maps to its fails
// category (CONTRACT_NOT_FOUND is not_found, D-4); an unmapped code is
// CATEGORY-UNKNOWN (inconclusive); a step with no record did not run.
func TestRejectedAndNotRunSteps(t *testing.T) {
	doc := scenario.Document{Name: "x", Steps: []scenario.Step{
		{ID: "a", Expect: &scenario.Expect{Fails: &scenario.FailsExpect{Category: "not_found"}}},
		{ID: "b", Expect: &scenario.Expect{Fails: &scenario.FailsExpect{Category: "not_found"}}},
		{ID: "c", Expect: &scenario.Expect{Fails: &scenario.FailsExpect{Category: "not_found"}}},
	}}
	rep := &runner.Report{Records: []runner.StepRecord{
		{ID: "a", Rejected: true, RejectCode: "CONTRACT_NOT_FOUND"},
		{ID: "b", Rejected: true, RejectCode: "SOMETHING_ELSE"},
	}}
	got := outcomes(evalFixture(t, doc, rep, evidenceFull))
	want := map[string]string{"a.expect.fails": "pass/", "b.expect.fails": "inconclusive/" + evaluate.ReasonCategoryUnknown, "c.expect.fails": "inconclusive/" + evaluate.ReasonStepNotRun}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// TestCategoryOfCode pins the code-to-category table.
func TestCategoryOfCode(t *testing.T) {
	for code, want := range map[string]string{
		"DAML_AUTHORIZATION_ERROR":       "authorization",
		"LOCAL_VERDICT_LOCKED_CONTRACTS": "contention",
		"CONTRACT_NOT_FOUND":             "not_found",
		"CONTRACT_NOT_ACTIVE":            "interpretation",
		"DAML_INTERPRETATION_ERROR":      "interpretation",
		"UNHANDLED_EXCEPTION":            "interpretation",
		"INTERPRETATION_USER_ERROR":      "interpretation",
		"TEMPLATE_PRECONDITION_VIOLATED": "interpretation",
		"DUPLICATE_CONTRACT_KEY":         "",
		"":                               "",
	} {
		if got := categoryOfCode(code); got != want {
			t.Errorf("categoryOfCode(%q) = %q, want %q", code, got, want)
		}
		if want != "" && !slices.Contains(scenario.FailCategories(), want) {
			t.Errorf("%q is not a scenario fails category", want)
		}
	}
}

// TestCategoryOfCodeMatchesErrCatalog verifies that every ledger
// rejection code in the built-in cdx explain catalog maps to the same
// category in expect.fails, so the two tables cannot drift apart.
func TestCategoryOfCodeMatchesErrCatalog(t *testing.T) {
	cat, err := errcatalog.Embedded()
	if err != nil {
		t.Fatalf("errcatalog.Embedded: %v", err)
	}
	// hardAuthCodes are authentication/configuration failures that the
	// runner treats as hard failures on expect.fails steps, not rejections.
	hardAuthCodes := map[string]bool{"UNAUTHENTICATED": true, "PERMISSION_DENIED": true}
	for _, e := range cat.Entries() {
		catName := string(e.Category)
		if hardAuthCodes[e.Code] || !slices.Contains(scenario.FailCategories(), catName) {
			continue
		}
		if got := categoryOfCode(e.Code); got != catName {
			t.Errorf("catalog code %s has category %q, but categoryOfCode(%q) = %q", e.Code, catName, e.Code, got)
		}
	}
}

// TestRunnerScenarioMarksFails: a step with a fails assertion is marked
// Fails for the runner, other steps are not.
func TestRunnerScenarioMarksFails(t *testing.T) {
	doc := scenario.Document{Steps: []scenario.Step{{ID: "a"}, {ID: "b", Expect: &scenario.Expect{Fails: &scenario.FailsExpect{Category: "authorization"}}}}}
	sc := runnerScenario(doc, nil)
	if sc.Steps[0].Fails || !sc.Steps[1].Fails {
		t.Fatalf("fails flags %v %v", sc.Steps[0].Fails, sc.Steps[1].Fails)
	}
}

// TestCaseOf pins the corpus case id read from a scenario name.
func TestCaseOf(t *testing.T) {
	if caseOf("c03-nested-create") != "C-03" || caseOf("demo") != "" {
		t.Fatal("caseOf")
	}
}

// TestBuildInputMarksC05Verified pins independent security review M2 verification finding
// F2: cmd/cdx must list C-05 in evaluate.Input.VerifiedCases, because the
// C-05 corpus case is committed and green, so a divulgence assertion is
// decided instead of staying "inconclusive UNVERIFIED-SEMANTICS:C-05".
// The failing twin is the list itself: an empty list (the old behaviour)
// or any case other than C-05 fails this test, and the evaluator refuses
// C-06 to C-08.
func TestBuildInputMarksC05Verified(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	in, err := buildInput(doc, rep, evidenceFull)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(in.VerifiedCases, []string{"C-05"}) {
		t.Fatalf("VerifiedCases = %q, want [C-05]", in.VerifiedCases)
	}
	// The input owns its copy: changing it must not change the next input.
	in.VerifiedCases[0] = "C-06"
	again, err := buildInput(doc, rep, evidenceFull)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again.VerifiedCases, []string{"C-05"}) {
		t.Fatalf("second VerifiedCases = %q, want [C-05]", again.VerifiedCases)
	}
	if _, err := evaluate.Evaluate(again); err != nil {
		t.Fatalf("evaluator refused the wired VerifiedCases: %v", err)
	}
}
