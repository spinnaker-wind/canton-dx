// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package mcpserver will be the MCP adapter of the read-only server
// ("cdx mcp", milestone M4): the only package that imports the official
// MCP Go SDK (docs/design/m4-mcp-readonly.md section 2.1). It registers
// the pure tools of internal/mcptools, declares the explicit
// capabilities, applies the default-deny policy, the limits, the recover
// middleware and the fixed logger.
//
// # State in slice S5a
//
// Slice S5a is the only slice that adds the SDK. server.go is the whole
// production code: a skeleton server with explicit empty capabilities, no
// tool, and the one allowed transport (the SDK's stdio transport) with the
// 65,536-byte inbound cap. It is the only file of the repository that
// imports the SDK, and sdk_gate_test.go fails if any file outside this
// directory does (TestSDKSingleImporter) or if go.mod or go.sum differ from
// the independent security reviewer's intake of exactly v1.9.1 (TestDependencyPins). Slice S5b adds
// the adapter behaviour (tool registration, policy, limits, recover
// middleware, stderr vocabulary).
//
// Because this package is guarded, the SDK enters the guards' view: the
// guards G1 and G2 below record its packages and calls in their allowlist
// files, and G1 carries reviewed, pinned exceptions for the SDK's imports
// of os/exec (only the SDK's mcp package; client-side code that the linker
// drops from a stdio server), net and net/http (SDK, OAuth helper and
// standard library only), unsafe (the SDK's JSON helpers) and
// golang.org/x/sys/cpu (the three segmentio/asm CPU packages). Everything
// that is not on those lists still fails.
//
// # State in slice S2 (guards; unchanged by S5a except for the exceptions)
//
// The package holds the test-only guards G1 and G2 of design note section
// 13, with their committed allowlist files:
//
//   - testdata/closure.txt: the G1 closure list. Every non-standard
//     package in the import closure of the guarded packages, every package
//     of the closure that imports net or net/http, every non-standard
//     package that imports unsafe, and the pinned ignored files (files a
//     build constraint excludes) of the guarded packages.
//
//   - testdata/calls.txt: the G2 callee list. Every function or method
//     outside the guarded packages that their non-test code calls or
//     references.
//
//   - testdata/mcpfs-exports.txt (since S5a, independent security review LOW-A of PR 353): the
//     pinned exported API of internal/mcpfs, so that a new exported wrapper
//     or alias of the root-choosing names Open and SafeReader is an allowlist
//     diff and not a silent pass (guard_exports_test.go).
//
// The guarded packages are every package matching ./internal/mcp...
// (today internal/mcptools and this package; internal/mcpfs and
// internal/mcppolicy join automatically when they are created, and the
// closure file must then list them). cmd/cdx/mcpcmd.go is covered by
// guard G4 in slice S5c. Both files are guard-allowlist files: a change to
// either is a security-relevant diff that the independent security reviewer reads in full.
//
// # What the guards are, and are not
//
// The guards detect realistic bugs: a handler that starts a process, an
// accidental network import, a stray write. They do not prove that the
// server cannot spawn or connect: the shipped binary links os/exec and
// net/http for other subcommands. The kernel filter of slice S10 is the
// proof ("tests detect, they do not prove").
//
// The guards use the Go standard library only: "go list -deps -json"
// (with CGO_ENABLED=0, GOFLAGS=-mod=readonly, GOPROXY=off and
// GOTOOLCHAIN=local, so it never downloads), go/parser, go/types and the
// gc importer fed with the export data that "go list -export" reports.
// golang.org/x/tools/go/packages is deliberately not used: it would add a
// module outside the dependency intake.
//
// # Updating the allowlist files
//
// When a guard fails because a list differs, the failure message prints
// the complete expected file. Review every changed line (a new package, a
// new callee), then replace the committed file with it in the same commit
// as the code change. The tests never write the files themselves.
package mcpserver
