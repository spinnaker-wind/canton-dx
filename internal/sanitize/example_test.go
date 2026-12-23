// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sanitize_test

import (
	"fmt"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// ExampleString shows String stripping an ECMA-48 (the terminal
// control-sequence standard) Control Sequence Introducer (CSI)
// Select Graphic Rendition (SGR) color sequence, leaving "hello!".
func ExampleString() {
	fmt.Println(sanitize.String("hello\x1b[31m!\x1b[0m"))
	// Output:
	// hello!
}

// ExampleValue shows Value walking a JSON-like slice and stripping an
// ECMA-48 CSI color sequence from a string element, leaving numbers
// and booleans unchanged. Why: report trees call Value on mixed-type
// values (issue #16).
func ExampleValue() {
	in := []any{"hello\x1b[31m!", 1, true} // in is a small JSON-generic slice so Output is short and map-order free.
	got, err := sanitize.Value(in)         // got is the sanitized copy of in. err must be nil for this fixture.
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%v\n", got)
	// Output:
	// [hello! 1 true]
}

// ExampleMapKey shows MapKey recording a sanitized party-name key and
// then refusing a second key that collapses to the same string after
// a bidi override is stripped, so two visually distinct names cannot
// silently merge in a report map (issue #16).
func ExampleMapKey() {
	seen := map[string]struct{}{}                      // seen is the set of accepted sanitized keys; it only grows, and a collision does not insert.
	first, err := sanitize.MapKey(seen, "Alice\u202E") // first is "Alice" after stripping a right-to-left override (U+202E).
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(first)
	_, collide := sanitize.MapKey(seen, "Alice") // collide is the error from a second, already-clean "Alice" key.
	fmt.Println(collide != nil)
	// Output:
	// Alice
	// true
}
