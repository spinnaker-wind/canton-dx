// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

// Tests for explicit template selection with cdx init --template.

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func renderSelected(t *testing.T, p lfPkg, template string) (string, *RenderResult, error) {
	t.Helper()
	sum, err := InspectDARBytes(p.build(t), p.name+"-"+p.version+".dar")
	if err != nil {
		t.Fatalf("InspectDARBytes: %v", err)
	}
	res, err := RenderScenarioDetailed(sum, ".daml/dist/"+p.name+".dar", Options{Template: template})
	if res == nil {
		return "", nil, err
	}
	return string(res.YAML), res, err
}

func twoModulePkg() lfPkg {
	return lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "Alpha", name: "Note", form: "record", fields: []lfField{{"owner", tParty()}, {"label", tText()}}},
			{module: "Beta", name: "Note", form: "record", fields: []lfField{{"owner", tParty()}, {"reader", tParty()}}},
		},
		tpls: []lfTemplate{{"Alpha", "Note"}, {"Beta", "Note"}},
	}
}

func mixedPkg() lfPkg {
	p := invoicePkg()
	p.datas = append(p.datas, lfData{module: "M", name: "Coin", form: "record", fields: []lfField{{"owner", tParty()}, {"qty", tInt()}}})
	p.tpls = append(p.tpls, lfTemplate{"M", "Coin"})
	return p
}

func TestSelectTemplateChoosesNamedSimpleTemplate(t *testing.T) {
	p := mixedPkg()
	got, res, err := renderSelected(t, p, "M:Coin")
	if err != nil {
		t.Fatal(err)
	}
	if res.Primary.QualifiedName() != "M:Coin" {
		t.Fatalf("primary = %s, want M:Coin", res.Primary.QualifiedName())
	}
	wantContains(t, got, "template: "+quote("#syn:M:Coin"), "owner: $Owner")
	if strings.Contains(got, "side:") {
		t.Errorf("selected Coin scenario includes another template's fields:\n%s", got)
	}
	mustLoad(t, p.build(t), "syn.dar", got)
}

func quote(s string) string { return string(rune(34)) + s + string(rune(34)) }

func TestSelectTemplateChoosesStructuredTemplate(t *testing.T) {
	sum, err := InspectDAR("testdata/shapes-0.1.0.dar")
	if err != nil {
		t.Fatal(err)
	}
	res, err := RenderScenarioDetailed(sum, ".daml/dist/shapes-0.1.0.dar", Options{Template: "Shapes:Invoice"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Primary.QualifiedName() != "Shapes:Invoice" {
		t.Fatalf("primary = %s, want Shapes:Invoice", res.Primary.QualifiedName())
	}
	got := string(res.YAML)
	wantContains(t, got, "template: "+quote("#shapes:Shapes:Invoice"), "side: "+quote("Buy"), "terms:")
	mustLoad(t, mustRead(t, "testdata/shapes-0.1.0.dar"), "shapes-0.1.0.dar", got)
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSelectTemplateDistinguishesModules(t *testing.T) {
	p := twoModulePkg()
	got, res, err := renderSelected(t, p, "Beta:Note")
	if err != nil {
		t.Fatal(err)
	}
	if res.Primary.QualifiedName() != "Beta:Note" {
		t.Fatalf("primary = %s, want Beta:Note", res.Primary.QualifiedName())
	}
	wantContains(t, got, "template: "+quote("#syn:Beta:Note"), "reader:")
	if strings.Contains(got, "label:") {
		t.Errorf("Beta:Note scenario contains Alpha:Note field:\n%s", got)
	}
	mustLoad(t, p.build(t), "syn.dar", got)
}

func TestSelectTemplateRejectsInvalidNames(t *testing.T) {
	p := mixedPkg()
	sum, err := InspectDARBytes(p.build(t), "syn-0.1.0.dar")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Coin", "m:Coin", "M:coin", "M:Missing", "M:Coin:Extra", " M:Coin", "M:Coin ", "   ", "M:", ":Coin", "M:Co\nin", "M:Co\tin"} {
		_, err := RenderScenarioDetailed(sum, ".daml/dist/syn.dar", Options{Template: name})
		if err == nil {
			t.Errorf("template %q was accepted", name)
			continue
		}
		if !errors.Is(err, ErrInvalidTemplate) {
			t.Errorf("template %q: err = %v, want ErrInvalidTemplate", name, err)
		}
	}
}

func TestSelectTemplateRejectsUnfillableTemplate(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Node", form: "record", fields: []lfField{{"owner", tParty()}, {"next", tCon("M", "Node")}}},
			{module: "M", name: "Ok", form: "record", fields: []lfField{{"owner", tParty()}}},
		},
		tpls: []lfTemplate{{"M", "Node"}, {"M", "Ok"}},
	}
	_, _, err := renderSelected(t, p, "M:Node")
	if err == nil {
		t.Fatal("recursive template was accepted")
	}
	if !errors.Is(err, ErrNoScaffoldableTemplate) || !strings.Contains(err.Error(), "recursive") {
		t.Fatalf("err = %v, want unfillable recursive template", err)
	}
}

func TestDefaultOutputStaysByteIdentical(t *testing.T) {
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
			t.Errorf("%s default output changed", c.dar)
		}
		explicit, err := RenderScenarioDetailed(sum, c.dar, Options{Template: ""})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(explicit.YAML, want) {
			t.Errorf("%s empty template option changed default output", c.dar)
		}
	}
}

func TestSelectTemplateSameAsDefaultKeepsSteps(t *testing.T) {
	sum, err := InspectDAR("testdata/shapes-0.1.0.dar")
	if err != nil {
		t.Fatal(err)
	}
	def, err := RenderScenarioDetailed(sum, "shapes-0.1.0.dar", Options{})
	if err != nil {
		t.Fatal(err)
	}
	sel, err := RenderScenarioDetailed(sum, "shapes-0.1.0.dar", Options{Template: def.Primary.QualifiedName()})
	if err != nil {
		t.Fatal(err)
	}
	if sel.Primary.QualifiedName() != def.Primary.QualifiedName() {
		t.Fatalf("selected %s, default %s", sel.Primary.QualifiedName(), def.Primary.QualifiedName())
	}
	if !strings.Contains(string(sel.YAML), def.Primary.CreateTemplateRef(sum.PackageName)) {
		t.Errorf("selected output does not create the default template:\n%s", sel.YAML)
	}
}

func TestSelectTemplateDoesNotOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.scenario.yaml")
	if err := os.WriteFile(path, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := InspectDAR("testdata/shapes-0.1.0.dar")
	if err != nil {
		t.Fatal(err)
	}
	res, err := RenderScenarioDetailed(sum, "shapes-0.1.0.dar", Options{Template: "Shapes:Invoice"})
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteScenario(path, res.YAML); err == nil {
		t.Fatal("WriteScenario overwrote an existing file")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "keep me\n" {
		t.Fatalf("existing file changed: %q", b)
	}
}

func TestSelectTemplateKeepsContractIdDependency(t *testing.T) {
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Inv", form: "record", fields: []lfField{{"amount", tB(5)}}},
			{module: "M", name: "Ticket", form: "record", fields: []lfField{{"owner", tParty()}, {"ref", tCid(tCon("M", "Inv"))}}},
			{module: "M", name: "Coin", form: "record", fields: []lfField{{"owner", tParty()}, {"reader", tParty()}}},
		},
		tpls: []lfTemplate{{"M", "Inv"}, {"M", "Ticket"}, {"M", "Coin"}},
	}
	got, res, err := renderSelected(t, p, "M:Ticket")
	if err != nil {
		t.Fatal(err)
	}
	if res.Primary.QualifiedName() != "M:Ticket" {
		t.Fatalf("primary = %s, want M:Ticket", res.Primary.QualifiedName())
	}
	wantContains(t, got,
		"  - id: create-inv\n",
		"      template: "+quote("#syn:M:Inv")+"\n",
		"  - id: create-ticket\n",
		"        ref: "+quote("$create-inv.created[M:Inv]")+"\n",
	)
	if strings.Index(got, "id: create-inv\n") > strings.Index(got, "id: create-ticket\n") {
		t.Errorf("dependency create must come before the selected create:\n%s", got)
	}
	mustLoad(t, p.build(t), "syn.dar", got)
}

func TestSelectTemplateDoesNotReplaceSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.scenario.yaml")
	if err := os.WriteFile(target, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.scenario.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	sum, err := InspectDAR("testdata/shapes-0.1.0.dar")
	if err != nil {
		t.Fatal(err)
	}
	res, err := RenderScenarioDetailed(sum, "shapes-0.1.0.dar", Options{Template: "Shapes:Invoice"})
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteScenario(link, res.YAML); err == nil {
		t.Fatal("WriteScenario replaced a destination symlink")
	}
	b, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "keep me\n" {
		t.Fatalf("symlink target changed: %q", b)
	}
}
