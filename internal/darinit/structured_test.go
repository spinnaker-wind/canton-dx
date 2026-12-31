// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

// Tests for starter scenarios covering record, enum, variant, and ContractId
// fields. Each generated scenario must load through the strict scenario
// loader, and templates that cdx init already scaffolded must keep
// byte-identical output.

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// renderPkg renders a synthetic package and returns the YAML text.
func renderPkg(t *testing.T, p lfPkg) (string, *RenderResult, error) {
	t.Helper()
	sum, err := InspectDARBytes(p.build(t), p.name+"-"+p.version+".dar")
	if err != nil {
		t.Fatalf("InspectDARBytes: %v", err)
	}
	res, err := RenderScenarioDetailed(sum, ".daml/dist/"+p.name+".dar", Options{})
	if res == nil {
		return "", nil, err
	}
	return string(res.YAML), res, err
}

// mustLoad writes yaml next to a copy of the DAR and loads it with the
// strict scenario loader and validator, which is the authority for the
// scenario format.
func mustLoad(t *testing.T, dar []byte, darName, yaml string) {
	t.Helper()
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".daml", "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".daml", "dist", darName), dar, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "s.scenario.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := scenario.LoadFile(proj, "s.scenario.yaml", scenario.YAMLLoader{})
	if err != nil {
		t.Fatalf("generated scenario does not load: %v\n%s", err, yaml)
	}
	if err := scenario.Validate(*doc, proj); err != nil {
		t.Fatalf("generated scenario does not validate: %v\n%s", err, yaml)
	}
}

func wantContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("generated scenario lacks %q:\n%s", w, got)
		}
	}
}

// invoicePkg mirrors the checked-in shapes fixture: an enum, a record, and a
// template using both.
func invoicePkg() lfPkg {
	return lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Side", form: "enum", ctors: []string{"Buy", "Sell"}},
			{module: "M", name: "Terms", form: "record", fields: []lfField{{"tenor", tInt()}, {"note", tText()}}},
			{module: "M", name: "Inv", form: "record", fields: []lfField{
				{"owner", tParty()}, {"side", tCon("M", "Side")}, {"terms", tCon("M", "Terms")},
				{"lines", tList(tCon("M", "Terms"))}, {"maybeSide", tOpt(tCon("M", "Side"))},
			}},
		},
		tpls: []lfTemplate{{"M", "Inv"}},
	}
}

func TestStructuredRecordAndEnumFieldsAreScaffolded(t *testing.T) {
	p := invoicePkg()
	got, res, err := renderPkg(t, p)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if res.Primary.Name != "Inv" || len(res.Skipped) != 0 {
		t.Errorf("primary=%s skipped=%d, want Inv and 0", res.Primary.QualifiedName(), len(res.Skipped))
	}
	wantContains(t, got,
		"        side: \"Buy\"\n",
		"        terms:\n          tenor: 1\n          note: \"example\"\n",
		"        lines: []\n",
		"        maybeSide: null\n",
	)
	mustLoad(t, p.build(t), "syn.dar", got)
}

func TestStructuredVariantFieldsAreScaffolded(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			// A variant whose first constructor carries a record payload.
			{module: "M", name: "Shape", form: "variant", fields: []lfField{
				{"Circle", tCon("M", "Shape.Circle")}, {"Dot", tB(0)}, {"Label", tText()},
			}},
			{module: "M", name: "Shape.Circle", form: "record", fields: []lfField{{"radius", tB(5)}, {"owner", tParty()}}},
			// A variant whose first constructor has no payload (Unit).
			{module: "M", name: "Flag", form: "variant", fields: []lfField{{"Off", tB(0)}, {"On", tText()}}},
			{module: "M", name: "Pic", form: "record", fields: []lfField{
				{"author", tParty()}, {"shape", tCon("M", "Shape")}, {"flag", tCon("M", "Flag")},
			}},
		},
		tpls: []lfTemplate{{"M", "Pic"}},
	}
	got, _, err := renderPkg(t, p)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	wantContains(t, got,
		"        shape:\n          tag: \"Circle\"\n          value:\n            radius: \"1.0\"\n            owner: $Owner\n",
		"        flag:\n          tag: \"Off\"\n          value: {}\n",
		"  - Owner\n",
	)
	mustLoad(t, p.build(t), "syn.dar", got)
}

func TestStructuredNestedRecordsAndInternedTypes(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "A", name: "Inner", form: "record", fields: []lfField{{"n", tInt()}}},
			{module: "B", name: "Outer", form: "record", fields: []lfField{{"inner", tCon("A", "Inner")}, {"who", tParty()}}},
			{module: "B", name: "Top", form: "record", fields: []lfField{{"o", tCon("B", "Outer")}, {"t", tIntern(0)}}},
		},
		tpls:     []lfTemplate{{"B", "Top"}},
		interned: []lfType{tText()},
	}
	got, _, err := renderPkg(t, p)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	wantContains(t, got, "        o:\n          inner:\n            n: 1\n          who: $Who\n", "        t: \"example\"\n")
	mustLoad(t, p.build(t), "syn.dar", got)
}

func TestStructuredGenericRecordIsInstantiated(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Box", form: "record", params: []string{"a"}, fields: []lfField{{"value", lfType{builtin: -1, param: "a", intern: -1}}}},
			{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"b", tCon("M", "Box", tInt())}}},
		},
		tpls: []lfTemplate{{"M", "Top"}},
	}
	got, _, err := renderPkg(t, p)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	wantContains(t, got, "        b:\n          value: 1\n")
}

func TestStructuredRecursiveTypesThroughListOrOptionalStop(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Tree", form: "record", fields: []lfField{{"kids", tList(tCon("M", "Tree"))}, {"parent", tOpt(tCon("M", "Tree"))}}},
			{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"tree", tCon("M", "Tree")}}},
		},
		tpls: []lfTemplate{{"M", "Top"}},
	}
	got, _, err := renderPkg(t, p)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	wantContains(t, got, "        tree:\n          kids: []\n          parent: null\n")
}

func TestStructuredDirectRecursionIsRefusedCleanly(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Node", form: "record", fields: []lfField{{"next", tCon("M", "Node")}}},
			{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"node", tCon("M", "Node")}}},
			{module: "M", name: "Ok", form: "record", fields: []lfField{{"owner", tParty()}}},
		},
		tpls: []lfTemplate{{"M", "Top"}, {"M", "Ok"}},
	}
	got, res, err := renderPkg(t, p)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if res.Primary.Name != "Ok" || len(res.Skipped) != 1 {
		t.Fatalf("primary=%s skipped=%d, want Ok and 1 skipped", res.Primary.Name, len(res.Skipped))
	}
	if !strings.Contains(got, "#   - M:Top (") {
		t.Errorf("skipped recursive template not listed:\n%s", got)
	}

	// Every template refused: the error names the reason.
	p.tpls = []lfTemplate{{"M", "Top"}}
	_, _, err = renderPkg(t, p)
	if !errors.Is(err, ErrNoScaffoldableTemplate) || !strings.Contains(err.Error(), "recursive type M:Node") {
		t.Fatalf("err = %v, want ErrNoScaffoldableTemplate naming the recursive type", err)
	}
}

func TestStructuredDepthLimitIsBounded(t *testing.T) {
	// A chain of nested records deeper than MaxStructuredDepth is refused,
	// and a chain at the limit is accepted.
	build := func(depth int) lfPkg {
		p := lfPkg{name: "syn", version: "0.1.0"}
		for i := 0; i < depth; i++ {
			next := tInt()
			if i+1 < depth {
				next = tCon("M", "R"+itoa(i+1))
			}
			p.datas = append(p.datas, lfData{module: "M", name: "R" + itoa(i), form: "record", fields: []lfField{{"next", next}}})
		}
		p.datas = append(p.datas, lfData{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"r", tCon("M", "R0")}}})
		p.tpls = []lfTemplate{{"M", "Top"}}
		return p
	}
	if _, _, err := renderPkg(t, build(MaxStructuredDepth-1)); err != nil {
		t.Errorf("chain within the depth limit refused: %v", err)
	}
	_, _, err := renderPkg(t, build(MaxStructuredDepth+4))
	if !errors.Is(err, ErrNoScaffoldableTemplate) || !strings.Contains(err.Error(), "nesting deeper than") {
		t.Errorf("deep chain err = %v, want refusal naming the nesting limit", err)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

func TestStructuredContractIdReferencesEarlierCreate(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			// Inv has no Party field, so its party score is 999 and Ticket,
			// which has one Party field, stays the chosen template.
			{module: "M", name: "Inv", form: "record", fields: []lfField{{"amount", tB(5)}}},
			{module: "M", name: "Ticket", form: "record", fields: []lfField{{"owner", tParty()}, {"ref", tCid(tCon("M", "Inv"))}}},
		},
		tpls: []lfTemplate{{"M", "Inv"}, {"M", "Ticket"}},
	}
	// Ticket has one Party field and Inv has none, so Ticket is primary.
	got, res, err := renderPkg(t, p)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if res.Primary.Name != "Ticket" {
		t.Fatalf("primary = %s", res.Primary.Name)
	}
	wantContains(t, got,
		"  - id: create-inv\n",
		"      template: \"#syn:M:Inv\"\n",
		"  - id: create-ticket\n",
		"        ref: \"$create-inv.created[M:Inv]\"\n",
	)
	if strings.Index(got, "id: create-inv\n") > strings.Index(got, "id: create-ticket\n") {
		t.Errorf("dependency create must come before the primary create:\n%s", got)
	}
	mustLoad(t, p.build(t), "syn.dar", got)
}

func TestStructuredContractIdWithoutTargetIsRefused(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			// The target template is defined in an imported package.
			{module: "M", name: "Ticket", form: "record", fields: []lfField{{"owner", tParty()}, {"ref", tCid(func() lfType { c := tCon("X", "Foreign"); c.foreign = true; return c }())}}},
		},
		tpls: []lfTemplate{{"M", "Ticket"}},
	}
	_, _, err := renderPkg(t, p)
	if !errors.Is(err, ErrNoScaffoldableTemplate) || !strings.Contains(err.Error(), "ContractId") {
		t.Fatalf("err = %v, want refusal explaining the ContractId target", err)
	}
}

func TestStructuredContractIdOfNonTemplateIsRefused(t *testing.T) {
	// Inv is a record in the main package but not a template, so no earlier
	// step can create a contract of it. The ContractId field is refused.
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Inv", form: "record", fields: []lfField{{"amount", tB(5)}}},
			{module: "M", name: "Ticket", form: "record", fields: []lfField{{"owner", tParty()}, {"ref", tCid(tCon("M", "Inv"))}}},
		},
		tpls: []lfTemplate{{"M", "Ticket"}},
	}
	_, _, err := renderPkg(t, p)
	if !errors.Is(err, ErrNoScaffoldableTemplate) || !strings.Contains(err.Error(), "ContractId of M:Inv, which is not a template") {
		t.Fatalf("err = %v, want refusal saying M:Inv is not a template", err)
	}
}

func TestStructuredContractIdCycleIsRefused(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "A", form: "record", fields: []lfField{{"owner", tParty()}, {"b", tCid(tCon("M", "B"))}}},
			{module: "M", name: "B", form: "record", fields: []lfField{{"owner", tParty()}, {"a", tCid(tCon("M", "A"))}}},
		},
		tpls: []lfTemplate{{"M", "A"}, {"M", "B"}},
	}
	_, _, err := renderPkg(t, p)
	if !errors.Is(err, ErrNoScaffoldableTemplate) || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("err = %v, want refusal naming the ContractId cycle", err)
	}
}

func TestStructuredMalformedTypeInputIsRefusedOrSkipped(t *testing.T) {
	cases := map[string]lfPkg{
		"interned index out of range": {name: "syn", version: "0.1.0",
			datas: []lfData{{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"x", tIntern(99)}}}},
			tpls:  []lfTemplate{{"M", "Top"}}},
		"interned self reference": {name: "syn", version: "0.1.0",
			datas:    []lfData{{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"x", tIntern(0)}}}},
			tpls:     []lfTemplate{{"M", "Top"}},
			interned: []lfType{tIntern(0)}},
		"unknown type constructor": {name: "syn", version: "0.1.0",
			datas: []lfData{{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"x", tCon("M", "Missing")}}}},
			tpls:  []lfTemplate{{"M", "Top"}}},
		"truncated type bytes": {name: "syn", version: "0.1.0",
			datas: []lfData{{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"x", lfType{builtin: -1, intern: -1, raw: []byte{0x1a, 0x7f}}}}}},
			tpls:  []lfTemplate{{"M", "Top"}}},
		"enum without constructors": {name: "syn", version: "0.1.0",
			datas: []lfData{
				{module: "M", name: "E", form: "enum"},
				{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"x", tCon("M", "E")}}},
			},
			tpls: []lfTemplate{{"M", "Top"}}},
		"contract id without argument": {name: "syn", version: "0.1.0",
			datas: []lfData{{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"x", tB(8)}}}},
			tpls:  []lfTemplate{{"M", "Top"}}},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			sum, err := InspectDARBytes(p.build(t), "syn-0.1.0.dar")
			if err != nil {
				if !errors.Is(err, ErrInvalidDAR) {
					t.Fatalf("inspect err = %v, want ErrInvalidDAR", err)
				}
				return
			}
			_, err = RenderScenarioDetailed(sum, ".daml/dist/syn.dar", Options{})
			if !errors.Is(err, ErrNoScaffoldableTemplate) {
				t.Fatalf("render err = %v, want ErrNoScaffoldableTemplate", err)
			}
		})
	}
}

func TestStructuredHostileNamesCannotInjectYAML(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "E", form: "enum", ctors: []string{"Buy\"\nsteps: []\n#"}},
			{module: "M", name: "V", form: "variant", fields: []lfField{{"A: b", tText()}}},
			{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"e", tCon("M", "E")}, {"v", tCon("M", "V")}}},
		},
		tpls: []lfTemplate{{"M", "Top"}},
	}
	sum, err := InspectDARBytes(p.build(t), "syn-0.1.0.dar")
	if err != nil {
		return // refusing the archive outright is acceptable
	}
	got, err := RenderScenario(sum, ".daml/dist/syn.dar", Options{})
	if err != nil {
		if !errors.Is(err, ErrNoScaffoldableTemplate) {
			t.Fatalf("render err = %v", err)
		}
		return
	}
	if strings.Contains(string(got), "\nsteps: []") {
		t.Fatalf("hostile constructor injected YAML:\n%s", got)
	}
	mustLoad(t, p.build(t), "syn.dar", string(got))
}

func TestStructuredRealShapesFixture(t *testing.T) {
	sh, err := InspectDAR("testdata/shapes-0.1.0.dar")
	if err != nil {
		t.Fatal(err)
	}
	res, err := RenderScenarioDetailed(sh, ".daml/dist/shapes-0.1.0.dar", Options{})
	if err != nil {
		t.Fatalf("shapes render: %v", err)
	}
	// Coin stays primary: it is still the scaffoldable template with the
	// fewest Party fields, so the scenario body is unchanged.
	if res.Primary.Name != "Coin" {
		t.Errorf("primary = %s, want Coin", res.Primary.Name)
	}
	if len(res.Skipped) != 0 {
		t.Errorf("skipped = %d, want 0 (Invoice and Ticket are now scaffoldable)", len(res.Skipped))
	}
	dar, _ := os.ReadFile("testdata/shapes-0.1.0.dar")
	mustLoad(t, dar, "shapes-0.1.0.dar", string(res.YAML))
}

func TestStructuredOutputDeterministic(t *testing.T) {
	p := invoicePkg()
	a, _, err := renderPkg(t, p)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		b, _, _ := renderPkg(t, p)
		if a != b {
			t.Fatal("output differs between runs")
		}
	}
}

// TestStructuredKeepsPreviouslyScaffoldedOutputByteIdentical pins the output
// of templates that cdx init already scaffolded before structured fields.
func TestStructuredKeepsPreviouslyScaffoldedOutputByteIdentical(t *testing.T) {
	for _, c := range []struct{ dar, want string }{
		{"c01-create-observers-0.0.1.dar", "testdata/golden/c01-create-observers.scenario.yaml"},
		{"shapes-0.1.0.dar", "testdata/golden/shapes.scenario.yaml"},
	} {
		sum, err := InspectDAR("testdata/" + c.dar)
		if err != nil {
			t.Fatal(err)
		}
		got, err := RenderScenario(sum, c.dar, Options{})
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(c.want)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s output changed:\n--- got\n%s\n--- want\n%s", c.dar, got, want)
		}
	}
}

func TestStructuredNeverOverwritesExistingFile(t *testing.T) {
	p := invoicePkg()
	got, _, err := renderPkg(t, p)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s.scenario.yaml")
	if err := os.WriteFile(path, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteScenario(path, []byte(got)); !errors.Is(err, ErrExists) {
		t.Fatalf("WriteScenario err = %v, want ErrExists", err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "keep me\n" {
		t.Fatalf("existing file was modified: %q", b)
	}
}

// TestStructuredShapesChangesOnlySkippedComments makes explicit that, for the
// checked-in shapes archive, the scenario body stays byte-identical to the
// output before structured fields and Coin stays the chosen template. The
// only differences are the removed "Skipped templates" comment and the
// removed "[has complex fields]" marks, because Invoice and Ticket can now
// be scaffolded. The earlier output is kept in
// testdata/golden/shapes-before-structured.scenario.yaml.
func TestStructuredShapesChangesOnlySkippedComments(t *testing.T) {
	sum, err := InspectDAR("testdata/shapes-0.1.0.dar")
	if err != nil {
		t.Fatal(err)
	}
	res, err := RenderScenarioDetailed(sum, "shapes-0.1.0.dar", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Primary.QualifiedName() != "Shapes:Coin" {
		t.Fatalf("primary = %s, want Shapes:Coin", res.Primary.QualifiedName())
	}
	before, err := os.ReadFile("testdata/golden/shapes-before-structured.scenario.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// dropComments removes the skipped-template block and the complex marks.
	dropComments := func(s string) string {
		var out []string
		inSkipped := false
		for _, l := range strings.Split(s, "\n") {
			if strings.HasPrefix(l, "# Skipped templates") {
				inSkipped = true
				continue
			}
			if inSkipped {
				if strings.HasPrefix(l, "#   - ") || l == "" {
					continue
				}
				inSkipped = false
			}
			out = append(out, strings.TrimSuffix(l, " [has complex fields]"))
		}
		return strings.Join(out, "\n")
	}
	if dropComments(string(before)) != dropComments(string(res.YAML)) {
		t.Errorf("shapes output changed beyond the skipped comments:\n--- got\n%s\n--- before\n%s", res.YAML, before)
	}
	if !strings.Contains(string(before), "# Skipped templates") || strings.Contains(string(res.YAML), "# Skipped templates") {
		t.Errorf("expected the skipped-templates comment before and not after")
	}
	if strings.Contains(string(res.YAML), "[has complex fields]") {
		t.Errorf("complex-field marks remain:\n%s", res.YAML)
	}
}
