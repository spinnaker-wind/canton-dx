// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"encoding/json"
	"strings"
	"testing"
)

// wantCategories is design note section 9, written from the note: each
// code and its category.
var wantCategories = map[ErrorCode]ErrorCategory{
	"CDX-E-MCP-INPUT":     "input",
	"CDX-E-MCP-PATH":      "input",
	"CDX-E-MCP-TOO-LARGE": "input",
	"CDX-E-MCP-NOT-FOUND": "not_found",
	"CDX-E-MCP-PARSE":     "input",
	"CDX-E-MCP-SCHEMA":    "input",
	"CDX-E-MCP-BUSY":      "policy",
	"CDX-E-MCP-TIMEOUT":   "policy",
	"CDX-E-MCP-INTERNAL":  "internal",
	"CDX-E-MCP-WORKSPACE": "environment",
	"CDX-E-MCP-LIMIT":     "input",
}

// TestErrorTable checks the closed table against section 9 and that every
// message is fixed, single-line, plain ASCII text with no format verb.
func TestErrorTable(t *testing.T) {
	codes := ErrorCodes()
	if len(codes) != len(wantCategories) || len(errorTable) != len(wantCategories) {
		t.Fatalf("table has %d codes, list %d, want %d", len(errorTable), len(codes), len(wantCategories))
	}
	for _, c := range codes {
		e := NewError(c)
		if e.Code != c || e.Category != wantCategories[c] {
			t.Errorf("%s: got %s/%s, want category %s", c, e.Code, e.Category, wantCategories[c])
		}
		if e.Message == "" || strings.ContainsAny(e.Message, "%\n\t") {
			t.Errorf("%s: message %q is not fixed single-line text", c, e.Message)
		}
		for _, r := range e.Message {
			if r < 0x20 || r > 0x7e {
				t.Errorf("%s: message has non-ASCII %q", c, r)
			}
		}
	}
}

// TestNewErrorUnknown checks that an unknown code cannot make a new error
// shape: it becomes the internal error.
func TestNewErrorUnknown(t *testing.T) {
	e := NewError("CDX-E-MCP-MADE-UP")
	if e.Code != CodeInternal || e.Category != CategoryInternal {
		t.Fatalf("got %+v", e)
	}
}

// TestToolErrorJSON pins the wire shape {code, category, message}.
func TestToolErrorJSON(t *testing.T) {
	b, err := json.Marshal(NewError(CodeInput))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"code\":\"CDX-E-MCP-INPUT\",\"category\":\"input\",\"message\":\"An argument was not accepted by the tool.\"}"
	if string(b) != want {
		t.Fatalf("got %s\nwant %s", b, want)
	}
	if err := CheckSources(NewError(CodeInput), nil); err != nil {
		t.Fatal(err)
	}
	if got := NewError(CodeBusy).Error(); got != "CDX-E-MCP-BUSY: "+errorTable[CodeBusy].message {
		t.Fatalf("Error() = %q", got)
	}
}
