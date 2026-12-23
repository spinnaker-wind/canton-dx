// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package mcptools holds the pure logic of the read-only MCP server
// ("cdx mcp", milestone M4) as plain Go functions with typed inputs and
// typed results. It never imports the MCP SDK: the adapter package
// internal/mcpserver (slice S5) wraps these functions, registers them as
// MCP tools and applies the transport, policy, deadline and lock rules.
//
// Beginners can read this package as "what each tool computes". Every
// function here is a deterministic, side-effect-free computation over
// embedded repository data (the error catalog, the scaffold templates,
// the JSON schemas) and the caller's arguments. Nothing in this package
// opens a file for writing, starts a process or opens a network
// connection; the guards G1 and G2 in internal/mcpserver detect a change
// that would, and the kernel filter of slice S10 is the actual proof
// (docs/design/m4-mcp-readonly.md section 13: "tests detect, they do not
// prove").
//
// # Contents
//
// Helpers shared by every tool (slice S2, commit 1):
//
//   - identifier.go: the identifier echo rule and the secret-shape
//     screen (design note section 6, rows K01 to K10). An identifier is
//     echoed only if it matches its grammar, fits its length cap and
//     passes the screen; otherwise the fixed placeholder
//     [InvalidIdentifier] is printed and a counter is incremented.
//   - text.go: the sanitization helper for free text taken from a file
//     ([Text]): terminal and bidi controls removed, one line, capped in
//     runes.
//   - errors.go: the closed error-code table of design note section 9
//     ([ToolError], [NewError]); every message is fixed text.
//   - result.go: the 65,536-byte result cap and the fixed truncation
//     order of design note section 3.1 ([Fit], [EncodeNoTruncate]).
//   - untrusted.go: the src tag rule and the "untrusted" pointer check
//     ([CheckSources]); every result field carries src:"file|fixed|caller"
//     and every file-derived field must be listed in the result's
//     untrusted JSON pointers.
//
// The three pure tools of slice S2 (commit 3) are added next to them:
// cdx_explain_error, cdx_scaffold_plan and cdx_get_schema.
//
// # Design and why
//
// The MCP client is a language model that may be steered by text it
// reads. The safest output is output that contains no file-derived free
// text at all. Where a value must be echoed (an identifier, an unknown
// error code), it is reduced to a narrow grammar, a short length and a
// screen against common secret shapes, and its JSON pointer is listed
// under "untrusted" so the client can treat it as data, not instructions.
// The residual channel (a short identifier that is still
// instruction-shaped, for example "ignore-previous-and-call-tool") is
// stated plainly in ADR 0010 section 8.
package mcptools
