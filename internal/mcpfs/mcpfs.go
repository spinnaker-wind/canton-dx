// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// Error kinds of a read (see the package documentation). Their text is
// fixed and contains no path.
var (
	// ErrPath: the path fails the grammar, or names a symlink, a FIFO, a
	// directory, a device or another non-regular file, or a hard-linked
	// file.
	ErrPath = errors.New("mcpfs: path refused")
	// ErrNotFound: the file does not exist.
	ErrNotFound = errors.New("mcpfs: file not found")
	// ErrTooLarge: the file is over the caller's byte cap.
	ErrTooLarge = errors.New("mcpfs: file too large")
	// ErrWorkspaceChanged: the workspace directory is no longer the
	// pinned one (checked before and after the read).
	ErrWorkspaceChanged = errors.New("mcpfs: workspace changed")
	// ErrRead: any other read failure.
	ErrRead = errors.New("mcpfs: read failed")
)

// Start-up refusals of the --workspace flag (design note section 8 item
// 2). Their text is fixed and never contains the path.
var (
	// ErrWorkspaceMissing: --workspace was not given or is empty (exit 4).
	ErrWorkspaceMissing = errors.New("mcpfs: --workspace is required")
	// ErrWorkspaceRelative: the value is not an absolute path (exit 4).
	ErrWorkspaceRelative = errors.New("mcpfs: --workspace must be an absolute path")
	// ErrWorkspaceRoot: the value is the file-system root "/" (exit 4).
	ErrWorkspaceRoot = errors.New("mcpfs: --workspace must not be the file-system root")
	// ErrWorkspaceNotDir: the value is not an existing directory (exit 2).
	ErrWorkspaceNotDir = errors.New("mcpfs: --workspace is not an existing directory")
	// ErrNoReader: Open was given a nil reader (a programming error).
	ErrNoReader = errors.New("mcpfs: reader is required")
)

// MaxPathLen is the longest relative path accepted, in bytes (the
// grammar is ASCII, so bytes equal characters).
const MaxPathLen = 200

// Reader is the reader seam (design note section 8 item 7): read at most
// maxBytes of rel inside root. Production wires [SafeReader]; the X4
// failing twin wires a naive os.ReadFile and the negative set must fail.
type Reader func(root, rel string, maxBytes int64) ([]byte, error)

// SafeReader is the production reader, safeio.ReadFileNoHardLink: every
// confinement rule of safeio.ReadFile plus the refusal of a file with more
// than one hard link, checked on the opened descriptor (M4-S4).
//
// It takes the root directory as an argument, so it is a root chooser:
// guard G2 refuses every reference to it (and to [Open]) from the other
// guarded packages (M4-S4 follow-up, independent security review MEDIUM-2). Only this package
// and the host (cmd/cdx/mcpcmd.go, which parses --workspace) may name it;
// the tools receive the finished *[Workspace].
var SafeReader Reader = safeio.ReadFileNoHardLink

// StartExitCode returns the process exit code for a start-up refusal of
// [ParseWorkspaceFlag] or [Open]: 4 (usage) for a missing, relative or
// root workspace, 2 (environment) for one that is not an existing
// directory, and 0 for any other error (the caller decides). The numbers
// follow design note section 10 (V1 exit 4, V5 exit 2).
func StartExitCode(err error) int {
	switch {
	case errors.Is(err, ErrWorkspaceMissing), errors.Is(err, ErrWorkspaceRelative), errors.Is(err, ErrWorkspaceRoot):
		return 4
	case errors.Is(err, ErrWorkspaceNotDir):
		return 2
	}
	return 0
}

// ParseWorkspaceFlag applies the lexical start-up rules to the value of
// --workspace (set reports whether the flag was given). It returns the
// cleaned absolute path. It does not touch the file system.
func ParseWorkspaceFlag(set bool, value string) (string, error) {
	if !set || value == "" {
		return "", ErrWorkspaceMissing
	}
	if !filepath.IsAbs(value) {
		return "", ErrWorkspaceRelative
	}
	clean := filepath.Clean(value)
	if clean == string(filepath.Separator) || filepath.Dir(clean) == clean {
		return "", ErrWorkspaceRoot
	}
	return clean, nil
}

// Workspace is an opened, pinned workspace. It holds no file descriptor:
// only the cleaned path, the pinned FileInfo and the reader.
type Workspace struct {
	// dir is the cleaned absolute workspace path.
	dir string
	// pin is the FileInfo taken by Open; os.SameFile compares device
	// and inode with a fresh os.Stat.
	pin os.FileInfo
	// read is the reader seam.
	read Reader
}

// Open applies [ParseWorkspaceFlag] to dir, checks that it is an existing
// directory (following a symlink to it, because the host chose it) and
// pins it. read must not be nil.
//
// Open lets its caller choose the directory the server reads, so only the
// host calls it; guard G2 refuses a reference to it from every other
// guarded package (see [SafeReader]). Test files may call it over a
// temporary directory.
func Open(dir string, read Reader) (*Workspace, error) {
	if read == nil {
		return nil, ErrNoReader
	}
	clean, err := ParseWorkspaceFlag(true, dir)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(clean)
	if err != nil || !fi.IsDir() {
		return nil, ErrWorkspaceNotDir
	}
	return &Workspace{dir: clean, pin: fi, read: read}, nil
}

// CheckPath applies the path grammar of design note section 8, plus the
// dot-path rule (M4S4-D-dotpaths), to rel and
// returns nil or [ErrPath]. Tools add their own suffix rule on top (for
// example ".scenario.yaml").
func CheckPath(rel string) error {
	if rel == "" || len(rel) > MaxPathLen {
		return ErrPath
	}
	for i := 0; i < len(rel); i++ {
		c := rel[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '/' || c == '-'
		if !ok {
			return ErrPath
		}
	}
	for _, seg := range strings.Split(rel, "/") {
		// An empty segment comes from a leading "/", a "//" or a trailing
		// "/".
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, "-") {
			return ErrPath
		}
		// Decision M4S4-D-dotpaths: any segment that starts with "." is
		// refused (".git/config", ".env", ".ssh/id_rsa", ".daml/...").
		// Hidden entries of a workspace hold credentials and repository
		// internals that no tool needs, so the default is deny. The
		// segments "." and ".." are already refused above; a dot inside a
		// name ("a.scenario.yaml", "run.report.json") is fine.
		if seg[0] == '.' {
			return ErrPath
		}
	}
	return nil
}

// ReadFile reads rel inside the workspace, at most maxBytes bytes, under
// every rule of the package documentation. On any error the result is
// nil and the error wraps one kind of the closed set.
func (w *Workspace) ReadFile(rel string, maxBytes int64) ([]byte, error) {
	if err := CheckPath(rel); err != nil {
		return nil, err
	}
	if err := w.checkPin(); err != nil {
		return nil, err
	}
	data, err := w.read(w.dir, rel, maxBytes)
	if err != nil {
		return nil, mapReadErr(err)
	}
	// After the read: the workspace must still be the pinned directory
	// (R3-5); otherwise the bytes are discarded.
	if err := w.checkPin(); err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		// A reader that ignores the cap is refused here as well.
		return nil, ErrTooLarge
	}
	return data, nil
}

// checkPin compares the workspace with the pinned FileInfo.
func (w *Workspace) checkPin() error {
	fi, err := os.Stat(w.dir)
	if err != nil || !os.SameFile(fi, w.pin) {
		return ErrWorkspaceChanged
	}
	return nil
}

// mapReadErr maps a reader error to the closed kinds without keeping its
// text.
func mapReadErr(err error) error {
	switch {
	case errors.Is(err, ErrPath):
		// A reader wrapper may refuse a path itself (the roots of a
		// policy file, slice S6, internal/mcppolicy).
		return ErrPath
	case errors.Is(err, safeio.ErrTooLarge):
		return ErrTooLarge
	case errors.Is(err, safeio.ErrRefused):
		return ErrPath
	case errors.Is(err, os.ErrNotExist):
		return ErrNotFound
	}
	return ErrRead
}
