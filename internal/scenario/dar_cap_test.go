// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// nDARPaths returns a slice of n copies of path. It exists so the
// count-cap tests can build a list of exactly [runner.MaxDARCount]
// or one more without a loop in each test. Duplicate paths are
// legal in a document: [ReadDARs] does not deduplicate them, so
// each entry counts toward the cap.
//
// path is the workspace-relative DAR path to repeat, for example
// "b.dar".
//
// n is the number of entries. Unit: count of paths. Zero is legal
// and returns a non-nil empty slice.
func nDARPaths(path string, n int) []string {
	// out is the result, one entry per requested path.
	out := make([]string, n)
	// i is the index of the entry being filled.
	for i := range out {
		out[i] = path
	}
	return out
}

// writeSizedDAR creates a regular file of exactly size bytes at
// filepath.Join(dir, name). It writes one byte and then truncates,
// so a cap-sized file can be sparse on filesystems that support
// holes; Stat and a full read still report size bytes.
//
// t is the running test. A setup failure ends it.
//
// dir is the workspace directory that will hold the file.
//
// name is the file name, not a nested path.
//
// size is the resulting file length. Unit: bytes. Zero is allowed.
func writeSizedDAR(t *testing.T, dir, name string, size int64) {
	t.Helper()
	// path is the absolute file path to create.
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte{1}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
}

// TestDARCapConstants pins the limits of 16 DARs and
// 64 MiB aggregate, and that the per-file cap stays 32 MiB. It
// matters because the rest of the tests use the named constants; this
// test is what would fail if only the numbers were edited.
//
// t is the running test.
func TestDARCapConstants(t *testing.T) {
	if runner.MaxDARCount != 16 {
		t.Errorf("MaxDARCount = %d, want 16", runner.MaxDARCount)
	}
	if runner.MaxDARAggregateBytes != 64<<20 {
		t.Errorf("MaxDARAggregateBytes = %d, want 64 MiB", runner.MaxDARAggregateBytes)
	}
	if runner.MaxDARBytes != 32<<20 {
		t.Errorf("MaxDARBytes = %d, want 32 MiB (unchanged per-file cap)", runner.MaxDARBytes)
	}
}

// TestReadDARsRefusesTooManyDARs checks that a document listing more
// than [runner.MaxDARCount] DAR paths is refused before any file is
// opened. The workspace is omitted on purpose: the count cap must
// win over [ErrNoWorkspace], and a nil result must be returned. It
// matters because the cap is what stops an unbounded list from being
// read into memory.
//
// t is the running test.
func TestReadDARsRefusesTooManyDARs(t *testing.T) {
	// doc lists one more path than the cap, all the same relative
	// name; the files do not need to exist because the count is
	// checked first.
	doc := darDoc(nDARPaths("b.dar", runner.MaxDARCount+1)...)
	// got must be nil; err must wrap ErrTooManyDARs.
	got, err := ReadDARs(doc, "")
	if !errors.Is(err, ErrTooManyDARs) || got != nil {
		t.Fatalf("ReadDARs over count cap = (%d DARs, %v), want (nil, ErrTooManyDARs)", len(got), err)
	}
	// text is the formatted error; it must carry the count and the
	// cap, and must not contain archive bytes.
	text := err.Error()
	// wantCount is the refused list length, written as decimal text.
	wantCount := strconv.Itoa(runner.MaxDARCount + 1)
	// wantCap is the cap, written as decimal text.
	wantCap := strconv.Itoa(runner.MaxDARCount)
	if !strings.Contains(text, wantCount) || !strings.Contains(text, wantCap) {
		t.Fatalf("error %q does not carry the count %s and cap %s", text, wantCount, wantCap)
	}
}

// TestReadDARsAcceptsExactCount checks that a document listing
// exactly [runner.MaxDARCount] DAR paths is accepted and returns
// one [DAR] per path, in order. It matters so the cap is a closed
// bound, not an off-by-one refusal of a legal list.
//
// t is the running test.
func TestReadDARsAcceptsExactCount(t *testing.T) {
	// dir is a workspace holding one small archive, listed 16 times.
	dir := darWorkspace(t)
	// doc lists b.dar exactly MaxDARCount times.
	doc := darDoc(nDARPaths("b.dar", runner.MaxDARCount)...)
	// got is the successful result; err must be nil.
	got, err := ReadDARs(doc, dir)
	if err != nil || len(got) != runner.MaxDARCount {
		t.Fatalf("ReadDARs at count cap = (%d DARs, %v), want %d and nil error", len(got), err, runner.MaxDARCount)
	}
	// d is each returned archive; every entry must be b.dar's bytes.
	for _, d := range got {
		if d.Path != "b.dar" || string(d.Data) != "top-bytes" {
			t.Fatalf("entry path=%q data=%q, want b.dar / top-bytes", d.Path, d.Data)
		}
	}
}

// TestReadDARsRefusesAggregateOverCap checks that a third file whose
// size would push the running total past [runner.MaxDARAggregateBytes]
// is refused, that no partial slice is returned, and that the error
// wraps [ErrDARAggregateTooLarge]. Two files at the per-file cap
// already fill the aggregate cap, so a one-byte third file is what
// crosses it. It matters because the per-file cap alone would accept
// this set.
//
// t is the running test.
func TestReadDARsRefusesAggregateOverCap(t *testing.T) {
	// dir is a workspace holding two cap-sized archives and a
	// one-byte third file.
	dir := t.TempDir()
	writeSizedDAR(t, dir, "a.dar", runner.MaxDARBytes)
	writeSizedDAR(t, dir, "b.dar", runner.MaxDARBytes)
	writeSizedDAR(t, dir, "c.dar", 1)
	// got must be nil; err must wrap ErrDARAggregateTooLarge.
	got, err := ReadDARs(darDoc("a.dar", "b.dar", "c.dar"), dir)
	if !errors.Is(err, ErrDARAggregateTooLarge) || got != nil {
		t.Fatalf("ReadDARs over aggregate cap = (%d DARs, %v), want (nil, ErrDARAggregateTooLarge)", len(got), err)
	}
}

// TestReadDARsAcceptsExactAggregateCap checks that two files whose
// sizes sum to exactly [runner.MaxDARAggregateBytes] are accepted.
// It matters so the cap is a closed bound.
//
// t is the running test.
func TestReadDARsAcceptsExactAggregateCap(t *testing.T) {
	// dir is a workspace holding two archives of MaxDARBytes each.
	dir := t.TempDir()
	writeSizedDAR(t, dir, "a.dar", runner.MaxDARBytes)
	writeSizedDAR(t, dir, "b.dar", runner.MaxDARBytes)
	// got is the successful result; err must be nil.
	got, err := ReadDARs(darDoc("a.dar", "b.dar"), dir)
	if err != nil || len(got) != 2 {
		t.Fatalf("ReadDARs at aggregate cap = (%d DARs, %v), want 2 and nil error", len(got), err)
	}
	// total is the combined length of the returned archives. Unit: bytes.
	total := int64(len(got[0].Data)) + int64(len(got[1].Data))
	if total != runner.MaxDARAggregateBytes {
		t.Fatalf("aggregate bytes = %d, want %d", total, runner.MaxDARAggregateBytes)
	}
}

// TestValidateRefusesTooManyDARs checks that [Validate] applies the
// count cap in [checkDARs] before any path is opened, including
// before the workspace-root check, so a too-long list is refused
// even when no workspace is supplied.
//
// t is the running test.
func TestValidateRefusesTooManyDARs(t *testing.T) {
	// doc is an otherwise valid document with one more DAR path
	// than the cap.
	doc := tweak(func(d *Document) { d.DARs = nDARPaths("lib/app.dar", runner.MaxDARCount+1) })
	// err must wrap ErrTooManyDARs.
	err := Validate(doc, "")
	if !errors.Is(err, ErrTooManyDARs) {
		t.Fatalf("Validate over count cap = %v, want ErrTooManyDARs", err)
	}
}

// TestValidateAcceptsExactDARCount checks that [Validate] accepts a
// document that lists the same regular file [runner.MaxDARCount]
// times. Duplicates are not refused; they still count toward the cap.
//
// t is the running test.
func TestValidateAcceptsExactDARCount(t *testing.T) {
	// dir is a workspace holding one regular archive.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "app.dar"), []byte("dar"), 0o644); err != nil {
		t.Fatal(err)
	}
	// doc is an otherwise valid document at the count cap.
	doc := tweak(func(d *Document) { d.DARs = nDARPaths("lib/app.dar", runner.MaxDARCount) })
	// err must be nil at the closed bound.
	if err := Validate(doc, dir); err != nil {
		t.Fatalf("Validate at count cap = %v, want nil", err)
	}
}
