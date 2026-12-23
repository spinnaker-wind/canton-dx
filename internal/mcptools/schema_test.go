// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoSchema reads schemas/<name>.json from the module root, found by
// walking up from the package directory to go.mod.
func repoSchema(t *testing.T, name string) []byte {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
	data, err := os.ReadFile(filepath.Join(dir, "schemas", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// errSchemaCopy reports an embedded copy that differs from schemas/.
var errSchemaCopy = errors.New("embedded schema copy differs from schemas/")

// compareSchema is the byte-equality check, shared by the test and its
// failing twin.
func compareSchema(embedded, onDisk []byte) error {
	if !bytes.Equal(embedded, onDisk) {
		return errSchemaCopy
	}
	return nil
}

// TestSchemaCopiesByteEqual is the byte-equality test of design note
// section 3.4 and its failing twin (G04).
func TestSchemaCopiesByteEqual(t *testing.T) {
	for _, name := range SchemaNames {
		emb, err := schemaFS.ReadFile("schemas/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		disk := repoSchema(t, name)
		if err := compareSchema(emb, disk); err != nil {
			t.Errorf("%s: %v; copy schemas/%s.json to internal/mcptools/schemas/", name, err, name)
		}
		edited := bytes.Clone(emb)
		edited[len(edited)/2] ^= 0x01
		if compareSchema(edited, disk) == nil {
			t.Errorf("G04 twin: an edited copy of %s passes", name)
		}
	}
}

// TestGetSchemaG01G02 checks both schemas against the files and the
// sizes the design note records at this base.
func TestGetSchemaG01G02(t *testing.T) {
	wantBytes := map[string]int{"scenario.v1": 8020, "report.v1": 5223}
	for _, name := range SchemaNames {
		r, terr := GetSchema(GetSchemaInput{Name: name})
		if terr != nil {
			t.Fatalf("%s: %v", name, terr)
		}
		disk := repoSchema(t, name)
		var head struct {
			ID string `json:"$id"`
		}
		if err := json.Unmarshal(disk, &head); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(r.JSONSchema, disk) || r.Bytes != len(disk) || r.Bytes != wantBytes[name] ||
			r.SchemaID != head.ID || r.Name != name || r.Untrusted == nil || len(r.Untrusted) != 0 {
			t.Errorf("%s: name=%s id=%s bytes=%d (want %d)", name, r.Name, r.SchemaID, r.Bytes, wantBytes[name])
		}
		// The serialized result carries the same document (whitespace is
		// compacted by encoding/json; decision M4S2-D5).
		b, terr := EncodeNoTruncate(r)
		if terr != nil {
			t.Fatal(terr)
		}
		var wire struct {
			JSONSchema json.RawMessage `json:"jsonSchema"`
		}
		if err := json.Unmarshal(b, &wire); err != nil {
			t.Fatal(err)
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, disk); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(wire.JSONSchema, compact.Bytes()) {
			t.Errorf("%s: wire schema differs from the compacted file", name)
		}
		if err := CheckSources(r, r.Untrusted); err != nil {
			t.Error(err)
		}
	}
}

// TestGetSchemaRejects covers G03 and injection-shaped names.
func TestGetSchemaRejects(t *testing.T) {
	for _, name := range []string{"policy.v1", "SCENARIO.V1", "", "report.v1\n", "../go.mod", "scenario.v1.json", "report.v1\x1b[0m"} {
		r, terr := GetSchema(GetSchemaInput{Name: name})
		if r != nil || terr == nil || terr.Code != CodeInput {
			t.Errorf("GetSchema(%q) = %+v, %v; want CDX-E-MCP-INPUT", name, r, terr)
		}
	}
}

// TestGetSchemaTooLarge: a schema over the cap is refused, never cut.
func TestGetSchemaTooLarge(t *testing.T) {
	big := []byte("{\"$id\":\"x\",\"description\":\"" + strings.Repeat("y", MaxResultBytes) + "\"}")
	if r, terr := schemaResult("report.v1", big); r != nil || terr == nil || terr.Code != CodeTooLarge {
		t.Fatalf("got %+v, %v", r, terr)
	}
	if r, terr := schemaResult("report.v1", []byte("{}")); r != nil || terr == nil || terr.Code != CodeInternal {
		t.Fatalf("no $id: got %+v, %v", r, terr)
	}
}
