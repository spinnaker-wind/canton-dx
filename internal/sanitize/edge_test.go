// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sanitize

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestStringControlAndInvalidUTF8Edges is a table-driven check that
// String strips C0 controls (except tab and newline), C1 controls,
// DEL, CSI and OSC ANSI sequences, and drops invalid UTF-8 bytes
// without inserting U+FFFD. Why: a CI log must not change terminal
// state, and invalid bytes must not become a replacement glyph (issue #16).
//
// t is the running test. It records failures and has no side effects.
func TestStringControlAndInvalidUTF8Edges(t *testing.T) {
	// allC0 is every C0 control except tab and newline (U+0000–U+001F minus 0x09 and 0x0A).
	allC0 := string([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 0xb, 0xc, 0xd, 0xe, 0xf, 0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f})

	// cases are the edge inputs issue #16 names. C1 string introducers and CSI
	// are sequences (unterminated intros eat following text; a CSI whose final
	// byte is "B" consumes "B"). Other C1 controls are dropped. Concatenating
	// the whole C1 block would let U+0090 swallow the rest, so those are separate.
	cases := []struct {
		name, in, want string
	}{
		{name: "all C0 except tab and newline are stripped", in: "A" + allC0 + "B", want: "AB"},
		{name: "tab and newline are kept among C0", in: "A\t\nB", want: "A\t\nB"},
		{name: "DEL is stripped", in: "A\x7fB", want: "AB"},
		{name: "standalone C1 NEL is stripped", in: "A\u0085B", want: "AB"},
		{name: "unterminated C1 OSC swallows the rest (fail closed)", in: "A\u009dB", want: "A"},
		{name: "C1 CSI with final byte B consumes B", in: "A\u009bB", want: "A"},
		{name: "CSI SGR color sequence is removed", in: "hello\x1b[31m!\x1b[0m", want: "hello!"},
		{name: "C1 CSI SGR sequence is removed", in: "hello\u009b31m!\u009b0m", want: "hello!"},
		{name: "OSC 8 hyperlink terminated by ST is removed", in: "a\x1b]8;;http://evil\x1b\\b", want: "ab"},
		{name: "OSC title terminated by BEL is removed", in: "a\x1b]0;title\x07b", want: "ab"},
		{name: "unterminated OSC drops the rest of the string", in: "pre\x1b]8;;http://evil", want: "pre"},
		{name: "invalid UTF-8 bytes are dropped not replaced", in: "ok" + string([]byte{0xff, 0xfe}) + "go", want: "okgo"},
		{name: "lone UTF-8 continuation byte is dropped", in: "A" + string([]byte{0x80}) + "B", want: "AB"},
		{name: "truncated three-byte UTF-8 sequence is dropped", in: "A" + string([]byte{0xe2, 0x82}) + "B", want: "AB"},
		{name: "overlong UTF-8 encoding of NUL is dropped", in: "A" + string([]byte{0xc0, 0x80}) + "B", want: "AB"},
	}
	for _, tc := range cases { // tc is one edge case; the index is unused
		t.Run(tc.name, func(t *testing.T) {
			// t is this subtest, so one case's failure does not skip the rest.
			got := String(tc.in) // got is the sanitized form of tc.in
			if got != tc.want {
				t.Errorf("String() = %q, want %q", got, tc.want)
			}
			if strings.ContainsRune(got, '\uFFFD') {
				t.Errorf("inserted U+FFFD replacement: %q", got)
			}
			if !utf8.ValidString(got) {
				t.Errorf("result is not valid UTF-8: %q", got)
			}
		})
	}
}

// TestValueSharedPointerAndDepthCapErrors checks Value error paths for
// a cycle and for shared pointers against MaxValueNodes (the walk
// budget that also bounds depth). A one-node cycle is skipped in the
// pre-marshal bound and then rejected by encoding/json as ErrValue.
// A small shared leaf is accepted. A shared container that stays
// under the cap at one appearance returns ErrTooLarge when the same
// pointer is walked again, because boundValue counts a shared pointer
// at every appearance; checkContainer then rejects on length after
// that second walk (issue #16).
//
// t is the running test. It records failures and has no file I/O.
func TestValueSharedPointerAndDepthCapErrors(t *testing.T) {
	// node is a JSON-exported pointer tree used to build a cycle and a shared leaf.
	type node struct {
		Kid *node `json:"kid"`
	}
	cycle := &node{} // cycle is a one-node loop; Value must wrap the marshal failure as ErrValue
	cycle.Kid = cycle
	leaf := &node{}                            // leaf is a shared target counted once per incoming pointer
	under := []*node{{Kid: leaf}, {Kid: leaf}} // under is two parents of leaf, well under MaxValueNodes

	// branch is a JSON-exported container used only for the node-cap case.
	type branch struct {
		Kids []*branch `json:"kids"`
	}
	// half is MaxValueNodes/2 nil children, so one appearance of shared
	// stays under the cap (root slice + shared struct + Kids container
	// + half the budget) and two appearances do not. If a shared
	// pointer were counted only once, twice would still succeed.
	const half = MaxValueNodes / 2
	// shared is the pointer that twice will walk twice.
	shared := &branch{Kids: make([]*branch, half)}
	// twice is two pointers to shared. After the first appearance has
	// already consumed about half the budget, the second checkContainer
	// on Kids (length half) exceeds MaxValueNodes. A slice of length
	// MaxValueNodes+1 would trip checkContainer by length alone, without
	// proving per-appearance counting, so that fixture is not used here.
	twice := []*branch{shared, shared}

	cases := []struct {
		name string
		in   any
		want error
	}{
		{name: "cycle on the current path is rejected as ErrValue", in: cycle, want: ErrValue},
		{name: "shared pointer under the node cap is accepted", in: under, want: nil},
		{name: "shared pointer counted twice trips the node cap", in: twice, want: ErrTooLarge},
	}
	for _, tc := range cases { // tc is one error-path case; the index is unused
		t.Run(tc.name, func(t *testing.T) {
			// t is this subtest, so one case's failure does not skip the rest.
			got, err := Value(tc.in) // got is ignored when an error is expected
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Value() error = %v, want nil", err)
				}
				out, ok := got.([]any) // out is the successful round-trip of under
				if !ok || len(out) != 2 {
					t.Fatalf("got %T %v, want a 2-element slice", got, got)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("Value() error = %v, want %v", err, tc.want)
			}
		})
	}
}
