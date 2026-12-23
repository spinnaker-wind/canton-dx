// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"embed"
	"encoding/json"
)

// ToolGetSchema is the MCP name of the schema tool.
const ToolGetSchema = "cdx_get_schema"

// schemaFS holds byte-equal copies of schemas/scenario.v1.json and
// schemas/report.v1.json. Go embedding cannot reach a parent directory,
// so the copies live under this package; TestSchemaCopiesByteEqual fails
// when a copy differs from the file under schemas/ (oracle rows G01, G02,
// failing twin G04).
//
//go:embed schemas/scenario.v1.json schemas/report.v1.json
var schemaFS embed.FS

// SchemaNames are the names cdx_get_schema accepts, in the order of
// design note section 3.4.
var SchemaNames = []string{"scenario.v1", "report.v1"}

// GetSchemaInput is the argument object of cdx_get_schema.
type GetSchemaInput struct {
	// Name is "scenario.v1" or "report.v1".
	Name string `json:"name"`
}

// GetSchemaResult is the result of cdx_get_schema (design note section
// 3.4). Every field is static repository data.
type GetSchemaResult struct {
	// Name is the requested schema name (one of [SchemaNames]).
	Name string `json:"name" src:"caller"`
	// SchemaID is the schema's $id.
	SchemaID string `json:"schemaId" src:"fixed"`
	// Bytes is the size of the schema file in bytes.
	Bytes int `json:"bytes" src:"fixed"`
	// JSONSchema is the schema document. The function returns the exact
	// file bytes; JSON serialization of the result compacts the
	// whitespace, so the wire form is the same document, not the same
	// bytes (decision M4S2-D5).
	JSONSchema json.RawMessage `json:"jsonSchema" src:"fixed"`
	// Untrusted is empty: nothing here comes from a file the caller
	// controls.
	Untrusted []string `json:"untrusted" src:"fixed"`
}

// GetSchema is the pure logic of cdx_get_schema. It never truncates: a
// result over [MaxResultBytes] is refused with [CodeTooLarge].
//
// Errors: [CodeInput] for a name outside [SchemaNames] (exact, case
// sensitive); [CodeInternal] when an embedded copy is missing or has no
// $id; [CodeTooLarge] as above.
func GetSchema(in GetSchemaInput) (*GetSchemaResult, *ToolError) {
	if overCap(in.Name, MaxSchemaNameInput) {
		return nil, NewError(CodeInput)
	}
	known := false
	for _, n := range SchemaNames {
		known = known || n == in.Name
	}
	if !known {
		return nil, NewError(CodeInput)
	}
	data, err := schemaFS.ReadFile("schemas/" + in.Name + ".json")
	if err != nil {
		return nil, NewError(CodeInternal)
	}
	return schemaResult(in.Name, data)
}

// schemaResult builds and size-checks the result for one schema document.
func schemaResult(name string, data []byte) (*GetSchemaResult, *ToolError) {
	var head struct {
		ID string `json:"$id"`
	}
	if err := json.Unmarshal(data, &head); err != nil || head.ID == "" {
		return nil, NewError(CodeInternal)
	}
	r := &GetSchemaResult{Name: name, SchemaID: head.ID, Bytes: len(data), JSONSchema: json.RawMessage(data), Untrusted: []string{}}
	if _, terr := EncodeNoTruncate(r); terr != nil {
		return nil, terr
	}
	return r, nil
}
