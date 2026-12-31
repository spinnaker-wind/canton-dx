// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package confine

import (
	"errors"
	"strings"
	"testing"
)

// TestProbeOutcome: a failed helper probe fails the kernel-run tests on CI
// (CI=true) and skips them, with the explicit "SKIPPED:" message, elsewhere
// (independent security review S10 follow-up INFO).
func TestProbeOutcome(t *testing.T) {
	msg := probeFailureMessage(errors.New("exit status 1"), "out", "err")
	for _, want := range []string{"exit status 1", "probe stdout", "probe stderr"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q does not contain %q", msg, want)
		}
	}
	cases := []struct {
		ci       string
		wantSkip bool
	}{
		{"true", false},
		{"", true},
		{"false", true},
		{"1", true},
	}
	for _, c := range cases {
		skip, fail := probeOutcome(c.ci, msg)
		if c.wantSkip {
			if !strings.HasPrefix(skip, "SKIPPED: ") || fail != "" {
				t.Errorf("CI=%q: skip %q fail %q, want a SKIPPED message and no failure", c.ci, skip, fail)
			}
		} else {
			if skip != "" || !strings.HasPrefix(fail, "FAILED on CI: ") || !strings.Contains(fail, msg) {
				t.Errorf("CI=%q: skip %q fail %q, want a failure that carries the probe details", c.ci, skip, fail)
			}
		}
	}
}
