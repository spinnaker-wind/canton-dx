// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file is the oracle table of section 4 of
// docs/design/m2-test-runner-corpus.md: the strict report-reading rules
// that close the two independent security review follow-ups of PR #306 for issue #292.
//
//   - LOW-1 (rows L01-L08): a diagnostic code that is malformed, or a
//     near match of CDX-W-DERIVED-MISMATCH, is ErrInvalidReport, never a
//     silently skipped "other code".
//   - LOW-2 (rows L09-L14): a report in which any JSON object repeats a
//     key is ErrInvalidReport, so a trailing "diagnostics":[] cannot
//     shadow an earlier mismatch under encoding/json's last-key-wins rule.
//   - Rows L15-L17 pin what must keep working (no false refusals).
//
// TestStrictReportGuardsAreNeeded is the guard mutation test: with each
// new guard switched off, at least one row that names it must change
// from a refusal to a clean pass, which proves the guard is what refuses
// it (the failing twin of every row).

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// lowReport builds a one-assertion Report v1 document whose evidence
// object is the raw JSON text evidence. It is spliced in as text, not
// marshalled, so a row can hold a repeated key or an escaped key.
func lowReport(evidence string) []byte {
	return []byte(`{"schema":"cdx.report.v1","sensitivity":"cross-party","meta":{"backend":"sandbox","tier":"T2","evidenceClass":"observed+derived"},"parties":{},"steps":[],"assertions":[{"id":"s1.expect.not_visible[Bob][Iou:Iou]","outcome":"inconclusive","reason":"DERIVED-MISMATCH","evidence":` + evidence + `}]}`)
}

// lowDiag is the evidence object holding one diagnostic with code.
// code is inserted as a JSON string literal body, so it may hold JSON
// escapes such as \u00a0.
func lowDiag(code string) string {
	return `{"diagnostics":[{"code":"` + code + `","derived":"witness","observed":"absent","party":"Bob","step":"s1","template":"Iou:Iou"}]}`
}

// lowMismatchList is a diagnostics list that holds one exact mismatch.
const lowMismatchList = `[{"code":"CDX-W-DERIVED-MISMATCH","derived":"witness","observed":"absent","party":"Bob","step":"s1","template":"Iou:Iou"}]`

// lowRow is one oracle row. want is the sentinel error CheckReport must
// return (nil for a clean report). guard names the reportGuards field
// that must refuse the row ("" when no new guard is involved).
type lowRow struct {
	id    string
	data  func(t testing.TB) []byte
	want  error
	guard string
}

// lowRows is the section 4 oracle table, row for row.
var lowRows = []lowRow{
	{id: "L01", data: func(testing.TB) []byte { return lowReport(lowDiag("cdx-w-derived-mismatch")) }, want: ErrInvalidReport, guard: "strictCodes"},
	{id: "L02", data: func(testing.TB) []byte { return lowReport(lowDiag("CDX_W_DERIVED_MISMATCH")) }, want: ErrInvalidReport, guard: "strictCodes"},
	{id: "L03", data: func(testing.TB) []byte { return lowReport(lowDiag(" CDX-W-DERIVED-MISMATCH")) }, want: ErrInvalidReport, guard: "strictCodes"},
	{id: "L04", data: func(testing.TB) []byte { return lowReport(lowDiag("CDX-W-DERIVED-MISMATCH\\t")) }, want: ErrInvalidReport, guard: "strictCodes"},
	{id: "L05", data: func(testing.TB) []byte { return lowReport(lowDiag("CDX-W-DERIVED.MISMATCH")) }, want: ErrInvalidReport, guard: "strictCodes"},
	{id: "L06", data: func(testing.TB) []byte { return lowReport(lowDiag("Cdx-W-Derived--Mismatch")) }, want: ErrInvalidReport, guard: "strictCodes"},
	{id: "L07", data: func(testing.TB) []byte { return lowReport(lowDiag("cdx-w-other")) }, want: ErrInvalidReport, guard: "strictCodes"},
	{id: "L08", data: func(testing.TB) []byte { return lowReport(lowDiag("CDX-W-DERIVED-MISMATCH\u00a0")) }, want: ErrInvalidReport, guard: "strictCodes"},
	{id: "L09", data: func(testing.TB) []byte {
		return lowReport(`{"diagnostics":` + lowMismatchList + `,"diagnostics":[]}`)
	}, want: ErrInvalidReport, guard: "uniqueKeys"},
	{id: "L10", data: func(testing.TB) []byte {
		return lowReport(`{"diagnostics":` + lowMismatchList + `,"\u0064iagnostics":[]}`)
	}, want: ErrInvalidReport, guard: "uniqueKeys"},
	{id: "L11", data: func(testing.TB) []byte {
		b := lowReport(`{"diagnostics":` + lowMismatchList + `}`)
		return []byte(strings.TrimSuffix(string(b), "}") + `,"assertions":[]}`)
	}, want: ErrInvalidReport, guard: "uniqueKeys"},
	{id: "L12", data: func(testing.TB) []byte {
		return lowReport(`{"diagnostics":[{"code":"CDX-W-DERIVED-MISMATCH","code":"CDX-W-OTHER","derived":"witness","observed":"absent","party":"Bob","step":"s1","template":"Iou:Iou"}]}`)
	}, want: ErrInvalidReport, guard: "uniqueKeys"},
	{id: "L13", data: func(testing.TB) []byte {
		return lowReport(`{"x":` + strings.Repeat("[", MaxReportDepth+1) + strings.Repeat("]", MaxReportDepth+1) + `}`)
	}, want: ErrInvalidReport, guard: "uniqueKeys"},
	{id: "L14", data: func(testing.TB) []byte { return append(lowReport(`{}`), []byte(` {}`)...) }, want: ErrInvalidReport},
	{id: "L15", data: func(testing.TB) []byte { return lowReport(lowDiag("CDX-W-OTHER")) }, want: nil},
	{id: "L16", data: func(testing.TB) []byte {
		return lowReport(`{"a":{"diagnostics":[]},"b":{"diagnostics":[]},"diagnostics":[]}`)
	}, want: nil},
	{id: "L17", data: func(testing.TB) []byte { return lowReport(lowDiag("CDX-W-DERIVED-MISMATCH")) }, want: ErrUnlistedMismatch},
	{id: "L18", data: func(t testing.TB) []byte { return readTestdata(t, "report-clean.json") }, want: nil},
	// Independent security review of PR #307 LOW-1: keys that differ only by case are the same
	// struct field for encoding/json (last wins), so they must count as
	// repeats.
	{id: "L19", data: func(testing.TB) []byte { return lowTrailingTop(`"Assertions":[]`) }, want: ErrInvalidReport, guard: "foldKeys"},
	{id: "L20", data: func(testing.TB) []byte { return lowTrailingEvidence(`"Evidence":{}`) }, want: ErrInvalidReport, guard: "foldKeys"},
	{id: "L21", data: func(testing.TB) []byte { return lowTrailingEvidence(`"EVIDENCE":null`) }, want: ErrInvalidReport, guard: "foldKeys"},
	{id: "L22", data: func(testing.TB) []byte { return lowTrailingEvidence(`"\u0045vidence":{}`) }, want: ErrInvalidReport, guard: "foldKeys"},
	{id: "L23", data: func(testing.TB) []byte { return lowTrailingTop(`"a\u017f\u017fertions":[]`) }, want: ErrInvalidReport, guard: "foldKeys"},
	// Independent security review of PR #307 LOW-2: a renamed map key would simply not be read.
	{id: "L24", data: func(testing.TB) []byte { return lowReport(`{"Diagnostics":` + lowMismatchList + `}`) }, want: ErrInvalidReport, guard: "strictKeys"},
	{id: "L25", data: func(testing.TB) []byte { return lowReport(`{"DIAGNOSTICS":` + lowMismatchList + `}`) }, want: ErrInvalidReport, guard: "strictKeys"},
	{id: "L26", data: func(testing.TB) []byte {
		return lowReport(`{"diagnostics":[{"code":"CDX-W-OTHER","Divergence":"DV-001","derived":"witness","observed":"absent","party":"Bob","step":"s1","template":"Iou:Iou"}]}`)
	}, want: ErrInvalidReport, guard: "strictKeys"},
	{id: "L27", data: func(testing.TB) []byte { return lowReport(`{"Diagnostic":[],"diagnosticsNote":"x"}`) }, want: nil},
}

// lowTrailingTop is the one-mismatch report with text appended as a
// last top-level member (after "assertions").
func lowTrailingTop(member string) []byte {
	b := lowReport(`{"diagnostics":` + lowMismatchList + `}`)
	return []byte(strings.TrimSuffix(string(b), "}") + "," + member + "}")
}

// lowTrailingEvidence is the one-mismatch report with text appended as
// a last member of the assertion object (after "evidence").
func lowTrailingEvidence(member string) []byte {
	b := string(lowReport(`{"diagnostics":` + lowMismatchList + `}`))
	return []byte(strings.TrimSuffix(b, "}]}") + "," + member + "}]}")
}

// checkLowRow runs one row under guards g and returns a description of
// any disagreement with the row's expectation, or "".
func checkLowRow(r lowRow, data []byte, g reportGuards) string {
	_, err := checkReportWith(data, Allowlist{}, g)
	switch {
	case r.want == nil && err != nil:
		return "got " + err.Error() + ", want a clean report"
	case r.want != nil && !errors.Is(err, r.want):
		if err == nil {
			return "got a clean report, want " + r.want.Error()
		}
		return "got " + err.Error() + ", want " + r.want.Error()
	}
	return ""
}

func TestStrictReportOracle(t *testing.T) {
	for _, r := range lowRows {
		t.Run(r.id, func(t *testing.T) {
			if msg := checkLowRow(r, r.data(t), allReportGuards); msg != "" {
				t.Fatal(msg)
			}
			// The public entry point must agree with the guarded one.
			if _, err := CheckReport(r.data(t), Allowlist{}); (r.want == nil) != (err == nil) || (r.want != nil && !errors.Is(err, r.want)) {
				t.Fatalf("CheckReport = %v, want %v", err, r.want)
			}
		})
	}
}

// TestStrictReportGuardsAreNeeded switches each new guard off in turn:
// every row that names the guard must then stop being refused with
// ErrInvalidReport, and rows that do not name it must keep their
// expectation. This proves the guard, and only the guard, refuses them.
func TestStrictReportGuardsAreNeeded(t *testing.T) {
	for _, guard := range []string{"strictCodes", "uniqueKeys", "foldKeys", "strictKeys"} {
		g := allReportGuards
		switch guard {
		case "strictCodes":
			g.strictCodes = false
		case "uniqueKeys":
			g.uniqueKeys = false
		case "foldKeys":
			g.foldKeys = false
		case "strictKeys":
			g.strictKeys = false
		}
		n := 0
		for _, r := range lowRows {
			msg := checkLowRow(r, r.data(t), g)
			if r.guard == guard {
				n++
				if msg == "" {
					t.Errorf("%s: with %s off the row is still refused; the guard is not what refuses it", r.id, guard)
				}
			} else if msg != "" && r.guard == "" {
				t.Errorf("%s: with %s off: %s", r.id, guard, msg)
			}
		}
		if n == 0 {
			t.Errorf("no row names guard %s", guard)
		}
	}
}

// TestStrictReportShadowingIsCaught is the end-to-end form of LOW-2: the
// planted-mismatch testdata report, edited by hand to add a trailing
// empty diagnostics list, must still fail, and must fail for the repeated
// key rather than pass as clean.
func TestStrictReportShadowingIsCaught(t *testing.T) {
	src := string(readTestdata(t, "report-planted-mismatch.json"))
	edited := strings.Replace(src, `"template": "Iou:Iou"
      }`, `"template": "Iou:Iou",
        "diagnostics": []
      }`, 1)
	if edited == src {
		t.Fatal("the edit did not apply; the testdata layout changed")
	}
	if _, err := CheckReport([]byte(edited), Allowlist{}); !errors.Is(err, ErrInvalidReport) {
		t.Fatalf("CheckReport(shadowed) = %v, want ErrInvalidReport", err)
	}
	g := allReportGuards
	g.uniqueKeys = false
	if _, err := checkReportWith([]byte(edited), Allowlist{}, g); err != nil {
		t.Fatalf("failing twin: with uniqueKeys off the shadowed report should read as clean, got %v", err)
	}
}

func TestValidDiagnosticCode(t *testing.T) {
	good := []string{"CDX-W-DERIVED-MISMATCH", "A", "A1-B2", strings.Repeat("A", MaxDiagnosticCodeBytes)}
	bad := []string{"", "-A", "A-", "A--B", "a", "A_B", "A B", "A.B", "\u00c4", strings.Repeat("A", MaxDiagnosticCodeBytes+1)}
	for _, c := range good {
		if !validDiagnosticCode(c) {
			t.Errorf("validDiagnosticCode(%q) = false, want true", c)
		}
	}
	for _, c := range bad {
		if validDiagnosticCode(c) {
			t.Errorf("validDiagnosticCode(%q) = true, want false", c)
		}
	}
	if nearMismatchCode(DiagnosticDerivedMismatch) {
		t.Error("the exact code must not count as a near match")
	}
	if !nearMismatchCode("  cdx__w..derived - mismatch  ") {
		t.Error("a folded variant must count as a near match")
	}
	if nearMismatchCode("CDX-W-DERIVED-MISMATCHES") {
		t.Error("a different code must not count as a near match")
	}
}

// lowRowIDRe finds the row ids of section 4 of the design note.
var lowRowIDRe = regexp.MustCompile(`(?m)^\| (L\d\d) \|`)

// TestStrictReportTableMatchesDesignNote fails if a row id is in the
// design note and not in lowRows, or the other way round.
func TestStrictReportTableMatchesDesignNote(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "internal", "design", "m2-test-runner-corpus.md"))
	if err != nil {
		t.Fatal(err)
	}
	var inDoc, inTest []string
	for _, m := range lowRowIDRe.FindAllStringSubmatch(string(b), -1) {
		inDoc = append(inDoc, m[1])
	}
	for _, r := range lowRows {
		inTest = append(inTest, r.id)
	}
	sort.Strings(inDoc)
	sort.Strings(inTest)
	if strings.Join(inDoc, ",") != strings.Join(inTest, ",") {
		t.Fatalf("design note rows %v != test rows %v", inDoc, inTest)
	}
}

// TestFoldKey pins the key fold: ASCII case, the encoding/json special
// folds (long s, Kelvin sign) and an escaped key all fold together, and
// different keys stay different.
func TestFoldKey(t *testing.T) {
	same := [][2]string{{"Evidence", "evidence"}, {"EVIDENCE", "evidence"}, {"a\u017f\u017fertions", "assertions"}, {"\u212aey", "key"}}
	for _, p := range same {
		if foldKey(p[0]) != foldKey(p[1]) {
			t.Errorf("foldKey(%q) != foldKey(%q)", p[0], p[1])
		}
	}
	if foldKey("diagnostic") == foldKey("diagnostics") {
		t.Error("different keys must not fold together")
	}
}

// TestPR307ShadowingTwin is the end-to-end failing twin of PR #307 LOW-1:
// the planted-mismatch testdata report with a trailing "Evidence":{} on
// its assertion must be refused, and with foldKeys off it reads clean,
// which is the hole the review described.
func TestPR307ShadowingTwin(t *testing.T) {
	data := lowTrailingEvidence(`"Evidence":{}`)
	if _, err := CheckReport(data, Allowlist{}); !errors.Is(err, ErrInvalidReport) {
		t.Fatalf("CheckReport = %v, want ErrInvalidReport", err)
	}
	g := allReportGuards
	g.foldKeys = false
	if _, err := checkReportWith(data, Allowlist{}, g); err != nil {
		t.Fatalf("failing twin: with foldKeys off the shadowed report should read clean, got %v", err)
	}
	g = allReportGuards
	g.strictKeys = false
	ren := lowReport(`{"Diagnostics":` + lowMismatchList + `}`)
	if _, err := checkReportWith(ren, Allowlist{}, g); err != nil {
		t.Fatalf("failing twin: with strictKeys off the renamed list should read clean, got %v", err)
	}
}
