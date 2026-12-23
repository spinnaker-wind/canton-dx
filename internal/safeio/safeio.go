// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package safeio

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrRefused is returned when a path or bound is refused (dot-dot,
// absolute leaf, symlink, or a non-regular existing target).
var ErrRefused = errors.New("safeio: path refused")

// ErrTooLarge is returned when a write, or a ReadFile payload, exceeds
// the configured size cap.
var ErrTooLarge = errors.New("safeio: input too large")

// MaxWriteBytes is the default cap on a single file write (8 MiB).
const MaxWriteBytes = 8 << 20

// afterTempWrite, when non-nil, is called after the temporary file has
// been written, synced, and closed, and immediately before the second
// refuseExisting check that guards the rename. It is a test-only hook,
// nil by default and nil in production, so the call is skipped and
// WriteFile behavior is unchanged for every real caller. Tests in this
// package may assign a function that plants a symlink or other
// non-regular file at base, which is the time-of-check/time-of-use
// gap the second refuseExisting exists to close: the destination can
// change between the first check and the rename. The variable is
// unexported, so no code outside package safeio can assign or invoke
// it. It is unsynchronized: tests that assign it must not run in
// parallel with one another, and must restore nil with t.Cleanup so
// later tests see the production value.
//
// root is the already-open os.Root for the destination directory. It
// is the same root WriteFile opened for the write, and it is non-nil
// when the hook runs.
//
// base is the single destination leaf inside that root, for example
// "out.xml". The hook may create or replace this name; it must not
// remove the temporary file, because WriteFile still has to refuse
// the destination and clean that file up itself.
var afterTempWrite func(root *os.Root, base string)

// WriteFile writes data to path atomically: a 0600 temp file in the
// same directory is fsync'd, then renamed into place. The path's
// directory is opened with os.Root so the leaf cannot escape it.
// The directory must be trusted; path must not come from a scenario
// file (see docs/output-paths.md).
//
// path is the destination file to write. Format: a path whose directory
// is trusted and whose leaf is a single regular-file name, for example
// "/tmp/report/out.xml". It must not contain a ".." segment, and the
// leaf must not be empty, ".", "..", or a path separator. It exists so
// callers can name the report or JUnit file without this package
// choosing the location.
//
// data is the exact payload to write. Unit: bytes. Valid range: any
// slice whose length is at most [MaxWriteBytes] (8 MiB), including a
// zero-length slice. A longer payload is refused with [ErrTooLarge]
// and is not written. It exists so a single write cannot exhaust disk.
//
// The error result is nil on success, wraps [ErrTooLarge] when data is
// longer than [MaxWriteBytes], wraps [ErrRefused] when the path is
// unsafe or the destination is a symlink or non-regular file, or wraps
// the underlying os error (such as [os.ErrNotExist] when the parent
// directory is missing). Callers should test sentinel errors with
// [errors.Is]. Untrusted path text in those errors, including the Path
// of a wrapped *os.PathError and the Old and New fields of a wrapped
// *os.LinkError, is passed through [sanitize.String] (via displayPath
// and cleanFSErr) so control sequences cannot appear in error text.
// displayPath also rewrites newline and tab as the visible escapes
// `\n` and `\t`, so a path cannot split one log line into two. A name
// that already holds a backslash followed by n or t reads the same as
// one with a real newline or tab.
func WriteFile(path string, data []byte) error {
	if len(data) > MaxWriteBytes {
		return fmt.Errorf("%w: %d bytes (max %d)", ErrTooLarge, len(data), MaxWriteBytes)
	}
	dir, base, err := split(path)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		// Sanitize dir and any wrapped *os.PathError so a missing
		// parent whose name contains ESC cannot leak into logs.
		return fmt.Errorf("safeio: open directory %q: %w", displayPath(dir), cleanFSErr(err))
	}
	defer func() { _ = root.Close() }()

	if err := refuseExisting(root, base); err != nil {
		return err
	}

	tmp, err := tempName(base)
	if err != nil {
		return err
	}
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		// The temp name includes the caller leaf; cleanFSErr rebuilds
		// a PathError so that leaf cannot leak control sequences.
		return fmt.Errorf("safeio: create temp: %w", cleanFSErr(err))
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = root.Remove(tmp)
		}
	}()
	if _, err := fileWrite(f, data); err != nil {
		return fmt.Errorf("safeio: write: %w", cleanFSErr(err))
	}
	if err := fileSync(f); err != nil {
		return fmt.Errorf("safeio: fsync: %w", cleanFSErr(err))
	}
	if err := fileClose(f); err != nil {
		return fmt.Errorf("safeio: close: %w", cleanFSErr(err))
	}
	// afterTempWrite is a test-only hook and is nil in production, so
	// this call is skipped for every real caller. Tests may use it to
	// plant a symlink or non-regular file at base in the gap before
	// the second refuseExisting check.
	if afterTempWrite != nil {
		afterTempWrite(root, base)
	}
	// Re-check the destination after the write and before rename, to
	// refuse a symlink or non-regular file that appeared in the gap.
	if err := refuseExisting(root, base); err != nil {
		return err
	}
	if err := rootRename(root, tmp, base); err != nil {
		// Rename wraps *os.LinkError with Old and New set to the temp
		// name and the caller leaf; cleanFSErr sanitizes both fields.
		return fmt.Errorf("safeio: rename: %w", cleanFSErr(err))
	}
	ok = true
	syncDir(root)
	return nil
}

// split returns the parent directory and leaf name of path, or an error
// wrapping [ErrRefused] when the path is empty, is ".", contains a ".."
// segment, or has a leaf that is not a single regular-file name.
//
// path is the destination the caller asked WriteFile to write. Format:
// a file path such as "/tmp/report/out.xml" or "out.xml". It exists so
// WriteFile can open the parent with os.Root and create only the leaf
// inside that root.
//
// dir is the parent directory to open with os.OpenRoot. Format: the
// filepath.Dir of path, for example "/tmp/report" or ".". It is
// non-empty on success.
//
// base is the single leaf name to create or replace inside dir.
// Format: a file name with no path separator, for example "out.xml".
// It is never ".", "..", empty, or a separator on success.
//
// The error result is nil on success and otherwise wraps [ErrRefused].
// Untrusted path text in the error is passed through displayPath so
// control sequences cannot appear in the message; [errors.Is] still
// matches [ErrRefused].
func split(path string) (dir, base string, err error) {
	if path == "" || path == "." {
		return "", "", fmt.Errorf("%w: empty path", ErrRefused)
	}
	if hasDotDot(path) {
		return "", "", fmt.Errorf("%w: %q contains '..'", ErrRefused, displayPath(path))
	}
	dir = filepath.Dir(path)
	base = filepath.Base(path)
	if dir == "" || base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "", "", fmt.Errorf("%w: %q is not a regular file path", ErrRefused, displayPath(path))
	}
	if filepath.IsAbs(base) || strings.ContainsRune(base, filepath.Separator) || strings.Contains(base, "/") {
		// Reached when the leaf itself is absolute or contains a
		// separator. On Unix this follows the "not a regular file
		// path" branch for "/", so this message is defensive.
		return "", "", fmt.Errorf("%w: %q is an absolute or multi-element leaf", ErrRefused, displayPath(path))
	}
	return dir, base, nil
}

func hasDotDot(path string) bool {
	for _, p := range strings.Split(filepath.ToSlash(path), "/") {
		if p == ".." {
			return true
		}
	}
	return false
}

// refuseExisting returns nil when base does not exist under root, or
// when it exists as a regular file. It wraps [ErrRefused] when base is
// a symlink or another non-regular file, and wraps the underlying os
// error when Lstat fails for a reason other than [os.ErrNotExist].
//
// root is the already-open os.Root for the destination directory. It
// must be non-nil and confined to the trusted parent of base. It
// exists so the leaf is looked up inside that root rather than by a
// raw path that could escape the directory.
//
// base is the single leaf name to inspect inside root. Format: a file
// name with no path separator, for example "out.xml". It may contain
// untrusted text, so error messages pass it through displayPath.
//
// The error result is nil when the write may proceed, wraps
// [ErrRefused] for a symlink or non-regular target, or wraps the
// cleaned Lstat error. [errors.Is] still matches [ErrRefused], and
// [os.ErrNotExist] is treated as success because the name is free. A
// wrapped *os.PathError from Lstat is rebuilt by cleanFSErr so its
// Path cannot leak control sequences.
func refuseExisting(root *os.Root, base string) error {
	fi, err := root.Lstat(base)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("safeio: lstat %q: %w", displayPath(base), cleanFSErr(err))
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %q is a symlink", ErrRefused, displayPath(base))
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: %q is not a regular file", ErrRefused, displayPath(base))
	}
	return nil
}

func tempName(base string) (string, error) {
	var b [8]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", fmt.Errorf("safeio: temp name: %w", err)
	}
	return "." + base + ".tmp." + hex.EncodeToString(b[:]), nil
}

func syncDir(root *os.Root) {
	d, err := root.Open(".")
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// fileWrite, fileSync, fileClose, and rootRename are the operations
// WriteFile uses after it creates the temp file. They are a test seam:
// each defaults to the real method (a Go method expression, so
// fileWrite(f, data) is exactly f.Write(data)), and production code
// never reassigns them. Tests in this package swap one for a fake that
// fails, which is a portable way to reach the write, fsync,
// close, and rename error wraps and prove their path text is
// sanitized. They are unexported, so no code outside package safeio
// can change them. They are also unsynchronized package state: a test
// that assigns one must not call t.Parallel, and must restore the real
// method with t.Cleanup. None of the four may be nil: WriteFile calls
// them without a check, so a nil value panics.
//
// fileWrite takes the open temp file and the payload, and returns the
// byte count written and the write error, as [os.File.Write] does.
//
// fileSync takes the open temp file and returns the fsync error, as
// [os.File.Sync] does.
//
// fileClose takes the temp file and returns the close error, as
// [os.File.Close] does.
//
// rootRename takes the destination root, the temp name, and the
// destination leaf, and returns the rename error (an *os.LinkError on
// failure), as [os.Root.Rename] does.
var (
	fileWrite  = (*os.File).Write
	fileSync   = (*os.File).Sync
	fileClose  = (*os.File).Close
	rootRename = (*os.Root).Rename
)
