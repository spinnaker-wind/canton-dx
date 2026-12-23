// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"encoding/json"
	"strings"
	"testing"
)

// fakeResult is a synthetic result with two shortenable lists, used to
// exercise Fit without depending on a real tool.
type fakeResult struct {
	Files     []string `json:"files"`
	Failures  []string `json:"failures"`
	Truncated bool     `json:"truncated"`
	// origFiles and origFailures are the lists before Fit started.
	origFiles, origFailures []string
	// badName makes TruncatableLists offer a name outside the order.
	badName bool
}

func (r *fakeResult) TruncatableLists() []ListField {
	r.origFiles, r.origFailures = r.Files, r.Failures
	files := ListField{Name: "files", Len: len(r.Files), Keep: func(n int) { r.Files = r.origFiles[:n] }}
	if r.badName {
		files.Name = "notes"
	}
	// files is offered before failures on purpose: Fit must reorder.
	return []ListField{files, {Name: "failures", Len: len(r.Failures), Keep: func(n int) { r.Failures = r.origFailures[:n] }}}
}

func (r *fakeResult) SetTruncated() { r.Truncated = true }

// list returns n strings of size bytes each.
func list(n, size int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = strings.Repeat("x", size)
	}
	return out
}

// TestFitUnderCap leaves a small result unchanged.
func TestFitUnderCap(t *testing.T) {
	r := &fakeResult{Files: list(3, 10), Failures: list(3, 10)}
	b, terr := Fit(r)
	if terr != nil || r.Truncated || len(r.Files) != 3 || len(r.Failures) != 3 {
		t.Fatalf("terr=%v truncated=%v", terr, r.Truncated)
	}
	if !json.Valid(b) {
		t.Fatal("invalid JSON")
	}
}

// TestFitOrder checks the fixed order: failures are shortened before
// files, and only as much as needed (the kept prefix is maximal).
func TestFitOrder(t *testing.T) {
	r := &fakeResult{Files: list(10, 1000), Failures: list(100, 1000)}
	b, terr := Fit(r)
	if terr != nil {
		t.Fatal(terr)
	}
	if len(b) > MaxResultBytes || !r.Truncated {
		t.Fatalf("len=%d truncated=%v", len(b), r.Truncated)
	}
	if len(r.Files) != 10 {
		t.Fatalf("files shortened before failures: %d left", len(r.Files))
	}
	if len(r.Failures) == 0 || len(r.Failures) >= 100 {
		t.Fatalf("failures = %d, want a proper prefix", len(r.Failures))
	}
	// Maximal: one more failure would not fit.
	r.Failures = r.origFailures[:len(r.Failures)+1]
	if more, _ := json.Marshal(r); len(more) <= MaxResultBytes {
		t.Fatal("kept prefix is not maximal")
	}
}

// TestFitSecondList empties failures and then shortens files.
func TestFitSecondList(t *testing.T) {
	r := &fakeResult{Files: list(100, 1000), Failures: list(5, 1000)}
	b, terr := Fit(r)
	if terr != nil || len(b) > MaxResultBytes {
		t.Fatalf("terr=%v len=%d", terr, len(b))
	}
	if len(r.Failures) != 0 || len(r.Files) == 0 || len(r.Files) >= 100 {
		t.Fatalf("failures=%d files=%d", len(r.Failures), len(r.Files))
	}
}

// TestFitErrors covers the refusal paths.
func TestFitErrors(t *testing.T) {
	r := &fakeResult{Files: list(100, 1000), badName: true}
	if _, terr := Fit(r); terr == nil || terr.Code != CodeInternal {
		t.Fatalf("unknown list name: %v", terr)
	}
	if _, terr := EncodeNoTruncate(map[string]string{"x": strings.Repeat("y", MaxResultBytes)}); terr == nil || terr.Code != CodeTooLarge {
		t.Fatalf("EncodeNoTruncate over cap: %v", terr)
	}
	if b, terr := EncodeNoTruncate(map[string]string{"x": "y"}); terr != nil || string(b) != "{\"x\":\"y\"}" {
		t.Fatalf("EncodeNoTruncate: %s %v", b, terr)
	}
	if _, terr := EncodeNoTruncate(func() {}); terr == nil || terr.Code != CodeInternal {
		t.Fatalf("unencodable: %v", terr)
	}
}

// bigFixed is a result whose fixed part alone is over the cap.
type bigFixed struct {
	fakeResult
	Blob string `json:"blob"`
}

// TestFitTooLarge: still too large with every list empty.
func TestFitTooLarge(t *testing.T) {
	r := &bigFixed{Blob: strings.Repeat("z", MaxResultBytes)}
	r.Files = list(3, 10)
	if _, terr := Fit(r); terr == nil || terr.Code != CodeTooLarge {
		t.Fatalf("got %v", terr)
	}
}
