// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package confine

import "testing"

// TestDecide is proof (h) of design note 14.10: the platform gate, as a table
// over operating systems and architectures, without running on them.
func TestDecide(t *testing.T) {
	cases := []struct {
		goos, goarch string
		want         Plan
	}{
		{"linux", "amd64", PlanInstall},
		{"linux", "arm64", PlanInstall},
		{"linux", "386", PlanRefuse},
		{"linux", "arm", PlanRefuse},
		{"linux", "riscv64", PlanRefuse},
		{"linux", "s390x", PlanRefuse},
		{"darwin", "arm64", PlanUnavailable},
		{"darwin", "amd64", PlanUnavailable},
		{"windows", "amd64", PlanUnavailable},
		{"windows", "arm64", PlanUnavailable},
		{"freebsd", "amd64", PlanUnavailable},
		{"android", "arm64", PlanUnavailable},
		{"", "", PlanUnavailable},
	}
	for _, c := range cases {
		if got := Decide(c.goos, c.goarch); got != c.want {
			t.Errorf("Decide(%q, %q) = %d, want %d", c.goos, c.goarch, got, c.want)
		}
	}
}

// TestOutcomeNames pins the names the other tests print.
func TestOutcomeNames(t *testing.T) {
	for o, want := range map[Outcome]string{Confined: "Confined", Failed: "Failed", Unsupported: "Unsupported", Unavailable: "Unavailable", Outcome(99): "Outcome(?)"} {
		if got := o.String(); got != want {
			t.Errorf("Outcome(%d).String() = %q, want %q", int(o), got, want)
		}
	}
}

// TestLimits pins the two memory numbers of design note 11.2.
func TestLimits(t *testing.T) {
	if SoftMemoryLimit != 256<<20 || AddressSpaceLimit != 2<<30 {
		t.Errorf("limits changed: soft %d, address space %d", uint64(SoftMemoryLimit), uint64(AddressSpaceLimit))
	}
}
