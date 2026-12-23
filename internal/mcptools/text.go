// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"strings"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// DefaultTextRunes is the per-field rune cap applied by callers that have
// no tighter cap of their own (design note section 3.1: "every string
// taken from a file passes sanitize.String and a per-field rune cap").
const DefaultTextRunes = 200

// ellipsis marks a value cut at its cap. It counts toward the cap.
const ellipsis = "..."

// maxProbeBytesPerRune bounds the work done on a hostile value: at most
// this many bytes per allowed rune are examined (a UTF-8 rune is at most
// 4 bytes; sanitize may drop some, so a little slack is kept).
const maxProbeBytesPerRune = 8

// Text returns s made safe to place in a result field: only the first
// maxRunes*8 bytes are examined (bounded cost), sanitize.String removes
// terminal sequences, controls, bidi and invisible characters, tab, line
// feed and carriage return become a space (a field is one line), and the
// result is cut to at most maxRunes runes, ending in "..." when cut.
//
// maxRunes below 4 is raised to 4 so the ellipsis always fits. Text
// never fails; an empty input gives an empty output.
func Text(s string, maxRunes int) string {
	if maxRunes < len(ellipsis)+1 {
		maxRunes = len(ellipsis) + 1
	}
	if probe := maxRunes * maxProbeBytesPerRune; len(s) > probe {
		// Cutting at a byte offset may split a rune; sanitize.String drops
		// the invalid UTF-8 that results, so the stray bytes vanish.
		s = s[:probe]
	}
	s = sanitize.String(s)
	s = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
	if utf8.RuneCountInString(s) > maxRunes {
		runes := []rune(s)
		s = string(runes[:maxRunes-len(ellipsis)]) + ellipsis
	}
	return s
}
