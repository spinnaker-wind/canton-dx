// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcppolicy_test

// The defaults of the loader are pinned to the server's default policy. This
// is an external test package because internal/mcpserver will import
// internal/mcppolicy, and an internal test could not import it back.

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/mcppolicy"
	"github.com/spinnaker-wind/canton-dx/internal/mcpserver"
)

// TestDefaultsMatchServer pins the loader's defaults to the server's
// default policy, so a policy file is compared with the real limits.
func TestDefaultsMatchServer(t *testing.T) {
	l := mcpserver.DefaultPolicy().Limits
	for _, c := range []struct {
		name      string
		got, want int
	}{
		{"maxConcurrent", mcppolicy.DefaultMaxConcurrent, l.MaxConcurrent},
		{"maxCallSeconds", mcppolicy.DefaultMaxCallSeconds, l.MaxCallSeconds},
		{"maxOutputBytes", mcppolicy.DefaultMaxOutputBytes, l.MaxOutputBytes},
		{"maxScenarioBytes", mcppolicy.DefaultMaxScenarioBytes, l.MaxScenarioBytes},
		{"maxReportBytes", mcppolicy.DefaultMaxReportBytes, l.MaxReportBytes},
		{"maxInboundBytes", mcppolicy.DefaultMaxInboundBytes, l.MaxInboundBytes},
		{"maxInboundBytes const", mcppolicy.DefaultMaxInboundBytes, mcpserver.MaxInboundBytes},
	} {
		if c.got != c.want {
			t.Errorf("%s: loader %d, server %d", c.name, c.got, c.want)
		}
	}
	if len(mcppolicy.Tools) != len(mcpserver.DefaultPolicy().Allow) {
		t.Error("tool count differs from the default policy")
	}
	for _, tool := range mcppolicy.Tools {
		if !mcpserver.DefaultPolicy().Allows(tool) {
			t.Errorf("%s is not in the default policy", tool)
		}
	}
}
