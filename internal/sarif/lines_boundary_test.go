// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sarif

import (
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// TestLocateLinesTemplateBoundaries checks that a template matches only
// as a complete reference, in both flow and block lists.
func TestLocateLinesTemplateBoundaries(t *testing.T) {
	// prefix occupies lines 1 through 5 of each scenario.
	const prefix = "version: 1\nsteps:\n  - id: c\n    expect:\n      visible:\n"
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"block list", "        Alice:\n          - M:TT\n          - M:T\n", "line 8"},
		{"prefix and quoted", "        Alice:\n          - XM:T\n          - pkg:M:T\n          - \"M:T\"\n", "line 9"},
		{"single quoted", "        Alice:\n          - 'M:T'\n", "line 7"},
		{"prime", "        Alice:\n          - M:T'\n          - M:T\n", "line 8"},
		{"flow later entries", "        Alice: [M:TT, M:T_x, M:T]\n", "line 6"},
		{"flow no exact match", "        Alice: [M:TT, Other.M:T, M:T.Sub]\n", "line 6"},
		{"no exact match falls back to party", "        Alice:\n          - M:TT\n          - MM:T\n", "line 6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := artifact.Report{Assertions: []artifact.Assertion{{ID: "c.expect.visible[Alice][M:T]", Outcome: "fail"}}}
			got := LocateLines(rep, []byte(prefix+tc.body)).Assertions[0].Location
			if got != tc.want {
				t.Errorf("location %q, want %q", got, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		line, template string
		want           bool
	}{
		{"M:T", "M:T", true},
		{"[M:TT,M:T]", "M:T", true},
		{"Alice: M:T # M:T", "M:T", true},
		{"éM:T", "M:T", false},
		{"M:Té", "M:T", false},
		{"#pkg:M:T", "pkg:M:T", false},
		{"#pkg:M:T", "#pkg:M:T", true},
		{"M:TT", "M:T", false},
		{"anything", "", false},
	} {
		if got := containsTemplate(tc.line, tc.template); got != tc.want {
			t.Errorf("containsTemplate(%q, %q) = %v, want %v", tc.line, tc.template, got, tc.want)
		}
	}
}
