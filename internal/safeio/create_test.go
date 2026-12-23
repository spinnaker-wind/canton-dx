// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package safeio

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// treeHash returns a digest of every entry under dir: its slash path,
// type, permission bits, and the content of a file or the target of a
// symbolic link. Two equal digests mean the tree is byte-identical.
func treeHash(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		h.Write([]byte(filepath.ToSlash(rel) + "\x00" + info.Mode().String() + "\x00"))
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			h.Write([]byte(target))
		case info.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h.Write(b)
		}
		h.Write([]byte{0})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// sampleTree is a small tree with a nested directory.
func sampleTree() []TreeFile {
	return []TreeFile{
		{Path: "daml.yaml", Data: []byte("name: x\n")},
		{Path: "daml/Main.daml", Data: []byte("module Main where\n")},
		{Path: "scenarios/main.scenario.yaml", Data: []byte("version: \"1\"\n")},
		{Path: ".gitignore", Data: []byte(".daml/\n")},
	}
}

// plantSiblings puts a pre-existing file and directory next to where
// the new tree goes, so tests can prove they are untouched.
func plantSiblings(t *testing.T, parent string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(parent, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(parent, "other", "daml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "other", "daml", "Main.daml"), []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCreateTreeOK(t *testing.T) {
	parent := t.TempDir()
	plantSiblings(t, parent)
	if err := CreateTree(parent, "proj", sampleTree()); err != nil {
		t.Fatal(err)
	}
	want := map[string]fs.FileMode{
		".":                            TreeDirMode,
		".gitignore":                   TreeFileMode,
		"daml":                         TreeDirMode,
		"daml.yaml":                    TreeFileMode,
		"daml/Main.daml":               TreeFileMode,
		"scenarios":                    TreeDirMode,
		"scenarios/main.scenario.yaml": TreeFileMode,
	}
	got := map[string]fs.FileMode{}
	root := filepath.Join(parent, "proj")
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		info, _ := os.Lstat(p)
		rel, _ := filepath.Rel(root, p)
		got[filepath.ToSlash(rel)] = info.Mode().Perm()
		if info.Mode()&fs.ModeSymlink != 0 {
			t.Errorf("%s is a symlink", rel)
		}
		return nil
	})
	if runtime.GOOS != "windows" {
		for k, m := range want {
			if got[k] != m {
				t.Errorf("mode of %s = %v, want %v", k, got[k], m)
			}
		}
	}
	if len(got) != len(want) {
		t.Errorf("entries = %v, want %v", got, want)
	}
	b, err := os.ReadFile(filepath.Join(root, "daml", "Main.daml"))
	if err != nil || string(b) != "module Main where\n" {
		t.Errorf("content = %q, %v", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(parent, "other", "daml", "Main.daml")); string(b) != "other" {
		t.Errorf("sibling changed: %q", b)
	}
}

// TestCreateTreeExistingTargetRefused: a target name that already exists
// as anything is refused with ErrExists and the parent is unchanged.
func TestCreateTreeExistingTargetRefused(t *testing.T) {
	cases := map[string]func(t *testing.T, parent string){
		"regular file": func(t *testing.T, parent string) {
			if err := os.WriteFile(filepath.Join(parent, "proj"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"empty dir": func(t *testing.T, parent string) {
			if err := os.Mkdir(filepath.Join(parent, "proj"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"non-empty dir": func(t *testing.T, parent string) {
			if err := os.MkdirAll(filepath.Join(parent, "proj", "daml"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"symlink to dir": func(t *testing.T, parent string) {
			if err := os.Mkdir(filepath.Join(parent, "target"), 0o700); err != nil {
				t.Fatal(err)
			}
			symlinkOrSkip(t, "target", filepath.Join(parent, "proj"))
		},
		"symlink to outside dir": func(t *testing.T, parent string) {
			symlinkOrSkip(t, t.TempDir(), filepath.Join(parent, "proj"))
		},
		"dangling symlink": func(t *testing.T, parent string) {
			symlinkOrSkip(t, "missing", filepath.Join(parent, "proj"))
		},
		"symlink to file": func(t *testing.T, parent string) {
			if err := os.WriteFile(filepath.Join(parent, "f"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			symlinkOrSkip(t, "f", filepath.Join(parent, "proj"))
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			plantSiblings(t, parent)
			setup(t, parent)
			before := treeHash(t, parent)
			err := CreateTree(parent, "proj", sampleTree())
			if !errors.Is(err, ErrExists) || !errors.Is(err, ErrRefused) {
				t.Fatalf("err = %v, want ErrExists", err)
			}
			if after := treeHash(t, parent); after != before {
				t.Errorf("parent tree changed")
			}
		})
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("SKIPPED: symlinks unavailable: %v", err)
	}
}

func TestCreateTreeBadInputRefused(t *testing.T) {
	big := make([]byte, MaxWriteBytes+1)
	many := make([]TreeFile, MaxTreeFiles+1)
	for i := range many {
		many[i] = TreeFile{Path: "f" + strings.Repeat("a", i)}
	}
	cases := []struct {
		name  string
		dir   string
		files []TreeFile
		want  error
	}{
		{"empty name", "", sampleTree(), ErrRefused},
		{"dot name", ".", sampleTree(), ErrRefused},
		{"dotdot name", "..", sampleTree(), ErrRefused},
		{"slash name", "a/b", sampleTree(), ErrRefused},
		{"backslash name", "a\\b", sampleTree(), ErrRefused},
		{"abs name", "/abs", sampleTree(), ErrRefused},
		{"dash name", "-x", sampleTree(), ErrRefused},
		{"nul name", "a\x00b", sampleTree(), ErrRefused},
		{"control name", "a\x1bb", sampleTree(), ErrRefused},
		{"no files", "proj", nil, ErrRefused},
		{"too many files", "proj", many, ErrRefused},
		{"dotdot path", "proj", []TreeFile{{Path: "../escape"}}, ErrRefused},
		{"abs path", "proj", []TreeFile{{Path: "/etc/x"}}, ErrRefused},
		{"unclean path", "proj", []TreeFile{{Path: "a//b"}}, ErrRefused},
		{"dot segment", "proj", []TreeFile{{Path: "./a"}}, ErrRefused},
		{"backslash path", "proj", []TreeFile{{Path: "a\\..\\b"}}, ErrRefused},
		{"duplicate", "proj", []TreeFile{{Path: "a"}, {Path: "a"}}, ErrRefused},
		{"file and dir", "proj", []TreeFile{{Path: "a"}, {Path: "a/b"}}, ErrRefused},
		{"too large", "proj", []TreeFile{{Path: "a", Data: big}}, ErrTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			plantSiblings(t, parent)
			before := treeHash(t, parent)
			err := CreateTree(parent, tc.dir, tc.files)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if strings.ContainsAny(err.Error(), "\x00\x1b") {
				t.Errorf("error text carries a control character: %q", err)
			}
			if treeHash(t, parent) != before {
				t.Errorf("parent tree changed")
			}
		})
	}
}

// TestCreateTreeRollback fails every step in turn and proves that the
// parent tree, including its pre-existing siblings, is byte-identical
// afterwards: rollback removed exactly what the call created.
func TestCreateTreeRollback(t *testing.T) {
	// steps is the number of creation steps of sampleTree: the target
	// directory, two subdirectories and four files.
	const steps = 7
	for fail := 0; fail < steps; fail++ {
		parent := t.TempDir()
		plantSiblings(t, parent)
		before := treeHash(t, parent)
		planted := errors.New("planted failure")
		createTreeFault = func(step int, _ string) error {
			if step == fail {
				return planted
			}
			return nil
		}
		t.Cleanup(func() { createTreeFault = nil })
		err := CreateTree(parent, "proj", sampleTree())
		createTreeFault = nil
		if !errors.Is(err, planted) {
			t.Fatalf("step %d: err = %v, want the planted failure", fail, err)
		}
		if after := treeHash(t, parent); after != before {
			t.Errorf("step %d: parent tree changed after rollback", fail)
		}
	}
	// A failure-free run walks every step exactly once, in a fixed order.
	parent := t.TempDir()
	var order []string
	createTreeFault = func(step int, rel string) error { order = append(order, rel); return nil }
	if err := CreateTree(parent, "proj", sampleTree()); err != nil {
		t.Fatal(err)
	}
	createTreeFault = nil
	want := []string{"", ".gitignore", "daml.yaml", "daml", "daml/Main.daml", "scenarios", "scenarios/main.scenario.yaml"}
	if !slices.Equal(order, want) {
		t.Errorf("creation order = %q, want %q", order, want)
	}
}

// TestCreateTreeRollbackKeepsForeignFile: if another process drops a
// file into the new directory before a failure, rollback does not delete
// it (Remove of a non-empty directory fails) and the error says rollback
// was incomplete.
func TestCreateTreeRollbackKeepsForeignFile(t *testing.T) {
	parent := t.TempDir()
	planted := errors.New("planted failure")
	createTreeFault = func(step int, rel string) error {
		if step == 3 {
			if err := os.WriteFile(filepath.Join(parent, "proj", "foreign.txt"), []byte("theirs"), 0o600); err != nil {
				t.Fatal(err)
			}
			return planted
		}
		return nil
	}
	t.Cleanup(func() { createTreeFault = nil })
	err := CreateTree(parent, "proj", sampleTree())
	if !errors.Is(err, planted) || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("err = %v, want planted failure plus a rollback error", err)
	}
	if b, err := os.ReadFile(filepath.Join(parent, "proj", "foreign.txt")); err != nil || string(b) != "theirs" {
		t.Errorf("foreign file removed or changed: %q, %v", b, err)
	}
}
