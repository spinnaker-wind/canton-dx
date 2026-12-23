// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestText checks the sanitization helper: controls and invisible
// characters removed, one line, rune cap with ellipsis.
func TestText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"plain", "hello", 10, "hello"},
		{"ansi", "red\x1b[31mtext\x1b[0m", 20, "redtext"},
		{"osc", "a\x1b]0;title\x07b", 20, "ab"},
		{"bidi", "a\u202eb\u2066c", 20, "abc"},
		{"zero-width", "a\u200bb\ufeffc", 20, "abc"},
		{"newlines", "a\nb\tc\rd", 20, "a b cd"},
		{"cap", "abcdefghij", 6, "abc..."},
		{"cap-exact", "abcdef", 6, "abcdef"},
		{"cap-runes", "\u00e9\u00e9\u00e9\u00e9\u00e9\u00e9\u00e9", 5, "\u00e9\u00e9..."},
		{"tiny-cap", "abcdefgh", 1, "a..."},
		{"empty", "", 5, ""},
		{"invalid-utf8", "a\xffb", 5, "ab"},
	}
	for _, c := range cases {
		if got := Text(c.in, c.max); got != c.want {
			t.Errorf("%s: Text(%q, %d) = %q, want %q", c.name, c.in, c.max, got, c.want)
		}
	}
}

// TestTextBounded checks that a huge hostile value is cut to the cap and
// still valid UTF-8 without control characters.
func TestTextBounded(t *testing.T) {
	in := strings.Repeat("\u202e\u00e9\x1b[1m", 1<<16)
	got := Text(in, DefaultTextRunes)
	if n := utf8.RuneCountInString(got); n > DefaultTextRunes {
		t.Fatalf("runes = %d, want <= %d", n, DefaultTextRunes)
	}
	if !utf8.ValidString(got) || strings.ContainsAny(got, "\x1b\u202e\n") {
		t.Fatalf("unsafe output %q", got)
	}
}
