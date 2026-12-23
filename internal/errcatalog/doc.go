// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package errcatalog is the curated catalog of Canton and Daml ledger
// error codes behind "cdx explain" (M3 slice S3, SPEC-cdx-v0.3.md
// section 9, independent security review finding M-4).
//
// # Role in the architecture
//
// A ledger rejection reaches cdx as a JSON Ledger API JsCantonError or a
// gRPC status. Its "code" is a Canton error id such as CONTRACT_NOT_FOUND.
// This package maps such an id to text that cdx wrote and reviewed: a one
// line summary, the likely Daml or system cause, what to try next, and
// links to the Canton documentation and source. The catalog never echoes
// server text, so nothing a remote ledger sends can reach a terminal
// through it.
//
// The command layer ("cdx explain", slice S4) calls [Embedded] once and
// then [Catalog.Lookup] (the input is a code) or [Catalog.Match] (the
// input is raw error text). A code the catalog does not hold is shown
// with [DisplayCode], which sanitizes, caps and quotes it.
//
// # The catalog file
//
// catalog.yaml in this directory is embedded in the binary with go:embed.
// SPEC section 14 names the location errors/catalog.yaml at the
// repository root, and go:embed cannot reach outside the package
// directory, so the root file is a byte for byte mirror and a test
// (TestRootMirrorIsByteIdentical) fails when the two differ. The catalog
// is never discovered from the working directory or read from disk at run
// time.
//
// # Hardening
//
// [Load] follows the hardened YAML pattern of internal/scenario, with a
// stricter byte policy:
//
//   - at most [MaxCatalogBytes] bytes, ASCII text only (line feed or
//     carriage return line feed as line ends); a NUL, any other control
//     byte, and any byte above 0x7E is refused, which also refuses invalid
//     UTF-8, a byte order mark, ANSI escapes and bidi controls;
//   - a node pass over the parsed tree that refuses anchors, aliases,
//     merge keys, explicit tags, nulls, a non-string key, a repeated key,
//     a key the format does not define, nesting deeper than 8 levels and
//     more than 5,000 nodes, before any typed decode;
//   - exactly one YAML document in both passes, and a strict typed decode
//     (KnownFields) into private structs;
//   - per field rules in [Entry]: a code pattern, a closed set of
//     categories, Canton category name, id and gRPC status that agree, a
//     length cap and a printable ASCII rule for every text, an https
//     allowlist for the two URLs, and unique codes and signals.
//
// Anything the loader cannot classify is refused (fail closed), and the
// errors it returns name only an entry number, a field name or a line
// number, never catalog or input text.
//
// # Matching without regular expressions
//
// [Catalog.Match] never compiles or runs a pattern taken from the catalog
// or from the input. It scans the input once for whole word tokens that
// equal a catalog code, then falls back to the literal phrases in each
// entry's "signals" list, found with strings.Index. The input is capped at
// [MaxInputBytes], so the work is bounded by the input size times the
// (small, validated) number of signals.
//
// # What this package does not do
//
// It does not open a network connection, start a process, use a template
// engine, or read the file system. TestImportGuard enforces that by
// refusing the imports net, net/http, os/exec, syscall, text/template,
// html/template, internal/ledger and internal/backend, and
// TestImportGuardTwin proves the guard catches a planted one.
package errcatalog
