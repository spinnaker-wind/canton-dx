// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package safeio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// nolinkFixture builds a workspace with a regular file "ok.txt" (one
// link) and, outside it, "secret.txt" hard-linked into the workspace as
// "hl.txt" (two links). It returns the workspace directory and the
// outside file path. A platform or file system that refuses hard links
// skips the test with the word SKIPPED.
func nolinkFixture(t *testing.T) (ws, outside string) {
	t.Helper()
	base := t.TempDir()
	ws = filepath.Join(base, "ws")
	outDir := filepath.Join(base, "out")
	for _, d := range []string{ws, outDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	outside = filepath.Join(outDir, "secret.txt")
	if err := os.WriteFile(outside, []byte("OUTSIDE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "ok.txt"), []byte("inside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(ws, "hl.txt")); err != nil {
		t.Skipf("SKIPPED: hard links unavailable: %v", err)
	}
	return ws, outside
}

// TestReadFileNoHardLink: a single-link file is read, a hard-linked file
// is refused with ErrRefused and no bytes, and plain ReadFile still reads
// the hard link (its documented behavior).
func TestReadFileNoHardLink(t *testing.T) {
	ws, _ := nolinkFixture(t)
	got, err := ReadFileNoHardLink(ws, "ok.txt", 64)
	if err != nil || string(got) != "inside" {
		t.Fatalf("single-link file: %q, %v", got, err)
	}
	got, err = ReadFileNoHardLink(ws, "hl.txt", 64)
	if !errors.Is(err, ErrRefused) || got != nil {
		t.Fatalf("hard link: %q, %v; want nil and ErrRefused", got, err)
	}
	if strings.Contains(err.Error(), "OUTSIDE") {
		t.Fatalf("error text carries file content: %v", err)
	}
	got, err = ReadFile(ws, "hl.txt", 64)
	if err != nil || string(got) != "OUTSIDE" {
		t.Fatalf("ReadFile must keep reading a hard link: %q, %v", got, err)
	}
}

// TestReadFileNoHardLinkSwap closes the window the independent security reviewer found in the S3
// path-based check (PR #348, LOW-1): the leaf is replaced by a hard link
// to an outside file after the path walk and before the open. The check
// is on the opened descriptor, so the swap is caught. The test assigns
// afterPathCheck, so it does not run in parallel.
func TestReadFileNoHardLinkSwap(t *testing.T) {
	ws, outside := nolinkFixture(t)
	leaf := filepath.Join(ws, "ok.txt")
	prev := afterPathCheck
	t.Cleanup(func() { afterPathCheck = prev })
	var hookErr error
	afterPathCheck = func() {
		if hookErr = os.Remove(leaf); hookErr != nil {
			return
		}
		hookErr = os.Link(outside, leaf)
	}
	got, err := ReadFileNoHardLink(ws, "ok.txt", 64)
	if hookErr != nil {
		t.Fatalf("swap hook: %v", hookErr)
	}
	if !errors.Is(err, ErrRefused) || got != nil {
		t.Fatalf("swapped-in hard link: %q, %v; want nil and ErrRefused", got, err)
	}
	// The same swap through plain ReadFile is read: that is the gap the new
	// function closes, and the test proves the hook really swapped the file.
	if err := os.Remove(leaf); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leaf, []byte("inside"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = ReadFile(ws, "ok.txt", 64)
	if err != nil || string(got) != "OUTSIDE" {
		t.Fatalf("control: ReadFile after the same swap: %q, %v; want OUTSIDE", got, err)
	}
}

// TestLinkCountUnix: the descriptor-based count is known and exact.
func TestLinkCountUnix(t *testing.T) {
	ws, _ := nolinkFixture(t)
	for name, want := range map[string]uint64{"ok.txt": 1, "hl.txt": 2} {
		f, err := os.Open(filepath.Join(ws, name))
		if err != nil {
			t.Fatal(err)
		}
		info, err := f.Stat()
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if n, known := linkCount(info); !known || n != want {
			t.Errorf("%s: link count %d (known %v), want %d", name, n, known, want)
		}
	}
}
