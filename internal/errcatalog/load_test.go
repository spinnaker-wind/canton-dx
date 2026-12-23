// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package errcatalog

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// goodEntry returns the YAML of one valid entry whose code is code and
// whose signal is signal (omitted when empty). It is the base every
// adversarial case mutates.
func goodEntry(code, signal string) string {
	s := "  - code: " + code + `
    category: not_found
    canton_category: InvalidGivenCurrentSystemStateResourceMissing
    canton_category_id: 11
    grpc_status: NOT_FOUND
    summary: "A short summary."
    cause: "A likely cause."
    remediation:
      - "Do the first thing."
    docs_url: "https://docs.canton.network/appdev/reference/error-codes"
    source_url: "https://github.com/digital-asset/canton/blob/v3.7.4/community/x/Y.scala"
`
	if signal != "" {
		s += "    signals:\n      - \"" + signal + "\"\n"
	}
	return s
}

// goodCatalog returns a one-entry valid catalog.
func goodCatalog() string {
	return "version: 1\nerrors:\n" + goodEntry("CONTRACT_NOT_FOUND", "")
}

// mutate returns goodCatalog with the first occurrence of old replaced by
// repl, and fails the test if old is absent (so a typo cannot make a case
// vacuous).
func mutate(t *testing.T, old, repl string) string {
	t.Helper()
	g := goodCatalog()
	if !strings.Contains(g, old) {
		t.Fatalf("base catalog has no %q", old)
	}
	return strings.Replace(g, old, repl, 1)
}

func TestGoodCatalogLoads(t *testing.T) {
	c, err := Load([]byte(goodCatalog()))
	if err != nil || c.Len() != 1 {
		t.Fatalf("Load(good) = %v, %v", c, err)
	}
}

// TestLoadRefuses is the table of adversarial and malformed catalogs. Each
// row must fail with the named sentinel, and the error text must not carry
// the planted marker (errors never quote input).
func TestLoadRefuses(t *testing.T) {
	const marker = "PLANTEDSECRET0123"
	padded := func(n int) string { // a valid catalog padded with comment lines to n bytes
		g := goodCatalog()
		var b strings.Builder
		b.WriteString(g)
		for b.Len() < n-1 {
			b.WriteString("#")
			if b.Len()%80 == 0 {
				b.WriteString("\n")
			}
		}
		out := b.String()
		return out[:n-1] + "\n"
	}
	manyEntries := func(n int) string {
		var b strings.Builder
		b.WriteString("version: 1\nerrors:\n")
		for i := 0; i < n; i++ {
			b.WriteString(goodEntry(fmt.Sprintf("ERR_CODE_%03d", i), ""))
		}
		return b.String()
	}
	manyItems := "version: 1\nerrors:\n" + strings.Replace(goodEntry("CONTRACT_NOT_FOUND", ""),
		"      - \"Do the first thing.\"\n", strings.Repeat("      - \"x\"\n", 6000), 1)
	laughs := "version: 1\nerrors:\n  - &a [x, x]\n  - &b [*a, *a]\n  - &c [*b, *b]\n  - &d [*c, *c]\n"
	cases := []struct {
		name string
		in   string
		want error
	}{
		{"too large", padded(MaxCatalogBytes + 1), ErrTooLarge},
		{"empty", "", ErrEmpty},
		{"only comments", "# nothing here\n\n", ErrEmpty},
		{"billion laughs", laughs, ErrAnchor},
		{"anchor on an entry", strings.Replace(goodCatalog(), "  - code:", "  - &a code:", 1), ErrAnchor},
		{"alias to an unknown anchor", mutate(t, "summary: \"A short summary.\"", "summary: *nope"), ErrUnparsable},
		{"merge key", mutate(t, "    category: not_found", "    <<: {category: not_found}\n    category: not_found"), ErrMergeKey},
		{"explicit tag", mutate(t, "code: CONTRACT_NOT_FOUND", "code: !!str CONTRACT_NOT_FOUND"), ErrExplicitTag},
		{"custom tag", mutate(t, "code: CONTRACT_NOT_FOUND", "code: !evil CONTRACT_NOT_FOUND"), ErrExplicitTag},
		{"node bomb", manyItems, ErrTooManyNodes},
		{"deep flow nesting", "version: 1\nerrors: " + strings.Repeat("[", 100000) + strings.Repeat("]", 100000) + "\n", ErrUnparsable},
		{"nesting in a value", mutate(t, "      - \"Do the first thing.\"", "      - [[[[[[[[[[x]]]]]]]]]]"), ErrInvalidValue},
		{"two documents", goodCatalog() + "---\n" + goodCatalog(), ErrMultipleDocuments},
		{"empty second document", goodCatalog() + "---\n", ErrMultipleDocuments},
		{"unknown root field", goodCatalog() + marker + ": 1\n", ErrUnknownField},
		{"unknown entry field", mutate(t, "    category:", "    "+marker+": x\n    category:"), ErrUnknownField},
		{"duplicate entry key", mutate(t, "    category: not_found", "    category: not_found\n    category: contention"), ErrDuplicateKey},
		{"duplicate root key", goodCatalog() + "version: 1\n", ErrDuplicateKey},
		{"duplicate code", goodCatalog() + goodEntry("CONTRACT_NOT_FOUND", ""), ErrDuplicateCode},
		{"duplicate signal", "version: 1\nerrors:\n" + goodEntry("AAA_ONE", "the same phrase here") + goodEntry("AAA_TWO", "the same phrase here"), ErrDuplicateSignal},
		{"raw ESC byte", mutate(t, "A short summary.", "A short \x1b[31msummary."), ErrEncoding},
		{"raw NUL byte", mutate(t, "A short summary.", "A short \x00summary."), ErrEncoding},
		{"raw tab", mutate(t, "A short summary.", "A short\tsummary."), ErrEncoding},
		{"raw DEL", mutate(t, "A short summary.", "A short \x7fsummary."), ErrEncoding},
		{"invalid UTF-8", mutate(t, "A short summary.", "A short \xff\xfesummary."), ErrEncoding},
		{"non-ASCII text", mutate(t, "A short summary.", "A short sum\u00e9mary."), ErrEncoding},
		{"bidi override raw", mutate(t, "A short summary.", "A short \u202esummary."), ErrEncoding},
		{"byte order mark", "\ufeff" + goodCatalog(), ErrEncoding},
		{"UTF-16 byte order mark", "\xff\xfe" + goodCatalog(), ErrEncoding},
		{"escaped ESC in a string", mutate(t, "A short summary.", "A short \\x1b[31msummary."), ErrInvalidEntry},
		{"escaped bidi in a string", mutate(t, "A short summary.", "A short \\u202esummary."), ErrInvalidEntry},
		{"escaped NUL in a string", mutate(t, "A short summary.", "A short \\0summary."), ErrInvalidEntry},
		{"escaped newline in a string", mutate(t, "A short summary.", "A short\\nsummary."), ErrInvalidEntry},
		{"version 2", mutate(t, "version: 1", "version: 2"), ErrBadVersion},
		{"version as string", mutate(t, "version: 1", "version: \"1\""), ErrInvalidValue},
		{"version missing", strings.Replace(goodCatalog(), "version: 1\n", "", 1), ErrInvalidValue},
		{"errors missing", "version: 1\n", ErrInvalidValue},
		{"errors empty list", "version: 1\nerrors: []\n", ErrInvalidValue},
		{"errors is a mapping", "version: 1\nerrors: {}\n", ErrInvalidValue},
		{"entry is a scalar", "version: 1\nerrors:\n  - CONTRACT_NOT_FOUND\n", ErrInvalidValue},
		{"root is a list", "- a\n- b\n", ErrInvalidValue},
		{"root is a scalar", "just text\n", ErrInvalidValue},
		{"null summary", mutate(t, "summary: \"A short summary.\"", "summary:"), ErrInvalidValue},
		{"int where string", mutate(t, "summary: \"A short summary.\"", "summary: 12"), ErrInvalidValue},
		{"bool where string", mutate(t, "summary: \"A short summary.\"", "summary: true"), ErrInvalidValue},
		{"string where int", mutate(t, "canton_category_id: 11", "canton_category_id: \"11\""), ErrInvalidValue},
		{"mapping where list", mutate(t, "remediation:\n      - \"Do the first thing.\"", "remediation: {a: b}"), ErrInvalidValue},
		{"empty summary", mutate(t, "\"A short summary.\"", "\"\""), ErrInvalidEntry},
		{"blank summary", mutate(t, "\"A short summary.\"", "\"   \""), ErrInvalidEntry},
		{"padded summary", mutate(t, "\"A short summary.\"", "\" A short summary.\""), ErrInvalidEntry},
		{"over-long summary", mutate(t, "A short summary.", strings.Repeat("a", maxSummary+1)), ErrInvalidEntry},
		{"empty cause", mutate(t, "\"A likely cause.\"", "\"\""), ErrInvalidEntry},
		{"empty remediation list", mutate(t, "remediation:\n      - \"Do the first thing.\"", "remediation: []"), ErrInvalidEntry},
		{"empty remediation item", mutate(t, "\"Do the first thing.\"", "\"\""), ErrInvalidEntry},
		{"lowercase code", mutate(t, "code: CONTRACT_NOT_FOUND", "code: contract_not_found"), ErrInvalidEntry},
		{"short code", mutate(t, "code: CONTRACT_NOT_FOUND", "code: AB"), ErrInvalidEntry},
		{"code with hyphen", mutate(t, "code: CONTRACT_NOT_FOUND", "code: CONTRACT-NOT-FOUND"), ErrInvalidEntry},
		{"unknown category", mutate(t, "category: not_found", "category: bogus"), ErrInvalidEntry},
		{"unknown canton category", mutate(t, "canton_category: InvalidGivenCurrentSystemStateResourceMissing", "canton_category: Made"), ErrInvalidEntry},
		{"canton id mismatch", mutate(t, "canton_category_id: 11", "canton_category_id: 8"), ErrInvalidEntry},
		{"grpc mismatch", mutate(t, "grpc_status: NOT_FOUND", "grpc_status: ABORTED"), ErrInvalidEntry},
		{"http docs url", mutate(t, "https://docs.canton.network/appdev", "http://docs.canton.network/appdev"), ErrInvalidEntry},
		{"other host", mutate(t, "https://docs.canton.network/appdev", "https://example.com/appdev"), ErrInvalidEntry},
		{"userinfo host", mutate(t, "https://docs.canton.network/appdev", "https://docs.canton.network@example.com/appdev"), ErrInvalidEntry},
		{"url with port", mutate(t, "https://docs.canton.network/appdev", "https://docs.canton.network:8443/appdev"), ErrInvalidEntry},
		{"url with query", mutate(t, "error-codes\"", "error-codes?x=1\""), ErrInvalidEntry},
		{"url with fragment", mutate(t, "error-codes\"", "error-codes#x\""), ErrInvalidEntry},
		{"url with percent escape", mutate(t, "error-codes\"", "error%2dcodes\""), ErrInvalidEntry},
		{"url with dot segment", mutate(t, "/appdev/reference", "/appdev/../reference"), ErrInvalidEntry},
		{"url without path", mutate(t, "https://docs.canton.network/appdev/reference/error-codes", "https://docs.canton.network"), ErrInvalidEntry},
		{"javascript url", mutate(t, "https://docs.canton.network/appdev/reference/error-codes", "javascript:alert(1)"), ErrInvalidEntry},
		{"github outside digital-asset", mutate(t, "github.com/digital-asset/", "github.com/someone-else/"), ErrInvalidEntry},
		{"short signal", mutate(t, "    source_url:", "    signals: [\"short\"]\n    source_url:"), ErrInvalidEntry},
		{"bad corpus name", mutate(t, "    source_url:", "    corpus: [\"../etc\"]\n    source_url:"), ErrInvalidEntry},
		{"too many entries", manyEntries(MaxEntries + 1), ErrTooManyEntries},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load([]byte(tc.in))
			if err == nil {
				t.Fatalf("Load accepted the input (%d entries)", c.Len())
			}
			if c != nil {
				t.Error("Load returned a catalog with an error")
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			var ce *Error
			if !errors.As(err, &ce) {
				t.Errorf("error %T is not an *Error", err)
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("error text quotes the input: %q", err.Error())
			}
		})
	}
}

// TestLoadAcceptsBoundaries checks the limits are inclusive: exactly the
// byte cap, and exactly MaxEntries entries, load.
func TestLoadAcceptsBoundaries(t *testing.T) {
	g := goodCatalog()
	pad := strings.Repeat("#", MaxCatalogBytes-len(g)-1) + "\n"
	if c, err := Load([]byte(g + pad)); err != nil || c == nil {
		t.Errorf("a catalog of exactly %d bytes: %v", MaxCatalogBytes, err)
	}
	var b strings.Builder
	b.WriteString("version: 1\nerrors:\n")
	for i := 0; i < MaxEntries; i++ {
		b.WriteString(goodEntry(fmt.Sprintf("ERR_CODE_%03d", i), ""))
	}
	if c, err := Load([]byte(b.String())); err != nil || c.Len() != MaxEntries {
		t.Errorf("a catalog of %d entries: %v", MaxEntries, err)
	}
	crlf := strings.ReplaceAll(goodCatalog(), "\n", "\r\n")
	if _, err := Load([]byte(crlf)); err != nil {
		t.Errorf("CRLF line ends: %v", err)
	}
}

// TestLoadDoesNotChangeInput checks Load leaves its argument alone.
func TestLoadDoesNotChangeInput(t *testing.T) {
	in := []byte(goodCatalog())
	cp := append([]byte(nil), in...)
	if _, err := Load(in); err != nil {
		t.Fatal(err)
	}
	if string(in) != string(cp) {
		t.Error("Load changed its input")
	}
}

// TestWalkerRefusesAnAliasNode covers the defense in depth branch: through
// Load an alias is reported as its anchor first, so ErrAlias needs a
// hand-built node.
func TestWalkerRefusesAnAliasNode(t *testing.T) {
	err := (&walker{}).enter(&yaml.Node{Kind: yaml.AliasNode}, 1)
	if !errors.Is(err, ErrAlias) {
		t.Errorf("enter(alias) = %v, want ErrAlias", err)
	}
}

// TestWalkerDepthBoundary checks the depth cap is exactly maxYAMLDepth.
func TestWalkerDepthBoundary(t *testing.T) {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "x"}
	if err := (&walker{}).enter(n, maxYAMLDepth); err != nil {
		t.Errorf("depth %d: %v", maxYAMLDepth, err)
	}
	if err := (&walker{}).enter(n, maxYAMLDepth+1); !errors.Is(err, ErrTooDeep) {
		t.Errorf("depth %d: %v, want ErrTooDeep", maxYAMLDepth+1, err)
	}
}

// TestLoadRecoversFromPanic checks a panic inside the parse comes back as
// ErrUnparsable and not as a crash.
func TestLoadRecoversFromPanic(t *testing.T) {
	c, err := loadGuarded(func([]byte) (*Catalog, error) { panic("boom " + "PLANTEDSECRET0123") }, nil)
	if c != nil || !errors.Is(err, ErrUnparsable) || strings.Contains(err.Error(), "PLANTED") {
		t.Errorf("loadGuarded = %v, %v", c, err)
	}
}

// FuzzLoad checks Load never panics and that whatever it accepts is within
// every limit. Seeds run as ordinary tests; "go test -fuzz=FuzzLoad" also
// generates inputs. It calls the unguarded load so a panic is a failure.
func FuzzLoad(f *testing.F) {
	f.Add([]byte(goodCatalog()))
	f.Add(embeddedYAML)
	f.Add([]byte(""))
	f.Add([]byte("version: 1\nerrors:\n  - &a x\n  - *a\n"))
	f.Add([]byte("---\n---\n"))
	f.Add([]byte("version: 1\nerrors: [[[[[[[[[[[[[[[[[x]]]]]]]]]]]]]]]]]\n"))
	f.Add([]byte("\x1b[31m\xff\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := load(data)
		if err != nil {
			if c != nil {
				t.Fatal("catalog returned with an error")
			}
			var ce *Error
			if !errors.As(err, &ce) {
				t.Fatalf("error %T is not an *Error", err)
			}
			return
		}
		if len(data) > MaxCatalogBytes || c.Len() == 0 || c.Len() > MaxEntries {
			t.Fatalf("accepted out-of-limit input: %d bytes, %d entries", len(data), c.Len())
		}
		for _, e := range c.Entries() {
			if err := validateEntry(0, e); err != nil {
				t.Fatalf("accepted an invalid entry: %v", err)
			}
		}
	})
}
