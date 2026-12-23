// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package safeio

// This file holds CreateTree, the create-only multi-file write that
// "cdx new" uses to scaffold a project (M3 slice S1, independent security review finding
// M-3). It is security-sensitive: it writes a tree of new files under a
// directory the user named, so it must never overwrite, follow or
// remove anything that existed before the call.
//
// Design pattern: "create exclusively, remember what you made, undo
// only that". Every directory is made with Mkdir (which fails when the
// name exists, whatever it is) and every file with
// O_CREATE|O_EXCL (which fails when the name exists, and never follows
// a symbolic link at the last element). Each successful creation is
// appended to a journal. If any later step fails, the journal is
// replayed in reverse and only those entries are removed, through the
// same os.Root handles, so a pre-existing sibling of the new directory
// is never touched and a removal can never leave the root.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// ErrExists is returned by [CreateTree] when the target directory name
// already exists in the parent directory as anything at all: a regular
// file, a directory (empty or not), a symbolic link (to a directory, to
// a file, or dangling), or any other kind of entry. It wraps
// [ErrRefused], so errors.Is(err, ErrRefused) is also true.
var ErrExists = fmt.Errorf("%w: target already exists", ErrRefused)

// MaxTreeFiles is the largest number of files one [CreateTree] call
// writes. A scaffold has about ten; the cap keeps a bug in a caller from
// filling a disk with tiny files.
const MaxTreeFiles = 128

// MaxTreeBytes is the largest total payload, in bytes, of one
// [CreateTree] call (1 MiB). Each file is also capped by
// [MaxWriteBytes].
const MaxTreeBytes = 1 << 20

// TreeDirMode and TreeFileMode are the exact permission bits that
// [CreateTree] gives every directory and file it creates: rwxr-xr-x and
// rw-r--r--. They are set with an explicit chmod after creation, so the
// result is the same under every umask; neither mode is group- or
// world-writable, and no file gets an execute, setuid, setgid or sticky
// bit.
const (
	TreeDirMode  fs.FileMode = 0o755
	TreeFileMode fs.FileMode = 0o644
)

// TreeFile is one file that [CreateTree] writes.
type TreeFile struct {
	// Path is the file's location inside the new directory. Format: a
	// relative, slash-separated path such as "daml/Main.daml". Every
	// segment must be non-empty, must not be "." or "..", must not
	// start with "-", and must not contain a backslash, a colon, NUL or
	// any other control character. Parent directories are created as
	// needed. Two files may not share a Path, and a Path may not be the
	// parent directory of another file.
	Path string
	// Data is the exact content to write. Unit: bytes. At most
	// [MaxWriteBytes] per file and [MaxTreeBytes] for the whole tree.
	Data []byte
}

// createTreeFault, when non-nil, is called before each creation step of
// CreateTree with the step's journal index (0 is the target directory)
// and the slash path being created ("" for the target directory). A
// non-nil result makes that step fail as if the operating system had
// refused it. It is a test-only hook, nil in production, used to prove
// that rollback removes exactly what the call created. It is
// unsynchronized: tests that set it must not run in parallel and must
// restore nil with t.Cleanup.
var createTreeFault func(step int, rel string) error

// CreateTree creates the directory name inside parentDir and writes
// files into it, creating nothing outside that new directory and
// changing nothing that existed before the call.
//
// parentDir is the trusted directory that receives the new project,
// for example "." (the process working directory). It is opened with
// [os.OpenRoot]; every later operation goes through that handle, so a
// path can never escape it.
//
// name is the single directory name to create, for example
// "my-project". It must be one path segment that passes the same
// segment rules as [TreeFile.Path]. Callers apply their own, stricter
// name policy first (for "cdx new", internal/scaffold.ValidateName).
//
// files is the tree to write, in any order. It must hold between 1 and
// [MaxTreeFiles] entries. The slice is not modified.
//
// Behavior:
//   - name is created with Mkdir and mode [TreeDirMode]. If anything
//     already has that name the call fails with [ErrExists] and
//     nothing is written.
//   - Parent directories inside the new directory are created with
//     Mkdir, files with O_WRONLY|O_CREATE|O_EXCL; both then get their
//     exact mode ([TreeDirMode], [TreeFileMode]) and every file is
//     fsync'd before it is closed.
//   - On any failure after the new directory was made, every directory
//     and file this call created is removed in reverse order of
//     creation, and the new directory last. Nothing else is removed:
//     no RemoveAll, no removal by a user-supplied path.
//
// The error result is nil on success. Otherwise it wraps [ErrExists],
// [ErrRefused] (a bad name or file path, a duplicate, or a target that
// stopped being the directory this call made), [ErrTooLarge], or the
// underlying os error, and if rollback itself failed it also joins the
// rollback errors. Path text in errors goes through displayPath, so
// control characters cannot reach a terminal.
func CreateTree(parentDir, name string, files []TreeFile) error {
	if err := checkTreeSegment(name); err != nil {
		return fmt.Errorf("%w: directory name %s: %v", ErrRefused, displayPath(name), err)
	}
	// plan is the ordered list of directories and files to create
	// inside the new directory, already validated.
	plan, err := planTree(files)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(parentDir)
	if err != nil {
		return cleanFSErr(err)
	}
	defer func() { _ = root.Close() }()

	if err := fault(0, ""); err != nil {
		return err
	}
	if err := root.Mkdir(name, TreeDirMode); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s", ErrExists, displayPath(name))
		}
		return cleanFSErr(err)
	}
	// From here on the target directory exists and belongs to this
	// call; every failure path must roll back.
	sub, err := openOwnDir(root, name)
	if err != nil {
		return errors.Join(err, rollbackTarget(root, name))
	}
	// journal lists, in creation order, the slash paths this call
	// created inside sub. Rollback walks it backwards.
	var journal []string
	if werr := writePlan(sub, plan, &journal); werr != nil {
		rb := rollbackJournal(sub, journal)
		_ = sub.Close()
		return errors.Join(werr, rb, rollbackTarget(root, name))
	}
	syncDir(sub)
	if err := sub.Close(); err != nil {
		return cleanFSErr(err)
	}
	syncDir(root)
	return nil
}

// treeEntry is one step of a CreateTree plan: a directory to make or a
// file to write.
type treeEntry struct {
	// rel is the slash path inside the new directory.
	rel string
	// dir is true for a directory, false for a file.
	dir bool
	// data is the file content; nil for a directory.
	data []byte
}

// planTree validates files and returns the creation order: for each
// file, sorted by path, its missing parent directories first and then
// the file itself. Sorting makes the order, and so the journal, the
// same on every run.
//
// The error result wraps [ErrRefused] for a bad, duplicate or
// conflicting path or a bad count, and [ErrTooLarge] for an oversized
// payload.
func planTree(files []TreeFile) ([]treeEntry, error) {
	if len(files) == 0 || len(files) > MaxTreeFiles {
		return nil, fmt.Errorf("%w: tree must hold 1 to %d files, got %d", ErrRefused, MaxTreeFiles, len(files))
	}
	// sorted is a copy of files ordered by Path, so the caller's slice
	// is left as it was.
	sorted := slices.Clone(files)
	slices.SortFunc(sorted, func(a, b TreeFile) int { return strings.Compare(a.Path, b.Path) })
	// filesSeen and dirsSeen record every file path and every
	// directory path already planned, to refuse duplicates and a path
	// that is both a file and a directory.
	filesSeen := map[string]bool{}
	dirsSeen := map[string]bool{}
	// total is the running payload size in bytes.
	total := 0
	var plan []treeEntry
	for _, f := range sorted {
		if err := checkTreePath(f.Path); err != nil {
			return nil, fmt.Errorf("%w: file path %s: %v", ErrRefused, displayPath(f.Path), err)
		}
		if len(f.Data) > MaxWriteBytes {
			return nil, fmt.Errorf("%w: %s is %d bytes (cap %d)", ErrTooLarge, displayPath(f.Path), len(f.Data), MaxWriteBytes)
		}
		total += len(f.Data)
		if total > MaxTreeBytes {
			return nil, fmt.Errorf("%w: tree is over %d bytes", ErrTooLarge, MaxTreeBytes)
		}
		if filesSeen[f.Path] || dirsSeen[f.Path] {
			return nil, fmt.Errorf("%w: duplicate or conflicting path %s", ErrRefused, displayPath(f.Path))
		}
		// segs are the path's segments; every prefix of them except
		// the last is a directory that must exist before the file.
		segs := strings.Split(f.Path, "/")
		for i := 1; i < len(segs); i++ {
			d := strings.Join(segs[:i], "/")
			if filesSeen[d] {
				return nil, fmt.Errorf("%w: %s is both a file and a directory", ErrRefused, displayPath(d))
			}
			if !dirsSeen[d] {
				dirsSeen[d] = true
				plan = append(plan, treeEntry{rel: d, dir: true})
			}
		}
		filesSeen[f.Path] = true
		plan = append(plan, treeEntry{rel: f.Path, data: f.Data})
	}
	return plan, nil
}

// checkTreePath reports why p is not an acceptable TreeFile.Path, or
// nil. p must be relative, slash-separated, already clean, and every
// segment must pass checkTreeSegment.
func checkTreePath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || path.Clean(p) != p {
		return errors.New("not a clean relative path")
	}
	for _, s := range strings.Split(p, "/") {
		if err := checkTreeSegment(s); err != nil {
			return err
		}
	}
	return nil
}

// checkTreeSegment reports why s is not an acceptable single path
// segment, or nil. Refused: empty, "." and "..", a leading "-" (it
// reads as an option to other tools), a slash or backslash, a colon
// (a Windows drive or stream separator), and NUL, DEL or any other
// control character.
func checkTreeSegment(s string) error {
	switch {
	case s == "" || s == "." || s == "..":
		return errors.New("empty, \".\" or \"..\" segment")
	case strings.HasPrefix(s, "-"):
		return errors.New("segment starts with \"-\"")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == ':' {
			return errors.New("separator, colon or control character in segment")
		}
	}
	return nil
}

// openOwnDir opens name inside root as a new root and checks that it is
// still the directory this call just made: it must be a real directory
// (Lstat, so a symbolic link swapped in after Mkdir is refused) and the
// same file as the opened handle. A failure wraps [ErrRefused] or the
// os error.
func openOwnDir(root *os.Root, name string) (*os.Root, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, cleanFSErr(err)
	}
	if !before.IsDir() || before.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %s is no longer the directory just created", ErrRefused, displayPath(name))
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return nil, cleanFSErr(err)
	}
	opened, err := sub.Stat(".")
	if err != nil || !os.SameFile(before, opened) {
		_ = sub.Close()
		return nil, fmt.Errorf("%w: %s changed while it was opened", ErrRefused, displayPath(name))
	}
	return sub, nil
}

// writePlan creates every entry of plan inside sub, appending each
// created path to *journal as soon as it exists, so rollback knows about
// a file even when a later write or chmod of that same file fails.
func writePlan(sub *os.Root, plan []treeEntry, journal *[]string) error {
	for i, e := range plan {
		if err := fault(i+1, e.rel); err != nil {
			return err
		}
		if e.dir {
			if err := sub.Mkdir(e.rel, TreeDirMode); err != nil {
				return cleanFSErr(err)
			}
			*journal = append(*journal, e.rel)
			if err := sub.Chmod(e.rel, TreeDirMode); err != nil {
				return cleanFSErr(err)
			}
			continue
		}
		f, err := sub.OpenFile(e.rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, TreeFileMode)
		if err != nil {
			return cleanFSErr(err)
		}
		*journal = append(*journal, e.rel)
		_, werr := f.Write(e.data)
		if werr == nil {
			werr = f.Chmod(TreeFileMode)
		}
		if werr == nil {
			werr = f.Sync()
		}
		cerr := f.Close()
		if werr != nil {
			return cleanFSErr(werr)
		}
		if cerr != nil {
			return cleanFSErr(cerr)
		}
	}
	return nil
}

// fault runs the test hook createTreeFault when it is set. It returns
// nil in production.
func fault(step int, rel string) error {
	if createTreeFault == nil {
		return nil
	}
	return createTreeFault(step, rel)
}

// rollbackJournal removes, in reverse order, every path in journal from
// sub. Each removal is a single Remove of a path this call created, so
// it can only delete an empty directory or a file this call wrote. The
// result joins every removal error, or is nil.
func rollbackJournal(sub *os.Root, journal []string) error {
	var errs []error
	for i := len(journal) - 1; i >= 0; i-- {
		if err := sub.Remove(journal[i]); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("rollback: %w", cleanFSErr(err)))
		}
	}
	return errors.Join(errs...)
}

// rollbackTarget removes the new, by now empty, target directory name
// from root. Remove refuses a non-empty directory, so this can never
// delete content this call did not create.
func rollbackTarget(root *os.Root, name string) error {
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("rollback: %w", cleanFSErr(err))
	}
	return nil
}
