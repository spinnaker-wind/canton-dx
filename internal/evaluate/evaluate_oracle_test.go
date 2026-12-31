// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file implements the expected-result oracle table of
// docs/design/m2-x3-evaluators.md, section 5, row by row, and the
// failing twins of section 6. The rows were written from
// SPEC-cdx-v0.3.md section 5 rules 1, 2, 5 and 6 and section 6 before
// the evaluator; a failing row means the evaluator is wrong, not the
// row.

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// pkgID is a 64-hex package id, so artifact.ShortTemplate accepts it.
var pkgID = strings.Repeat("a", 64)

// iou is the template every fixture uses, as an observed event and as
// a derived node carry it.
var iou = Template{ID: pkgID + ":Iou:Iou", PackageName: "iou"}

// L is a short constructor for a party list.
func L(p ...string) []string { return p }

// mustDerive runs the derive engine on roots and attaches tmpl to every
// non-rollback node.
func mustDerive(t testing.TB, tmpl Template, roots ...derive.Node) *Derived {
	t.Helper()
	res, err := derive.Derive(derive.Tx{Roots: roots})
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	m := map[string]Template{}
	for _, n := range res.Nodes {
		if n.Kind != derive.KindRollback {
			m[n.ID] = tmpl
		}
	}
	return &Derived{Result: res, Templates: m}
}

// The derived fixtures. plain: Alice creates an Iou with observer Bob.
func plain(t testing.TB) *Derived {
	return mustDerive(t, iou, derive.Node{ID: "c", Kind: derive.KindCreate, Signatories: L("Alice"), Observers: L("Bob")})
}

// rolledBack: Alice's exercise holds a non-effectful rollback around a
// lookup by key of the Iou whose maintainers are Alice and Bob, as when a
// try block looks a contract up by key, throws, and is caught. The Canton
// ledger rejects a rollback that undoes a create or an exercise
// (DAML_EFFECTFUL_ROLLBACK_ERROR), so the fixture holds no rolled-back
// create. Bob witnesses the Iou only through the rolled-back lookup.
func rolledBack(t testing.TB) *Derived {
	return mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
		Children: []derive.Node{{ID: "rb", Kind: derive.KindRollback, Children: []derive.Node{
			{ID: "k", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice", "Bob")}}}}})
}

// divulged: Alice's exercise with choice observer Bob creates the Iou
// for Alice only, so Bob witnesses the Iou only via the ancestor. The
// exercise itself is of another template, so only the child matches.
func divulged(t testing.TB) *Derived {
	d := mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
		ChoiceObservers: L("Bob"), Children: []derive.Node{{ID: "c", Kind: derive.KindCreate, Signatories: L("Alice")}}})
	d.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
	return d
}

// iface: Alice's interface exercise with choice observer Bob (C-06).
func iface(t testing.TB) *Derived {
	return mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Interface: true, Signatories: L("Alice"),
		Actors: L("Alice"), ChoiceObservers: L("Bob")})
}

// reads builds a Reads map: every party gets status st and no events,
// then seen adds an Iou event to the named parties.
func reads(st ReadStatus, all []string, seen ...string) map[string]PartyRead {
	m := map[string]PartyRead{}
	for _, p := range all {
		r := PartyRead{Status: st}
		if slices.Contains(seen, p) {
			r.Events = []Template{iou}
		}
		m[p] = r
	}
	return m
}

var abc = L("Alice", "Bob", "Charlie")

// committed is a confirmed, fully read commit where Alice and Bob saw
// the Iou, with derived view d.
func committed(d *Derived) StepEvidence {
	return StepEvidence{Status: StepCommitted, CommitConfirmed: true, Reads: reads(ReadComplete, abc, "Alice", "Bob"),
		Roots: []RootAction{{Kind: derive.KindCreate, Signatories: L("Alice")}}, Derived: d}
}

func vis(party, tmpl string) *scenario.Expect {
	return &scenario.Expect{Visible: []scenario.PartyTemplates{{Party: party, Templates: L(tmpl)}}}
}

func notVis(party, tmpl string) *scenario.Expect {
	return &scenario.Expect{NotVisible: []scenario.PartyTemplates{{Party: party, Templates: L(tmpl)}}}
}

func exactly(p ...string) *scenario.Expect {
	return &scenario.Expect{Authorizers: &scenario.Authorizers{Exactly: p}}
}

func includes(p ...string) *scenario.Expect {
	return &scenario.Expect{Authorizers: &scenario.Authorizers{Includes: p}}
}

func failsAs(c string) *scenario.Expect {
	return &scenario.Expect{Fails: &scenario.FailsExpect{Category: c}}
}

func never(party string) []scenario.Invariant {
	return []scenario.Invariant{{Never: &scenario.Never{Party: party, Sees: "Iou:Iou"}}}
}

func one(e *scenario.Expect, ev StepEvidence) []Step {
	return []Step{{ID: "s1", Expect: e, Evidence: ev}}
}

func with(ev StepEvidence, f func(*StepEvidence)) StepEvidence { f(&ev); return ev }

func rejected(cat string) StepEvidence {
	return StepEvidence{Status: StepRejected, RejectCategory: cat}
}

var notRun = StepEvidence{Status: StepNotRun}

// oracleRow is one row of the design-note table.
type oracleRow struct {
	// id is a kind letter plus two digits, shared with the design note.
	id string
	// in builds the input (it needs t for the derive fixtures).
	in func(t testing.TB) Input
	// outcome and reason are the expected result of the row's single
	// entry (V, N, A, F, I rows), or of every entry when entries > 1.
	outcome exitcode.Outcome
	reason  string
	// code, when non-zero-valued via hasCode, is the expected exit
	// code of the whole evaluation (G rows).
	code    exitcode.Code
	hasCode bool
	// err, when set, is the sentinel Evaluate must return (X rows).
	err error
}

const (
	P = exitcode.OutcomePass
	F = exitcode.OutcomeFail
	I = exitcode.OutcomeInconclusive
)

func steps(s []Step) func(testing.TB) Input { return func(testing.TB) Input { return Input{Steps: s} } }

var oracleRows = []oracleRow{
	// visible
	{id: "V01", in: func(t testing.TB) Input { return Input{Steps: one(vis("Alice", "Iou:Iou"), committed(plain(t)))} }, outcome: P},
	{id: "V02", in: func(t testing.TB) Input { return Input{Steps: one(vis("Charlie", "Iou:Iou"), committed(plain(t)))} }, outcome: F, reason: ReasonObservedAbsent},
	{id: "V03", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") }))}
	}, outcome: I, reason: ReasonDerivedMismatch},
	{id: "V04", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Charlie", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: ReadTimeout} }))}
	}, outcome: I, reason: "INCOMPLETE-READ:TIMEOUT"},
	{id: "V05", in: func(t testing.TB) Input { return Input{Steps: one(vis("Alice", "Iou:Iou"), committed(nil))} }, outcome: I, reason: ReasonDerivedUnavailable},
	// V06: Bob read an Iou event. A node inside a rollback is not a
	// committed effect, and presence is direct observation, so the
	// assertion passes (rollback verdicts on committed nodes only).
	{id: "V06", in: func(t testing.TB) Input { return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(rolledBack(t)))} }, outcome: P},
	{id: "V07", in: func(t testing.TB) Input { return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(divulged(t)))} }, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-05"},
	{id: "V08", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(divulged(t))), VerifiedCases: L("C-05")}
	}, outcome: P},
	{id: "V09", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Alice", "#iou:Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) {
			e.Reads["Alice"] = PartyRead{Status: ReadComplete, Events: []Template{{ID: pkgID + ":Iou:Iou"}}}
		}))}
	}, outcome: I, reason: ReasonAmbiguousTemplate},
	{id: "V10", in: steps(one(vis("Alice", "Iou:Iou"), rejected("authorization"))), outcome: F, reason: ReasonStepRejected},
	{id: "V11", in: steps(one(vis("Alice", "Iou:Iou"), notRun)), outcome: I, reason: ReasonStepNotRun},
	{id: "V12", in: func(t testing.TB) Input { return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(iface(t)))} }, outcome: I, reason: "UNVERIFIED-SEMANTICS:C-06"},

	// not_visible
	{id: "N01", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(plain(t)))} }, outcome: P},
	{id: "N02", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Bob", "Iou:Iou"), committed(plain(t)))} }, outcome: F, reason: ReasonObservedPresent},
	{id: "N03", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Bob", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice") }))}
	}, outcome: I, reason: ReasonDerivedMismatch},
	{id: "N04", in: charlieRead(ReadPermissionDenied), outcome: I, reason: "INCOMPLETE-READ:PERMISSION_DENIED"},
	{id: "N05", in: charlieRead(ReadUnauthenticated), outcome: I, reason: "INCOMPLETE-READ:UNAUTHENTICATED"},
	{id: "N06", in: charlieRead(ReadTimeout), outcome: I, reason: "INCOMPLETE-READ:TIMEOUT"},
	{id: "N07", in: charlieRead(ReadStreamError), outcome: I, reason: "INCOMPLETE-READ:STREAM_ERROR"},
	{id: "N08", in: charlieRead(ReadPruned), outcome: I, reason: "INCOMPLETE-READ:PRUNED"},
	{id: "N09", in: charlieRead(ReadNotReachedAfter), outcome: I, reason: "INCOMPLETE-READ:NOT_REACHED_AFTER"},
	{id: "N10", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { delete(e.Reads, "Charlie") }))}
	}, outcome: I, reason: "INCOMPLETE-READ:NO_READ"},
	{id: "N11", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { e.CommitConfirmed = false }))}
	}, outcome: I, reason: ReasonUnconfirmedCommit},
	{id: "N12", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(nil))} }, outcome: I, reason: ReasonDerivedUnavailable},
	{id: "N13", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(rolledBack(t)))}
		// N13: Charlie read completely and saw no Iou, and witnesses no
		// committed Iou node, so the assertion passes.
	}, outcome: P},
	{id: "N14", in: func(t testing.TB) Input { return Input{Steps: one(notVis("Bob", "Iou:Iou"), committed(iface(t)))} }, outcome: F, reason: ReasonObservedPresent},
	{id: "N15", in: steps(one(notVis("Charlie", "Iou:Iou"), rejected("authorization"))), outcome: I, reason: ReasonStepRejected},
	{id: "N16", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "#iou:Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) {
			e.Reads["Charlie"] = PartyRead{Status: ReadComplete, Events: []Template{{ID: strings.Repeat("b", 64) + ":Iou:Iou", PackageName: "other"}}}
		}))}
	}, outcome: P},
	{id: "N17", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "#iou:Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) {
			e.Reads["Charlie"] = PartyRead{Status: ReadComplete, Events: []Template{{ID: "#iou:Iou:Iou"}}}
		}))}
	}, outcome: F, reason: ReasonObservedPresent},
	{id: "N18", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) {
			e.Reads["Charlie"] = PartyRead{Status: ReadComplete, Events: []Template{{ID: "not a template id"}}}
		}))}
	}, outcome: I, reason: ReasonAmbiguousTemplate},

	// authorizers
	{id: "A01", in: steps(one(exactly("Alice"), committed(nil))), outcome: P},
	{id: "A02", in: steps(one(exactly("Alice"), with(committed(nil), func(e *StepEvidence) {
		e.Roots = []RootAction{{Kind: derive.KindCreate, Signatories: L("Alice", "Bank")}}
	}))), outcome: F, reason: ReasonAuthorizers},
	{id: "A03", in: steps(one(includes("Alice"), with(committed(nil), func(e *StepEvidence) {
		e.Roots = []RootAction{{Kind: derive.KindCreate, Signatories: L("Alice", "Bank")}}
	}))), outcome: P},
	{id: "A04", in: steps(one(includes("Charlie"), with(committed(nil), func(e *StepEvidence) {
		e.Roots = []RootAction{{Kind: derive.KindCreate, Signatories: L("Alice", "Bank")}}
	}))), outcome: F, reason: ReasonAuthorizers},
	{id: "A05", in: steps(one(exactly("Bob", "Alice"), with(committed(nil), func(e *StepEvidence) {
		e.Roots = []RootAction{{Kind: derive.KindExercise, Signatories: L("Alice", "Bob"), ActingParties: L("Alice", "Bob")}}
	}))), outcome: P},
	{id: "A06", in: steps(one(exactly("Alice"), with(committed(nil), func(e *StepEvidence) {
		e.Roots = []RootAction{{Kind: derive.KindExercise, Signatories: L("Bank"), ActingParties: L("Alice")}}
	}))), outcome: P},
	{id: "A07", in: steps(one(exactly("Alice"), with(committed(nil), func(e *StepEvidence) {
		e.Roots = []RootAction{{Kind: derive.KindExercise, Signatories: L("Alice"), ActingParties: L("Alice"), Interface: true}}
	}))), outcome: I, reason: "UNVERIFIED-SEMANTICS:C-06"},
	{id: "A08", in: steps(one(exactly("Alice"), with(committed(nil), func(e *StepEvidence) { e.Roots = nil }))), outcome: I, reason: ReasonOutcomeUnread},
	{id: "A09", in: steps(one(exactly("Alice"), rejected(""))), outcome: F, reason: ReasonStepRejected},
	{id: "A10", in: steps(one(exactly("Alice", "Bob"), with(committed(nil), func(e *StepEvidence) {
		e.Roots = []RootAction{{Kind: derive.KindCreate, Signatories: L("Alice")}, {Kind: derive.KindExercise, Signatories: L("Bank"), ActingParties: L("Bob")}}
	}))), outcome: P},
	{id: "A11", in: steps(one(exactly("Alice"), notRun)), outcome: I, reason: ReasonStepNotRun},

	// fails
	{id: "F01", in: steps(one(failsAs("authorization"), rejected("authorization"))), outcome: P},
	{id: "F02", in: steps(one(failsAs("authorization"), rejected("not_found"))), outcome: F, reason: ReasonCategoryMismatch},
	{id: "F03", in: func(t testing.TB) Input { return Input{Steps: one(failsAs("authorization"), committed(plain(t)))} }, outcome: F, reason: ReasonStepCommitted},
	{id: "F04", in: steps(one(failsAs("authorization"), rejected(""))), outcome: I, reason: ReasonCategoryUnknown},
	{id: "F05", in: steps(one(failsAs("authorization"), notRun)), outcome: I, reason: ReasonStepNotRun},

	// never
	{id: "I01", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(committed(plain(t)), committed(plain(t))), Invariants: never("Charlie")}
	}, outcome: P},
	{id: "I02", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(committed(plain(t)), with(committed(plain(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Alice", "Charlie") })), Invariants: never("Charlie")}
	}, outcome: F, reason: ReasonObservedPresent},
	{id: "I03", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(committed(plain(t)), with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: ReadTimeout} })), Invariants: never("Charlie")}
	}, outcome: I, reason: "INCOMPLETE-READ:TIMEOUT"},
	{id: "I04", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(rejected("authorization"), rejected("not_found")), Invariants: never("Charlie")}
	}, outcome: I, reason: ReasonNoEvidence},
	{id: "I05", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(committed(plain(t)), notRun), Invariants: never("Charlie")}
	}, outcome: I, reason: ReasonStepNotRun},
	{id: "I06", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(committed(plain(t)), rejected("authorization")), Invariants: never("Charlie")}
	}, outcome: P},
	{id: "I07", in: func(t testing.TB) Input {
		return Input{Steps: twoSteps(with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: ReadTimeout} }),
			with(committed(plain(t)), func(e *StepEvidence) { e.Reads = reads(ReadComplete, abc, "Charlie") })), Invariants: never("Charlie")}
	}, outcome: F, reason: ReasonObservedPresent},

	// aggregation
	{id: "G01", in: func(t testing.TB) Input {
		return Input{Steps: one(&scenario.Expect{Visible: []scenario.PartyTemplates{{Party: "Alice", Templates: L("Iou:Iou")}},
			NotVisible: []scenario.PartyTemplates{{Party: "Charlie", Templates: L("Iou:Iou")}}}, committed(plain(t)))}
	}, hasCode: true, code: exitcode.OK},
	{id: "G02", in: func(t testing.TB) Input {
		return Input{Steps: one(&scenario.Expect{Visible: []scenario.PartyTemplates{{Party: "Alice", Templates: L("Iou:Iou")}, {Party: "Charlie", Templates: L("Iou:Iou")}},
			NotVisible: []scenario.PartyTemplates{{Party: "Bob", Templates: L("Iou:Iou")}}}, with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Bob"] = PartyRead{Status: ReadTimeout} }))}
	}, hasCode: true, code: exitcode.AssertionFailed},
	{id: "G03", in: func(t testing.TB) Input {
		return Input{Steps: one(&scenario.Expect{Visible: []scenario.PartyTemplates{{Party: "Alice", Templates: L("Iou:Iou")}},
			NotVisible: []scenario.PartyTemplates{{Party: "Charlie", Templates: L("Iou:Iou")}}}, with(committed(plain(t)), func(e *StepEvidence) { e.CommitConfirmed = false }))}
	}, hasCode: true, code: exitcode.Inconclusive},
	{id: "G04", in: func(t testing.TB) Input { return Input{Steps: one(nil, committed(plain(t)))} }, hasCode: true, code: exitcode.Inconclusive},

	// refusals
	{id: "X01", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: "partial"} }))}
	}, err: ErrInvalidEvidence},
	{id: "X02", in: func(t testing.TB) Input {
		return Input{Steps: one(vis("Bob", "Iou:Iou"), committed(iface(t))), VerifiedCases: L("C-06")}
	}, err: ErrInvalidEvidence},
	{id: "X03", in: func(t testing.TB) Input {
		d := plain(t)
		delete(d.Templates, "c")
		return Input{Steps: one(vis("Alice", "Iou:Iou"), committed(d))}
	}, err: ErrInvalidEvidence},
	{id: "X04", in: func(t testing.TB) Input {
		s := twoSteps(committed(plain(t)), committed(plain(t)))
		s[1].ID = s[0].ID
		return Input{Steps: s}
	}, err: ErrInvalidEvidence},
	{id: "X05", in: steps(one(failsAs("authorization"), rejected("timeout"))), err: ErrInvalidEvidence},
	{id: "X06", in: steps(one(failsAs("authorization"), StepEvidence{Status: "done"})), err: ErrInvalidEvidence},
	{id: "X07", in: steps(one(exactly("Alice"), with(committed(nil), func(e *StepEvidence) { e.Roots = []RootAction{{Kind: derive.KindFetch}} }))), err: ErrInvalidEvidence},
	{id: "X08", in: func(t testing.TB) Input {
		return Input{Steps: one(failsAs("authorization"), with(committed(plain(t)), func(e *StepEvidence) { e.RejectCategory = "authorization" }))}
	}, err: ErrInvalidEvidence},
}

// charlieRead is a not_visible Charlie row whose Charlie read ended
// with status st (the rule 2 branches, N04 to N09).
func charlieRead(st ReadStatus) func(testing.TB) Input {
	return func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), with(committed(plain(t)), func(e *StepEvidence) { e.Reads["Charlie"] = PartyRead{Status: st} }))}
	}
}

// twoSteps names two steps s1 and s2 with no step-local assertions.
func twoSteps(a, b StepEvidence) []Step {
	return []Step{{ID: "s1", Evidence: a}, {ID: "s2", Evidence: b}}
}

// checkRow runs one row under cfg and returns its mismatches.
func checkRow(t testing.TB, r oracleRow, cfg config) []string {
	res, err := evaluate(r.in(t), cfg)
	if r.err != nil {
		var bad []string
		if !errors.Is(err, r.err) {
			bad = append(bad, "error = "+errText(err)+", want "+r.err.Error())
		}
		if res.Entries != nil {
			bad = append(bad, "partial result returned with an error")
		}
		return bad
	}
	if err != nil {
		return []string{"unexpected error " + err.Error()}
	}
	if r.hasCode {
		if got := res.Code(); got != r.code {
			return []string{"code = " + itoa(int(got)) + ", want " + itoa(int(r.code))}
		}
		return nil
	}
	if len(res.Entries) != 1 {
		return []string{"entries = " + itoa(len(res.Entries)) + ", want 1"}
	}
	e := res.Entries[0]
	if e.Outcome != r.outcome || e.Reason != r.reason {
		return []string{"got " + string(e.Outcome) + " " + e.Reason + ", want " + string(r.outcome) + " " + r.reason}
	}
	if e.Outcome == P && e.Reason != "" {
		return []string{"a pass carries a reason"}
	}
	if e.Outcome != P && e.Reason == "" {
		return []string{"a non-pass carries no reason"}
	}
	return nil
}

func errText(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// TestOracle runs every row of the design-note table.
func TestOracle(t *testing.T) {
	for _, r := range oracleRows {
		for _, m := range checkRow(t, r, fullGuards) {
			t.Errorf("%s: %s", r.id, m)
		}
	}
}

var oracleRowIDRe = regexp.MustCompile(`(?m)^\| ([VNAFIGX][0-9]{2}) \|`)

// TestOracleTableMatchesDesignNote keeps the written and tested tables
// in step: same ids, same order.
func TestOracleTableMatchesDesignNote(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "internal", "design", "m2-x3-evaluators.md"))
	if err != nil {
		t.Fatal(err)
	}
	var inDoc, inTest []string
	for _, m := range oracleRowIDRe.FindAllStringSubmatch(string(b), -1) {
		inDoc = append(inDoc, m[1])
	}
	for _, r := range oracleRows {
		inTest = append(inTest, r.id)
	}
	if strings.Join(inDoc, ",") != strings.Join(inTest, ",") {
		t.Fatalf("design note rows %v != test rows %v", inDoc, inTest)
	}
}

// TestEveryKindHasAFailingTwin: each assertion kind has at least one
// pass row and at least one fail row, so no evaluator can pass
// vacuously (a constant "pass" would fail the fail rows).
func TestEveryKindHasAFailingTwin(t *testing.T) {
	for _, kind := range []string{"V", "N", "A", "F", "I"} {
		var hasPass, hasFail bool
		for _, r := range oracleRows {
			if strings.HasPrefix(r.id, kind) {
				hasPass = hasPass || r.outcome == P
				hasFail = hasFail || r.outcome == F
			}
		}
		if !hasPass || !hasFail {
			t.Errorf("kind %s: pass row %v, fail row %v", kind, hasPass, hasFail)
		}
	}
}

// failingRows returns the ids of the rows that fail under cfg.
func failingRows(t *testing.T, cfg config) []string {
	var ids []string
	for _, r := range oracleRows {
		if len(checkRow(t, r, cfg)) > 0 {
			ids = append(ids, r.id)
		}
	}
	return ids
}

// TestEveryGuardIsNeeded switches each fail-closed guard off in turn
// and requires the rows that depend on it to fail: a guard whose
// removal no row notices would be untested.
func TestEveryGuardIsNeeded(t *testing.T) {
	cases := []struct {
		name string
		cfg  config
		rows []string
	}{
		{"completeness (rule 2)", config{derived: true, unverified: true, packages: true}, L("V04", "N04", "N05", "N06", "N07", "N08", "N09", "N10", "N11", "I03")},
		{"derived agreement (rule 1)", config{completeness: true, unverified: true, packages: true}, L("N03", "N12")},
		{"unverified semantics (rule 6)", config{completeness: true, derived: true, packages: true}, L("V07", "V12", "A07")},
		{"package names", config{completeness: true, derived: true, unverified: true}, L("V09", "N16")},
	}
	for _, c := range cases {
		ids := failingRows(t, c.cfg)
		for _, want := range c.rows {
			if !slices.Contains(ids, want) {
				t.Errorf("guard %s off: row %s still passes (failing rows %v)", c.name, want, ids)
			}
		}
	}
}

// TestOracleCheckerCanFail feeds checkRow wrong expectations.
func TestOracleCheckerCanFail(t *testing.T) {
	base := oracleRows[0]
	wrong := []oracleRow{base, base, base, base}
	wrong[0].outcome = F
	wrong[1].reason = ReasonDerivedMismatch
	wrong[2].err = ErrInvalidEvidence
	wrong[3].hasCode, wrong[3].code = true, exitcode.AssertionFailed
	for i, r := range wrong {
		if len(checkRow(t, r, fullGuards)) == 0 {
			t.Errorf("wrong expectation %d not reported", i)
		}
	}
}

// TestUnverifiedCasesAreSurfaced: the C-06, C-07 and C-08 flags that
// derive.Result.ReportDerived leaves out reach the assertion as an
// inconclusive reason and as evidence, for visible and not_visible.
func TestUnverifiedCasesAreSurfaced(t *testing.T) {
	lookup := mustDerive(t, iou, derive.Node{ID: "e", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"),
		Children: []derive.Node{{ID: "k", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice")}}})
	lookup.Templates["e"] = Template{ID: pkgID + ":Gate:Gate"}
	for _, c := range []struct {
		d    *Derived
		want string
	}{{iface(t), "C-06"}, {lookup, "C-07"}} {
		for _, e := range []*scenario.Expect{vis("Alice", "Iou:Iou"), notVis("Charlie", "Iou:Iou")} {
			ev := committed(c.d)
			ev.Reads = reads(ReadComplete, abc, "Alice")
			res, err := Evaluate(Input{Steps: one(e, ev)})
			if err != nil {
				t.Fatal(err)
			}
			got := res.Entries[0]
			if got.Outcome != I || got.Reason != "UNVERIFIED-SEMANTICS:"+c.want || !slices.Contains(got.Evidence["unverified"].([]string), c.want) {
				t.Errorf("%s %s: %s %s %v", c.want, got.ID, got.Outcome, got.Reason, got.Evidence)
			}
			if res.Code() == exitcode.OK {
				t.Errorf("%s: an unverified assertion exits 0", c.want)
			}
		}
	}
}

// TestErrorsDoNotEchoInput puts a marker into every refused input.
func TestErrorsDoNotEchoInput(t *testing.T) {
	const mark = "ZZMARKZZ"
	ins := []Input{
		{Steps: []Step{{ID: mark, Evidence: StepEvidence{Status: StepStatus(mark)}}}},
		{Steps: []Step{{ID: mark, Evidence: StepEvidence{Status: StepRejected, RejectCategory: mark}}}},
		{Steps: []Step{{ID: mark, Evidence: StepEvidence{Status: StepCommitted, Reads: map[string]PartyRead{mark: {Status: ReadStatus(mark)}}}}}},
		{VerifiedCases: L(mark)},
	}
	for i, in := range ins {
		_, err := Evaluate(in)
		if err == nil {
			t.Fatalf("input %d accepted", i)
		}
		if strings.Contains(err.Error(), mark) {
			t.Errorf("input %d: error echoes input: %q", i, err)
		}
	}
}

// TestAssertionsAndOrder pins the entry ids, their order, and the
// Report v1 projection.
func TestAssertionsAndOrder(t *testing.T) {
	d := plain(t)
	in := Input{Steps: []Step{{ID: "s1", Expect: &scenario.Expect{
		Visible:     []scenario.PartyTemplates{{Party: "Alice", Templates: L("Iou:Iou")}},
		NotVisible:  []scenario.PartyTemplates{{Party: "Charlie", Templates: L("Iou:Iou")}},
		Authorizers: &scenario.Authorizers{Exactly: L("Alice")}}, Evidence: committed(d)}},
		Invariants: never("Charlie")}
	res, err := Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range res.Assertions() {
		ids = append(ids, a.ID+"="+a.Outcome)
	}
	want := "s1.expect.visible[Alice][Iou:Iou]=pass,s1.expect.not_visible[Charlie][Iou:Iou]=pass,s1.expect.authorizers=pass,invariants[0].never=pass"
	if strings.Join(ids, ",") != want {
		t.Fatalf("ids = %s", strings.Join(ids, ","))
	}
	if res.Code() != exitcode.OK {
		t.Fatalf("code = %d", res.Code())
	}
}
