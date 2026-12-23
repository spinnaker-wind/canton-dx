// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

// Per-handler input caps (M4 slice S5a, independent security review LOW-4 of the review of
// PR 346: "pure handlers do not bound the size of their own input").
//
// The inbound JSON-RPC message is already capped at 65,536 bytes by the
// transport (internal/mcpserver, MaxInboundBytes), so no request that
// arrives through the server can carry a field larger than that. The
// handlers are plain Go functions, though, and they are also called by
// tests, by a future in-process host and by the schema layer, none of
// which has the transport in front of it. Measured on PR 346: a 50 MB
// string completes in under 60 ms because the regular-expression engine is
// linear, so there was never a denial of service. These caps make the bound
// explicit and structural instead of an accident of the matching engine:
//
//   - every string argument has a maximum length in bytes, stated once
//     below and equal to the longest value the field's grammar accepts;
//   - every handler tests the length of each argument FIRST, before any
//     regular expression, lookup, copy or file access, and refuses an
//     over-long argument with the same code as a grammar violation
//     (CodeInput, or CodePath for a path), so no behaviour that a caller
//     can observe changes;
//   - the table [InputCaps] is the machine-readable form. Slice S5b feeds
//     it to the tool input schemas as "maxLength", so a client that
//     validates before sending, and the SDK's own schema check, see the same
//     numbers.
//
// A cap is in bytes (len), not characters. Every grammar here is ASCII, so
// bytes and characters are equal for every valid value; counting bytes is
// the cheaper test and a non-ASCII value is refused by the grammar anyway.

import (
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/scaffold"
)

// The caps, in bytes. Each equals the longest value the field's grammar
// accepts; inputcaps_test.go proves that for every field by feeding the
// handler a value of exactly the cap and of cap+1.
const (
	// MaxErrorCodeInput bounds cdx_explain_error "code": the pattern
	// ^[A-Za-z0-9_.-]{3,80}$ of explainInputPattern.
	MaxErrorCodeInput = 80
	// MaxProjectNameInput bounds cdx_scaffold_plan "name":
	// scaffold.MaxNameLen (64).
	MaxProjectNameInput = scaffold.MaxNameLen
	// MaxTemplateInput bounds cdx_scaffold_plan "template" and is far
	// above the longest template name ("multi-party", 11); templates are
	// matched against the fixed list, so the cap only has to be small.
	MaxTemplateInput = 32
	// MaxSchemaNameInput bounds cdx_get_schema "name" (the longest fixed
	// name is "scenario.v1", 11).
	MaxSchemaNameInput = 32
	// MaxPathInput bounds the path arguments of cdx_validate_scenario and
	// cdx_inspect_step: mcpfs.MaxPathLen (200).
	MaxPathInput = mcpfs.MaxPathLen
	// MaxStepIDInput bounds cdx_inspect_step "stepId" and "party": the
	// pattern ^[A-Za-z][A-Za-z0-9_-]{0,63}$ of idInputPattern.
	MaxStepIDInput = 64
)

// InputCaps maps each tool name to the byte cap of each of its string
// arguments, keyed by the JSON argument name. It is read-only data; a test
// proves it equals the constants above and that every argument of every tool
// has an entry.
var InputCaps = map[string]map[string]int{
	"cdx_explain_error":     {"code": MaxErrorCodeInput},
	"cdx_scaffold_plan":     {"name": MaxProjectNameInput, "template": MaxTemplateInput},
	"cdx_get_schema":        {"name": MaxSchemaNameInput},
	"cdx_validate_scenario": {"path": MaxPathInput},
	"cdx_inspect_step":      {"report": MaxPathInput, "stepId": MaxStepIDInput, "party": MaxStepIDInput},
}

// overCap reports whether s is longer than max bytes. It is the single
// length test of the handlers and does no allocation and no scanning.
func overCap(s string, max int) bool { return len(s) > max }
