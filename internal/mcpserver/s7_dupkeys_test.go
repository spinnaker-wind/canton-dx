// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Duplicate-key tests of the strict argument decoder (M4 slice S7,
// criterion M4-X2: "duplicate keys ... rejected with the pinned error shape
// and the tool handler is not called (handler call counter)").
//
// Before this slice, decodeArgs decoded the arguments into a map, which
// keeps only the LAST value of a repeated key, so {"code":"bad",
// "code":"CONTRACT_NOT_FOUND"} was served as if only the second key had
// been sent. decodeArgs now refuses a repeated key at any depth.

import (
	"encoding/json"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/mcptools"
)

// TestHasDuplicateKey is the unit table of the duplicate-key scan.
func TestHasDuplicateKey(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"{}", false},
		{"{\"code\":\"A\"}", false},
		{"{\"code\":\"A\",\"name\":\"B\"}", false},
		{"{\"code\":\"A\",\"code\":\"B\"}", true},
		{"{\"code\":\"A\",\"co\\u0064e\":\"B\"}", true}, // the same key, escaped
		{"{\"a\":{\"x\":1,\"x\":2}}", true},             // nested object
		{"{\"a\":[{\"x\":1,\"x\":2}]}", true},           // object inside an array
		{"{\"a\":[{\"x\":1},{\"x\":2}]}", false},        // same key in different objects
		{"{\"a\":[\"x\",\"x\"]}", false},                // repeated array values are not keys
		{"{\"a\":{\"x\":1},\"b\":{\"x\":2}}", false},
		{"{\"a\":\"x\",\"b\":{\"a\":1}}", false},
		{"[1,2]", false},
		{"\"code\"", false},
		{"{\"a\":{\"b\":{\"c\":1,\"c\":1}}}", true},
	}
	for _, c := range cases {
		if got := hasDuplicateKey(json.RawMessage(c.in)); got != c.want {
			t.Errorf("hasDuplicateKey(%s) = %v, want %v", c.in, got, c.want)
		}
	}
}

// TestDecodeArgsRefusesDuplicateKeys: decodeArgs refuses a repeated key with
// the fixed input error, and still accepts the same object without it.
func TestDecodeArgsRefusesDuplicateKeys(t *testing.T) {
	allowed := mcptools.InputCaps[mcptools.ToolExplainError]
	var in mcptools.ExplainErrorInput
	if terr := decodeArgs(json.RawMessage("{\"code\":\"CONTRACT_NOT_FOUND\"}"), allowed, &in); terr != nil {
		t.Fatalf("a single key was refused: %v", terr.Code)
	}
	for _, raw := range []string{
		"{\"code\":\"ABC\",\"code\":\"CONTRACT_NOT_FOUND\"}",
		"{\"code\":\"CONTRACT_NOT_FOUND\",\"code\":\"CONTRACT_NOT_FOUND\"}",
		"{\"code\":\"CONTRACT_NOT_FOUND\",\"co\\u0064e\":\"ABC\"}",
	} {
		in = mcptools.ExplainErrorInput{}
		terr := decodeArgs(json.RawMessage(raw), allowed, &in)
		if terr == nil || terr.Code != mcptools.CodeInput {
			t.Errorf("%s was not refused with the input error: %+v", raw, terr)
		}
	}
}
