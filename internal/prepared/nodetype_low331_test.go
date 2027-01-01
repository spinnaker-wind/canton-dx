// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

// Tests for the post-M3 housekeeping of independent security review of PR #331 INFO-1: convert's
// default arm refuses a node whose node type is unknown or unset ("node %q
// has an unknown node type"). The independent security reviewer's mutation M13, which made that arm
// default to "rollback" instead of an error, survived every existing test,
// because Decode refuses an unknown oneof arm earlier, in rejectUnknown
// ("unknown field"), and build refuses a node without a v1 node or without
// a node type ("has no known node type"). The default arm is therefore
// reachable only by calling convert directly, which this in-package test
// does. The expected behavior is the fail-closed rule: an error and no
// node, never a default kind.

import (
	"strings"
	"testing"

	interactive "github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive"
	txv1 "github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive/transaction/v1"
)

// TestConvertRefusesUnknownOrUnsetNodeType calls convert with a node whose
// node_type oneof is unset (nil), both outside and inside a rollback
// subtree. Each call must return an error that says "unknown node type",
// name the node id, and return no node. A real rollback node is decoded
// first as the control, so the test also shows that a genuine rollback is
// still accepted as kind "rollback".
func TestConvertRefusesUnknownOrUnsetNodeType(t *testing.T) {
	// Control: a genuine rollback node converts to kind "rollback".
	rb, err := convert(&rawNode{id: "7", v1: &txv1.Node{NodeType: &txv1.Node_Rollback{Rollback: &txv1.Rollback{}}}}, false, interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V2)
	if err != nil || rb == nil || rb.Kind != "rollback" {
		t.Fatalf("control: a rollback node converted to %+v, err %v; want kind rollback", rb, err)
	}

	cases := []struct {
		name       string
		v1         *txv1.Node
		inRollback bool
	}{
		// A v1 node with no node_type arm set at all.
		{"unset node type", &txv1.Node{}, false},
		// The same, for a node that sits inside a rollback subtree.
		{"unset node type inside rollback", &txv1.Node{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n, err := convert(&rawNode{id: "42", v1: tc.v1}, tc.inRollback, interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V2)
			if err == nil {
				t.Fatalf("convert accepted a node with an %s: node %+v", tc.name, n)
			}
			if n != nil {
				t.Fatalf("convert returned a node %+v together with error %v", n, err)
			}
			if !strings.Contains(err.Error(), "unknown node type") || !strings.Contains(err.Error(), "\"42\"") {
				t.Fatalf("error %q does not say that node 42 has an unknown node type", err.Error())
			}
		})
	}
}

// TestDecodeRefusesMissingNodeType pins the two earlier refusals that Decode
// applies before convert: a node with no versioned node, and a v1 node with
// no node type. Both must fail with "no known node type" and no tree.
func TestDecodeRefusesMissingNodeType(t *testing.T) {
	for _, name := range []string{"no-node-type", "no-versioned-node"} {
		b, ok := adversarial()[name]
		if !ok {
			t.Fatalf("adversarial fixture %q is missing", name)
		}
		tr, err := Decode(b, v2)
		if err == nil || tr != nil {
			t.Fatalf("%s: decoded without error (tree %v)", name, tr != nil)
		}
		if !strings.Contains(err.Error(), "no known node type") {
			t.Fatalf("%s: error %q, want \"no known node type\"", name, err.Error())
		}
	}
}
