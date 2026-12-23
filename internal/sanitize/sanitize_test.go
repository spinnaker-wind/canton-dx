// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sanitize

import (
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestString(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "plain", in: "visible Alice", want: "visible Alice"},
		{name: "keeps tab and newline", in: "a\tb\nc", want: "a\tb\nc"},
		{name: "strips CR and other C0", in: "a\r\nb\x00c\x07d\x08e", want: "a\nbcde"},
		{name: "strips DEL", in: "ok\x7fgo", want: "okgo"},
		{name: "SGR CSI", in: "\x1b[31mred\x1b[0m", want: "red"},
		{name: "CSI private byte", in: "x\x1b[>cy", want: "xy"},
		{name: "CSI intermediate byte", in: "x\x1b[1 qy", want: "xy"},
		{name: "OSC 8 ST", in: "a\x1b]8;;http://evil\x1b\\clickb", want: "aclickb"},
		{name: "OSC BEL", in: "a\x1b]0;title\x07b", want: "ab"},
		{name: "unterminated OSC", in: "pre\x1b]8;;http://evil", want: "pre"},
		{name: "C1 CSI U+009B", in: "x\u009b31my", want: "xy"},
		{name: "C1 CSI private byte", in: "x\u009b>cy", want: "xy"},
		{name: "C1 OSC U+009D", in: "a\u009d8;;http://evil\u009cb", want: "ab"},
		{name: "other C1", in: "a\u0080b\u0081c", want: "abc"},
		{name: "bidi override U+202E", in: "abc\u202Eevil", want: "abcevil"},
		{name: "bidi overrides U+202A-E", in: "A\u202A\u202B\u202C\u202D\u202EB", want: "AB"},
		{name: "bidi isolates U+2066-9", in: "A\u2066\u2067\u2068\u2069B", want: "AB"},
		{name: "LRM/RLM and Arabic letter mark", in: "A\u200E\u200F\u061CB", want: "AB"},
		{name: "drops U+FFFD", in: "a\uFFFDb", want: "ab"},
		{name: "zero width", in: "a\u200B\u200C\u200D\u2060\uFEFFb", want: "ab"},
		{name: "line and paragraph separators", in: "a\u2028b\u2029c", want: "abc"},
		{name: "tag characters", in: "a" + string(rune(0xE0061)) + string(rune(0xE007F)) + "b", want: "ab"},
		{name: "noncharacters BMP", in: "a\uFDD0\uFDEFx\uFFFEb", want: "axb"},
		{name: "noncharacters other planes", in: "a" + string(rune(0x1FFFE)) + string(rune(0x10FFFF)) + "b", want: "ab"},
		{name: "xml specials kept", in: `<&"]]>`, want: `<&"]]>`},
		{name: "invisible math U+2061-2064", in: "a\u2061\u2062\u2063\u2064b", want: "ab"},
		{name: "soft hyphen U+00AD", in: "a\u00ADb", want: "ab"},
		{name: "Mongolian vowel separator U+180E", in: "a\u180Eb", want: "ab"},
		{name: "Mongolian free variation selectors", in: "a\u180B\u180C\u180D\u180Fb", want: "ab"},
		{name: "keeps Mongolian nirugu U+180A", in: "a\u180Ab", want: "a\u180Ab"},
		{name: "combining grapheme joiner U+034F", in: "a\u034Fb", want: "ab"},
		{name: "Khmer inherent vowels U+17B4-17B5", in: "a\u17B4\u17B5b", want: "ab"},
		{name: "keeps neighbouring Khmer signs", in: "a\u17B3\u17B6b", want: "a\u17B3\u17B6b"},
		{name: "Hangul fillers", in: "a\u115F\u1160\u3164\uFFA0b", want: "ab"},
		{name: "keeps Hangul syllable", in: "\uAC00", want: "\uAC00"},
		{name: "variation selectors BMP", in: "a\uFE00\uFE0Fb", want: "ab"},
		{name: "variation selectors supplement", in: "a" + string(rune(0xE0100)) + string(rune(0xE01EF)) + "b", want: "ab"},
		{name: "interlinear annotation U+FFF9-FFFB", in: "a\uFFF9\uFFFA\uFFFBb", want: "ab"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := String(tc.in)
			if got != tc.want {
				t.Errorf("String(%q) = %q, want %q", tc.in, got, tc.want)
			}
			assertClean(t, got)
		})
	}
}

func TestStringDropsInvalidUTF8(t *testing.T) {
	in := "ok" + string([]byte{0xff, 0xfe}) + "go"
	got := String(in)
	if got != "okgo" {
		t.Errorf("got %q, want %q", got, "okgo")
	}
	assertClean(t, got)
	if !utf8.ValidString(got) {
		t.Errorf("result is not valid UTF-8: %q", got)
	}
}

func assertClean(t *testing.T, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Errorf("invalid UTF-8: %q", s)
	}
	for _, r := range s {
		if r == '\t' || r == '\n' {
			continue
		}
		if !keep(r) {
			t.Errorf("forbidden rune U+%04X remains: %q", r, s)
		}
	}
}

func TestValueTypedAndCollision(t *testing.T) {
	payload := "X\x1b[31m\u202E"
	type nested struct {
		Label string `json:"label"`
	}
	cases := []struct {
		name string
		in   any
	}{
		{name: "[]string", in: []string{payload, "ok"}},
		{name: "map[string]string", in: map[string]string{"k": payload}},
		{name: "nested struct", in: nested{Label: payload}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Value(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			b, err := jsonRound(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.ContainsRune(b, 0x1b) || strings.Contains(b, `\u001b`) || strings.ContainsRune(b, '\u202E') || strings.Contains(b, `\u202e`) || strings.Contains(b, `\u202E`) {
				t.Errorf("control leaked: %q", b)
			}
			if !strings.Contains(b, "X") {
				t.Errorf("lost text: %q", b)
			}
			assertClean(t, b)
		})
	}

	_, err := Value(map[string]string{"Alice": "a", "Alice\u202E": "b"})
	if !errors.Is(err, ErrCollision) {
		t.Errorf("Value collision: got %v, want ErrCollision", err)
	}
	_, err = Value(map[string]any{"Alice": "a", "Alice\u202E": "b"})
	if !errors.Is(err, ErrCollision) {
		t.Errorf("Value any-map collision: got %v, want ErrCollision", err)
	}
	_, err = Value(make(chan int))
	if !errors.Is(err, ErrValue) {
		t.Errorf("chan: got %v, want ErrValue", err)
	}
}

func jsonRound(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func TestMapKeyCollision(t *testing.T) {
	seen := map[string]struct{}{}
	k1, err := MapKey(seen, "Alice")
	if err != nil || k1 != "Alice" {
		t.Fatalf("first: %q %v", k1, err)
	}
	if _, err := MapKey(seen, "Alice\u202E"); !errors.Is(err, ErrCollision) {
		t.Fatalf("RLO key: got %v, want ErrCollision", err)
	}
}

func FuzzString(f *testing.F) {
	for _, s := range []string{
		"",
		"plain",
		"\x1b[31mred\x1b[0m",
		"a\u202Eevil",
		"a\u200Bb",
		"a\uFFFEb",
		"a" + string(rune(0xE0061)) + "b",
		"<&\"]]>",
		"a\tb\nc",
		"a\u2061\u00AD\u034F\u180E\u115F\uFE00b",
		"a" + string(rune(0xE0100)) + "\uFFF9b",
		"a\u17B4\u17B5\u180B\u180F\u180Cb",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := String(s)
		if !utf8.ValidString(got) {
			t.Fatalf("invalid UTF-8: %q", got)
		}
		if len(got) > len(s) {
			t.Fatalf("result grew: in %d out %d", len(s), len(got))
		}
		if String(got) != got {
			t.Fatalf("not idempotent: %q -> %q", s, got)
		}
		for _, r := range got {
			if fuzzForbidden(r) {
				t.Fatalf("kept forbidden U+%04X in %q", r, got)
			}
		}
	})
}

func TestValueKeepsIntegersAbove2to53(t *testing.T) {
	const exact = "9007199254740993"
	type wrap struct {
		N int64 `json:"n"`
	}
	cases := []struct {
		name string
		in   any
	}{
		{name: "struct int64", in: wrap{N: 9007199254740993}},
		{name: "RawMessage", in: json.RawMessage(`{"n":9007199254740993}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Value(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			m, ok := got.(map[string]any)
			if !ok {
				t.Fatalf("got %T, want map[string]any", got)
			}
			n, ok := m["n"].(json.Number)
			if !ok {
				t.Fatalf("n is %T %v, want json.Number", m["n"], m["n"])
			}
			if n.String() != exact {
				t.Errorf("n = %q, want %q", n.String(), exact)
			}
			if _, isFloat := m["n"].(float64); isFloat {
				t.Errorf("n was a float64; precision would be lost")
			}
		})
	}
}

func TestValueRejectsDuplicateKeys(t *testing.T) {
	cases := []struct {
		name string
		in   json.RawMessage
	}{
		{name: "top level", in: json.RawMessage(`{"a":1,"a":2}`)},
		{name: "same value", in: json.RawMessage(`{"a":1,"a":1}`)},
		{name: "nested object", in: json.RawMessage(`{"o":{"a":1,"a":2}}`)},
		{name: "inside array", in: json.RawMessage(`[{"a":1,"a":2}]`)},
		{name: "escaped codepoint", in: json.RawMessage(`{"a":1,"\u0061":2}`)},
		{name: "deeply nested", in: json.RawMessage(`{"x":{"y":[{"z":{"k":1,"k":2}}]}}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Value(tc.in)
			if !errors.Is(err, ErrDuplicateKey) {
				t.Errorf("got %v, want ErrDuplicateKey", err)
			}
		})
	}

	got, err := Value(json.RawMessage(`{"a":1,"b":{"a":2}}`))
	if err != nil {
		t.Fatalf("same key at different depths: %v", err)
	}
	m, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("got %T", got)
	}
	if _, ok := m["a"]; !ok {
		t.Error("missing top-level a")
	}
}

func TestValueRejectsHugeTypedSliceEarly(t *testing.T) {
	// Independent security review L-1: a 2M-item []string used to be marshaled (~44 MiB)
	// before the write cap rejected it. The node bound must trip first
	// and must not allocate a serialized copy.
	in := make([]string, 2_000_000)
	var start, end runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&start)
	_, err := Value(in)
	runtime.ReadMemStats(&end)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
	delta := end.TotalAlloc - start.TotalAlloc
	const capBytes = 2 << 20 // well under the ~44 MiB marshal/unmarshal path
	if delta > capBytes {
		t.Errorf("Value allocated %d bytes on a 2M-item []string; want a cheap reject under %d", delta, capBytes)
	}
}

func TestValueRejectsHugeTypedSliceInStruct(t *testing.T) {
	type wrap struct {
		Items []string `json:"items"`
	}
	_, err := Value(wrap{Items: make([]string, 2_000_000)})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
}

func TestValueRejectsHugeByteBudget(t *testing.T) {
	// A single string under the node cap can still exceed the byte cap.
	in := strings.Repeat("a", MaxValueBytes+1)
	_, err := Value(in)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
}

// fuzzForbidden is a hard-coded oracle of code points that must never
// appear in sanitizer output. It is maintained independently of keep()
// so a missing production entry still fails the fuzz.
func fuzzForbidden(r rune) bool {
	if r == '\t' || r == '\n' {
		return false
	}
	if r <= 0x1F || r == 0x7F || (r >= 0x80 && r <= 0x9F) || r == '\uFFFD' {
		return true
	}
	switch {
	case r == '\u00AD' || r == '\u034F' || r == '\u061C':
		return true
	case r == '\u115F' || r == '\u1160' || r == '\u17B4' || r == '\u17B5':
		return true
	case r >= 0x180B && r <= 0x180F:
		return true
	case r >= 0x200B && r <= 0x200F:
		return true
	case r == '\u2028' || r == '\u2029' || (r >= 0x202A && r <= 0x202E):
		return true
	case r == '\u2060' || (r >= 0x2061 && r <= 0x2064) || (r >= 0x2066 && r <= 0x2069):
		return true
	case r == '\u3164' || r == '\uFFA0' || r == '\uFEFF':
		return true
	case r >= 0xFE00 && r <= 0xFE0F:
		return true
	case r >= 0xFFF9 && r <= 0xFFFB:
		return true
	case r >= 0xFDD0 && r <= 0xFDEF:
		return true
	case r&0xFFFE == 0xFFFE:
		return true
	case r >= 0xE0000 && r <= 0xE007F:
		return true
	case r >= 0xE0100 && r <= 0xE01EF:
		return true
	}
	return false
}

func TestValueRejectsSharedPointerFanoutEarly(t *testing.T) {
	// Independent security review F-2: a 4-way fan-out 11 levels deep used to allocate
	// ~354 MiB, because boundReflect counted a shared pointer once
	// while json.Marshal expanded it at every appearance.
	type node struct {
		Kids [4]*node `json:"kids"`
	}
	cur := &node{}
	for i := 0; i < 11; i++ {
		next := &node{}
		for j := range next.Kids {
			next.Kids[j] = cur
		}
		cur = next
	}
	var start, end runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&start)
	_, err := Value(cur)
	runtime.ReadMemStats(&end)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
	delta := end.TotalAlloc - start.TotalAlloc
	const capBytes = 8 << 20 // well under the ~354 MiB post-marshal path
	if delta > capBytes {
		t.Errorf("Value allocated %d bytes on 4-way fan-out 11 levels deep; want a cheap reject under %d", delta, capBytes)
	}
}
