// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// This file keeps schemas/scenario.v1.json in step with the loader
// (criterion M2-X1, issue #287). The module has no JSON Schema
// library and may not gain one, so the file holds a small validator
// that supports exactly the keywords the schema uses. It refuses to
// run on a keyword it does not know, so the schema cannot start
// using a keyword that this test would silently ignore.
//
// Three kinds of check are made. The conformance check feeds every
// row of the oracle table to the schema and requires the schema to
// agree with the loader wherever JSON Schema can express the rule.
// The key check compares the property names, the category list, the
// template pattern and the limits of the schema with the Go
// constants. The self-tests (the failing twins) show that the
// validator and the key check can fail.

// schemaPath is the schema file, relative to this package.
var schemaPath = filepath.Join("..", "..", "schemas", "scenario.v1.json")

// annotationKeywords are schema keywords that never change a
// verdict.
var annotationKeywords = map[string]bool{"$schema": true, "$id": true, "title": true, "description": true, "$comment": true, "$defs": true}

// assertionKeywords are the keywords [schemaValidate] implements.
var assertionKeywords = map[string]bool{"type": true, "enum": true, "const": true, "required": true, "properties": true,
	"additionalProperties": true, "items": true, "minItems": true, "maxItems": true, "uniqueItems": true, "minLength": true, "maxLength": true,
	"pattern": true, "minProperties": true, "maxProperties": true, "oneOf": true, "not": true, "$ref": true}

// loadSchema reads and decodes the schema file.
func loadSchema(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(b) {
		t.Fatal("schemas/scenario.v1.json is not valid JSON")
	}
	var s map[string]any
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// schemaUnsupported returns the keywords used anywhere below node
// that [schemaValidate] does not implement, in the form
// "path: keyword". It walks subschemas through properties, $defs,
// items, additionalProperties, oneOf and not.
func schemaUnsupported(node map[string]any, path string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(node)) {
		if !annotationKeywords[k] && !assertionKeywords[k] {
			out = append(out, path+": "+k)
		}
	}
	for _, k := range []string{"properties", "$defs"} {
		if m, ok := node[k].(map[string]any); ok {
			for _, name := range slices.Sorted(maps.Keys(m)) {
				if sub, ok := m[name].(map[string]any); ok {
					out = append(out, schemaUnsupported(sub, path+"/"+k+"/"+name)...)
				}
			}
		}
	}
	for _, k := range []string{"items", "additionalProperties", "not"} {
		if sub, ok := node[k].(map[string]any); ok {
			out = append(out, schemaUnsupported(sub, path+"/"+k)...)
		}
	}
	if list, ok := node["oneOf"].([]any); ok {
		for i, e := range list {
			if sub, ok := e.(map[string]any); ok {
				out = append(out, schemaUnsupported(sub, fmt.Sprintf("%s/oneOf/%d", path, i))...)
			}
		}
	}
	return out
}

// schemaValidate checks v, a value decoded from JSON, against node,
// a subschema of root, and returns one text per violation (empty
// means valid). It implements only [assertionKeywords]; a keyword
// outside both keyword sets is reported as a violation so that an
// unknown keyword can never pass unnoticed.
func schemaValidate(root, node map[string]any, v any) []string {
	var out []string
	for k := range node {
		if !annotationKeywords[k] && !assertionKeywords[k] {
			out = append(out, "unsupported keyword "+k)
		}
	}
	if ref, ok := node["$ref"].(string); ok {
		target, found := schemaResolve(root, ref)
		if !found {
			return append(out, "unresolved $ref "+ref)
		}
		out = append(out, schemaValidate(root, target, v)...)
	}
	if t, ok := node["type"].(string); ok && !schemaIsType(v, t) {
		return append(out, fmt.Sprintf("want type %s", t))
	}
	if e, ok := node["enum"].([]any); ok && !slices.ContainsFunc(e, func(x any) bool { return reflect.DeepEqual(x, v) }) {
		out = append(out, fmt.Sprintf("%v is not in the enum", v))
	}
	if c, ok := node["const"]; ok && !reflect.DeepEqual(c, v) {
		out = append(out, fmt.Sprintf("%v is not the const %v", v, c))
	}
	switch x := v.(type) {
	case map[string]any:
		out = append(out, schemaObject(root, node, x)...)
	case []any:
		out = append(out, schemaArray(root, node, x)...)
	case string:
		if n, ok := node["minLength"].(float64); ok && float64(utf8.RuneCountInString(x)) < n {
			out = append(out, "string too short")
		}
		if n, ok := node["maxLength"].(float64); ok && float64(utf8.RuneCountInString(x)) > n {
			out = append(out, "string too long")
		}
		if p, ok := node["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(x) {
			out = append(out, fmt.Sprintf("%q does not match the pattern", x))
		}
	}
	if list, ok := node["oneOf"].([]any); ok {
		matches := 0
		for _, e := range list {
			if sub, ok := e.(map[string]any); ok && len(schemaValidate(root, sub, v)) == 0 {
				matches++
			}
		}
		if matches != 1 {
			out = append(out, fmt.Sprintf("oneOf matched %d subschemas, want exactly 1", matches))
		}
	}
	if sub, ok := node["not"].(map[string]any); ok && len(schemaValidate(root, sub, v)) == 0 {
		out = append(out, "matches a not subschema")
	}
	return out
}

// schemaObject applies the object keywords of node to x.
func schemaObject(root, node map[string]any, x map[string]any) []string {
	var out []string
	if req, ok := node["required"].([]any); ok {
		for _, r := range req {
			if _, present := x[r.(string)]; !present {
				out = append(out, fmt.Sprintf("missing required key %q", r))
			}
		}
	}
	if n, ok := node["minProperties"].(float64); ok && float64(len(x)) < n {
		out = append(out, "too few properties")
	}
	if n, ok := node["maxProperties"].(float64); ok && float64(len(x)) > n {
		out = append(out, "too many properties")
	}
	props, _ := node["properties"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(x)) {
		if sub, ok := props[k].(map[string]any); ok {
			for _, p := range schemaValidate(root, sub, x[k]) {
				out = append(out, k+": "+p)
			}
			continue
		}
		switch ap := node["additionalProperties"].(type) {
		case bool:
			if !ap {
				out = append(out, fmt.Sprintf("key %q is not allowed", k))
			}
		case map[string]any:
			for _, p := range schemaValidate(root, ap, x[k]) {
				out = append(out, k+": "+p)
			}
		}
	}
	return out
}

// schemaArray applies the array keywords of node to x.
func schemaArray(root, node map[string]any, x []any) []string {
	var out []string
	if n, ok := node["minItems"].(float64); ok && float64(len(x)) < n {
		out = append(out, "too few items")
	}
	if n, ok := node["maxItems"].(float64); ok && float64(len(x)) > n {
		out = append(out, "too many items")
	}
	if u, ok := node["uniqueItems"].(bool); ok && u {
		for i := range x {
			for j := i + 1; j < len(x); j++ {
				if reflect.DeepEqual(x[i], x[j]) {
					out = append(out, fmt.Sprintf("items %d and %d are equal", i, j))
				}
			}
		}
	}
	if sub, ok := node["items"].(map[string]any); ok {
		for i, e := range x {
			for _, p := range schemaValidate(root, sub, e) {
				out = append(out, fmt.Sprintf("[%d]: %s", i, p))
			}
		}
	}
	return out
}

// schemaIsType reports whether v, decoded from JSON, has JSON type t.
func schemaIsType(v any, t string) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "number", "integer":
		_, ok := v.(float64)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	}
	return false
}

// schemaResolve follows a local "#/a/b" reference from root.
func schemaResolve(root map[string]any, ref string) (map[string]any, bool) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	var cur any = root
	for _, part := range strings.Split(ref[2:], "/") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur = m[part]
	}
	m, ok := cur.(map[string]any)
	return m, ok
}

// yamlToJSONValue decodes YAML text to the value encoding/json would
// give for the same data, by going through JSON, so numbers are
// float64 and a timestamp is text.
func yamlToJSONValue(text string) (any, error) {
	var generic any
	if err := yaml.Unmarshal([]byte(text), &generic); err != nil {
		return nil, err
	}
	b, err := json.Marshal(generic)
	if err != nil {
		return nil, err
	}
	var out any
	return out, json.Unmarshal(b, &out)
}

// TestSchemaFileIsWellFormed checks that the schema is valid JSON,
// names the 2020-12 draft and the right id, uses only keywords the
// test validator implements, and has no unresolved reference.
func TestSchemaFileIsWellFormed(t *testing.T) {
	s := loadSchema(t)
	if s["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Errorf("$schema = %v", s["$schema"])
	}
	if id, _ := s["$id"].(string); !strings.HasSuffix(id, "/schemas/scenario.v1.json") {
		t.Errorf("$id = %v", s["$id"])
	}
	if bad := schemaUnsupported(s, "#"); len(bad) > 0 {
		t.Errorf("the schema uses keywords the validator does not implement: %v", bad)
	}
	raw, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`"\$ref": "([^"]+)"`).FindAllStringSubmatch(string(raw), -1) {
		if _, ok := schemaResolve(s, m[1]); !ok {
			t.Errorf("$ref %s does not resolve", m[1])
		}
	}
}

// TestSchemaValidatorCanFail is the failing twin of the validator:
// it shows that each keyword the schema relies on can reject, and
// that an unknown keyword is reported.
func TestSchemaValidatorCanFail(t *testing.T) {
	root := map[string]any{"$defs": map[string]any{"s": map[string]any{"type": "string"}}}
	cases := []struct {
		name   string
		schema string
		value  string
		valid  bool
	}{
		{"type ok", `{"type":"string"}`, `"a"`, true},
		{"type bad", `{"type":"string"}`, `1`, false},
		{"enum ok", `{"enum":[1,"1"]}`, `1`, true},
		{"enum bad", `{"enum":[1,"1"]}`, `2`, false},
		{"const bad", `{"const":false}`, `true`, false},
		{"required bad", `{"type":"object","required":["a"]}`, `{}`, false},
		{"additionalProperties false bad", `{"type":"object","properties":{"a":{}},"additionalProperties":false}`, `{"b":1}`, false},
		{"minItems bad", `{"type":"array","minItems":1}`, `[]`, false},
		{"uniqueItems bad", `{"type":"array","uniqueItems":true}`, `["a","a"]`, false},
		{"items bad", `{"type":"array","items":{"type":"string"}}`, `[1]`, false},
		{"pattern bad", `{"type":"string","pattern":"^a$"}`, `"b"`, false},
		{"maxLength bad", `{"type":"string","maxLength":1}`, `"ab"`, false},
		{"minProperties bad", `{"type":"object","minProperties":1}`, `{}`, false},
		{"maxProperties bad", `{"type":"object","maxProperties":1}`, `{"a":1,"b":2}`, false},
		{"oneOf none", `{"oneOf":[{"type":"string"},{"type":"number"}]}`, `true`, false},
		{"oneOf both", `{"oneOf":[{"type":"string"},{"minLength":1}]}`, `"a"`, false},
		{"not bad", `{"not":{"type":"string"}}`, `"a"`, false},
		{"ref bad", `{"$ref":"#/$defs/s"}`, `1`, false},
		{"ref ok", `{"$ref":"#/$defs/s"}`, `"a"`, true},
		{"unknown keyword", `{"format":"date"}`, `"a"`, false},
	}
	for _, c := range cases {
		var sch map[string]any
		if err := json.Unmarshal([]byte(c.schema), &sch); err != nil {
			t.Fatal(err)
		}
		var val any
		if err := json.Unmarshal([]byte(c.value), &val); err != nil {
			t.Fatal(err)
		}
		if got := len(schemaValidate(root, sch, val)) == 0; got != c.valid {
			t.Errorf("%s: valid = %v, want %v", c.name, got, c.valid)
		}
	}
	if len(schemaUnsupported(map[string]any{"properties": map[string]any{"a": map[string]any{"format": "x"}}}, "#")) == 0 {
		t.Error("schemaUnsupported missed a keyword nested in properties")
	}
}

// TestSchemaConformsToOracle feeds every document of the oracle
// table to the schema. An accept row must be valid. A reject row
// must be invalid unless its schema flag says the rule needs
// cross-references (the parties list, the order of steps) or the
// text is not plain data; those rows are skipped, and the
// design note lists them as the rules only the loader enforces.
func TestSchemaConformsToOracle(t *testing.T) {
	s := loadSchema(t)
	for _, r := range oracleRows {
		if r.want != nil && (r.schema == "loader" || r.schema == "yaml") {
			continue
		}
		for _, text := range r.oracleDocs() {
			v, err := yamlToJSONValue(text)
			if err != nil {
				t.Errorf("%s: cannot decode the document as plain data: %v", r.id, err)
				continue
			}
			problems := schemaValidate(s, s, v)
			if r.want == nil && len(problems) > 0 {
				t.Errorf("%s: the loader accepts this document but the schema refuses it: %v\n%s", r.id, problems, text)
			}
			if r.want != nil && len(problems) == 0 {
				t.Errorf("%s: the loader refuses this document (%v) but the schema accepts it\n%s", r.id, r.want, text)
			}
		}
	}
}

// TestSchemaAcceptsCorpus checks that every committed M1 corpus
// scenario is valid against the schema, so publishing the schema
// cannot make an editor flag a file that cdx test runs.
func TestSchemaAcceptsCorpus(t *testing.T) {
	s := loadSchema(t)
	files, err := filepath.Glob(filepath.Join("..", "..", "corpus", "*", "*.scenario.yaml"))
	if err != nil || len(files) < 5 {
		t.Fatalf("found %d corpus scenarios (%v)", len(files), err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		v, err := yamlToJSONValue(string(b))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if p := schemaValidate(s, s, v); len(p) > 0 {
			t.Errorf("%s: %v", f, p)
		}
	}
}

// schemaNode returns the subschema at the "/"-separated path of
// property and $defs names below root, or nil.
func schemaNode(root map[string]any, path ...string) map[string]any {
	cur := root
	for _, p := range path {
		next, _ := cur[p].(map[string]any)
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

// schemaKeyProblems compares the schema with the Go side and returns
// one text per difference: the property names of each object against
// keys (walk context to allowed keys), the category enum, the
// template pattern and length, the step id limit and the version
// values.
func schemaKeyProblems(s map[string]any, keys map[string][]string) []string {
	var out []string
	// where maps each walk context to the schema path of its object.
	where := map[string][]string{ctxRoot: nil, ctxStep: {"$defs", "step"}, ctxCreate: {"$defs", "create"}, ctxExercise: {"$defs", "exercise"},
		ctxExpect: {"$defs", "expect"}, ctxAuthorizers: {"$defs", "authorizers"}, ctxFails: {"$defs", "fails"}, ctxInvariant: {"$defs", "invariant"},
		ctxNever: {"$defs", "invariant", "properties", "never"}, ctxParticipant: {"$defs", "participant"}}
	for ctx, path := range where {
		node := schemaNode(s, path...)
		props := schemaNode(node, "properties")
		if props == nil {
			out = append(out, ctx+": the schema has no properties object")
			continue
		}
		if got, want := slices.Sorted(maps.Keys(props)), slices.Sorted(slices.Values(keys[ctx])); !slices.Equal(got, want) {
			out = append(out, fmt.Sprintf("%s: schema properties %v, loader keys %v", ctx, got, want))
		}
		if node["additionalProperties"] != false {
			out = append(out, ctx+": additionalProperties is not false")
		}
	}
	cat := schemaNode(s, "$defs", "fails", "properties", "category")
	if e, _ := cat["enum"].([]any); len(e) != len(failCategories) || !slices.EqualFunc(e, failCategories, func(a any, b string) bool { return a == b }) {
		out = append(out, fmt.Sprintf("category enum %v, FailCategories %v", e, failCategories))
	}
	tr := schemaNode(s, "$defs", "templateRef")
	if tr["pattern"] != templateRefPattern {
		out = append(out, fmt.Sprintf("templateRef pattern %v, loader %v", tr["pattern"], templateRefPattern))
	}
	if tr["maxLength"] != float64(maxTemplateRefBytes) {
		out = append(out, fmt.Sprintf("templateRef maxLength %v, loader %d", tr["maxLength"], maxTemplateRefBytes))
	}
	if id := schemaNode(s, "$defs", "step", "properties", "id"); id["maxLength"] != float64(selector.MaxStepID) {
		out = append(out, fmt.Sprintf("step id maxLength %v, selector.MaxStepID %d", id["maxLength"], selector.MaxStepID))
	}
	if v := schemaNode(s, "properties", "version"); !reflect.DeepEqual(v["enum"], []any{float64(1), "1"}) {
		out = append(out, fmt.Sprintf("version enum %v, loader accepts 1 and \"1\"", v["enum"]))
	}
	if m := schemaNode(s, "$defs", "authorizers", "properties", "minimalActAs"); m["const"] != false {
		out = append(out, "minimalActAs must be const false: true is refused as not supported yet")
	}
	return out
}

// TestSchemaKeysMatchLoader fails when the schema and the loader
// disagree on the names they accept at any level, on the category
// list, the template pattern, or the limits.
func TestSchemaKeysMatchLoader(t *testing.T) {
	if p := schemaKeyProblems(loadSchema(t), yamlKeys); len(p) > 0 {
		t.Errorf("schema and loader differ:\n%s", strings.Join(p, "\n"))
	}
}

// TestSchemaKeyCheckCanFail is the failing twin of the key check: a
// copy of the schema or of the loader's key table with one
// difference must be reported, for each kind of difference.
func TestSchemaKeyCheckCanFail(t *testing.T) {
	clone := func() map[string]any {
		var c map[string]any
		b, _ := json.Marshal(loadSchema(t))
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	mutations := map[string]func(s map[string]any){
		"a property removed": func(s map[string]any) { delete(schemaNode(s, "$defs", "expect", "properties"), "not_visible") },
		"a property added":   func(s map[string]any) { schemaNode(s, "$defs", "expect", "properties")["extra"] = map[string]any{} },
		"open object":        func(s map[string]any) { schemaNode(s, "$defs", "fails")["additionalProperties"] = true },
		"category dropped": func(s map[string]any) {
			schemaNode(s, "$defs", "fails", "properties", "category")["enum"] = []any{"authorization"}
		},
		"pattern changed":    func(s map[string]any) { schemaNode(s, "$defs", "templateRef")["pattern"] = ".*" },
		"max length changed": func(s map[string]any) { schemaNode(s, "$defs", "templateRef")["maxLength"] = float64(10) },
		"minimalActAs allowed": func(s map[string]any) {
			schemaNode(s, "$defs", "authorizers", "properties", "minimalActAs")["const"] = true
		},
		"version changed": func(s map[string]any) { schemaNode(s, "properties", "version")["enum"] = []any{float64(2)} },
	}
	for name, mutate := range mutations {
		s := clone()
		mutate(s)
		if len(schemaKeyProblems(s, yamlKeys)) == 0 {
			t.Errorf("%s: not reported", name)
		}
	}
	// A loader-side change: a key the schema does not list.
	keys := maps.Clone(yamlKeys)
	keys[ctxExpect] = append(slices.Clone(keys[ctxExpect]), "never")
	if len(schemaKeyProblems(loadSchema(t), keys)) == 0 {
		t.Error("a loader key missing from the schema was not reported")
	}
	if p := schemaKeyProblems(clone(), yamlKeys); len(p) > 0 {
		t.Errorf("the unmodified copy was reported: %v", p)
	}
}
