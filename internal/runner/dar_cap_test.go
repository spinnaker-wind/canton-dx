// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// countUploader is a DARUploader test double that records how many
// uploads ran and how many bytes were offered, but does not keep the
// payload, so the aggregate-cap tests can use MaxDARBytes-sized
// entries without doubling memory.
type countUploader struct {
	// n is the number of UploadDAR calls.
	n int
	// bytes is the combined length of every payload. Unit: bytes.
	bytes int64
}

// UploadDAR records the payload length and increments the call count.
//
// The context is unused; the test only cares that the method was
// reached, or that it was not.
//
// dar is the archive bytes the runner offered for upload.
//
// The error result is always nil.
func (c *countUploader) UploadDAR(_ context.Context, dar []byte) error {
	c.n++
	c.bytes += int64(len(dar))
	return nil
}

// nDARPaths returns a slice of n copies of path, so the count-cap
// tests can build a list of exactly MaxDARCount or one more.
//
// path is the workspace-relative DAR path to repeat.
//
// n is the number of entries. Unit: count of paths.
func nDARPaths(path string, n int) []string {
	// out is the result, one entry per requested path.
	out := make([]string, n)
	// i is the index of the entry being filled.
	for i := range out {
		out[i] = path
	}
	return out
}

// nDARData returns n small distinct payloads so a count-cap test
// can fill Scenario.DARData without using a large aggregate.
//
// n is the number of entries. Unit: count of archives.
func nDARData(n int) [][]byte {
	// out is the result, one small payload per entry.
	out := make([][]byte, n)
	// i is the index of the entry being filled.
	for i := range out {
		// b is a one-byte payload that differs by index so the
		// entries are not accidentally aliased.
		b := []byte{byte(i)}
		out[i] = b
	}
	return out
}

// writeSizedDAR creates a regular file of exactly size bytes at
// filepath.Join(dir, name), the same way the scenario tests do.
//
// t is the running test. A setup failure ends it.
//
// dir is the workspace directory that will hold the file.
//
// name is the file name, not a nested path.
//
// size is the resulting file length. Unit: bytes.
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

// TestRunWithRefusesTooManyDARs checks that a scenario listing more
// than MaxDARCount paths is refused in checkDeps, before any upload
// or ledger call, even when an uploader is present. It matters
// because the runner must not import scenario and any caller can
// set Scenario.DARs directly.
//
// t is the running test.
func TestRunWithRefusesTooManyDARs(t *testing.T) {
	// led is the ledger Fake; up records uploads. Neither must be used.
	led := &Fake{}
	up := &countUploader{}
	// sc is a valid three-step scenario with one more path than the cap.
	sc := threeSteps(false)
	sc.DARs = nDARPaths("a.dar", MaxDARCount+1)
	if _, err := RunWith(context.Background(), led, sc, Deps{Uploader: up}); !errors.Is(err, ErrTooManyDARs) {
		t.Fatalf("RunWith over DAR count = %v, want ErrTooManyDARs", err)
	}
	if led.Allocates != 0 || up.n != 0 {
		t.Errorf("partial work: allocates=%d uploads=%d, want none", led.Allocates, up.n)
	}
}

// TestRunWithAcceptsExactDARCount checks that a scenario listing
// exactly MaxDARCount paths of one small file is accepted and that
// every entry is uploaded. It matters so the cap is a closed bound.
//
// t is the running test.
func TestRunWithAcceptsExactDARCount(t *testing.T) {
	// led is the ledger Fake; up records uploads.
	led := &Fake{}
	up := &countUploader{}
	// ws holds one small archive, listed MaxDARCount times.
	ws := darWorkspace(t, "a.dar")
	// sc is a valid three-step scenario at the count cap.
	sc := threeSteps(false)
	sc.DARs = nDARPaths("a.dar", MaxDARCount)
	if _, err := RunWith(context.Background(), led, sc, Deps{AdminUserID: "admin", Workspace: ws, Uploader: up}); err != nil {
		t.Fatalf("RunWith at DAR count cap: %v", err)
	}
	if up.n != MaxDARCount {
		t.Errorf("uploads=%d, want %d", up.n, MaxDARCount)
	}
}

// TestRunWithRefusesTooManyDARData checks that a scenario carrying
// more than MaxDARCount already-read archives is refused in
// checkDeps before any upload or ledger call.
//
// t is the running test.
func TestRunWithRefusesTooManyDARData(t *testing.T) {
	// led is the ledger Fake; up records uploads. Neither must be used.
	led := &Fake{}
	up := &countUploader{}
	// sc carries one more in-memory archive than the cap.
	sc := threeSteps(false)
	sc.DARData = nDARData(MaxDARCount + 1)
	if _, err := RunWith(context.Background(), led, sc, Deps{Uploader: up}); !errors.Is(err, ErrTooManyDARs) {
		t.Fatalf("RunWith over DARData count = %v, want ErrTooManyDARs", err)
	}
	if led.Allocates != 0 || up.n != 0 {
		t.Errorf("partial work: allocates=%d uploads=%d, want none", led.Allocates, up.n)
	}
}

// TestRunWithAcceptsExactDARDataCount checks that MaxDARCount small
// DARData entries are uploaded. It matters so the cap is a closed
// bound on the in-memory path as well as the path-based path.
//
// t is the running test.
func TestRunWithAcceptsExactDARDataCount(t *testing.T) {
	// led is the ledger Fake; up records uploads.
	led := &Fake{}
	up := &countUploader{}
	// sc carries exactly MaxDARCount small payloads.
	sc := threeSteps(false)
	sc.DARData = nDARData(MaxDARCount)
	if _, err := RunWith(context.Background(), led, sc, Deps{AdminUserID: "admin", Uploader: up}); err != nil {
		t.Fatalf("RunWith at DARData count cap: %v", err)
	}
	if up.n != MaxDARCount {
		t.Errorf("uploads=%d, want %d", up.n, MaxDARCount)
	}
}

// TestRunWithRefusesDARDataAggregateOverCap checks that already-read
// archives whose combined length exceeds MaxDARAggregateBytes are
// refused in checkDeps, with no upload and no ledger call. Two
// per-file-cap payloads already fill the aggregate cap; a one-byte
// third payload is what crosses it.
//
// t is the running test.
func TestRunWithRefusesDARDataAggregateOverCap(t *testing.T) {
	// led is the ledger Fake; up records uploads. Neither must be used.
	led := &Fake{}
	up := &countUploader{}
	// sc carries two MaxDARBytes payloads and a one-byte third.
	sc := threeSteps(false)
	sc.DARData = [][]byte{make([]byte, MaxDARBytes), make([]byte, MaxDARBytes), {1}}
	if _, err := RunWith(context.Background(), led, sc, Deps{Uploader: up}); !errors.Is(err, ErrDARAggregateTooLarge) {
		t.Fatalf("RunWith over DARData aggregate = %v, want ErrDARAggregateTooLarge", err)
	}
	if led.Allocates != 0 || up.n != 0 {
		t.Errorf("partial work: allocates=%d uploads=%d, want none", led.Allocates, up.n)
	}
}

// TestRunWithAcceptsExactDARDataAggregate checks that two already-read
// archives whose sizes sum to exactly MaxDARAggregateBytes are
// uploaded. It matters so the cap is a closed bound.
//
// t is the running test.
func TestRunWithAcceptsExactDARDataAggregate(t *testing.T) {
	// led is the ledger Fake; up records uploads but not payloads.
	led := &Fake{}
	up := &countUploader{}
	// sc carries two MaxDARBytes payloads, which sum to the cap.
	sc := threeSteps(false)
	sc.DARData = [][]byte{make([]byte, MaxDARBytes), make([]byte, MaxDARBytes)}
	if _, err := RunWith(context.Background(), led, sc, Deps{AdminUserID: "admin", Uploader: up}); err != nil {
		t.Fatalf("RunWith at DARData aggregate cap: %v", err)
	}
	if up.n != 2 || up.bytes != MaxDARAggregateBytes {
		t.Errorf("uploads=%d bytes=%d, want 2 and %d", up.n, up.bytes, MaxDARAggregateBytes)
	}
}

// TestRunWithRefusesDARsAggregateOverCap checks that path-based DARs
// whose combined size exceeds MaxDARAggregateBytes are refused
// before any upload, so an over-cap set cannot leave a partial
// package on the ledger. Two per-file-cap files fill the aggregate
// cap; a one-byte third file is what crosses it.
//
// t is the running test.
func TestRunWithRefusesDARsAggregateOverCap(t *testing.T) {
	// dir is a workspace holding two cap-sized archives and a
	// one-byte third file.
	dir := t.TempDir()
	writeSizedDAR(t, dir, "a.dar", MaxDARBytes)
	writeSizedDAR(t, dir, "b.dar", MaxDARBytes)
	writeSizedDAR(t, dir, "c.dar", 1)
	// led is the ledger Fake; up records uploads. Neither must be used.
	led := &Fake{}
	up := &countUploader{}
	// sc lists the three files in that order.
	sc := threeSteps(false)
	sc.DARs = []string{"a.dar", "b.dar", "c.dar"}
	if _, err := RunWith(context.Background(), led, sc, Deps{AdminUserID: "admin", Workspace: dir, Uploader: up}); !errors.Is(err, ErrDARAggregateTooLarge) {
		t.Fatalf("RunWith over DARs aggregate = %v, want ErrDARAggregateTooLarge", err)
	}
	if led.Allocates != 0 || up.n != 0 {
		t.Errorf("partial work: allocates=%d uploads=%d, want none", led.Allocates, up.n)
	}
}

// TestRunWithAcceptsExactDARsAggregate checks that two path-based
// DARs whose sizes sum to exactly MaxDARAggregateBytes are uploaded.
// It matters so the cap is a closed bound on the path-based path.
//
// t is the running test.
func TestRunWithAcceptsExactDARsAggregate(t *testing.T) {
	// dir is a workspace holding two archives of MaxDARBytes each.
	dir := t.TempDir()
	writeSizedDAR(t, dir, "a.dar", MaxDARBytes)
	writeSizedDAR(t, dir, "b.dar", MaxDARBytes)
	// led is the ledger Fake; up records uploads but not payloads.
	led := &Fake{}
	up := &countUploader{}
	// sc lists both files.
	sc := threeSteps(false)
	sc.DARs = []string{"a.dar", "b.dar"}
	if _, err := RunWith(context.Background(), led, sc, Deps{AdminUserID: "admin", Workspace: dir, Uploader: up}); err != nil {
		t.Fatalf("RunWith at DARs aggregate cap: %v", err)
	}
	if up.n != 2 || up.bytes != MaxDARAggregateBytes {
		t.Errorf("uploads=%d bytes=%d, want 2 and %d", up.n, up.bytes, MaxDARAggregateBytes)
	}
}
