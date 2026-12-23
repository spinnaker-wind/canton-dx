// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Tests of M3 S10 (issue #313): steps[].derived is filled from the
// prepared transaction. Each test names the oracle row of
// docs/design/m3-s10-steps-derived.md (sections 6 and 7) it implements.
// Expected values are written from the SPEC and the Daml templates of
// the corpus, never copied from the code's output.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/dryrun"
	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// finish is what runTest does to a report: fill steps[].derived (and the
// "<step>.derived" assertions), then evaluate the scenario assertions.
func finish(t *testing.T, doc scenario.Document, rep *runner.Report) {
	t.Helper()
	deriveInto(doc, rep)
	if err := evaluateInto(doc, rep); err != nil {
		t.Fatal(err)
	}
}

// reportJSON writes rep's report the way --report does before
// normalization (artifact.Write), for CheckReport and byte comparisons.
func reportJSON(t *testing.T, rep *runner.Report) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := artifact.Write(&b, rep.Document); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestDerivedC02Fixture is row M01: with the truthful prepared tree the
// Ping step is mapped, its steps[].derived is the SPEC informee set
// {Alice, Charlie} (non-consuming: Bob, the contract observer, is not
// informed), every assertion passes and CheckReport finds nothing.
func TestDerivedC02Fixture(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	finish(t, doc, rep)
	want := &artifact.Derived{Informees: []string{"Alice::1", "Charlie::1"}, Witnesses: []string{"Alice::1", "Charlie::1"}}
	if got := rep.Document.Steps[1].Derived; got == nil || !slices.Equal(got.Informees, want.Informees) || !slices.Equal(got.Witnesses, want.Witnesses) {
		t.Fatalf("ping derived = %+v, want %+v", got, want)
	}
	if got := rep.Document.Steps[0].Derived; got == nil || !slices.Equal(got.Informees, []string{"Alice::1", "Bob::1"}) {
		t.Fatalf("create derived = %+v, want Alice and Bob", got)
	}
	for _, a := range rep.Document.Assertions {
		if a.Outcome != string(exitcode.OutcomePass) {
			t.Errorf("assertion %s = %s %s, want pass", a.ID, a.Outcome, a.Reason)
		}
	}
	allow, err := evaluate.Committed()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := evaluate.CheckReport(reportJSON(t, rep), allow); err != nil {
		t.Fatalf("CheckReport: %v", err)
	}
}

// TestF1PlantedChoiceObserverMismatch is rows M02 and M03 (M-7 F1):
// a planted prepared exercise node whose choice_observers disagree with
// what the readers observed is NOT absorbed. Before S10 the choice
// observers were inferred from observation, so the two could never
// disagree on the exercise node.
//
//   - M02: the prepared Ping lists no choice observer but Charlie
//     observed the exercise: observed present, derived non-witness.
//   - M03: the prepared Ping lists Bob as well but Bob observed nothing:
//     observed absent, derived witness.
//
// In both, the assertion carries an unexplained CDX-W-DERIVED-MISMATCH,
// evaluate.CheckReport (the CI gate behind "checkreport") returns
// ErrUnlistedMismatch (its command exits 1), and "cdx matrix" exits 1.
// The truthful tree is the passing twin (TestDerivedC02Fixture).
func TestF1PlantedChoiceObserverMismatch(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cobs         []string
		party        string
		observed     string
		derivedState string
	}{
		{"M02 missing choice observer", nil, "Charlie", "present", "non-witness"},
		{"M03 extra choice observer", []string{"Bob::1", "Charlie::1"}, "Bob", "absent", "witness"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, rep := c02Fixture(tc.cobs)
			res := evalFixture(t, doc, rep, evidenceFull)
			var found bool
			for _, d := range res.Unexplained() {
				if d.Code == evaluate.DiagnosticDerivedMismatch && d.Party == tc.party && d.Observed == tc.observed && d.Derived == tc.derivedState && d.Step == "ping" {
					found = true
				}
			}
			if !found {
				t.Fatalf("no unexplained CDX-W-DERIVED-MISMATCH for %s (observed %s, derived %s); got %+v", tc.party, tc.observed, tc.derivedState, res.Unexplained())
			}
			finish(t, doc, rep)
			allow, err := evaluate.Committed()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := evaluate.CheckReport(reportJSON(t, rep), allow); !errors.Is(err, evaluate.ErrUnlistedMismatch) {
				t.Fatalf("CheckReport err = %v, want ErrUnlistedMismatch (checkreport exits 1)", err)
			}
		})
	}
}

// TestMatrixF1PlantedMismatchExits1 is row M02 through "cdx matrix": the
// planted disagreement makes the command exit 1 and print the diagnostic
// code; the truthful tree exits 0.
func TestMatrixF1PlantedMismatchExits1(t *testing.T) {
	run := func(cobs []string) (int, string) {
		doc, rep := c02Fixture(cobs)
		deriveInto(doc, rep)
		var out, errb bytes.Buffer
		code := runMatrixMode(doc, rep, &matrixOpts{derived: true, stdout: &out}, nil, &errb)
		return code, out.String() + errb.String()
	}
	if code, text := run(nil); code != 1 || !strings.Contains(text, evaluate.DiagnosticDerivedMismatch) {
		t.Fatalf("planted: exit %d, output:\n%s", code, text)
	}
	if code, text := run(truthfulCobs); code != 0 || strings.Contains(text, evaluate.DiagnosticDerivedMismatch) {
		t.Fatalf("truthful: exit %d, output:\n%s", code, text)
	}
}

// TestPreparedChoiceObserverSourceIsNeeded is row M04 (issue #313:
// "removing the prepared-tree choice-observer source makes a test
// fail"): with the source on, the truthful C-02 evidence has no
// unexplained diagnostic; with it off, Charlie's observed exercise
// disagrees with the derived view and one appears.
func TestPreparedChoiceObserverSourceIsNeeded(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	if u := evalFixture(t, doc, rep, evidenceFull).Unexplained(); len(u) != 0 {
		t.Fatalf("with the source on: %+v", u)
	}
	off := evidenceFull
	off.preparedChoiceObservers = false
	if u := evalFixture(t, doc, rep, off).Unexplained(); len(u) == 0 {
		t.Fatal("with the prepared choice-observer source removed no mismatch was reported")
	}
}

// TestDerivedIgnoresParticipantLists is row M05: a committed event that
// carries a participant-computed witnessParties list naming Dave, which
// Dave's projection backs up, changes nothing: the derived view comes
// from the declared prepared fields only.
func TestDerivedIgnoresParticipantLists(t *testing.T) {
	doc, rep := c02Fixture(truthfulCobs)
	planted := strings.Replace(pingBody, `"consuming":false`, `"consuming":false,"witnessParties":["Dave::1"]`, 1)
	rep.Records[1].Events = json.RawMessage(`[{"ExercisedEvent":` + planted + `}]`)
	rep.Records[1].Projections[3] = runner.Projection{Party: "Dave::1", Events: []runner.Event{obsEvent("u2", 0, "ExercisedEvent", planted)}}
	finish(t, doc, rep)
	got := rep.Document.Steps[1].Derived
	if got == nil || slices.Contains(got.Witnesses, "Dave::1") || slices.Contains(got.Informees, "Dave::1") {
		t.Fatalf("derived = %+v: Dave must not appear", got)
	}
	if !slices.Equal(got.Witnesses, []string{"Alice::1", "Charlie::1"}) {
		t.Fatalf("witnesses = %v", got.Witnesses)
	}
}

// oneStepPipeline returns a testPipeline fixture whose fake run returns
// a report for one committed create step "c" with the given committed
// events and prepare answer, and the report each run writes.
func oneStepPipeline(t *testing.T, events string, prep *runner.PrepareResult) (*fixture, *artifact.Report) {
	f := newFixture(t, []string{".daml/dist/p.dar"}, ".daml/dist/p.dar", "pass")
	var got artifact.Report
	f.p.writeReport = func(_ string, r artifact.Report) error { got = r; return nil }
	f.p.reportPath = filepath.Join(f.root, "report.json")
	f.p.run = func(_ context.Context, _ runner.Ledger, _ runner.Scenario, _ runner.Deps) (*runner.Report, error) {
		return &runner.Report{
			Document: artifact.Report{Meta: fixtureMeta, Parties: map[string]string{"Alice": "Alice::1"}, Steps: []artifact.Step{{ID: "c", Status: "ok"}},
				Assertions: []artifact.Assertion{{ID: "c.fails", Outcome: "pass"}}},
			Records: []runner.StepRecord{{ID: "c", Committed: true, UpdateID: "u1", Events: json.RawMessage(events), Prepare: prep}},
		}, nil
	}
	return f, &got
}

// oneCreate is the committed event and prepared tree of a create of M:T
// signed by Alice, with no observers.
const oneCreate = `[{"CreatedEvent":{"nodeId":0,"contractId":"c","templateId":"` + c02Pkg + `:M:T","packageName":"m","signatories":["Alice::1"],"observers":[]}}]`

func oneCreateTree() *prepared.Tree {
	return &prepared.Tree{Roots: []*prepared.Node{{ID: "0", Kind: "create", PackageName: "m", TemplateID: c02Pkg + ":M:T",
		Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, Children: []*prepared.Node{}}}}
}

// TestUnmappedNodeExits6 is rows M06, M07, M10, M11 and M12 through the
// real cdx test pipeline: a mapped step exits 0 with steps[].derived
// filled; an unmapped one (extra committed node, extra prepared node),
// a refused prepare on a committed step and an unavailable prepare each
// exit 6 with the inconclusive "<step>.derived" assertion and no derived
// value; a run without a Preparer is unchanged.
func TestUnmappedNodeExits6(t *testing.T) {
	extraCommitted := `[{"CreatedEvent":{"nodeId":0,"contractId":"c","templateId":"` + c02Pkg + `:M:T","packageName":"m","signatories":["Alice::1"],"observers":[]}},` +
		`{"CreatedEvent":{"nodeId":1,"contractId":"d","templateId":"` + c02Pkg + `:M:T","packageName":"m","signatories":["Alice::1"],"observers":[]}}]`
	extraPrepared := oneCreateTree()
	extraPrepared.Roots = append(extraPrepared.Roots, oneCreateTree().Roots[0])
	cases := []struct {
		name   string
		events string
		prep   *runner.PrepareResult
		code   int
		reason string
	}{
		{"mapped", oneCreate, &runner.PrepareResult{Tree: oneCreateTree()}, 0, ""},
		{"M06 extra committed node", extraCommitted, &runner.PrepareResult{Tree: oneCreateTree()}, 6, "DERIVED-UNMAPPED"},
		{"M07 extra prepared node", oneCreate, &runner.PrepareResult{Tree: extraPrepared}, 6, "DERIVED-UNMAPPED"},
		{"M10 prepare refused, submit committed", oneCreate, &runner.PrepareResult{Rejected: true}, 6, "DERIVED-UNMAPPED"},
		{"M11 prepare unavailable", oneCreate, &runner.PrepareResult{Unavailable: "boom"}, 6, "DERIVED-UNAVAILABLE"},
		{"no preparer", oneCreate, nil, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, rep := oneStepPipeline(t, tc.events, tc.prep)
			if code := f.run(); code != tc.code {
				t.Fatalf("exit %d, want %d; stderr:\n%s", code, tc.code, f.stderr.String())
			}
			var derivedAssertion *artifact.Assertion
			for i, a := range rep.Assertions {
				if a.ID == "c.derived" {
					derivedAssertion = &rep.Assertions[i]
				}
			}
			switch tc.reason {
			case "":
				if derivedAssertion != nil {
					t.Fatalf("unexpected assertion %+v", derivedAssertion)
				}
			default:
				if derivedAssertion == nil || derivedAssertion.Outcome != "inconclusive" || derivedAssertion.Reason != tc.reason {
					t.Fatalf("derived assertion = %+v, want inconclusive %s", derivedAssertion, tc.reason)
				}
				if rep.Steps[0].Derived != nil {
					t.Fatalf("an unmapped step carries derived %+v", rep.Steps[0].Derived)
				}
			}
			if tc.name == "mapped" {
				if d := rep.Steps[0].Derived; d == nil || !slices.Equal(d.Informees, []string{"Alice::1"}) {
					t.Fatalf("derived = %+v", d)
				}
			}
		})
	}
}

// TestRejectedStepHasNoDerivedAssertion is row M12: a rejected step
// (an expected failure) has no derived value and no extra assertion.
func TestRejectedStepHasNoDerivedAssertion(t *testing.T) {
	doc := scenario.Document{Name: "x", Steps: []scenario.Step{{ID: "r"}}}
	rep := &runner.Report{
		Document: artifact.Report{Meta: fixtureMeta, Steps: []artifact.Step{{ID: "r", Status: "ok"}}},
		Records:  []runner.StepRecord{{ID: "r", Rejected: true, RejectCode: "CONTRACT_NOT_FOUND", Prepare: &runner.PrepareResult{Rejected: true}}},
	}
	deriveInto(doc, rep)
	if len(rep.Document.Assertions) != 0 || rep.Document.Steps[0].Derived != nil {
		t.Fatalf("rejected step changed: %+v", rep.Document)
	}
}

// TestDerivedIsDeterministic is row M14: the same evidence built twice,
// with the committed events listed in another order and with the
// prepared node ids renamed, gives byte-identical reports.
func TestDerivedIsDeterministic(t *testing.T) {
	build := func(reverse, rename bool) []byte {
		doc, rep := c02Fixture(truthfulCobs)
		if reverse {
			// Two events in one update, listed in the opposite order.
			rep.Records[1].Events = json.RawMessage(`[{"ExercisedEvent":` + pingBody + `}]`)
		}
		if rename {
			for i := range rep.Records {
				for _, n := range rep.Records[i].Prepare.Tree.Roots {
					n.ID = "renamed-" + n.ID
				}
			}
		}
		finish(t, doc, rep)
		return reportJSON(t, rep)
	}
	a, b := build(false, false), build(false, false)
	if !bytes.Equal(a, b) {
		t.Fatal("two runs over the same evidence differ")
	}
	if c := build(true, true); !bytes.Equal(a, c) {
		t.Fatal("renaming prepared node ids changed the report")
	}
	// Event order: nested events listed deepest-first must give the same bytes.
	nested := func(reverse bool) []byte {
		ev := []string{
			`{"ExercisedEvent":{"nodeId":0,"lastDescendantNodeId":1,"contractId":"p","templateId":"` + c02Pkg + `:C03:Parent","packageName":"c03","choice":"SpawnChild","actingParties":["Alice::1"],"consuming":false}}`,
			`{"CreatedEvent":{"nodeId":1,"contractId":"k","templateId":"` + c02Pkg + `:C03:Child","packageName":"c03","signatories":["Alice::1"],"observers":[]}}`}
		if reverse {
			slices.Reverse(ev)
		}
		tree := &prepared.Tree{Roots: []*prepared.Node{{ID: "9", Kind: "exercise", PackageName: "c03", TemplateID: c02Pkg + ":C03:Parent", Choice: "SpawnChild",
			Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, ActingParties: []string{"Alice::1"}, ChoiceObservers: []string{"Bob::1"},
			Children: []*prepared.Node{{ID: "8", Kind: "create", PackageName: "c03", TemplateID: c02Pkg + ":C03:Child", Signatories: []string{"Alice::1"}, Stakeholders: []string{"Alice::1"}, Children: []*prepared.Node{}}}}}}
		rep := &runner.Report{Document: artifact.Report{Schema: artifact.SchemaV1, Sensitivity: artifact.SensitivityCrossParty, Meta: fixtureMeta, Parties: evParties,
			Steps: []artifact.Step{{ID: "s", Status: "ok"}}, Assertions: []artifact.Assertion{}},
			Records: []runner.StepRecord{{ID: "s", Committed: true, UpdateID: "u", Events: json.RawMessage("[" + strings.Join(ev, ",") + "]"), Prepare: &runner.PrepareResult{Tree: tree}}}}
		deriveInto(scenario.Document{Name: "x", Steps: []scenario.Step{{ID: "s"}}}, rep)
		if rep.Document.Steps[0].Derived == nil {
			t.Fatal("nested step was not mapped")
		}
		return reportJSON(t, rep)
	}
	if !bytes.Equal(nested(false), nested(true)) {
		t.Fatal("the order of the committed events changed the report")
	}
}

// TestOSPipelineSetsPreparer pins that production always prepares: the
// real pipeline carries the prepare seam, and it yields a Preparer for a
// booted sandbox but none without a client.
func TestOSPipelineSetsPreparer(t *testing.T) {
	if osTestPipeline.prepare == nil {
		t.Fatal("osTestPipeline.prepare is not set: cdx test would run without prepared trees")
	}
	if osTestPipeline.prepare(&lifecycle.Env{Ledger: &ledger.Client{}}) == nil {
		t.Fatal("no Preparer for a sandbox with a client")
	}
	if osTestPipeline.prepare(&lifecycle.Env{}) != nil || osTestPipeline.prepare(nil) != nil {
		t.Fatal("a Preparer without a client")
	}
}

// TestPrepareCommandID pins the 255-byte fix: the prepare command id is
// "<submit id>-derive" while it fits and a fixed-length hash form when it
// would not, always distinct from the submit id and deterministic.
func TestPrepareCommandID(t *testing.T) {
	short := strings.Repeat("a", 32) + "-step"
	if got := prepareCommandID(short); got != short+"-derive" {
		t.Fatalf("short = %q", got)
	}
	fits := strings.Repeat("b", maxCommandIDBytes-len(prepareCommandSuffix))
	if got := prepareCommandID(fits); got != fits+"-derive" || len(got) != maxCommandIDBytes {
		t.Fatalf("exact fit = %d bytes", len(got))
	}
	long := strings.Repeat("c", maxCommandIDBytes-len(prepareCommandSuffix)+1)
	sum := sha256.Sum256([]byte(long))
	got := prepareCommandID(long)
	if got != "derive-"+hex.EncodeToString(sum[:]) || len(got) > maxCommandIDBytes || got == long || got != prepareCommandID(long) {
		t.Fatalf("long = %q", got)
	}
}

// preparerAPI starts the fake JSON Ledger API of dryruncmd_test.go and
// returns it with a Preparer over the real ledger client.
func preparerAPI(t *testing.T) (*fakeAPI, runner.Preparer) {
	t.Helper()
	f := newDryFixture(t)
	led := &lifecycle.Env{}
	_ = led
	api := f.api
	var p runner.Preparer
	if err := f.p.boot(context.Background(), lifecycle.Config{}, func(_ context.Context, env *lifecycle.Env) error {
		p = sandboxPreparerOf(env)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return api, p
}

// submitFor is a one-command submit request for the sandbox preparer.
func submitFor(t *testing.T, id string) ledger.SubmitRequest {
	t.Helper()
	cmd, err := dryrun.NewCreate("#m0-smoke-main:Smoke:Note", map[string]any{"owner": "Alice::1", "reader": "Bob::1", "body": "x"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := cmd.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return ledger.SubmitRequest{CommandID: id, UserID: ledger.DefaultUserID, ActAs: []string{"Alice::1"}, Commands: []json.RawMessage{raw}}
}

// TestSandboxPreparer covers the production seam over the real ledger
// client and the real S0 prepare answers: a decoded tree for an
// interpretable answer (ledger end read before and after, only the three
// known read and prepare calls, nothing that commits), Rejected for a
// ledger refusal, Unavailable for a command that is not exactly one, and
// an error wrapping runner.ErrPrepareMovedLedger when the ledger end
// moves across the call (issue #313: prepare never commits, checked
// after every prepare).
func TestSandboxPreparer(t *testing.T) {
	t.Run("tree and ledger end unchanged", func(t *testing.T) {
		api, p := preparerAPI(t)
		res, err := p.Prepare(context.Background(), submitFor(t, "run-step"))
		if err != nil || res.Tree == nil || res.Rejected || res.Unavailable != "" {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		ends := 0
		for _, p := range api.paths {
			switch p {
			case "GET /v2/state/ledger-end":
				ends++
			case "GET /v2/state/connected-synchronizers", "POST /v2/interactive-submission/prepare":
			default:
				t.Errorf("unexpected ledger call %q: a prepare must not commit or execute", p)
			}
		}
		if ends != 2 || len(api.unknown) != 0 {
			t.Fatalf("ledger-end reads = %d, unknown = %v, want 2 and none", ends, api.unknown)
		}
		var body struct {
			CommandID string `json:"commandId"`
		}
		if err := json.Unmarshal(api.prepBody, &body); err != nil || body.CommandID != "run-step-derive" {
			t.Fatalf("prepare command id %q (%v), want run-step-derive", body.CommandID, err)
		}
	})
	t.Run("ledger end moved", func(t *testing.T) {
		api, p := preparerAPI(t)
		api.moveOnPrep = true
		res, err := p.Prepare(context.Background(), submitFor(t, "run-step"))
		if !errors.Is(err, runner.ErrPrepareMovedLedger) || res.Tree != nil {
			t.Fatalf("res=%+v err=%v, want ErrPrepareMovedLedger", res, err)
		}
	})
	t.Run("rejected", func(t *testing.T) {
		api, p := preparerAPI(t)
		api.rejectPrep = true
		res, err := p.Prepare(context.Background(), submitFor(t, "run-step"))
		if err != nil || !res.Rejected || res.Tree != nil {
			t.Fatalf("res=%+v err=%v", res, err)
		}
	})
	t.Run("not exactly one command", func(t *testing.T) {
		_, p := preparerAPI(t)
		req := submitFor(t, "run-step")
		req.Commands = nil
		if res, err := p.Prepare(context.Background(), req); err != nil || res.Unavailable == "" {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		req.Commands = []json.RawMessage{json.RawMessage(`{}`)}
		if res, err := p.Prepare(context.Background(), req); err != nil || res.Unavailable == "" {
			t.Fatalf("bad command: res=%+v err=%v", res, err)
		}
	})
	t.Run("very long step id", func(t *testing.T) {
		api, p := preparerAPI(t)
		res, err := p.Prepare(context.Background(), submitFor(t, strings.Repeat("x", 250)))
		if err != nil || res.Tree == nil {
			t.Fatalf("res=%+v err=%v: the hashed command id must keep the prepare valid", res, err)
		}
		var body struct {
			CommandID string `json:"commandId"`
		}
		_ = json.Unmarshal(api.prepBody, &body)
		if !strings.HasPrefix(body.CommandID, "derive-") || len(body.CommandID) > maxCommandIDBytes {
			t.Fatalf("command id %q", body.CommandID)
		}
	})
}

// derivedOracle is the section 6 table of the design note, written from
// the Daml templates in corpus/*/daml and SPEC section 5: the symbolic
// informees and witnesses of every committed step of every corpus
// golden, or nil for a step the ledger rejects (no derived). In every
// corpus step the informees equal the witnesses.
var derivedOracle = map[string]map[string][]string{
	"c01-create-observers": {"create-note": {"Alice", "Bob"}},
	"c02-choice-observers": {"create-watchable": {"Alice", "Bob"}, "ping": {"Alice", "Charlie"}, "close": {"Alice", "Bob", "Charlie"}},
	"c03-nested-create":    {"create-parent": {"Alice"}, "spawn-child": {"Alice", "Bob"}},
	"c04-fetch-visibility": {"create-target": {"Alice", "Bob"}, "create-gate": {"Alice", "Charlie"}, "read-target": {"Alice", "Charlie"}},
	"c05-divulgence":       {"create-secret": {"Alice"}, "create-gate": {"Alice", "Bob"}, "create-grant": {"Alice", "Bob"}, "reveal": {"Alice", "Bob"}, "use-without-disclosure": nil, "use-with-disclosure": {"Alice", "Bob"}},
	"c09-multi-actas":      {"create-joint": {"Alice", "Bob"}, "both": {"Alice", "Bob"}, "both-again": {"Alice", "Bob"}},
	"c10-propose-accept":   {"create-proposal": {"Alice", "Bob"}, "accept": {"Alice", "Bob"}},
	"c11-mutation":         {"create-guarded": {"Alice", "Bob"}},
	"c11-mutation-mutant":  {"create-guarded": {"Alice", "Bob", "Carol"}},
	"c12-any-party-reader": {"create-note": {"Alice", "Bob"}},
}

// TestCorpusGoldensDerivedOracle checks every committed corpus
// normalized golden against derivedOracle (rows G01 to G22), offline, so
// a golden edited away from the SPEC fails before any live run. Every
// step of every golden must be listed (a new step needs a new oracle
// row), and the failing twin is a golden whose derived is wrong.
func TestCorpusGoldensDerivedOracle(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "corpus", "*", "*.normalized.golden.json"))
	if err != nil || len(files) != len(derivedOracle) {
		t.Fatalf("found %d goldens (%v), want %d", len(files), err, len(derivedOracle))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".normalized.golden.json")
		want, ok := derivedOracle[name]
		if !ok {
			t.Errorf("%s: no oracle rows", name)
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if msg := checkGoldenDerived(b, want); msg != "" {
			t.Errorf("%s: %s", name, msg)
		}
	}
	// Failing twin: the same check rejects a wrong value and a missing one.
	bad := `{"steps":[{"id":"s","derived":{"informees":["Alice"],"witnesses":["Alice"]}}]}`
	if checkGoldenDerived([]byte(bad), map[string][]string{"s": {"Alice", "Bob"}}) == "" {
		t.Error("a wrong derived value was accepted")
	}
	if checkGoldenDerived([]byte(`{"steps":[{"id":"s"}]}`), map[string][]string{"s": {"Alice"}}) == "" {
		t.Error("a missing derived value was accepted")
	}
	if checkGoldenDerived([]byte(bad), map[string][]string{"s": nil}) == "" {
		t.Error("a derived value on a rejected step was accepted")
	}
}

// checkGoldenDerived compares the steps[].derived of a golden with want
// (step id to parties; nil means "no derived") and returns a message, or
// "" when they agree.
func checkGoldenDerived(golden []byte, want map[string][]string) string {
	var g struct {
		Steps []struct {
			ID      string `json:"id"`
			Derived *struct {
				Informees []string `json:"informees"`
				Witnesses []string `json:"witnesses"`
			} `json:"derived"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(golden, &g); err != nil {
		return err.Error()
	}
	if len(g.Steps) != len(want) {
		return "the golden has a different number of steps than the oracle"
	}
	for _, st := range g.Steps {
		parties, ok := want[st.ID]
		if !ok {
			return "step " + st.ID + " has no oracle row"
		}
		switch {
		case parties == nil && st.Derived != nil:
			return "step " + st.ID + " is rejected and must have no derived"
		case parties != nil && st.Derived == nil:
			return "step " + st.ID + " has no derived"
		case parties != nil && (!slices.Equal(st.Derived.Informees, parties) || !slices.Equal(st.Derived.Witnesses, parties)):
			return "step " + st.ID + ": derived differs from the oracle"
		}
	}
	return ""
}
