// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// This file is the call gate of the read-only MCP server (design note
// docs/design/m4-mcp-readonly.md sections 11.4 and 11.5): at most one tool
// call runs at a time, every call has a deadline, and a panic in a tool is
// turned into a fixed error result. It uses only a channel and the context
// package, so no new standard-library package and no goroutine library is
// needed.
//
// How a call flows through [gate.do]:
//
//  1. Try to take the single slot (a channel of capacity one). If it is
//     taken, the call is answered at once with CDX-E-MCP-BUSY. The server
//     never queues calls.
//  2. Start the tool in its own goroutine and wait for either its result or
//     the deadline (or the end of the session).
//  3. On the deadline the caller gets CDX-E-MCP-TIMEOUT, but the goroutine is
//     NOT abandoned silently: it keeps the slot until it really ends. A tool
//     that ignores cancellation (the pure functions of internal/mcptools do
//     not poll a context) therefore holds the slot, and every later call is
//     BUSY. That bounds the work in flight to one goroutine, which is the
//     point: a stuck call can never pile up more work.
//  4. A panic inside the tool is recovered in that goroutine (the SDK does not
//     recover panics, so an unrecovered one would end the whole process), the
//     fixed notice V10 is written, and the caller gets the fixed
//     CDX-E-MCP-INTERNAL result. The panic value is never printed or sent:
//     it could quote input or a path.

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spinnaker-wind/canton-dx/internal/mcptools"
)

// CallDeadline is the longest time one tool call may take before the caller
// is answered with CDX-E-MCP-TIMEOUT: ten seconds (design note section 11.4).
const CallDeadline = 10 * time.Second

// gate serialises tool calls. The zero value is not usable; use [newGate].
type gate struct {
	// slot is a semaphore of capacity one: a value in the channel means a
	// call (or a goroutine that outlived its deadline) holds the slot.
	slot chan struct{}
	// timeout is the deadline of one call.
	timeout time.Duration
	// notice receives the fixed vocabulary line V10 after a recovered
	// panic. It is never nil (see [newGate]).
	notice func(string)
}

// newGate returns a gate with the given deadline. A nil notice is replaced
// by a function that discards the line.
func newGate(timeout time.Duration, notice func(string)) *gate {
	if notice == nil {
		notice = func(string) {}
	}
	return &gate{slot: make(chan struct{}, 1), timeout: timeout, notice: notice}
}

// do runs f under the gate and returns its result, or the fixed BUSY,
// TIMEOUT or INTERNAL result. ctx is the session context: when it ends the
// caller is released like on a deadline (the client is gone anyway).
func (g *gate) do(ctx context.Context, f func() *mcp.CallToolResult) *mcp.CallToolResult {
	select {
	case g.slot <- struct{}{}:
	default:
		return errorResult(mcptools.NewError(mcptools.CodeBusy))
	}
	// done has room for the one result, so a goroutine that finishes after
	// the caller gave up never blocks and can release the slot.
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		// The slot is released BEFORE the result is handed to the caller. The
		// caller may send its next call as soon as it has the result; if the
		// slot were released after the send (as a deferred release would), that
		// next sequential call could find the slot still taken and get BUSY.
		// A caller that gave up on the deadline gets its answer from cctx and
		// does not read done, so the slot still stays held until the goroutine
		// ends (point 3 above).
		defer func() {
			if recover() != nil {
				g.notice(lineV10)
				<-g.slot
				done <- errorResult(mcptools.NewError(mcptools.CodeInternal))
			}
		}()
		r := f()
		<-g.slot
		done <- r
	}()
	cctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	select {
	case r := <-done:
		return r
	case <-cctx.Done():
		return errorResult(mcptools.NewError(mcptools.CodeTimeout))
	}
}
