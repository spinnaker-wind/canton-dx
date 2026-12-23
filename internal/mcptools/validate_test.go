// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// This file holds the oracle rows V01-V10 of cdx_validate_scenario
// (plan M4-PLAN rev3 section 6, design note section 3.5).

// baseScenario is a minimal valid scenario; the V02 rows mutate it.
const baseScenario = "version: \"1\"\nname: t\ndars:\n  - .daml/dist/none.dar\nparties:\n  - Alice\nsteps:\n  - id: make\n    actAs:\n      - Alice\n    create:\n      template: \"#p:M:T\"\n      args:\n        owner: $Alice\n"

// tempWorkspace returns a pinned workspace over a fresh directory with
// the given files (name -> contents).
func tempWorkspace(t *testing.T, files map[string]string) (*mcpfs.Workspace, string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := mcpfs.Open(dir, mcpfs.SafeReader)
	if err != nil {
		t.Fatal(err)
	}
	return ws, dir
}

// mustValidate runs the tool and fails on a tool error.
func mustValidate(t *testing.T, ws *mcpfs.Workspace, path string) *ValidateScenarioResult {
	t.Helper()
	r, terr := ValidateScenario(ws, ValidateScenarioInput{Path: path})
	if terr != nil {
		t.Fatalf("%s: tool error %s", path, terr.Code)
	}
	return r
}

// TestReadCapMatchesLoader pins the tool cap to the loader cap.
func TestReadCapMatchesLoader(t *testing.T) {
	if MaxScenarioReadBytes != scenario.MaxScenarioBytes {
		t.Fatalf("cap %d != scenario.MaxScenarioBytes %d", MaxScenarioReadBytes, scenario.MaxScenarioBytes)
	}
}

// TestValidateV01Corpus: every committed corpus and example scenario is
// valid, with its DAR count and claims.Scope (V01), and darCheck is
// "skipped" although no DAR was built (V10).
func TestValidateV01Corpus(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := mcpfs.Open(root, mcpfs.SafeReader)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, pat := range []string{"corpus/*/*.scenario.yaml", "examples/*/scenarios/*.scenario.yaml"} {
		m, gerr := filepath.Glob(filepath.Join(root, filepath.FromSlash(pat)))
		if gerr != nil {
			t.Fatal(gerr)
		}
		for _, p := range m {
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				t.Fatal(rerr)
			}
			paths = append(paths, filepath.ToSlash(rel))
		}
	}
	if len(paths) < 5 {
		t.Fatalf("found only %d scenarios", len(paths))
	}
	for _, p := range paths {
		r := mustValidate(t, ws, p)
		if !r.Valid || len(r.Diagnostics) != 0 {
			t.Errorf("%s: valid=%v diagnostics=%+v", p, r.Valid, r.Diagnostics)
		}
		if r.DARCheck != DARCheckSkipped || r.ClaimsScope != claims.Scope {
			t.Errorf("%s: darCheck=%q claimsScope=%q", p, r.DARCheck, r.ClaimsScope)
		}
		if r.Summary.Steps == 0 || r.Summary.Parties == 0 {
			t.Errorf("%s: summary %+v", p, r.Summary)
		}
		if strings.HasPrefix(p, "corpus/") && r.Summary.DARs == 0 {
			t.Errorf("%s: corpus scenario with dars count 0", p)
		}
	}
}

// TestValidateV02Invalid: invalid scenarios give valid false and the
// mapped code (V02).
func TestValidateV02Invalid(t *testing.T) {
	rows := []struct {
		name, body, code string
		wantLine         bool
	}{
		{"unknown key", baseScenario + "bogus: 1\n", "CDX-S-UNKNOWN-FIELD", true},
		{"duplicate step", baseScenario + "  - id: make\n    actAs:\n      - Alice\n    create:\n      template: \"#p:M:T\"\n      args:\n        owner: $Alice\n", "CDX-S-STEP-ID", false},
		{"no steps", "version: \"1\"\nname: t\ndars:\n  - a.dar\nparties:\n  - Alice\nsteps: []\n", "CDX-S-NO-STEPS", false},
		{"dangling ref", baseScenario + "  - id: use\n    actAs:\n      - Alice\n    exercise:\n      contract: \"$nope.created[M:T]\"\n      choice: C\n", "CDX-S-DANGLING-REF", false},
		{"anchor", strings.Replace(baseScenario, "  - Alice\nsteps", "  - &a Alice\nsteps", 1), "CDX-S-YAML-FEATURE", true},
		{"undeclared party", strings.Replace(baseScenario, "actAs:\n      - Alice", "actAs:\n      - Mallory", 1), "CDX-S-PARTY", false},
		{"empty", "", "CDX-S-EMPTY", false},
	}
	for _, row := range rows {
		ws, _ := tempWorkspace(t, map[string]string{"s.scenario.yaml": row.body})
		r := mustValidate(t, ws, "s.scenario.yaml")
		if r.Valid || len(r.Diagnostics) != 1 {
			t.Errorf("%s: valid=%v diagnostics=%+v", row.name, r.Valid, r.Diagnostics)
			continue
		}
		d := r.Diagnostics[0]
		if d.Code != row.code {
			t.Errorf("%s: code %s, want %s (message %q)", row.name, d.Code, row.code, d.Message)
		}
		if row.wantLine && d.Line == 0 {
			t.Errorf("%s: no line number", row.name)
		}
		if d.Col != 0 {
			t.Errorf("%s: col %d, want 0", row.name, d.Col)
		}
		if r.Summary != (ValidateSummary{}) && d.Line != 0 {
			t.Errorf("%s: loader error with non-zero summary %+v", row.name, r.Summary)
		}
	}
	// The duplicate step id is a grammar-valid identifier and is echoed.
	ws, _ := tempWorkspace(t, map[string]string{"s.scenario.yaml": rows[1].body})
	if m := mustValidate(t, ws, "s.scenario.yaml").Diagnostics[0].Message; !strings.Contains(m, "make") {
		t.Errorf("duplicate step message %q lacks the step id", m)
	}
}

// TestValidateV03Secrets: secretsCount is reported and no secret value
// appears (V03). The YAML loader refuses a secrets block today
// (CDX-S-UNKNOWN-FIELD, no value echoed), so a loaded document reports
// secretsCount 0; the count itself comes from scenario.Secrets.Len,
// checked here on a programmatic holder (decision M4S3-D9).
func TestValidateV03Secrets(t *testing.T) {
	const value = "s3cr3t-VALUE-never-shown"
	body := baseScenario + "secrets:\n  apiKey: " + value + "\n  other: x2\n"
	ws, _ := tempWorkspace(t, map[string]string{"s.scenario.yaml": body, "ok.scenario.yaml": baseScenario})
	r := mustValidate(t, ws, "s.scenario.yaml")
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if r.Valid || r.Diagnostics[0].Code != "CDX-S-UNKNOWN-FIELD" || strings.Contains(string(b), value) || strings.Contains(string(b), "apiKey") {
		t.Fatalf("secrets block: %s", b)
	}
	if ok := mustValidate(t, ws, "ok.scenario.yaml"); !ok.Valid || ok.Summary.SecretsCount != 0 {
		t.Fatalf("ok: %+v", ok)
	}
	if n := scenario.NewSecrets(map[string]string{"a": value, "b": "x"}).Len(); n != 2 {
		t.Fatalf("Secrets.Len = %d, want 2", n)
	}
	if n := (scenario.Secrets{}).Len(); n != 0 {
		t.Fatalf("zero Secrets.Len = %d", n)
	}
}

// TestValidateV04SecretShapedParty: a token-shaped party name is replaced
// by invalid-identifier and the counter goes up (V04).
func TestValidateV04SecretShapedParty(t *testing.T) {
	token := "ghp_" + strings.Repeat("A1b2", 9)
	body := strings.Replace(baseScenario, "actAs:\n      - Alice", "actAs:\n      - "+token, 1)
	ws, _ := tempWorkspace(t, map[string]string{"s.scenario.yaml": body})
	r, rejected, terr := validateScenario(ws, ValidateScenarioInput{Path: "s.scenario.yaml"})
	if terr != nil {
		t.Fatal(terr.Code)
	}
	b, _ := json.Marshal(r)
	if r.Valid || strings.Contains(string(b), token) || !strings.Contains(string(b), InvalidIdentifier) || rejected != 1 {
		t.Fatalf("rejected=%d result=%s", rejected, b)
	}
}

// TestValidateV05Hostile: anchors, aliases, deep nesting and bidi
// controls are rejected and not echoed (V05).
func TestValidateV05Hostile(t *testing.T) {
	deep := baseScenario + "x: " + strings.Repeat("[", 200) + strings.Repeat("]", 200) + "\n"
	rows := map[string]string{
		"anchor": strings.Replace(baseScenario, "  - Alice\nsteps", "  - &a Alice\nsteps", 1),
		"alias":  strings.Replace(baseScenario, "  - Alice\nsteps", "  - &a Alice\n  - *a\nsteps", 1),
		"deep":   deep,
		// A bidi control in an identifier the tool could echo (a party
		// name in the PARTY template) is refused or screened.
		"bidi party": strings.Replace(baseScenario, "  - Alice\nsteps", "  - Alice\n  - Bo\u202eb\n  - Bo\u202eb\nsteps", 1),
	}
	for name, body := range rows {
		ws, _ := tempWorkspace(t, map[string]string{"s.scenario.yaml": body})
		r := mustValidate(t, ws, "s.scenario.yaml")
		b, _ := json.Marshal(r)
		if r.Valid || strings.Contains(string(b), "\u202e") || strings.Contains(string(b), "\\u202e") {
			t.Errorf("%s: %s", name, b)
		}
	}
	// A bidi control in free text the tool never echoes (the name) does
	// not reach the result either.
	ws, _ := tempWorkspace(t, map[string]string{"s.scenario.yaml": strings.Replace(baseScenario, "name: t", "name: t\u202e", 1)})
	b, _ := json.Marshal(mustValidate(t, ws, "s.scenario.yaml"))
	if strings.Contains(string(b), "\u202e") || strings.Contains(string(b), "\\u202e") {
		t.Errorf("name bidi echoed: %s", b)
	}
}

// TestValidateV06toV09ToolErrors: path rejects, missing, too large and
// refused file kinds give tool errors (V06-V09). The FIFO row of V09 is
// covered by the mcpfs negative set; this test keeps the others.
func TestValidateV06toV09ToolErrors(t *testing.T) {
	big := baseScenario + "# " + strings.Repeat("x", int(MaxScenarioReadBytes)) + "\n"
	big = big[:MaxScenarioReadBytes+1]
	ws, dir := tempWorkspace(t, map[string]string{
		"ok.scenario.yaml":  baseScenario,
		"big.scenario.yaml": big,
		"d.scenario.yaml/x": "",
	})
	outside := filepath.Join(t.TempDir(), "o.scenario.yaml")
	if err := os.WriteFile(outside, []byte(baseScenario), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ok.scenario.yaml", filepath.Join(dir, "sl.scenario.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(dir, "hl.scenario.yaml")); err != nil {
		t.Skip("SKIPPED: hard links unavailable:", err)
	}
	rows := []struct {
		path string
		code ErrorCode
	}{
		{"", CodePath}, {"../x.scenario.yaml", CodePath}, {"/etc/x.scenario.yaml", CodePath},
		{"-x.scenario.yaml", CodePath}, {"ok.yaml", CodePath}, {"a\\b.scenario.yaml", CodePath},
		{strings.Repeat("a", 200) + ".scenario.yaml", CodePath}, {"a//b.scenario.yaml", CodePath},
		{".git/x.scenario.yaml", CodePath}, {".hidden.scenario.yaml", CodePath}, {"sub/.h/x.scenario.yaml", CodePath},
		{"missing.scenario.yaml", CodeNotFound},
		{"big.scenario.yaml", CodeTooLarge},
		{"sl.scenario.yaml", CodePath}, {"d.scenario.yaml", CodePath}, {"hl.scenario.yaml", CodePath},
	}
	for _, row := range rows {
		r, terr := ValidateScenario(ws, ValidateScenarioInput{Path: row.path})
		if terr == nil || terr.Code != row.code || r != nil {
			got := ErrorCode("none")
			if terr != nil {
				got = terr.Code
			}
			t.Errorf("%q: got %s, want %s", row.path, got, row.code)
		}
	}
	if r := mustValidate(t, ws, "ok.scenario.yaml"); !r.Valid {
		t.Fatalf("ok: %+v", r.Diagnostics)
	}
}

// TestValidateV10MissingDAR: a DAR reference to a file that does not
// exist is still valid; the DAR is never opened (V10). A DAR reference
// that is a directory would fail any open, so it proves no open happens.
func TestValidateV10MissingDAR(t *testing.T) {
	body := strings.Replace(baseScenario, "  - .daml/dist/none.dar\n", "  - .daml/dist/none.dar\n  - adir.dar\n", 1)
	ws, dir := tempWorkspace(t, map[string]string{"s.scenario.yaml": body})
	if err := os.Mkdir(filepath.Join(dir, "adir.dar"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := mustValidate(t, ws, "s.scenario.yaml")
	if !r.Valid || r.Summary.DARs != 2 || r.DARCheck != DARCheckSkipped {
		t.Fatalf("%+v", r)
	}
	unsafe := strings.Replace(baseScenario, "  - .daml/dist/none.dar\n", "  - ../x.dar\n", 1)
	ws2, _ := tempWorkspace(t, map[string]string{"s.scenario.yaml": unsafe})
	if r2 := mustValidate(t, ws2, "s.scenario.yaml"); r2.Valid || r2.Diagnostics[0].Code != "CDX-S-DAR-REF" {
		t.Fatalf("unsafe dar: %+v", r2)
	}
}

// TestValidateMappingClosed: every sentinel of the design note mapping
// resolves to its code, and an unknown error to CDX-S-OTHER.
func TestValidateMappingClosed(t *testing.T) {
	seen := map[string]bool{}
	for _, dr := range diagRules {
		for _, s := range dr.sentinels {
			if got := ruleFor(&scenario.Error{Err: s}).code; got != dr.code {
				t.Errorf("%v -> %s, want %s", s, got, dr.code)
			}
		}
		seen[dr.code] = true
		if !strings.HasPrefix(dr.code, "CDX-S-") {
			t.Errorf("bad code %s", dr.code)
		}
	}
	if len(seen) != 19 {
		t.Errorf("%d codes, want 19", len(seen))
	}
	if ruleFor(os.ErrClosed).code != "CDX-S-OTHER" {
		t.Error("fallback")
	}
}

// TestValidateLineSuffix: only a trailing "line N" is read.
func TestValidateLineSuffix(t *testing.T) {
	var e Echo
	for detail, want := range map[string]int{"line 3": 3, "x; line 12": 12, "line 3; y": 0, "xline 4": 0, "line 0": 0} {
		d := diagnose(&scenario.Error{Err: scenario.ErrUnparsable, Detail: detail}, true, &e)
		if d.Line != want {
			t.Errorf("%q: line %d, want %d", detail, d.Line, want)
		}
	}
	if d := diagnose(&scenario.Error{Err: scenario.ErrUnparsable, Detail: "line 3"}, false, &e); d.Line != 0 {
		t.Error("validate-phase error got a line")
	}
}
