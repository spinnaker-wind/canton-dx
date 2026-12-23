// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcppolicy

// Tests of the policy file loader (M4 slice S6). The golden documents under
// testdata/valid and testdata/invalid are the readable list of accepted and
// refused files; the tables below add the boundary cases.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"testing"
)

// TestGoldenDocuments checks every golden file: the valid ones are
// accepted, the invalid ones are refused with ErrRejected.
func TestGoldenDocuments(t *testing.T) {
	for _, c := range []struct {
		dir  string
		ok   bool
		mini int
	}{{"valid", true, 5}, {"invalid", false, 15}} {
		names, err := filepath.Glob(filepath.Join("testdata", c.dir, "*.json"))
		if err != nil || len(names) < c.mini {
			t.Fatalf("%s: %d golden files, err %v", c.dir, len(names), err)
		}
		for _, name := range names {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			n, err := Parse(data)
			if c.ok && (err != nil || n == nil) {
				t.Errorf("%s: refused: %v", name, err)
			}
			if !c.ok && (err == nil || !errors.Is(err, ErrRejected) || n != nil) {
				t.Errorf("%s: accepted or wrong error: %v", name, err)
			}
		}
	}
}

// TestParseAccepted checks what an accepted document narrows.
func TestParseAccepted(t *testing.T) {
	n, err := Parse([]byte(`{"version":1}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range Tools {
		if !n.AllowsTool(tool) {
			t.Errorf("minimal file removed %s", tool)
		}
	}
	if _, set := n.Roots(); set {
		t.Error("minimal file set roots")
	}
	if n.NeedsReader() {
		t.Error("minimal file needs a reader wrapper")
	}

	n, err = Parse([]byte(`{"version":1,"tools":["cdx_get_schema"],"limits":{"maxCallSeconds":3,"maxConcurrent":0},"roots":["sub"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !n.AllowsTool("cdx_get_schema") || n.AllowsTool("cdx_explain_error") {
		t.Error("tools narrowing wrong")
	}
	if v, ok := n.Limit("maxCallSeconds"); !ok || v != 3 {
		t.Errorf("maxCallSeconds = %d, %v", v, ok)
	}
	if v, ok := n.Limit("maxConcurrent"); !ok || v != 0 {
		t.Errorf("maxConcurrent = %d, %v", v, ok)
	}
	if _, ok := n.Limit("maxOutputBytes"); ok {
		t.Error("absent limit reported present")
	}
	if r, set := n.Roots(); !set || len(r) != 1 || r[0] != "sub" {
		t.Errorf("roots = %v, %v", r, set)
	}
	if !n.NeedsReader() {
		t.Error("roots should need a reader wrapper")
	}

	// An empty tools list removes every tool; an empty roots list allows
	// no file.
	n, _ = Parse([]byte(`{"version":1,"tools":[],"roots":[]}`))
	for _, tool := range Tools {
		if n.AllowsTool(tool) {
			t.Errorf("empty tools kept %s", tool)
		}
	}
	if r, set := n.Roots(); !set || len(r) != 0 {
		t.Errorf("empty roots = %v, %v", r, set)
	}
}

// TestParseRefused checks the refusals one by one, including every way of
// widening the default policy.
func TestParseRefused(t *testing.T) {
	cases := map[string]string{
		"new tool":              `{"version":1,"tools":["cdx_doctor"]}`,
		"deferred tool":         `{"version":1,"tools":["cdx_list_templates"]}`,
		"tool case variant":     `{"version":1,"tools":["CDX_GET_SCHEMA"]}`,
		"higher output":         `{"version":1,"limits":{"maxOutputBytes":65537}}`,
		"higher time":           `{"version":1,"limits":{"maxCallSeconds":11}}`,
		"higher concurrency":    `{"version":1,"limits":{"maxConcurrent":2}}`,
		"higher scenario":       `{"version":1,"limits":{"maxScenarioBytes":262145}}`,
		"higher report":         `{"version":1,"limits":{"maxReportBytes":8388609}}`,
		"higher inbound":        `{"version":1,"limits":{"maxInboundBytes":65537}}`,
		"negative limit":        `{"version":1,"limits":{"maxOutputBytes":-1}}`,
		"limit exponent":        `{"version":1,"limits":{"maxOutputBytes":1e3}}`,
		"limit string":          `{"version":1,"limits":{"maxOutputBytes":"100"}}`,
		"unknown limit":         `{"version":1,"limits":{"maxMemoryBytes":1}}`,
		"limits not object":     `{"version":1,"limits":[1]}`,
		"wider root dotdot":     `{"version":1,"roots":["a/../../b"]}`,
		"wider root absolute":   `{"version":1,"roots":["/tmp"]}`,
		"root trailing slash":   `{"version":1,"roots":["a/"]}`,
		"root backslash":        `{"version":1,"roots":["a\\\\b"]}`,
		"roots duplicate":       `{"version":1,"roots":["a","a"]}`,
		"default allow":         `{"default":"allow","version":1}`,
		"spawn key":             `{"version":1,"spawn":"always"}`,
		"allow key":             `{"version":1,"allow":{}}`,
		"unknown key":           `{"version":1,"extra":1}`,
		"key case variant":      `{"Version":1}`,
		"duplicate key":         `{"version":1,"tools":[],"tools":["cdx_get_schema"]}`,
		"duplicate nested":      `{"version":1,"limits":{"maxCallSeconds":1,"maxCallSeconds":2}}`,
		"escaped duplicate key": `{"version":1,"\\u0074ools":[],"tools":[]}`,
		"second document":       `{"version":1} {"version":1}`,
		"trailing garbage":      `{"version":1} x`,
		"missing version":       `{"tools":[]}`,
		"version 2":             `{"version":2}`,
		"version string":        `{"version":"1"}`,
		"version float":         `{"version":1.0}`,
		"not an object":         `[]`,
		"null":                  `null`,
		"empty":                 ``,
		"truncated":             `{"version":1`,
		"tools null":            `{"version":1,"tools":null}`,
		"tools not array":       `{"version":1,"tools":"cdx_get_schema"}`,
		"tools duplicate":       `{"version":1,"tools":["cdx_get_schema","cdx_get_schema"]}`,
	}
	for name, doc := range cases {
		n, err := Parse([]byte(doc))
		if err == nil || !errors.Is(err, ErrRejected) || n != nil {
			t.Errorf("%s: accepted or wrong error (%v)", name, err)
		}
	}
	// A document over the size cap is refused even if it is valid JSON.
	big := `{"version":1,"roots":[` + strings.Repeat(`"a",`, 20000) + `"b"]}`
	if _, err := Parse([]byte(big)); !errors.Is(err, ErrRejected) {
		t.Error("oversized document accepted")
	}
}

// TestParseBoundaries accepts the values at the edges of each range.
func TestParseBoundaries(t *testing.T) {
	for _, doc := range []string{
		`{"version":1,"limits":{"maxConcurrent":1,"maxCallSeconds":10,"maxOutputBytes":65536,"maxScenarioBytes":262144,"maxReportBytes":8388608,"maxInboundBytes":65536}}`,
		`{"version":1,"limits":{"maxConcurrent":0,"maxCallSeconds":1,"maxOutputBytes":1,"maxScenarioBytes":1,"maxReportBytes":1,"maxInboundBytes":1}}`,
		`{"version":1,"limits":{}}`,
		`  {"version":1}  
`,
		`{"version":1,"roots":["a/b","a.b"]}`,
	} {
		if _, err := Parse([]byte(doc)); err != nil {
			t.Errorf("%s: refused: %v", doc, err)
		}
	}
}

// TestLoadFile checks the file rules: a regular file is read, and a
// missing file, a relative path, a directory, a symbolic link, a FIFO and
// an oversized file are refused, never replaced by a wider policy.
// load opens the directory of p the way the host does and loads the file.
func load(p string) (*Narrowing, error) {
	dir, base, err := SplitPath(p)
	if err != nil {
		return nil, err
	}
	ws, err := mcpfs.Open(dir, mcpfs.SafeReader)
	if err != nil {
		return nil, ErrRejected
	}
	return Load(ws, base)
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(good, []byte(`{"version":1,"tools":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := load(good)
	if err != nil || n == nil || n.AllowsTool("cdx_get_schema") {
		t.Fatalf("good file: %v", err)
	}
	bad := map[string]string{
		"missing":  filepath.Join(dir, "MARKER-missing.json"),
		"relative": "policy.json",
		"empty":    "",
		"dir":      dir,
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(good, link); err == nil {
		bad["symlink"] = link
	}
	bigFile := filepath.Join(dir, "big.json")
	if err := os.WriteFile(bigFile, []byte(`{"version":1}`+strings.Repeat(" ", int(MaxFileBytes))), 0o600); err != nil {
		t.Fatal(err)
	}
	bad["oversized"] = bigFile
	invalid := filepath.Join(dir, "invalid.json")
	if err := os.WriteFile(invalid, []byte(`{"version":1,"default":"allow"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bad["invalid content"] = invalid
	for name, p := range bad {
		n, err := load(p)
		if n != nil || !errors.Is(err, ErrRejected) {
			t.Errorf("%s: accepted or wrong error (%v)", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "MARKER") {
			t.Errorf("%s: error text repeats the path", name)
		}
	}
}
