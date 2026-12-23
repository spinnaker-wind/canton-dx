// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package errcatalog

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Sentinel errors of [Catalog.Match].
var (
	// ErrInputTooLarge is returned for input over [MaxInputBytes].
	ErrInputTooLarge = errors.New("errcatalog: input is too large")

	// ErrInputEncoding is returned for input that is not valid UTF-8 or
	// holds a NUL byte, so it is not text.
	ErrInputEncoding = errors.New("errcatalog: input is not valid UTF-8 text")
)

// MatchKind says how [Catalog.Match] recognized an entry.
type MatchKind string

const (
	// MatchCode means a whole-word token of the input equals the code.
	MatchCode MatchKind = "code"
	// MatchSignal means a literal signal phrase of the entry occurs in the
	// input and no code did.
	MatchSignal MatchKind = "signal"
)

// Match is a successful [Catalog.Match].
type Match struct {
	// Entry is a copy of the matched catalog entry.
	Entry Entry
	// Kind says whether a code or a signal phrase matched.
	Kind MatchKind
}

// NormalizeCode returns the canonical form of a code typed by a person:
// surrounding space (space, tab, CR, LF) removed and ASCII letters
// upper-cased. ok is false when the result cannot be a catalog code (too
// long, a character outside A-Z, 0-9 and _, or a bad first character).
// It never fails on hostile input: it only reports false.
func NormalizeCode(s string) (code string, ok bool) {
	s = strings.Trim(s, " \t\r\n")
	// Longer input cannot match any code; the early return also bounds the
	// loop below.
	if len(s) > 64 {
		return "", false
	}
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	code = string(b)
	if !codePattern.MatchString(code) {
		return "", false
	}
	return code, true
}

// Lookup returns a copy of the entry whose code is code, after
// [NormalizeCode] (so "contract_not_found" finds CONTRACT_NOT_FOUND). It
// reports false for an unknown, malformed or oversized code; the caller
// then shows the code with [DisplayCode].
func (c *Catalog) Lookup(code string) (Entry, bool) {
	norm, ok := NormalizeCode(code)
	if !ok {
		return Entry{}, false
	}
	i, found := c.byCode[norm]
	if !found {
		return Entry{}, false
	}
	return c.entries[i].clone(), true
}

// isWord reports whether b can be part of a word token.
func isWord(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// Match finds the catalog entry for a raw error text, such as a log line
// or the JSON of a JsCantonError, without ever echoing that text.
//
// text is the input. It must be valid UTF-8 without NUL and at most
// [MaxInputBytes] bytes; otherwise the error is [ErrInputTooLarge] or
// [ErrInputEncoding]. The text is only searched, never compiled into a
// pattern.
//
// The search has two steps and no regular expression. Step 1 splits the
// text into maximal words of letters, digits and underscore and returns
// the entry for the first word that equals a catalog code (exact case),
// as [MatchCode]. A code glued to other letters, as in "xCONTRACT_NOT_FOUND",
// is one longer word and does not match. Step 2, only if step 1 found
// nothing, returns the entry whose signal phrase occurs earliest (the
// longer phrase on a tie), as [MatchSignal]. Step 1 is linear in the
// input; step 2 is linear in the input times the number of signals.
//
// found is false when nothing matches; that is not an error.
func (c *Catalog) Match(text string) (m Match, found bool, err error) {
	if len(text) > MaxInputBytes {
		return Match{}, false, &Error{Err: ErrInputTooLarge}
	}
	if strings.IndexByte(text, 0) >= 0 || !utf8.ValidString(text) {
		return Match{}, false, &Error{Err: ErrInputEncoding}
	}
	// Step 1: whole-word code tokens.
	for i := 0; i < len(text); {
		if !isWord(text[i]) {
			i++
			continue
		}
		j := i
		for j < len(text) && isWord(text[j]) {
			j++
		}
		if idx, ok := c.byCode[text[i:j]]; ok {
			return Match{Entry: c.entries[idx].clone(), Kind: MatchCode}, true, nil
		}
		i = j
	}
	// Step 2: literal signal phrases, earliest first.
	bestIdx, bestPos, bestLen := -1, 0, 0
	for _, s := range c.signals {
		pos := strings.Index(text, s.phrase)
		if pos < 0 {
			continue
		}
		if bestIdx < 0 || pos < bestPos || (pos == bestPos && len(s.phrase) > bestLen) {
			bestIdx, bestPos, bestLen = s.index, pos, len(s.phrase)
		}
	}
	if bestIdx < 0 {
		return Match{}, false, nil
	}
	return Match{Entry: c.entries[bestIdx].clone(), Kind: MatchSignal}, true, nil
}

// DisplayCode returns an untrusted code in a form that is safe to print:
// sanitized, at most [MaxDisplayChars] characters, and quoted (M-4 item
// 3). Use it for a code the catalog does not hold; never print such a
// code any other way.
//
// s is any string, including one with ANSI or other terminal escapes,
// bidi controls, a newline or invalid UTF-8. Only its first 4*MaxDisplayChars
// bytes are examined, so the cost is bounded whatever its size.
//
// The result is a Go-syntax quoted string in plain ASCII (non-ASCII
// characters appear as \u escapes), so it can neither carry an escape
// sequence nor break the line. Text past the cap is replaced by "...".
func DisplayCode(s string) string {
	const probe = 4 * MaxDisplayChars
	if len(s) > probe {
		s = s[:probe]
	}
	// Cutting at a byte count may split a rune; sanitize drops invalid
	// UTF-8, so the stray bytes vanish.
	s = sanitize.String(s)
	// sanitize keeps tab and line feed; a code is one line.
	s = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
	if utf8.RuneCountInString(s) > MaxDisplayChars {
		runes := []rune(s)
		s = string(runes[:MaxDisplayChars-3]) + "..."
	}
	return strconv.QuoteToASCII(s)
}
