// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// InvalidIdentifier is the fixed placeholder printed instead of an
// identifier that fails the echo rule (design note section 6). The length
// or any other property of the rejected value is never reported.
const InvalidIdentifier = "invalid-identifier"

// Grammar names one identifier grammar of design note section 5 (ID, TPL,
// AID, VER) or the normalized error-code grammar used by
// cdx_explain_error (Code).
type Grammar int

// The grammars. The zero value is not a grammar, so a forgotten argument
// fails closed (every value is rejected).
const (
	// GrammarID is a step id or a symbolic party name:
	// ^[A-Za-z][A-Za-z0-9_-]{0,63}$, echoed only up to 32 characters.
	GrammarID Grammar = iota + 1
	// GrammarTPL is a template reference, the scenario package's
	// templateRefPattern, at most 128 characters.
	GrammarTPL
	// GrammarAID is an assertion id: ^[A-Za-z][A-Za-z0-9_.:[]-]{0,199}$.
	GrammarAID
	// GrammarVER is a version string: ^[A-Za-z0-9][A-Za-z0-9.+_-]{0,31}$.
	GrammarVER
	// GrammarCode is a well-formed error code after
	// errcatalog.NormalizeCode: ^[A-Z][A-Z0-9_]{2,63}$, echoed only up to
	// 32 characters (design note section 6 applies the rule to "a
	// well-formed unknown error code").
	GrammarCode
)

// grammarRule is the pattern and the echo length cap of one grammar.
type grammarRule struct {
	// pattern is the full-string pattern the value must match.
	pattern *regexp.Regexp
	// maxChars is the longest value that is echoed, in characters (all
	// grammars are ASCII-only, so characters equal bytes).
	maxChars int
}

// grammarRules maps each grammar to its rule. The 32-character echo cap
// of design note section 6 rule 2 is applied to the grammars whose input
// may be longer than that (ID and Code, up to 64; VER is 32 by its own
// pattern). TPL and AID keep the caps the note states with the grammar in
// section 5 (128 and 200); the secret-shape screen applies to the whole
// string of every grammar.
var grammarRules = map[Grammar]grammarRule{
	GrammarID:   {regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`), 32},
	GrammarTPL:  {regexp.MustCompile(`^(#[A-Za-z0-9_-]+:)?[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*$`), 128},
	GrammarAID:  {regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:\[\]-]{0,199}$`), 200},
	GrammarVER:  {regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{0,31}$`), 32},
	GrammarCode: {regexp.MustCompile(`^[A-Z][A-Z0-9_]{2,63}$`), 32},
}

// secretPrefixes are the lower-cased prefixes of common credential
// formats (design note section 6 rule 3): GitHub tokens (ghp_, gho_,
// ghu_, ghs_, ghr_, github_pat_), AWS access key ids (AKIA, ASIA), Slack
// tokens (xox...), OpenAI-style keys (sk-), JSON Web Tokens (eyJ, the
// base64 of '{"'), Google API keys (AIza) and GitLab tokens (glpat-).
// The comparison is case-insensitive.
var secretPrefixes = []string{
	"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_",
	"akia", "asia", "xox", "sk-", "eyj", "aiza", "glpat-",
}

// secretInfix is the lower-cased start of a PEM block ("-----BEGIN"),
// refused anywhere in the value.
const secretInfix = "-----begin"

// Run lengths of the screen: a run of this many consecutive ASCII letters
// and digits, or of this many consecutive hexadecimal digits, looks like
// key material and is refused. Separators such as '-', '_', '.' and ':'
// end a run, so a hyphenated step id is not caught.
const (
	maxAlnumRun = 32
	maxHexRun   = 20
)

// LooksLikeSecret reports whether s has a secret shape (design note
// section 6 rule 3): a known credential prefix, a PEM header, a run of 32
// or more ASCII letters and digits, or a run of 20 or more hexadecimal
// digits. It is the one shared screen of the package; every echo of an
// identifier goes through it via [Screen].
func LooksLikeSecret(s string) bool {
	lower := strings.ToLower(s)
	for _, p := range secretPrefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	if strings.Contains(lower, secretInfix) {
		return true
	}
	// alnum and hex count the current runs; a byte outside the class
	// resets the run to zero.
	alnum, hex := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isHexLetter := (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if isDigit || isLetter {
			alnum++
		} else {
			alnum = 0
		}
		if isDigit || isHexLetter {
			hex++
		} else {
			hex = 0
		}
		if alnum >= maxAlnumRun || hex >= maxHexRun {
			return true
		}
	}
	return false
}

// Screen applies the identifier echo rule of design note section 6 to s
// under grammar g. It returns s and true when s matches the grammar, is
// within the grammar's echo cap and passes [LooksLikeSecret]; otherwise it
// returns [InvalidIdentifier] and false. An unknown grammar rejects every
// value.
func Screen(g Grammar, s string) (string, bool) {
	rule, known := grammarRules[g]
	if !known {
		return InvalidIdentifier, false
	}
	// The length test runs first so the regular expression never sees a
	// long hostile value; utf8.RuneCountInString is used so that a
	// non-ASCII value is measured in characters (it fails the ASCII
	// grammar anyway).
	// A UTF-8 character is at most four bytes, so a value longer than four
	// times the cap in bytes is over the cap in characters; refusing it by
	// byte length first means a huge value is never scanned (input caps,
	// inputcaps.go).
	if s == "" || len(s) > 4*rule.maxChars || utf8.RuneCountInString(s) > rule.maxChars {
		return InvalidIdentifier, false
	}
	if !rule.pattern.MatchString(s) {
		return InvalidIdentifier, false
	}
	if LooksLikeSecret(s) {
		return InvalidIdentifier, false
	}
	// Every suffix that starts after a character that is not a letter or a
	// digit is screened as well (M4-S5a, independent security review LOW-B of the review of
	// PR 353), for every grammar.
	if suffixLooksLikeSecret(s) {
		return InvalidIdentifier, false
	}
	return s, true
}

// hasSecretPrefix reports whether lower, which must already be lower-cased,
// starts with one of [secretPrefixes].
func hasSecretPrefix(lower string) bool {
	for _, p := range secretPrefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}

// isAlnumByte reports whether c is an ASCII letter or digit.
func isAlnumByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// glued lists credential shapes that are recognised at ANY position of a
// value, even with no separator in front ("s1AKIA...", "stepghp_..."). Only
// shapes that are specific enough not to appear inside an ordinary word are
// listed: the GitHub and GitLab prefixes that end in '_' or '-', and the
// Slack prefix with its dash. The short, generic prefixes ("akia", "asia",
// "xox", "sk-", "eyj", "aiza") are NOT searched in the middle of a word,
// because "Malaysia" contains "asia" and "task-" contains "sk-"; they are
// screened at the start of the value and at the start of every suffix
// (below).
var glued = []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat-", "xoxb-", "xoxp-", "xoxa-", "xoxs-", "xoxr-", "xoxe-"}

// suffixLooksLikeSecret applies the prefix rules of [LooksLikeSecret] to
// every suffix of s that starts after a byte that is not a letter or a
// digit, and the [glued] shapes to every position (M4-S5a, independent security review LOW-B
// of the review of PR 353, continuing the segment screen of M4-S4 LOW-1).
//
// Why suffixes: the prefix rules look only at the start of the string they
// are given, so a token behind any separator would pass on the whole value:
// "s1.fails:AKIAIOSFODNN7EXAMPLE", "[M:ghp_abcdefghijklmnop]", a token
// joined with '-' or '_' ("x-glpat-abc", "step_AKIA..."). The first version
// (S4) split at a fixed list of structural characters and then at '-',
// which cut "glpat-" and "sk-" in two and could not see '_' at all.
// Looking at every suffix after any non-alphanumeric byte covers all
// separators, including '_' and '-', and keeps a hyphen-terminated prefix
// whole, because the suffix is the rest of the string, not a piece of it.
//
// The rule applies to every grammar, including step ids and party names
// (GrammarID), which S4 did not segment. The price is more fail-closed
// withholding: a value such as "create-asia-trade" (suffix "asia-trade")
// or "x_asia" is withheld and counted, never echoed. That was accepted by
// the review. The cost is O(n squared) in the length of the value, at most
// 200 bytes (the longest grammar), so about 40,000 byte comparisons.
func suffixLooksLikeSecret(s string) bool {
	lower := strings.ToLower(s)
	for i := 1; i < len(lower); i++ {
		if !isAlnumByte(s[i-1]) && hasSecretPrefix(lower[i:]) {
			return true
		}
	}
	for _, g := range glued {
		if strings.Contains(lower, g) {
			return true
		}
	}
	return false
}

// Echo applies [Screen] and counts the rejected values of one result, so
// a projection can report "n identifiers were withheld" without saying
// anything about them. The zero value is ready to use. An Echo is not
// safe for concurrent use; the server runs one call at a time.
type Echo struct {
	// Rejected is the number of values replaced by [InvalidIdentifier].
	Rejected int
}

// Identifier returns s if it passes the echo rule for grammar g, and
// [InvalidIdentifier] otherwise, incrementing e.Rejected.
func (e *Echo) Identifier(g Grammar, s string) string {
	out, ok := Screen(g, s)
	if !ok {
		e.Rejected++
	}
	return out
}
