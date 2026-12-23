// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package safeio reads and writes regular files inside a single, trusted
// directory using os.Root.
//
// Beginners can treat this as the only way cdx writes reports and
// JUnit XML to disk. ReadFile is the matching helper for reading a
// regular file inside a trusted directory. For writes, WriteFile opens
// the parent as a rooted directory, writes a temporary sibling, fsyncs,
// and renames the temp into place at mode 0600. For reads, ReadFile
// opens the workspace root with os.Root, verifies every path segment
// is a real directory or regular file, and reads at most maxBytes.
// Paths that contain "..", use an absolute path or leaf, have any
// cleaned path segment that starts with "-", or name a symlink (or any
// other non-regular file) are refused. Both directions cap payload size
// so huge inputs cannot exhaust disk or memory.
//
// # Role in the architecture
//
// artifact and junit (and any other package that must emit a file) call
// WriteFile instead of os.WriteFile. Callers that accept include or
// argument-file names from scenario files or CLI arguments should use
// ReadFile instead of os.ReadFile. Callers map ErrRefused and ErrTooLarge
// to exit 4. This package does not choose output paths or parse file
// content; the caller is responsible for both.
//
// # Design and why
//
// os.Root is used so a crafted relative path cannot walk out of the
// confined directory after the root is open. The directory itself must
// still be trusted: OpenRoot follows symlinks in the parent path. For
// WriteFile, callers, including the Planned --junit flag and report
// writers, must never take the destination path from a scenario file
// or other untrusted input. See docs/output-paths.md. For ReadFile the
// split is the other way: rootDir must be a trusted directory, and
// relPath is the name that may come from a scenario file or CLI
// argument.
//
// os.Root opens each path component with O_NOFOLLOW, then follows a
// symlink target that stays inside the root. On Unix, opening a FIFO
// (a named pipe) without a writer can block, so ReadFile inspects each
// path segment with root.Lstat before opening, opens the leaf
// non-blocking and refuses a non-regular file via descriptor Stat,
// and reads through an io.LimitReader bound so oversized files fail
// without unbounded allocation.
//
// For WriteFile, the write is atomic from the reader's point of view
// (temp file in the same directory, then rename) so a crash does not
// leave a half-written report at the final path. The temp name is random
// so two writers in the same directory do not collide. fsync is called
// before the rename so a machine crash is less likely to leave an empty
// or torn file.
//
// # Exported API
//
// WriteFile is the atomic write entry point, and ReadFile is the bounded,
// workspace-confined read entry point. MaxWriteBytes (8 MiB) is the
// default write size cap, shared with artifact and junit so a file write
// and an io.Writer write fail at the same bound. ErrRefused means the
// path or bound was rejected; ErrTooLarge means the payload exceeded the
// cap. DisplayPath and CleanFSErr are the path-cleaning helpers those
// write and read errors already use: DisplayPath cleans a path string
// for error text, and CleanFSErr rebuilds a path-bearing OS error so
// its path fields go through DisplayPath. They are exported so other
// packages, such as scenario, use the same one-line path cleaning as
// ReadFile and WriteFile.
//
// # What this package does not do
//
// It does not create parent directories, follow symlinks inside the root
// to a read or write target, write more than MaxWriteBytes, or read more
// than the caller's maxBytes limit. It does not delete leftover temp
// files from a previous crash; the caller owns the directory. The
// ReadFile Lstat walk and the later open are not atomic: a concurrent
// writer inside rootDir can still swap in an in-root symlink, which
// os.Root opens with O_NOFOLLOW and then follows if the target stays
// inside the root, or a FIFO, which on Unix is opened non-blocking
// and refused via descriptor Stat, and a hard link
// inside rootDir to a file outside it looks like an ordinary regular
// file and is read.
//
// CreateTree (create.go) is the create-only multi-file write used by
// "cdx new": it makes one new directory with Mkdir, every file inside it
// with O_CREATE|O_EXCL through an os.Root handle, sets exact modes 0755
// and 0644, and on any failure removes only what that call created. It
// never overwrites, follows or removes anything that existed before.
package safeio
