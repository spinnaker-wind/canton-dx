// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Generated JSON Schema reference and its drift check (milestone M5,
// slice M5-S3b, the schema part of criterion M5-X3 of ADR 0011:
// "CLI reference, exit codes, schema references, MCP tool reference and
// error catalog are regenerated in memory and equal the committed
// pages").
//
// docs/reference/schemas.md is generated, never written by hand. The
// generator lives in this test file, so it is test-only and changes no
// runtime behaviour. It reads every file schemas/*.json of the checkout
// (it only reads them; schemas/ is a protected path and is not changed),
// parses each one with an order-preserving JSON reader, and renders:
//
//   - an overview table: file, title, $id, number of top-level
//     properties;
//   - for every schema: the file, $id, $schema dialect, title,
//     description, root type, whether other properties are allowed, and
//     the required top-level properties;
//   - for every schema: one property table per object, first the root
//     object ("Top-level properties"), then every object that is nested
//     inside a property (for example "limits"), then every definition of
//     $defs, in file order. Each table lists, for every property in file
//     order, whether it is required, its type, its constraints (enum,
//     const, pattern, lengths, ranges, item counts, uniqueness, item
//     type) and its description.
//
// Object-level rules that are not properties (oneOf, not) are listed
// under the table of the object they belong to.
//
// TestSchemasReferenceNoDrift regenerates the page in memory and requires
// the committed docs/reference/schemas.md to be byte-for-byte equal. It
// also requires every schema file and every property name of every object
// to appear in the committed page, and checks that two generations give
// the same bytes.
//
// TestSchemasReferencePlantedTwins is the planted failing twin. It
// changes one schema file or the committed page in memory, one defect at
// a time, and requires schemasRefProblems to report it: a new property,
// a renamed property, a changed type, description, required list or
// constraint, a changed title, $id or top-level description, an added or
// removed schema file, and any difference of the committed bytes.
//
// Regeneration: when a schema changes on purpose, rewrite the page with
//
//	CDX_UPDATE_SCHEMAS_REF=1 go test ./internal/docscheck -run TestSchemasReferenceNoDrift
//
// and commit the result. The variable is read only by this test.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// schemasRefRel is the generated page, relative to the repository root.
const schemasRefRel = "docs/reference/schemas.md"

// schemasDir is the directory that holds the schema files.
const schemasDir = "schemas"

// ---------------------------------------------------------------------------
// Order-preserving JSON
// ---------------------------------------------------------------------------

// ojson is one JSON value that keeps the order of object members, so the
// rendered page follows the order of the schema file.
type ojson struct {
	kind byte              // 'o' object, 'a' array, 's' string, 'n' number, 'b' bool, 'z' null
	str  string            // string value, or the literal text of a number
	b    bool              // bool value
	keys []string          // object member names, in file order
	obj  map[string]*ojson // object members by name
	arr  []*ojson          // array elements, in order
}

// get returns the member key of an object, or nil.
func (j *ojson) get(key string) *ojson {
	if j == nil || j.kind != 'o' {
		return nil
	}
	return j.obj[key]
}

// text returns the value as display text: a string as it is, a number as
// written, a bool as true or false, null as null, an array of scalars
// joined with ", ", and an object as compact JSON. A nil node (a missing
// member) gives "".
func (j *ojson) text() string {
	if j == nil {
		return ""
	}
	switch j.kind {
	case 's', 'n':
		return j.str
	case 'b':
		return strconv.FormatBool(j.b)
	case 'z':
		return "null"
	case 'a':
		parts := make([]string, 0, len(j.arr))
		for _, e := range j.arr {
			parts = append(parts, e.text())
		}
		return strings.Join(parts, ", ")
	}
	return j.compact()
}

// compact returns the value as compact JSON with members in file order.
func (j *ojson) compact() string {
	var b strings.Builder
	switch j.kind {
	case 's':
		q, _ := json.Marshal(j.str)
		b.Write(q)
	case 'n':
		b.WriteString(j.str)
	case 'b':
		b.WriteString(strconv.FormatBool(j.b))
	case 'z':
		b.WriteString("null")
	case 'a':
		b.WriteByte('[')
		for i, e := range j.arr {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(e.compact())
		}
		b.WriteByte(']')
	case 'o':
		b.WriteByte('{')
		for i, k := range j.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			q, _ := json.Marshal(k)
			b.Write(q)
			b.WriteByte(':')
			b.WriteString(j.obj[k].compact())
		}
		b.WriteByte('}')
	}
	return b.String()
}

// strings returns the elements of an array as display text, or nil.
func (j *ojson) strings() []string {
	if j == nil || j.kind != 'a' {
		return nil
	}
	out := make([]string, 0, len(j.arr))
	for _, e := range j.arr {
		out = append(out, e.text())
	}
	return out
}

// parseOJSON parses exactly one JSON value from data and keeps member
// order. A repeated member name or trailing data is an error.
func parseOJSON(data []byte) (*ojson, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseOJSONValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after the JSON value")
	}
	return v, nil
}

// parseOJSONValue reads one value from dec.
func parseOJSONValue(dec *json.Decoder) (*ojson, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := &ojson{kind: 'o', obj: map[string]*ojson{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := kt.(string)
				if !ok {
					return nil, errors.New("object member name is not a string")
				}
				if _, dup := o.obj[k]; dup {
					return nil, fmt.Errorf("repeated member %q", k)
				}
				v, err := parseOJSONValue(dec)
				if err != nil {
					return nil, err
				}
				o.keys = append(o.keys, k)
				o.obj[k] = v
			}
			if _, err := dec.Token(); err != nil { // the closing '}'
				return nil, err
			}
			return o, nil
		case '[':
			a := &ojson{kind: 'a'}
			for dec.More() {
				v, err := parseOJSONValue(dec)
				if err != nil {
					return nil, err
				}
				a.arr = append(a.arr, v)
			}
			if _, err := dec.Token(); err != nil { // the closing ']'
				return nil, err
			}
			return a, nil
		}
		return nil, fmt.Errorf("unexpected delimiter %q", t)
	case string:
		return &ojson{kind: 's', str: t}, nil
	case json.Number:
		return &ojson{kind: 'n', str: t.String()}, nil
	case bool:
		return &ojson{kind: 'b', b: t}, nil
	case nil:
		return &ojson{kind: 'z'}, nil
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

// ---------------------------------------------------------------------------
// Loading the schemas
// ---------------------------------------------------------------------------

// schemaFile is one parsed schema file.
type schemaFile struct {
	name string // the file name, for example "scenario.v1.json"
	doc  *ojson // the parsed document
}

// schemaFilesFromBytes parses the given files (name to bytes) and returns
// them sorted by name. The planted twins use it to change one file.
func schemaFilesFromBytes(files map[string][]byte) ([]schemaFile, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]schemaFile, 0, len(names))
	for _, n := range names {
		doc, err := parseOJSON(files[n])
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", schemasDir, n, err)
		}
		if doc.kind != 'o' {
			return nil, fmt.Errorf("%s/%s: the schema is not a JSON object", schemasDir, n)
		}
		out = append(out, schemaFile{name: n, doc: doc})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no %s/*.json files found", schemasDir)
	}
	return out, nil
}

// loadSchemaFiles reads every schemas/*.json file under root.
func loadSchemaFiles(root string) (map[string][]byte, error) {
	matches, err := filepath.Glob(filepath.Join(root, schemasDir, "*.json"))
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, m := range matches {
		b, err := os.ReadFile(m)
		if err != nil {
			return nil, err
		}
		files[filepath.Base(m)] = b
	}
	return files, nil
}

// ---------------------------------------------------------------------------
// Rendering helpers shared by the generated reference pages of M5-S3b
// ---------------------------------------------------------------------------

// codeIfNotEmpty returns s as an inline code span, or "-" when s is empty.
func codeIfNotEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return codeSpan(s)
}

// codeSpan returns s as a Markdown inline code span. A backtick inside s
// is kept by using a longer fence; a leading or trailing backtick gets a
// padding space.
func codeSpan(s string) string {
	if s == "" {
		return ""
	}
	longest, run := 0, 0
	for _, c := range s {
		if c == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	pad := ""
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		pad = " "
	}
	return fence + pad + s + pad + fence
}

// mdText returns s as Markdown prose in a table cell or paragraph: runs of
// whitespace become single spaces, and "|", "<" and ">" are escaped.
func mdText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return mdCell(s)
}

// typeText returns the type of a subschema: "$ref <target>" for a
// reference, its "type" (joined with " or " when it is a list), "const"
// for a constant, "enum" for an enumeration without a type, "oneOf" for a
// choice without a type, else "-".
func typeText(sub *ojson) string {
	if sub != nil && sub.kind == 'b' {
		if sub.b {
			return "any"
		}
		return "none"
	}
	if sub == nil || sub.kind != 'o' {
		return "-"
	}
	if r := sub.get("$ref"); r != nil {
		return "$ref " + codeSpan(r.text())
	}
	if t := sub.get("type"); t != nil {
		if t.kind == 'a' {
			return strings.Join(t.strings(), " or ")
		}
		return t.text()
	}
	if sub.get("const") != nil {
		return "const"
	}
	if sub.get("enum") != nil {
		return "enum"
	}
	if sub.get("oneOf") != nil {
		return "oneOf"
	}
	return "-"
}

// constraintText lists the constraints of a subschema, separated by "; ",
// or "-" when it has none.
func constraintText(sub *ojson) string {
	if sub == nil || sub.kind != 'o' {
		return "-"
	}
	var parts []string
	if e := sub.get("enum"); e != nil {
		var vals []string
		for _, v := range e.arr {
			vals = append(vals, codeSpan(v.compact()))
		}
		parts = append(parts, "enum: "+strings.Join(vals, ", "))
	}
	if c := sub.get("const"); c != nil {
		parts = append(parts, "const: "+codeSpan(c.compact()))
	}
	for _, k := range []string{"pattern", "format"} {
		if v := sub.get(k); v != nil {
			parts = append(parts, k+": "+codeSpan(v.text()))
		}
	}
	for _, k := range []string{"minLength", "maxLength", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf", "minItems", "maxItems", "minProperties", "maxProperties"} {
		if v := sub.get(k); v != nil {
			parts = append(parts, k+": "+v.text())
		}
	}
	if v := sub.get("uniqueItems"); v != nil {
		parts = append(parts, "uniqueItems: "+v.text())
	}
	if it := sub.get("items"); it != nil && it.kind == 'o' {
		item := "items: " + typeText(it)
		if c := constraintText(it); c != "-" {
			item += " (" + c + ")"
		}
		parts = append(parts, item)
	}
	if ap := sub.get("additionalProperties"); ap != nil {
		if ap.kind == 'o' {
			parts = append(parts, "additionalProperties: "+typeText(ap))
		} else {
			parts = append(parts, "additionalProperties: "+ap.text())
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, "; ")
}

// objectRules lists the rules of an object schema that are not
// properties: oneOf alternatives and not rules.
func objectRules(obj *ojson) []string {
	var rules []string
	if oo := obj.get("oneOf"); oo != nil && oo.kind == 'a' {
		var alts []string
		for _, alt := range oo.arr {
			var parts []string
			for _, n := range alt.get("required").strings() {
				parts = append(parts, "requires "+codeSpan(n))
			}
			for _, x := range alt.get("not").get("required").strings() {
				parts = append(parts, "without "+codeSpan(x))
			}
			if len(parts) == 0 {
				parts = append(parts, codeSpan(alt.compact()))
			}
			alts = append(alts, strings.Join(parts, " and "))
		}
		rules = append(rules, "oneOf: exactly one of: "+strings.Join(alts, "; or ")+".")
	}
	if n := obj.get("not"); n != nil {
		if r := n.get("required"); r != nil {
			var names []string
			for _, x := range r.strings() {
				names = append(names, codeSpan(x))
			}
			rules = append(rules, "not: "+strings.Join(names, " and ")+" must not appear together.")
		} else {
			rules = append(rules, "not: "+codeSpan(n.compact()))
		}
	}
	return rules
}

// containsString reports whether list holds s.
func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// writePropertyTable writes the property table of one object schema, then
// its object-level rules.
func writePropertyTable(b *strings.Builder, obj *ojson) {
	props := obj.get("properties")
	if props == nil || props.kind != 'o' || len(props.keys) == 0 {
		b.WriteString("This object has no named properties.\n\n")
	} else {
		req := obj.get("required").strings()
		b.WriteString("| Property | Required | Type | Constraints | Description |\n|---|---|---|---|---|\n")
		for _, name := range props.keys {
			sub := props.obj[name]
			required := "no"
			if containsString(req, name) {
				required = "yes"
			}
			desc := mdText(sub.get("description").text())
			if desc == "" {
				desc = "-"
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n", codeSpan(name), required, typeText(sub), constraintText(sub), desc)
		}
		b.WriteString("\n")
	}
	rules := objectRules(obj)
	for _, r := range rules {
		b.WriteString("- " + r + "\n")
	}
	if len(rules) > 0 {
		b.WriteString("\n")
	}
}

// labelledObject is an object schema that has named properties, with a
// Markdown label that says where it is in the schema file.
type labelledObject struct {
	label string
	doc   *ojson
	plain bool // true for a definition that has no named properties (listed with its type and constraints)
}

// nestedPropertyObjects returns, in document order, every object schema
// below the root of d that has named properties, and every definition of
// $defs that has none (marked plain): objects nested in a
// property, the item schema of an array property, the value schema of
// additionalProperties, and every definition of $defs, including objects
// nested inside them. The label is built from the property names, for
// example "`steps` items" or "definition `step`".
func nestedPropertyObjects(d *ojson) []labelledObject {
	var out []labelledObject
	var walk func(x *ojson, label string)
	walk = func(x *ojson, label string) {
		if x == nil || x.kind != 'o' {
			return
		}
		for _, k := range x.keys {
			v := x.obj[k]
			switch k {
			case "properties", "$defs":
				if v.kind != 'o' {
					continue
				}
				for _, name := range v.keys {
					sub := v.obj[name]
					var l string
					switch {
					case k == "$defs" && label == "":
						l = "definition " + codeSpan(name)
					case k == "$defs":
						l = label + ", definition " + codeSpan(name)
					case label == "":
						l = codeSpan(name)
					default:
						l = label + " / " + codeSpan(name)
					}
					if p := sub.get("properties"); p != nil && p.kind == 'o' {
						out = append(out, labelledObject{label: l, doc: sub})
					} else if k == "$defs" {
						out = append(out, labelledObject{label: l, doc: sub, plain: true})
					}
					walk(sub, l)
				}
			case "items", "additionalProperties":
				if v.kind != 'o' {
					continue
				}
				l := label
				if l != "" {
					l += " " + k
				}
				if p := v.get("properties"); p != nil && p.kind == 'o' && l != "" {
					out = append(out, labelledObject{label: l, doc: v})
				}
				walk(v, l)
			}
		}
	}
	walk(d, "")
	return out
}

// codeList returns the names as inline code spans joined with ", ", or
// "-" when there are none.
func codeList(names []string) string {
	if len(names) == 0 {
		return "-"
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, codeSpan(n))
	}
	return strings.Join(out, ", ")
}

// renderSchemas renders the whole page.
func renderSchemas(files []schemaFile) string {
	var b strings.Builder
	b.WriteString("# cdx JSON Schema reference\n\n")
	b.WriteString("<!-- Generated file. Do not edit by hand. See the note below. -->\n\n")
	b.WriteString("**Who this is for / You will need.** Anyone who writes or edits a cdx\n")
	b.WriteString("scenario file, a `cdx test` report or an MCP policy file and wants one\n")
	b.WriteString("page that lists the JSON Schemas under `schemas/` with every property,\n")
	b.WriteString("its type and its constraints. You need nothing but a text editor.\n")
	b.WriteString("Reading this page does not contact a ledger or a network.\n\n")
	b.WriteString("This page is **generated** from the files `schemas/*.json` of this tree.\n")
	b.WriteString("It is generated, so edits made here are overwritten. The test\n")
	b.WriteString("`TestSchemasReferenceNoDrift` in `internal/docscheck/schemas_ref_test.go`\n")
	b.WriteString("regenerates it in memory and fails when the committed page differs. After\n")
	b.WriteString("a deliberate change to a schema, regenerate it with\n")
	b.WriteString("`CDX_UPDATE_SCHEMAS_REF=1 go test ./internal/docscheck -run TestSchemasReferenceNoDrift`\n")
	b.WriteString("and commit the result.\n\n")
	b.WriteString("The strict loaders in the Go code stay the authority: a file that passes\n")
	b.WriteString("its schema can still be refused by rules that JSON Schema cannot express.\n")
	b.WriteString("Each schema's description names them.\n\n")

	b.WriteString("## Schemas\n\n| File | Title | `$id` | Top-level properties |\n|---|---|---|---|\n")
	for _, f := range files {
		n := 0
		if p := f.doc.get("properties"); p != nil && p.kind == 'o' {
			n = len(p.keys)
		}
		fmt.Fprintf(&b, "| [`%s/%s`](#%s) | %s | %s | %d |\n", schemasDir, f.name, schemaAnchor(f.name), mdText(f.doc.get("title").text()), codeIfNotEmpty(f.doc.get("$id").text()), n)
	}
	b.WriteString("\n")

	for _, f := range files {
		d := f.doc
		fmt.Fprintf(&b, "## %s/%s\n\n", schemasDir, f.name)
		b.WriteString("| Field | Value |\n|---|---|\n")
		fmt.Fprintf(&b, "| File | %s |\n", codeSpan(schemasDir+"/"+f.name))
		fmt.Fprintf(&b, "| `$id` | %s |\n", codeIfNotEmpty(d.get("$id").text()))
		fmt.Fprintf(&b, "| `$schema` | %s |\n", codeIfNotEmpty(d.get("$schema").text()))
		fmt.Fprintf(&b, "| Title | %s |\n", mdText(d.get("title").text()))
		fmt.Fprintf(&b, "| Root type | %s |\n", typeText(d))
		ap := "-"
		if v := d.get("additionalProperties"); v != nil {
			ap = v.text()
		}
		fmt.Fprintf(&b, "| Additional properties | %s |\n", ap)
		fmt.Fprintf(&b, "| Required properties | %s |\n\n", codeList(d.get("required").strings()))
		if desc := mdText(d.get("description").text()); desc != "" {
			b.WriteString(desc + "\n\n")
		}

		fmt.Fprintf(&b, "### %s: top-level properties\n\n", f.name)
		writePropertyTable(&b, d)
		for _, n := range nestedPropertyObjects(d) {
			if n.plain {
				fmt.Fprintf(&b, "### %s: %s\n\n", f.name, n.label)
				if desc := mdText(n.doc.get("description").text()); desc != "" {
					b.WriteString(desc + "\n\n")
				}
				fmt.Fprintf(&b, "- Type: %s\n- Constraints: %s\n", typeText(n.doc), constraintText(n.doc))
				rules := objectRules(n.doc)
				for _, r := range rules {
					b.WriteString("- " + r + "\n")
				}
				b.WriteString("\n")
				continue
			}
			fmt.Fprintf(&b, "### %s: properties of %s\n\n", f.name, n.label)
			if desc := mdText(n.doc.get("description").text()); desc != "" {
				b.WriteString(desc + "\n\n")
			}
			writePropertyTable(&b, n.doc)
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// schemaAnchor returns the GitHub anchor of the heading "## schemas/<name>".
func schemaAnchor(name string) string {
	s := strings.ToLower(schemasDir + "/" + name)
	var b strings.Builder
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteRune(c)
		case c == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// The drift check
// ---------------------------------------------------------------------------

// schemaPropertyNames returns every property name that appears anywhere in
// the schema (top level, nested objects, definitions), sorted, without
// duplicates.
func schemaPropertyNames(j *ojson) []string {
	seen := map[string]bool{}
	var walk func(x *ojson)
	walk = func(x *ojson) {
		if x == nil {
			return
		}
		switch x.kind {
		case 'o':
			for _, k := range x.keys {
				if k == "properties" && x.obj[k].kind == 'o' {
					for _, p := range x.obj[k].keys {
						seen[p] = true
					}
				}
				walk(x.obj[k])
			}
		case 'a':
			for _, e := range x.arr {
				walk(e)
			}
		}
	}
	walk(j)
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// schemasRefProblems compares the committed page with the schemas and
// returns one message per problem. It reports a schema file or a property
// name that the page does not name, and any difference between the
// committed bytes and the regenerated page.
func schemasRefProblems(committed string, files []schemaFile) []string {
	var problems []string
	gen := renderSchemas(files)
	for _, f := range files {
		if !strings.Contains(committed, schemasDir+"/"+f.name) {
			problems = append(problems, fmt.Sprintf("%s does not name schema %s/%s", schemasRefRel, schemasDir, f.name))
		}
		for _, p := range schemaPropertyNames(f.doc) {
			if !strings.Contains(committed, codeSpan(p)) {
				problems = append(problems, fmt.Sprintf("%s does not name property %s of %s/%s", schemasRefRel, p, schemasDir, f.name))
			}
		}
	}
	if committed != gen {
		problems = append(problems, fmt.Sprintf("%s differs from the generated reference (%s); regenerate it with CDX_UPDATE_SCHEMAS_REF=1", schemasRefRel, firstDiff(committed, gen)))
	}
	return problems
}

// TestSchemasReferenceNoDrift checks the committed page against the
// schemas of this checkout.
func TestSchemasReferenceNoDrift(t *testing.T) {
	raw, err := loadSchemaFiles(root(t))
	if err != nil {
		t.Fatal(err)
	}
	files, err := schemaFilesFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	gen := renderSchemas(files)
	files2, err := schemaFilesFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	if gen2 := renderSchemas(files2); gen != gen2 {
		t.Fatal("two generations of the schemas reference differ; the generator is not deterministic")
	}
	p := filepath.Join(root(t), filepath.FromSlash(schemasRefRel))
	if os.Getenv("CDX_UPDATE_SCHEMAS_REF") == "1" {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(gen), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", schemasRefRel)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range schemasRefProblems(string(b), files) {
		t.Error(pr)
	}
}

// TestSchemasReferencePlantedTwins plants one defect at a time in a copy
// of the schema files or of the committed page and requires
// schemasRefProblems to report it. The unplanted case must report nothing.
func TestSchemasReferencePlantedTwins(t *testing.T) {
	raw, err := loadSchemaFiles(root(t))
	if err != nil {
		t.Fatal(err)
	}
	files, err := schemaFilesFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	committed := renderSchemas(files)

	// editSchema returns a copy of raw in which the text old of file is
	// replaced once by repl. The test fails when old is not found, so a
	// plant can never be silently empty.
	editSchema := func(t *testing.T, file, old, repl string) map[string][]byte {
		t.Helper()
		out := map[string][]byte{}
		for k, v := range raw {
			out[k] = v
		}
		s, ok := replaceOnce(string(raw[file]), old, repl)
		if !ok {
			t.Fatalf("plant text %q not found in %s", old, file)
		}
		out[file] = []byte(s)
		return out
	}
	editPage := func(t *testing.T, old, repl string) string {
		t.Helper()
		s, ok := replaceOnce(committed, old, repl)
		if !ok {
			t.Fatalf("plant text %q not found in the page", old)
		}
		return s
	}
	copyRaw := func() map[string][]byte {
		out := map[string][]byte{}
		for k, v := range raw {
			out[k] = v
		}
		return out
	}

	for _, tc := range []struct {
		name   string
		schema func(t *testing.T) map[string][]byte // changed schema files, nil for unchanged
		page   func(t *testing.T) string            // changed page, nil for unchanged
		want   []string                             // substrings that must each appear in some problem
	}{
		{name: "unplanted"},
		{
			name: "new top-level property in scenario.v1",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "scenario.v1.json", "\"properties\": {\n    \"version\": {", "\"properties\": {\n    \"planted\": { \"type\": \"string\" },\n    \"version\": {")
			},
			want: []string{"does not name property planted", "differs from the generated reference"},
		},
		{
			name: "property renamed in policy.v1 limits",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "policy.v1.json", "\"maxConcurrent\": {", "\"maxConcurrentRenamed\": {")
			},
			want: []string{"does not name property maxConcurrentRenamed", "differs from the generated reference"},
		},
		{
			name: "changed property type",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "scenario.v1.json", "\"name\": {\n      \"type\": \"string\"", "\"name\": {\n      \"type\": \"integer\"")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed property description",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "scenario.v1.json", "A title for the scenario.", "A planted title for the scenario.")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed required list",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "scenario.v1.json", "\"steps\"\n  ],", "\"steps\",\n    \"name\"\n  ],")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed constraint",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "policy.v1.json", "\"maximum\": 10", "\"maximum\": 11")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed title",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "report.v1.json", "\"title\": \"", "\"title\": \"Planted ")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed $id",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "report.v1.json", "report.v1.json\"", "report.v2.json\"")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed top-level description",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "policy.v1.json", "\"description\": \"A policy file", "\"description\": \"Planted. A policy file")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed oneOf rule in a definition",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "scenario.v1.json", "\"oneOf\"", "\"anyOf\"")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "new schema file",
			schema: func(t *testing.T) map[string][]byte {
				out := copyRaw()
				out["planted.v1.json"] = []byte(`{"$id":"planted","title":"planted","type":"object","properties":{"plantedKey":{"type":"string"}}}`)
				return out
			},
			want: []string{"does not name schema schemas/planted.v1.json", "does not name property plantedKey", "differs from the generated reference"},
		},
		{
			name: "schema file removed",
			schema: func(t *testing.T) map[string][]byte {
				out := copyRaw()
				delete(out, "policy.v1.json")
				return out
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "definition property renamed",
			schema: func(t *testing.T) map[string][]byte {
				return editSchema(t, "scenario.v1.json", "\"template\": {", "\"templatePlanted\": {")
			},
			want: []string{"does not name property templatePlanted", "differs from the generated reference"},
		},
		{
			name: "one word edited in the committed page",
			page: func(t *testing.T) string {
				return editPage(t, "# cdx JSON Schema reference", "# cdx JSON Schemas reference")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "property row deleted from the committed page",
			page: func(t *testing.T) string {
				lines := strings.Split(committed, "\n")
				for i, l := range lines {
					if strings.HasPrefix(l, "| `roots` |") {
						return strings.Join(append(append([]string{}, lines[:i]...), lines[i+1:]...), "\n")
					}
				}
				t.Fatal("roots row not found")
				return ""
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "missing trailing newline",
			page: func(t *testing.T) string { return strings.TrimSuffix(committed, "\n") },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "trailing space added to one line",
			page: func(t *testing.T) string { return editPage(t, "## Schemas\n", "## Schemas \n") },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "committed page empty",
			page: func(t *testing.T) string { return "" },
			want: []string{"does not name schema", "differs from the generated reference"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := raw
			if tc.schema != nil {
				src = tc.schema(t)
			}
			fs, err := schemaFilesFromBytes(src)
			if err != nil {
				t.Fatal(err)
			}
			page := committed
			if tc.page != nil {
				page = tc.page(t)
				if page == committed {
					t.Fatal("page plant changed nothing")
				}
			}
			problems := schemasRefProblems(page, fs)
			if len(tc.want) == 0 {
				if len(problems) != 0 {
					t.Errorf("unplanted case reports problems: %q", problems)
				}
				return
			}
			if len(problems) == 0 {
				t.Errorf("planted defect not reported at all")
			}
			for _, w := range tc.want {
				found := false
				for _, p := range problems {
					if strings.Contains(p, w) {
						found = true
					}
				}
				if !found {
					t.Errorf("planted defect not reported: want a problem containing %q, got %q", w, problems)
				}
			}
		})
	}
}
