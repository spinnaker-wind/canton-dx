// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// This file is the entry point of the read-only MCP server and its stderr
// vocabulary (design note docs/design/m4-mcp-readonly.md sections 10, 11.1,
// 11.5 and 12).
//
// # Why Run takes a Host and returns an exit code
//
// Guard G2 forbids every write in this package, including os.Stderr and
// anything that takes an io.Writer. So the package never writes a line
// itself. The caller (cmd/cdx/mcpcmd.go, slice S5c) passes a Notice
// function, which prints a line to stderr; this package calls it only with
// one of the fixed lines of [Vocabulary]. The returned value is the process
// exit code. The pair (Notice lines, exit code) is the whole of what the
// process reports besides the JSON-RPC messages on standard output.
//
// # What Run does, in order
//
//  1. If the environment variable MCPGODEBUG is set at all (even empty), the
//     SDK's behaviour could be changed by the environment, so the server
//     refuses to start: notice V4, exit 4, nothing on standard output. This
//     is the only environment read of the MCP packages and the only
//     place where guard G2 allows os.LookupEnv, and only with the literal
//     name "MCPGODEBUG".
//  2. It serves one session on standard input and output with the policy, the
//     gate and the fixed-text adapter of tools.go.
//  3. It maps the end of the session: a clean end of input is exit 0; the
//     SDK's oversize-line error is V6 and exit 4; any other error is V12 and
//     exit 4; a panic outside a tool call is V11 and exit 10.

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/mcptools"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/mcppolicy"
)

// NoticePrefix starts every stderr line the server may write.
const NoticePrefix = "cdx mcp: "

// Line is one row of the stderr vocabulary (design note section 10).
type Line struct {
	// ID is the row name, "V1" to "V12".
	ID string
	// Text is the complete stderr line, without the final newline. It starts
	// with [NoticePrefix] and contains no path, no input and no
	// operating-system error text.
	Text string
	// Exit is the process exit code that goes with the line, or -1 when the
	// process continues after writing it (V9, V10).
	Exit int
}

// The lines of the vocabulary that have a name in code. LineV1, LineV2, LineV5
// and LineV11 are exported because the command (cmd/cdx/mcpcmd.go, slice S5c)
// writes them and must not repeat the text as its own literal: the one
// source is this file, and testdata/stderr-vocabulary.txt pins it. The others
// are written by the server (V4, V6, V10, V11, V12) or belong to the
// confinement code of slice S10 (V7, V8, V9); all twelve are in [Vocabulary].
const (
	// LineV1: --workspace is missing, relative or "/" (exit 4).
	LineV1 = NoticePrefix + "--workspace DIR is required (absolute path)"
	// LineV2: any other flag or operand problem (exit 4).
	LineV2 = NoticePrefix + "invalid flag or argument"
	// LineHint: help pointer written as the second line of CLI usage errors (exit 4).
	LineHint = NoticePrefix + `Run "cdx mcp --help" for options.`
	// LineV3: the --policy file was rejected: missing, unreadable, malformed,
	// or widening the default policy (exit 4). Written by the command.
	LineV3 = NoticePrefix + "policy file rejected"
	// LineV5: the workspace is not an existing directory (exit 2).
	LineV5 = NoticePrefix + "workspace is not an existing directory"
	// LineV11 reports an unrecovered internal failure (exit 10).
	LineV11 = lineV11
)

// The confinement lines of slice S10 (design note sections 10 and 14.1),
// written by the command (cmd/cdx/mcpcmd.go) from the outcome of
// confine.Apply.
const (
	// LineV7: linux/amd64, the filter could not be installed or verified
	// (exit 2). Nothing is served.
	LineV7 = NoticePrefix + "confinement failed; refusing to start"
	// LineV8: Linux on an architecture without a filter (exit 2).
	LineV8 = NoticePrefix + "unsupported platform"
	// LineV9: an operating system without kernel confinement (darwin,
	// windows); the process continues unconfined.
	LineV9 = NoticePrefix + "confinement: unavailable"
)

// The lines the package itself writes.
const (
	// lineV4 refuses to start because MCPGODEBUG is set.
	lineV4 = NoticePrefix + "MCPGODEBUG is set; refusing to start"
	// lineV6 reports that an inbound message exceeded the size limit.
	lineV6 = NoticePrefix + "inbound message exceeds the size limit"
	// lineV10 reports a recovered panic in a tool; the process continues.
	lineV10 = NoticePrefix + "internal error (recovered)"
	// lineV11 reports an unrecovered internal failure.
	lineV11 = NoticePrefix + "internal error"
	// lineV12 reports that the session ended with a protocol error.
	lineV12 = NoticePrefix + "protocol error; session ended"
)

// Vocabulary returns every line "cdx mcp" may write to stderr, in the order
// of design note section 10. The returned slice is a fresh copy.
func Vocabulary() []Line {
	return []Line{
		{"V1", LineV1, int(exitcode.InvalidInput)},
		{"V2", LineV2, int(exitcode.InvalidInput)},
		{"V3", LineV3, int(exitcode.InvalidInput)},
		{"V4", lineV4, int(exitcode.InvalidInput)},
		{"V5", LineV5, int(exitcode.Environment)},
		{"V6", lineV6, int(exitcode.InvalidInput)},
		{"V7", LineV7, int(exitcode.Environment)},
		{"V8", LineV8, int(exitcode.Environment)},
		{"V9", LineV9, -1},
		{"V10", lineV10, -1},
		{"V11", lineV11, int(exitcode.Internal)},
		{"V12", lineV12, int(exitcode.InvalidInput)},
		{"V13", LineHint, int(exitcode.InvalidInput)},
	}
}

// sdkOversizeText is the text of the SDK's unexported "line too long" error
// (v1.9.1). It is the only way to tell that error from another one, so it is
// pinned: the spike test TestSpikeInboundCap fails if the SDK's text changes,
// and TestOversizeTextIsPinned fails if this constant and that test differ.
const sdkOversizeText = "inbound JSON-RPC frame exceeded the configured maximum line length"

// Host is what the caller provides to [Run].
type Host struct {
	// Workspace is the pinned workspace the file tools read through. It must
	// not be nil.
	Workspace *mcpfs.Workspace
	// Notice receives one complete line of [Vocabulary] (without a newline)
	// per call; the caller writes it to stderr and adds the newline. A nil
	// Notice discards the lines. It may be called from a goroutine other than
	// the one that called Run.
	Notice func(line string)
	// Narrowing is the checked content of the --policy file (slice S6), or
	// nil when no policy file was given. It can only narrow the default
	// policy.
	Narrowing *mcppolicy.Narrowing
}

// settings is everything [serve] needs, so that tests can change one thing
// (the deadline, the transport, the refusal) without a process.
type settings struct {
	host Host
	// policy is the tool policy; Run uses [DefaultPolicy].
	policy Policy
	// timeout is the deadline of one call; Run uses [CallDeadline].
	timeout time.Duration
	// debugSet is true when MCPGODEBUG is set in the environment.
	debugSet bool
	// specs replaces the tool table in tests; nil means [toolSpecs].
	specs []toolSpec
	// transport is the one transport the session uses.
	transport mcp.Transport
	// maxOutput is the largest serialized tool result in bytes; 0 means
	// the built-in maximum (mcptools.MaxResultBytes).
	maxOutput int
	// noCalls is true when the policy set maxConcurrent to 0: every tool
	// call is answered BUSY and no tool runs.
	noCalls bool
}

// Run serves one MCP session on the process's standard input and output
// until the client closes standard input or ctx is cancelled, and returns
// the process exit code (see the file comment). It writes nothing to
// standard output except JSON-RPC messages, and nothing anywhere else:
// stderr lines go through h.Notice.
func Run(ctx context.Context, h Host) int {
	_, set := os.LookupEnv("MCPGODEBUG")
	// Start from the default policy and apply the narrowing of the policy
	// file, if any (slice S6). Only removals and lowerings happen here.
	policy := DefaultPolicy()
	for name := range policy.Allow {
		if !h.Narrowing.AllowsTool(name) {
			delete(policy.Allow, name)
		}
	}
	secs := limitOr(h.Narrowing, "maxCallSeconds", int(CallDeadline/time.Second))
	return serve(ctx, settings{
		host:      h,
		policy:    policy,
		timeout:   time.Duration(secs) * time.Second,
		debugSet:  set,
		transport: stdioTransportLimit(limitOr(h.Narrowing, "maxInboundBytes", MaxInboundBytes)),
		maxOutput: limitOr(h.Narrowing, "maxOutputBytes", mcptools.MaxResultBytes),
		noCalls:   limitOr(h.Narrowing, "maxConcurrent", 1) == 0,
	})
}

// limitOr returns the value the narrowing gives key, or def when it gives
// none. The loader already refused a value above the default, so the result
// is never above def; the comparison below is a second, local guard.
func limitOr(n *mcppolicy.Narrowing, key string, def int) int {
	if v, ok := n.Limit(key); ok && v < def {
		return v
	}
	return def
}

// serve is [Run] with its inputs explicit. The deferred recover is the
// "top-level recover around Run" of design note section 11.5: it covers a
// panic on this goroutine (a panic in an SDK-owned goroutine ends the
// process with the runtime's own text; nothing here can catch it).
func serve(ctx context.Context, st settings) (code int) {
	notice := st.host.Notice
	if notice == nil {
		notice = func(string) {}
	}
	defer func() {
		if recover() != nil {
			notice(lineV11)
			code = int(exitcode.Internal)
		}
	}()
	if st.debugSet {
		notice(lineV4)
		return int(exitcode.InvalidInput)
	}
	if st.host.Workspace == nil {
		notice(lineV11)
		return int(exitcode.Internal)
	}
	srv := newToolServer(serverConfig{
		ws:        st.host.Workspace,
		policy:    st.policy,
		timeout:   st.timeout,
		notice:    notice,
		specs:     st.specs,
		maxOutput: st.maxOutput,
		noCalls:   st.noCalls,
	})
	err := srv.Run(ctx, st.transport)
	switch {
	case err == nil:
		return int(exitcode.OK)
	case ctx.Err() != nil:
		// The host cancelled the session: that is an orderly stop.
		return int(exitcode.OK)
	case strings.Contains(err.Error(), sdkOversizeText):
		notice(lineV6)
		return int(exitcode.InvalidInput)
	default:
		notice(lineV12)
		return int(exitcode.InvalidInput)
	}
}

// discardLogger is the SDK logger: every record is dropped. It is set
// explicitly, in the one place the server is built, so that no future SDK
// default can write to stdout or stderr (design note section 11.6).
func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }
