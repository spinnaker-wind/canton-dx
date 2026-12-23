// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package sanitize strips terminal, bidi, zero-width, and other
// invisible characters from text and JSON values before they are
// written to JUnit XML, reports, or other tool output.
//
// Beginners can think of this as a filter that makes untrusted
// strings safe to print. Ledger ids, party names, exercise
// results, and failure reasons can carry escape sequences or
// bidi overrides that would hide or rewrite a CI log. String
// walks a single string; Value walks a JSON-like value, including
// map keys, and returns a sanitized copy. Nothing in this package
// talks to a ledger or writes a file.
//
// # Role in the architecture
//
// artifact and junit call these helpers just before encoding.
// The CLI maps ErrCollision, ErrValue, ErrTooLarge, and
// ErrDuplicateKey to exit 4. The runner does not sanitize on
// the way in from the ledger; sanitizing is an output concern.
//
// # Design and why
//
// String is conservative: it removes CSI and other ECMA-48
// string sequences, then drops C0/C1 controls (keeping only tab
// and newline), bidi marks, zero-width characters, noncharacters,
// and invalid UTF-8. The exact set lives on the String comment.
// The goal is a log or report that cannot change terminal state
// or visually spoof a neighboring field, not a general Unicode
// normalizer.
//
// Value re-encodes with json.Decoder UseNumber, rejects
// duplicate JSON keys (the stdlib decoder would otherwise keep
// the last), walks the value, and sanitizes every string
// including map keys. Two keys that become the same after
// sanitizing are a collision (ErrCollision), not a silent merge.
// MaxValueBytes (8 MiB) and MaxValueNodes (100000) bound the
// walk so a huge or deeply nested payload cannot blow memory.
// MapKey is the single-key helper used when a package already
// has a string key in hand.
//
// # What this package does not do
//
// It does not escape HTML or XML (encoders do that), validate
// Daml or JSON Schema, or preserve the original bytes of a
// rejected value in the error (errors describe the problem
// without echoing the payload).
package sanitize
