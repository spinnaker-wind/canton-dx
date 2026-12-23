// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

// Tests of the per-handler input caps (inputcaps.go, M4 slice S5a).

import (
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/scaffold"
)

// TestInputCapsEqualGrammar proves that no cap refuses a value that the
// field's own grammar accepts, and that none is looser than the grammar: for
// every field the longest valid value has exactly cap bytes, and one more
// byte is invalid by the grammar. So adding the caps changes no result.
func TestInputCapsEqualGrammar(t *testing.T) {
	rep := func(n int) string { return strings.Repeat("a", n) }
	t.Run("explain code", func(t *testing.T) {
		if !explainInputPattern.MatchString(rep(MaxErrorCodeInput)) || explainInputPattern.MatchString(rep(MaxErrorCodeInput+1)) {
			t.Errorf("cap %d is not the pattern's maximum", MaxErrorCodeInput)
		}
	})
	t.Run("project name", func(t *testing.T) {
		if scaffold.ValidateName(rep(MaxProjectNameInput)) != nil || scaffold.ValidateName(rep(MaxProjectNameInput+1)) == nil {
			t.Errorf("cap %d is not scaffold.MaxNameLen", MaxProjectNameInput)
		}
	})
	t.Run("template and schema name are not shorter than a valid value", func(t *testing.T) {
		for _, n := range scaffold.Templates {
			if len(n) > MaxTemplateInput {
				t.Errorf("template %q is longer than the cap %d", n, MaxTemplateInput)
			}
		}
		for _, n := range SchemaNames {
			if len(n) > MaxSchemaNameInput {
				t.Errorf("schema name %q is longer than the cap %d", n, MaxSchemaNameInput)
			}
		}
	})
	t.Run("paths", func(t *testing.T) {
		const suffix = ".scenario.yaml"
		ok := rep(MaxPathInput-len(suffix)) + suffix
		if mcpfs.CheckPath(ok) != nil || mcpfs.CheckPath(ok+"a") == nil || len(ok) != MaxPathInput {
			t.Errorf("cap %d is not mcpfs.MaxPathLen", MaxPathInput)
		}
	})
	t.Run("step id and party", func(t *testing.T) {
		if !idInputPattern.MatchString(rep(MaxStepIDInput)) || idInputPattern.MatchString(rep(MaxStepIDInput+1)) {
			t.Errorf("cap %d is not the pattern's maximum", MaxStepIDInput)
		}
	})
}

// TestInputCapsTable checks that InputCaps lists every string argument of
// every tool (read from the input structs by reflection) with the constant
// above, and nothing else. A new argument without a cap fails here.
func TestInputCapsTable(t *testing.T) {
	inputs := map[string]any{
		"cdx_explain_error":     ExplainErrorInput{},
		"cdx_scaffold_plan":     ScaffoldPlanInput{},
		"cdx_get_schema":        GetSchemaInput{},
		"cdx_validate_scenario": ValidateScenarioInput{},
		"cdx_inspect_step":      InspectStepInput{},
	}
	if len(InputCaps) != len(inputs) {
		t.Errorf("InputCaps has %d tools, want %d", len(InputCaps), len(inputs))
	}
	for tool, in := range inputs {
		typ := reflect.TypeOf(in)
		var args []string
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if f.Type.Kind() != reflect.String {
				t.Errorf("%s.%s is not a string: add a cap rule for its type", tool, f.Name)
				continue
			}
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			args = append(args, name)
			if c, ok := InputCaps[tool][name]; !ok || c <= 0 {
				t.Errorf("%s argument %q has no positive cap in InputCaps", tool, name)
			}
		}
		sort.Strings(args)
		var have []string
		for name := range InputCaps[tool] {
			have = append(have, name)
		}
		sort.Strings(have)
		if !reflect.DeepEqual(args, have) {
			t.Errorf("%s: InputCaps arguments %v, input struct %v", tool, have, args)
		}
	}
	want := map[string]map[string]int{
		"cdx_explain_error":     {"code": 80},
		"cdx_scaffold_plan":     {"name": 64, "template": 32},
		"cdx_get_schema":        {"name": 32},
		"cdx_validate_scenario": {"path": 200},
		"cdx_inspect_step":      {"report": 200, "stepId": 64, "party": 64},
	}
	if !reflect.DeepEqual(InputCaps, want) {
		t.Errorf("InputCaps = %v, want %v", InputCaps, want)
	}
}

// TestHandlersRefuseHugeInputs feeds every string argument of every handler
// a 16 MiB value (a good prefix would not matter: the length is the first
// test) and requires the documented code and that the call allocates less
// than 256 KiB, i.e. that no handler copies or scans the input before the
// cap (a ToLower, a conversion or a regexp over the whole value would
// allocate or take time proportional to it). The 16 MiB string is built
// once, before measuring.
func TestHandlersRefuseHugeInputs(t *testing.T) {
	huge := strings.Repeat("a", 16<<20)
	ws, _ := tempWorkspace(t, map[string]string{})
	type call func() *ToolError
	cases := []struct {
		name string
		want ErrorCode
		do   call
	}{
		{"explain code", CodeInput, func() *ToolError { _, e := ExplainError(ExplainErrorInput{Code: huge}); return e }},
		{"scaffold name", CodeInput, func() *ToolError {
			_, e := ScaffoldPlan(ScaffoldPlanInput{Name: huge, Template: "basic"})
			return e
		}},
		{"scaffold template", CodeInput, func() *ToolError {
			_, e := ScaffoldPlan(ScaffoldPlanInput{Name: "demo", Template: huge})
			return e
		}},
		{"schema name", CodeInput, func() *ToolError { _, e := GetSchema(GetSchemaInput{Name: huge}); return e }},
		{"validate path", CodePath, func() *ToolError {
			_, e := ValidateScenario(ws, ValidateScenarioInput{Path: huge})
			return e
		}},
		{"inspect report", CodePath, func() *ToolError { _, e := InspectStep(ws, InspectStepInput{Report: huge}); return e }},
		{"inspect stepId", CodeInput, func() *ToolError {
			_, e := InspectStep(ws, InspectStepInput{Report: "r.json", StepID: huge})
			return e
		}},
		{"inspect party", CodeInput, func() *ToolError {
			_, e := InspectStep(ws, InspectStepInput{Report: "r.json", StepID: "s1", Party: huge})
			return e
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			e := c.do()
			runtime.ReadMemStats(&after)
			if e == nil || e.Code != c.want {
				t.Fatalf("got %v, want code %s", e, c.want)
			}
			if grown := after.TotalAlloc - before.TotalAlloc; grown > 256<<10 {
				t.Errorf("the handler allocated %d bytes for a 16 MiB argument, want under 262144", grown)
			}
		})
	}
}

// TestScreenRefusesHugeValuesCheaply: Screen tests the byte length before
// it counts runes, so a huge value costs no scan and no allocation.
func TestScreenRefusesHugeValuesCheaply(t *testing.T) {
	huge := strings.Repeat("a", 16<<20)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got, ok := Screen(GrammarID, huge)
	runtime.ReadMemStats(&after)
	if ok || got != InvalidIdentifier {
		t.Errorf("Screen(huge) = %q, %v", got, ok)
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 64<<10 {
		t.Errorf("Screen allocated %d bytes", grown)
	}
}
