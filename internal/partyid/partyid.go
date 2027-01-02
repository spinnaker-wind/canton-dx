// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package partyid holds the single validator for Daml-LF party identifiers
// used by the prepared-transaction decoder, the derivation engine and the
// observer. Keeping the rule in one place means every party field is judged
// by the same grammar.
package partyid

// Grammar source, pinned so that a Canton upgrade prompts a re-check of
// this file against the new source:
//
//	Canton v3.7.4
//	commit 53625856fac791672754f4bbe308f799172d695c
//	community/daml-lf/data/src/main/scala/com/digitalasset/daml/lf/data/IdString.scala
//	lines 292-298
//
// Those lines define a Daml-LF Party as a non-empty US-ASCII string of at
// most 255 characters built from letters, digits, colon, minus, underscore
// and the ordinary space:
//
//	override val Party: ConcatenableStringModule[Party, HexString] =
//	  new ConcatenableMatchingStringModule("Daml-LF Party", ":-_ ", 255)
//
// The matching module (assertFromString in the same file) rejects the empty
// string, any string longer than maxLength, any character above 0x7f, and
// any ASCII character outside letters, digits and the extra characters.
// Because every allowed character is one ASCII byte, the character count
// equals the byte count, so len(s) in Go is the right length measure.
//
// One extra rule is kept on top of the grammar: a string made only of
// spaces matches the character set and is non-empty, so it is
// grammar-valid, but it names no party and is rejected as whitespace only.

// MaxLen is the longest party identifier accepted, in characters (bytes,
// for the ASCII grammar). Canton 3.7.4 allows 255.
const MaxLen = 255

// Problem returns "" when s is an acceptable party identifier. Otherwise it
// returns a short reason: "empty", "longer than 255 characters",
// "character outside the Daml-LF party grammar", or "whitespace only".
// The reason never contains s itself, so an untrusted value is not echoed.
func Problem(s string) string {
	// The empty string is rejected by the grammar itself.
	if s == "" {
		return "empty"
	}
	// Length is checked in bytes; see the grammar note above.
	if len(s) > MaxLen {
		return "longer than 255 characters"
	}
	// blank stays true while every byte seen so far is an ordinary space.
	blank := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		// Allowed: ASCII letters, digits, colon, minus, underscore, space.
		// Any byte above 0x7f (part of a non-ASCII rune such as NBSP or a
		// zero-width space) fails here, as does any other ASCII byte.
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == ':' || c == '-' || c == '_' || c == ' '
		if !ok {
			return "character outside the Daml-LF party grammar"
		}
		if c != ' ' {
			blank = false
		}
	}
	// Spaces-only names are grammar-valid but meaningless.
	if blank {
		return "whitespace only"
	}
	return ""
}

// Valid reports whether s is an acceptable party identifier.
func Valid(s string) bool { return Problem(s) == "" }

// Blank reports whether s is empty or whitespace only. Callers use it to
// keep the older "empty" wording for those two cases.
func Blank(s string) bool {
	p := Problem(s)
	return p == "empty" || p == "whitespace only"
}
