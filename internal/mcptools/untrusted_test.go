// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"errors"
	"testing"
)

type okItem struct {
	Party string `json:"party" src:"file"`
	Rule  string `json:"rule" src:"fixed"`
}

type okResult struct {
	Name      string   `json:"name" src:"caller"`
	Note      string   `json:"note,omitempty" src:"file"`
	Items     []okItem `json:"items" src:"fixed"`
	Untrusted []string `json:"untrusted" src:"fixed"`
	hidden    int
}

type untagged struct {
	Name string `json:"name"`
}

type noJSON struct {
	Name string `src:"fixed"`
}

// TestCheckSources covers the rule and its failing twins.
func TestCheckSources(t *testing.T) {
	r := okResult{Name: "x", Items: []okItem{{"Alice", "R"}, {"Bob", "R"}}, hidden: 1}
	// Each list element is covered individually.
	if err := CheckSources(&r, []string{"/items/0/party", "/items/1/party"}); err != nil {
		t.Fatal(err)
	}
	// An ancestor pointer covers the whole list.
	if err := CheckSources(r, []string{"/items"}); err != nil {
		t.Fatal(err)
	}
	// Twin: one element not covered.
	if err := CheckSources(r, []string{"/items/0/party"}); !errors.Is(err, ErrSources) {
		t.Fatalf("uncovered element accepted: %v", err)
	}
	// Twin: a present omitempty file field must be covered.
	r.Note = "n"
	if err := CheckSources(r, []string{"/items"}); !errors.Is(err, ErrSources) {
		t.Fatalf("uncovered note accepted: %v", err)
	}
	// A pointer prefix that is not a path ancestor does not cover.
	if err := CheckSources(r, []string{"/items", "/no"}); !errors.Is(err, ErrSources) {
		t.Fatalf("/no covered /note: %v", err)
	}
	// Twins: a field without src, a field without a json name, a non-struct.
	if err := CheckSources(untagged{}, nil); !errors.Is(err, ErrSources) {
		t.Fatalf("untagged accepted: %v", err)
	}
	if err := CheckSources(noJSON{}, nil); !errors.Is(err, ErrSources) {
		t.Fatalf("no json accepted: %v", err)
	}
	if err := CheckSources(3, nil); !errors.Is(err, ErrSources) {
		t.Fatalf("int accepted: %v", err)
	}
	var nilp *okResult
	if err := CheckSources(nilp, nil); !errors.Is(err, ErrSources) {
		t.Fatalf("nil accepted: %v", err)
	}
}

// TestEscapePointer pins RFC 6901 escaping.
func TestEscapePointer(t *testing.T) {
	if got := escapePointer("a/b~c"); got != "a~1b~0c" {
		t.Fatalf("got %q", got)
	}
}
