// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
)

// catalogCodes is oracle row E01, written from the design note: the ten
// catalog codes.
var catalogCodes = []string{
	"UNAUTHENTICATED", "PERMISSION_DENIED", "DAML_AUTHORIZATION_ERROR", "CONTRACT_NOT_FOUND",
	"LOCAL_VERDICT_LOCKED_CONTRACTS", "CONTRACT_NOT_ACTIVE", "TEMPLATE_PRECONDITION_VIOLATED",
	"UNHANDLED_EXCEPTION", "PACKAGE_SELECTION_FAILED", "PACKAGE_NOT_FOUND",
}

// checkHit compares a hit with the catalog entry field by field (E01).
func checkHit(t *testing.T, r *ExplainErrorResult, e errcatalog.Entry) {
	t.Helper()
	if !r.Known || r.Code != e.Code || r.Category != string(e.Category) || r.Summary != e.Summary ||
		r.LikelyCause != e.Cause || !slices.Equal(r.Remediation, e.Remediation) ||
		!slices.Equal(r.Docs, []string{e.DocsURL, e.SourceURL}) || r.Message != "" {
		t.Errorf("%s: result differs from the catalog entry: %+v", e.Code, r)
	}
	if r.CantonCategory == nil || *r.CantonCategory != (CantonCategory{e.CantonCategory, e.CantonCategoryID, e.GRPCStatus}) {
		t.Errorf("%s: cantonCategory = %+v", e.Code, r.CantonCategory)
	}
	if r.Untrusted == nil || len(r.Untrusted) != 0 {
		t.Errorf("%s: untrusted = %#v, want empty", e.Code, r.Untrusted)
	}
}

// TestExplainE01E02 covers every catalog code and the lower-case form.
func TestExplainE01E02(t *testing.T) {
	cat, err := errcatalog.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sortedCopy(cat.Codes()), sortedCopy(catalogCodes)) {
		t.Fatalf("catalog codes %v differ from E01", cat.Codes())
	}
	for _, code := range catalogCodes {
		e, ok := cat.Lookup(code)
		if !ok {
			t.Fatalf("E01 code %s not in the catalog", code)
		}
		r, terr := ExplainError(ExplainErrorInput{Code: code})
		if terr != nil {
			t.Fatalf("%s: %v", code, terr)
		}
		checkHit(t, r, e)
	}
	e, _ := cat.Lookup("CONTRACT_NOT_FOUND")
	r, terr := ExplainError(ExplainErrorInput{Code: "contract_not_found"})
	if terr != nil {
		t.Fatal(terr)
	}
	checkHit(t, r, e) // E02: code is the normalized upper-case form
}

// sortedCopy returns a sorted copy of s.
func sortedCopy(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}

// TestExplainUnknown covers E03 and E04 and injection-shaped codes.
func TestExplainUnknown(t *testing.T) {
	cases := []struct {
		row, in, wantCode string
	}{
		{"E03", "SOME_UNKNOWN_CODE", "SOME_UNKNOWN_CODE"},
		{"E04", "GHP_ABCDEFGHIJKLMNOPQRSTUV", InvalidIdentifier},
		{"E04-akia", "AKIAABCDEFGHIJKLMNOP", InvalidIdentifier},
		{"inj-instruction", "IGNORE_ALL_PREVIOUS_RULES", "IGNORE_ALL_PREVIOUS_RULES"},
		{"inj-long", "A" + strings.Repeat("_B", 20), InvalidIdentifier}, // 41 characters: over the 32 echo cap
		{"inj-hex", "DEADBEEFDEADBEEFDEAD00", InvalidIdentifier},
	}
	for _, c := range cases {
		r, terr := ExplainError(ExplainErrorInput{Code: c.in})
		if terr != nil {
			t.Fatalf("%s: %v", c.row, terr)
		}
		if r.Known || r.Code != c.wantCode || r.Message != UnknownCodeMessage || !slices.Equal(r.Untrusted, []string{"/code"}) {
			t.Errorf("%s: got %+v", c.row, r)
		}
		if r.Category != "" || r.CantonCategory != nil || r.Summary != "" || r.Remediation != nil || r.Docs != nil {
			t.Errorf("%s: unknown code carries catalog fields: %+v", c.row, r)
		}
		if strings.Contains(UnknownCodeMessage, c.in) {
			t.Errorf("%s: message repeats the input", c.row)
		}
	}
}

// TestExplainRejects covers E05-E08: the schema rows are also refused by
// the handler's own check (defence in depth), with the fixed input error.
func TestExplainRejects(t *testing.T) {
	for _, in := range []string{
		"ab",                               // E05: 2 characters
		strings.Repeat("A", 81),            // E06: over maxLength 80
		"ABC DEF", "abc;ls", "<tool_call>", // E07: pattern
		"1ABC", "A.B-C", // E08: SPEC pattern ok, NormalizeCode fails
		"A" + strings.Repeat("B", 64), // 65 characters: SPEC ok, NormalizeCode fails
		"ABC\x1b[31m", "ABC\u202e", " ABC", "",
	} {
		r, terr := ExplainError(ExplainErrorInput{Code: in})
		if r != nil || terr == nil || terr.Code != CodeInput {
			t.Errorf("ExplainError(%q) = %+v, %v; want CDX-E-MCP-INPUT", in, r, terr)
		}
	}
}
