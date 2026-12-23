// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"reflect"
	"testing"
)

// TestResultSourceTags applies the normative untrusted rule (the independent security reviewer
// L-5) to every result type of the S2 tools: every field is src-tagged,
// and every file field is covered by the result's untrusted list. A new
// field without a tag fails here.
func TestResultSourceTags(t *testing.T) {
	hit, terr := ExplainError(ExplainErrorInput{Code: "CONTRACT_NOT_FOUND"})
	if terr != nil {
		t.Fatal(terr)
	}
	unknown, terr := ExplainError(ExplainErrorInput{Code: "SOME_UNKNOWN_CODE"})
	if terr != nil {
		t.Fatal(terr)
	}
	plan, terr := ScaffoldPlan(ScaffoldPlanInput{Name: "demo", Template: "basic"})
	if terr != nil {
		t.Fatal(terr)
	}
	schema, terr := GetSchema(GetSchemaInput{Name: "report.v1"})
	if terr != nil {
		t.Fatal(terr)
	}
	results := []struct {
		v         any
		untrusted []string
	}{
		{hit, hit.Untrusted}, {unknown, unknown.Untrusted}, {plan, plan.Untrusted}, {schema, schema.Untrusted},
	}
	for _, r := range results {
		if err := CheckSources(r.v, r.untrusted); err != nil {
			t.Errorf("%T: %v", r.v, err)
		}
	}
	// The input types carry no src tags (they are not results) but every
	// exported field must have a json name, which the MCP schema uses.
	for _, in := range []any{ExplainErrorInput{}, ScaffoldPlanInput{}, GetSchemaInput{}} {
		ty := reflect.TypeOf(in)
		for i := 0; i < ty.NumField(); i++ {
			if ty.Field(i).Tag.Get("json") == "" {
				t.Errorf("%s.%s has no json tag", ty.Name(), ty.Field(i).Name)
			}
		}
	}
}
