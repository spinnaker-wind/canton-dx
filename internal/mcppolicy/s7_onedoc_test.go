// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcppolicy

import "testing"

// TestCheckNoDuplicateKeysOneDocument (independent security review S6 INFO 1): the token walk
// itself refuses a second top-level value, whatever its kind, and accepts
// one value followed only by white space, and nested objects and arrays.
func TestCheckNoDuplicateKeysOneDocument(t *testing.T) {
	for _, s := range []string{`{"version":1} {"version":1}`, `{"version":1} x`, `{"version":1} 5`, `{"version":1} "s"`, `{"version":1} [1]`, `1 2`, `"a" "b"`, `[1] [2]`, `{"version":1}\n{"version":1}`} {
		if err := checkNoDuplicateKeys([]byte(s)); err == nil {
			t.Errorf("the walk accepted a second value: %q", s)
		}
	}
	for _, s := range []string{`{"version":1}`, `{"version":1}   `, `{"a":{"b":1},"c":[1,{"d":2}]}`, ``} {
		if err := checkNoDuplicateKeys([]byte(s)); err != nil {
			t.Errorf("the walk refused one document: %q", s)
		}
	}
}
