// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package scenario holds a parsed scenario document and checks it
// before a sandbox is started.
//
// # Role in the architecture
//
// The runner walks an already in-memory list of steps against a
// ledger. This package sits in front of that walk. It is the
// document (including DAR paths, users, and secrets that the
// runner type does not hold) and the pre-boot checks. A DAR path
// is a path to a Daml archive (a compiled package the ledger can
// load). A caller typically builds a [Document], calls [Validate],
// calls [ReadDARs] when it needs the archive bytes, maps stable
// fields with [Document.ToRunner], or with
// [Document.ToRunnerWithDARs] to hand on those bytes, and then
// calls runner.Run. A
// size-capped loader ([LoadFile], [LoadReader], [ReadCapped]) and
// a strict YAML parser for the scenario file format
// ([YAMLLoader]) are part of this package. The parser's accepted
// keys and refusals are listed on [YAMLLoader].
//
// This package may import internal/runner and internal/safeio.
// internal/runner must never import this package: the runner stays
// an in-memory document, and this package can change without
// editing runner files.
//
// # What this package does not do
//
// It does not start a sandbox, submit commands, or evaluate
// expected failures or invariants beyond what the runner already
// does. It does not start the run. Refusing unknown document
// keys is a property of [YAMLLoader], not of [Validate], and
// [YAMLLoader] never calls [Validate].
//
// # Assertions
//
// The assertion keys of the scenario format (a step's expect block
// and the top-level invariants list, criterion M2-X1) are read and
// checked here and stored on [Step.Expect] and [Document.Invariants];
// nothing in this package evaluates them, and [Document.ToRunner]
// does not copy them. The rules are in expect.go and in the design
// note docs/design/m2-x1-scenario-schema.md, and the published schema
// is schemas/scenario.v1.json. [YAMLLoader] runs the same assertion
// check as [Validate], so a bad party name or category is refused
// before the build.
//
// # Pre-boot checks
//
// [Validate] requires at least one step, a unique legal id and
// exactly one of Create or Exercise on every step, that declared
// party names are non-empty and unique, a non-empty ActAs on
// every step, that every ActAs party is declared on the
// document, that a non-empty Step.User is a legal Ledger API
// user id and is declared in Users, that no parsed secret
// string contains a '#' character, and that every DAR path
// exists as a regular file inside the workspace root and that
// the list is no longer than [runner.MaxDARCount]. A step's
// Disclose list is allowed only on an exercise step, and each of its
// selectors must name an earlier step, like Exercise.Contract.
// An unquoted '#' is treated as a comment by the Human-Optimized
// Config Object Notation (HOCON) config consumer, so a '#' in a
// secret would silently truncate the value.
//
// DAR paths are checked per segment inside the workspace root.
// An empty path, an empty segment, an absolute path or volume
// name, a NUL byte, a backslash, a segment that is ".", ".." or
// starts with "-", a symlink or non-directory in the middle, and
// a leaf that is not a regular file are invalid. A missing
// segment, including a missing leaf, is reported as missing.
// This check is a pre-boot early warning: Validate closes its
// handle after the look, so a swap before a later open is not
// covered, and a later safeio.ReadFile call applies that
// package's own path rules, which are not the same set. This walk
// also refuses a "." segment, a backslash on every platform, and
// a segment that starts with "-".
//
// # Reading DARs at use
//
// [ReadDARs] is the step a caller must run after [Validate] to get
// the archive bytes; it does not call Validate itself. It repeats
// the walk, then opens each leaf under one os.Root with a
// non-blocking open, checks the open handle (regular file, and the
// same file the walk saw), and reads it with a per-file size cap
// ([runner.MaxDARBytes]) from that handle. A list longer than
// [runner.MaxDARCount] is refused with [ErrTooManyDARs] before
// any path is opened. A running total that would exceed
// [runner.MaxDARAggregateBytes] is refused with
// [ErrDARAggregateTooLarge] before the file that would cross
// the cap is read (using the opened handle's size), and again
// after the read if that size was stale; no partial result is
// returned. A
// zero-byte file is refused with [ErrInvalidDAR]. A rename-over
// or a non-regular
// replacement after the walk is refused, not read. A
// delete-and-recreate of another regular file often is not;
// see [ReadDARs]. The bytes come back as [DAR] values so the
// caller can hand them on without opening the path again. The walk
// and the open remain two steps; ReadDARs makes a swap
// detectable, not impossible. The guarantee that a swap is refused
// without hanging, including a swap to a FIFO, is Unix-specific.
//
// Fail closed: unrecognized or unverifiable input takes the safe
// failure. A loader that returns a nil document with a nil error
// is refused ([ErrNilDocument]). Root-relative safe file access:
// DAR paths are interpreted inside the workspace root, never as
// host-absolute locations.
package scenario
