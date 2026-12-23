// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package lifecycle

import "testing"

// TestProcStatState checks that the /proc/<pid>/stat parser finds the
// state character even when comm contains spaces or parentheses, and
// that zombie and dead states are classified as gone.
func TestProcStatState(t *testing.T) {
	t.Parallel()
	// cases lists sample stat lines, the state they must yield, whether
	// parsing must succeed, and whether that state means the process is gone.
	cases := []struct {
		name  string // short description of the case
		data  string // contents of a /proc/<pid>/stat file
		state string // expected state character
		ok    bool   // expected parse success
		gone  bool   // expected result of procStateGone(state)
	}{
		{"sleeping", "1234 (sleep) S 1200 1234 1234 0 -1 4194304 100 0 0 0 0 0 0 0 20 0 1 0 555 0 0\n", "S", true, false},
		{"running", "1 (tini) R 0 1 1 0 -1 4194560 10 0 0 0 0 0 0 0 20 0 1 0 1 0 0\n", "R", true, false},
		{"zombie", "14221 (sleep) Z 1 14200 14200 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 777 0 0\n", "Z", true, true},
		{"dead upper", "77 (dpm) X 1 77 77 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9 0 0\n", "X", true, true},
		{"dead lower", "78 (dpm) x 1 78 78 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9 0 0\n", "x", true, true},
		{"comm with spaces", "900 (my prog) Z 1 900 900 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9 0 0\n", "Z", true, true},
		{"comm with parens and spaces", "901 (sh (fake) dpm) S 1 901 901 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9 0 0\n", "S", true, false},
		{"comm that looks like a state", "902 (a) Z (b) Z 1 902 902 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9 0 0\n", "Z", true, true},
		{"no closing paren", "903 sleep S 1\n", "", false, false},
		{"nothing after comm", "904 (sleep)\n", "", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state, ok := procStatState(c.data)
			if state != c.state || ok != c.ok {
				t.Fatalf("procStatState(%q) = %q, %v; want %q, %v", c.data, state, ok, c.state, c.ok)
			}
			if ok && procStateGone(state) != c.gone {
				t.Fatalf("procStateGone(%q) = %v; want %v", state, procStateGone(state), c.gone)
			}
		})
	}
}

// TestProcessAliveSelfAndMissing checks processAlive on the test process
// itself (alive) and on a pid that cannot exist (dead).
func TestProcessAliveSelfAndMissing(t *testing.T) {
	if !processAlive(1) {
		// PID 1 always exists; it may be a zombie only if the kernel is broken.
		t.Errorf("processAlive(1) = false; want true")
	}
	// A pid above any possible pid_max on Linux cannot exist.
	if processAlive(1 << 30) {
		t.Errorf("processAlive(1<<30) = true; want false")
	}
}
