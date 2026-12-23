// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcppolicy_test

// Parity between schemas/policy.v1.json (the public host contract) and the
// loader (M4 slice S6): every key, tool name and limit bound the loader
// accepts is in the schema, and the other way round. The schema is read as
// plain JSON, so no JSON Schema library is needed and go.mod is unchanged.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/spinnaker-wind/canton-dx/internal/mcppolicy"
)

// schemaDoc is the part of the schema file this test reads.
type schemaDoc struct {
	Schema               string   `json:"$schema"`
	Type                 string   `json:"type"`
	AdditionalProperties *bool    `json:"additionalProperties"`
	Required             []string `json:"required"`
	Properties           map[string]struct {
		Const                *int   `json:"const"`
		Type                 string `json:"type"`
		AdditionalProperties *bool  `json:"additionalProperties"`
		Items                *struct {
			Enum []string `json:"enum"`
		} `json:"items"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Minimum *int   `json:"minimum"`
			Maximum *int   `json:"maximum"`
		} `json:"properties"`
	} `json:"properties"`
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = append([]string{}, a...), append([]string{}, b...)
	sort.Strings(a)
	sort.Strings(b)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestSchemaMatchesLoader compares the schema with the loader's vocabulary.
func TestSchemaMatchesLoader(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "schemas", "policy.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s schemaDoc
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	if s.Schema != "https://json-schema.org/draft/2020-12/schema" {
		t.Errorf("$schema = %q", s.Schema)
	}
	if s.Type != "object" || s.AdditionalProperties == nil || *s.AdditionalProperties {
		t.Error("top level must be a closed object")
	}
	if !same(keys(s.Properties), mcppolicy.TopKeys) {
		t.Errorf("schema keys %v, loader keys %v", keys(s.Properties), mcppolicy.TopKeys)
	}
	if !same(s.Required, []string{"version"}) {
		t.Errorf("required = %v", s.Required)
	}
	if v := s.Properties["version"].Const; v == nil || *v != 1 {
		t.Error("version must be const 1")
	}
	tools := s.Properties["tools"]
	if tools.Items == nil || !same(tools.Items.Enum, mcppolicy.Tools) {
		t.Errorf("schema tools differ from loader tools %v", mcppolicy.Tools)
	}
	lim := s.Properties["limits"]
	if lim.AdditionalProperties == nil || *lim.AdditionalProperties {
		t.Error("limits must be a closed object")
	}
	var names []string
	for _, r := range mcppolicy.LimitRules {
		names = append(names, r.Name)
		p, ok := lim.Properties[r.Name]
		if !ok {
			t.Errorf("schema lacks limit %s", r.Name)
			continue
		}
		if p.Type != "integer" || p.Minimum == nil || p.Maximum == nil || *p.Minimum != r.Min || *p.Maximum != r.Max {
			t.Errorf("limit %s: schema bounds differ from loader (%d..%d)", r.Name, r.Min, r.Max)
		}
	}
	if !same(keys(lim.Properties), names) {
		t.Errorf("schema limits %v, loader limits %v", keys(lim.Properties), names)
	}
}

// TestSchemaAgreesWithLoaderOnGoldens validates every golden document with
// the real JSON Schema validator (github.com/google/jsonschema-go, already
// in go.sum as an indirect dependency of the SDK; importing it from a test
// does not change go.mod) and compares the verdict with the loader's.
func TestSchemaAgreesWithLoaderOnGoldens(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "schemas", "policy.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sch jsonschema.Schema
	if err := json.Unmarshal(data, &sch); err != nil {
		t.Fatal(err)
	}
	resolved, err := sch.Resolve(nil)
	if err != nil {
		t.Fatalf("schema does not resolve: %v", err)
	}
	for _, dir := range []string{"valid", "invalid"} {
		names, _ := filepath.Glob(filepath.Join("testdata", dir, "*.json"))
		for _, name := range names {
			doc, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			_, lerr := mcppolicy.Parse(doc)
			loaderOK := lerr == nil
			var inst any
			schemaOK := json.Unmarshal(doc, &inst) == nil && resolved.Validate(inst) == nil
			if dir == "valid" && (!loaderOK || !schemaOK) {
				t.Errorf("%s: valid golden refused (loader ok=%v, schema ok=%v)", name, loaderOK, schemaOK)
			}
			if loaderOK && !schemaOK {
				t.Errorf("%s: loader accepts a document the schema rejects", name)
			}
			if !loaderOK && schemaOK && !schemaOnlyExceptions[filepath.Base(name)] {
				t.Errorf("%s: loader refuses a document the schema accepts, not a documented loader-only rule", name)
			}
		}
	}
}

// schemaOnlyExceptions are invalid goldens that JSON Schema cannot refuse:
// duplicate keys and a second document disappear when the document is
// decoded, and uniqueItems is not checked here.
var schemaOnlyExceptions = map[string]bool{
	"duplicate-key.json":        true,
	"duplicate-nested-key.json": true,
	"two-documents.json":        true,
	"tools-duplicate.json":      true,
}
