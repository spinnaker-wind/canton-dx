// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sarif

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

func sampleReport() artifact.Report {
	return artifact.Report{
		Meta: artifact.Meta{
			Cdx:           "0.3.0",
			Backend:       "sandbox",
			Tier:          "sandbox",
			EvidenceClass: "sandbox-observed",
			ClaimsScope:   "sandbox-only scope statement",
		},
		Assertions: []artifact.Assertion{
			{ID: "step1.fails", Outcome: "pass"},
			{ID: "step1.expect.not_visible[Charlie][Iou:Iou]", Outcome: "fail", Reason: "OBSERVED-PRESENT", Location: "scenarios/main.scenario.yaml:24"},
			{ID: "step2.expect.fails", Outcome: "inconclusive", Reason: "CATEGORY-UNKNOWN"},
		},
	}
}

func TestBuildAndMarshalDeterministic(t *testing.T) {
	rep := sampleReport()
	b1, err := Marshal(rep, "scenarios/main.scenario.yaml")
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	b2, err := Marshal(rep, "./scenarios/main.scenario.yaml")
	if err != nil {
		t.Fatalf("Marshal 2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("SARIF output not deterministic:\n%s\n---\n%s", b1, b2)
	}

	var doc Log
	if err := json.Unmarshal(b1, &doc); err != nil {
		t.Fatalf("unmarshal SARIF: %v", err)
	}
	if doc.Version != "2.1.0" || doc.Schema != SchemaURI {
		t.Fatalf("unexpected header: version=%q schema=%q", doc.Version, doc.Schema)
	}
	if len(doc.Runs) != 1 {
		t.Fatalf("runs=%d, want 1", len(doc.Runs))
	}
	run := doc.Runs[0]
	if run.Tool.Driver.Name != "cdx" || run.Tool.Driver.SemanticVersion != "0.3.0" {
		t.Fatalf("unexpected driver: %+v", run.Tool.Driver)
	}
	if len(run.Results) != 2 {
		t.Fatalf("results=%d, want 2", len(run.Results))
	}
	if run.Results[0].RuleID != "cdx/OBSERVED-PRESENT" || run.Results[0].Level != "error" {
		t.Errorf("result[0] = %+v", run.Results[0])
	}
	if got := run.Results[0].Locations[0].PhysicalLocation.Region.StartLine; got != 24 {
		t.Errorf("result[0] startLine = %d, want 24", got)
	}
	if run.Results[1].RuleID != "cdx/CATEGORY-UNKNOWN" || run.Results[1].Level != "warning" {
		t.Errorf("result[1] = %+v", run.Results[1])
	}
	if got := run.Results[1].Locations[0].PhysicalLocation.Region.StartLine; got != 1 {
		t.Errorf("result[1] startLine = %d, want 1", got)
	}
	if len(run.Tool.Driver.Rules) != 2 || run.Tool.Driver.Rules[0].ID != "cdx/CATEGORY-UNKNOWN" || run.Tool.Driver.Rules[1].ID != "cdx/OBSERVED-PRESENT" {
		t.Errorf("rules not sorted/complete: %+v", run.Tool.Driver.Rules)
	}
}

func TestPassingReportEmitsZeroResults(t *testing.T) {
	rep := artifact.Report{
		Meta:       artifact.Meta{Backend: "sandbox", Tier: "sandbox", EvidenceClass: "sandbox-observed", ClaimsScope: "scope"},
		Assertions: []artifact.Assertion{{ID: "s1.fails", Outcome: "pass"}},
	}
	doc := Build(rep, "s.scenario.yaml")
	if len(doc.Runs[0].Results) != 0 {
		t.Fatalf("want 0 results for passing report, got %d", len(doc.Runs[0].Results))
	}
	if got := FormatGitHubAnnotations(rep, "s.scenario.yaml"); got != "" {
		t.Fatalf("want empty annotations for passing report, got %q", got)
	}
}

func TestTeardownFailureEmitted(t *testing.T) {
	rep := artifact.Report{
		Teardown: "TEARDOWN-LOOPBACK-VIOLATION",
	}
	doc := Build(rep, "s.scenario.yaml")
	if len(doc.Runs[0].Results) != 1 {
		t.Fatalf("results=%d, want 1", len(doc.Runs[0].Results))
	}
	if doc.Runs[0].Results[0].RuleID != "cdx/TEARDOWN-LOOPBACK-VIOLATION" || doc.Runs[0].Results[0].Level != "error" {
		t.Errorf("teardown result = %+v", doc.Runs[0].Results[0])
	}
	ann := FormatGitHubAnnotations(rep, "s.scenario.yaml")
	if !strings.HasPrefix(ann, "::error file=s.scenario.yaml,line=1,title=cdx/TEARDOWN-LOOPBACK-VIOLATION::") {
		t.Errorf("unexpected teardown annotation: %q", ann)
	}
}

func TestGitHubAnnotationsEscapingAndInjectionDefense(t *testing.T) {
	rep := artifact.Report{
		Assertions: []artifact.Assertion{
			{
				ID:      "step,1:bad",
				Outcome: "fail",
				Reason:  "100% failed\n::add-mask::secret\r\n::error::injected",
			},
		},
	}
	got := FormatGitHubAnnotations(rep, "dir,1:2/a%b.scenario.yaml")
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 annotation line, got %d: %q", len(lines), got)
	}
	if !strings.Contains(lines[0], "file=dir%2C1%3A2/a%25b.scenario.yaml,") {
		t.Errorf("file property not properly escaped: %q", lines[0])
	}
	if !strings.Contains(lines[0], "100%25 failed") {
		t.Errorf("percent sign in message not escaped: %q", lines[0])
	}
	if strings.Contains(lines[0], "\r") {
		t.Errorf("raw CR leaked into annotation: %q", lines[0])
	}
}

func TestWriteFileCreates0600(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.sarif")
	if err := WriteFile(out, sampleReport(), "scenarios/main.scenario.yaml"); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("mode = %o, want 0600", mode)
	}
	var buf bytes.Buffer
	if err := WriteGitHubAnnotations(&buf, sampleReport(), "scenarios/main.scenario.yaml"); err != nil {
		t.Fatalf("WriteGitHubAnnotations: %v", err)
	}
	if !strings.Contains(buf.String(), "::error ") || !strings.Contains(buf.String(), "::warning ") {
		t.Errorf("expected error and warning annotations, got:\n%s", buf.String())
	}
}

func TestNormalizeURIStripsAbsoluteAndParent(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/abs/path/scenarios/main.scenario.yaml", "abs/path/scenarios/main.scenario.yaml"},
		{"../../scenarios/main.scenario.yaml", "scenarios/main.scenario.yaml"},
		{"./scenarios/main.scenario.yaml", "scenarios/main.scenario.yaml"},
		{"", "scenario.yaml"},
		{"/", "scenario.yaml"},
	}
	for _, tc := range cases {
		if got := normalizeURI(tc.in); got != tc.want {
			t.Errorf("normalizeURI(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
