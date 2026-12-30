// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sarif

import (
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

func TestSARIFURIPercentEncodesSegmentsButAnnotationsDoNot(t *testing.T) {
	rep := artifact.Report{Assertions: []artifact.Assertion{{ID: "s.fails", Outcome: "fail", Reason: "STEP-REJECTED"}}}
	path := "proj/my scenario#1?x/100%.scenario.yaml"
	doc := Build(rep, path)
	got := doc.Runs[0].Results[0].Locations[0].PhysicalLocation.ArtifactLocation.URI
	want := "proj/my%20scenario%231%3Fx/100%25.scenario.yaml"
	if got != want {
		t.Errorf("SARIF uri = %q, want %q", got, want)
	}
	if fp := doc.Runs[0].Results[0].PartialFingerprints["cdxAssertionId/v1"]; fp != fingerprint(path, "s.fails") {
		t.Errorf("fingerprint changed with encoding: %s", fp)
	}
	ann := FormatGitHubAnnotations(rep, path)
	if !strings.Contains(ann, "file=proj/my scenario#1?x/100%25.scenario.yaml,") {
		t.Errorf("annotation file path should stay unencoded, got %q", ann)
	}
	if encodeURIPath("a/b-c_d.e~f") != "a/b-c_d.e~f" {
		t.Errorf("plain path changed: %q", encodeURIPath("a/b-c_d.e~f"))
	}
}

func TestExtraFindingIsErrorResultAndAnnotation(t *testing.T) {
	rep := artifact.Report{Assertions: []artifact.Assertion{{ID: "s.fails", Outcome: "pass"}}}
	extra := []Finding{{ID: "golden", Outcome: "fail", Reason: "GOLDEN-MISMATCH"}}
	doc := BuildWithFindings(rep, "s.scenario.yaml", extra)
	if len(doc.Runs[0].Results) != 1 || doc.Runs[0].Results[0].Level != "error" || doc.Runs[0].Results[0].RuleID != "cdx/GOLDEN-MISMATCH" {
		t.Fatalf("results = %+v", doc.Runs[0].Results)
	}
	ann := FormatGitHubAnnotationsWithFindings(rep, "s.scenario.yaml", extra)
	if !strings.HasPrefix(ann, "::error file=s.scenario.yaml,line=1,title=cdx/GOLDEN-MISMATCH::golden: fail (GOLDEN-MISMATCH)") {
		t.Errorf("annotation = %q", ann)
	}
}

const lineScenario = `version: 1
name: demo
steps:
  - id: create-note
    create:
      template: "M:T"
    expect:
      visible:
        Alice:
          - "M:T"
      not_visible:
        Carol: ["M:Other"]
  - id: "second"
    exercise:
      choice: Go
    expect:
      fails: not_found
invariants:
  - never:
      party: Carol
      sees: "M:T"
  - never:
      party: Dave
      sees: "M:T"
`

func TestLocateLinesFindsAssertionLines(t *testing.T) {
	rep := artifact.Report{Assertions: []artifact.Assertion{
		{ID: "create-note.expect.visible[Alice][M:T]", Outcome: "fail"},
		{ID: "create-note.expect.not_visible[Carol][M:Other]", Outcome: "fail"},
		{ID: "second.expect.fails", Outcome: "fail"},
		{ID: "second.fails", Outcome: "fail"},
		{ID: "invariants[1].never", Outcome: "fail"},
		{ID: "run.ledger-end", Outcome: "inconclusive"},
		{ID: "missing.expect.fails", Outcome: "fail"},
	}}
	got := LocateLines(rep, []byte(lineScenario))
	want := []string{"line 10", "line 12", "line 17", "line 13", "line 22", "", ""}
	for i, a := range got.Assertions {
		if a.Location != want[i] {
			t.Errorf("%s: location %q, want %q", a.ID, a.Location, want[i])
		}
	}
	if rep.Assertions[0].Location != "" {
		t.Errorf("LocateLines modified its input")
	}
	doc := Build(got, "s.scenario.yaml")
	if line := doc.Runs[0].Results[0].Locations[0].PhysicalLocation.Region.StartLine; line != 10 {
		t.Errorf("SARIF startLine = %d, want 10", line)
	}
}
