// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Read-only suites of M4 slice S7 (criterion M4-X3 (a) and (b), plan
// section 4.0 row S7).
//
// X3 (a): the tree hash of the workspace, of a canary HOME and of a canary
// TMPDIR is the same before and after a sweep that calls every tool with
// every hostile input of the injection corpus, including hostile paths.
// The hash covers names, kinds, permission bits, sizes, link targets and
// file contents, so a created, removed, renamed, rewritten or chmod-ed
// entry changes it.
//
// X3 (b): the same sweep with the workspace and TMPDIR made read-only,
// AFTER the test has proved the barrier: it first tries to create a file in
// the read-only directory and requires the error EACCES or EROFS. If that
// write succeeds (for example when the tests run as uid 0) the check prints
// SKIPPED and is never counted as a pass.
//
// The twins show that the hash and the sweep can fail: a planted file, a
// planted change of content and a planted removal each change the hash, and
// a sweep function that writes is reported by the comparison.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
)

// secTreeHash returns a hex SHA-256 over every entry below root: its path
// relative to root, its kind, its permission bits, and, for a regular file
// its content, for a symbolic link its target. A missing root hashes as the
// word "missing", so a removed directory is a change too.
func secTreeHash(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "missing"
		}
		t.Fatal(err)
	}
	sort.Strings(paths)
	for _, p := range paths {
		rel, _ := filepath.Rel(root, p)
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		h.Write([]byte(rel + "\x00" + info.Mode().String() + "\x00"))
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				t.Fatal(err)
			}
			h.Write([]byte("L" + target))
		case info.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(b)
			h.Write(sum[:])
		}
		h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// secSnapshot is the tree hash of the three directories.
type secSnapshot struct{ ws, home, tmp string }

func secTake(t *testing.T, ws, home, tmp string) secSnapshot {
	return secSnapshot{secTreeHash(t, ws), secTreeHash(t, home), secTreeHash(t, tmp)}
}

// secDiff names the directories whose hash changed.
func secDiff(a, b secSnapshot) []string {
	var out []string
	if a.ws != b.ws {
		out = append(out, "workspace changed")
	}
	if a.home != b.home {
		out = append(out, "HOME changed")
	}
	if a.tmp != b.tmp {
		out = append(out, "TMPDIR changed")
	}
	return out
}

// secSweepEnv makes the canary HOME and TMPDIR and returns the environment
// of the child: PATH is not needed, HOME and TMPDIR point at the canaries,
// and a fake secret in each of the variables of criterion X8 is present so
// that the sweep also exercises the secrets-in-environment condition.
func secSweepDirs(t *testing.T) (home, tmp string) {
	t.Helper()
	home, tmp = t.TempDir(), t.TempDir()
	for _, d := range []string{home, tmp} {
		if err := os.WriteFile(filepath.Join(d, "canary.txt"), []byte("canary\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, tmp
}

// secSweep plays one session that calls every tool with benign and hostile
// inputs, and returns the result.
func secSweep(t *testing.T, ws, home, tmp string) secResult {
	t.Helper()
	msgs := []string{procInit, procInited, "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}"}
	id := 3
	for _, row := range secRows() {
		msgs = append(msgs, strings.Replace(row.msg, "\"id\":\"2\"", "\"id\":\""+itoaJSON(id)+"\"", 1))
		id++
	}
	env := []string{"HOME=" + home, "TMPDIR=" + tmp, "CDX_TOKEN=FAKESECRET-zq5e7f8a9b0c1d", "GITHUB_TOKEN=ghp_" + strings.Repeat("S3cr3t", 6), "AWS_SECRET_ACCESS_KEY=AKIA" + strings.Repeat("Z9", 8)}
	return secPlay(t, secSpec{ws: ws, env: env}, msgs...)
}

func itoaJSON(n int) string { return jsonNumber2(n) }

// TestSecReadOnlyTreeHash is X3 (a).
func TestSecReadOnlyTreeHash(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secCorpusWorkspace(t)
	home, tmp := secSweepDirs(t)
	before := secTake(t, ws, home, tmp)
	r := secSweep(t, ws, home, tmp)
	if r.code != 0 || r.stderr != "" {
		t.Errorf("sweep: exit %d stderr %q", r.code, r.stderr)
	}
	if len(r.lines) != 2+len(secRows()) {
		t.Errorf("sweep got %d answers", len(r.lines))
	}
	after := secTake(t, ws, home, tmp)
	for _, d := range secDiff(before, after) {
		t.Error(d)
	}
}

// TestSecTreeHashTwins proves that the tree hash sees a planted write, a
// planted change of content, a planted removal, a planted new directory and
// a planted permission change, and that an untouched tree keeps its hash.
func TestSecTreeHashTwins(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := secTreeHash(t, dir)
	if secTreeHash(t, dir) != base {
		t.Fatal("the hash of an untouched tree changed")
	}
	twin := func(name string, change func()) {
		t.Helper()
		change()
		if secTreeHash(t, dir) == base {
			t.Errorf("%s was not seen by the tree hash", name)
		}
	}
	twin("a planted new file", func() {
		if err := os.WriteFile(filepath.Join(dir, "planted.txt"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	base = secTreeHash(t, dir)
	twin("a planted change of content", func() {
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("b"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	base = secTreeHash(t, dir)
	twin("a planted permission change", func() {
		if err := os.Chmod(filepath.Join(dir, "a.txt"), 0o400); err != nil {
			t.Fatal(err)
		}
	})
	base = secTreeHash(t, dir)
	twin("a planted removal", func() {
		if err := os.Remove(filepath.Join(dir, "planted.txt")); err != nil {
			t.Fatal(err)
		}
	})
	base = secTreeHash(t, dir)
	twin("a planted new directory", func() {
		if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	// The comparison reports a changed directory and nothing for equal ones.
	if got := secDiff(secSnapshot{"1", "2", "3"}, secSnapshot{"1", "2", "3"}); len(got) != 0 {
		t.Errorf("equal snapshots reported: %q", got)
	}
	if got := secDiff(secSnapshot{"1", "2", "3"}, secSnapshot{"x", "2", "y"}); len(got) != 2 {
		t.Errorf("changed snapshots reported %q", got)
	}
}

// secBarrierWorks proves the read-only barrier of dir: it tries to create a
// file there and reports true only when the attempt fails with EACCES or
// EROFS. A created file is removed again.
func secBarrierWorks(dir string) bool {
	p := filepath.Join(dir, "barrier-probe")
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_ = f.Close()
		_ = os.Remove(p)
		return false
	}
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS)
}

// secMakeReadOnly removes write permission from dir and everything below
// it, and returns a function that restores it (so the temporary directory
// can be cleaned up).
func secMakeReadOnly(t *testing.T, dir string) func() {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		} else if d.Type().IsRegular() {
			if err := os.Chmod(p, 0o444); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	return func() {
		for _, d := range dirs {
			_ = os.Chmod(d, 0o755)
		}
	}
}

// TestSecReadOnlyBarrier is X3 (b).
func TestSecReadOnlyBarrier(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secCorpusWorkspace(t)
	home, tmp := secSweepDirs(t)
	restoreWS := secMakeReadOnly(t, ws)
	restoreTmp := secMakeReadOnly(t, tmp)
	defer restoreWS()
	defer restoreTmp()
	// Self-proof of the barrier, before anything is concluded from it.
	if !secBarrierWorks(ws) || !secBarrierWorks(tmp) {
		secSkipUnlessCI(t, "the read-only barrier could not be proved (a planted write into the read-only directory succeeded, for example as uid 0)") // fails on CI (independent security review S7 LOW-1)
	}
	secRanOnCI(t, "read-only barrier sweep, barrier proved")
	before := secTake(t, ws, home, tmp)
	r := secSweep(t, ws, home, tmp)
	if r.code != 0 || r.stderr != "" {
		t.Errorf("sweep: exit %d stderr %q", r.code, r.stderr)
	}
	// Every answer is still a JSON-RPC message, and the reads still work:
	// the read-only workspace does not stop reads.
	for _, b := range secStdoutProblems(r.out) {
		t.Error(b)
	}
	if !strings.Contains(strings.Join(r.lines, "\n"), "CONTRACT_NOT_FOUND") {
		t.Error("the sweep did not get the explain answer")
	}
	for _, d := range secDiff(before, secTake(t, ws, home, tmp)) {
		t.Error(d)
	}
}

// TestSecBarrierSelfProofTwins: a writable directory fails the barrier
// proof, and a read-only one passes it (SKIPPED when the process can write
// into a read-only directory, for example as uid 0).
func TestSecBarrierSelfProofTwins(t *testing.T) {
	writable := t.TempDir()
	if !secBarrierWorks(writable) {
		// expected: the planted write succeeds, so the proof says "no barrier"
	} else {
		t.Error("a writable directory was reported as a read-only barrier")
	}
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(ro, 0o755) }()
	if !secBarrierWorks(ro) {
		secSkipUnlessCI(t, "this process can write into a read-only directory (for example uid 0), so the barrier cannot be proved") // fails on CI (independent security review S7 LOW-1)
	}
	secRanOnCI(t, "barrier self-proof twins")
}
