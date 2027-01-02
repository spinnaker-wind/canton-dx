// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package partyid

import (
	"strings"
	"testing"
)

// TestProblemBoundaries checks the Canton 3.7.4 Daml-LF Party grammar at
// its boundaries: length 255 against 256, every allowed punctuation mark,
// disallowed ASCII, and empty, whitespace, NBSP, zero-width and non-ASCII.
func TestProblemBoundaries(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string // "" means accepted
	}{
		{"plain name", "Alice", ""},
		{"ledger party id", "Alice::1220abcd", ""},
		{"colon", "A:B", ""},
		{"minus", "A-B", ""},
		{"underscore", "A_B", ""},
		{"inner space", "A B", ""},
		{"leading and trailing space around a name", " Alice ", ""},
		{"all allowed punctuation", "aZ09:-_ ", ""},
		{"length 255", strings.Repeat("p", 255), ""},
		{"length 256", strings.Repeat("p", 256), "longer than 255 characters"},
		{"length 255 with punctuation", strings.Repeat("a:", 127) + "b", ""},
		{"empty", "", "empty"},
		{"one space", " ", "whitespace only"},
		{"several spaces", "   ", "whitespace only"},
		{"tab", "	", "character outside the Daml-LF party grammar"},
		{"newline", "\n", "character outside the Daml-LF party grammar"},
		{"dot", "A.B", "character outside the Daml-LF party grammar"},
		{"at sign", "A@B", "character outside the Daml-LF party grammar"},
		{"slash", "A/B", "character outside the Daml-LF party grammar"},
		{"hash", "A#B", "character outside the Daml-LF party grammar"},
		{"nbsp", "Alice\u00a0", "character outside the Daml-LF party grammar"},
		{"nbsp only", "\u00a0", "character outside the Daml-LF party grammar"},
		{"zero-width space", "Alice\u200b", "character outside the Daml-LF party grammar"},
		{"zero-width space only", "\u200b", "character outside the Daml-LF party grammar"},
		{"zero-width joiner", "\u200d", "character outside the Daml-LF party grammar"},
		{"non-ascii letter", "Alíce", "character outside the Daml-LF party grammar"},
		{"invalid utf-8", "A\xff", "character outside the Daml-LF party grammar"},
	}
	for _, c := range cases {
		if got := Problem(c.in); got != c.want {
			t.Errorf("%s: Problem(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
		if Valid(c.in) != (c.want == "") {
			t.Errorf("%s: Valid disagrees with Problem", c.name)
		}
	}
	if MaxLen != 255 {
		t.Errorf("MaxLen = %d, want 255", MaxLen)
	}
}
