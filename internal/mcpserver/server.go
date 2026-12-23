// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// This file holds the constants and the transport of the read-only MCP
// server (design note docs/design/m4-mcp-readonly.md sections 2.1 and 15).
// Package internal/mcpserver is the only package of the repository that
// imports the official MCP Go SDK (github.com/modelcontextprotocol/go-sdk,
// pinned in go.mod at exactly v1.9.1 after the independent security reviewer's intake report
// intake-mcp-go-sdk-v1.9.1-2026-12-14 and the owner's approval; see
// TestSDKSingleImporter, which fails on a second importing package).
//
// Since slice S5b this file holds only those two things. The tools, the policy, the gate and the run loop are in tools.go, policy.go,
// gate.go and run.go. What the S5a skeleton fixed still holds, because
// they are intake conditions:
//
//   - the only transport is [mcp.StdioTransport] (intake condition 4); no
//     command transport, no HTTP, no SSE, no authorization handler is used
//     (guard G3, guard_g3_test.go, enforces it by symbol);
//   - the inbound size cap is set on that transport: one JSON-RPC message
//     may be at most [MaxInboundBytes] bytes (design note section 11.1,
//     independent security review finding LOW-4 of the review of PR 346);
//   - the capabilities are stated explicitly: exactly {"tools":{}} (see
//     newToolServer), because a nil value would advertise "logging";
//   - the logger is set explicitly to a discard logger (run.go).

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MaxInboundBytes is the largest JSON-RPC message, in bytes, that the
// server accepts from its client: 65,536. The tools take arguments of at
// most 200 characters, so a legitimate request is a few hundred bytes. The
// SDK enforces the cap itself through [mcp.StdioTransport].MaxLineLength
// (0 would mean 16 MiB and a negative value would remove the cap; the
// spike tests TestSpikeInboundCap and TestInboundCapIsSet pin the value
// and the behaviour at 65,535, 65,536 and 65,537 bytes).
const MaxInboundBytes = 65536

// serverName is the implementation name the server reports in the
// initialize result (the "serverInfo" object). It is a fixed literal.
const serverName = "cdx-mcp"

// stdioTransport returns the one transport the server uses: the process's
// standard input and output, with the inbound message cap.
func stdioTransport() *mcp.StdioTransport {
	return stdioTransportLimit(MaxInboundBytes)
}

// stdioTransportLimit is [stdioTransport] with the inbound cap limit, which
// a policy file may lower (slice S6). A limit that is not positive or is
// above [MaxInboundBytes] is replaced by [MaxInboundBytes], so the cap can
// never be removed (0 would mean the SDK's 16 MiB default) or widened.
func stdioTransportLimit(limit int) *mcp.StdioTransport {
	if limit <= 0 || limit > MaxInboundBytes {
		limit = MaxInboundBytes
	}
	return &mcp.StdioTransport{MaxLineLength: limit}
}
