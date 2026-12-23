// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestFindProjectDir checks the project walk: the nearest daml.yaml at or
// above start wins, a relative start is made absolute first and still
// walks up, a directory named daml.yaml does not count, and no
// daml.yaml up to the root is errNoProject with its text.
func TestFindProjectDir(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	deep := filepath.Join(proj, "scenarios", "a")
	if err := os.MkdirAll(filepath.Join(deep, "daml.yaml", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := `no daml.yaml found in "` + deep + `" or any directory above it. Run cdx test on a scenario inside a Daml project.`
	if _, err := findProjectDir(deep); !errors.Is(err, errNoProject) || err.Error() != want {
		t.Errorf("no daml.yaml: got %v\nwant %s", err, want)
	}
	t.Chdir(deep)
	if _, err := findProjectDir("."); err == nil || err.Error() != want {
		t.Errorf("no daml.yaml from \".\": got %v\nwant %s", err, want)
	}
	for _, d := range []string{root, proj} {
		if err := os.WriteFile(filepath.Join(d, "daml.yaml"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for start, want := range map[string]string{deep: proj, proj: proj, root: root} {
		if got, err := findProjectDir(start); err != nil || got != want {
			t.Errorf("from %s: got %q, %v; want %q", start, got, err, want)
		}
	}
	for _, start := range []string{".", "../a/..", ""} {
		if got, err := findProjectDir(start); err != nil || got != proj {
			t.Errorf("relative %q: got %q, %v; want %q", start, got, err, proj)
		}
	}
	if got := projectNote(proj); got != `found the Daml project in "`+proj+`"` {
		t.Errorf("note: %q", got)
	}
}

// TestFindProjectDirSymlinkLoop checks that a daml.yaml that is a
// symbolic link loop stops the walk with errProjectLoop instead of
// being skipped, even when a parent holds a real daml.yaml.
func TestFindProjectDirSymlinkLoop(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "daml.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(sub, "daml.yaml")
	if err := os.Symlink(loop, loop); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	want := `cannot use daml.yaml: "` + loop + `" is a symbolic link that loops. Fix or remove the link.`
	if got, err := findProjectDir(sub); !errors.Is(err, errProjectLoop) || err.Error() != want || got != "" {
		t.Errorf("got %q, %v\nwant %s", got, err, want)
	}
}
