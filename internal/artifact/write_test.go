// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// TestWriteFile covers WriteFile success (bytes, 0600 mode, no leftover
// temps), overwrite of a regular file, and error paths (missing dir,
// unwritable dir, Write cap, parent path is a regular file, destination
// contains "..", destination is a symlink, destination is an existing
// directory). The unwritable-directory case is a subtest, skipped when
// the process is root. The other failure subtests never skip, including
// under uid 0, because they do not rely on directory mode bits. It does
// not call WriteNormalizedFile.
//
// t is the running test. It creates scratch directories with t.TempDir
// and records failures.
//
// Why: WriteFile had no coverage; this pins the non-normalized path,
// atomic-write cleanup, and the error paths WriteFile actually has.
func TestWriteFile(t *testing.T) {
	// dir is the trusted scratch parent from t.TempDir, required by WriteFile.
	dir := t.TempDir()
	// path is dest in dir; leaf "report.json" has no ".." or separator.
	path := filepath.Join(dir, "report.json")
	// report is the un-normalized success fixture; Meta.Cdx is "0.0.0-dev".
	report := Report{Meta: Meta{Cdx: "0.0.0-dev", Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"}}

	// wantBuf receives the Write encoding of report. Unit: bytes.
	var wantBuf bytes.Buffer
	if err := Write(&wantBuf, report); err != nil { // err: encode failure; must be nil
		t.Fatalf("Write: %v", err)
	}
	// want is wantBuf's bytes, the expected file content after a successful WriteFile.
	want := wantBuf.Bytes()

	if err := WriteFile(path, report); err != nil { // err: write failure; must be nil
		t.Fatalf("WriteFile: %v", err)
	}

	// got is the bytes at path; must equal want, not the normalized form.
	// err is why the file could not be read; must be nil after a successful write.
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("content:\n got %s\nwant %s", got, want)
	}

	// normBuf is WriteNormalized of report, used only to prove this is not that path.
	var normBuf bytes.Buffer
	if err := WriteNormalized(&normBuf, report); err != nil { // err: normalize failure; must be nil
		t.Fatalf("WriteNormalized: %v", err)
	}
	if bytes.Equal(got, normBuf.Bytes()) {
		t.Error("WriteFile wrote the normalized encoding; want the raw Write encoding")
	}

	// st is the lstat of path; mode must be 0600 because WriteFile's
	// safeio write creates the temp file as 0o600 and rename keeps that mode.
	// err is why lstat failed; must be nil for the file just written.
	st, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %04o, want 0600", st.Mode().Perm())
	}
	if leftover := writeFileTemps(t, dir, "report.json"); len(leftover) != 0 { // leftover: temp names after rename; must be empty
		t.Errorf("leftover temp files after success: %v", leftover)
	}

	// second is a different report used to overwrite the regular file at path.
	second := Report{Meta: Meta{Cdx: "1.0.0", Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"}}
	// want2Buf is the Write encoding of second. Unit: bytes.
	var want2Buf bytes.Buffer
	if err := Write(&want2Buf, second); err != nil { // err: encode failure; must be nil
		t.Fatalf("Write second: %v", err)
	}
	if err := WriteFile(path, second); err != nil { // err: overwrite failure; must be nil
		t.Fatalf("WriteFile overwrite: %v", err)
	}

	// got2 is the file bytes after overwrite; must equal want2Buf.
	// err is why the overwritten file could not be read; must be nil.
	got2, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile overwrite: %v", err)
	}
	if !bytes.Equal(got2, want2Buf.Bytes()) {
		t.Errorf("overwrite content:\n got %s\nwant %s", got2, want2Buf.Bytes())
	}
	if leftover := writeFileTemps(t, dir, "report.json"); len(leftover) != 0 { // leftover: temps after second rename; must be empty
		t.Errorf("leftover temp files after overwrite: %v", leftover)
	}

	// missing is a path whose parent does not exist; WriteFile must fail at OpenRoot.
	missing := filepath.Join(dir, "no-such-dir", "report.json")
	err = WriteFile(missing, report) // err: OpenRoot failure, or nil if the call wrongly succeeded
	if err == nil || !strings.Contains(err.Error(), "open directory") {
		t.Errorf("missing dir: err=%v, want open directory", err)
	}

	// capPath is used only for the Write rejection path.
	capPath := filepath.Join(dir, "capped.json")
	// capReport has an assertion id one byte over MaxFieldBytes (8 KiB).
	capReport := Report{
		Assertions: []Assertion{{
			ID:      strings.Repeat("a", MaxFieldBytes+1),
			Outcome: "pass",
		}},
	}
	err = WriteFile(capPath, capReport) // err: must be ErrTooLarge from Write
	if !errors.Is(err, safeio.ErrTooLarge) {
		t.Errorf("Write cap: err=%v, want ErrTooLarge", err)
	}
	// statErr is why lstat failed; must be os.ErrNotExist. The file info is discarded.
	if _, statErr := os.Lstat(capPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("Write cap left a file: %v", statErr)
	}

	// t is this subtest, so a root skip does not mark TestWriteFile skipped.
	t.Run("unwritable directory", func(t *testing.T) {
		// Root bypasses Unix directory mode bits, so chmod 0555 would
		// not fail the write. Skip only this subtest; earlier cases already ran.
		if os.Geteuid() == 0 {
			t.Skip("root bypasses dir permissions")
		}
		// roDir is a scratch directory then marked 0555 so temp create must fail.
		roDir := t.TempDir()
		// roPath is the destination leaf inside the read-only directory.
		roPath := filepath.Join(roDir, "report.json")
		if err := os.Chmod(roDir, 0o555); err != nil { // err: chmod failure; must be nil
			t.Fatalf("Chmod: %v", err)
		}
		// Restore write permission so t.TempDir can clean up; chmod error discarded.
		defer func() { _ = os.Chmod(roDir, 0o700) }()
		err := WriteFile(roPath, report) // err: create-temp/open failure, or nil if the call wrongly succeeded
		if err == nil {
			t.Error("unwritable dir: WriteFile succeeded, want an error")
		}
		if leftover := writeFileTemps(t, roDir, "report.json"); len(leftover) != 0 { // leftover: temps after failed write; must be empty
			t.Errorf("leftover temp files after unwritable failure: %v", leftover)
		}
	})

	// parent is a regular file checks that WriteFile fails when the
	// path's directory component is a regular file, not a directory.
	// Why: os.OpenRoot on a regular file fails under any uid, including
	// root, so this path is not skipped the way chmod 0555 is.
	// t is this subtest; a failure here does not skip later cases.
	t.Run("parent is a regular file", func(t *testing.T) {
		// scratch is the trusted temporary parent that holds the
		// regular file used as a fake destination directory.
		// Format: a path from t.TempDir, for example
		// "/tmp/TestWriteFileparent_is_a_regular_file123456789".
		// It exists so leftover temp names can be listed after the
		// failed write, because the fake parent itself is not a
		// directory and cannot be listed.
		scratch := t.TempDir()
		// parentFile is a regular file at the path WriteFile will
		// treat as the destination's directory. Format: a path
		// inside scratch, for example ".../not-a-dir". It must
		// remain a regular file with its original bytes, because
		// the write must fail before any temp is created. It exists
		// so OpenRoot fails with a directory-open error instead of
		// depending on chmod or the process uid.
		parentFile := filepath.Join(scratch, "not-a-dir")
		// parentBytes is the original content of parentFile. Unit:
		// bytes. Example: "not a directory\n". It must be unchanged
		// after WriteFile returns, proving the regular file was not
		// replaced or appended to.
		parentBytes := []byte("not a directory\n")
		if err := os.WriteFile(parentFile, parentBytes, 0o600); err != nil { // err: why parentFile could not be created; must be nil
			t.Fatalf("create parent file: %v", err)
		}
		// dest is the WriteFile path whose directory component is
		// parentFile. Format: parentFile plus a single leaf, for
		// example ".../not-a-dir/report.json". OpenRoot must refuse
		// that parent before a .<leaf>.tmp.* file is created.
		dest := filepath.Join(parentFile, "report.json")
		err := WriteFile(dest, report) // err: OpenRoot failure, or nil if the call wrongly succeeded
		if err == nil || !strings.Contains(err.Error(), "open directory") {
			t.Errorf("parent is a regular file: err=%v, want open directory", err)
		}
		// got is the bytes still at parentFile after the failed write.
		// readErr is why parentFile could not be read; must be nil.
		got, readErr := os.ReadFile(parentFile)
		if readErr != nil {
			t.Fatalf("ReadFile parent: %v", readErr)
		}
		if !bytes.Equal(got, parentBytes) {
			t.Errorf("parent file mutated:\n got %s\nwant %s", got, parentBytes)
		}
		if leftover := writeFileTemps(t, scratch, "report.json"); len(leftover) != 0 { // leftover: temp names in scratch; must be empty
			t.Errorf("leftover temp files after parent-is-file failure: %v", leftover)
		}
	})

	// destination contains dot-dot checks that a path with a ".."
	// element returns safeio.ErrRefused and does not write through
	// to the parent of the intended directory. Why: this refusal is
	// a string check in split, so it holds under any uid and does
	// not use chmod.
	// t is this subtest; it uses its own temporary directories.
	t.Run("destination contains dot-dot", func(t *testing.T) {
		// outer is the trusted parent of the write directory. If
		// WriteFile cleaned ".." instead of refusing it, the report
		// would be created here. Format: a t.TempDir path.
		outer := t.TempDir()
		// scratch is the intended destination directory, a child of
		// outer. Format: outer plus the leaf "scratch", for example
		// ".../scratch". WriteFile must not walk out of it.
		scratch := filepath.Join(outer, "scratch")
		if err := os.Mkdir(scratch, 0o700); err != nil { // err: why scratch could not be created; must be nil
			t.Fatalf("Mkdir scratch: %v", err)
		}
		// leaf is the destination base name chosen so a leaked
		// write into outer is obvious. Format: a plain file name
		// with no "..", for example "uid-indep-dotdot.json".
		leaf := "uid-indep-dotdot.json"
		// escaped is the raw destination path that still contains
		// a ".." element. Format: scratch + "/../" + leaf, built
		// without filepath.Join, because Join would clean "..".
		// Example: ".../scratch/../uid-indep-dotdot.json". It
		// exists so hasDotDot sees ".." and split returns
		// ErrRefused before OpenRoot or any temp create.
		escaped := scratch + string(filepath.Separator) + ".." + string(filepath.Separator) + leaf
		err := WriteFile(escaped, report) // err: must be ErrRefused from split, or nil if the path was wrongly accepted
		if !errors.Is(err, safeio.ErrRefused) {
			t.Errorf("destination contains ..: err=%v, want ErrRefused", err)
		}
		// leaked is where a cleaned ".." path would write. Format:
		// a path in outer named leaf, for example
		// ".../uid-indep-dotdot.json". It must not exist.
		// statErr is why lstat failed; must be os.ErrNotExist.
		leaked := filepath.Join(outer, leaf)
		if _, statErr := os.Lstat(leaked); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("dot-dot path wrote through to %q: %v", leaked, statErr)
		}
		if leftover := writeFileTemps(t, scratch, leaf); len(leftover) != 0 { // leftover: temps in scratch; must be empty
			t.Errorf("leftover temp files in scratch after dot-dot refusal: %v", leftover)
		}
		if leftover := writeFileTemps(t, outer, leaf); len(leftover) != 0 { // leftover: temps in outer; must be empty
			t.Errorf("leftover temp files in outer after dot-dot refusal: %v", leftover)
		}
	})

	// destination is a symlink checks that WriteFile returns
	// safeio.ErrRefused when the destination leaf is already a
	// symlink, for both an intra-directory target and a target
	// outside the destination directory, and that each target's
	// bytes are left unchanged. Why: refuseExisting uses Lstat, so
	// the refusal does not depend on directory mode bits or uid.
	// The first refuseExisting call returns before a temp is created.
	// t is this subtest, which runs the intra-dir and outside-dir cases.
	t.Run("destination is a symlink", func(t *testing.T) {
		// intra-dir target: the symlink and its target both live in
		// the same trusted directory. Why: a same-dir target must
		// still be refused; refusal is about the destination being
		// a symlink, not about the target escaping the directory.
		// t is the inner subtest.
		t.Run("intra-dir target", func(t *testing.T) {
			// scratch is the trusted directory that holds both the
			// symlink destination and its target file.
			scratch := t.TempDir()
			// targetPath is the regular file the symlink points at.
			// Format: a path inside scratch, for example
			// ".../inside.txt". It must keep its original bytes.
			targetPath := filepath.Join(scratch, "inside.txt")
			// targetBytes is the original content of targetPath.
			// Unit: bytes. Example: "intra-dir target\n". It exists
			// so the test can detect a write that followed the link.
			targetBytes := []byte("intra-dir target\n")
			if err := os.WriteFile(targetPath, targetBytes, 0o600); err != nil { // err: why the intra-dir target could not be created; must be nil
				t.Fatalf("create intra-dir target: %v", err)
			}
			// linkPath is the WriteFile destination, a symlink whose
			// target is the relative name "inside.txt" in the same
			// directory. Format: a path inside scratch, for example
			// ".../link-inside". It must remain a symlink.
			linkPath := filepath.Join(scratch, "link-inside")
			if err := os.Symlink("inside.txt", linkPath); err != nil { // err: why the intra-dir symlink could not be created; must be nil
				t.Fatalf("Symlink intra-dir: %v", err)
			}
			err := WriteFile(linkPath, report) // err: must be ErrRefused from refuseExisting, or nil if the symlink was overwritten
			if !errors.Is(err, safeio.ErrRefused) {
				t.Errorf("intra-dir symlink: err=%v, want ErrRefused", err)
			}
			// got is the bytes still at targetPath after the refusal.
			// readErr is why the target could not be read; must be nil.
			got, readErr := os.ReadFile(targetPath)
			if readErr != nil {
				t.Fatalf("ReadFile intra-dir target: %v", readErr)
			}
			if !bytes.Equal(got, targetBytes) {
				t.Errorf("intra-dir target mutated:\n got %s\nwant %s", got, targetBytes)
			}
			// st is the lstat of linkPath; it must still be a symlink.
			// statErr is why lstat failed; must be nil.
			st, statErr := os.Lstat(linkPath)
			if statErr != nil {
				t.Fatalf("Lstat intra-dir link: %v", statErr)
			}
			if st.Mode()&os.ModeSymlink == 0 {
				t.Errorf("intra-dir destination mode = %s, want symlink", st.Mode())
			}
			if leftover := writeFileTemps(t, scratch, "link-inside"); len(leftover) != 0 { // leftover: temps for the symlink leaf; must be empty
				t.Errorf("leftover temp files after intra-dir symlink refusal: %v", leftover)
			}
		})

		// outside-dir target: the symlink lives in the destination
		// directory but points at a file in a different temporary
		// directory. Why: WriteFile must not follow the link and
		// overwrite a file outside the trusted directory.
		// t is the inner subtest.
		t.Run("outside-dir target", func(t *testing.T) {
			// scratch is the trusted directory that holds the symlink.
			scratch := t.TempDir()
			// outside is a second temporary directory, not the
			// destination parent, that holds the escape target.
			outside := t.TempDir()
			// targetPath is the regular file outside scratch that
			// the symlink points at. Format: a path inside outside,
			// for example ".../secret.txt". It must keep its bytes.
			targetPath := filepath.Join(outside, "secret.txt")
			// targetBytes is the original content of targetPath.
			// Unit: bytes. Example: "outside-dir target\n". It
			// exists so the test can detect a write that escaped.
			targetBytes := []byte("outside-dir target\n")
			if err := os.WriteFile(targetPath, targetBytes, 0o600); err != nil { // err: why the outside-dir target could not be created; must be nil
				t.Fatalf("create outside-dir target: %v", err)
			}
			// linkPath is the WriteFile destination, a symlink whose
			// target is the absolute path of targetPath. Format: a
			// path inside scratch, for example ".../link-escape".
			linkPath := filepath.Join(scratch, "link-escape")
			if err := os.Symlink(targetPath, linkPath); err != nil { // err: why the outside-dir symlink could not be created; must be nil
				t.Fatalf("Symlink outside-dir: %v", err)
			}
			err := WriteFile(linkPath, report) // err: must be ErrRefused from refuseExisting, or nil if the escape target was overwritten
			if !errors.Is(err, safeio.ErrRefused) {
				t.Errorf("outside-dir symlink: err=%v, want ErrRefused", err)
			}
			// got is the bytes still at targetPath after the refusal.
			// readErr is why the target could not be read; must be nil.
			got, readErr := os.ReadFile(targetPath)
			if readErr != nil {
				t.Fatalf("ReadFile outside-dir target: %v", readErr)
			}
			if !bytes.Equal(got, targetBytes) {
				t.Errorf("outside-dir target mutated:\n got %s\nwant %s", got, targetBytes)
			}
			// st is the lstat of linkPath; it must still be a symlink.
			// statErr is why lstat failed; must be nil.
			st, statErr := os.Lstat(linkPath)
			if statErr != nil {
				t.Fatalf("Lstat outside-dir link: %v", statErr)
			}
			if st.Mode()&os.ModeSymlink == 0 {
				t.Errorf("outside-dir destination mode = %s, want symlink", st.Mode())
			}
			if leftover := writeFileTemps(t, scratch, "link-escape"); len(leftover) != 0 { // leftover: temps for the symlink leaf; must be empty
				t.Errorf("leftover temp files after outside-dir symlink refusal: %v", leftover)
			}
		})
	})

	// destination is an existing directory checks that WriteFile
	// returns safeio.ErrRefused when the destination leaf is already
	// a directory, and that no .<leaf>.tmp.* files remain. Why:
	// refuseExisting uses Lstat mode bits, not chmod, so the case
	// holds under any uid, including root. The existing directory
	// is refused on the first refuseExisting check, before a temp
	// is created; the leftover check also covers the pre-rename
	// re-check, which would clean up a temp if the directory were
	// first noticed after the temp write.
	// t is this subtest; it uses its own temporary directory.
	t.Run("destination is an existing directory", func(t *testing.T) {
		// scratch is the trusted parent of the directory used as
		// the WriteFile destination. Format: a t.TempDir path.
		scratch := t.TempDir()
		// destDir is an existing directory used as the destination
		// path. Format: a subdirectory of scratch, for example
		// ".../existing-dir". It must remain a directory, not be
		// replaced by a report file.
		destDir := filepath.Join(scratch, "existing-dir")
		if err := os.Mkdir(destDir, 0o700); err != nil { // err: why destDir could not be created; must be nil
			t.Fatalf("Mkdir destDir: %v", err)
		}
		err := WriteFile(destDir, report) // err: must be ErrRefused from refuseExisting, or nil if the directory was replaced
		if !errors.Is(err, safeio.ErrRefused) {
			t.Errorf("existing directory: err=%v, want ErrRefused", err)
		}
		// st is the lstat of destDir; it must still be a directory.
		// statErr is why lstat failed; must be nil.
		st, statErr := os.Lstat(destDir)
		if statErr != nil {
			t.Fatalf("Lstat destDir: %v", statErr)
		}
		if !st.IsDir() {
			t.Errorf("existing directory mode = %s, want directory", st.Mode())
		}
		if leftover := writeFileTemps(t, scratch, "existing-dir"); len(leftover) != 0 { // leftover: temps for the directory leaf; must be empty after pre-rename refusal or pre-create refusal
			t.Errorf("leftover temp files after existing-directory refusal: %v", leftover)
		}
	})
}

// writeFileTemps returns leftover safeio temp names for leaf in dir
// (prefix "."+leaf+".tmp."). A successful WriteFile must leave none;
// a failure after the temp is created must also remove it.
//
// t is the running test, used to fail if dir cannot be listed.
//
// dir is the directory to list. Format: an existing t.TempDir path,
// the same directory WriteFile opened with os.OpenRoot via safeio.
// Example: the path returned by t.TempDir().
//
// leaf is the destination base name, for example "report.json".
// The temp prefix is "." + leaf + ".tmp.".
//
// The result is the matching file names, or an empty slice when
// the atomic write cleaned up.
func writeFileTemps(t *testing.T, dir, leaf string) []string {
	t.Helper()
	// entries is dir's listing, including the dest file after a successful write.
	// err is why the listing failed; must be nil.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	// prefix is "."+leaf+".tmp." plus 16 hex characters. Example: ".report.json.tmp.".
	prefix := "." + leaf + ".tmp."
	// leftover collects names starting with prefix; empty when the write cleaned up.
	var leftover []string
	// e is one directory entry; the index is discarded (only the name is compared).
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			leftover = append(leftover, e.Name())
		}
	}
	return leftover
}
