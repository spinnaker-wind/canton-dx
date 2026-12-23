// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package errcatalog

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestNormalizeCode(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"CONTRACT_NOT_FOUND", "CONTRACT_NOT_FOUND", true},
		{"contract_not_found", "CONTRACT_NOT_FOUND", true},
		{"  Contract_Not_Found \n", "CONTRACT_NOT_FOUND", true},
		{"", "", false},
		{"AB", "", false},
		{"CONTRACT NOT FOUND", "", false},
		{"CONTRACT_NOT_FOUND\nX", "", false},
		{"CONTRACT-NOT-FOUND", "", false},
		{"1CONTRACT", "", false},
		{"CONTRACT_NOT_F\u00d6UND", "", false},
		{strings.Repeat("A", 65), "", false},
		{"\x1b[31mCONTRACT_NOT_FOUND", "", false},
	} {
		got, ok := NormalizeCode(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("NormalizeCode(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestLookup(t *testing.T) {
	c := loadEmbedded(t)
	for _, code := range pinnedCodes {
		e, ok := c.Lookup(code)
		if !ok || e.Code != code {
			t.Errorf("Lookup(%q) = %q, %v", code, e.Code, ok)
		}
		if e2, ok := c.Lookup(strings.ToLower(code)); !ok || e2.Code != code {
			t.Errorf("Lookup(lower %q) = %q, %v", code, e2.Code, ok)
		}
	}
	for _, bad := range []string{
		"", "NOT_A_CODE", "CONTRACT_NOT_FOUND_", "CONTRACT_NOT_FOUN", "CONTRACT_NOT_FOUND\n; rm -rf /",
		"\x1b[31mCONTRACT_NOT_FOUND", strings.Repeat("A", 1<<20), "CONTRACT_NOT_F\u00d6UND",
	} {
		if e, ok := c.Lookup(bad); ok {
			t.Errorf("Lookup(%.30q) = %q, want not found", bad, e.Code)
		}
	}
}

// TestMatchRealisticText feeds the matcher the shapes Canton text takes:
// a gRPC status message, a participant log line, and JSON.
func TestMatchRealisticText(t *testing.T) {
	c := loadEmbedded(t)
	for _, tc := range []struct {
		name string
		in   string
		code string
		kind MatchKind
	}{
		{"grpc status message", "CONTRACT_NOT_FOUND(11,c0ffee03): Contract could not be found with id 00aabb", "CONTRACT_NOT_FOUND", MatchCode},
		{"grpc status with prefix", "NOT_FOUND: CONTRACT_NOT_FOUND - Contract could not be found with id 00aabb", "CONTRACT_NOT_FOUND", MatchCode},
		{"locked contracts log", "LOCAL_VERDICT_LOCKED_CONTRACTS(2,ab12cd34): Rejected transaction is referring to locked contracts 00aa", "LOCAL_VERDICT_LOCKED_CONTRACTS", MatchCode},
		{"code inside JSON", `{"code":"PERMISSION_DENIED","cause":"An error occurred."}`, "PERMISSION_DENIED", MatchCode},
		{"code and a signal of another entry", "Contract could not be found with id 00 ... then UNAUTHENTICATED", "UNAUTHENTICATED", MatchCode},
		{"signal only: missing JWT", "The command is missing a (valid) JWT token", "UNAUTHENTICATED", MatchSignal},
		{"signal only: not sufficient", "The provided authorization token is not sufficient to authorize the intended command: x", "PERMISSION_DENIED", MatchSignal},
		{"signal only: authorizers", "Interpretation error: Error: node NodeId(0) (p:M:T) requires authorizers Bank, but only Alice were given", "DAML_AUTHORIZATION_ERROR", MatchSignal},
		{"signal only: not found", "Contract could not be found with id 00aabb", "CONTRACT_NOT_FOUND", MatchSignal},
		{"signal only: locked", "Rejected transaction is referring to locked contracts 00aa", "LOCAL_VERDICT_LOCKED_CONTRACTS", MatchSignal},
		{"signal only: precondition", "Template precondition violated: Iou:Iou", "TEMPLATE_PRECONDITION_VIOLATED", MatchSignal},
		{"signal only: package", "Could not find package.", "PACKAGE_NOT_FOUND", MatchSignal},
		{"earliest signal wins", "Could not find package. Contract could not be found with id 00", "PACKAGE_NOT_FOUND", MatchSignal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, found, err := c.Match(tc.in)
			if err != nil || !found {
				t.Fatalf("Match = %v, %v", found, err)
			}
			if m.Entry.Code != tc.code || m.Kind != tc.kind {
				t.Errorf("Match = %s (%s), want %s (%s)", m.Entry.Code, m.Kind, tc.code, tc.kind)
			}
		})
	}
}

func TestMatchNoMatch(t *testing.T) {
	c := loadEmbedded(t)
	for _, in := range []string{
		"", "nothing to see", "xCONTRACT_NOT_FOUND", "CONTRACT_NOT_FOUNDx", "CONTRACT_NOT_FOUND2",
		"contract_not_found", "CONTRACT NOT FOUND", "CONTRACT_NOT_FOUN", "_CONTRACT_NOT_FOUND_",
		"contract could not be found with id", // signals are case sensitive
	} {
		if m, found, err := c.Match(in); found || err != nil {
			t.Errorf("Match(%q) = %s, %v, %v; want no match", in, m.Entry.Code, found, err)
		}
	}
}

func TestMatchInputBounds(t *testing.T) {
	c := loadEmbedded(t)
	atCap := strings.Repeat(" ", MaxInputBytes-len("UNAUTHENTICATED")) + "UNAUTHENTICATED"
	if m, found, err := c.Match(atCap); err != nil || !found || m.Entry.Code != "UNAUTHENTICATED" {
		t.Errorf("input of exactly the cap: %v %v", found, err)
	}
	if _, _, err := c.Match(atCap + "x"); !errors.Is(err, ErrInputTooLarge) {
		t.Errorf("input over the cap: %v, want ErrInputTooLarge", err)
	}
	for name, in := range map[string]string{
		"NUL": "CONTRACT_NOT_FOUND\x00", "invalid UTF-8": "CONTRACT_NOT_FOUND \xff\xfe", "truncated rune": "x\xe2\x82",
	} {
		if _, found, err := c.Match(in); !errors.Is(err, ErrInputEncoding) || found {
			t.Errorf("%s: %v %v, want ErrInputEncoding", name, found, err)
		}
	}
}

// TestMatchIsLinear runs the matcher on maximum size inputs built to be
// slow for a naive matcher (long near-miss words, long near-miss signal
// phrases, a single huge word). It asserts only a generous wall clock
// bound, which a quadratic or exponential matcher would blow through by
// orders of magnitude.
func TestMatchIsLinear(t *testing.T) {
	c := loadEmbedded(t)
	build := func(unit string) string { return strings.Repeat(unit, MaxInputBytes/len(unit)) }
	for name, in := range map[string]string{
		"near-miss word":     build("CONTRACT_NOT_FOUN "),
		"one huge word":      strings.Repeat("A", MaxInputBytes),
		"near-miss signal":   build("Contract could not be found with i "),
		"underscores":        strings.Repeat("_", MaxInputBytes),
		"repeated prefix":    build("Rejected transaction is referring to locked contract "),
		"alternating tokens": build("A_B C_D "),
	} {
		start := time.Now()
		if _, found, err := c.Match(in); found || err != nil {
			t.Errorf("%s: %v %v", name, found, err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
}

// TestMatchTieBreakAndSignalOrder uses a small catalog to pin the signal
// rules: earliest wins; on the same position the longer phrase wins.
func TestMatchTieBreakAndSignalOrder(t *testing.T) {
	cat := "version: 1\nerrors:\n" +
		goodEntry("AAA_SHORT", "shared prefix phrase") +
		goodEntry("BBB_LONG", "shared prefix phrase and more") +
		goodEntry("CCC_LATE", "another unrelated phrase")
	c, err := Load([]byte(cat))
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"x shared prefix phrase and more":                     "BBB_LONG",
		"x shared prefix phrase only":                         "AAA_SHORT",
		"another unrelated phrase, then shared prefix phrase": "CCC_LATE",
		"shared prefix phrase then another unrelated phrase":  "AAA_SHORT",
	} {
		m, found, err := c.Match(in)
		if err != nil || !found || m.Entry.Code != want || m.Kind != MatchSignal {
			t.Errorf("Match(%q) = %s %v %v, want %s", in, m.Entry.Code, found, err, want)
		}
	}
}

func TestDisplayCode(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"plain", "SOME_CODE", `"SOME_CODE"`},
		{"empty", "", `""`},
		{"ANSI colour", "\x1b[31mRED\x1b[0m", `"RED"`},
		{"OSC title", "A\x1b]0;evil title\x07B", `"AB"`},
		{"newline and tab", "A\nB\tC\r", `"A B C"`},
		{"bidi override", "AB\u202eCD", `"ABCD"`},
		{"NUL", "A\x00B", `"AB"`},
		{"invalid UTF-8", "A\xffB", `"AB"`},
		{"quote and backslash", `a"b\c`, `"a\"b\\c"`},
		{"non-ASCII becomes escape", "caf\u00e9", `"caf\u00e9"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DisplayCode(tc.in); got != tc.want {
				t.Errorf("DisplayCode(%q) = %s, want %s", tc.in, got, tc.want)
			}
		})
	}
}

func TestDisplayCodeBounds(t *testing.T) {
	for _, in := range []string{
		strings.Repeat("A", 10), strings.Repeat("A", MaxDisplayChars), strings.Repeat("A", MaxDisplayChars+1),
		strings.Repeat("A", 10<<20), strings.Repeat("\u00e9", 5000), strings.Repeat("\x1b[31m", 100000),
		strings.Repeat("\xff", 100000), "PLANTED_FAKE_SECRET_" + strings.Repeat("x", 500),
	} {
		got := DisplayCode(in)
		// At most 128 characters plus the two quotes; every character is
		// printable ASCII, so nothing can move a cursor or recolour output.
		if len(got) < 2 || got[0] != '"' || got[len(got)-1] != '"' {
			t.Fatalf("not quoted: %.40q", got)
		}
		if n := utf8.RuneCountInString(got) - 2; n > MaxDisplayChars*6 {
			t.Errorf("length %d for input of %d bytes", n, len(in))
		}
		for i := 0; i < len(got); i++ {
			if got[i] < 0x20 || got[i] > 0x7e {
				t.Fatalf("byte 0x%02x in %.40q", got[i], got)
			}
		}
	}
	// The cap itself: 129 plain characters become 125 plus "...".
	got := DisplayCode(strings.Repeat("A", MaxDisplayChars+1))
	if want := `"` + strings.Repeat("A", MaxDisplayChars-3) + `..."`; got != want {
		t.Errorf("capped = %s", got)
	}
	if got := DisplayCode(strings.Repeat("A", MaxDisplayChars)); got != `"`+strings.Repeat("A", MaxDisplayChars)+`"` {
		t.Error("a code of exactly the cap was changed")
	}
}

// FuzzMatch checks Match and DisplayCode never panic and keep their
// contracts for any input.
func FuzzMatch(f *testing.F) {
	for _, s := range []string{"", "CONTRACT_NOT_FOUND", "x\x00y", "\xff", fixtures["CONTRACT_NOT_FOUND"], "Could not find package."} {
		f.Add(s)
	}
	c, err := Embedded()
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, s string) {
		m, found, err := c.Match(s)
		if err == nil && found {
			if _, ok := c.Lookup(m.Entry.Code); !ok {
				t.Fatalf("matched a code the catalog does not hold: %q", m.Entry.Code)
			}
		}
		d := DisplayCode(s)
		if len(d) < 2 || d[0] != '"' || d[len(d)-1] != '"' {
			t.Fatalf("DisplayCode not quoted: %q", d)
		}
		for i := 0; i < len(d); i++ {
			if d[i] < 0x20 || d[i] > 0x7e {
				t.Fatalf("DisplayCode byte 0x%02x", d[i])
			}
		}
		c.Lookup(s)
	})
}
