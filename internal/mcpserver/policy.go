// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

import "github.com/spinnaker-wind/canton-dx/internal/mcptools"

// This file holds the default policy of the read-only MCP server (design
// note section 7). In slice S5b the policy is a Go constant in the
// specification's shape; the loader for a narrowing --policy FILE is slice
// S6 and will live in its own package (internal/mcppolicy). Until then the
// only policy that can run is [DefaultPolicy], and the policy middleware
// (tools.go) consults it for every tools/call and tools/list.
//
// Reading guide for beginners: a "policy" here is only a list of the tools
// the server may offer and the limits it works within. It can only make the
// server do LESS (remove a tool, lower a limit); no tool can read or write
// it, and the model on the other end of the connection cannot change it.

// ToolPolicy is the entry of one tool in [Policy.Allow].
type ToolPolicy struct {
	// Reads names the files the tool may read, as "workspace:<glob>"
	// strings; an empty list means the tool reads no file. The list is
	// documentation of the intent today: the file rules themselves are
	// enforced by internal/mcpfs (path grammar, regular files only, size
	// caps) and by the tool's own path pattern.
	Reads []string `json:"reads"`
}

// Limits are the numeric limits of the server (design note section 7).
// Every one can be narrowed by a policy file (slice S6) and none widened.
type Limits struct {
	// MaxConcurrent is the number of tool calls that may run at once: 1.
	MaxConcurrent int `json:"maxConcurrent"`
	// MaxCallSeconds is the deadline of one tool call, in seconds: 10.
	MaxCallSeconds int `json:"maxCallSeconds"`
	// MaxOutputBytes is the largest serialized tool result: 65,536
	// (mcptools.MaxResultBytes).
	MaxOutputBytes int `json:"maxOutputBytes"`
	// MaxScenarioBytes is the largest scenario file read: 262,144
	// (mcptools.MaxScenarioReadBytes).
	MaxScenarioBytes int `json:"maxScenarioBytes"`
	// MaxReportBytes is the largest report file read: 8,388,608
	// (mcptools.MaxReportReadBytes).
	MaxReportBytes int `json:"maxReportBytes"`
	// MaxInboundBytes is the largest JSON-RPC message accepted from the
	// client: 65,536 (MaxInboundBytes; the SDK counts the newline, so the
	// largest accepted message is 65,535 bytes).
	MaxInboundBytes int `json:"maxInboundBytes"`
}

// Policy is the policy document of design note section 7.
type Policy struct {
	// Default is "deny": a tool that is not in Allow does not exist for the
	// client.
	Default string `json:"default"`
	// Transport is "stdio", the only transport (guard G3 enforces it).
	Transport string `json:"transport"`
	// Workspace is "host-bound": the host picks the directory at start; no
	// tool argument can.
	Workspace string `json:"workspace"`
	// Spawn is "never": the server starts no process (guards G1 and G2; the
	// kernel filter of slice S10 is the proof).
	Spawn string `json:"spawn"`
	// Network is "none": no listener, no outbound connection.
	Network string `json:"network"`
	// Allow maps each allowed tool name to its entry.
	Allow map[string]ToolPolicy `json:"allow"`
	// Limits are the numeric limits.
	Limits Limits `json:"limits"`
}

// DefaultPolicy returns a fresh copy of the default policy: deny by default,
// stdio, host-bound workspace, no spawn, no network, the five tools of
// the owner's decision (explain error, scaffold plan, validate scenario,
// inspect step, get schema) and the limits of design note section 7. It
// returns a new value on every call, so a caller can never change the
// default of another.
func DefaultPolicy() Policy {
	return Policy{
		Default:   "deny",
		Transport: "stdio",
		Workspace: "host-bound",
		Spawn:     "never",
		Network:   "none",
		Allow: map[string]ToolPolicy{
			mcptools.ToolExplainError:     {Reads: []string{}},
			mcptools.ToolScaffoldPlan:     {Reads: []string{}},
			mcptools.ToolGetSchema:        {Reads: []string{}},
			mcptools.ToolValidateScenario: {Reads: []string{"workspace:*.scenario.yaml", "workspace:*.scenario.yml"}},
			mcptools.ToolInspectStep:      {Reads: []string{"workspace:*.json"}},
		},
		Limits: Limits{
			MaxConcurrent:    1,
			MaxCallSeconds:   10,
			MaxOutputBytes:   mcptools.MaxResultBytes,
			MaxScenarioBytes: int(mcptools.MaxScenarioReadBytes),
			MaxReportBytes:   int(mcptools.MaxReportReadBytes),
			MaxInboundBytes:  MaxInboundBytes,
		},
	}
}

// Allows reports whether the policy offers the tool. Under the deny default
// a name that is not in Allow is not allowed, whatever the SDK has
// registered.
func (p Policy) Allows(tool string) bool {
	if p.Default != "deny" {
		// Fail closed: any other default is treated as deny, because the
		// only policy document that exists today is the constant above.
		return false
	}
	_, ok := p.Allow[tool]
	return ok
}
