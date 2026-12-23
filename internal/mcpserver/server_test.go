// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Smoke tests of the S5a skeleton (server.go): the server starts, answers
// the MCP handshake over an in-memory transport, advertises no capability,
// registers no tool, and ends cleanly when the client goes away. The
// spike tests of slice S5a (spike_test.go) record the SDK's finer behaviour.

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spinnaker-wind/canton-dx/internal/version"
)

// connectInMemory starts the skeleton server on one end of an in-memory
// pipe and connects a client to the other. It returns the client session
// and a channel that receives the error of the server's Run once the
// session has ended. The test fails if the server does not end within five
// seconds of the client closing.
func connectInMemory(t *testing.T) (*mcp.ClientSession, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	ct, st := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- run(ctx, st) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	return cs, done
}

// TestSkeletonHandshake checks the initialize result of the skeleton: the
// fixed server name, the cdx version, and empty capabilities (no logging,
// no tools, no prompts, no resources).
func TestSkeletonHandshake(t *testing.T) {
	cs, done := connectInMemory(t)
	res := cs.InitializeResult()
	if res == nil || res.ServerInfo == nil {
		t.Fatalf("no initialize result: %+v", res)
	}
	if res.ServerInfo.Name != "cdx-mcp" || res.ServerInfo.Version != version.Version {
		t.Errorf("serverInfo = %+v, want name cdx-mcp and version %q", res.ServerInfo, version.Version)
	}
	c := res.Capabilities
	if c == nil {
		t.Fatal("capabilities missing")
	}
	// Logging is deprecated in the SDK (protocol 2026-07-28, SEP-2577) but the
	// skeleton must still prove that it does not advertise it, so the
	// deprecated field is read on purpose here.
	if c.Logging != nil || c.Tools != nil || c.Prompts != nil || c.Resources != nil || c.Completions != nil { //nolint:staticcheck // SA1019: reading the deprecated Logging field is the point of this check
		t.Errorf("the skeleton advertises capabilities: %+v", c)
	}
	if err := cs.Close(); err != nil {
		t.Logf("client close: %v", err)
	}
	select {
	case err := <-done:
		// A client that closes its end is a clean end of input for the
		// server; the exact error value is pinned by the spike tests.
		t.Logf("server Run returned: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not end after the client closed")
	}
}

// TestSkeletonRegistersNoTool: the skeleton has no tool, so tools/list
// returns an empty list. (Measured at v1.9.1: the SDK answers tools/list
// with an empty list even though the "tools" capability is not advertised;
// it does not answer method-not-found. Slice S5b registers the five tools
// and sets the capability explicitly.)
func TestSkeletonRegistersNoTool(t *testing.T) {
	cs, _ := connectInMemory(t)
	defer func() { _ = cs.Close() }()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	if len(res.Tools) != 0 {
		t.Errorf("the skeleton lists tools: %+v", res.Tools)
	}
}

// TestInboundCapIsSet pins the transport configuration: the SDK treats 0 as
// 16 MiB and a negative value as "no cap", so the field must be exactly
// MaxInboundBytes. The behaviour at the boundary is pinned by the spike
// test TestSpikeInboundCap.
func TestInboundCapIsSet(t *testing.T) {
	if MaxInboundBytes != 65536 {
		t.Errorf("MaxInboundBytes = %d, want 65536 (design note section 11.1)", MaxInboundBytes)
	}
	if got := stdioTransport().MaxLineLength; got != MaxInboundBytes {
		t.Errorf("StdioTransport.MaxLineLength = %d, want %d", got, MaxInboundBytes)
	}
}
