// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package safeio

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// afterPathCheck, when non-nil, is called after checkPathSegments has
// accepted every path component and immediately before the leaf is
// opened. It is a test seam: in production it stays nil, so the call
// is skipped and ReadFile behavior is unchanged for every real caller.
// Tests in this package may assign a function that replaces a regular
// leaf with a FIFO, which is the window between Lstat and open that
// the non-blocking open and descriptor Stat exist to close. The
// variable is unexported, so no code outside package safeio can assign
// or invoke it. It is unsynchronized: tests that assign it must not
// run in parallel with one another, and must restore the previous
// value with t.Cleanup so later tests see the production nil value.
var afterPathCheck func()

// ReadFile reads at most maxBytes from relPath inside rootDir using os.Root so
// untrusted relative paths cannot escape rootDir, follow symlinks, open
// special files, or exhaust memory. It refuses empty paths, the path ".",
// ".." segments, absolute paths, any cleaned path segment that starts with
// "-" (so "./-flag.json", "sub/-flag.json", and "a/b/-c" are refused, not
// only a relPath that itself starts with "-"), symlinks (at any path
// segment, whether inside, outside, or dangling), directories, FIFOs, and
// any other non-regular file with [ErrRefused]. A non-final "." segment is
// skipped, so paths such as "./args.json" and "sub/./args.json" are
// accepted; a trailing "." (for example "sub/.") is refused. If the
// file exceeds maxBytes, ReadFile returns [ErrTooLarge] without reading
// unboundedly past maxBytes.
//
// rootDir is the workspace directory that confines the read. Format: a
// non-empty directory path, for example "/home/user/project". It must be
// trusted by the caller because os.OpenRoot resolves symlinks in rootDir
// itself; passing an empty rootDir returns [ErrRefused].
//
// relPath is the file path relative to rootDir to read. Format: a non-empty
// relative path without a leading "-" on any cleaned segment, absolute
// prefix, "..", trailing slash, or "." leaf, for example
// "scenarios/args.json". It exists so callers can pass include filenames
// from scenario files or CLI arguments safely.
//
// maxBytes is the maximum number of bytes ReadFile may return. Unit: bytes.
// Valid range: zero or positive (0 allows only empty files; negative values
// fail closed with [ErrRefused]). It exists so untrusted include files cannot
// trigger unbounded memory allocation.
//
// The result is the exact file contents read from relPath, with length at most
// maxBytes. On any error the returned slice is nil so callers never consume
// partial or unverified bytes.
//
// The error result is nil on success, wraps [ErrRefused] for unsafe paths,
// negative bounds, symlinks, or non-regular files, wraps [ErrTooLarge] when
// the payload exceeds maxBytes, or wraps the underlying os error (such as
// [os.ErrNotExist]) when rootDir or relPath cannot be opened. Callers should
// test sentinel errors with [errors.Is].
//
// Why: scenario file includes and argument files accept user-supplied names
// and must fail closed under the Root-relative safe file access pattern
// against path traversal, symlink escape, flag-shaped names, blocking FIFOs,
// and oversized payloads. ReadFile's only package-level state is
// afterPathCheck, a test hook that stays nil in production, so concurrent
// calls are safe when rootDir is not mutated concurrently and that hook
// is left nil. Tests that assign the hook must not run in parallel with
// one another (the variable is unsynchronized) and must restore the
// previous value with t.Cleanup. The Lstat walk and the later open are
// not atomic: a concurrent writer inside rootDir can still swap in an
// in-root symlink. os.Root opens each path component with O_NOFOLLOW,
// then follows a target that stays inside the root, so that swap is
// still followed. On Unix, the leaf is opened with [os.O_RDONLY] and
// [syscall.O_NONBLOCK] so a FIFO swapped in after Lstat cannot block
// the open; [os.File.Stat] on the open descriptor then refuses any
// non-regular file with [ErrRefused] before any read. That
// non-blocking protection relies on Unix open semantics and is not
// claimed on other platforms. A hard link inside rootDir to a file
// outside it looks like an ordinary regular file and is read.
// Untrusted path text in error messages, including the Path
// of a wrapped *os.PathError and the Old and New fields of a wrapped
// *os.LinkError, is passed through [sanitize.String] before the message is
// formed, so control sequences cannot appear in error text. An
// *os.SyscallError has no path field and is left unchanged.
// displayPath, which applies that cleaning, also rewrites newline and
// tab as the visible escapes `\n` and `\t`, so a path cannot split one
// log line into two.
func ReadFile(rootDir, relPath string, maxBytes int64) ([]byte, error) {
	return readFile(rootDir, relPath, maxBytes, false)
}

// ReadFileNoHardLink is [ReadFile] with one more refusal: a regular file
// whose link count is above 1 is refused with [ErrRefused], including a
// file that is legitimately hard-linked. It exists for the read-only MCP
// server (milestone M4, internal/mcpfs), where a hard link planted inside
// the workspace to a file outside it would otherwise look like an ordinary
// workspace file.
//
// The count is taken from the descriptor that is read (fstat on the open
// file, via [syscall.Stat_t]), after the open and before any byte is read,
// so a path swap between a path check and the open cannot make the check
// describe a different inode than the one read (this replaces the
// path-based Lstat and reflection check that internal/mcpfs used in
// slice S3; independent security review of PR #348, LOW-1 and LOW-2). One window
// remains: a hard link created after the fstat and before the end of the
// read is not seen; the bytes returned are still those of the inode that
// had a single name when it was opened.
//
// On a platform without a link count (not Unix) the check is skipped, as
// documented on linkCount, and the call behaves like [ReadFile].
//
// The parameters, results and other errors are those of [ReadFile].
func ReadFileNoHardLink(rootDir, relPath string, maxBytes int64) ([]byte, error) {
	return readFile(rootDir, relPath, maxBytes, true)
}

// readFile is the body of [ReadFile] and [ReadFileNoHardLink].
//
// refuseHardLinks, when true, refuses a regular file whose descriptor
// reports a link count above 1. The other parameters are those of
// [ReadFile].
func readFile(rootDir, relPath string, maxBytes int64, refuseHardLinks bool) ([]byte, error) {
	if rootDir == "" {
		return nil, fmt.Errorf("%w: empty root directory", ErrRefused)
	}
	if maxBytes < 0 {
		return nil, fmt.Errorf("%w: negative maxBytes %d", ErrRefused, maxBytes)
	}
	// segments holds the validated path components of relPath beneath rootDir.
	// Format: non-empty slice of relative path elements with no "..",
	// leading "-", or trailing "."; err is non-nil (wrapping ErrRefused) when
	// relPath violates any lexical confinement rule.
	segments, err := validateRelPath(relPath)
	if err != nil {
		return nil, err
	}

	// root is the os.Root handle confining all subsequent stat and open calls
	// to rootDir; err records why rootDir itself could not be opened.
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, fmt.Errorf("safeio: open root %q: %w", displayPath(rootDir), cleanFSErr(err))
	}
	// Close the root handle on every return path; the read is complete or
	// failed so a close error on a read-only directory fd is ignored.
	defer func() { _ = root.Close() }()

	if err := checkPathSegments(root, segments); err != nil { // err: path-walk failure (ErrRefused or os error); must be nil.
		return nil, err
	}

	// afterPathCheck is a test-only hook and is nil in production, so
	// this call is skipped for every real caller. Tests may use it to
	// replace the leaf after this walk and before the open below.
	if afterPathCheck != nil {
		afterPathCheck()
	}

	// joinedRel is the OS-separated relative path built from validated segments.
	// Example: "scenarios/args.json". It exists so OpenFile uses the exact
	// checked components rather than an uncleaned caller string.
	joinedRel := filepath.Join(segments...)
	// file is the open read-only handle for joinedRel inside root; err
	// records why the file could not be opened. O_NONBLOCK is included so
	// a FIFO that appears after Lstat cannot block this call; regularity
	// is re-checked on the descriptor below.
	// Non-blocking FIFO protection relies on Unix open semantics.
	file, err := root.OpenFile(joinedRel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("safeio: open %q: %w", displayPath(relPath), cleanFSErr(err))
	}
	// Close the read-only file handle on every return path; data has already
	// been read or an error is being returned, so close errors are ignored.
	defer func() { _ = file.Close() }()

	// fileInfo describes the already-opened file descriptor so we re-verify
	// regularity on the open fd and check its reported byte size before
	// allocating read buffers; err records why fstat failed.
	fileInfo, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("safeio: stat %q: %w", displayPath(relPath), cleanFSErr(err))
	}
	if !fileInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", ErrRefused, displayPath(relPath))
	}
	// n is the hard-link count of the opened inode and known is whether
	// the platform reports it (see linkCount).
	if n, known := linkCount(fileInfo); refuseHardLinks && known && n > 1 {
		return nil, fmt.Errorf("%w: %q has %d hard links", ErrRefused, displayPath(relPath), n)
	}
	if fileInfo.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes (max %d)", ErrTooLarge, fileInfo.Size(), maxBytes)
	}

	return readBounded(file, relPath, maxBytes)
}

// validateRelPath checks relPath lexically against all confinement rules and
// returns its relative path segments without calling filepath.Clean (which
// would collapse ".." before validation).
//
// relPath is the caller-supplied relative path string. Format: slash- or
// separator-delimited path such as "sub/args.json".
//
// The result is the non-empty slice of path segments to inspect under os.Root,
// with any harmless leading or interior "." segments omitted so every entry
// names a real child component.
//
// The error result wraps [ErrRefused] if relPath is empty, is absolute or
// has a volume name, contains a NUL byte, contains "..", has an empty
// segment (such as a trailing slash or "//"), ends with ".", or has any
// cleaned segment that starts with "-".
//
// Why: lexical checks fail closed before any filesystem syscall runs,
// ensuring flag-like names (including after a skipped "./" prefix or in a
// nested segment) and traversal syntax are always rejected regardless of
// filesystem state.
func validateRelPath(relPath string) ([]string, error) {
	if relPath == "" || relPath == "." {
		return nil, fmt.Errorf("%w: empty path", ErrRefused)
	}
	if strings.ContainsRune(relPath, 0) {
		return nil, fmt.Errorf("%w: path contains NUL byte", ErrRefused)
	}
	if filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, "\\") || filepath.VolumeName(relPath) != "" {
		return nil, fmt.Errorf("%w: %q is an absolute path", ErrRefused, displayPath(relPath))
	}
	if hasDotDot(relPath) {
		return nil, fmt.Errorf("%w: %q contains '..'", ErrRefused, displayPath(relPath))
	}

	// rawSegments splits relPath using forward slashes so every element can
	// be checked for empty segments or a trailing "." directory reference.
	rawSegments := strings.Split(filepath.ToSlash(relPath), "/")
	// segments accumulates non-"." child components in order. Format: slice
	// of single path element names, never empty on success.
	segments := make([]string, 0, len(rawSegments))
	// idx is the zero-based position of seg in rawSegments, used to detect
	// when "." appears as the final component (for example "sub/.").
	// seg is the current path component string under inspection.
	for idx, seg := range rawSegments {
		if seg == "" {
			return nil, fmt.Errorf("%w: %q has an empty path segment", ErrRefused, displayPath(relPath))
		}
		if seg == "." {
			if idx == len(rawSegments)-1 {
				return nil, fmt.Errorf("%w: %q is not a regular file path", ErrRefused, displayPath(relPath))
			}
			// Non-final "." segments (such as "./file.json") stay in rootDir
			// and are skipped so prefix Lstat walks only real child entries.
			continue
		}
		if strings.HasPrefix(seg, "-") {
			return nil, fmt.Errorf("%w: %q has a path segment starting with '-'", ErrRefused, displayPath(relPath))
		}
		segments = append(segments, seg)
	}
	if len(segments) == 0 {
		return nil, fmt.Errorf("%w: %q has no file segment", ErrRefused, displayPath(relPath))
	}
	return segments, nil
}

// checkPathSegments walks segments from root one component at a time using
// root.Lstat so that no intermediate directory symlink, leaf symlink (inside,
// outside, or dangling), directory, FIFO, or special file is ever followed or
// opened.
//
// root is the open [os.Root] directory handle confining all Lstat calls.
//
// segments is the non-empty slice of single path elements returned by
// validateRelPath. Example: ["sub", "args.json"].
//
// The error result is nil when every intermediate segment is a real non-symlink
// directory and the final segment is a real non-symlink regular file. It wraps
// [ErrRefused] for any symlink or non-regular file, or wraps the underlying
// os error (such as [os.ErrNotExist]) when a component does not exist.
//
// Why: os.Root opens each path component with O_NOFOLLOW, then follows
// a symlink target that stays inside the root, and on Unix a blocking
// open of a FIFO waits for a writer. Checking Lstat along every
// segment still refuses a FIFO that is already present. On Unix, the
// later non-blocking open plus descriptor Stat refuses one swapped in
// after this walk. That non-blocking protection relies on Unix open
// semantics and is not claimed on other platforms.
func checkPathSegments(root *os.Root, segments []string) error {
	// idx is the zero-based index of the segment currently being checked.
	// Limit: 0 <= idx < len(segments).
	for idx := range segments {
		// prefix is the relative path from root through segments[idx].
		// Format: OS-joined relative path, for example "sub/args.json".
		prefix := filepath.Join(segments[:idx+1]...)
		// info holds the lstat metadata of prefix without following a symlink
		// at that final segment; err records any stat failure.
		info, err := root.Lstat(prefix)
		if err != nil {
			return fmt.Errorf("safeio: stat %q: %w", displayPath(prefix), cleanFSErr(err))
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q is a symlink", ErrRefused, displayPath(prefix))
		}
		if idx < len(segments)-1 {
			if !info.IsDir() {
				return fmt.Errorf("%w: %q is not a directory", ErrRefused, displayPath(prefix))
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %q is not a regular file", ErrRefused, displayPath(prefix))
		}
	}
	return nil
}

// readBounded reads up to maxBytes from file and returns [ErrTooLarge] if the
// stream produces more than maxBytes, without reading unboundedly past maxBytes.
//
// file is the open regular file handle to read from the current offset (0).
//
// relPath is the caller-supplied relative path string used only for error
// context so failures remain traceable.
//
// maxBytes is the non-negative byte limit. Unit: bytes. Range: 0 <= maxBytes.
//
// The result is the read byte slice (at most maxBytes long), or nil on error.
//
// The error result wraps [ErrTooLarge] when more than maxBytes are available,
// or wraps any underlying I/O error from reading file.
//
// Why: checking file size via Stat alone is vulnerable to concurrent file
// growth or special filesystems; capping the reader at maxBytes+1 (with
// math.MaxInt64 overflow protection) guarantees bounded memory use.
func readBounded(file *os.File, relPath string, maxBytes int64) ([]byte, error) {
	if maxBytes < math.MaxInt64 {
		// data receives up to maxBytes+1 bytes so reading one extra byte
		// proves the file exceeds maxBytes without reading further; err
		// records any non-EOF read error.
		data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
		if err != nil {
			return nil, fmt.Errorf("safeio: read %q: %w", displayPath(relPath), cleanFSErr(err))
		}
		if int64(len(data)) > maxBytes {
			return nil, fmt.Errorf("%w: exceeds %d bytes", ErrTooLarge, maxBytes)
		}
		return data, nil
	}

	// data receives up to math.MaxInt64 bytes when maxBytes cannot safely
	// have 1 added without overflowing int64; err records any read error.
	data, err := io.ReadAll(io.LimitReader(file, maxBytes))
	if err != nil {
		return nil, fmt.Errorf("safeio: read %q: %w", displayPath(relPath), cleanFSErr(err))
	}
	// probe is a single-byte buffer used to test whether any byte remains
	// past math.MaxInt64. Unit: 1 byte.
	var probe [1]byte
	// n is the number of bytes read into probe (0 or 1); probeErr is io.EOF
	// when the file ended cleanly at or before maxBytes.
	n, probeErr := file.Read(probe[:])
	if n > 0 {
		return nil, fmt.Errorf("%w: exceeds %d bytes", ErrTooLarge, maxBytes)
	}
	if probeErr != nil && !errors.Is(probeErr, io.EOF) {
		return nil, fmt.Errorf("safeio: read %q: %w", displayPath(relPath), cleanFSErr(probeErr))
	}
	return data, nil
}

// displayPath returns p cleaned for error text by [sanitize.String],
// then with newline and tab escaped as described below, so untrusted
// include names cannot carry ECMA-48 sequences, other dropped
// controls, or a line break into logs. It is used both as the %q
// operand in ReadFile and WriteFile errors and as the Path (or
// LinkError Old/New) of os errors rebuilt by [cleanFSErr]. Callers
// that interpolate the result still format it with %q, which writes
// each backslash as two, so a newline then reads `\\n` in that
// message.
//
// p is the path string about to be interpolated into an error. Format:
// any rootDir, relPath, prefix, path, directory, or leaf value,
// including caller-supplied untrusted names. Example: "-\x1b[31mflag.json" becomes "-flag.json".
//
// [sanitize.String] keeps tab and newline by contract, because
// multi-line report text needs them. A path is a single-line name, so
// displayPath then rewrites those two runes as visible escapes through
// pathLineEscapes: a newline becomes the two characters backslash and
// "n", and a tab becomes backslash and "t". That matters for a wrapped
// *os.PathError or *os.LinkError, which prints its path fields without
// quotes: a raw newline there would let a caller-supplied name forge a
// second log line. Escaping rather than deleting keeps "a" + LF +
// "b.json" distinct from "ab.json" in the error text. ESC and the other
// runes sanitize.String removes are still removed, not escaped. A
// literal backslash is left as is, so a name that already contains the
// two characters backslash and "n" displays the same as one with a real
// newline; the two spellings cannot be told apart in the message, but
// neither can split the line. Example: the Go string "a\nb.json",
// which holds a real newline, becomes the raw string `a\nb.json`, which
// holds a backslash and the letter n (9 characters instead of 8).
//
// The result is the sanitized path with no C0 control at all. It may
// be shorter than p when ESC sequences or other controls were removed,
// longer when a newline or tab was escaped, and empty if every rune
// was removed.
func displayPath(p string) string {
	return pathLineEscapes.Replace(sanitize.String(p))
}

// DisplayPath returns p cleaned for use in error text: it applies
// [sanitize.String], then rewrites newline as the two characters
// backslash and "n", and tab as backslash and "t". This is the
// same cleaning [ReadFile] and [WriteFile] already use in their
// error paths. It is exported so other packages, such as
// scenario, use that same one-line path cleaning. Callers that
// interpolate the result still format it with %q, which writes
// each backslash as two, so a newline then reads `\\n` in that
// message.
//
// p is the path string about to be interpolated into an error.
// Format: any root, relative, or leaf path, including
// caller-supplied untrusted names.
//
// The result has no C0 control. It may be shorter than p when
// ESC sequences or other controls were removed, longer when a
// newline or tab was escaped, and empty if every rune was
// removed.
func DisplayPath(p string) string {
	return displayPath(p)
}

// pathLineEscapes rewrites newline as the two characters `\n` and tab
// as `\t`, the two control runes that [sanitize.String] keeps.
// displayPath applies it so path text in error messages stays on one
// line and two paths that differ only by a newline or tab still look
// different. A strings.Replacer is safe for concurrent use, so one
// package-level value serves every caller.
var pathLineEscapes = strings.NewReplacer("\n", `\n`, "\t", `\t`)

// cleanFSErr returns err with any embedded *os.PathError or *os.LinkError
// rebuilt so its path fields pass through [displayPath]. This keeps
// [errors.Is] and [errors.As] working for the original errno and
// sentinels such as [os.ErrNotExist], because Op and Err (and LinkError
// Op) are preserved, while untrusted names cannot leak ESC or other
// dropped controls through the os error's own Error text. An
// *os.SyscallError has no path field, so it is left unchanged (its
// wrapped Err is still inspected for a PathError or LinkError).
//
// err is the filesystem error returned by OpenRoot, Root.OpenFile, Lstat,
// File.Stat, or a read. It may be nil, an *os.PathError, an *os.LinkError,
// or a wrapper that contains one. Example: a missing "sub\x1b[31m.json"
// yields a PathError whose Path still contains ESC until this helper
// runs.
//
// The result is nil when err is nil, a rebuilt PathError or LinkError
// with sanitized path fields when one was found, or err unchanged when
// no path-bearing os error is present.
func cleanFSErr(err error) error {
	// pe is the first *os.PathError in err's wrap chain, if any.
	var pe *os.PathError
	if errors.As(err, &pe) {
		return &os.PathError{Op: pe.Op, Path: displayPath(pe.Path), Err: pe.Err}
	}
	// le is the first *os.LinkError in err's wrap chain, if any. ReadFile
	// does not call Link, Symlink, or Rename; this branch is for
	// completeness if a wrapped helper ever surfaces one.
	var le *os.LinkError
	if errors.As(err, &le) {
		return &os.LinkError{Op: le.Op, Old: displayPath(le.Old), New: displayPath(le.New), Err: le.Err}
	}
	return err
}

// CleanFSErr returns err with any embedded *os.PathError or
// *os.LinkError rebuilt so its path fields pass through
// [DisplayPath]. [errors.Is] and [errors.As] still work for the
// original errno and sentinels such as [os.ErrNotExist], because
// Op and Err (and LinkError Op) are preserved. An
// *os.SyscallError has no path field and is left unchanged (its
// wrapped Err is still inspected for a PathError or LinkError).
// This is the same rebuilding [ReadFile] and [WriteFile] already
// use on filesystem errors.
//
// err is the filesystem error to clean. It may be nil, an
// *os.PathError, an *os.LinkError, or a wrapper that contains
// one.
//
// The result is nil when err is nil, a rebuilt PathError or
// LinkError with sanitized path fields when one was found
// (any outer wrapper text is dropped, so wrapping a PathError
// with fmt.Errorf leaves only the rebuilt path error), or err
// unchanged when no path-bearing os error is present.
func CleanFSErr(err error) error {
	return cleanFSErr(err)
}
