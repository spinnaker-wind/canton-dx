// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package selector

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in      string
		want    Sel
		wantErr string
	}{
		{"$issue.created[Iou:Iou]", Sel{Step: "issue", Kind: KindCreated, Template: "Iou:Iou", N: 1}, ""},
		{"$issue.created[Iou:Iou]#2", Sel{Step: "issue", Kind: KindCreated, Template: "Iou:Iou", N: 2}, ""},
		{"$issue.created[Iou:Iou]#1", Sel{Step: "issue", Kind: KindCreated, Template: "Iou:Iou", N: 1}, ""},
		{"$alice-double-spend.result", Sel{Step: "alice-double-spend", Kind: KindResult}, ""},
		{"$transfer.created[#pkg:Mod:T]", Sel{Step: "transfer", Kind: KindCreated, Template: "#pkg:Mod:T", N: 1}, ""},
		{"", Sel{}, "missing $ prefix"},
		{"issue.created[Iou:Iou]", Sel{}, "missing $ prefix"},
		{"$issue", Sel{}, "expected .created or .result"},
		{"$issue.created", Sel{}, "expected .created or .result"},
		{"$issue.created[Iou:Iou", Sel{}, "unclosed ["},
		{"$issue.created[]", Sel{}, "empty template"},
		{"$issue.created[0]", Sel{}, "positional index not allowed"},
		{"$issue.created[12]", Sel{}, "positional index not allowed"},
		{"$issue.created[Iou:Iou]#0", Sel{}, "invalid index"},
		{"$issue.created[Iou:Iou]#01", Sel{}, "invalid index"},
		{"$issue.created[Iou:Iou]#", Sel{}, "invalid index"},
		{"$issue.created[Iou:Iou]x", Sel{}, "invalid index"},
		{"$issue.result.extra", Sel{}, "expected .created or .result"},
		{"$.created[Iou:Iou]", Sel{}, "expected .created or .result"},
		{"$1issue.created[Iou:Iou]", Sel{}, "invalid step id"},
		{"$issue.created[Iou Iou]", Sel{}, "invalid template"},
	}
	for _, tc := range cases {
		got, err := Parse(tc.in)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("Parse(%q): %v", tc.in, err)
				continue
			}
			if got != tc.want {
				t.Errorf("Parse(%q)=%+v want %+v", tc.in, got, tc.want)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("Parse(%q): err=%v want %q", tc.in, err, tc.wantErr)
		}
	}
}

func TestResolve(t *testing.T) {
	s := NewStore()
	if err := s.Put("issue", Outcome{
		Created: []Created{
			{Template: "Iou:Iou", ID: "cid-1"},
			{Template: "Iou:Iou", ID: "cid-2"},
			{Template: "Offer:Offer", ID: "cid-offer"},
		},
		Result: "exercise-result",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("empty", Outcome{}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		in      string
		want    string
		wantErr string
	}{
		{"$issue.created[Iou:Iou]", "cid-1", ""},
		{"$issue.created[Iou:Iou]#1", "cid-1", ""},
		{"$issue.created[Iou:Iou]#2", "cid-2", ""},
		{"$issue.created[Offer:Offer]", "cid-offer", ""},
		{"$issue.result", "exercise-result", ""},
		{"$missing.created[Iou:Iou]", "", `unknown step "missing"`},
		{"$issue.created[Missing:T]", "", `unknown template "Missing:T"`},
		{"$issue.created[Iou:Iou]#3", "", "missing #3"},
		{"$empty.result", "", `step "empty" has no result`},
		{"$empty.created[Iou:Iou]", "", `unknown template "Iou:Iou"`},
	}
	for _, tc := range cases {
		sel, err := Parse(tc.in)
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.in, err)
			continue
		}
		got, err := s.Resolve(sel)
		if tc.wantErr == "" {
			if err != nil || got != tc.want {
				t.Errorf("Resolve(%q)=%q err=%v want %q", tc.in, got, err, tc.want)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("Resolve(%q): err=%v want %q", tc.in, err, tc.wantErr)
		}
	}
}

func TestStoreRejectsDuplicateAndInvalid(t *testing.T) {
	s := NewStore()
	if err := s.Put("issue", Outcome{Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("issue", Outcome{Result: "again"}); err == nil || !strings.Contains(err.Error(), "already recorded") {
		t.Fatalf("dup err=%v", err)
	}
	if err := s.Put("", Outcome{}); err == nil {
		t.Fatal("empty id should fail")
	}
	if err := s.Put("1bad", Outcome{}); err == nil {
		t.Fatal("invalid id should fail")
	}
	var nilStore *Store
	if _, err := nilStore.Resolve(Sel{Step: "issue", Kind: KindResult}); err == nil {
		t.Fatal("nil store should fail")
	}
}

func TestStorePutCopiesCreated(t *testing.T) {
	created := []Created{
		{Template: "Iou:Iou", ID: "cid-1"},
		{Template: "Iou:Iou", ID: "cid-2"},
	}
	s := NewStore()
	if err := s.Put("issue", Outcome{Created: created}); err != nil {
		t.Fatal(err)
	}
	created[1].ID = "MUTATED"
	sel, err := Parse("$issue.created[Iou:Iou]#2")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Resolve(sel)
	if err != nil || got != "cid-2" {
		t.Fatalf("Resolve after mutating caller slice: got=%q err=%v", got, err)
	}
}

func TestParseCapsInputLength(t *testing.T) {
	// 1 MiB must fail closed with a short error, and not be treated as positional.
	huge := strings.Repeat("0", 1<<20)
	err := mustParseErr(t, huge)
	if !strings.Contains(err, "input too long") {
		t.Fatalf("1 MiB err=%q", err)
	}
	if len(err) > 256 {
		t.Fatalf("1 MiB error too long: %d bytes", len(err))
	}
	// A 1 MiB selector-shaped input is also rejected before parsing.
	shaped := "$issue.created[" + strings.Repeat("A", 1<<20) + ":Iou]"
	err = mustParseErr(t, shaped)
	if !strings.Contains(err, "input too long") || len(err) > 256 {
		t.Fatalf("shaped 1 MiB err=%q len=%d", err, len(err))
	}
	over := "$issue.created[Iou:Iou]" + strings.Repeat("x", maxSelectorLen)
	if len(over) <= maxSelectorLen {
		t.Fatal("test setup: over not longer than cap")
	}
	err = mustParseErr(t, over)
	if !strings.Contains(err, "input too long") {
		t.Fatalf("over-cap err=%q", err)
	}
	// Exactly maxSelectorLen is admitted to the parser (then fails as junk).
	exact := "$issue.created[Iou:Iou]" + strings.Repeat("x", maxSelectorLen-len("$issue.created[Iou:Iou]"))
	if len(exact) != maxSelectorLen {
		t.Fatalf("exact len=%d", len(exact))
	}
	err = mustParseErr(t, exact)
	if strings.Contains(err, "input too long") {
		t.Fatalf("exact-cap should parse, got %q", err)
	}
}

func TestErrorEchoCapped(t *testing.T) {
	longTmpl := "0:" + strings.Repeat("B", 200)
	sel := "$issue.created[" + longTmpl + "]"
	if len(sel) > maxSelectorLen {
		t.Fatalf("setup too long for Parse: %d", len(sel))
	}
	err := mustParseErr(t, sel)
	if !strings.Contains(err, "invalid template") {
		t.Fatalf("err=%q", err)
	}
	if strings.Contains(err, strings.Repeat("B", maxEcho+1)) || len(err) > 200 {
		t.Fatalf("echo not capped: %q (len %d)", err, len(err))
	}
	if !strings.Contains(err, "…") {
		t.Fatalf("missing truncation marker: %q", err)
	}

	s := NewStore()
	longStep := "s" + strings.Repeat("t", 200)
	_, err2 := s.Resolve(Sel{Step: longStep, Kind: KindResult})
	if err2 == nil || !strings.Contains(err2.Error(), "unknown step") {
		t.Fatalf("resolve step err=%v", err2)
	}
	if strings.Contains(err2.Error(), strings.Repeat("t", maxEcho+1)) || len(err2.Error()) > 200 {
		t.Fatalf("resolve step echo not capped: %q", err2)
	}
	if !strings.Contains(err2.Error(), "…") {
		t.Fatalf("missing truncation marker: %q", err2)
	}

	if err := s.Put("issue", Outcome{Created: []Created{{Template: "Iou:Iou", ID: "cid-1"}}}); err != nil {
		t.Fatal(err)
	}
	longUnknown := "Missing:" + strings.Repeat("Z", 200)
	_, err3 := s.Resolve(Sel{Step: "issue", Kind: KindCreated, Template: longUnknown, N: 1})
	if err3 == nil || !strings.Contains(err3.Error(), "unknown template") {
		t.Fatalf("resolve tmpl err=%v", err3)
	}
	if strings.Contains(err3.Error(), strings.Repeat("Z", maxEcho+1)) || !strings.Contains(err3.Error(), "…") {
		t.Fatalf("resolve tmpl echo not capped: %q", err3)
	}
}

func TestValidTemplateShape(t *testing.T) {
	ok := []string{
		"$issue.created[Iou:Iou]",
		"$issue.created[DA.Finance.Asset:Iou]",
		"$issue.created[#pkg:Mod:T]",
		"$issue.created[#daml-prim:DA.Internal.Prelude:Text]",
		"$issue.created[deadbeef:Iou:Iou]",
		"$issue.created[iou_transfer:Iou:Iou]",
		"$issue.created[" + strings.Repeat("ab", 32) + ":Iou:Iou]",
	}
	for _, in := range ok {
		if _, err := Parse(in); err != nil {
			t.Errorf("Parse(%q) should accept: %v", in, err)
		}
	}
	bad := []struct {
		in, want string
	}{
		{"$issue.created[-1]", "invalid template"},
		{"$issue.created[1.0]", "invalid template"},
		{"$issue.created[0x1]", "invalid template"},
		{"$issue.created[:]", "invalid template"},
		{"$issue.created[::]", "invalid template"},
		{"$issue.created[#]", "invalid template"},
		{"$issue.created[---]", "invalid template"},
		{"$issue.created[Alice::1220abcd]", "invalid template"},
		{"$issue.created[0]", "positional index not allowed"},
		{"$issue.created[12]", "positional index not allowed"},
		{"$issue.created[1:]", "invalid template"},
		{"$issue.created[A#1]", "invalid template"},
	}
	for _, tc := range bad {
		err := mustParseErr(t, tc.in)
		if !strings.Contains(err, tc.want) {
			t.Errorf("Parse(%q) err=%q want %q", tc.in, err, tc.want)
		}
		if strings.Contains(err, "positional") && tc.in == "$issue.created[-1]" {
			t.Errorf("-1 must not be classified as positional")
		}
	}
}

func mustParseErr(t *testing.T, in string) string {
	t.Helper()
	_, err := Parse(in)
	if err == nil {
		t.Fatalf("Parse(%q) succeeded, want error", in[:min(len(in), 80)])
	}
	return err.Error()
}

func TestNormalizeAndResolvePackageName(t *testing.T) {
	if got, want := Normalize("my-pkg:Main:Iou"), "#my-pkg:Main:Iou"; got != want {
		t.Fatalf("Normalize bare name: %q", got)
	}
	if got := Normalize("#my-pkg:Main:Iou"); got != "#my-pkg:Main:Iou" {
		t.Fatalf("Normalize hashed: %q", got)
	}
	// Only a 64-char lowercase hex string is a package id.
	hex64 := strings.Repeat("ab", 32) + ":Main:Iou"
	if len(strings.Repeat("ab", 32)) != 64 {
		t.Fatal("test setup: hex not 64")
	}
	if got := Normalize(hex64); got != hex64 {
		t.Fatalf("Normalize 64-hex: %q", got)
	}
	// "deadbeef" and "cafe" are names, so they gain '#'.
	if got, want := Normalize("deadbeef:Main:Iou"), "#deadbeef:Main:Iou"; got != want {
		t.Fatalf("Normalize short hex name: %q", got)
	}
	if got, want := Normalize("cafe:Main:Iou"), "#cafe:Main:Iou"; got != want {
		t.Fatalf("Normalize cafe name: %q", got)
	}
	if got := Normalize("Iou:Iou"); got != "Iou:Iou" {
		t.Fatalf("Normalize short: %q", got)
	}

	s := NewStore()
	if err := s.Put("issue", Outcome{Created: []Created{
		{Template: "#my-pkg:Main:Iou", ID: "cid-hash"},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"$issue.created[my-pkg:Main:Iou]", "$issue.created[#my-pkg:Main:Iou]", "$issue.created[Main:Iou]"} {
		sel, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		got, err := s.Resolve(sel)
		if err != nil || got != "cid-hash" {
			t.Fatalf("Resolve(%q)=%q err=%v", in, got, err)
		}
	}
}

func TestStorePutCopiesAliasesAndResultJSON(t *testing.T) {
	aliases := []string{"#my-pkg:Main:Iou", "Main:Iou"}
	raw := json.RawMessage(`{"n":1}`)
	created := []Created{{Template: strings.Repeat("ab", 32) + ":Main:Iou", ID: "cid-1", Aliases: aliases}}
	s := NewStore()
	if err := s.Put("issue", Outcome{Created: created, ResultJSON: raw}); err != nil {
		t.Fatal(err)
	}
	aliases[0] = "MUTATED"
	created[0].ID = "MUTATED"
	raw[0] = 'X'
	sel, err := Parse("$issue.created[#my-pkg:Main:Iou]")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Resolve(sel)
	if err != nil || got != "cid-1" {
		t.Fatalf("Resolve after mutating aliases: got=%q err=%v", got, err)
	}
	v, err := s.ResolveValue(Sel{Step: "issue", Kind: KindResult})
	if err != nil {
		t.Fatal(err)
	}
	msg, ok := v.(json.RawMessage)
	if !ok || string(msg) != `{"n":1}` {
		t.Fatalf("ResultJSON after mutate: %T %s", v, msg)
	}
}

func TestValidStepLength(t *testing.T) {
	if !ValidStep("issue") || !ValidStep("alice-double-spend") {
		t.Fatal("expected valid short ids")
	}
	if ValidStep("") || ValidStep("step 1") || ValidStep("1issue") || ValidStep("a.b") {
		t.Fatal("expected invalid ids to be rejected")
	}
	ok := "A" + strings.Repeat("b", MaxStepID-1)
	if !ValidStep(ok) {
		t.Fatal("exact MaxStepID should be accepted")
	}
	if ValidStep(ok + "x") {
		t.Fatal("MaxStepID+1 should be rejected")
	}
	if err := NewStore().Put(ok+"x", Outcome{}); err == nil {
		t.Fatal("Put should reject an over-long step id")
	}
}

func TestResolveHexAliases(t *testing.T) {
	hexID := strings.Repeat("ab", 32)
	s := NewStore()
	if err := s.Put("issue", Outcome{Created: []Created{{
		Template: hexID + ":Main:Iou",
		ID:       "cid-hex",
		Aliases:  AliasesFor(hexID+":Main:Iou", "my-pkg"),
	}}}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{
		"$issue.created[" + hexID + ":Main:Iou]",
		"$issue.created[#my-pkg:Main:Iou]",
		"$issue.created[my-pkg:Main:Iou]",
		"$issue.created[Main:Iou]",
	} {
		sel, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		got, err := s.Resolve(sel)
		if err != nil || got != "cid-hex" {
			t.Fatalf("Resolve(%q)=%q err=%v", in, got, err)
		}
	}
	if _, err := s.Resolve(Sel{Step: "issue", Kind: KindCreated, Template: "other-pkg:Main:Iou", N: 1}); err == nil {
		t.Fatal("other package name should not match")
	}
}

func TestResolveResultUnquoteAndNonString(t *testing.T) {
	s := NewStore()
	if err := s.Put("xfer", Outcome{Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("obj", Outcome{ResultJSON: json.RawMessage(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Resolve(Sel{Step: "xfer", Kind: KindResult})
	if err != nil || got != "ok" {
		t.Fatalf("string result: got=%q err=%v", got, err)
	}
	if _, err := s.Resolve(Sel{Step: "obj", Kind: KindResult}); err == nil || !strings.Contains(err.Error(), "not a string") {
		t.Fatalf("Resolve non-string: err=%v", err)
	}
	v, err := s.ResolveValue(Sel{Step: "obj", Kind: KindResult})
	if err != nil {
		t.Fatal(err)
	}
	msg, ok := v.(json.RawMessage)
	if !ok || string(msg) != `{"n":1}` {
		t.Fatalf("ResolveValue: %T %s", v, msg)
	}
	// A caller mutating the returned RawMessage must not change the store.
	msg[0] = 'X'
	v2, err := s.ResolveValue(Sel{Step: "obj", Kind: KindResult})
	if err != nil {
		t.Fatal(err)
	}
	if string(v2.(json.RawMessage)) != `{"n":1}` {
		t.Fatalf("stored ResultJSON was aliased: %s", v2)
	}
}

// TestStorePutValidatesResultJSON checks that a non-nil ResultJSON must
// be json.Valid complete JSON. Invalid bytes are rejected and not
// recorded; a later Put of a valid outcome for the same id succeeds.
// A nil ResultJSON remains "no non-string result". The error names
// the step and does not echo the invalid payload.
func TestStorePutValidatesResultJSON(t *testing.T) {
	invalid := []struct {
		name string
		raw  json.RawMessage
	}{
		{"truncated", json.RawMessage(`{"n":`)},
		{"trailing junk", json.RawMessage(`{"n":1}x`)},
		{"empty non-nil", json.RawMessage{}},
		{"whitespace", json.RawMessage("   ")},
		{"bare word", json.RawMessage("not-json")},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore()
			err := s.Put("issue", Outcome{ResultJSON: tc.raw})
			if err == nil || !strings.Contains(err.Error(), "ResultJSON is not valid JSON") {
				t.Fatalf("Put(%s): err=%v", tc.name, err)
			}
			if strings.Contains(err.Error(), string(tc.raw)) && len(tc.raw) > 0 && string(tc.raw) != "   " {
				t.Fatalf("error echoed payload %q: %v", tc.raw, err)
			}
			if !strings.Contains(err.Error(), "issue") {
				t.Fatalf("error should name the step: %v", err)
			}
			// The invalid outcome must not have been recorded.
			if _, rerr := s.ResolveValue(Sel{Step: "issue", Kind: KindResult}); rerr == nil {
				t.Fatal("expected unknown step after rejected Put")
			}
			if err := s.Put("issue", Outcome{Result: "ok"}); err != nil {
				t.Fatalf("Put after rejected invalid ResultJSON: %v", err)
			}
		})
	}

	valid := []struct {
		name string
		raw  json.RawMessage
	}{
		{"object", json.RawMessage(`{"n":1}`)},
		{"array", json.RawMessage(`[1,2]`)},
		{"number", json.RawMessage(`0`)},
		{"bool", json.RawMessage(`true`)},
		{"null", json.RawMessage(`null`)},
	}
	for _, tc := range valid {
		t.Run("valid "+tc.name, func(t *testing.T) {
			s := NewStore()
			if err := s.Put("obj", Outcome{ResultJSON: tc.raw}); err != nil {
				t.Fatalf("Put valid %s: %v", tc.name, err)
			}
			v, err := s.ResolveValue(Sel{Step: "obj", Kind: KindResult})
			if err != nil {
				t.Fatal(err)
			}
			msg, ok := v.(json.RawMessage)
			if !ok || string(msg) != string(tc.raw) {
				t.Fatalf("ResolveValue %s: %T %s", tc.name, v, msg)
			}
		})
	}

	// nil ResultJSON is still accepted (created-only / string result).
	s := NewStore()
	if err := s.Put("xfer", Outcome{Result: "ok"}); err != nil {
		t.Fatalf("nil ResultJSON: %v", err)
	}
}

func TestAliasesFor(t *testing.T) {
	hexID := strings.Repeat("cd", 32)
	got := AliasesFor(hexID+":Main:Iou", "my-pkg")
	want := map[string]bool{"#my-pkg:Main:Iou": true, "Main:Iou": true}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] {
		t.Fatalf("AliasesFor=%v", got)
	}
	// No package name: only the short form.
	got = AliasesFor(hexID+":Main:Iou", "")
	if len(got) != 1 || got[0] != "Main:Iou" {
		t.Fatalf("no packageName: %v", got)
	}
	// Already hashed: short form only (name form equals Template after Normalize).
	got = AliasesFor("#my-pkg:Main:Iou", "my-pkg")
	if len(got) != 1 || got[0] != "Main:Iou" {
		t.Fatalf("hashed: %v", got)
	}
}

// TestResolveShortSelectorAcrossPackages checks that $step.created[Module:Entity]
// must not silently pick one of two packages that share that short form.
func TestResolveShortSelectorAcrossPackages(t *testing.T) {
	s := NewStore()
	if err := s.Put("issue", Outcome{Created: []Created{
		{ID: "cid-a", Template: "#pkg-a:Main:Iou", Aliases: AliasesFor("#pkg-a:Main:Iou", "pkg-a")},
		{ID: "cid-b", Template: "#pkg-b:Main:Iou", Aliases: AliasesFor("#pkg-b:Main:Iou", "pkg-b")},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{
		"$issue.created[Main:Iou]",
		"$issue.created[Main:Iou]#1",
		"$issue.created[Main:Iou]#2",
		"$issue.created[Main:Iou]#99",
	} {
		sel, err := Parse(in)
		if err != nil {
			t.Fatalf("parse %s: %v", in, err)
		}
		_, err = s.Resolve(sel)
		if err == nil || !strings.Contains(err.Error(), "more than one package") {
			t.Fatalf("%s: want cross-package error, got %v", in, err)
		}
	}
	for in, want := range map[string]string{
		"$issue.created[#pkg-a:Main:Iou]": "cid-a",
		"$issue.created[pkg-a:Main:Iou]":  "cid-a",
		"$issue.created[#pkg-b:Main:Iou]": "cid-b",
		"$issue.created[pkg-b:Main:Iou]":  "cid-b",
	} {
		sel, err := Parse(in)
		if err != nil {
			t.Fatalf("parse %s: %v", in, err)
		}
		got, err := s.Resolve(sel)
		if err != nil || got != want {
			t.Fatalf("%s: got %q, %v; want %q", in, got, err, want)
		}
	}

	// Two contracts of the same package stay addressable by short form.
	same := NewStore()
	if err := same.Put("issue", Outcome{Created: []Created{
		{ID: "cid-1", Template: "#pkg-a:Main:Iou", Aliases: AliasesFor("#pkg-a:Main:Iou", "pkg-a")},
		{ID: "cid-2", Template: "#pkg-a:Main:Iou", Aliases: AliasesFor("#pkg-a:Main:Iou", "pkg-a")},
	}}); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"$issue.created[Main:Iou]":          "cid-1",
		"$issue.created[Main:Iou]#1":        "cid-1",
		"$issue.created[Main:Iou]#2":        "cid-2",
		"$issue.created[#pkg-a:Main:Iou]#2": "cid-2",
	} {
		sel, err := Parse(in)
		if err != nil {
			t.Fatalf("parse %s: %v", in, err)
		}
		got, err := same.Resolve(sel)
		if err != nil || got != want {
			t.Fatalf("same-package %s: got %q, %v; want %q", in, got, err, want)
		}
	}

	// 64-hex template ids plus packageName aliases: the short form is
	// still ambiguous across packages; each qualified form stays unique.
	hexA := strings.Repeat("ab", 32)
	hexB := strings.Repeat("cd", 32)
	hexStore := NewStore()
	if err := hexStore.Put("issue", Outcome{Created: []Created{
		{ID: "cid-hex-a", Template: hexA + ":Main:Iou", Aliases: AliasesFor(hexA+":Main:Iou", "pkg-a")},
		{ID: "cid-hex-b", Template: hexB + ":Main:Iou", Aliases: AliasesFor(hexB+":Main:Iou", "pkg-b")},
	}}); err != nil {
		t.Fatal(err)
	}
	sel, err := Parse("$issue.created[Main:Iou]")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hexStore.Resolve(sel); err == nil || !strings.Contains(err.Error(), "more than one package") {
		t.Fatalf("hex short form: want cross-package error, got %v", err)
	}
	for in, want := range map[string]string{
		"$issue.created[#pkg-a:Main:Iou]":       "cid-hex-a",
		"$issue.created[" + hexA + ":Main:Iou]": "cid-hex-a",
		"$issue.created[#pkg-b:Main:Iou]":       "cid-hex-b",
		"$issue.created[" + hexB + ":Main:Iou]": "cid-hex-b",
	} {
		sel, err := Parse(in)
		if err != nil {
			t.Fatalf("parse %s: %v", in, err)
		}
		got, err := hexStore.Resolve(sel)
		if err != nil || got != want {
			t.Fatalf("hex %s: got %q, %v; want %q", in, got, err, want)
		}
	}

	// A 64-hex event and a name-form event of the SAME package (via
	// packageName alias) are one package; the short form is allowed.
	mixed := NewStore()
	if err := mixed.Put("issue", Outcome{Created: []Created{
		{ID: "cid-hex", Template: hexA + ":Main:Iou", Aliases: AliasesFor(hexA+":Main:Iou", "pkg-a")},
		{ID: "cid-name", Template: "#pkg-a:Main:Iou", Aliases: AliasesFor("#pkg-a:Main:Iou", "pkg-a")},
	}}); err != nil {
		t.Fatal(err)
	}
	sel, err = Parse("$issue.created[Main:Iou]#2")
	if err != nil {
		t.Fatal(err)
	}
	got, err := mixed.Resolve(sel)
	if err != nil || got != "cid-name" {
		t.Fatalf("same package hex+name: got %q, %v", got, err)
	}
}

// TestPackageOfHashPrefixedHexIsName checks that a '#'-prefixed qualifier
// whose name is 64 hex characters is a package *name*, not a package
// id. It must not share a packageKey with a template whose package id
// is that same hex, and a short selector that matches both is an error.
func TestPackageOfHashPrefixedHexIsName(t *testing.T) {
	// letter-leading (also a valid isPkgName) and digit-leading hex.
	hexLetter := strings.Repeat("cd", 32)
	hexDigit := "0" + strings.Repeat("ab", 31) + "a" // 64 hex, starts with a digit
	if len(hexLetter) != 64 || len(hexDigit) != 64 {
		t.Fatalf("test fixtures must be 64 hex chars")
	}

	for _, hex := range []string{hexLetter, hexDigit} {
		if got, want := packageOf("#"+hex+":Main:Iou"), "#"+hex; got != want {
			t.Fatalf("packageOf(#%[1]s:Main:Iou) = %q, want %q", hex, got, want)
		}
		if got, want := packageOf(hex+":Main:Iou"), hex; got != want {
			t.Fatalf("packageOf(%[1]s:Main:Iou) = %q, want %q", hex, got, want)
		}
	}

	put := func(t *testing.T, hex string) *Store {
		t.Helper()
		s := NewStore()
		if err := s.Put("issue", Outcome{Created: []Created{
			{ID: "cid-name", Template: "#" + hex + ":Main:Iou", Aliases: AliasesFor("#"+hex+":Main:Iou", "")},
			{ID: "cid-id", Template: hex + ":Main:Iou", Aliases: AliasesFor(hex+":Main:Iou", "")},
		}}); err != nil {
			t.Fatal(err)
		}
		return s
	}

	for _, hex := range []string{hexLetter, hexDigit} {
		s := put(t, hex)
		for _, in := range []string{
			"$issue.created[Main:Iou]",
			"$issue.created[Main:Iou]#1",
			"$issue.created[Main:Iou]#2",
		} {
			sel, err := Parse(in)
			if err != nil {
				t.Fatalf("parse %s: %v", in, err)
			}
			if _, err := s.Resolve(sel); err == nil || !strings.Contains(err.Error(), "more than one package") {
				t.Fatalf("%s (hex %s): want cross-package error, got %v", in, hex[:8], err)
			}
		}

		// The unhashed hex form is the package id and selects cid-id.
		sel, err := Parse("$issue.created[" + hex + ":Main:Iou]")
		if err != nil {
			t.Fatalf("parse hex id: %v", err)
		}
		got, err := s.Resolve(sel)
		if err != nil || got != "cid-id" {
			t.Fatalf("hex-id selector (%s): got %q, %v; want cid-id", hex[:8], got, err)
		}
	}

	// A letter-leading 64-hex name is also a valid selector spelling
	// (#name:Module:Entity). The digit-leading spelling is not a
	// package name under isPkgName, so Parse rejects it; the store
	// still distinguishes the two packages via the short-form check
	// above.
	s := put(t, hexLetter)
	sel, err := Parse("$issue.created[#" + hexLetter + ":Main:Iou]")
	if err != nil {
		t.Fatalf("parse #hex name: %v", err)
	}
	got, err := s.Resolve(sel)
	if err != nil || got != "cid-name" {
		t.Fatalf("#hex-name selector: got %q, %v; want cid-name", got, err)
	}
	if _, err := Parse("$issue.created[#" + hexDigit + ":Main:Iou]"); err == nil {
		t.Fatal("Parse of digit-leading #hex name should fail validTemplate")
	}
}

// TestSharedPackageNameFirstWinsIBG checks that two different hex package
// ids that share a packageName are one package. A short selector
// first-wins in store order; a hex-qualified selector still names one
// version. The same rule also extends to a letter-leading 64-hex name.
func TestSharedPackageNameFirstWinsIBG(t *testing.T) {
	hexA := strings.Repeat("aa", 32)
	hexB := strings.Repeat("bb", 32)
	hexD := strings.Repeat("dd", 32)
	// letter-leading, so AliasesFor / isPkgName accept it as a name.
	hexName := strings.Repeat("ce", 32)

	cases := []struct {
		name, pkgName             string
		first, second, cid1, cid2 string
	}{
		{"ordinary name", "pa", hexA, hexB, "cid-a", "cid-b"},
		{"letter-leading 64-hex name (I-BJ)", hexName, hexA, hexD, "cid-a", "cid-d"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore()
			if err := s.Put("issue", Outcome{Created: []Created{
				{ID: tc.cid1, Template: tc.first + ":Main:Iou", Aliases: AliasesFor(tc.first+":Main:Iou", tc.pkgName)},
				{ID: tc.cid2, Template: tc.second + ":Main:Iou", Aliases: AliasesFor(tc.second+":Main:Iou", tc.pkgName)},
			}}); err != nil {
				t.Fatal(err)
			}
			for in, want := range map[string]string{
				"$issue.created[Main:Iou]":                     tc.cid1,
				"$issue.created[Main:Iou]#1":                   tc.cid1,
				"$issue.created[Main:Iou]#2":                   tc.cid2,
				"$issue.created[#" + tc.pkgName + ":Main:Iou]": tc.cid1,
				"$issue.created[" + tc.first + ":Main:Iou]":    tc.cid1,
				"$issue.created[" + tc.second + ":Main:Iou]":   tc.cid2,
			} {
				sel, err := Parse(in)
				if err != nil {
					t.Fatalf("parse %s: %v", in, err)
				}
				got, err := s.Resolve(sel)
				if err != nil || got != want {
					t.Fatalf("%s: got %q, %v; want %q", in, got, err, want)
				}
			}
		})
	}
}

// TestMissingPackageNameFailsClosedIBH checks that two events from the
// same hex id, with a valid packageName on only one of them, get two
// packageKeys ("#name" vs the hex). A short selector is a fail-closed
// cross-package error. The same layout applies when the name is a
// letter-leading 64-hex string. A hex-qualified selector still hits
// both events (same template id) and first-wins.
func TestMissingPackageNameFailsClosedIBH(t *testing.T) {
	hexA := strings.Repeat("aa", 32)
	hexName := strings.Repeat("ce", 32)
	cases := []struct {
		name, pkgName string
	}{
		{"ordinary name", "pa"},
		{"letter-leading 64-hex name (I-BJ)", hexName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore()
			if err := s.Put("issue", Outcome{Created: []Created{
				{ID: "cid-named", Template: hexA + ":Main:Iou", Aliases: AliasesFor(hexA+":Main:Iou", tc.pkgName)},
				{ID: "cid-bare", Template: hexA + ":Main:Iou"},
			}}); err != nil {
				t.Fatal(err)
			}
			for _, in := range []string{
				"$issue.created[Main:Iou]",
				"$issue.created[Main:Iou]#1",
				"$issue.created[Main:Iou]#2",
			} {
				sel, err := Parse(in)
				if err != nil {
					t.Fatalf("parse %s: %v", in, err)
				}
				if _, err := s.Resolve(sel); err == nil || !strings.Contains(err.Error(), "more than one package") {
					t.Fatalf("%s: want cross-package error, got %v", in, err)
				}
			}
			// The hex-qualified selector names the package id, which
			// both events share, so it is not a short-form check
			// and first-wins in store order.
			sel, err := Parse("$issue.created[" + hexA + ":Main:Iou]")
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.Resolve(sel)
			if err != nil || got != "cid-named" {
				t.Fatalf("hex-qualified: got %q, %v; want cid-named", got, err)
			}
			sel, err = Parse("$issue.created[" + hexA + ":Main:Iou]#2")
			if err != nil {
				t.Fatal(err)
			}
			got, err = s.Resolve(sel)
			if err != nil || got != "cid-bare" {
				t.Fatalf("hex-qualified #2: got %q, %v; want cid-bare", got, err)
			}
		})
	}
}
