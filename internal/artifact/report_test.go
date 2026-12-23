// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

func rawReport(run string) Report {
	return Report{
		Meta: Meta{
			Cdx:           "0.0.0-dev",
			SDK:           "3.7.4",
			DPM:           "1.1.3",
			Backend:       "sandbox",
			Tier:          "T2",
			EvidenceClass: "observed+derived",
			ReadInterval:  &ReadInterval{Before: "off-before-" + run, After: "off-after-" + run},
			ClaimsScope:   claims.Scope,
			Timestamps:    &Timestamps{Started: "2026-11-22T18:00:00Z", Ended: "2026-11-22T18:00:01Z"},
		},
		Parties: map[string]string{
			"Alice": "Alice::" + run,
			"Bob":   "Bob::" + run,
		},
		Steps: []Step{{
			ID:       "issue",
			Status:   "ok",
			UpdateID: "upd-" + run,
			Duration: "15ms",
			CostEstimation: map[string]any{
				"traffic": 42,
			},
			NormalizedTree: map[string]any{
				"contractId": "cid-iou-" + run,
				"template":   "Iou",
			},
			Derived: &Derived{
				Informees: []string{"Bob::" + run, "Alice::" + run},
				Witnesses: []string{"Alice::" + run},
			},
			Observed: &Observed{ByParty: map[string]PartyObservation{
				"Alice::" + run: {
					Offset: "off-alice-" + run,
					Events: []any{map[string]any{"contractId": "cid-iou-" + run}},
				},
				"Bob::" + run: {Offset: "off-bob-" + run},
			}},
			Diff: &Diff{
				Created: []ContractRef{{ContractID: "cid-iou-" + run, Template: "Iou"}},
			},
		}},
		Assertions: []Assertion{
			{
				ID:       "visible-alice",
				Outcome:  "pass",
				Location: "scenarios/iou.scenario.yaml:10",
				Evidence: map[string]any{"party": "Alice::" + run},
			},
			{
				ID:      "not-visible-bob",
				Outcome: "inconclusive",
				Reason:  "UNVERIFIED-SEMANTICS:C-08",
			},
		},
	}
}

func TestWriteNormalizedGoldenAndStable(t *testing.T) {
	var a, b bytes.Buffer
	if err := WriteNormalized(&a, rawReport("runA")); err != nil {
		t.Fatal(err)
	}
	if err := WriteNormalized(&b, rawReport("runB")); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatalf("normalized output differed across runs\nA:\n%s\nB:\n%s", a.Bytes(), b.Bytes())
	}
	var again bytes.Buffer
	if err := WriteNormalized(&again, rawReport("runA")); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), again.Bytes()) {
		t.Fatal("two writes of the same report were not byte-identical")
	}

	path := filepath.Join("testdata", "report.normalized.golden.json")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if !bytes.Equal(a.Bytes(), want) {
		t.Errorf("normalized JSON does not match golden (%s)\n got %s\nwant %s", path, a.Bytes(), want)
	}

	got := a.String()
	for _, volatile := range []string{
		"0.0.0-dev", "3.7.4", "1.1.3",
		"2026-11-22T18:00:00Z", "15ms",
		"runA", "runB", "cid-iou-", "upd-", "Alice::", "traffic",
	} {
		if strings.Contains(got, volatile) {
			t.Errorf("normalized view still contains volatile %q", volatile)
		}
	}
	if !strings.Contains(got, `"schema": "cdx.report.v1"`) {
		t.Error("missing schema")
	}
	if !strings.Contains(got, `"sensitivity": "cross-party"`) {
		t.Error("missing sensitivity")
	}
	if !strings.Contains(got, claims.Scope) {
		t.Error("missing claims scope")
	}
	if !strings.Contains(got, `"$issue.update"`) || !strings.Contains(got, `"$issue.Iou#1"`) {
		t.Error("missing symbolic IDs")
	}
	if !strings.Contains(got, `"$read.before"`) || !strings.Contains(got, `"$issue.Alice.offset"`) {
		t.Error("missing symbolic offsets")
	}
}

func TestNormalizeEmpty(t *testing.T) {
	var buf bytes.Buffer
	// The meta header is required (issue #139); the slices stay empty.
	if err := WriteNormalized(&buf, Report{Meta: Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed+derived"}}); err != nil {
		t.Fatal(err)
	}
	var r Report
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Schema != SchemaV1 || r.Sensitivity != SensitivityCrossParty {
		t.Errorf("schema/sensitivity = %q %q", r.Schema, r.Sensitivity)
	}
	if r.Meta.ClaimsScope != claims.Scope {
		t.Errorf("claimsScope = %q", r.Meta.ClaimsScope)
	}
	if r.Parties == nil || r.Steps == nil || r.Assertions == nil {
		t.Errorf("nil slices/maps in empty report: %+v", r)
	}
	if r.Meta.Timestamps != nil || r.Meta.Cdx != "" || r.Meta.SDK != "" {
		t.Errorf("volatiles present in empty normalized report: %+v", r.Meta)
	}
}

func TestNormalizeSanitizes(t *testing.T) {
	var buf bytes.Buffer
	r := Report{
		Meta: Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed", ClaimsScope: claims.Scope},
		Assertions: []Assertion{{
			ID:      "a",
			Outcome: "fail",
			Reason:  "pre\u202Eevil\x1b[31m",
		}},
	}
	if err := WriteNormalized(&buf, r); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if strings.ContainsRune(got, 0x1b) || strings.ContainsRune(got, '\u202E') || strings.ContainsRune(got, '\uFFFD') {
		t.Errorf("control leaked: %q", got)
	}
	if !strings.Contains(got, "preevil") && !strings.Contains(got, "pre") {
		t.Errorf("lost reason text: %s", got)
	}
}

func TestWriteCaps(t *testing.T) {
	err := Write(&bytes.Buffer{}, Report{
		Assertions: []Assertion{{ID: strings.Repeat("a", MaxFieldBytes+1), Outcome: "pass"}},
	})
	if !errors.Is(err, safeio.ErrTooLarge) {
		t.Errorf("field: got %v, want ErrTooLarge", err)
	}
	err = Write(&bytes.Buffer{}, Report{Steps: make([]Step, MaxSteps+1)})
	if !errors.Is(err, safeio.ErrTooLarge) {
		t.Errorf("steps: got %v, want ErrTooLarge", err)
	}
}

func TestWriteNormalizedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.json")
	if err := WriteNormalizedFile(path, rawReport("runA")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "report.normalized.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("file does not match golden")
	}
	st, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %04o, want 0600", st.Mode().Perm())
	}
	if err := WriteNormalizedFile(dir+"/../x.json", rawReport("runA")); !errors.Is(err, safeio.ErrRefused) {
		t.Errorf("dotdot: got %v, want ErrRefused", err)
	}
}

func TestSchemaFile(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "schemas", "report.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	if doc["title"] != "cdx report v1" {
		t.Errorf("title = %v", doc["title"])
	}
	req, _ := doc["required"].([]any)
	for _, key := range []string{"schema", "sensitivity", "meta", "parties", "steps", "assertions"} {
		found := false
		for _, r := range req {
			if r == key {
				found = true
			}
		}
		if !found {
			t.Errorf("schema missing required %q", key)
		}
	}
	golden, err := os.ReadFile(filepath.Join("testdata", "report.normalized.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report map[string]any
	if err := json.Unmarshal(golden, &report); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema", "sensitivity", "meta", "parties", "steps", "assertions"} {
		if _, ok := report[key]; !ok {
			t.Errorf("golden missing %q", key)
		}
	}
	meta, _ := report["meta"].(map[string]any)
	for _, vol := range []string{"cdx", "sdk", "dpm", "timestamps"} {
		if _, ok := meta[vol]; ok {
			t.Errorf("golden meta still has volatile %q", vol)
		}
	}
}

type treeLabel struct {
	Label string `json:"label"`
}

func TestWriteSanitizesTypedTrees(t *testing.T) {
	payload := "X\x1b[31m\u202E"
	cases := []struct {
		name string
		tree any
	}{
		{name: "[]string", tree: []string{payload, "ok"}},
		{name: "map[string]string", tree: map[string]string{"k": payload}},
		{name: "nested struct", tree: treeLabel{Label: payload}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			r := Report{
				Meta:  Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed", ClaimsScope: claims.Scope},
				Steps: []Step{{ID: "s", Status: "ok", NormalizedTree: tc.tree}},
			}
			if err := Write(&buf, r); err != nil {
				t.Fatal(err)
			}
			got := buf.String()
			if strings.ContainsRune(got, 0x1b) || strings.Contains(got, `\u001b`) {
				t.Errorf("ESC leaked: %s", got)
			}
			if strings.ContainsRune(got, '\u202E') || strings.Contains(got, `\u202e`) || strings.Contains(got, `\u202E`) {
				t.Errorf("RLO leaked: %s", got)
			}
			if !strings.Contains(got, "X") {
				t.Errorf("lost text: %s", got)
			}
		})
	}
}

func TestWriteKeyCollision(t *testing.T) {
	base := Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed", ClaimsScope: claims.Scope}
	cases := []struct {
		name string
		r    Report
	}{
		{name: "parties", r: Report{Meta: base, Parties: map[string]string{"Alice": "a", "Alice\u202E": "b"}}},
		{name: "byParty", r: Report{Meta: base, Steps: []Step{{
			ID: "s", Status: "ok",
			Observed: &Observed{ByParty: map[string]PartyObservation{
				"Alice":       {Offset: "1"},
				"Alice\u202E": {Offset: "2"},
			}},
		}}}},
		{name: "evidence keys", r: Report{Meta: base, Assertions: []Assertion{{
			ID: "a", Outcome: "pass",
			Evidence: map[string]string{"Alice": "a", "Alice\u202E": "b"},
		}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Write(&bytes.Buffer{}, tc.r)
			if !errors.Is(err, sanitize.ErrCollision) {
				t.Errorf("Write: got %v, want ErrCollision", err)
			}
			_, err = Normalize(tc.r)
			if !errors.Is(err, sanitize.ErrCollision) {
				t.Errorf("Normalize: got %v, want ErrCollision", err)
			}
		})
	}
}

func TestNormalizeCapsBeforeWalk(t *testing.T) {
	_, err := Normalize(Report{Steps: make([]Step, MaxSteps+1)})
	if !errors.Is(err, safeio.ErrTooLarge) {
		t.Errorf("steps: got %v, want ErrTooLarge", err)
	}
	wide := make([]any, MaxTreeNodes+1)
	_, err = Normalize(Report{Steps: []Step{{ID: "s", Status: "ok", NormalizedTree: wide}}})
	if !errors.Is(err, safeio.ErrTooLarge) {
		t.Errorf("tree: got %v, want ErrTooLarge", err)
	}
}

func TestWriteHugeTypedTree(t *testing.T) {
	r := Report{
		Meta:  Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed", ClaimsScope: claims.Scope},
		Steps: []Step{{ID: "s", Status: "ok", NormalizedTree: make([]string, 2_000_000)}},
	}
	err := Write(&bytes.Buffer{}, r)
	if !errors.Is(err, sanitize.ErrTooLarge) {
		t.Errorf("Write: got %v, want sanitize.ErrTooLarge", err)
	}
	_, err = Normalize(r)
	if !errors.Is(err, sanitize.ErrTooLarge) {
		t.Errorf("Normalize: got %v, want sanitize.ErrTooLarge", err)
	}
}

func TestWritePreservesIntegersAbove2to53(t *testing.T) {
	r := Report{
		Meta: Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed", ClaimsScope: claims.Scope},
		Steps: []Step{{
			ID:             "s",
			Status:         "ok",
			NormalizedTree: json.RawMessage(`{"n":9007199254740993}`),
		}},
	}
	var buf bytes.Buffer
	if err := Write(&buf, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "9007199254740993") {
		t.Errorf("precision lost: %s", buf.String())
	}
	if strings.Contains(buf.String(), "9007199254740992") {
		t.Errorf("rounded to 2^53: %s", buf.String())
	}
}

func TestWriteRejectsDuplicateKeys(t *testing.T) {
	r := Report{
		Meta: Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed", ClaimsScope: claims.Scope},
		Assertions: []Assertion{{
			ID:       "a",
			Outcome:  "pass",
			Evidence: json.RawMessage(`{"x":{"k":1,"k":2}}`),
		}},
	}
	err := Write(&bytes.Buffer{}, r)
	if !errors.Is(err, sanitize.ErrDuplicateKey) {
		t.Errorf("Write: got %v, want ErrDuplicateKey", err)
	}
}

// TestNormalizeUnsortedStepsPartiesObservations checks that Normalize
// plus Write produce the same golden bytes when party maps, observation
// maps, and informee lists are built in different orders, and that
// steps keep the input slice order. Why: a golden file must not flicker
// because a map was populated differently (issue #16).
//
// t is the running test. It records failures and does not write files.
func TestNormalizeUnsortedStepsPartiesObservations(t *testing.T) {
	meta := Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"} // meta is the shared report header; claimsScope is filled by prepare.
	// stepOf builds the "zeta" step. informees is the derived list in
	// the caller's order; parties is ByParty keyed by raw ledger hints.
	stepOf := func(informees []string, parties map[string]PartyObservation) Step {
		return Step{
			ID:       "zeta",
			Status:   "ok",
			Derived:  &Derived{Informees: informees, Witnesses: []string{"Alice::run", "Bob::run"}},
			Observed: &Observed{ByParty: parties},
		}
	}
	reverse := Report{ // reverse uses keys and informees in reverse lexical order (Bob before Alice).
		Meta:    meta,
		Parties: map[string]string{"Bob": "Bob::run", "Alice": "Alice::run"},
		Steps: []Step{
			stepOf([]string{"Bob::run", "Alice::run"}, map[string]PartyObservation{
				"Bob::run": {Offset: "off-bob"}, "Alice::run": {Offset: "off-alice"},
			}),
			{ID: "alpha", Status: "ok"},
		},
	}
	lexical := Report{ // lexical is the same logical report with keys and informees in lexical order.
		Meta:    meta,
		Parties: map[string]string{"Alice": "Alice::run", "Bob": "Bob::run"},
		Steps: []Step{
			stepOf([]string{"Alice::run", "Bob::run"}, map[string]PartyObservation{
				"Alice::run": {Offset: "off-alice"}, "Bob::run": {Offset: "off-bob"},
			}),
			{ID: "alpha", Status: "ok"},
		},
	}

	var a, b bytes.Buffer                                // a and b receive the two golden encodings, in bytes
	if err := WriteNormalized(&a, reverse); err != nil { // err must be nil
		t.Fatalf("WriteNormalized(reverse): %v", err)
	}
	if err := WriteNormalized(&b, lexical); err != nil { // err must be nil
		t.Fatalf("WriteNormalized(lexical): %v", err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatalf("golden bytes differed for equivalent unsorted input\nreverse:\n%s\nlexical:\n%s", a.Bytes(), b.Bytes())
	}

	got := a.String() // got is the shared golden JSON. zeta must precede alpha: Normalize does not reorder Steps.
	zetaAt := strings.Index(got, `"id": "zeta"`)
	alphaAt := strings.Index(got, `"id": "alpha"`)
	if zetaAt < 0 || alphaAt < 0 || zetaAt > alphaAt {
		t.Errorf("steps were reordered or missing; zeta=%d alpha=%d\n%s", zetaAt, alphaAt, got)
	}
	if !strings.Contains(strings.Join(strings.Fields(got), ""), `"informees":["Alice","Bob"]`) {
		t.Errorf("informees were not sorted lexically:\n%s", got)
	}
}

// TestNormalizePreservesIntegersAbove2to53 checks that integers larger
// than 2^53 (the exact integer limit of IEEE-754 binary64) survive
// Normalize and WriteNormalized as decimal digits, not a rounded
// float64. Why: ledger integers would silently change if decoded as
// float64 (issue #16). CostEstimation is omitted: Normalize drops it.
//
// t is the running test. It records failures and does not write files.
func TestNormalizePreservesIntegersAbove2to53(t *testing.T) {
	const exact = "9007199254740993"   // exact is 2^53+1, not representable in float64
	const rounded = "9007199254740992" // rounded is 2^53, the value float64 would substitute
	raw := Report{                     // raw carries exact as RawMessage in NormalizedTree and Evidence, which Normalize keeps.
		Meta: Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"},
		Steps: []Step{{
			ID: "s", Status: "ok",
			NormalizedTree: json.RawMessage(`{"n":` + exact + `}`),
		}},
		Assertions: []Assertion{{
			ID: "a", Outcome: "pass",
			Evidence: json.RawMessage(`{"n":` + exact + `}`),
		}},
	}

	norm, err := Normalize(raw) // norm is the sanitized copy of raw; err must be nil
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	trees := []struct { // trees are the sanitized objects that must hold json.Number(exact).
		name string
		v    any
	}{
		{name: "NormalizedTree", v: norm.Steps[0].NormalizedTree},
		{name: "Evidence", v: norm.Assertions[0].Evidence},
	}
	for _, tc := range trees { // tc is one tree; the index is unused
		t.Run(tc.name, func(t *testing.T) {
			// t is this subtest, so one tree's failure does not skip the other.
			m, ok := tc.v.(map[string]any) // m is the sanitized object from Value
			if !ok {
				t.Fatalf("got %T, want map[string]any", tc.v)
			}
			n, ok := m["n"].(json.Number) // n must stay an exact decimal, never float64
			if !ok {
				t.Fatalf("n is %T %v, want json.Number", m["n"], m["n"])
			}
			if n.String() != exact {
				t.Errorf("n = %q, want %q", n.String(), exact)
			}
		})
	}

	var buf bytes.Buffer                               // buf receives the golden encoding, in bytes
	if err := WriteNormalized(&buf, raw); err != nil { // err must be nil
		t.Fatalf("WriteNormalized: %v", err)
	}
	out := buf.String() // out must contain exact twice and not the rounded substitute
	if strings.Count(out, exact) != 2 {
		t.Errorf("exact integer appeared %d times, want 2:\n%s", strings.Count(out, exact), out)
	}
	if strings.Contains(out, rounded) {
		t.Errorf("integer was rounded to 2^53:\n%s", out)
	}
}

// TestWriteNormalizedFileRefuseSymlinkAndDotDot checks that
// WriteNormalizedFile returns safeio.ErrRefused for a destination that
// contains ".." or is a symlink (to a file in the same directory, or
// to a file outside it), leaves the symlink targets unchanged, and
// leaves no leftover temp files. Why: the output path must stay inside
// a trusted directory (issue #16). TestWriteNormalizedFile already
// refuses a parent ".." path; this table also covers a mid-path ".."
// element, intra-dir and escape symlinks, leftover temps, and
// unchanged targets.
//
// t is the running test. It builds scratch trees with t.TempDir only.
func TestWriteNormalizedFileRefuseSymlinkAndDotDot(t *testing.T) {
	dir := t.TempDir()     // dir is the trusted destination parent. Format: a t.TempDir path.
	outside := t.TempDir() // outside is a second scratch directory used only as a symlink escape target.
	// inside is a regular file in dir ("ok") that an intra-dir symlink points at; it must stay unchanged.
	inside := filepath.Join(dir, "inside.json")
	if err := os.WriteFile(inside, []byte("ok"), 0o600); err != nil { // err: fixture setup failure
		t.Fatal(err)
	}
	// escapeTarget is a regular file outside dir ("secret"); it must stay unchanged if the escape symlink is refused.
	escapeTarget := filepath.Join(outside, "secret.json")
	if err := os.WriteFile(escapeTarget, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkInside := filepath.Join(dir, "link-inside.json") // linkInside names an intra-dir symlink to inside; WriteNormalizedFile must refuse it.
	if err := os.Symlink(inside, linkInside); err != nil {
		t.Fatal(err)
	}
	linkEscape := filepath.Join(dir, "link-escape.json") // linkEscape names a symlink in dir that points at escapeTarget.
	if err := os.Symlink(escapeTarget, linkEscape); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	report := Report{Meta: Meta{Cdx: "0.0.0-dev", Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"}} // report is a tiny raw document used only to give WriteNormalizedFile a body.

	paths := []struct { // paths are the ".." and symlink destinations issue #16 names.
		name string
		path string
		leaf string
	}{
		{name: "dotdot mid", path: dir + "/subdir/../report.json", leaf: "report.json"},
		{name: "dotdot prefix", path: dir + "/../report.json", leaf: "report.json"},
		{name: "symlink inside", path: linkInside, leaf: "link-inside.json"},
		{name: "symlink escape", path: linkEscape, leaf: "link-escape.json"},
	}

	for _, p := range paths { // p is one refused path; the index is unused
		t.Run(p.name, func(t *testing.T) {
			// t is this subtest, so one path's failure does not skip the rest.
			err := WriteNormalizedFile(p.path, report) // err must be safeio.ErrRefused
			if !errors.Is(err, safeio.ErrRefused) {
				t.Errorf("err=%v, want ErrRefused", err)
			}
			// leftover is temp names still in the destination parent; it must be empty after a refusal.
			if leftover := writeFileTemps(t, filepath.Dir(p.path), p.leaf); len(leftover) != 0 {
				t.Errorf("leftover temps: %v", leftover)
			}
		})
	}

	gotInside, err := os.ReadFile(inside) // gotInside must stay "ok"
	if err != nil {
		t.Fatal(err)
	}
	if string(gotInside) != "ok" {
		t.Errorf("inside target mutated: %q", gotInside)
	}
	gotEscape, err := os.ReadFile(escapeTarget) // gotEscape must stay "secret"
	if err != nil {
		t.Fatal(err)
	}
	if string(gotEscape) != "secret" {
		t.Errorf("escape target mutated: %q", gotEscape)
	}
}
