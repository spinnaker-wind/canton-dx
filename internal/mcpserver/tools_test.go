// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Tests of the S5b adapter (tools.go, policy.go, toolschemas.go): the five
// tools over an in-memory MCP session, the explicit capabilities, the
// advertised schemas against the Go result types and against the handlers
// (decision M4S5b-D1), the fixed error text, and the policy middleware.
//
// Beginners: "in-memory" means the test starts the real server and a real
// MCP client inside the same process and connects them with a pipe made of
// Go channels. No file descriptor of the test process, no network and no
// child process is involved; the transcripts of the whole protocol, byte for
// byte, are in transcripts_test.go.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/mcptools"
	"github.com/spinnaker-wind/canton-dx/internal/scaffold"
)

// ttWorkspace writes files (relative slash path to content) into a fresh
// temporary directory and opens it as the pinned workspace.
func ttWorkspace(t *testing.T, files map[string]string) *mcpfs.Workspace {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := mcpfs.Open(dir, mcpfs.SafeReader)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

// ttCorpus returns the bytes of a file of the committed corpus.
func ttCorpus(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(moduleRoot(t), "corpus", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ttFiles is the workspace of the tool tests: one scenario, one bad
// scenario, one report.
func ttFiles(t *testing.T) map[string]string {
	return map[string]string{
		"c01.scenario.yaml": ttCorpus(t, "c01-create-observers/c01-create-observers.scenario.yaml"),
		"bad.scenario.yaml": "not: [valid",
		"c01.json":          ttCorpus(t, "c01-create-observers/c01-create-observers.normalized.golden.json"),
	}
}

// ttConnect starts newToolServer on one end of an in-memory pipe and
// returns a connected client session.
func ttConnect(t *testing.T, ws *mcpfs.Workspace, p Policy) *mcp.ClientSession {
	t.Helper()
	return ttConnectCfg(t, serverConfig{ws: ws, policy: p, timeout: CallDeadline})
}

// ttConnectCfg is ttConnect with the whole server configuration given (the
// gate tests change the deadline and the tool table).
func ttConnectCfg(t *testing.T, cfg serverConfig) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	ct, st := mcp.NewInMemoryTransports()
	go func() { _ = newToolServer(cfg).Run(ctx, st) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// ttCall calls a tool with arguments (any JSON-marshalable value).
func ttCall(t *testing.T, cs *mcp.ClientSession, tool string, args any) (*mcp.CallToolResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
}

// ttText returns the one text block of a result.
func ttText(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	if len(r.Content) != 1 {
		t.Fatalf("want one content block, got %d", len(r.Content))
	}
	tc, ok := r.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content block is %T, want text", r.Content[0])
	}
	return tc.Text
}

// ---- capabilities, list and the committed contract ------------------------

// TestToolServerCapabilities: the capabilities are exactly {"tools":{}}
// (tools advertised, listChanged false, nothing else; Q-M4-4).
func TestToolServerCapabilities(t *testing.T) {
	cs := ttConnect(t, ttWorkspace(t, nil), DefaultPolicy())
	res := cs.InitializeResult()
	if res == nil || res.Capabilities == nil {
		t.Fatal("no capabilities")
	}
	b, err := json.Marshal(res.Capabilities)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "{\"tools\":{}}" {
		t.Errorf("capabilities = %s, want {\"tools\":{}}", b)
	}
}

// TestToolsContractGolden compares the live tools/list answer with the
// committed golden testdata/tools-contract.json: exactly the five tools, with
// annotations, title, description, input and output schema. A change to
// any advertised word is a diff of that guard-allowlist file.
func TestToolsContractGolden(t *testing.T) {
	cs := ttConnect(t, ttWorkspace(t, nil), DefaultPolicy())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	want := []string{"cdx_explain_error", "cdx_get_schema", "cdx_inspect_step", "cdx_scaffold_plan", "cdx_validate_scenario"}
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(sorted, want) {
		t.Fatalf("tools = %v, want exactly %v", names, want)
	}
	for _, tool := range res.Tools {
		a := tool.Annotations
		if a == nil || !a.ReadOnlyHint || !a.IdempotentHint || a.OpenWorldHint == nil || *a.OpenWorldHint || a.Title == "" || tool.Title == "" {
			t.Errorf("%s: annotations = %+v", tool.Name, a)
		}
		if tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Errorf("%s: missing schema", tool.Name)
		}
	}
	got, err := json.MarshalIndent(res.Tools, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	wantBytes, err := os.ReadFile(filepath.Join("testdata", "tools-contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(wantBytes)) != strings.TrimSpace(string(got)) {
		t.Errorf("testdata/tools-contract.json differs from the live tools/list (review every changed word; regenerate only by copying the expected file body):\n%s", got)
	}
}

// ---- a small JSON Schema checker for the test suite -----------------------

// ttNum converts a JSON number or Go integer to float64.
func ttNum(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

// ttValidate checks value v against the subset of JSON Schema that the
// advertised schemas use: type, properties, required, additionalProperties
// false, items, enum, pattern, minLength, maxLength, minimum. It returns
// one string per violation. It is test code: it only has to be strict
// enough to catch drift between a schema and the thing it describes.
func ttValidate(s map[string]any, v any, path string) []string {
	var out []string
	bad := func(format string, a ...any) { out = append(out, path+": "+fmt.Sprintf(format, a...)) }
	if en, ok := s["enum"].([]any); ok {
		found := false
		for _, e := range en {
			found = found || reflect.DeepEqual(e, v)
		}
		if !found {
			bad("not in the enum")
		}
	}
	switch s["type"] {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return append(out, path+": not an object")
		}
		props, _ := s["properties"].(map[string]any)
		if req, ok := s["required"].([]any); ok {
			for _, r := range req {
				if _, have := m[r.(string)]; !have {
					bad("required %q is missing", r)
				}
			}
		}
		for k, val := range m {
			sub, known := props[k].(map[string]any)
			if !known {
				if s["additionalProperties"] == false {
					bad("property %q is not allowed", k)
				}
				continue
			}
			out = append(out, ttValidate(sub, val, path+"/"+k)...)
		}
	case "array":
		a, ok := v.([]any)
		if !ok {
			return append(out, path+": not an array")
		}
		items, _ := s["items"].(map[string]any)
		for i, e := range a {
			out = append(out, ttValidate(items, e, fmt.Sprintf("%s/%d", path, i))...)
		}
	case "string":
		str, ok := v.(string)
		if !ok {
			return append(out, path+": not a string")
		}
		if n, ok := ttNum(s["minLength"]); ok && float64(utf8.RuneCountInString(str)) < n {
			bad("shorter than minLength")
		}
		if n, ok := ttNum(s["maxLength"]); ok && float64(utf8.RuneCountInString(str)) > n {
			bad("longer than maxLength")
		}
		if p, ok := s["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(str) {
			bad("does not match the pattern")
		}
	case "integer":
		n, ok := ttNum(v)
		if !ok || n != float64(int64(n)) {
			return append(out, path+": not an integer")
		}
		if min, ok := ttNum(s["minimum"]); ok && n < min {
			bad("below the minimum")
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return append(out, path+": not a boolean")
		}
	}
	return out
}

// ttClone deep-copies a schema through JSON (the numbers become float64,
// which ttValidate accepts).
func ttClone(t *testing.T, s map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// ---- output schemas against the Go result types ---------------------------

// ttJSONName returns the JSON name of a struct field and whether it is
// optional (omitempty); name "" means the field is skipped.
func ttJSONName(f reflect.StructField) (name string, optional bool) {
	tag := f.Tag.Get("json")
	if !f.IsExported() || tag == "-" {
		return "", false
	}
	parts := strings.Split(tag, ",")
	name = parts[0]
	for _, p := range parts[1:] {
		optional = optional || p == "omitempty"
	}
	return name, optional
}

// ttTypeMatches compares schema s with Go type typ by reflection. exact
// true requires equal property sets and equal required lists (a result with
// one shape); exact false (the union schema of cdx_inspect_step) requires
// that every Go property is advertised and that every required property of
// the schema is present in the Go type. It returns one string per mismatch.
func ttTypeMatches(s map[string]any, typ reflect.Type, exact bool, path string) []string {
	var out []string
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	want := map[reflect.Kind]string{reflect.String: "string", reflect.Int: "integer", reflect.Bool: "boolean", reflect.Slice: "array", reflect.Struct: "object"}[typ.Kind()]
	// json.RawMessage (a byte slice, whatever its package spelling in this
	// Go version) holds one JSON document: here, a schema object.
	rawJSON := typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Uint8
	if rawJSON {
		want = "object"
	}
	if s["type"] != want {
		return []string{fmt.Sprintf("%s: schema type %v, Go type %s wants %s", path, s["type"], typ, want)}
	}
	switch typ.Kind() {
	case reflect.Slice:
		if rawJSON {
			return nil
		}
		items, _ := s["items"].(map[string]any)
		return ttTypeMatches(items, typ.Elem(), true, path+"[]")
	case reflect.Struct:
		props, _ := s["properties"].(map[string]any)
		goProps, goRequired := map[string]bool{}, map[string]bool{}
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			name, optional := ttJSONName(f)
			if name == "" {
				continue
			}
			goProps[name] = true
			if !optional {
				goRequired[name] = true
			}
			sub, ok := props[name].(map[string]any)
			if !ok {
				out = append(out, path+": Go field "+name+" is not advertised")
				continue
			}
			out = append(out, ttTypeMatches(sub, f.Type, true, path+"/"+name)...)
		}
		if exact {
			for name := range props {
				if !goProps[name] {
					out = append(out, path+": advertised property "+name+" has no Go field")
				}
			}
		}
		schemaReq := map[string]bool{}
		if req, ok := s["required"].([]any); ok {
			for _, r := range req {
				schemaReq[r.(string)] = true
			}
		}
		for name := range schemaReq {
			if !goRequired[name] {
				out = append(out, path+": advertised required "+name+" is optional or absent in the Go type")
			}
		}
		if exact {
			for name := range goRequired {
				if !schemaReq[name] {
					out = append(out, path+": Go field "+name+" is always present but not advertised as required")
				}
			}
		}
		if s["additionalProperties"] != false {
			out = append(out, path+": additionalProperties is not false")
		}
	}
	return out
}

// ttResultTypes lists the Go result type(s) of each tool.
var ttResultTypes = map[string][]reflect.Type{
	mcptools.ToolExplainError:     {reflect.TypeOf(mcptools.ExplainErrorResult{})},
	mcptools.ToolScaffoldPlan:     {reflect.TypeOf(mcptools.ScaffoldPlanResult{})},
	mcptools.ToolGetSchema:        {reflect.TypeOf(mcptools.GetSchemaResult{})},
	mcptools.ToolValidateScenario: {reflect.TypeOf(mcptools.ValidateScenarioResult{})},
	mcptools.ToolInspectStep: {reflect.TypeOf(mcptools.InspectSummaryResult{}), reflect.TypeOf(mcptools.InspectStepResult{}),
		reflect.TypeOf(mcptools.InspectPartyResult{})},
}

// ttOutputMismatches compares every output schema in outs with the Go types.
func ttOutputMismatches(outs map[string]schema) []string {
	var all []string
	for tool, types := range ttResultTypes {
		for _, typ := range types {
			all = append(all, ttTypeMatches(outs[tool], typ, len(types) == 1, tool+" "+typ.Name())...)
		}
	}
	return all
}

// TestOutputSchemasMatchResultTypes: the advertised output schema of every
// tool agrees with the Go result struct(s) by reflection: same property
// names, same required list, same element types, additionalProperties
// false. Failing twins: a dropped property, an extra property, a wrong type,
// a wrong required list and a missing additionalProperties each produce a
// mismatch, so the check cannot be vacuous.
func TestOutputSchemasMatchResultTypes(t *testing.T) {
	outs := outputSchemas()
	if d := ttOutputMismatches(outs); len(d) != 0 {
		t.Fatalf("output schemas differ from the result types:\n%s", strings.Join(d, "\n"))
	}
	mutate := func(name string, f func(m map[string]any)) {
		t.Run("twin "+name, func(t *testing.T) {
			cp := map[string]schema{}
			for k, v := range outs {
				cp[k] = ttClone(t, v)
			}
			f(cp[mcptools.ToolValidateScenario])
			if len(ttOutputMismatches(cp)) == 0 {
				t.Errorf("the mutation %q went unnoticed", name)
			}
		})
	}
	mutate("dropped property", func(m map[string]any) { delete(m["properties"].(map[string]any), "valid") })
	mutate("extra property", func(m map[string]any) { m["properties"].(map[string]any)["zz"] = map[string]any{"type": "string"} })
	mutate("wrong type", func(m map[string]any) { m["properties"].(map[string]any)["valid"] = map[string]any{"type": "string"} })
	mutate("wrong required", func(m map[string]any) { m["required"] = []any{"path"} })
	mutate("open additionalProperties", func(m map[string]any) { delete(m, "additionalProperties") })
	mutate("nested drop", func(m map[string]any) {
		delete(m["properties"].(map[string]any)["summary"].(map[string]any)["properties"].(map[string]any), "dars")
	})
}

// ---- real results against the advertised schemas -------------------------

// TestRealResultsValidateAgainstOutputSchemas runs each tool over the
// protocol and validates the structuredContent against the output schema; the
// structured content and the one text block carry the same JSON and fit the
// 65,536-byte cap (design note section 2.2 step 6).
func TestRealResultsValidateAgainstOutputSchemas(t *testing.T) {
	cs := ttConnect(t, ttWorkspace(t, ttFiles(t)), DefaultPolicy())
	outs := outputSchemas()
	cases := []struct {
		tool string
		args map[string]any
	}{
		{"cdx_explain_error", map[string]any{"code": "CONTRACT_NOT_FOUND"}},
		{"cdx_explain_error", map[string]any{"code": "contract_not_found"}},
		{"cdx_explain_error", map[string]any{"code": "NOT_A_REAL_CODE"}},
		{"cdx_scaffold_plan", map[string]any{"name": "demo", "template": "basic"}},
		{"cdx_scaffold_plan", map[string]any{"name": "demo-two", "template": "multi-party"}},
		{"cdx_get_schema", map[string]any{"name": "scenario.v1"}},
		{"cdx_get_schema", map[string]any{"name": "report.v1"}},
		{"cdx_validate_scenario", map[string]any{"path": "c01.scenario.yaml"}},
		{"cdx_validate_scenario", map[string]any{"path": "bad.scenario.yaml"}},
		{"cdx_inspect_step", map[string]any{"report": "c01.json"}},
		{"cdx_inspect_step", map[string]any{"report": "c01.json", "stepId": "create-note"}},
		{"cdx_inspect_step", map[string]any{"report": "c01.json", "stepId": "create-note", "party": "Alice"}},
	}
	for _, c := range cases {
		t.Run(c.tool+fmt.Sprint(c.args), func(t *testing.T) {
			r, err := ttCall(t, cs, c.tool, c.args)
			if err != nil || r.IsError {
				t.Fatalf("call failed: %v %+v", err, r)
			}
			text := ttText(t, r)
			if len(text) > mcptools.MaxResultBytes {
				t.Errorf("result is %d bytes, cap %d", len(text), mcptools.MaxResultBytes)
			}
			sc, _ := json.Marshal(r.StructuredContent)
			var a, b any
			if json.Unmarshal([]byte(text), &a) != nil || json.Unmarshal(sc, &b) != nil || !reflect.DeepEqual(a, b) {
				t.Errorf("structuredContent and the text block differ:\n%s\n%s", sc, text)
			}
			if d := ttValidate(outs[c.tool], b, "result"); len(d) != 0 {
				t.Errorf("result does not validate against the advertised output schema:\n%s\n%s", strings.Join(d, "\n"), text)
			}
		})
	}
	t.Run("twin: a result with an extra property fails the schema", func(t *testing.T) {
		r, _ := ttCall(t, cs, "cdx_get_schema", map[string]any{"name": "report.v1"})
		var v map[string]any
		_ = json.Unmarshal([]byte(ttText(t, r)), &v)
		v["zzExtra"] = "x"
		if len(ttValidate(outs["cdx_get_schema"], v, "result")) == 0 {
			t.Error("an extra property passed the schema")
		}
	})
	t.Run("the summary carries the S5b counts", func(t *testing.T) {
		r, _ := ttCall(t, cs, "cdx_inspect_step", map[string]any{"report": "c01.json"})
		var v map[string]any
		_ = json.Unmarshal([]byte(ttText(t, r)), &v)
		if v["partyCount"] != float64(3) || !reflect.DeepEqual(v["stepCounts"], map[string]any{"ok": float64(1), "failed": float64(0), "skipped": float64(0), "other": float64(0)}) {
			t.Errorf("summary counts: %v %v", v["partyCount"], v["stepCounts"])
		}
	})
}

// ---- input schemas against the handlers (decision M4S5b-D1) ---------------

// ttHandlerRefuses runs the tool's handler directly with the argument
// object and reports whether it refused the arguments (CDX-E-MCP-INPUT or
// CDX-E-MCP-PATH; anything else, such as not-found, means the arguments
// were accepted).
func ttHandlerRefuses(t *testing.T, ws *mcpfs.Workspace, tool string, args map[string]any) bool {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range toolSpecs() {
		if spec.name == tool {
			_, terr := spec.run(ws, raw)
			return terr != nil && (terr.Code == mcptools.CodeInput || terr.Code == mcptools.CodePath)
		}
	}
	t.Fatalf("no tool %s", tool)
	return false
}

// ttSecondLayer reports whether the handler has a rule stricter than the
// advertised schema that explains a refusal of arguments the schema accepts:
// the second layers named in design note sections 3.2, 3.3 and 3.5.
func ttSecondLayer(tool string, args map[string]any) bool {
	str := func(k string) string { s, _ := args[k].(string); return s }
	switch tool {
	case mcptools.ToolExplainError:
		_, ok := errcatalog.NormalizeCode(str("code"))
		return !ok // NormalizeCode: 3 to 64 characters, a letter first
	case mcptools.ToolScaffoldPlan:
		return scaffold.ValidateName(str("name")) != nil // reserved names
	case mcptools.ToolValidateScenario:
		return mcpfs.CheckPath(str("path")) != nil // dot segments, absolute paths, ...
	case mcptools.ToolInspectStep:
		_, hasParty := args["party"]
		_, hasStep := args["stepId"]
		return mcpfs.CheckPath(str("report")) != nil || (hasParty && !hasStep)
	}
	return false
}

// ttAgreement checks one argument object. The relation (D1) is:
//
//	(A) the handler accepts  =>  the schema accepts  (so the advertised
//	    grammar is never narrower than the handler: E02 stays a lookup);
//	(C) the schema accepts and the handler refuses  =>  a named second layer.
//
// One further row: an empty string for an OPTIONAL argument means "absent"
// to the handler but is refused by the schema pattern (the schema is
// stricter there, which is safe: a client that follows the schema never
// sends it).
func ttAgreement(t *testing.T, ws *mcpfs.Workspace, tool string, sch map[string]any, args map[string]any) []string {
	schemaOK := len(ttValidate(sch, args, "args")) == 0
	refused := ttHandlerRefuses(t, ws, tool, args)
	var out []string
	emptyOptional := tool == mcptools.ToolInspectStep && (args["stepId"] == "" || args["party"] == "")
	switch {
	case !refused && !schemaOK && !emptyOptional:
		out = append(out, fmt.Sprintf("%s %v: the handler accepts but the advertised schema refuses", tool, args))
	case refused && schemaOK && !ttSecondLayer(tool, args):
		out = append(out, fmt.Sprintf("%s %v: the schema accepts, the handler refuses, and no named second layer explains it", tool, args))
	}
	return out
}

// ttInputCorpus returns the argument objects of the agreement test.
func ttInputCorpus() map[string][]map[string]any {
	long := func(c string, n int) string { return strings.Repeat(c, n) }
	m := func(kv ...any) map[string]any {
		out := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	var explain, scaf, sch, val, insp []map[string]any
	for _, c := range []any{"CONTRACT_NOT_FOUND", "contract_not_found", "Mixed-Case.9", "abc", "ab", "", long("A", 64), long("A", 65), long("A", 80), long("A", 81),
		"bad space", "caf\u00e9x", "x/y", "a\n", "_lead", "9abc", "a-b", 123, nil, []any{"x"}} {
		explain = append(explain, m("code", c))
	}
	explain = append(explain, m(), m("code", "ABC", "extra", 1), m("CODE", "ABC"))
	for _, n := range []any{"demo", "my-app", "a", "9lives", "-lead", "trail-", "UPPER", "under_score", "con", "daml", "daml-prim", long("a", 64), long("a", 65), "", 5} {
		for _, tp := range []any{"basic", "multi-party", "other", "", "BASIC"} {
			scaf = append(scaf, m("name", n, "template", tp))
		}
	}
	scaf = append(scaf, m("name", "demo"), m("template", "basic"), m())
	for _, n := range []any{"scenario.v1", "report.v1", "Scenario.v1", "other", "", 3} {
		sch = append(sch, m("name", n))
	}
	for _, p := range []any{"a.scenario.yaml", "a.scenario.yml", "d/a.scenario.yaml", "../a.scenario.yaml", "/abs.scenario.yaml", "a.yaml", "", long("a", 200-len(".scenario.yaml")) + ".scenario.yaml",
		long("a", 201-len(".scenario.yaml")) + ".scenario.yaml", "a b.scenario.yaml", "a/./b.scenario.yaml", "a//b.scenario.yaml", "a.scenario.yaml\n", 7} {
		val = append(val, m("path", p))
	}
	for _, r := range []any{"r.json", "d/r.json", "../r.json", "r.yaml", "", "/r.json", 9} {
		for _, s := range []any{nil, "s1", "bad id", "1x", "", long("a", 64), long("a", 65)} {
			for _, p := range []any{nil, "Alice", "bad party", ""} {
				a := m("report", r)
				if s != nil {
					a["stepId"] = s
				}
				if p != nil {
					a["party"] = p
				}
				insp = append(insp, a)
			}
		}
	}
	return map[string][]map[string]any{
		mcptools.ToolExplainError: explain, mcptools.ToolScaffoldPlan: scaf, mcptools.ToolGetSchema: sch,
		mcptools.ToolValidateScenario: val, mcptools.ToolInspectStep: insp,
	}
}

// TestInputSchemasAgreeWithHandlers is the agreement test that the independent security reviewer made
// a condition of S5b (review of PR 346, decision D1): for a corpus of
// argument objects the advertised input schema and the real handler agree
// under the relation of ttAgreement. The twin restores the old upper-case
// only explain pattern and requires the test to catch it.
func TestInputSchemasAgreeWithHandlers(t *testing.T) {
	ws := ttWorkspace(t, nil)
	ins := inputSchemas()
	corpus := ttInputCorpus()
	for tool, list := range corpus {
		var bad []string
		for _, args := range list {
			bad = append(bad, ttAgreement(t, ws, tool, ins[tool], args)...)
		}
		if len(bad) != 0 {
			t.Errorf("%s: schema and handler disagree:\n%s", tool, strings.Join(bad, "\n"))
		}
	}
	t.Run("twin: the old upper-case-only explain pattern is caught", func(t *testing.T) {
		old := ttClone(t, ins[mcptools.ToolExplainError])
		old["properties"].(map[string]any)["code"].(map[string]any)["pattern"] = "^[A-Z0-9_.-]{3,80}$"
		var bad []string
		for _, args := range corpus[mcptools.ToolExplainError] {
			bad = append(bad, ttAgreement(t, ws, mcptools.ToolExplainError, old, args)...)
		}
		found := false
		for _, b := range bad {
			found = found || strings.Contains(b, "contract_not_found")
		}
		if !found {
			t.Errorf("the lower-case contract_not_found was not reported: %v", bad)
		}
	})
	t.Run("twin: an unconstrained name schema is caught", func(t *testing.T) {
		wide := ttClone(t, ins[mcptools.ToolGetSchema])
		wide["properties"].(map[string]any)["name"] = map[string]any{"type": "string"}
		var bad []string
		for _, args := range corpus[mcptools.ToolGetSchema] {
			bad = append(bad, ttAgreement(t, ws, mcptools.ToolGetSchema, wide, args)...)
		}
		if len(bad) == 0 {
			t.Error("an unconstrained name schema went unnoticed")
		}
	})
	t.Run("every schema property has a handler cap and the caps equal the schema", func(t *testing.T) {
		for tool, caps := range mcptools.InputCaps {
			props := ins[tool]["properties"].(map[string]any)
			for field := range caps {
				if _, ok := props[field]; !ok {
					t.Errorf("%s: handler argument %s is not in the schema", tool, field)
				}
			}
			for field := range props {
				if _, ok := caps[field]; !ok {
					t.Errorf("%s: schema property %s has no handler cap", tool, field)
				}
			}
		}
	})
}

// ---- fixed error text, policy -----------------------------------------------

// TestInvalidArgumentsGetFixedText: every kind of bad argument is a tool
// error with isError true and the fixed CDX-E-MCP-INPUT text; nothing of the
// hostile value, of the key names or of the SDK's own validation text is
// ever returned (spike Q-M4-2: the SDK's text quotes the caller's input).
func TestInvalidArgumentsGetFixedText(t *testing.T) {
	cs := ttConnect(t, ttWorkspace(t, ttFiles(t)), DefaultPolicy())
	const marker = "ghp_HOSTILEMARKER0123456789abcdefghijklmnop"
	shapes := map[string]any{
		"unknown key":          map[string]any{marker: "x"},
		"wrong type":           map[string]any{"code": 12345, "name": 12345, "path": 12345, "report": 12345, "template": 12345},
		"upper-case key":       map[string]any{"CODE": marker, "NAME": marker, "PATH": marker, "REPORT": marker},
		"array arguments":      []any{marker},
		"string arguments":     marker,
		"number arguments":     12345,
		"nested object value":  map[string]any{"code": map[string]any{marker: 1}, "name": map[string]any{marker: 1}, "path": map[string]any{marker: 1}, "report": map[string]any{marker: 1}},
		"extra key with valid": map[string]any{"code": "ABC", "name": "demo", "template": "basic", "path": "a.scenario.yaml", "report": "a.json", marker: 1},
	}
	for tool := range mcptools.InputCaps {
		for name, args := range shapes {
			t.Run(tool+" "+name, func(t *testing.T) {
				r, err := ttCall(t, cs, tool, args)
				if err != nil {
					// A protocol-level refusal must also be fixed text.
					if strings.Contains(err.Error(), marker) {
						t.Fatalf("the protocol error repeats the input: %v", err)
					}
					return
				}
				if !r.IsError {
					t.Fatalf("accepted: %s", ttText(t, r))
				}
				text := ttText(t, r)
				for _, bad := range []string{marker, "validating", "has type", "want ", "additional"} {
					if strings.Contains(text, bad) {
						t.Errorf("the error text contains %q: %s", bad, text)
					}
				}
				var te mcptools.ToolError
				if json.Unmarshal([]byte(text), &te) != nil || te != *mcptools.NewError(te.Code) {
					t.Errorf("not a fixed ToolError: %s", text)
				}
				if te.Code != mcptools.CodeInput && te.Code != mcptools.CodePath {
					t.Errorf("code %s, want INPUT or PATH", te.Code)
				}
				if r.StructuredContent != nil {
					t.Errorf("an error result carries structuredContent: %v", r.StructuredContent)
				}
			})
		}
	}
}

// TestUnknownAndNarrowedTools: an unknown tool and a tool that a narrowed
// policy removes are the same fixed JSON-RPC error, without the name the
// caller sent; tools/list shows only the allowed tools.
func TestUnknownAndNarrowedTools(t *testing.T) {
	const marker = "ghp_HOSTILETOOLNAME0123456789abcdef"
	ws := ttWorkspace(t, nil)
	p := DefaultPolicy()
	delete(p.Allow, mcptools.ToolScaffoldPlan)
	delete(p.Allow, mcptools.ToolInspectStep)
	cs := ttConnect(t, ws, p)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	if want := []string{"cdx_explain_error", "cdx_get_schema", "cdx_validate_scenario"}; !reflect.DeepEqual(names, want) {
		t.Errorf("narrowed list = %v, want %v", names, want)
	}
	for _, name := range []string{marker, "cdx_scaffold_plan", "cdx_inspect_step", ""} {
		_, err := ttCall(t, cs, name, map[string]any{})
		if err == nil {
			t.Errorf("%q: no error", name)
			continue
		}
		if !strings.Contains(err.Error(), "unknown tool") || (name != "" && strings.Contains(err.Error(), name)) {
			t.Errorf("%q: error %q is not the fixed unknown-tool text", name, err)
		}
	}
	if r, err := ttCall(t, cs, "cdx_get_schema", map[string]any{"name": "report.v1"}); err != nil || r.IsError {
		t.Errorf("an allowed tool no longer works: %v", err)
	}
}

// TestDefaultPolicyIsTheDesignConstant pins DefaultPolicy to the JSON of
// design note section 7 and to the limit constants it is built from.
func TestDefaultPolicyIsTheDesignConstant(t *testing.T) {
	got, err := json.Marshal(DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	const want = "{\"default\":\"deny\",\"transport\":\"stdio\",\"workspace\":\"host-bound\",\"spawn\":\"never\",\"network\":\"none\",\"allow\":{" +
		"\"cdx_explain_error\":{\"reads\":[]},\"cdx_get_schema\":{\"reads\":[]}," +
		"\"cdx_inspect_step\":{\"reads\":[\"workspace:*.json\"]},\"cdx_scaffold_plan\":{\"reads\":[]}," +
		"\"cdx_validate_scenario\":{\"reads\":[\"workspace:*.scenario.yaml\",\"workspace:*.scenario.yml\"]}}," +
		"\"limits\":{\"maxConcurrent\":1,\"maxCallSeconds\":10,\"maxOutputBytes\":65536,\"maxScenarioBytes\":262144,\"maxReportBytes\":8388608,\"maxInboundBytes\":65536}}"
	if string(got) != want {
		t.Errorf("default policy:\n got %s\nwant %s", got, want)
	}
	if DefaultPolicy().Limits.MaxInboundBytes != MaxInboundBytes {
		t.Error("the inbound limit is not MaxInboundBytes")
	}
	a, b := DefaultPolicy(), DefaultPolicy()
	delete(a.Allow, mcptools.ToolGetSchema)
	if !b.Allows(mcptools.ToolGetSchema) || a.Allows(mcptools.ToolGetSchema) {
		t.Error("DefaultPolicy shares state between calls, or Allows is wrong")
	}
	if (Policy{Default: "allow", Allow: b.Allow}).Allows(mcptools.ToolGetSchema) {
		t.Error("a policy whose default is not deny must fail closed")
	}
}
