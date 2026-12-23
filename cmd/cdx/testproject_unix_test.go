// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestFindProjectDirRefusesUnsafe checks the Unix ownership rule: a
// world-writable project directory or a group-writable daml.yaml is
// refused with errUnsafeProject while the directory is still
// returned for printing, a safe project is accepted, and a stat error
// other than "does not exist" stops the walk instead of skipping up.
func TestFindProjectDirRefusesUnsafe(t *testing.T) {
	proj := t.TempDir()
	yaml := filepath.Join(proj, "daml.yaml")
	if err := os.WriteFile(yaml, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := findProjectDir(proj); err != nil || got != proj {
		t.Fatalf("safe: got %q, %v", got, err)
	}
	for _, tc := range []struct {
		path string
		mode os.FileMode
		want string
	}{
		{proj, 0o777, `the Daml project is not safe to use: "` + proj + `" is writable by other users. Remove write access for other users (chmod go-w), or copy the project to a directory only you can write to.`},
		{yaml, 0o602, `the Daml project is not safe to use: "` + yaml + `" is writable by other users. Remove write access for other users (chmod go-w), or copy the project to a directory only you can write to.`},
		{yaml, 0o620, `the Daml project is not safe to use: "` + yaml + `" is writable by other users. Remove write access for other users (chmod go-w), or copy the project to a directory only you can write to.`},
	} {
		if err := os.Chmod(tc.path, tc.mode); err != nil {
			t.Fatal(err)
		}
		got, err := findProjectDir(proj)
		if !errors.Is(err, errUnsafeProject) || err.Error() != tc.want || got != proj {
			t.Errorf("%o: got %q, %v\nwant %s", tc.mode, got, err, tc.want)
		}
		_ = os.Chmod(proj, 0o700)
		_ = os.Chmod(yaml, 0o600)
	}
	if os.Getuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	locked := filepath.Join(proj, "locked")
	if err := os.MkdirAll(filepath.Join(locked, "s"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(locked, 0o700) }()
	want := `cannot look for daml.yaml: "` + filepath.Join(locked, "s", "daml.yaml") + `": permission denied. Check that you have access to that directory.`
	if _, err := findProjectDir(filepath.Join(locked, "s")); !errors.Is(err, errProjectCheck) || err.Error() != want {
		t.Errorf("unreadable dir: got %v\nwant %s", err, want)
	}
}

// TestCheckProjectNotOwner checks the not-owned refusal and its exact
// text on a directory owned by another user: "/" is owned by root, so
// this skips when the test itself runs as root.
func TestCheckProjectNotOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root owns /")
	}
	want := `the Daml project is not safe to use: "/" is not owned by you. Copy the project to a directory you own.`
	if err := checkProject("/", "/nonexistent-daml.yaml"); !errors.Is(err, errUnsafeProject) || err.Error() != want {
		t.Errorf("got %v\nwant %s", err, want)
	}
}

// TestCheckOwnerFollowsSymlink checks that checkOwner judges a symbolic
// link by its target: a link we own to root-owned /etc/passwd is not
// owned by us. An Lstat would see the link itself instead.
func TestCheckOwnerFollowsSymlink(t *testing.T) {
	if fi, err := os.Stat("/etc/passwd"); os.Getuid() == 0 || err != nil || fi.Mode().Perm()&0o022 != 0 {
		t.Skip("needs a non-root user and a root-owned /etc/passwd")
	}
	link := filepath.Join(t.TempDir(), "daml.yaml")
	if err := os.Symlink("/etc/passwd", link); err != nil {
		t.Fatal(err)
	}
	if err := checkOwner(link); !errors.Is(err, errNotOwner) {
		t.Errorf("symlink to a root-owned file: got %v, want errNotOwner", err)
	}
}
