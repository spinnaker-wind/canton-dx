// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// This file implements the expected-result oracle table of
// docs/design/m2-x1-scenario-schema.md (criterion M2-X1, issue
// #287). The table was written from SPEC-cdx-v0.3.md section 6, the
// M2 Spike B ruling, and the loader's fail-closed rules BEFORE the
// loader code, and every row below carries the verdict that table
// gives; no row was recorded from a run of the loader and then
// accepted. TestOracleTableMatchesDesignNote fails when a row id is
// in one place and not the other.

// oracleRow is one row of the oracle table: an input document built
// from the three fragments (or a whole document) and the verdict the
// spec demands.
type oracleRow struct {
	// id is the row id, "A" plus two digits for an accept row or "R"
	// plus two digits for a reject row. It is the key shared with the
	// design note's table.
	id string

	// issue, transfer and inv are YAML text added to the base
	// document (see oracleDoc): issue and transfer are one line added
	// at step level to the create step "issue" and the exercise step
	// "transfer"; inv is added at the top level. Empty adds nothing.
	issue, transfer, inv string

	// doc, when not empty, replaces the base document entirely.
	doc string

	// variants lists texts that replace the marker %V% in the
	// fragments, one document per variant; the row passes only when
	// every variant gives the verdict. Empty means one document with
	// no substitution. The marker %LONG% becomes a 300 letter
	// template reference.
	variants []string

	// want is the sentinel the loader (or Validate, see stage) must
	// return, matched with errors.Is. Nil means the document is
	// accepted by both.
	want error

	// stage is "" when the loader itself must give the verdict, or
	// "validate" when the loader must accept the text and the
	// verdict comes from [Validate].
	stage string

	// schema says how schemas/scenario.v1.json must treat a row that
	// the loader rejects: "" means the schema rejects it too,
	// "loader" means the rule needs the parties list or other
	// cross-references that JSON Schema cannot express (the schema
	// may accept), and "yaml" means the text is not representable as
	// plain data (a repeated key, an anchor), so it is skipped.
	schema string
}

// oracleRows is the table. Order is the design note's order.
var oracleRows = []oracleRow{
	{id: "A01", issue: `expect: {visible: {Alice: [Iou:Iou]}, not_visible: {Bob: [Iou:Iou], Charlie: [Iou:Iou]}}`, transfer: `expect: {authorizers: {exactly: [Alice]}, visible: {Bob: [Iou:Iou]}}`, inv: `invariants: [{never: {party: Charlie, sees: Iou:Iou}}]`, want: nil},
	{id: "A02", issue: `expect: {visible: {Alice: [Iou:Iou]}}`, want: nil},
	{id: "A03", issue: `expect: {not_visible: {Bob: [Iou:Iou, Iou:Receipt], Charlie: [Iou:Iou, Iou:Receipt]}}`, want: nil},
	{id: "A04", transfer: `expect: {authorizers: {exactly: [Alice, Bob]}}`, want: nil},
	{id: "A05", transfer: `expect: {authorizers: {includes: [Alice]}}`, want: nil},
	{id: "A06", transfer: `expect: {authorizers: {exactly: [Alice], minimalActAs: false}}`, want: nil},
	{id: "A07", transfer: `expect: {fails: {category: %V%}}`, variants: []string{`authorization`, `contention`, `not_found`, `interpretation`}, want: nil},
	{id: "A08", inv: `invariants: [{never: {party: Charlie, sees: Iou:Iou}}]`, want: nil},
	{id: "A09", inv: `invariants: [{never: {party: Charlie, sees: Iou:Iou}}, {never: {party: Bob, sees: Iou:Receipt}}]`, want: nil},
	{id: "A10", issue: `expect: {visible: {Alice: [%V%]}}`, variants: []string{`"#c01-create-observers:C01:ObservedNote"`, `Finance.Iou:Iou`, `"#pkg_1:A.B.C:T_1"`}, want: nil},
	{id: "A11", want: nil},
	{id: "R01", issue: `expect: {visibel: {Alice: [Iou:Iou]}}`, want: ErrUnknownField},
	{id: "R02", transfer: `expect: {authorizers: {exactely: [Alice]}}`, want: ErrUnknownField},
	{id: "R03", transfer: `expect: {fails: {code: authorization}}`, want: ErrUnknownField},
	{id: "R04", inv: `invariants: [{always: {party: Charlie, sees: Iou:Iou}}]`, want: ErrUnknownField},
	{id: "R05", inv: `invariants: [{never: {who: Charlie, sees: Iou:Iou}}]`, want: ErrUnknownField},
	{id: "R06", transfer: `expect: {authorizers: {exactly: [Alice], minimalActAs: true}}`, want: ErrUnsupported},
	{id: "R07", transfer: `expect: {authorizers: {minimalActAs: true}}`, want: ErrUnsupported},
	{id: "R08", transfer: `expect: {authorizers: {exactly: [Alice], minimalActAs: %V%}}`, variants: []string{`"true"`, `yes`, `1`, `~`, `[true]`}, want: ErrInvalidValue},
	{id: "R09", transfer: `expect: {fails: {category: %V%}}`, variants: []string{`auth`, `Authorization`, `"authorization "`, `input`, `environment`, `policy`, `internal`, `""`}, want: ErrInvalidAssertion},
	{id: "R10", transfer: `expect: {fails: {category: %V%}}`, variants: []string{`7`, `true`, `[authorization]`, `{a: b}`}, want: ErrInvalidValue},
	{id: "R11", transfer: `expect: {fails: %V%}`, variants: []string{`authorization`, `true`, `[authorization]`, `{}`}, want: ErrInvalidValue},
	{id: "R12", transfer: `expect: {fails: {category: authorization}, visible: {Bob: [Iou:Iou]}}`, want: ErrInvalidAssertion},
	{id: "R13", issue: `expect: %V%`, variants: []string{`{}`, `~`, `[]`, `[visible]`, `visible`}, want: ErrInvalidValue},
	{id: "R14", issue: `expect: {%V%}`, variants: []string{`visible: {}`, `not_visible: {}`, `visible: [Iou:Iou]`, `not_visible: Iou:Iou`}, want: ErrInvalidValue},
	{id: "R15", issue: `expect: {visible: {Alice: %V%}}`, variants: []string{`[]`, `Iou:Iou`, `[7]`, `[true]`, `[~]`, `[[Iou:Iou]]`}, want: ErrInvalidValue},
	{id: "R16", issue: `expect: {visible: {Alice: [%V%]}}`, variants: []string{`Iou`, `":Iou"`, `"Iou:"`, `Iou:Iou:Iou`, `"I ou:Iou"`, `"Iou:Iou;x"`, `"1Iou:Iou"`, `"#:Iou:Iou"`, `"#pkg:Iou"`, `"%LONG%"`}, want: ErrInvalidAssertion},
	{id: "R17", issue: `expect: {not_visible: {Bob: [Iou:Iou, Iou:Iou]}}`, want: ErrInvalidAssertion},
	{id: "R18", transfer: `expect: {authorizers: %V%}`, variants: []string{`{}`, `{exactly: []}`, `{includes: []}`, `{exactly: Alice}`, `{exactly: [7]}`, `~`}, want: ErrInvalidValue},
	{id: "R19", transfer: `expect: {authorizers: {exactly: [Alice], includes: [Alice]}}`, want: ErrInvalidAssertion},
	{id: "R20", transfer: `expect: {authorizers: {minimalActAs: false}}`, want: ErrInvalidAssertion},
	{id: "R21", transfer: `expect: {authorizers: {exactly: [Alice, Alice]}}`, want: ErrInvalidAssertion},
	{id: "R22", inv: `invariants: %V%`, variants: []string{`[]`, `{}`, `{never: {party: Charlie, sees: Iou:Iou}}`, `never`, `~`}, want: ErrInvalidValue},
	{id: "R23", inv: `invariants: [%V%]`, variants: []string{`{}`, `never`, `[never]`, `~`}, want: ErrInvalidValue},
	{id: "R24", inv: `invariants: [{never: %V%}]`, variants: []string{`{party: Charlie}`, `{sees: Iou:Iou}`, `{}`, `{party: 7, sees: Iou:Iou}`, `{party: Charlie, sees: [Iou:Iou]}`, `Charlie`}, want: ErrInvalidValue},
	{id: "R25", inv: `invariants: [{never: {party: Charlie, sees: "%V%"}}]`, variants: []string{`Iou`, `Iou:`, `a b:C`}, want: ErrInvalidAssertion},
	{id: "R26", issue: `expect: {visible: {Alice: [Iou:Iou]}, visible: {Bob: [Iou:Iou]}}`, want: ErrDuplicateKey, schema: "yaml"},
	{id: "R27", issue: `expect: {visible: &v {Alice: [Iou:Iou]}}`, want: ErrAnchor, schema: "yaml"},
	{id: "R30", issue: `expect: {visible: {Dave: [Iou:Iou]}}`, want: ErrUnknownParty, schema: "loader"},
	{id: "R31", issue: `expect: {not_visible: {Dave: [Iou:Iou]}}`, want: ErrUnknownParty, schema: "loader"},
	{id: "R32", issue: `expect: {visible: {$Alice: [Iou:Iou]}}`, want: ErrUnknownParty, schema: "loader"},
	{id: "R33", transfer: `expect: {authorizers: {includes: [Dave]}}`, want: ErrUnknownParty, schema: "loader"},
	{id: "R34", inv: `invariants: [{never: {party: Dave, sees: Iou:Iou}}]`, want: ErrUnknownParty, schema: "loader"},
	{id: "R35", issue: `expect: {visible: {Bob: [Iou:Iou]}, not_visible: {Bob: [Iou:Iou]}}`, want: ErrInvalidAssertion, schema: "loader"},
	{id: "R36", doc: `version: 1
name: oracle
dars: [lib/app.dar]
parties: [Alice, Bob, Charlie]
steps:
  - id: issue
    actAs: [Alice]
    exercise: {contract: "$transfer.created[Iou:Iou]", choice: Go, args: {}}
  - id: transfer
    actAs: [Alice]
    create: {template: "Iou:Iou", args: {issuer: $Alice}}
`, want: ErrDanglingRef, stage: "validate", schema: "loader"},
	{id: "R37", doc: `version: 1
name: oracle
dars: [lib/app.dar]
parties: [Alice, Bob, Charlie]
steps:
  - id: issue
    actAs: [Dave]
    create: {template: "Iou:Iou", args: {issuer: $Alice}}
`, want: ErrUnknownParty, stage: "validate", schema: "loader"},
}

// oracleBase is the document every row builds on: three parties, a
// create step "issue" and an exercise step "transfer" that uses the
// contract the first step creates. The markers are replaced by
// oracleDoc.
const oracleBase = `version: 1
name: oracle
dars: [lib/app.dar]
parties: [Alice, Bob, Charlie]
steps:
  - id: issue
    actAs: [Alice]
    create: {template: "Iou:Iou", args: {issuer: $Alice, owner: $Alice}}
@ISSUE@
  - id: transfer
    actAs: [Alice]
    exercise: {contract: "$issue.created[Iou:Iou]", choice: Transfer, args: {newOwner: $Bob}}
@TRANSFER@
@INV@
`

// oracleDocs returns the documents a row stands for: one per
// variant, or one when it has none.
func (r oracleRow) oracleDocs() []string {
	variants := r.variants
	if len(variants) == 0 {
		variants = []string{""}
	}
	out := make([]string, 0, len(variants))
	for _, v := range variants {
		text := r.doc
		if text == "" {
			indent := func(s string) string {
				if s == "" {
					return ""
				}
				return "    " + s + "\n"
			}
			text = strings.NewReplacer("@ISSUE@\n", indent(r.issue), "@TRANSFER@\n", indent(r.transfer), "@INV@\n", r.inv+"\n").Replace(oracleBase)
		}
		text = strings.NewReplacer("%V%", v, "%LONG%", strings.Repeat("A", 300)+":T").Replace(text)
		out = append(out, text)
	}
	return out
}

// oracleWorkspace returns a directory holding a non-empty
// lib/app.dar, so that Validate's DAR check passes and the verdict
// of a row comes from the rule under test.
func oracleWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "app.dar"), []byte("PK"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// checkOracleRow runs every document of r through the real load path
// (LoadReader with YAMLLoader) and Validate and returns what is wrong
// with the outcome: an empty result means the row holds. It is a
// function, not a subtest body, so that TestOracleHarnessCanFail can
// show that a wrong row is reported.
func checkOracleRow(r oracleRow, workspace string) []string {
	var problems []string
	for _, text := range r.oracleDocs() {
		doc, err := LoadReader(strings.NewReader(text), YAMLLoader{})
		if r.stage == "validate" {
			if err != nil {
				problems = append(problems, r.id+": the loader refused a document that only Validate should refuse: "+err.Error())
				continue
			}
			err = Validate(*doc, workspace)
		} else if err == nil && r.want != nil {
			// A load-stage refusal must come from the loader, before
			// the build and any JVM start; Validate runs later.
			problems = append(problems, r.id+": the loader accepted a document that it must refuse; document:\n"+text)
			continue
		} else if err == nil {
			err = Validate(*doc, workspace)
		}
		switch {
		case r.want == nil && err != nil:
			problems = append(problems, r.id+": want accept, got "+err.Error())
		case r.want != nil && err == nil:
			problems = append(problems, r.id+": want "+r.want.Error()+", got accept; document:\n"+text)
		case r.want != nil && !errors.Is(err, r.want):
			problems = append(problems, r.id+": want "+r.want.Error()+", got "+err.Error())
		case r.want != nil && r.stage != "validate" && !oracleLoadErrOK(err):
			problems = append(problems, r.id+": the loader error is not a *Error with an empty or line-only detail: "+err.Error())
		}
	}
	return problems
}

// oracleLoadErrOK reports whether a loader refusal has the shape the
// loader promises: an [*Error] whose Detail is empty, "line N", or
// the unknown-key form (the same rule as FuzzYAMLLoader), so that no
// party name or template text from the file is echoed.
func oracleLoadErrOK(err error) bool {
	var se *Error
	return errors.As(err, &se) && yamlDetailRe.MatchString(se.Detail)
}

// TestOracleTable runs every row of the oracle table. An accept row
// must load and pass Validate; a reject row must be refused with its
// sentinel, and the refusal is what makes cdx test exit 4 (the
// mapping is pinned in cmd/cdx by TestRunTestAssertionRefusals).
func TestOracleTable(t *testing.T) {
	ws := oracleWorkspace(t)
	seen := map[string]bool{}
	for _, r := range oracleRows {
		if seen[r.id] {
			t.Fatalf("row id %s appears twice", r.id)
		}
		seen[r.id] = true
		t.Run(r.id, func(t *testing.T) {
			for _, p := range checkOracleRow(r, ws) {
				t.Error(p)
			}
		})
	}
}

// TestOracleHarnessCanFail is the failing twin of TestOracleTable:
// it feeds the same checker rows with a deliberately wrong verdict
// and requires that the checker reports each one. Without it a
// checker that always returned no problems would let every row pass.
func TestOracleHarnessCanFail(t *testing.T) {
	ws := oracleWorkspace(t)
	wrong := []oracleRow{
		// An invalid input (an unknown key) claimed to be accepted.
		{id: "TWIN-1", issue: "expect: {visibel: {Alice: [Iou:Iou]}}", want: nil},
		// A valid input claimed to be refused.
		{id: "TWIN-2", issue: "expect: {visible: {Alice: [Iou:Iou]}}", want: ErrUnknownField},
		// minimalActAs: true claimed to be accepted: the Spike B ruling.
		{id: "TWIN-3", transfer: "expect: {authorizers: {exactly: [Alice], minimalActAs: true}}", want: nil},
		// A refusal with the wrong sentinel.
		{id: "TWIN-4", issue: "expect: {fails: {category: input}}", want: ErrUnknownField},
		// A Validate-stage row whose text the loader itself refuses.
		{id: "TWIN-5", issue: "expect: {visibel: {}}", want: ErrUnknownField, stage: "validate"},
	}
	for _, r := range wrong {
		if len(checkOracleRow(r, ws)) == 0 {
			t.Errorf("%s: the checker reported no problem for a wrong verdict", r.id)
		}
	}
	// A row that is right must produce no problem, so the checker
	// is not simply failing everything.
	good := oracleRow{id: "TWIN-OK", issue: "expect: {visible: {Alice: [Iou:Iou]}}", want: nil}
	if p := checkOracleRow(good, ws); len(p) != 0 {
		t.Errorf("a correct row was reported: %v", p)
	}
}

// oracleRowIDRe matches a row id at the start of a design note
// table row.
var oracleRowIDRe = regexp.MustCompile(`(?m)^\| ([AR][0-9]{2}) \|`)

// TestOracleTableMatchesDesignNote checks that the ids in
// [oracleRows] and the ids in the design note's table are the same
// set, in the same order, so the written oracle and the tested
// oracle cannot drift apart.
func TestOracleTableMatchesDesignNote(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "internal", "design", "m2-x1-scenario-schema.md"))
	if err != nil {
		t.Fatal(err)
	}
	var inDoc []string
	for _, m := range oracleRowIDRe.FindAllStringSubmatch(string(b), -1) {
		inDoc = append(inDoc, m[1])
	}
	var inTest []string
	for _, r := range oracleRows {
		inTest = append(inTest, r.id)
	}
	if strings.Join(inDoc, ",") != strings.Join(inTest, ",") {
		t.Errorf("design note rows %v\ntest rows        %v", inDoc, inTest)
	}
}

// TestSpikeBMinimalActAsIsRefusedAtLoad pins the one ruling that the
// M2 Day-1 Spike B made about this slice: authorizers.minimalActAs
// set to true is refused when the file is loaded, as "not supported
// yet", wrapping [ErrUnsupported] (cdx test: exit 4). The text of the
// message is part of the contract, so it is compared whole.
func TestSpikeBMinimalActAsIsRefusedAtLoad(t *testing.T) {
	text := strings.Replace(oracleBase, "@TRANSFER@\n", "    expect: {authorizers: {exactly: [Alice], minimalActAs: true}}\n", 1)
	text = strings.NewReplacer("@ISSUE@\n", "", "@INV@\n", "").Replace(text)
	doc, err := LoadReader(strings.NewReader(text), YAMLLoader{})
	const want = "scenario: unsupported feature: authorizers.minimalActAs is not supported yet; use exactly or includes: line 12"
	if doc != nil || !errors.Is(err, ErrUnsupported) || err == nil || err.Error() != want {
		t.Fatalf("got (%v, %v), want nil and %q", doc, err, want)
	}
}

// TestValidateChecksInMemoryAssertions checks that [Validate] applies
// the assertion rules to a Document that was built in Go, not read
// from a file, so a caller that skips the YAML loader is held to the
// same rules. Each row is one rule; every one must be refused.
func TestValidateChecksInMemoryAssertions(t *testing.T) {
	step := func(e *Expect) Document {
		return Document{Parties: []string{"Alice", "Bob"}, Steps: []Step{{ID: "a", ActAs: []string{"Alice"}, Create: &runner.Create{Template: "M:T"}, Expect: e}}}
	}
	pt := func(party string, templates ...string) []PartyTemplates {
		return []PartyTemplates{{Party: party, Templates: templates}}
	}
	cases := []struct {
		name string
		doc  Document
		want error
	}{
		{"valid visible", step(&Expect{Visible: pt("Alice", "M:T")}), nil},
		{"valid fails", step(&Expect{Fails: &FailsExpect{Category: "not_found"}}), nil},
		{"valid exactly", step(&Expect{Authorizers: &Authorizers{Exactly: []string{"Alice", "Bob"}}}), nil},
		{"valid invariant", Document{Parties: []string{"Alice", "Bob"}, Steps: step(nil).Steps, Invariants: []Invariant{{Never: &Never{Party: "Bob", Sees: "M:T"}}}}, nil},
		{"zero Expect", step(&Expect{}), ErrInvalidAssertion},
		{"empty party list", step(&Expect{Visible: []PartyTemplates{{Party: "Alice"}}}), ErrInvalidAssertion},
		{"bad category", step(&Expect{Fails: &FailsExpect{Category: "input"}}), ErrInvalidAssertion},
		{"empty category", step(&Expect{Fails: &FailsExpect{}}), ErrInvalidAssertion},
		{"fails plus visible", step(&Expect{Fails: &FailsExpect{Category: "authorization"}, Visible: pt("Alice", "M:T")}), ErrInvalidAssertion},
		{"unknown party", step(&Expect{NotVisible: pt("Dave", "M:T")}), ErrUnknownParty},
		{"party twice", step(&Expect{Visible: append(pt("Alice", "M:T"), pt("Alice", "M:U")...)}), ErrInvalidAssertion},
		{"bad template", step(&Expect{Visible: pt("Alice", "no-colon")}), ErrInvalidAssertion},
		{"repeated template", step(&Expect{Visible: pt("Alice", "M:T", "M:T")}), ErrInvalidAssertion},
		{"visible and not_visible", step(&Expect{Visible: pt("Bob", "M:T"), NotVisible: pt("Bob", "M:T")}), ErrInvalidAssertion},
		{"authorizers empty", step(&Expect{Authorizers: &Authorizers{}}), ErrInvalidAssertion},
		{"authorizers both", step(&Expect{Authorizers: &Authorizers{Exactly: []string{"Alice"}, Includes: []string{"Bob"}}}), ErrInvalidAssertion},
		{"authorizers unknown", step(&Expect{Authorizers: &Authorizers{Includes: []string{"Dave"}}}), ErrUnknownParty},
		{"authorizers repeat", step(&Expect{Authorizers: &Authorizers{Exactly: []string{"Bob", "Bob"}}}), ErrInvalidAssertion},
		{"empty invariant", Document{Parties: []string{"Alice"}, Steps: step(nil).Steps, Invariants: []Invariant{{}}}, ErrInvalidAssertion},
		{"invariant unknown party", Document{Parties: []string{"Alice"}, Steps: step(nil).Steps, Invariants: []Invariant{{Never: &Never{Party: "Dave", Sees: "M:T"}}}}, ErrUnknownParty},
		{"invariant bad template", Document{Parties: []string{"Alice"}, Steps: step(nil).Steps, Invariants: []Invariant{{Never: &Never{Party: "Alice", Sees: ""}}}}, ErrInvalidAssertion},
	}
	for _, c := range cases {
		err := Validate(c.doc, "")
		if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

// TestHasAssertions checks the question cdx test asks before it
// refuses to run: a document with an expect block or an invariant
// has assertions, one without does not.
func TestHasAssertions(t *testing.T) {
	plain := Document{Steps: []Step{{ID: "a"}}}
	withExpect := Document{Steps: []Step{{ID: "a"}, {ID: "b", Expect: &Expect{}}}}
	withInv := Document{Steps: []Step{{ID: "a"}}, Invariants: []Invariant{{}}}
	if plain.HasAssertions() || !withExpect.HasAssertions() || !withInv.HasAssertions() {
		t.Errorf("HasAssertions: plain %v, expect %v, invariants %v; want false, true, true", plain.HasAssertions(), withExpect.HasAssertions(), withInv.HasAssertions())
	}
}

// TestFailCategoriesIsACopy checks that [FailCategories] hands out a
// copy and lists the four words of the design note, in order.
func TestFailCategoriesIsACopy(t *testing.T) {
	got := FailCategories()
	if strings.Join(got, ",") != "authorization,contention,not_found,interpretation" {
		t.Fatalf("FailCategories() = %v", got)
	}
	got[0] = "changed"
	if FailCategories()[0] != "authorization" {
		t.Error("FailCategories shares its backing array with the caller")
	}
}

// TestCorpusScenariosHoldAssertions checks every committed corpus
// scenario loads with the real loader and passes the schema (see
// TestSchemaAcceptsCorpusAndOracleAccepts for the schema side). Since
// issue #292 slice 2 each corpus case carries the expect blocks of
// the oracle table in docs/design/m2-test-runner-corpus.md section 3,
// so every one must now hold assertions (before slice 2 the M1 cases
// held none, which this test used to pin).
func TestCorpusScenariosHoldAssertions(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "corpus", "*", "*.scenario.yaml"))
	if err != nil || len(files) < 5 {
		t.Fatalf("found %d corpus scenarios (%v); want at least the five M1 cases", len(files), err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := LoadReader(strings.NewReader(string(b)), YAMLLoader{})
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if !doc.HasAssertions() {
			t.Errorf("%s: a corpus scenario holds no assertions", f)
		}
	}
}
