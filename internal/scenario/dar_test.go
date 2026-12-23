// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// darWorkspace builds a temporary workspace for the ReadDARs tests
// and returns its path. It holds lib/app.dar ("original-bytes"),
// lib/other.dar ("swapped-bytes", a second regular file that a
// test can rename or link over app.dar), and b.dar ("top-bytes").
//
// t is the running test. A setup failure ends it.
//
// The result is the absolute workspace directory, removed by the
// testing package when the test ends.
func darWorkspace(t *testing.T) string {
	t.Helper()
	// dir is the workspace root. Format: an absolute temp path.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	// files maps each workspace-relative path to its content.
	files := map[string]string{"lib/app.dar": "original-bytes", "lib/other.dar": "swapped-bytes", "b.dar": "top-bytes"}
	// name is the relative path; body is what it holds.
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// withDARHook installs fn as afterDARWalk for one test and restores
// the previous value when the test ends. The hook is an
// unsynchronized package variable, so a test that uses this helper
// must not call t.Parallel.
//
// t is the running test; its cleanup restores the hook.
//
// fn runs between the walk and the open of every DAR path. It
// receives the workspace-relative path that was just walked.
func withDARHook(t *testing.T, fn func(rel string)) {
	t.Helper()
	// prev is the hook value to put back, nil in production.
	prev := afterDARWalk
	afterDARWalk = fn
	t.Cleanup(func() { afterDARWalk = prev })
}

// withDAROpenHook installs fn as afterDAROpen for one test and
// restores the previous value when the test ends. Like
// withDARHook, it must not be used with t.Parallel.
//
// t is the running test; its cleanup restores the hook.
//
// fn runs after the leaf is opened and before the handle is
// Stat-ed and read. It receives the workspace-relative path.
func withDAROpenHook(t *testing.T, fn func(rel string)) {
	t.Helper()
	// prev is the hook value to put back, nil in production.
	prev := afterDAROpen
	afterDAROpen = fn
	t.Cleanup(func() { afterDAROpen = prev })
}

// darDoc returns a document whose only interesting field is DARs.
// ReadDARs reads nothing else from a document.
//
// dars are the workspace-relative DAR paths to list, in order.
//
// The result is a fresh [Document] value.
func darDoc(dars ...string) Document {
	return Document{DARs: dars}
}

// TestReadDARsReturnsBytesInOrder checks the success path: every
// listed DAR comes back with its path and exact bytes, in document
// order. It matters because the runner uploads in that order and a
// caller must be able to trust that the bytes are the ones the
// walk approved.
func TestReadDARsReturnsBytesInOrder(t *testing.T) {
	// dir is the workspace root.
	dir := darWorkspace(t)
	// got is the result; err is why the read failed, if it did.
	got, err := ReadDARs(darDoc("lib/app.dar", "b.dar"), dir)
	if err != nil {
		t.Fatalf("ReadDARs: %v", err)
	}
	// want is the expected result: the two files in document order.
	want := []DAR{{Path: "lib/app.dar", Data: []byte("original-bytes")}, {Path: "b.dar", Data: []byte("top-bytes")}}
	if len(got) != len(want) {
		t.Fatalf("got %d DARs, want %d", len(got), len(want))
	}
	// i is the index into got and want; both lists share the order.
	for i := range want {
		if got[i].Path != want[i].Path || string(got[i].Data) != string(want[i].Data) {
			t.Errorf("DAR %d = {%q, %q}, want {%q, %q}", i, got[i].Path, got[i].Data, want[i].Path, want[i].Data)
		}
	}
}

// TestReadDARsNoDARs checks that a document with no DARs needs no
// workspace and returns no result, the same rule Validate applies.
// It matters because scenarios without DARs must not be forced to
// name a workspace.
func TestReadDARsNoDARs(t *testing.T) {
	// got is the result; err is why the read failed, if it did.
	got, err := ReadDARs(darDoc(), "")
	if err != nil || got != nil {
		t.Errorf("ReadDARs with no DARs = (%v, %v), want (nil, nil)", got, err)
	}
}

// TestReadDARsNoWorkspace checks that DARs without a workspace root
// fail with [ErrNoWorkspace] rather than reading relative to the
// process directory. It matters because an empty root would
// otherwise silently widen the confinement.
func TestReadDARsNoWorkspace(t *testing.T) {
	// got is the result, which must be nil; err is the failure.
	got, err := ReadDARs(darDoc("b.dar"), "")
	if !errors.Is(err, ErrNoWorkspace) || got != nil {
		t.Errorf("ReadDARs without a workspace = (%v, %v), want (nil, ErrNoWorkspace)", got, err)
	}
}

// TestReadDARsRefusesWhatValidateRefuses checks that the walk rules
// still apply: each row is a path Validate rejects and ReadDARs
// must reject with the same sentinel and no bytes. It matters
// because ReadDARs is the authority at use, so it may not be looser
// than the pre-boot check.
func TestReadDARsRefusesWhatValidateRefuses(t *testing.T) {
	// dir is the workspace root; the two extra entries below give
	// the rows a leaf symlink and a directory to point at.
	dir := darWorkspace(t)
	if err := os.Symlink("app.dar", filepath.Join(dir, "lib", "link.dar")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "lib", "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	// rows are the path and the sentinel it must wrap.
	rows := []struct {
		// name reads as the rule under test.
		name string
		// path is the DAR path put in the document.
		path string
		// want is the sentinel the error must wrap.
		want error
	}{
		{"a missing file is reported as missing", "lib/none.dar", ErrMissingDAR},
		{"a path that climbs out of the workspace is invalid", "../x.dar", ErrInvalidDAR},
		{"a leaf symlink is invalid", "lib/link.dar", ErrInvalidDAR},
		{"a directory is invalid", "lib/adir", ErrInvalidDAR},
	}
	// tc is one row.
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			// got must be nil on every error; err is the failure.
			got, err := ReadDARs(darDoc("b.dar", tc.path), dir)
			if !errors.Is(err, tc.want) || got != nil {
				t.Errorf("ReadDARs(%q) = (%v, %v), want (nil, %v)", tc.path, got, err, tc.want)
			}
		})
	}
}

// TestReadDARsRefusesSwapAfterWalk is the core regression test for
// a leaf changed after the walk. A hook changes the leaf after the
// walk approved it and before the open; ReadDARs must refuse with
// [ErrInvalidDAR] and must not return, or put in the error text,
// the bytes of the replacement. It matters because without the
// handle checks a writer inside the workspace could make the runner
// upload a file the walk never looked at. Removing the os.SameFile
// check fails the file and symlink rows. The directory row is
// refused by the regular-file check, and would still be refused by
// the failed read if both checks were removed, so that row does not
// prove either check on its own.
func TestReadDARsRefusesSwapAfterWalk(t *testing.T) {
	// rows hold the swap each one performs on lib/app.dar.
	rows := []struct {
		// name reads as the attack under test.
		name string
		// swap replaces lib/app.dar under dir.
		swap func(dir string) error
	}{
		{"a regular file renamed over the leaf", func(dir string) error {
			return os.Rename(filepath.Join(dir, "lib", "other.dar"), filepath.Join(dir, "lib", "app.dar"))
		}},
		{"an in-workspace symlink put in place of the leaf", func(dir string) error {
			// leaf is the walked path, removed so the link can take its name.
			leaf := filepath.Join(dir, "lib", "app.dar")
			if err := os.Remove(leaf); err != nil {
				return err
			}
			return os.Symlink("other.dar", leaf)
		}},
		{"a directory put in place of the leaf", func(dir string) error {
			// leaf is the walked path, removed so a directory can take its name.
			leaf := filepath.Join(dir, "lib", "app.dar")
			if err := os.Remove(leaf); err != nil {
				return err
			}
			return os.Mkdir(leaf, 0o755)
		}},
	}
	// tc is one row; tests here set a package hook, so no t.Parallel.
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			// dir is a fresh workspace per row so swaps do not leak.
			dir := darWorkspace(t)
			withDARHook(t, func(string) {
				if err := tc.swap(dir); err != nil {
					t.Errorf("swap: %v", err)
				}
			})
			// got must be nil; err must wrap ErrInvalidDAR.
			got, err := ReadDARs(darDoc("lib/app.dar"), dir)
			if !errors.Is(err, ErrInvalidDAR) || got != nil {
				t.Fatalf("ReadDARs after swap = (%v, %v), want (nil, ErrInvalidDAR)", got, err)
			}
			// typed is the structured form of err; its Detail is the
			// sanitized relative path and nothing else.
			var typed *Error
			if !errors.As(err, &typed) || typed.Detail != "lib/app.dar" {
				t.Errorf("error = %#v, want *Error with Detail lib/app.dar", err)
			}
			if strings.Contains(err.Error(), "swapped-bytes") {
				t.Errorf("error text leaks file bytes: %q", err.Error())
			}
		})
	}
}

// TestReadDARsRefusesLeafRemovedAfterWalk checks that a leaf that
// vanishes between the walk and the open is reported as missing, not
// as an internal failure. It matters because callers branch on
// [ErrMissingDAR] to tell the user to place the archive.
func TestReadDARsRefusesLeafRemovedAfterWalk(t *testing.T) {
	// dir is the workspace root.
	dir := darWorkspace(t)
	withDARHook(t, func(string) {
		if err := os.Remove(filepath.Join(dir, "lib", "app.dar")); err != nil {
			t.Errorf("remove: %v", err)
		}
	})
	// got must be nil; err must wrap ErrMissingDAR.
	got, err := ReadDARs(darDoc("lib/app.dar"), dir)
	if !errors.Is(err, ErrMissingDAR) || got != nil {
		t.Errorf("ReadDARs = (%v, %v), want (nil, ErrMissingDAR)", got, err)
	}
}

// TestReadDARsRefusesFileGrownPastCap checks a leaf that grows past
// the cap after the walk (the cap+1 bound: the hook truncates the
// leaf to runner.MaxDARBytes+1). A hook extends the leaf past
// runner.MaxDARBytes after the walk; ReadDARs must refuse with an
// error that wraps [safeio.ErrTooLarge] and return no bytes. It
// matters because the cap protects memory and a file that grows
// after the walk must not get around it. Either the Stat size
// check or the bounded read can produce this refusal, and this test
// does not tell which; TestReadAtMostStopsAtCap covers the read. The
// file is sparse, so the test writes no 32 MiB of data to disk.
func TestReadDARsRefusesFileGrownPastCap(t *testing.T) {
	// dir is the workspace root.
	dir := darWorkspace(t)
	withDARHook(t, func(string) {
		if err := os.Truncate(filepath.Join(dir, "lib", "app.dar"), runner.MaxDARBytes+1); err != nil {
			t.Errorf("truncate: %v", err)
		}
	})
	// got must be nil; err must wrap safeio.ErrTooLarge.
	got, err := ReadDARs(darDoc("lib/app.dar"), dir)
	if !errors.Is(err, safeio.ErrTooLarge) || got != nil {
		// Only the count is printed: a naive reader may return 32 MiB.
		t.Fatalf("ReadDARs = (%d DARs, %v), want (nil, safeio.ErrTooLarge)", len(got), err)
	}
	// typed is the structured form of err.
	var typed *Error
	if !errors.As(err, &typed) || typed.Detail != "lib/app.dar" {
		t.Errorf("error = %#v, want *Error with Detail lib/app.dar", err)
	}
}

// countingReader serves an endless run of 'x' bytes and counts how
// many it has served, so a test can prove a reader was not drained.
type countingReader struct {
	// served is the number of bytes handed out so far. Unit: bytes.
	served int64
}

// Read fills p with 'x' and adds its length to served.
//
// p is the destination buffer.
//
// The first result is len(p); the error is always nil, because the
// stream never ends.
func (c *countingReader) Read(p []byte) (int, error) {
	// i is each index of p, set to the filler byte.
	for i := range p {
		p[i] = 'x'
	}
	c.served += int64(len(p))
	return len(p), nil
}

// TestReadAtMostStopsAtCap checks that the bounded read never takes
// more than the cap plus one byte from an endless source, and that
// it reports [safeio.ErrTooLarge]. It matters because Stat's size
// can be stale by the time the read runs, so the read itself must
// enforce the bound (the read half of the size cap).
func TestReadAtMostStopsAtCap(t *testing.T) {
	// src is the endless source whose consumption is measured.
	src := &countingReader{}
	// data must be nil on error; err must be ErrTooLarge.
	data, err := readAtMost(src, 8)
	if !errors.Is(err, safeio.ErrTooLarge) || data != nil {
		t.Errorf("readAtMost = (%d bytes, %v), want (nil, ErrTooLarge)", len(data), err)
	}
	// 8 is the cap used above, so at most 9 bytes may be consumed.
	if src.served > 9 {
		t.Errorf("source served %d bytes, want at most 9", src.served)
	}
}

// TestReadDARsRefusesEmptyFile checks that a regular file of zero
// bytes is refused with [ErrInvalidDAR] and no result. It matters
// because an empty archive cannot be uploaded and must fail here,
// before any later step sees the bytes. Validate still accepts
// the path, because it is a read-free check and only looks at
// whether the leaf is a regular file.
func TestReadDARsRefusesEmptyFile(t *testing.T) {
	// dir is the workspace root; empty.dar is a regular file with
	// no bytes, created after the usual fixtures so this case
	// stands alone.
	dir := darWorkspace(t)
	if err := os.WriteFile(filepath.Join(dir, "empty.dar"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// got must be nil; err must wrap ErrInvalidDAR.
	got, err := ReadDARs(darDoc("empty.dar"), dir)
	if !errors.Is(err, ErrInvalidDAR) || got != nil {
		t.Fatalf("ReadDARs on an empty file = (%d DARs, %v), want (nil, ErrInvalidDAR)", len(got), err)
	}
	// typed is the structured form of err; Detail is the path.
	var typed *Error
	if !errors.As(err, &typed) || typed.Detail != "empty.dar" {
		t.Errorf("error = %#v, want *Error with Detail empty.dar", err)
	}
}

// TestReadDARsUsesHandleStatNotPath is the fd-versus-path pin.
// After the leaf is opened, a hook renames another regular file
// over the path. ReadDARs must still return the bytes from the
// already-open handle, not an error and not the replacement. It
// matters because a Stat of the path after the open would see the
// new file and refuse it, or, worse, describe a different file
// than the one that will be read. This is the core of the fix:
// identity and size come from the open descriptor, not a second
// look at the path. The hook must fire, and the replacement is one
// byte over the cap, so a size read from the path would refuse it.
func TestReadDARsUsesHandleStatNotPath(t *testing.T) {
	// dir is a fresh workspace; leaf is the walked path the hook
	// will rename over after the open.
	dir := darWorkspace(t)
	leaf := filepath.Join(dir, "lib", "app.dar")
	other := filepath.Join(dir, "lib", "other.dar")
	// The replacement is sparse and one byte over the cap, so a size
	// read from the path, not the handle, would refuse the file.
	if err := os.Truncate(other, runner.MaxDARBytes+1); err != nil {
		t.Fatal(err)
	}
	// fired is set when the hook runs; without it a green result
	// would not prove the rename happened after the open.
	fired := false
	withDAROpenHook(t, func(string) {
		fired = true
		if err := os.Rename(other, leaf); err != nil {
			t.Errorf("rename after open: %v", err)
		}
	})
	// got must be the original bytes; err must be nil.
	got, err := ReadDARs(darDoc("lib/app.dar"), dir)
	if !fired {
		t.Fatal("afterDAROpen never ran")
	}
	if err != nil || len(got) != 1 || string(got[0].Data) != "original-bytes" {
		// payload is the first DAR's bytes, or a dash, so the
		// failure text does not panic on an empty result.
		payload := "-"
		if len(got) == 1 {
			payload = string(got[0].Data)
		}
		t.Fatalf("ReadDARs after a post-open rename = (%d DARs, data %q, err %v), want the original bytes", len(got), payload, err)
	}
}

// TestReadDARsAcceptsFileOfExactCap checks that a regular file whose
// size is exactly [runner.MaxDARBytes] is accepted and returned in
// full. It matters because the size checks use ">" , not ">=", so
// a file at the cap is allowed. The file is sparse, so the test
// does not write 32 MiB of data to disk.
func TestReadDARsAcceptsFileOfExactCap(t *testing.T) {
	// dir is the workspace; path is a fixture truncated to the cap.
	dir := darWorkspace(t)
	path := filepath.Join(dir, "lib", "app.dar")
	if err := os.Truncate(path, runner.MaxDARBytes); err != nil {
		t.Fatal(err)
	}
	// got is the result; err must be nil.
	got, err := ReadDARs(darDoc("lib/app.dar"), dir)
	if err != nil || len(got) != 1 || int64(len(got[0].Data)) != runner.MaxDARBytes {
		// n is the returned length, or 0 when the result is empty,
		// so the failure text can be built without panicking.
		n := 0
		if len(got) == 1 {
			n = len(got[0].Data)
		}
		t.Fatalf("ReadDARs at exact cap = (%d DARs, %d bytes, err %v), want one DAR of %d bytes", len(got), n, err, runner.MaxDARBytes)
	}
}

// TestReadAtMostAcceptsExactCap checks that a source of exactly
// maxBytes is accepted in full. Together with
// TestReadAtMostStopsAtCap, this pins the bound as ">" , not ">=".
func TestReadAtMostAcceptsExactCap(t *testing.T) {
	// src is eight bytes, equal to the cap used below.
	src := bytes.NewReader([]byte("12345678"))
	// data is the bounded copy; err must be nil.
	data, err := readAtMost(src, 8)
	if err != nil || string(data) != "12345678" {
		t.Errorf("readAtMost(exact 8) = (%q, %v), want (12345678, nil)", data, err)
	}
}
