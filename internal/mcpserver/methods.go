// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// This file is the method gate of slice S5c (independent security review S5b LOW-2, design note
// sections 20.6 and 20.7). It answers one question for every request or
// notification that reaches the server through the SDK: "is this a method a
// read-only, tools-only server offers?" If not, the request is refused with
// one fixed error and the SDK's own handler is never run.
//
// # Why the gate exists
//
// The SDK's server answers more methods than the five tools need. After
// slice S5b the capabilities advertise only {"tools":{}}, yet the SDK still
// answered resources/list and prompts/list with empty lists, answered
// prompts/get with an error that quotes the caller's prompt name ("unknown
// prompt \"<name>\""), and answered resources/read with an error whose data
// repeats the caller's URI. None of those is dangerous today (nothing is
// listed and nothing is read), but a server should not answer a feature it
// does not offer, and it must not repeat caller text back. The gate closes
// the whole class at once, with an allow-list instead of a deny-list: a
// method the SDK adds in a later version is refused until a person lists it.
//
// # What is allowed, and why each one
//
//	initialize                 the handshake of the 2025-11-25 family and older
//	notifications/initialized  the client's "handshake done" notification
//	notifications/cancelled    the specification's standard cancellation
//	                           notification, which clients send on a timeout
//	                           (owner decision D2, slice S5c); it only ends
//	                           the named in-flight request, and a cancel for an
//	                           unknown request is ignored
//	ping                       liveness check; answers {}
//	server/discover            the handshake-free request of the 2026-07-28
//	                           family (design note 19.1); without it that
//	                           family could not start a session. It answers the
//	                           capabilities and versions only and echoes no input
//	tools/list                 the five tools
//	tools/call                 the five tools, further gated by the policy
//
// Everything else is refused: completion/complete, logging/setLevel,
// prompts/*, resources/*, subscriptions/listen, roots/list, sampling/*,
// elicitation/*, and the notifications other than the two above
// (notifications/progress, notifications/roots/list_changed, ...).
//
// # A refused notification is dropped silently
//
// A JSON-RPC notification has no id and is never answered. The gate returns
// an error for a refused notification, and the SDK's connection layer drops
// that error without writing anything to standard output (it has nobody to
// answer). The gate itself writes nothing and cannot, because guard G2
// forbids every write in this package. TestTranscriptRefusedNotificationsAreSilent
// pins it on the wire: after each refused notification the next line on
// standard output is the answer to the next request, with that request's id,
// and the stream holds nothing else.
//
// # What the gate cannot reach
//
// The SDK checks some things BEFORE it calls the middleware, and those
// answers can still quote the caller: a request that arrives before the
// handshake (the method name), a method the SDK does not know at all
// (the method name), params that are not valid JSON for the method (the
// params text) and a requested protocol version that is not served (the
// version string, as the specification asks). They are recorded findings of
// design note 20.7, pinned by transcripts so an SDK change shows; nothing in
// this package can intercept them without writing its own transport, which
// guard G3 forbids.

// allowedMethods is the exact set of JSON-RPC methods the gate lets through
// (see the file comment for the reason of each). It is a read-only table:
// nothing assigns to it after package initialization.
var allowedMethods = map[string]bool{
	"initialize":                true,
	"notifications/initialized": true,
	"notifications/cancelled":   true,
	"ping":                      true,
	"server/discover":           true,
	"tools/list":                true,
	"tools/call":                true,
}

// errMethodRefused is the one error for every refused method. Its text is
// fixed and contains neither the method name nor any other input.
//
// Why JSON-RPC "invalid request" (-32600) and not "method not found"
// (-32601), which would be the natural code: the SDK's connection layer
// rewrites ANY error that carries code -32601 into
// "method not found: \"<method>\"" (internal/jsonrpc2/conn.go), which puts
// the caller's method name back into the answer. The first version of this
// gate used -32601 and the transcript test caught exactly that. Code -32600
// is not rewritten, and it is accurate: the request is not one this server
// accepts.
var errMethodRefused = &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: "method not supported"}

// methodGate returns the receiving middleware that refuses every method
// outside [allowedMethods] with [errMethodRefused]. It is registered first
// in [newToolServer], so it is the outermost middleware: a refused method
// reaches neither the policy middleware nor any SDK handler.
func methodGate() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if !allowedMethods[method] {
				return nil, errMethodRefused
			}
			return next(ctx, method, req)
		}
	}
}
