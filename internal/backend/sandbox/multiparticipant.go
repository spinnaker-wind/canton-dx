// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sandbox

import (
	"fmt"
	"strings"
)

// MaxExtraParticipants is the maximum number of additional local Canton
// participants beyond the built-in "sandbox" participant: 3, for a total
// of 4 participants (matching runmodel.MaxParticipants).
const MaxExtraParticipants = 3

// ParticipantPorts holds the three explicit loopback TCP ports for one
// additional local Canton participant node (Ledger API gRPC, Admin API
// gRPC, and JSON Ledger API HTTP).
type ParticipantPorts struct {
	// Ledger is the participant's gRPC Ledger API port on 127.0.0.1.
	Ledger int
	// Admin is the participant's gRPC Admin API port on 127.0.0.1.
	Admin int
	// JSON is the participant's HTTP JSON Ledger API port on 127.0.0.1.
	JSON int
}

// List returns the three ports in Ledger, Admin, JSON order.
func (p ParticipantPorts) List() []int {
	return []int{p.Ledger, p.Admin, p.JSON}
}

// Validate checks that all three ports lie in 1024..65535 and are distinct.
func (p ParticipantPorts) Validate() error {
	seen := make(map[int]bool, 3)
	for _, v := range p.List() {
		if v < 1024 || v > 65535 || seen[v] {
			return fmt.Errorf("%w: extra participant ports %v (need three distinct ports in 1024..65535)", ErrPorts, p.List())
		}
		seen[v] = true
	}
	return nil
}

// ParticipantNodeName returns the fixed internal Canton node identifier
// for extra participant index i (0-based, so i=0 -> "sandbox_p1").
// Fixed ASCII names starting with "sandbox_p" serve two invariants:
// (1) no user-supplied scenario string ever enters generated Canton
// HOCON or Scala bootstrap files; and (2) "sandbox" sorts before
// "sandbox_p1" alphabetically, so ParsePortFile's depth-first sorted
// walk always finds the primary sandbox participant's ledgerApi first.
func ParticipantNodeName(extraIdx int) string {
	return fmt.Sprintf("sandbox_p%d", extraIdx+1)
}

// RenderParticipantsHOCON generates the sandbox-only Canton HOCON config
// declaring each extra local participant with in-memory storage and
// explicit 127.0.0.1 loopback addresses for Ledger, Admin, and JSON APIs.
//
// extras must be non-empty and already validated.
func RenderParticipantsHOCON(extras []ParticipantPorts) string {
	var b strings.Builder
	b.WriteString("# Generated per-run multi-participant sandbox config (sandbox-only).\n")
	b.WriteString("canton {\n  participants {\n")
	for i, p := range extras {
		name := ParticipantNodeName(i)
		fmt.Fprintf(&b, "    %s {\n", name)
		b.WriteString("      storage.type = memory\n")
		b.WriteString("      parameters.engine.enable-engine-stack-traces = true\n")
		fmt.Fprintf(&b, "      ledger-api {\n        address = \"127.0.0.1\"\n        port = %d\n      }\n", p.Ledger)
		fmt.Fprintf(&b, "      admin-api {\n        address = \"127.0.0.1\"\n        port = %d\n      }\n", p.Admin)
		fmt.Fprintf(&b, "      http-ledger-api {\n        address = \"127.0.0.1\"\n        port = %d\n      }\n", p.JSON)
		b.WriteString("    }\n")
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

// RenderParticipantsBootstrap generates the Canton Scala bootstrap script
// that ensures every configured local node is started and connects each
// extra participant to the local synchronizer on 127.0.0.1:<seqPubPort>.
//
// extras must be non-empty and already validated; seqPubPort is the
// primary sandbox's sequencer public-api port on 127.0.0.1.
func RenderParticipantsBootstrap(extras []ParticipantPorts, seqPubPort int) string {
	var b strings.Builder
	b.WriteString("// Generated per-run multi-participant Canton bootstrap (sandbox-only).\n")
	b.WriteString("nodes.local.start()\n")
	for i := range extras {
		name := ParticipantNodeName(i)
		fmt.Fprintf(&b, "%s.synchronizers.connect(\"local\", \"http://127.0.0.1:%d\")\n", name, seqPubPort)
	}
	return b.String()
}
