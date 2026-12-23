// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"testing"
)

// TestCheckReportGate pins the gate's exit codes on the committed
// fixtures: a clean report passes, the planted unexplained mismatch
// fails (the negative self-test ci.sh also runs), and a missing argument
// or file is a usage error.
func TestCheckReportGate(t *testing.T) {
	cases := []struct {
		args []string
		want int
	}{
		{[]string{"../testdata/report-clean.json"}, 0},
		{[]string{"../testdata/report-planted-mismatch.json"}, 1},
		{[]string{"../testdata/report-clean.json", "../testdata/report-planted-mismatch.json"}, 1},
		{nil, 2},
		{[]string{"../testdata/does-not-exist.json"}, 2},
	}
	for _, c := range cases {
		if got := run(c.args, io.Discard, io.Discard); got != c.want {
			t.Errorf("run(%v) = %d, want %d", c.args, got, c.want)
		}
	}
}
