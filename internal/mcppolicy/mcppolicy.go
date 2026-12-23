// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package mcppolicy loads the optional policy file of "cdx mcp --policy FILE"
// (M4 slice S6; design note docs/design/m4-mcp-readonly.md section 7 and
// section 21; reference docs/mcp.md).
//
// Reading guide for beginners: the read-only MCP server starts with a
// built-in default policy (internal/mcpserver.DefaultPolicy): all five tools
// are offered, and fixed limits apply to concurrency, time, result size, file
// sizes and message size. The host (the person or program that starts the
// server) may hand it a policy FILE that makes the server do LESS: offer
// fewer tools, use lower limits, or read files only below certain
// sub-directories of the workspace. A file can never make the server do
// MORE. This package reads that file, checks it strictly, and returns the
// narrowing it describes. Anything it cannot check, or anything that would
// widen the default, is refused, and the server then does not start.
//
// The package is guarded (guard G1 and G2, docs/design/m4-mcp-readonly.md
// section 13): it reads the file only through the confined reader
// the workspace reader of internal/mcpfs (the confined reader seam), and it
// never writes, starts a process or opens a network connection.
package mcppolicy

import (
	"errors"

	"github.com/spinnaker-wind/canton-dx/internal/mcptools"
)

// MaxFileBytes is the largest policy file accepted, in bytes (64 KiB). A
// policy file names a few tools, six numbers and a few directories, so it is
// far smaller; the cap only bounds the work of a hostile or mistaken file.
const MaxFileBytes int64 = 65536

// The built-in defaults of the limits, repeated here so that a value in the
// file can be compared with them. TestDefaultsMatchServer pins each one to
// the value of internal/mcpserver.DefaultPolicy.
const (
	// DefaultMaxConcurrent is the number of tool calls that run at once.
	DefaultMaxConcurrent = 1
	// DefaultMaxCallSeconds is the deadline of one tool call, in seconds.
	DefaultMaxCallSeconds = 10
	// DefaultMaxOutputBytes is the largest serialized tool result.
	DefaultMaxOutputBytes = mcptools.MaxResultBytes
	// DefaultMaxScenarioBytes is the largest scenario file read.
	DefaultMaxScenarioBytes = int(mcptools.MaxScenarioReadBytes)
	// DefaultMaxReportBytes is the largest report file read.
	DefaultMaxReportBytes = int(mcptools.MaxReportReadBytes)
	// DefaultMaxInboundBytes is the largest JSON-RPC message accepted.
	DefaultMaxInboundBytes = 65536
)

// ErrRejected is the one error of this package: the policy file was not
// accepted. Its text is fixed and never contains the path or the file
// content, and the caller reports it only as the fixed stderr line
// "cdx mcp: policy file rejected" (V3, exit 4). Every refusal wraps it:
// a missing, unreadable, non-regular, hard-linked or oversized file, a
// relative path, malformed JSON, a duplicate or unknown key, a wrong type,
// and every attempt to widen the default policy.
var ErrRejected = errors.New("mcppolicy: policy file rejected")

// Tools is the closed list of tool names a policy file may name: the five
// tools the server ships, in the order of the owner's decision.
var Tools = []string{
	mcptools.ToolExplainError,
	mcptools.ToolScaffoldPlan,
	mcptools.ToolValidateScenario,
	mcptools.ToolInspectStep,
	mcptools.ToolGetSchema,
}

// LimitRule describes one numeric limit key of the "limits" object.
type LimitRule struct {
	// Name is the key in the file.
	Name string
	// Min is the smallest value accepted. It is 0 for maxConcurrent (0
	// means that no tool call may run) and 1 for the others.
	Min int
	// Max is the built-in default: a larger value would widen the policy
	// and is refused.
	Max int
}

// LimitRules lists the six limit keys in a fixed order, with their bounds.
var LimitRules = []LimitRule{
	{"maxConcurrent", 0, DefaultMaxConcurrent},
	{"maxCallSeconds", 1, DefaultMaxCallSeconds},
	{"maxOutputBytes", 1, DefaultMaxOutputBytes},
	{"maxScenarioBytes", 1, DefaultMaxScenarioBytes},
	{"maxReportBytes", 1, DefaultMaxReportBytes},
	{"maxInboundBytes", 1, DefaultMaxInboundBytes},
}

// TopKeys lists the keys allowed at the top level of a policy file.
var TopKeys = []string{"version", "tools", "limits", "roots"}

// Narrowing is what an accepted policy file says. A nil list or map means
// "the file did not mention this", so the default stays; an empty,
// non-nil one is a deliberate narrowing to nothing.
type Narrowing struct {
	// tools is the set of tools the file keeps, or nil when the file has
	// no "tools" key.
	tools map[string]bool
	// limits maps each limit key present in the file to its value.
	limits map[string]int
	// roots is the list of workspace-relative directories the file
	// allows, or nil when the file has no "roots" key.
	roots []string
	// rootsSet records whether the file had a "roots" key.
	rootsSet bool
}

// AllowsTool reports whether the narrowing keeps the tool named name. A
// narrowing without a "tools" key keeps every tool.
func (n *Narrowing) AllowsTool(name string) bool {
	if n == nil || n.tools == nil {
		return true
	}
	return n.tools[name]
}

// Limit returns the value the file gives the limit key, and whether the
// file gave one.
func (n *Narrowing) Limit(key string) (int, bool) {
	if n == nil {
		return 0, false
	}
	v, ok := n.limits[key]
	return v, ok
}

// Roots returns the allowed directories (a fresh copy) and whether the file
// had a "roots" key.
func (n *Narrowing) Roots() ([]string, bool) {
	if n == nil || !n.rootsSet {
		return nil, false
	}
	return append([]string{}, n.roots...), true
}
