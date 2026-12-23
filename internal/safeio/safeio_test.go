// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package safeio

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWriteFileOK(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.xml")
	data := []byte("<testsuite/>\n")
	if err := WriteFile(path, data); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Errorf("content = %q, want %q", got, data)
	}
	st, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		t.Fatalf("dest is not a regular file: %s", st.Mode())
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %04o, want 0600", st.Mode().Perm())
	}
	// overwrite an existing regular file
	if err := WriteFile(path, []byte("v2\n")); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "v2\n" {
		t.Errorf("overwrite = %q", got)
	}
}

func TestWriteFileRefusals(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()

	// A symlink whose target is inside the same dir, and one that escapes.
	inside := filepath.Join(dir, "inside.txt")
	if err := os.WriteFile(inside, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	escapeTarget := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(escapeTarget, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(inside, filepath.Join(dir, "link-inside")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(escapeTarget, filepath.Join(dir, "link-escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := mkfifo(fifo); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
	}{
		{name: "dotdot mid", path: dir + "/subdir/../out.xml"},
		{name: "dotdot prefix", path: dir + "/../out.xml"},
		{name: "dotdot as path", path: dir + "/.."},
		{name: "symlink inside", path: filepath.Join(dir, "link-inside")},
		{name: "symlink escape", path: filepath.Join(dir, "link-escape")},
		{name: "directory", path: filepath.Join(dir, "subdir")},
		{name: "fifo", path: fifo},
		{name: "empty", path: ""},
		{name: "dot", path: "."},
		{name: "slash", path: "/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := WriteFile(tc.path, []byte("data\n"))
			if err == nil {
				t.Fatalf("WriteFile(%q) succeeded, want refusal", tc.path)
			}
			if !errors.Is(err, ErrRefused) {
				t.Errorf("WriteFile(%q) = %v, want ErrRefused", tc.path, err)
			}
		})
	}

	// The escaped targets must be unchanged.
	if got, _ := os.ReadFile(escapeTarget); string(got) != "secret" {
		t.Errorf("escape target mutated: %q", got)
	}
	if got, _ := os.ReadFile(inside); string(got) != "ok" {
		t.Errorf("inside target mutated: %q", got)
	}
}

func TestWriteFileAbsoluteLeafRefused(t *testing.T) {
	// A leaf that is itself absolute cannot be used inside a root.
	// split() sees filepath.Base("/tmp/out.xml") as "out.xml", which is
	// fine; the absolute-escape case is a name like "/out.xml" as the
	// whole path's base ("/") — already covered — and a crafted leaf
	// containing a separator if we were called incorrectly.
	//
	// filepath.Join on Unix drops a prior dir when a later element is
	// absolute, so "root"+"/abs.xml" becomes "/abs.xml". We refuse
	// ".." already; here we pass a path whose base is absolute by
	// using a raw slash-only name after a volume-less root check:
	err := WriteFile(string(filepath.Separator), []byte("x"))
	if !errors.Is(err, ErrRefused) {
		t.Errorf("WriteFile(/) = %v, want ErrRefused", err)
	}
}

func TestWriteFileTooLarge(t *testing.T) {
	dir := t.TempDir()
	data := make([]byte, MaxWriteBytes+1)
	err := WriteFile(filepath.Join(dir, "big.xml"), data)
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v, want ErrTooLarge", err)
	}
}

func TestHasDotDot(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"out.xml", false},
		{"foo/bar.xml", false},
		{"foo/../bar.xml", true},
		{"../bar.xml", true},
		{"foo/bar/..", true},
		{"..hidden.xml", false},
		{"foo/..hidden/bar.xml", false},
		{"./out.xml", false},
	}
	for _, tc := range cases {
		if got := hasDotDot(tc.in); got != tc.want {
			t.Errorf("hasDotDot(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestWriteFileErrorPathsSanitize verifies that each reachable
// path-quoting site in WriteFile, split, and refuseExisting strips ESC
// (byte 0x1b, used here inside a CSI — Control Sequence Introducer —
// sequence) and other dropped control bytes from the returned error
// text, while errors.Is still matches the original sentinel and
// errors.As still finds a wrapped *os.PathError. This matters because
// report and terminal logs must not carry untrusted control sequences,
// and callers still have to distinguish a refused path from a missing
// parent directory or another OS failure. Every row also checks that
// no raw newline or tab survives: a wrapped *os.PathError prints its
// Path without quotes, so a newline there would split one log line
// into two and let a caller-supplied name forge the second line. The
// OpenRoot row also checks that the newline shows up as the visible
// escape `\n` rather than vanishing, so two different paths do not
// display the same. Rows
// whose sentinel is an OS error also check that the error does not
// match ErrRefused, so a missing parent is never mistaken for a
// refusal. The create, write, fsync, close, and rename wraps are
// covered by TestWriteFileFaultSitesSanitize. The absolute-or-multi-element-leaf
// branch in split is also sanitized but is unreachable on Unix and is
// not in the table.
//
// t is the Go test harness used to create scratch fixtures and report
// assertion failures.
func TestWriteFileErrorPathsSanitize(t *testing.T) {
	// dir is the trusted scratch parent that holds WriteFile fixtures
	// for this test. Format: an absolute directory from t.TempDir, for
	// example "/tmp/TestWriteFileErrorPathsSanitize123". It exists so
	// each case can build a destination under a real, writable root
	// without touching the rest of the workspace.
	dir := t.TempDir()

	// symlinkLeaf is a dangling symlink name that contains a CSI
	// sequence, so refuseExisting's symlink error quotes a leaf with
	// ESC until the path is sanitized. Format: a single path element,
	// for example "link" + ESC + "[31m" + "Out".
	symlinkLeaf := "link\x1b[31mOut"
	if err := os.Symlink("missing-target", filepath.Join(dir, symlinkLeaf)); err != nil { // err: fixture symlink error; must be nil.
		t.Fatalf("symlink fixture: %v", err)
	}

	// dirLeaf is a directory name that contains a CSI sequence, so
	// refuseExisting's non-regular-file error quotes a leaf with ESC
	// until the path is sanitized. Format: a single path element, for
	// example "subdir" + ESC + "[31m" + "X".
	dirLeaf := "subdir\x1b[31mX"
	if err := os.Mkdir(filepath.Join(dir, dirLeaf), 0o700); err != nil { // err: fixture mkdir error; must be nil.
		t.Fatalf("directory fixture: %v", err)
	}

	// longLeaf is a single path element longer than the Linux NAME_MAX
	// limit of 255 bytes and also contains a CSI sequence, so
	// refuseExisting's Lstat error is ENAMETOOLONG and the wrapped
	// *os.PathError Path includes ESC until it is sanitized. Unit:
	// bytes in the leaf name. Length: 265 bytes (200 'a's, a 5-byte
	// CSI sequence, then 60 'b's). It exists to reach the Lstat error
	// branch without relying on a missing file (which would return
	// os.ErrNotExist and be treated as success).
	longLeaf := strings.Repeat("a", 200) + "\x1b[31m" + strings.Repeat("b", 60)

	// nulLeaf is a single path element that contains a NUL byte and a
	// CSI sequence, so Lstat fails with syscall.EINVAL and both the
	// quoted leaf and the wrapped Path carry those control bytes until
	// they are sanitized. Format: "foo" + NUL + CSI + "bar.xml".
	nulLeaf := "foo\x00\x1b[31mbar.xml"

	// payload is a short regular-file body passed to every WriteFile
	// call in this table. Unit: bytes. Length: 5. The content is
	// irrelevant because every case must fail before a successful
	// write; it exists only to satisfy the WriteFile signature.
	payload := []byte("data\n")

	// cases lists one row per reachable WriteFile error site that
	// interpolates a path into the message. The absolute-or-multi-
	// element-leaf branch in split is not included because on Unix,
	// filepath.Base after Clean is "/" only when the earlier "not a
	// regular file path" branch already returned.
	cases := []struct {
		// name identifies the error site this row is meant to hit, so
		// a failure points at that site rather than at a generic path.
		name string
		// path is the WriteFile destination that triggers this row's
		// error site. Format: an absolute path under dir, or dir plus
		// a raw suffix that must not be cleaned by filepath.Join (so
		// ".." and trailing "." survive). Valid values include a CSI
		// sequence, and for the EINVAL row a NUL byte. Example:
		// dir + "/a\x1b[31m/../out.xml". It exists so the error
		// message is forced to mention untrusted text.
		path string
		// wantSentinel is the error value that errors.Is must still
		// match after path text is sanitized. Valid values: ErrRefused
		// for split and refuseExisting refusals, os.ErrNotExist for a
		// missing parent directory, syscall.EINVAL for a NUL leaf, and
		// syscall.ENAMETOOLONG for an over-long leaf.
		wantSentinel error
		// wantQuoted is a substring that must appear in the error text
		// only after CSI and other dropped controls have been removed,
		// and a newline has been rewritten as the two characters `\n`,
		// proving the cleaned path is still visible. Format: a
		// contiguous fragment such as "a/../out.xml", "linkOut", or
		// `miss\ning`.
		// It exists so a test that only looked for a raw ESC rune
		// would not pass on a %q-quoted leak, where ESC is rendered
		// as the four characters "\" "x" "1" "b".
		wantQuoted string
		// checkPathError is true when this site wraps an *os.PathError
		// (OpenRoot or Lstat failure) that must remain findable with
		// errors.As and whose Path field must also be sanitized. It is
		// false for pure ErrRefused messages that quote the path but
		// do not wrap an OS error.
		checkPathError bool
	}{
		{
			name:           "split refuses a path that contains CSI and ..",
			path:           dir + "/a\x1b[31m/../out.xml",
			wantSentinel:   ErrRefused,
			wantQuoted:     "a/../out.xml",
			checkPathError: false,
		},
		{
			name:           "split refuses a trailing-dot path that contains CSI",
			path:           dir + "/foo\x1b[31m/.",
			wantSentinel:   ErrRefused,
			wantQuoted:     "foo/.",
			checkPathError: false,
		},
		{
			name:           "OpenRoot failure on a missing parent drops CSI and escapes the newline",
			path:           dir + "/miss\x1b[31m\ning/out.xml",
			wantSentinel:   os.ErrNotExist,
			wantQuoted:     `miss\ning`,
			checkPathError: true,
		},
		{
			name:           "refuseExisting refuses a symlink whose name contains CSI",
			path:           filepath.Join(dir, symlinkLeaf),
			wantSentinel:   ErrRefused,
			wantQuoted:     "linkOut",
			checkPathError: false,
		},
		{
			name:           "refuseExisting refuses a directory leaf whose name contains CSI",
			path:           filepath.Join(dir, dirLeaf),
			wantSentinel:   ErrRefused,
			wantQuoted:     "subdirX",
			checkPathError: false,
		},
		{
			name:           "Lstat EINVAL on a NUL and CSI leaf still sanitizes the path",
			path:           filepath.Join(dir, nulLeaf),
			wantSentinel:   syscall.EINVAL,
			wantQuoted:     "foobar.xml",
			checkPathError: true,
		},
		{
			name:           "Lstat ENAMETOOLONG on a CSI leaf still sanitizes the path",
			path:           filepath.Join(dir, longLeaf),
			wantSentinel:   syscall.ENAMETOOLONG,
			wantQuoted:     "aaabbb",
			checkPathError: true,
		},
	}

	// tc is one error-site row in the table.
	for _, tc := range cases {
		// t is the subtest harness running this table row.
		t.Run(tc.name, func(t *testing.T) {
			// err is the WriteFile failure that must wrap wantSentinel
			// and must not carry unsanitized path text.
			err := WriteFile(tc.path, payload)
			if err == nil {
				t.Fatalf("WriteFile(%q) succeeded, want an error", tc.path)
			}
			if !errors.Is(err, tc.wantSentinel) {
				t.Errorf("WriteFile err = %v, want errors.Is match for %v", err, tc.wantSentinel)
			}
			if tc.wantSentinel != ErrRefused && errors.Is(err, ErrRefused) {
				t.Errorf("WriteFile err = %v, an OS failure must not match ErrRefused", err)
			}
			// got is the printed error text inspected for leaked
			// controls and for the sanitized path fragment.
			got := err.Error()
			if strings.ContainsAny(got, "\x1b\x00\n\t") {
				t.Errorf("error text leaked a raw control byte: %q", got)
			}
			if strings.Contains(got, `\x1b`) || strings.Contains(got, `\x00`) {
				t.Errorf("error text leaked a quoted control escape: %q", got)
			}
			if !strings.Contains(got, tc.wantQuoted) {
				t.Errorf("error text %q does not contain sanitized fragment %q", got, tc.wantQuoted)
			}
			if tc.checkPathError {
				// pe is the wrapped *os.PathError whose Path must be
				// sanitized while Op and Err stay intact for errors.As
				// and errors.Is.
				var pe *os.PathError
				if !errors.As(err, &pe) {
					t.Errorf("errors.As(*os.PathError) failed for %v", err)
				} else if strings.ContainsRune(pe.Path, 0x1b) || strings.ContainsRune(pe.Path, 0) {
					t.Errorf("PathError.Path leaked a control byte: %q", pe.Path)
				}
			}
		})
	}
}

// TestWriteFileFaultSitesSanitize verifies the five WriteFile error
// sites that wrap an os error after the destination checks pass:
// create temp, write, fsync, close, and rename. Each row uses a leaf
// that contains a CSI sequence and a newline (the seam rows also a
// tab), so the wrapped *os.PathError or *os.LinkError carries raw
// control bytes until cleanFSErr and displayPath clean it: the CSI
// sequence is removed, and the newline and tab become the visible
// escapes `\n` and `\t`. This matters because those wrapped errors
// print their path fields without quotes; an unsanitized newline would
// let a caller-supplied name forge a log line, and a deleted one would
// make two different names display the same. The create row needs no seam: on Linux a 240-byte leaf passes
// the Lstat check (NAME_MAX is 255 bytes), but the temp name adds 22
// bytes and fails with ENAMETOOLONG. The other four rows replace one
// unexported operation variable (fileWrite, fileSync, fileClose, or
// rootRename) with a fake that fails the way the real call would. The
// variables are unsynchronized package state, so this test must not
// call t.Parallel; each subtest restores the real operations with
// t.Cleanup. Every row also checks that the error does not match
// ErrRefused, that the temp file was removed, and that the
// destination was never created.
//
// t is the Go test harness used to create scratch directories and
// report assertion failures.
func TestWriteFileFaultSitesSanitize(t *testing.T) {
	// leaf is the destination name for the seam rows: a CSI sequence,
	// a newline, and a tab inside an otherwise ordinary file name.
	// Format: a single path element, "out" + ESC + "[31m" + LF + TAB +
	// "X.xml". Once sanitized it reads `out\n\tX.xml`: the CSI sequence
	// is gone and the newline and tab are visible two-character escapes.
	leaf := "out\x1b[31m\n\tX.xml"

	// longLeaf is the destination name for the create row. Unit:
	// bytes. Length: 240 (the letter c, a 6-byte CSI-plus-newline run,
	// then 233 more c's). It fits NAME_MAX, so refuseExisting sees a
	// free name, but the temp name "." + leaf + ".tmp." + 16 hex digits
	// is 262 bytes, so OpenFile fails with ENAMETOOLONG.
	longLeaf := "c\x1b[31m\n" + strings.Repeat("c", 233)

	// eio is the errno every PathError fake reports. It exists so the
	// row can prove errors.Is still reaches the original errno after
	// cleanFSErr rebuilds the error.
	eio := syscall.EIO

	// cases lists one row per WriteFile os-error wrap site.
	cases := []struct {
		// name identifies the wrap site this row reaches.
		name string
		// leaf is the destination file name created under a fresh
		// scratch directory. It must contain a CSI sequence and a
		// newline so leaks are visible.
		leaf string
		// install swaps in the failing fake for this row's operation,
		// or is nil when the real filesystem produces the failure.
		install func()
		// wantPrefix is the WriteFile wrap text that must start the
		// error, proving the intended site returned it. Example:
		// "safeio: fsync: ".
		wantPrefix string
		// wantSentinel is the errno that errors.Is must still match.
		wantSentinel error
		// wantFragment is the sanitized leaf text that must still be
		// visible in the error, with newline and tab shown as the
		// escapes `\n` and `\t`. Example: `out\n\tX.xml`.
		wantFragment string
	}{
		{"create temp fails with ENAMETOOLONG", longLeaf, nil,
			"safeio: create temp: ", syscall.ENAMETOOLONG, `c\ncccc`},
		{"write fails", leaf, func() {
			fileWrite = func(f *os.File, _ []byte) (int, error) {
				return 0, &os.PathError{Op: "write", Path: f.Name(), Err: eio}
			}
		}, "safeio: write: ", eio, `out\n\tX.xml`},
		{"fsync fails", leaf, func() {
			fileSync = func(f *os.File) error { return &os.PathError{Op: "sync", Path: f.Name(), Err: eio} }
		}, "safeio: fsync: ", eio, `out\n\tX.xml`},
		{"close fails", leaf, func() {
			fileClose = func(f *os.File) error { return &os.PathError{Op: "close", Path: f.Name(), Err: eio} }
		}, "safeio: close: ", eio, `out\n\tX.xml`},
		{"rename fails", leaf, func() {
			rootRename = func(_ *os.Root, oldname, newname string) error {
				return &os.LinkError{Op: "rename", Old: oldname, New: newname, Err: syscall.EXDEV}
			}
		}, "safeio: rename: ", syscall.EXDEV, `out\n\tX.xml`},
	}

	// tc is one wrap-site row in the table.
	for _, tc := range cases {
		// t is the subtest harness running this table row.
		t.Run(tc.name, func(t *testing.T) {
			// w, s, c, and r hold the real operations so t.Cleanup
			// can put them back after this row's fake runs.
			w, s, c, r := fileWrite, fileSync, fileClose, rootRename
			t.Cleanup(func() { fileWrite, fileSync, fileClose, rootRename = w, s, c, r })
			if tc.install != nil {
				tc.install()
			}
			// dir is this row's empty scratch root, so any leftover
			// temp file or destination shows up in its listing.
			dir := t.TempDir()
			// err is the WriteFile failure under test.
			err := WriteFile(filepath.Join(dir, tc.leaf), []byte("data\n"))
			if !errors.Is(err, tc.wantSentinel) || errors.Is(err, ErrRefused) {
				t.Fatalf("WriteFile err = %v, want %v and not ErrRefused", err, tc.wantSentinel)
			}
			// got is the printed error text checked for leaks.
			got := err.Error()
			if !strings.HasPrefix(got, tc.wantPrefix) || !strings.Contains(got, tc.wantFragment) {
				t.Errorf("error text %q, want prefix %q and fragment %q", got, tc.wantPrefix, tc.wantFragment)
			}
			if strings.ContainsAny(got, "\x1b\n\t") || strings.Contains(got, `\x1b`) {
				t.Errorf("error text leaked a control byte: %q", got)
			}
			// pe and le are the wrapped os errors whose path fields
			// must be clean; exactly one of them is present per row.
			var pe *os.PathError
			var le *os.LinkError
			switch {
			case errors.As(err, &pe):
				if strings.ContainsAny(pe.Path, "\x1b\n\t") {
					t.Errorf("PathError.Path leaked a control byte: %q", pe.Path)
				}
			case errors.As(err, &le):
				if strings.ContainsAny(le.Old+le.New, "\x1b\n\t") {
					t.Errorf("LinkError Old/New leaked a control byte: %q %q", le.Old, le.New)
				}
			default:
				t.Errorf("err %v wraps neither *os.PathError nor *os.LinkError", err)
			}
			// left is what remains in dir; it must be empty because
			// the temp file is removed and the rename never happened.
			left, rerr := os.ReadDir(dir) // rerr: listing error; must be nil.
			if rerr != nil || len(left) != 0 {
				t.Errorf("dir after failure = %v (err %v), want empty", left, rerr)
			}
		})
	}
}

// TestReadFileOK verifies that ReadFile reads regular files inside rootDir,
// including nested paths, a skipped non-final "." segment ("./args.json"),
// and files whose byte length exactly equals maxBytes or zero. This matters
// because scenario includes and argument files must
// succeed up to the configured cap without truncating valid payloads.
//
// t is the Go test harness used to create scratch directories and report
// assertion failures.
func TestReadFileOK(t *testing.T) {
	// rootDir is the trusted scratch workspace root created for this test.
	// Valid values: an existing directory path from t.TempDir.
	rootDir := t.TempDir()
	// topName is a valid top-level relative filename in rootDir.
	// Example: "args.json".
	topName := "args.json"
	// topPayload is the exact JSON content written to topName; length is 10 bytes.
	topPayload := []byte(`{"ok":123}`)
	if err := os.WriteFile(filepath.Join(rootDir, topName), topPayload, 0o600); err != nil { // err: fixture setup error; must be nil.
		t.Fatalf("write top fixture: %v", err)
	}

	// subDir is a nested subdirectory inside rootDir used to verify multi-segment paths.
	subDir := filepath.Join(rootDir, "nested", "dir")
	if err := os.MkdirAll(subDir, 0o700); err != nil { // err: fixture mkdir error; must be nil.
		t.Fatalf("mkdir nested fixture: %v", err)
	}
	// nestedRel is the relative path to the nested fixture inside rootDir.
	nestedRel := filepath.ToSlash(filepath.Join("nested", "dir", "item.json"))
	// nestedPayload is the expected content of nestedRel; length is 5 bytes.
	nestedPayload := []byte("hello")
	if err := os.WriteFile(filepath.Join(subDir, "item.json"), nestedPayload, 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write nested fixture: %v", err)
	}

	// emptyName is a zero-byte regular file used to verify empty payloads and maxBytes == 0.
	emptyName := "empty.json"
	if err := os.WriteFile(filepath.Join(rootDir, emptyName), nil, 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write empty fixture: %v", err)
	}

	// cases lists valid relative reads and exact boundary limits (Table-driven test).
	cases := []struct {
		// name describes the read scenario as a short phrase.
		name string
		// relPath is the relative path passed to ReadFile.
		relPath string
		// maxBytes is the maximum byte count permitted for the read. Unit: bytes.
		maxBytes int64
		// want is the exact byte slice expected back from ReadFile.
		want []byte
	}{
		{name: "top-level regular file within limit", relPath: topName, maxBytes: 64, want: topPayload},
		{name: "skipped non-final dot segment", relPath: "./" + topName, maxBytes: 64, want: topPayload},
		{name: "top-level regular file at exact maxBytes boundary", relPath: topName, maxBytes: int64(len(topPayload)), want: topPayload},
		{name: "nested regular file at exact maxBytes boundary", relPath: nestedRel, maxBytes: int64(len(nestedPayload)), want: nestedPayload},
		{name: "empty regular file with zero maxBytes", relPath: emptyName, maxBytes: 0, want: nil},
		{name: "top-level regular file with MaxInt64 cap", relPath: topName, maxBytes: math.MaxInt64, want: topPayload},
	}

	// tc is one table row describing an expected-valid ReadFile call.
	for _, tc := range cases {
		// t is the subtest harness running this table row.
		t.Run(tc.name, func(t *testing.T) {
			// got holds the bytes returned by ReadFile; err must be nil for valid reads.
			got, err := ReadFile(rootDir, tc.relPath, tc.maxBytes)
			if err != nil {
				t.Fatalf("ReadFile(%q, %d) unexpected error: %v", tc.relPath, tc.maxBytes, err)
			}
			if string(got) != string(tc.want) {
				t.Errorf("ReadFile(%q, %d) = %q, want %q", tc.relPath, tc.maxBytes, got, tc.want)
			}
		})
	}
}

// TestReadFileRefusals verifies that ReadFile fails closed with ErrRefused on
// empty paths, ".", ".." segments, absolute paths, a leading "-" on any
// cleaned path segment (including "./-flag.json", "sub/-flag.json",
// "a/b/-c", and "a/-b/c"), inside/outside/dangling/directory symlinks,
// directories, FIFOs,
// and negative bounds. This matters because untrusted include paths must not
// escape the workspace, follow symlinks, hang on special files, or look like
// CLI flags.
//
// t is the Go test harness used to construct fixtures and report failures.
func TestReadFileRefusals(t *testing.T) {
	// rootDir is the confined workspace root directory for all refusal cases.
	rootDir := t.TempDir()
	// outsideDir is a separate directory outside rootDir for escape symlink targets.
	outsideDir := t.TempDir()

	// insideFile is a real regular file inside rootDir targeted by an inside symlink.
	insideFile := filepath.Join(rootDir, "inside.json")
	if err := os.WriteFile(insideFile, []byte(`{"inside":true}`), 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write inside fixture: %v", err)
	}
	// outsideFile is a real regular file outside rootDir targeted by an outside symlink.
	outsideFile := filepath.Join(outsideDir, "secret.json")
	if err := os.WriteFile(outsideFile, []byte(`{"secret":true}`), 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write outside fixture: %v", err)
	}
	// dashFile is a real regular file whose name starts with "-" to prove refusal is lexical, not ENOENT.
	dashFile := filepath.Join(rootDir, "-flag.json")
	if err := os.WriteFile(dashFile, []byte(`{"flag":true}`), 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write dash fixture: %v", err)
	}
	// subDir is a real subdirectory inside rootDir used for directory and intermediate-path tests.
	subDir := filepath.Join(rootDir, "sub")
	if err := os.Mkdir(subDir, 0o700); err != nil { // err: fixture mkdir error; must be nil.
		t.Fatalf("mkdir sub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "leaf.json"), []byte(`{}`), 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write sub leaf: %v", err)
	}

	if err := os.Symlink(insideFile, filepath.Join(rootDir, "link-inside.json")); err != nil { // err: symlink setup error; must be nil.
		t.Fatalf("symlink inside: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(rootDir, "link-outside.json")); err != nil { // err: symlink setup error; must be nil.
		t.Fatalf("symlink outside: %v", err)
	}
	if err := os.Symlink(filepath.Join(rootDir, "missing-target.json"), filepath.Join(rootDir, "link-dangling.json")); err != nil { // err: symlink setup error; must be nil.
		t.Fatalf("symlink dangling: %v", err)
	}
	if err := os.Symlink(subDir, filepath.Join(rootDir, "link-dir")); err != nil { // err: symlink setup error; must be nil.
		t.Fatalf("symlink dir: %v", err)
	}
	// fifoName is the filename of a named pipe (FIFO) in rootDir to test non-regular file refusal without blocking.
	fifoName := "pipe.fifo"
	if err := mkfifo(filepath.Join(rootDir, fifoName)); err != nil { // err: mkfifo setup error; must be nil.
		t.Fatalf("mkfifo: %v", err)
	}

	// cases lists every unsafe input that must return ErrRefused.
	cases := []struct {
		// name describes the invalid path or bound being tested.
		name string
		// root is the root directory argument passed to ReadFile.
		root string
		// relPath is the relative path argument passed to ReadFile.
		relPath string
		// maxBytes is the byte cap passed to ReadFile. Unit: bytes.
		maxBytes int64
	}{
		{name: "empty path", root: rootDir, relPath: "", maxBytes: 1024},
		{name: "dot path", root: rootDir, relPath: ".", maxBytes: 1024},
		{name: "subdir dot path", root: rootDir, relPath: "sub/.", maxBytes: 1024},
		{name: "trailing slash directory path", root: rootDir, relPath: "sub/", maxBytes: 1024},
		{name: "empty interior path segment", root: rootDir, relPath: "sub//leaf.json", maxBytes: 1024},
		{name: "dot-dot alone", root: rootDir, relPath: "..", maxBytes: 1024},
		{name: "dot-dot prefix", root: rootDir, relPath: "../outside.json", maxBytes: 1024},
		{name: "dot-dot middle", root: rootDir, relPath: "sub/../inside.json", maxBytes: 1024},
		{name: "dot-dot suffix", root: rootDir, relPath: "sub/..", maxBytes: 1024},
		{name: "absolute unix path", root: rootDir, relPath: "/etc/passwd", maxBytes: 1024},
		{name: "absolute path pointing inside root", root: rootDir, relPath: insideFile, maxBytes: 1024},
		{name: "leading single dash", root: rootDir, relPath: "-flag.json", maxBytes: 1024},
		{name: "leading double dash", root: rootDir, relPath: "--help", maxBytes: 1024},
		{name: "bare dash", root: rootDir, relPath: "-", maxBytes: 1024},
		{name: "dot-slash leading dash segment", root: rootDir, relPath: "./-flag.json", maxBytes: 1024},
		{name: "nested leading dash segment", root: rootDir, relPath: "sub/-flag.json", maxBytes: 1024},
		{name: "nested leading dash bare segment", root: rootDir, relPath: "a/b/-c", maxBytes: 1024},
		{name: "intermediate leading dash segment", root: rootDir, relPath: "a/-b/c", maxBytes: 1024},
		{name: "inside symlink", root: rootDir, relPath: "link-inside.json", maxBytes: 1024},
		{name: "outside symlink", root: rootDir, relPath: "link-outside.json", maxBytes: 1024},
		{name: "dangling symlink", root: rootDir, relPath: "link-dangling.json", maxBytes: 1024},
		{name: "intermediate directory symlink", root: rootDir, relPath: "link-dir/leaf.json", maxBytes: 1024},
		{name: "intermediate regular file segment", root: rootDir, relPath: "inside.json/child.json", maxBytes: 1024},
		{name: "directory", root: rootDir, relPath: "sub", maxBytes: 1024},
		{name: "fifo special file", root: rootDir, relPath: fifoName, maxBytes: 1024},
		{name: "empty rootDir", root: "", relPath: "inside.json", maxBytes: 1024},
		{name: "negative maxBytes", root: rootDir, relPath: "inside.json", maxBytes: -1},
		{name: "NUL byte in path", root: rootDir, relPath: "a\x00b.json", maxBytes: 1024},
		{name: "leading backslash", root: rootDir, relPath: "\\outside.json", maxBytes: 1024},
		{name: "leading dash with CSI sequence", root: rootDir, relPath: "-\x1b[31mflag.json", maxBytes: 1024},
	}

	// tc is one refusal case in the table.
	for _, tc := range cases {
		// t is the subtest harness running this table row.
		t.Run(tc.name, func(t *testing.T) {
			// data must be nil on refusal; err must wrap ErrRefused.
			data, err := ReadFile(tc.root, tc.relPath, tc.maxBytes)
			if !errors.Is(err, ErrRefused) {
				t.Errorf("ReadFile(%q, %q, %d) err = %v, want ErrRefused", tc.root, tc.relPath, tc.maxBytes, err)
			}
			if data != nil {
				t.Errorf("ReadFile(%q, %q, %d) returned non-nil data on refusal: %q", tc.root, tc.relPath, tc.maxBytes, data)
			}
			// CSI-bearing names must not leak ESC into error text after sanitize.String.
			if strings.ContainsRune(tc.relPath, 0x1b) {
				got := err.Error() // got is the printed error; ESC must be absent, "-flag.json" present.
				if strings.ContainsRune(got, 0x1b) || !strings.Contains(got, `"-flag.json"`) {
					t.Errorf("error text %q leaked a control sequence or dropped the sanitized path", got)
				}
			}
		})
	}
}

// TestReadFileSizeBounds verifies that ReadFile enforces maxBytes at the exact
// maxBytes vs maxBytes+1 boundary, returning ErrTooLarge when exceeded without
// returning partial payloads. This matters because unbounded @file.json reads
// could exhaust memory.
//
// t is the Go test harness used to create files and report assertion failures.
func TestReadFileSizeBounds(t *testing.T) {
	// rootDir is the workspace root holding the size-boundary test files.
	rootDir := t.TempDir()
	// limit is the byte cap used to test exact vs +1 boundaries. Unit: bytes.
	const limit int64 = 16
	// exactPayload has length equal to limit (16 bytes) and must succeed.
	exactPayload := []byte("0123456789abcdef")
	// overPayload has length limit+1 (17 bytes) and must fail with ErrTooLarge.
	overPayload := []byte("0123456789abcdefX")
	// oneBytePayload has length 1 byte to verify maxBytes == 0 rejects non-empty files.
	oneBytePayload := []byte("x")

	if err := os.WriteFile(filepath.Join(rootDir, "exact.json"), exactPayload, 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write exact fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "over.json"), overPayload, 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write over fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "one.json"), oneBytePayload, 0o600); err != nil { // err: fixture write error; must be nil.
		t.Fatalf("write one-byte fixture: %v", err)
	}

	// cases tests exact limit acceptance and limit+1 / zero-limit rejection.
	cases := []struct {
		// name describes the size-boundary case.
		name string
		// relPath is the fixture filename in rootDir.
		relPath string
		// maxBytes is the byte cap for this subtest. Unit: bytes.
		maxBytes int64
		// wantTooLarge is true when ErrTooLarge is expected instead of success.
		wantTooLarge bool
		// want is the expected byte slice when wantTooLarge is false.
		want []byte
	}{
		{name: "exact maxBytes succeeds", relPath: "exact.json", maxBytes: limit, wantTooLarge: false, want: exactPayload},
		{name: "maxBytes plus one returns ErrTooLarge", relPath: "over.json", maxBytes: limit, wantTooLarge: true},
		{name: "one byte exceeds zero maxBytes", relPath: "one.json", maxBytes: 0, wantTooLarge: true},
	}

	// tc is one boundary row in the table.
	for _, tc := range cases {
		// t is the subtest harness running this table row.
		t.Run(tc.name, func(t *testing.T) {
			// got receives the file bytes when within limit; err is ErrTooLarge when over limit.
			got, err := ReadFile(rootDir, tc.relPath, tc.maxBytes)
			if tc.wantTooLarge {
				if !errors.Is(err, ErrTooLarge) {
					t.Errorf("ReadFile(%q, %d) err = %v, want ErrTooLarge", tc.relPath, tc.maxBytes, err)
				}
				if got != nil {
					t.Errorf("ReadFile(%q, %d) returned non-nil data on ErrTooLarge: %q", tc.relPath, tc.maxBytes, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadFile(%q, %d) unexpected error: %v", tc.relPath, tc.maxBytes, err)
			}
			if string(got) != string(tc.want) {
				t.Errorf("ReadFile(%q, %d) = %q, want %q", tc.relPath, tc.maxBytes, got, tc.want)
			}
		})
	}
}

// TestReadFileNotExist verifies that a genuinely missing regular file inside
// an existing rootDir returns os.ErrNotExist rather than ErrRefused, and
// that a missing name containing a CSI sequence does not put ESC into
// the error text. This matters because callers distinguish missing files
// from refused unsafe paths, and error text must not carry unsanitized
// untrusted names (including inside a wrapped *os.PathError).
//
// t is the Go test harness used to create the scratch rootDir.
func TestReadFileNotExist(t *testing.T) {
	// rootDir is an empty scratch workspace root with no files in it.
	rootDir := t.TempDir()
	// relPath is a missing name under rootDir. "missing.json" is a
	// plain leaf; "sub\x1b[31m.json" passes every lexical check so the
	// Lstat PathError is the error being sanitized.
	for _, relPath := range []string{"missing.json", "sub\x1b[31m.json"} {
		// data must be nil; err must unwrap to os.ErrNotExist and not ErrRefused.
		data, err := ReadFile(rootDir, relPath, 64)
		if !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrRefused) || data != nil {
			t.Errorf("ReadFile(%q) data=%q err=%v, want nil data and os.ErrNotExist", relPath, data, err)
		}
		if err != nil && strings.ContainsRune(relPath, 0x1b) && strings.ContainsRune(err.Error(), 0x1b) {
			t.Errorf("error text %q leaked a control sequence", err.Error())
		}
	}
}

// TestReadBoundedStopsAtLimit verifies that readBounded returns ErrTooLarge
// after reading at most maxBytes+1 bytes rather than draining an arbitrarily
// large stream. This matters because Stat sizes can race or report zero on
// special filesystems, so the reader itself must enforce the memory cap.
//
// t is the Go test harness used to report assertion failures.
func TestReadBoundedStopsAtLimit(t *testing.T) {
	// maxBytes is the test cap passed to readBounded. Unit: bytes.
	const maxBytes int64 = 16
	// totalBytes is larger than maxBytes+1 and smaller than the OS pipe buffer
	// so writing it into w completes synchronously without blocking. Unit: bytes.
	const totalBytes = 4096

	// r is the read end of the pipe passed to readBounded; w is the write end
	// filled with totalBytes of test payload; err must be nil.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	// Close both ends on cleanup; errors are ignored because w is closed
	// explicitly below and r is only for test cleanup.
	defer func() {
		_ = r.Close()
		_ = w.Close()
	}()

	// payload is totalBytes of 'a' written to the pipe so readBounded sees an
	// oversized stream whose Stat size is zero.
	payload := make([]byte, totalBytes)
	// i is the byte index in payload used to fill every element with 'a'.
	for i := range payload {
		payload[i] = 'a'
	}
	if _, err := w.Write(payload); err != nil { // err: pipe write failure; must be nil.
		t.Fatalf("pipe write: %v", err)
	}
	if err := w.Close(); err != nil { // err: pipe close failure; must be nil so EOF follows totalBytes.
		t.Fatalf("pipe close: %v", err)
	}

	// got must be nil when readBounded refuses the oversized stream; readErr
	// must wrap ErrTooLarge.
	got, readErr := readBounded(r, "pipe.json", maxBytes)
	if !errors.Is(readErr, ErrTooLarge) {
		t.Fatalf("readBounded err = %v, want ErrTooLarge", readErr)
	}
	if got != nil {
		t.Fatalf("readBounded returned non-nil data on ErrTooLarge: %q", got)
	}

	// tail checks that unread bytes remain in the pipe, proving readBounded
	// stopped at maxBytes+1 instead of draining all totalBytes.
	var tail [1]byte
	// n is the byte count read after readBounded returned (must be 1); tailErr
	// must be nil because totalBytes - (maxBytes+1) bytes remain buffered.
	n, tailErr := r.Read(tail[:])
	if tailErr != nil || n != 1 {
		t.Errorf("expected unread bytes remaining in pipe after bounded stop, got n=%d err=%v", n, tailErr)
	}
}

// TestWriteFileRefusesSwapAfterTempWrite verifies that WriteFile returns
// ErrRefused and leaves no leftover .<leaf>.tmp.* files when a symlink
// or a non-regular file is planted at the destination after the
// temporary file has been written, synced, and closed, and before the
// rename. This matters because that gap is a time-of-check/time-of-use
// window: the first refuseExisting check can pass while the name is
// free, and a racing process can plant a symlink or directory before
// the rename. The second refuseExisting must still refuse, the deferred
// Remove must delete the temp file, and the planted name must not be
// replaced by the payload. Existing refusal tests plant the bad
// destination before WriteFile starts, so they only exercise the first
// check and cannot reach this branch.
//
// The test is table-driven (table-driven test: cases are rows in a
// table; one loop runs them) and uses the unexported afterTempWrite
// hook. The hook is nil by default and nil in production. It is
// unsynchronized, so this test must not call t.Parallel and must not
// run in parallel with other tests that assign the hook. Each subtest
// assigns it and restores nil with t.Cleanup so later tests in this
// package see the production value.
//
// t is the Go test harness used to create scratch directories, install
// the hook, and report assertion failures.
func TestWriteFileRefusesSwapAfterTempWrite(t *testing.T) {
	// payload is the body WriteFile would rename into place if the
	// second refusal did not run. Unit: bytes. Length: 5. It must
	// never appear as the contents of the destination or of the
	// symlink target. It exists so a failed refusal would be visible
	// as a regular file containing this exact text.
	payload := []byte("data\n")

	// cases lists the two planted types the second refuseExisting
	// check must refuse: a symlink, and a directory (a non-regular
	// file). Each row uses a leaf whose name contains a CSI
	// (Control Sequence Introducer) sequence so the post-write
	// error text is also shown to go through displayPath.
	cases := []struct {
		// name identifies the planted type this row injects in the
		// post-write gap, so a failure points at that refuseExisting
		// branch (symlink versus non-regular).
		name string
		// leaf is the single destination file name WriteFile will
		// try to create. Format: a single path element that contains
		// a CSI sequence, for example "out" + ESC + "[31m" + ".xml".
		// After sanitization the visible name is "out.xml". It exists
		// so this test also checks that the post-write ErrRefused
		// message does not leak the raw ESC byte.
		leaf string
		// wantQuoted is the sanitized leaf fragment that must appear
		// in the error text once the CSI sequence has been stripped.
		// Format: a contiguous fragment such as "out.xml".
		wantQuoted string
		// plantSymlink is true when the hook should plant a symlink
		// at leaf, and false when it should plant a directory. It
		// exists so one loop can cover both refuseExisting branches
		// without two nearly identical tests.
		plantSymlink bool
	}{
		{
			name:         "symlink appears after temp write",
			leaf:         "out\x1b[31m.xml",
			wantQuoted:   "out.xml",
			plantSymlink: true,
		},
		{
			name:         "directory appears after temp write",
			leaf:         "dir\x1b[31m.xml",
			wantQuoted:   "dir.xml",
			plantSymlink: false,
		},
	}

	// The range index is discarded because only the row is used.
	// tc is one planted-type row in the table.
	for _, tc := range cases {
		// t is the subtest harness running this table row.
		t.Run(tc.name, func(t *testing.T) {
			// dir is the trusted scratch parent that WriteFile
			// opens with os.OpenRoot. Format: an absolute
			// directory from t.TempDir, for example
			// "/tmp/TestWriteFileRefusesSwapAfterTempWrite123".
			// It exists so the write stays inside a disposable
			// root and the leftover-temp listing has a known
			// directory to scan.
			dir := t.TempDir()

			// dest is the full destination path WriteFile is asked
			// to write. Format: dir plus the CSI-containing leaf,
			// for example dir + "/out" + ESC + "[31m" + ".xml".
			// The name must not exist before the hook runs, so the
			// first refuseExisting check passes.
			dest := filepath.Join(dir, tc.leaf)

			// target is the file the planted symlink points at, or
			// empty on the directory row. Format: a regular file
			// under a second t.TempDir, for example
			// ".../secret.txt". Contents: the five bytes "keep\n".
			// It must stay unchanged after WriteFile returns, which
			// proves the refused write did not follow the symlink.
			var target string
			if tc.plantSymlink {
				// targetDir is a second scratch directory outside
				// dir that holds the symlink target. Format: an
				// absolute t.TempDir path. It exists so a planted
				// symlink that was wrongly followed would mutate a
				// file outside the write root.
				targetDir := t.TempDir()
				target = filepath.Join(targetDir, "secret.txt")
				if err := os.WriteFile(target, []byte("keep\n"), 0o600); err != nil { // err: why the escape-target fixture could not be written; must be nil.
					t.Fatalf("write symlink target: %v", err)
				}
			}

			// Restore the production nil hook when this subtest
			// ends, including on failure, so later tests in this
			// package cannot see the swap function. A leftover
			// hook would plant a symlink or directory under an
			// unrelated WriteFile and fail that test or hide a
			// regression.
			t.Cleanup(func() {
				afterTempWrite = nil
			})

			// hookRoot is the os.Root WriteFile opened on dir. It
			// is non-nil when the hook runs. This test plants with
			// os.Symlink or os.Mkdir on dest, so the root is used
			// only as evidence that the hook received the live
			// WriteFile root.
			//
			// hookBase is the single destination leaf inside that
			// root and must equal tc.leaf. Format: the same
			// CSI-containing name passed to WriteFile.
			afterTempWrite = func(hookRoot *os.Root, hookBase string) {
				if hookRoot == nil {
					t.Fatal("afterTempWrite received a nil root")
				}
				if hookBase != tc.leaf {
					t.Fatalf("afterTempWrite base = %q, want %q", hookBase, tc.leaf)
				}
				if tc.plantSymlink {
					if err := os.Symlink(target, dest); err != nil { // err: why the gap symlink could not be planted; must be nil.
						t.Fatalf("plant symlink: %v", err)
					}
					return
				}
				if err := os.Mkdir(dest, 0o700); err != nil { // err: why the gap directory could not be planted; must be nil.
					t.Fatalf("plant directory: %v", err)
				}
			}

			// err is the WriteFile result; it must wrap ErrRefused
			// from the second refuseExisting check, not a rename
			// error and not nil.
			err := WriteFile(dest, payload)
			if err == nil {
				t.Fatalf("WriteFile(%q) succeeded, want ErrRefused", dest)
			}
			if !errors.Is(err, ErrRefused) {
				t.Errorf("WriteFile err = %v, want errors.Is match for ErrRefused", err)
			}

			// got is the printed error text. It must contain the
			// sanitized leaf and must not carry a raw ESC byte or
			// a quoted "\x1b" escape, proving the post-write
			// refusal went through displayPath.
			got := err.Error()
			if strings.ContainsRune(got, 0x1b) || strings.Contains(got, `\x1b`) {
				t.Errorf("error text leaked a control sequence: %q", got)
			}
			if !strings.Contains(got, tc.wantQuoted) {
				t.Errorf("error text %q does not contain sanitized fragment %q", got, tc.wantQuoted)
			}

			// leftover is the list of .<leaf>.tmp.* names still
			// in dir after the refusal. It must be empty because
			// the deferred root.Remove(tmp) runs when rename does
			// not take place.
			leftover := writeFileTemps(t, dir, tc.leaf)
			if len(leftover) != 0 {
				t.Errorf("leftover temp files after post-write refusal: %v", leftover)
			}

			// st is the Lstat of dest; it must still be the planted
			// symlink or directory, not a regular file holding
			// payload. statErr must be nil.
			st, statErr := os.Lstat(dest)
			if statErr != nil {
				t.Fatalf("Lstat dest: %v", statErr)
			}
			if tc.plantSymlink {
				if st.Mode()&os.ModeSymlink == 0 {
					t.Errorf("dest mode = %s, want symlink", st.Mode())
				}
				// kept is the escape-target contents after the
				// refused write; it must still be "keep\n".
				// readErr must be nil.
				kept, readErr := os.ReadFile(target)
				if readErr != nil {
					t.Fatalf("read symlink target: %v", readErr)
				}
				if string(kept) != "keep\n" {
					t.Errorf("symlink target mutated: %q", kept)
				}
			} else if !st.IsDir() {
				t.Errorf("dest mode = %s, want directory", st.Mode())
			}
		})
	}

	// After every subtest's Cleanup, the hook must be the production
	// nil value so a normal write still succeeds.
	if afterTempWrite != nil {
		t.Fatal("afterTempWrite was not reset to nil")
	}
	// okPath is a fresh destination used only to confirm WriteFile
	// still succeeds once the hook is nil. Format: a regular file
	// path under a new t.TempDir, for example ".../ok.xml".
	okPath := filepath.Join(t.TempDir(), "ok.xml")
	if err := WriteFile(okPath, payload); err != nil { // err: why the post-reset write failed; must be nil.
		t.Fatalf("WriteFile after hook reset: %v", err)
	}
}

// writeFileTemps returns leftover safeio temp names for leaf in dir
// (prefix "."+leaf+".tmp."). A successful WriteFile must leave none;
// a failure after the temp is created must also remove it. This helper
// exists so the post-write refusal test can prove the deferred
// root.Remove(tmp) ran.
//
// t is the running test, used to fail if dir cannot be listed.
//
// dir is the directory to list. Format: an existing t.TempDir path,
// the same directory WriteFile opened with os.OpenRoot. Example: the
// path returned by t.TempDir().
//
// leaf is the destination base name, for example "out.xml" or a leaf
// that still contains a CSI sequence. The temp prefix is
// "." + leaf + ".tmp.".
//
// The result is the matching file names, or an empty slice when the
// atomic write cleaned up.
func writeFileTemps(t *testing.T, dir, leaf string) []string {
	t.Helper()
	// entries is dir's listing, including the planted destination
	// after a refused write. err is why the listing failed; must be
	// nil.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	// prefix is the temp-name prefix WriteFile uses: "." + leaf +
	// ".tmp." followed by 16 hex characters. Example:
	// ".out.xml.tmp.".
	prefix := "." + leaf + ".tmp."
	// leftover collects names starting with prefix; empty when the
	// write cleaned up.
	var leftover []string
	// The range index is discarded because only the entry name is
	// compared. e is one directory entry in dir.
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			leftover = append(leftover, e.Name())
		}
	}
	return leftover
}

// fifoOpenTimeout is how long ReadFile may take after the leaf is swapped
// to a named pipe before this test treats the call as hung. Unit:
// nanoseconds via time.Duration. Value: 2 seconds, which is far longer
// than a successful non-blocking open and far shorter than the default
// go test process timeout. It exists so a regression that blocks on
// open fails this test instead of hanging CI.
const fifoOpenTimeout = 2 * time.Second

// readFileResult holds the return values of one ReadFile call delivered
// on a channel so the test goroutine can wait with a timeout.
type readFileResult struct {
	// data is the byte slice ReadFile returned. Invariant: must be nil
	// when err wraps ErrRefused, because callers must not consume
	// unverified bytes.
	data []byte
	// err is the error ReadFile returned. For this test it must wrap
	// ErrRefused when the leaf was swapped to a FIFO.
	err error
}

// TestReadFileFIFOSwapRefusedPromptly checks that ReadFile returns
// ErrRefused quickly when the leaf is replaced with a named pipe (FIFO)
// after the Lstat walk and before open. This matters because opening a
// FIFO for reading with no writer blocks until a writer appears, which
// would stall callers and CI. The swap runs in afterPathCheck, so it is
// synchronous and does not use sleep as a signal. Named-pipe setup is
// skipped, with a reason, on platforms that cannot create a FIFO.
//
// t is the Go test harness used to create a scratch directory and report
// failures.
func TestReadFileFIFOSwapRefusedPromptly(t *testing.T) {
	// rootDir is the trusted scratch workspace whose leaf will be swapped
	// to a FIFO after Lstat. Valid values: a directory from t.TempDir.
	rootDir := t.TempDir()
	// leafName is the relative file name ReadFile is asked to read.
	// Format: a single path segment that does not start with "-", for
	// example "swap-leaf.json", so lexical checks pass and the hook
	// runs.
	leafName := "swap-leaf.json"
	// leafPath is the absolute path of that leaf inside rootDir. It
	// starts as a regular file and is replaced with a FIFO in the hook.
	leafPath := filepath.Join(rootDir, leafName)
	if err := os.WriteFile(leafPath, []byte(`{"ok":true}`), 0o600); err != nil { // err: fixture write failure; must be nil.
		t.Fatalf("write swap fixture: %v", err)
	}

	// probePath is a temporary FIFO path used only to detect whether this
	// host supports mkfifo. It is removed before ReadFile runs so it
	// cannot be mistaken for the leaf under test.
	probePath := filepath.Join(rootDir, "probe.fifo")
	if err := mkfifo(probePath); err != nil { // err: mkfifo support probe; skip when unsupported.
		t.Skipf("SKIPPED: FIFO swap test: this platform cannot create a named pipe (mkfifo: %v)", err)
	}
	if err := os.Remove(probePath); err != nil { // err: probe cleanup failure; must be nil.
		t.Fatalf("remove FIFO probe: %v", err)
	}

	// This test does not call t.Parallel(): it assigns the package-level
	// afterPathCheck variable, and a parallel test could race on that
	// assignment.
	// prevHook is the afterPathCheck function that was installed when
	// this test started (nil in production unless another test left a
	// hook). It is restored on cleanup so later tests see the production
	// nil value.
	prevHook := afterPathCheck
	t.Cleanup(func() { afterPathCheck = prevHook })

	// hookErr records a failure inside the swap hook, which cannot call
	// t.Fatal itself because it runs on the ReadFile call stack. It is
	// nil when the regular leaf was removed and replaced with a FIFO.
	var hookErr error
	afterPathCheck = func() {
		if hookErr = os.Remove(leafPath); hookErr != nil {
			return
		}
		hookErr = mkfifo(leafPath)
	}

	// result delivers ReadFile's return values from a helper goroutine
	// so this test can fail at fifoOpenTimeout instead of blocking the
	// go test process if open hangs. Capacity 1 so the helper can send
	// even if this goroutine has already timed out.
	result := make(chan readFileResult, 1)
	go func() {
		// data is the byte slice ReadFile returned for the swapped
		// leaf. Invariant: must be nil when err wraps ErrRefused,
		// because callers must not consume unverified bytes. It is
		// sent on result so the test goroutine can assert both
		// outcomes.
		// err is the error from that same ReadFile call. For this
		// test it must wrap ErrRefused once the leaf has been
		// replaced with a FIFO.
		data, err := ReadFile(rootDir, leafName, 64)
		result <- readFileResult{data: data, err: err}
	}()

	// timer fires if ReadFile has not returned within fifoOpenTimeout.
	timer := time.NewTimer(fifoOpenTimeout)
	defer timer.Stop()

	select {
	// got is the ReadFile outcome received from the helper goroutine.
	// It holds the returned byte slice and error for the swapped leaf
	// so this case can assert ErrRefused and a nil slice without
	// waiting on the timer.
	case got := <-result:
		if hookErr != nil {
			t.Fatalf("FIFO swap hook failed: %v", hookErr)
		}
		if !errors.Is(got.err, ErrRefused) {
			t.Fatalf("ReadFile after FIFO swap err = %v, want ErrRefused", got.err)
		}
		if got.data != nil {
			t.Fatalf("ReadFile after FIFO swap returned data %q, want nil", got.data)
		}
	case <-timer.C:
		// Opening the FIFO for writing unblocks a hung blocking read
		// open so the helper goroutine can exit instead of holding the
		// test process until the package timeout.
		// writer is the write-end file handle opened on the FIFO so a
		// blocked read-open in the helper can return. It is non-nil
		// only when unlockErr is nil, and is closed immediately so
		// the helper is not held open.
		// unlockErr is the error from that non-blocking write open.
		// A non-nil value (for example ENXIO if no reader was
		// waiting) is ignored after this best-effort unblock.
		writer, unlockErr := os.OpenFile(leafPath, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if unlockErr == nil {
			_ = writer.Close()
		}
		t.Fatalf("ReadFile blocked for more than %s after the leaf was swapped to a FIFO", fifoOpenTimeout)
	}
}
