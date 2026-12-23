// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
	"github.com/spinnaker-wind/canton-dx/internal/scaffold"
)

// This file holds the tests of slice M4-S5b that belong to the pure tool
// package: the summary counts that S4 deferred (design note R13 and R16) and
// the exported input patterns that the MCP input schema is built from
// (decision M4S5b-D1, the independent security reviewer's condition on the review of PR 346).

// statusReport is a report with the given step statuses and party names.
func statusReport(statuses []string, parties []string) string {
	var steps, ps []string
	for i, s := range statuses {
		steps = append(steps, `{"id":"s`+string(rune('a'+i))+`","status":"`+s+`"}`)
	}
	for _, p := range parties {
		ps = append(ps, `"`+p+`":"hint"`)
	}
	return `{"schema":"cdx.report.v1","sensitivity":"cross-party","meta":{"backend":"sandbox","tier":"T1","evidenceClass":"observed","claimsScope":"x"},"parties":{` +
		strings.Join(ps, ",") + `},"steps":[` + strings.Join(steps, ",") + `],"assertions":[]}`
}

// R16 and R13: the summary counts every step once by closed status word and
// counts the declared parties, and echoes no name.
func TestInspectSummaryStepAndPartyCounts(t *testing.T) {
	doc := statusReport([]string{"ok", "ok", "failed", "skipped", "skipped", "skipped", "exploded", "ghp_0123456789abcdefghijklmnopqrstuvwxyz0"}, []string{"Alice", "Bob", "Carol"})
	ws, _ := tempWorkspace(t, map[string]string{"r.json": doc})
	r := inspect(t, ws, InspectStepInput{Report: "r.json"}).(*InspectSummaryResult)
	if want := (InspectStepCounts{OK: 2, Failed: 1, Skipped: 3, Other: 2}); r.StepCounts != want {
		t.Errorf("step counts %+v, want %+v", r.StepCounts, want)
	}
	if r.PartyCount != 3 {
		t.Errorf("party count %d, want 3", r.PartyCount)
	}
	sum := r.StepCounts.OK + r.StepCounts.Failed + r.StepCounts.Skipped + r.StepCounts.Other
	if sum != 8 {
		t.Errorf("the four step counts add up to %d, want the 8 steps of the report", sum)
	}
	// Nothing from the file is echoed: not a party name, not the odd status.
	out := encode(t, r)
	for _, bad := range []string{"Alice", "Bob", "Carol", "exploded", "ghp_"} {
		if strings.Contains(out, bad) {
			t.Errorf("the summary echoes %q: %s", bad, out)
		}
	}
	// The two new fields are file-derived and so listed as untrusted (the
	// source-tag test TestInspectSources walks the same rule; this pins the
	// two pointers by name).
	for _, p := range []string{"/stepCounts", "/partyCount"} {
		if !slices.Contains(r.Untrusted, p) {
			t.Errorf("untrusted lacks %s: %v", p, r.Untrusted)
		}
	}
	if err := CheckSources(r, r.Untrusted); err != nil {
		t.Errorf("CheckSources: %v", err)
	}
}

// An empty report still has the two fields, as zeros (they are not
// omitempty, so a client can tell "none" from "not reported").
func TestInspectSummaryCountsZero(t *testing.T) {
	ws, _ := tempWorkspace(t, map[string]string{"r.json": statusReport(nil, nil)})
	r := inspect(t, ws, InspectStepInput{Report: "r.json"}).(*InspectSummaryResult)
	if r.StepCounts != (InspectStepCounts{}) || r.PartyCount != 0 {
		t.Errorf("zero report: %+v %d", r.StepCounts, r.PartyCount)
	}
	out := encode(t, r)
	if !strings.Contains(out, `"stepCounts":{"ok":0,"failed":0,"skipped":0,"other":0}`) || !strings.Contains(out, `"partyCount":0`) {
		t.Errorf("the zero counts are not on the wire: %s", out)
	}
}

// D1 (decision M4S5b-D1): the exported pattern constants are the text the
// handlers compile. For explain this closes the S2 decision M4S2-D1: a
// lower-case code is accepted by the handler and by the advertised pattern.
func TestExplainPatternIsTheHandlerPattern(t *testing.T) {
	re := regexp.MustCompile(ExplainCodePattern)
	for _, c := range []struct {
		in string
		ok bool
	}{
		{"CONTRACT_NOT_FOUND", true}, {"contract_not_found", true}, {"Mixed.Case-9", true},
		{"abc", true}, {"ab", false}, {"", false}, {"has space", false}, {"bad/slash", false},
		{strings.Repeat("A", 80), true}, {strings.Repeat("A", 81), false}, {"caf\u00e9x", false},
	} {
		if got := re.MatchString(c.in); got != c.ok {
			t.Errorf("pattern on %q = %v, want %v", c.in, got, c.ok)
		}
		// The handler refuses exactly what the pattern refuses PLUS what the
		// stricter second layer, errcatalog.NormalizeCode, refuses (3 to 64
		// characters, a letter first, no '.' or '-' after normalization). So
		// the advertised pattern is never narrower than the handler, and a
		// value the pattern refuses is always refused by the handler.
		_, terr := ExplainError(ExplainErrorInput{Code: c.in})
		refused := terr != nil && terr.Code == CodeInput
		_, normOK := errcatalog.NormalizeCode(c.in)
		if want := !c.ok || !normOK; refused != want {
			t.Errorf("handler on %q: refused=%v, want %v (pattern accepts=%v, NormalizeCode accepts=%v)", c.in, refused, want, c.ok, normOK)
		}
		if !refused && !c.ok {
			t.Errorf("handler accepts %q although the advertised pattern refuses it", c.in)
		}
	}
}

// The scaffold name pattern is the same text as scaffold's own pattern:
// on a corpus the two agree, except for the reserved names, which only the
// handler refuses (the schema is deliberately a little wider there).
func TestScaffoldNamePatternAgreesWithScaffold(t *testing.T) {
	re := regexp.MustCompile(ScaffoldNamePattern)
	reserved := []string{"con", "prn", "aux", "nul", "com1", "com9", "lpt1", "lpt9", "daml", "daml-prim", "daml-stdlib", "daml-script"}
	corpus := append([]string{"a", "demo", "my-app", "a1-b2", "9lives", "-lead", "trail-", "dou--ble", "UPPER", "under_score", "dot.name", "", " ", "sp ace", "a/b", "..", strings.Repeat("a", 64), strings.Repeat("a", 65), "caf\u00e9"}, reserved...)
	for _, name := range corpus {
		patOK := re.MatchString(name) && len(name) <= MaxProjectNameInput
		valErr := scaffold.ValidateName(name)
		switch {
		case patOK && valErr != nil && !slices.Contains(reserved, name):
			t.Errorf("pattern accepts %q but scaffold.ValidateName refuses it for a reason other than a reserved name: %v", name, valErr)
		case !patOK && valErr == nil:
			t.Errorf("pattern refuses %q but scaffold.ValidateName accepts it", name)
		}
	}
}

// The path and id patterns are anchored at both ends and refuse a trailing
// newline (Go's $ without the m flag does not match before one; the JSON
// Schema pattern of a client is "unanchored by default", so the advertised
// text must carry its own anchors).
func TestExportedPatternsAreAnchored(t *testing.T) {
	for name, p := range map[string]string{
		"ExplainCodePattern": ExplainCodePattern, "ScaffoldNamePattern": ScaffoldNamePattern,
		"ScenarioPathPattern": ScenarioPathPattern, "ReportPathPattern": ReportPathPattern, "StepIDPattern": StepIDPattern,
	} {
		if !strings.HasPrefix(p, "^") || !strings.HasSuffix(p, "$") {
			t.Errorf("%s is not anchored: %s", name, p)
		}
		re := regexp.MustCompile(p)
		if re.MatchString("a\n") || re.MatchString("\nabc") {
			t.Errorf("%s accepts a value with a newline", name)
		}
	}
}

// TemplateNames returns a copy: changing it does not change the list the
// handler checks.
func TestTemplateNamesIsACopy(t *testing.T) {
	got := TemplateNames()
	if !slices.Equal(got, scaffold.Templates) || len(got) == 0 {
		t.Fatalf("TemplateNames = %v, scaffold.Templates = %v", got, scaffold.Templates)
	}
	got[0] = "tampered"
	if scaffold.Templates[0] == "tampered" {
		t.Error("TemplateNames returned the live slice")
	}
}
