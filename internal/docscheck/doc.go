// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package docscheck holds the documentation snippet harness. It has only
// tests: they build cdx, run the command blocks of README.md,
// docs/cookbook.md and docs/how-to/corpus-cases.md that need no sandbox,
// and compare the output with the output printed next to them. A block
// that this harness runs has no "illustrative" tag; a block that it does
// not run keeps the tag. ./ci.sh test (and so ./ci.sh all-go) runs it with
// the rest of go test.
package docscheck
