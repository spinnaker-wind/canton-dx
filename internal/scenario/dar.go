// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// DAR is one Daml archive (a compiled package the ledger can
// load) that [ReadDARs] has read, together with the path it came
// from.
type DAR struct {
	// Path is the workspace-relative path as the document wrote
	// it, for example "lib/app.dar". It is kept so a caller can
	// name the archive in a message. It is not used to open the
	// file again: Data already holds the bytes.
	Path string

	// Data is the archive content. Unit: bytes. Invariant: it was
	// read from the single file handle that passed the checks in
	// [ReadDARs], and its length is at least one byte and at most
	// [runmodel.MaxDARBytes]: ReadDARs refuses a zero-byte file with
	// [ErrInvalidDAR]. The combined length of every Data value
	// returned by one [ReadDARs] call is at most
	// [runmodel.MaxDARAggregateBytes]; a set that would exceed
	// that cap is refused and no [DAR] values are returned.
	Data []byte
}

// afterDARWalk, when non-nil, is called by [ReadDARs] after the
// Lstat walk has accepted a path and immediately before the leaf
// is opened. It is a test seam, the same pattern as safeio's
// afterPathCheck: in production it stays nil and the call is
// skipped. Tests assign a function that swaps the leaf for another
// file, a symlink, a directory, or a FIFO, which is the window
// between the walk and the open. A rename-over or a non-regular
// replacement is refused; a swap cannot be prevented, and a
// delete-and-recreate often is not detected (see [ReadDARs]). The
// argument is the workspace-relative path that was just walked. The variable is unexported and
// unsynchronized: tests that assign it must not run in parallel
// and must restore the previous value with t.Cleanup.
var afterDARWalk func(rel string)

// afterDAROpen, when non-nil, is called by [ReadDARs] after the
// leaf has been opened and immediately before the handle is
// Stat-ed. It is a test seam, like afterDARWalk: in production it
// stays nil and the call is skipped. Tests assign a function that
// replaces the path after the open, which is the window that
// Stat-ing the path instead of the open descriptor would get
// wrong. The argument is the workspace-relative path just opened.
// The variable is unexported and unsynchronized: tests that
// assign it must not run in parallel and must restore the
// previous value with t.Cleanup.
var afterDAROpen func(rel string)

// ReadDARs reads every DAR listed in doc.DARs from inside
// workspaceRoot and returns each one's bytes. It is the
// authority at use that [Validate] is not: Validate only looks
// at the paths before boot and then closes its handle, so a file
// can be swapped before a later open. ReadDARs walks and opens
// under one os.Root handle and checks the opened file itself.
// A rename-over or a non-regular replacement is refused; the
// limits below say which swaps are not caught. The
// caller must run [Validate] first; ReadDARs does not call it and
// does not repeat the in-memory document checks. The caller then
// passes the bytes on; nothing downstream may open the path again.
//
// Per path it does, in order: the same Lstat walk and rules as
// [Validate] (an early, cheap refusal with the same errors);
// root.OpenFile with O_RDONLY and O_NONBLOCK, mirroring
// safeio.ReadFile (read.go) so a FIFO swapped in after the walk
// cannot block the open; Stat on the open handle, which must be a
// regular file and must be the same file the walk saw
// ([os.SameFile] against the walk's Lstat result); a size check
// against [runmodel.MaxDARBytes]; a check that the running total
// plus the handle's size would not exceed
// [runmodel.MaxDARAggregateBytes] (refusing before this file is
// read if it would); a bounded read from that same handle; a
// second aggregate check on the bytes just read, in case Stat's
// size was stale; and a refusal of a zero-byte file with
// [ErrInvalidDAR]. The handle is closed before the next path.
//
// Design patterns: Fail closed (any doubt returns an error and no
// bytes) and Root-relative safe file access (only paths under
// workspaceRoot; the walk follows no symlink, and an in-root symlink
// swapped in after the walk is refused by the handle check).
//
// What it does not close: the walk and the open are still two
// steps. A swap in between is detected, not prevented, and the
// result is an error. The checks are a hardening against a
// rename-over, and against a symlink, directory, FIFO or device
// put in the leaf's place, not a guarantee that every swap is
// caught. The detection compares device and inode numbers
// ([os.SameFile]). On common Linux filesystems (including ext4
// on this project's usual runners) a delete-and-recreate swap
// is not detected: the new regular file is often given the
// deleted file's inode number, SameFile treats it as the same
// file, and the replacement bytes are returned with no error.
// Closing that gap would need content pinning, which is out of
// scope here. The regular-file check on the handle is kept
// because of that reuse: a FIFO or directory created in the
// leaf's place can get the same number too. The guarantee that a
// swap after the walk is refused without hanging, including a
// swap to a FIFO, is Unix-specific: it relies on a non-blocking
// open, which is a Unix property and is not claimed on Windows.
// A hard link inside the workspace to a file outside it looks
// like a regular file and is read, as in safeio.ReadFile. The
// checks identify the file, not its content: a write to the same
// file between the checks and the read is not detected.
//
// doc supplies the DAR paths in doc.DARs. No other field is read.
// A document with no DARs returns (nil, nil) and needs no root.
// A document with more than [runmodel.MaxDARCount] paths returns
// [ErrTooManyDARs] before the workspace is opened, even when
// workspaceRoot is empty. Duplicate paths are left as they are:
// each entry is read once, in order; they are not deduplicated
// or refused, and each one counts toward the cap.
//
// workspaceRoot is the trusted workspace directory that confines
// every path, for example the process working directory. Format: a
// directory path. It may be empty only when doc.DARs is empty;
// otherwise the result is [ErrNoWorkspace].
//
// The first result is one [DAR] per path in doc.DARs, in the same
// order, or nil on any error. Partial results are never returned,
// including when the count or aggregate cap is refused.
//
// The error result is nil on success. More than [runmodel.MaxDARCount]
// paths wraps [ErrTooManyDARs]. A running total that would exceed
// [runmodel.MaxDARAggregateBytes] wraps [ErrDARAggregateTooLarge].
// A path the walk refuses wraps [ErrMissingDAR] or [ErrInvalidDAR]
// exactly as [Validate] does. After the walk, a leaf that vanished
// wraps [ErrMissingDAR]; a leaf that cannot be opened, is not a
// regular file, is not the walked file, is empty, or cannot be
// read wraps [ErrInvalidDAR]; a file larger than
// [runmodel.MaxDARBytes] wraps [safeio.ErrTooLarge].
// Those are all *[Error] values whose Detail is the path passed
// through [safeio.DisplayPath]; test them with [errors.Is] or
// [errors.As]. An open, Stat, or read I/O failure is reported as
// the sentinel alone, with no wrapped cause, so a path or OS
// message from the underlying error cannot appear in the text.
// File bytes never appear in an error. A workspace root that
// cannot be opened is a wrapped open error like Validate's.
func ReadDARs(doc Document, workspaceRoot string) ([]DAR, error) {
	if len(doc.DARs) == 0 {
		return nil, nil
	}
	// The count cap is checked before the workspace is opened
	// so a too-long list cannot force a walk, and so it wins
	// over [ErrNoWorkspace].
	if len(doc.DARs) > runmodel.MaxDARCount {
		return nil, &Error{Err: ErrTooManyDARs, Detail: darCountDetail(len(doc.DARs))}
	}
	if workspaceRoot == "" {
		return nil, ErrNoWorkspace
	}
	// root is the one confined workspace handle used for every walk
	// and every open below. Using one handle is what lets the open
	// be tied to the same directory the walk looked at. openErr
	// records why the workspace could not be opened.
	root, openErr := openWorkspace(workspaceRoot)
	if openErr != nil {
		return nil, openErr
	}
	// The close error is discarded: the handle is read-only and a
	// failed close cannot change a result that is already decided.
	defer func() { _ = root.Close() }()

	// dars collects the result in document order. Unit: one entry
	// per path. It is returned only if every path succeeds.
	dars := make([]DAR, 0, len(doc.DARs))
	// total is the running combined length of accepted archives.
	// Unit: bytes. It is checked before each read against
	// [runmodel.MaxDARAggregateBytes].
	var total int64
	// rel is each workspace-relative path, in document order.
	for _, rel := range doc.DARs {
		// data is the bytes of that path; err is why it failed.
		data, err := readDAR(root, rel, total)
		if err != nil {
			return nil, err
		}
		total += int64(len(data))
		dars = append(dars, DAR{Path: rel, Data: data})
	}
	return dars, nil
}

// readDAR walks rel, opens it, checks the open handle, and reads it.
// It is one iteration of [ReadDARs], split out so the file handle
// is closed by defer before the next path is processed.
//
// root is the open workspace handle shared by the whole call. It
// must be non-nil.
//
// rel is the workspace-relative DAR path from the document.
//
// already is the combined length of archives accepted earlier in
// this [ReadDARs] call. Unit: bytes. It is used to refuse this
// file before reading it when already plus the handle's size
// would exceed [runmodel.MaxDARAggregateBytes].
//
// The first result is the file content, at most [runmodel.MaxDARBytes]
// bytes, or nil on error.
//
// The error result is nil on success, or one of the *[Error]
// values listed on [ReadDARs].
func readDAR(root *os.Root, rel string, already int64) ([]byte, error) {
	// walked is the Lstat result for the leaf from the walk. It is
	// the identity the opened handle must match. err is the walk's
	// refusal, already an *Error.
	walked, err := checkDAR(root, rel)
	if err != nil {
		return nil, err
	}
	if afterDARWalk != nil {
		afterDARWalk(rel)
	}
	// file is the open read-only handle. O_NONBLOCK keeps a FIFO
	// swapped in after the walk from blocking this call (Unix
	// semantics, as in safeio.ReadFile); regularity is checked on
	// the handle below. openErr is why the open failed.
	file, openErr := root.OpenFile(filepath.FromSlash(rel), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if openErr != nil {
		if errors.Is(openErr, os.ErrNotExist) {
			return nil, &Error{Err: ErrMissingDAR, Detail: safeio.DisplayPath(rel)}
		}
		return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
	}
	// A read-only handle: the close error cannot change the result.
	defer func() { _ = file.Close() }()
	if afterDAROpen != nil {
		afterDAROpen(rel)
	}

	// opened describes the handle itself (fstat), not the path, so
	// a swap after the walk cannot make it describe a different
	// file than the one that will be read. statErr is why it failed.
	opened, statErr := file.Stat()
	if statErr != nil {
		return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
	}
	// Both checks are kept: SameFile rules out a different regular
	// file or a symlink target put in the leaf's place after the
	// walk, and the regular-file check rules out a directory or a
	// FIFO. In practice the regular-file check only changes the
	// outcome when SameFile cannot tell the files apart, that is,
	// when the filesystem reused the inode number; that reuse
	// depends on the filesystem and timing, and no test here
	// isolates this check on its own.
	if !opened.Mode().IsRegular() || !os.SameFile(walked, opened) {
		return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
	}
	if opened.Size() > runmodel.MaxDARBytes {
		return nil, &Error{Err: safeio.ErrTooLarge, Detail: safeio.DisplayPath(rel)}
	}
	// Refuse this file before reading it when its size would
	// push the running total past the aggregate cap. Stat's
	// size can be stale, so a second check runs after the read.
	if already+opened.Size() > runmodel.MaxDARAggregateBytes {
		return nil, &Error{Err: ErrDARAggregateTooLarge, Detail: safeio.DisplayPath(rel)}
	}
	// data is the bounded read from the same handle. Stat's size can
	// be stale by now, so the read enforces the per-file cap itself.
	data, readErr := readAtMost(file, runmodel.MaxDARBytes)
	if readErr != nil {
		// Both a too-large read and an I/O error are refused. Only
		// the too-large case keeps its own sentinel.
		if errors.Is(readErr, safeio.ErrTooLarge) {
			return nil, &Error{Err: safeio.ErrTooLarge, Detail: safeio.DisplayPath(rel)}
		}
		return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
	}
	// An empty archive cannot be uploaded, so it is refused here
	// (fail closed) rather than handed on. The check uses the
	// bytes just read, not Stat's size, because that size can be
	// stale by the time the read finishes.
	if len(data) == 0 {
		return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
	}
	// A stale Stat size that understated the file could pass
	// the pre-read check; this second check uses the bytes
	// actually read and still returns no partial result.
	if already+int64(len(data)) > runmodel.MaxDARAggregateBytes {
		return nil, &Error{Err: ErrDARAggregateTooLarge, Detail: safeio.DisplayPath(rel)}
	}
	return data, nil
}

// readAtMost reads r to its end but takes at most maxBytes+1 bytes, so an
// endless or oversized source cannot exhaust memory.
//
// r is the source, here an open DAR file.
//
// maxBytes is the largest allowed length. Unit: bytes. A source
// of exactly maxBytes bytes is accepted.
//
// The first result is everything read, at most maxBytes bytes, or nil
// on error. The error result is [safeio.ErrTooLarge] when more than
// maxBytes bytes were available, a read error from r, or nil.
func readAtMost(r io.Reader, maxBytes int64) ([]byte, error) {
	// data is at most maxBytes+1 bytes; the extra byte is how an
	// oversized source is told apart from one of exactly maxBytes.
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, safeio.ErrTooLarge
	}
	return data, nil
}
