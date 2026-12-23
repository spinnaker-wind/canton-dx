// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sanitize

import (
	"strings"
	"unicode/utf8"
)

// String removes ECMA-48 CSI and string sequences (OSC/DCS/SOS/PM/APC,
// terminated by BEL or ST), then drops remaining C0 controls except
// '\t' and '\n', all C1 controls (U+0080–U+009F, including U+009B CSI),
// DEL, U+FFFD, bidi overrides/isolates (U+202A–U+202E, U+2066–U+2069,
// U+200E, U+200F, U+061C), zero-width characters (U+200B–U+200D, U+2060,
// U+FEFF), invisible math operators (U+2061–U+2064), soft hyphen
// (U+00AD), Mongolian vowel separator and free variation selectors
// (U+180B–U+180F), Khmer inherent vowels (U+17B4/U+17B5), combining
// grapheme joiner (U+034F), Hangul fillers (U+115F, U+1160, U+3164, U+FFA0),
// variation selectors (U+FE00–U+FE0F, U+E0100–U+E01EF), interlinear
// annotation characters (U+FFF9–U+FFFB), line/paragraph separators
// (U+2028/U+2029), tag characters (U+E0000–U+E007F), and noncharacters
// (U+FDD0–U+FDEF and U+xFFFE/U+xFFFF on every plane). Invalid UTF-8 is
// dropped. The result contains no ESC, no U+009B and no U+FFFD.
func String(s string) string {
	if s == "" {
		return s
	}
	return filter(stripSequences(s))
}

func stripSequences(s string) string {
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == 0x1b && i+1 < len(runes) {
			if end, ok := consumeAfterESC(runes, i+1); ok {
				i = end
				continue
			}
		}
		if r == 0x9b { // C1 CSI
			if end, ok := consumeCSIParams(runes, i+1); ok {
				i = end
				continue
			}
		}
		if isStringIntro(r) {
			if end, ok := consumeStringSeq(runes, i+1); ok {
				i = end
				continue
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

func consumeAfterESC(runes []rune, i int) (int, bool) {
	switch runes[i] {
	case '[': // CSI
		return consumeCSIParams(runes, i+1)
	case ']', 'P', 'X', '^', '_': // OSC, DCS, SOS, PM, APC
		return consumeStringSeq(runes, i+1)
	case '\\': // lone ST; drop it
		return i, true
	default:
		return 0, false
	}
}

func consumeCSIParams(runes []rune, i int) (int, bool) {
	j := i
	for j < len(runes) && runes[j] >= 0x30 && runes[j] <= 0x3F {
		j++
	}
	for j < len(runes) && runes[j] >= 0x20 && runes[j] <= 0x2F {
		j++
	}
	if j < len(runes) && runes[j] >= 0x40 && runes[j] <= 0x7E {
		return j, true
	}
	return 0, false
}

func isStringIntro(r rune) bool {
	// C1 DCS, SOS, OSC, PM, APC
	return r == 0x90 || r == 0x98 || r == 0x9D || r == 0x9E || r == 0x9F
}

// consumeStringSeq drops through the terminator, or through the end of
// the input if the sequence is unterminated (fail closed).
func consumeStringSeq(runes []rune, i int) (int, bool) {
	for j := i; j < len(runes); j++ {
		if runes[j] == 0x07 || runes[j] == 0x9C {
			return j, true
		}
		if runes[j] == 0x1B && j+1 < len(runes) && runes[j+1] == '\\' {
			return j + 1, true
		}
	}
	return len(runes) - 1, true
}

func filter(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size
		if keep(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func keep(r rune) bool {
	if r == '\t' || r == '\n' {
		return true
	}
	if r <= 0x1F || r == 0x7F || (r >= 0x80 && r <= 0x9F) || r == '\uFFFD' {
		return false
	}
	if r == '\u00AD' || r == '\u034F' || (r >= 0x180B && r <= 0x180F) {
		return false
	}
	if r == '\u17B4' || r == '\u17B5' {
		return false
	}
	if r == '\u115F' || r == '\u1160' || r == '\u3164' || r == '\uFFA0' {
		return false
	}
	if r == '\u200B' || r == '\u200C' || r == '\u200D' || r == '\u2060' || r == '\uFEFF' {
		return false
	}
	if r >= 0x2061 && r <= 0x2064 {
		return false
	}
	if r == '\u2028' || r == '\u2029' {
		return false
	}
	if r >= 0xFE00 && r <= 0xFE0F {
		return false
	}
	if r >= 0xE0100 && r <= 0xE01EF {
		return false
	}
	if r >= 0xFFF9 && r <= 0xFFFB {
		return false
	}
	if r >= 0xE0000 && r <= 0xE007F {
		return false
	}
	if r >= 0xFDD0 && r <= 0xFDEF {
		return false
	}
	if r&0xFFFE == 0xFFFE { // U+nFFFE and U+nFFFF on every plane
		return false
	}
	switch r {
	case '\u061C', '\u200E', '\u200F',
		'\u202A', '\u202B', '\u202C', '\u202D', '\u202E',
		'\u2066', '\u2067', '\u2068', '\u2069':
		return false
	}
	return true
}
