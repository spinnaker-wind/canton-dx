// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package mcpfs is the workspace layer of the read-only MCP server
// ("cdx mcp", milestone M4, slice S3): the only M4 package that opens
// files. It implements docs/design/m4-mcp-readonly.md section 8 and plan
// section 4.3 (the X4 confinement rules).
//
// Beginners can read it as "the one door through which a tool may read a
// file, and only a file the human's workspace contains". A tool never
// receives a file handle or a directory listing: it hands mcpfs a short
// relative path that the agent was told by the human, and gets back
// either the bytes (at most a cap) or one of a few fixed error kinds.
//
// # Rules, in the order a read applies them
//
//  1. Mandatory, absolute, pinned workspace. [ParseWorkspaceFlag] refuses a
//     missing --workspace, a relative path and "/" (exit 4, stderr V1),
//     and [Open] refuses a path that is not an existing directory (exit 2,
//     V5). There is no default (no current directory, no home check).
//     [Open] keeps the directory's os.FileInfo; before and after every
//     read the directory is stat-ed again and compared with os.SameFile
//     (device and inode). A mismatch before the read refuses the call; a
//     mismatch after the read discards the bytes (independent security review leftover R3-5).
//     Both give [ErrWorkspaceChanged].
//  2. Path grammar first ([CheckPath]): 1 to 200 characters of
//     A-Z a-z 0-9 _ . / -; no leading "/", no empty segment (so no "//"
//     and no trailing "/"), no "." or ".." segment, no segment starting
//     with "-" or "." (decision M4S4-D-dotpaths: hidden entries such as
//     ".git/config" and ".env" are refused by default). Backslash, NUL and every control character are outside
//     the alphabet. Failure gives [ErrPath].
//  3. Hard-link refusal (Unix): a regular file whose link count is above
//     1 is refused with [ErrPath], because a hard link inside the
//     workspace to a file outside it looks like an ordinary file. A
//     legitimately hard-linked file is refused too. The count is read by
//     safeio.ReadFileNoHardLink from the opened descriptor (fstat), so it
//     describes the inode that is read, not a path that could be swapped.
//     On platforms whose FileInfo carries no link count (Windows) the
//     check is skipped; that residual is documented in the design note.
//  4. The read itself goes through the reader seam ([Reader]). Production
//     wires safeio.ReadFileNoHardLink, which refuses symlinks at every segment,
//     directories, FIFOs and other non-regular files, and reads at most
//     cap+1 bytes. Its errors are mapped to the closed kinds below; no
//     operating-system error text leaves this package.
//  5. No listing, no glob, no search: the package has no such function.
//
// # Error kinds
//
// Every failure wraps exactly one of [ErrPath], [ErrNotFound],
// [ErrTooLarge], [ErrWorkspaceChanged] or [ErrRead]; the tool layer maps
// them to CDX-E-MCP-PATH, -NOT-FOUND, -TOO-LARGE, -WORKSPACE and
// -INTERNAL. The error values carry no path and no OS text.
//
// # Residuals (stated, tested where testable)
//
// The workspace is a host-chosen, trusted directory. safeio re-opens the
// root by path on each call, so a window remains between the pin check
// and that open, and between safeio's segment walk and its open an
// in-root symlink swapped in is followed (os.Root only blocks targets
// outside the root). A swap to an outside target never returns outside
// content.
package mcpfs
