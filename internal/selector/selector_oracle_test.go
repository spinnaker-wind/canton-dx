// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Fixed-table test-oracle tests (hand-written expected answers,
// independent of package helpers): each row is an input and the expected
// output or error, so a wrong rule in the package is caught here.
// Rows avoid empty contract ids (not yet rejected by Put or Resolve);
// short Module:Entity rows follow the short-hex-name rule and the
// cross-package ambiguity rule. Error checks match a substring of the message.

package selector

import (
	"strings"
	"testing"
)

// oracleHex is a canonical 64-character lowercase hex package id.
// It starts with '0', which disqualifies it as a package name.
const oracleHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// oracleHexName is 64 hex characters that also form a package name
// (it starts with 'a', so isPkgName accepts it when '#'-prefixed).
const oracleHexName = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

// TestOracleParse checks Parse against hand-written rows: valid forms, "#N"
// spelling, positional and signed templates, the input cap, bad template
// shapes, and one row for each other Parse error message (it covers error
// messages, not every sub-rule of the scenario selector format: typed
// selectors only, never positional indexes).
// It matters because the fuzz and property tests reuse package helpers
// and cannot notice a rule that is wrong in the same way everywhere.
func TestOracleParse(t *testing.T) {
	cases := []struct {
		name, in string
		want     Sel
		wantErr  string
	}{
		{"short template, default #1", "$issue.created[Iou:Iou]", Sel{"issue", KindCreated, "Iou:Iou", 1}, ""},
		{"explicit #2", "$issue.created[Iou:Iou]#2", Sel{"issue", KindCreated, "Iou:Iou", 2}, ""},
		{"dotted module, #12", "$t-1_x.created[DA.Finance.Asset:Bond]#12", Sel{"t-1_x", KindCreated, "DA.Finance.Asset:Bond", 12}, ""},
		{"hashed package name", "$xfer.created[#my-pkg:Main:Iou]", Sel{"xfer", KindCreated, "#my-pkg:Main:Iou", 1}, ""},
		{"bare name kept as written", "$a.created[my-pkg:Main:Iou]#1", Sel{"a", KindCreated, "my-pkg:Main:Iou", 1}, ""},
		{"64-char hex package id", "$a.created[" + oracleHex + ":Main:Iou]", Sel{"a", KindCreated, oracleHex + ":Main:Iou", 1}, ""},
		{"result selector", "$done.result", Sel{"done", KindResult, "", 0}, ""},
		{"index zero", "$a.created[Iou:Iou]#0", Sel{}, "invalid index"},
		{"index with leading zeros", "$a.created[Iou:Iou]#007", Sel{}, "invalid index"},
		{"bare hash", "$a.created[Iou:Iou]#", Sel{}, "invalid index"},
		{"plus sign", "$a.created[Iou:Iou]#+2", Sel{}, "invalid index"},
		{"minus sign", "$a.created[Iou:Iou]#-1", Sel{}, "invalid index"},
		{"trailing text", "$a.created[Iou:Iou]#2x", Sel{}, "invalid index"},
		{"text instead of index", "$a.created[Iou:Iou]x", Sel{}, "invalid index"},
		{"positional 0", "$a.created[0]", Sel{}, "positional index not allowed"},
		{"positional 42 with #2", "$a.created[42]#2", Sel{}, "positional index not allowed"},
		{"signed is not positional", "$a.created[-1]", Sel{}, "invalid template"},
		{"over 512 bytes", "$a.created[Iou:Iou]#" + strings.Repeat("1", 500), Sel{}, "input too long"},
		{"empty", "", Sel{}, "missing $ prefix"},
		{"no kind", "$a", Sel{}, "expected .created or .result"},
		{"wrong case kind", "$a.Result", Sel{}, "expected .created or .result"},
		{"step starts with digit", "$1a.result", Sel{}, "invalid step id"},
		{"unclosed bracket", "$a.created[Iou:Iou", Sel{}, "unclosed ["},
		{"empty template", "$a.created[]", Sel{}, "empty template"},
		{"template without entity", "$a.created[Iou]", Sel{}, "invalid template"},
		{"hashed two-part template", "$a.created[#Mod:Ent]", Sel{}, "invalid template"},
		{"hashed name starts with digit", "$a.created[#1abc:M:E]", Sel{}, "invalid template"},
		{"empty module segment", "$a.created[A..B:C]", Sel{}, "invalid template"},
		{"trailing dot in module", "$a.created[Mod.:E]", Sel{}, "invalid template"},
		{"entity starts with digit", "$a.created[Iou:1x]", Sel{}, "invalid template"},
		{"hex-only name is a package name", "$a.created[cafe:Main:Iou]", Sel{"a", KindCreated, "cafe:Main:Iou", 1}, ""},
		{"short hex starting with digit", "$a.created[1abc:M:E]", Sel{}, "invalid template"},
		{"step of MaxStepID+1 bytes", "$" + strings.Repeat("s", 129) + ".result", Sel{}, "invalid step id"},
	}
	for _, tc := range cases {
		got, err := Parse(tc.in)
		if tc.wantErr == "" && (err != nil || got != tc.want) {
			t.Errorf("%s: Parse(%q)=%+v err=%v, want %+v", tc.name, fuzzShort(tc.in), got, err, tc.want)
		}
		if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("%s: Parse(%q) err=%v, want %q", tc.name, fuzzShort(tc.in), err, tc.wantErr)
		}
	}
}

// TestOracleNormalize checks Normalize against hand-written rows: bare
// package names gain '#', and hashed names, hex ids and invalid input
// stay as they are (Normalize's doc comment). It matters because Resolve
// compares normalized templates, so a wrong rewrite breaks every match.
// Hex-only names shorter than 64 characters stay package names.
func TestOracleNormalize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"my-pkg:Main:Iou", "#my-pkg:Main:Iou"},
		{"#my-pkg:Main:Iou", "#my-pkg:Main:Iou"},
		{"daml-prim:DA.Internal.Prelude:Text", "#daml-prim:DA.Internal.Prelude:Text"},
		{"Pkg_2:Mod:T", "#Pkg_2:Mod:T"},
		{oracleHex + ":Main:Iou", oracleHex + ":Main:Iou"},
		{"a-:Main:Iou", "a-:Main:Iou"},
		{"my--pkg:Main:Iou", "my--pkg:Main:Iou"},
		{"1pkg:Main:Iou", "1pkg:Main:Iou"},
		{"my-pkg:Main:Iou:X", "my-pkg:Main:Iou:X"},
		{"cafe:Main:Iou", "#cafe:Main:Iou"},
		{"deadbeef:Main:Iou", "#deadbeef:Main:Iou"},
		{"1abc:M:E", "1abc:M:E"},
		{"Main:Iou", "Main:Iou"},
		{oracleHexName + ":Main:Iou", oracleHexName + ":Main:Iou"},
		{"#" + oracleHexName + ":Main:Iou", "#" + oracleHexName + ":Main:Iou"},
		{"#Mod:Ent", "#Mod:Ent"}, {"#1abc:M:E", "#1abc:M:E"}, // already hashed, even though invalid
		{"", ""},
	}
	for _, tc := range cases {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q)=%q, want %q", tc.in, got, tc.want)
		}
	}
}

// oracleStore returns a store with six steps: "issue" created, in order,
// Iou cid-1, Offer cid-o, Iou cid-2 and #my-pkg cid-p, with result "res";
// "empty" left nothing; "mixed" created Main:Iou in two packages (hex id
// cid-h, then #my-pkg cid-m); "alias" created a hex-id Vault:Loan cid-v
// with the alias #vault-pkg; "json" has the non-string result {"a":1};
// "hexname" created Main:Iou as a 64-hex id (cid-id) and as a '#'-prefixed
// 64-hex name (cid-nm), which are two packages because a leading '#' is
// a name even when the name is 64 hex characters.
//
//   - t: the test handle, used to fail if a Put is rejected.
//   - The result: a populated *Store with those six steps.
func oracleStore(t *testing.T) *Store {
	t.Helper()
	s := NewStore()
	if err := s.Put("issue", Outcome{Created: []Created{
		{Template: "Iou:Iou", ID: "cid-1"}, {Template: "Offer:Offer", ID: "cid-o"},
		{Template: "Iou:Iou", ID: "cid-2"}, {Template: "#my-pkg:Main:Iou", ID: "cid-p"},
	}, Result: "res"}); err != nil {
		t.Fatal(err)
	}
	for _, st := range []struct { // st: one more fixed step, in a fixed order
		id string
		o  Outcome
	}{
		{"empty", Outcome{}},
		{"mixed", Outcome{Created: []Created{{Template: oracleHex + ":Main:Iou", ID: "cid-h"}, {Template: "#my-pkg:Main:Iou", ID: "cid-m"}}}},
		{"hexname", Outcome{Created: []Created{
			{Template: oracleHexName + ":Main:Iou", ID: "cid-id"},
			{Template: "#" + oracleHexName + ":Main:Iou", ID: "cid-nm"},
		}}},
		{"alias", Outcome{Created: []Created{{Template: oracleHex + ":Vault:Loan", ID: "cid-v", Aliases: []string{"#vault-pkg:Vault:Loan"}}}}},
		{"json", Outcome{ResultJSON: []byte(`{"a":1}`)}},
	} {
		if err := s.Put(st.id, st.o); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// TestOracleResolve checks Resolve against hand-written rows: #1 and #2
// in creation order, "missing #N", the bare and '#' spellings of one
// package name, unknown templates and steps, and results (the scenario
// selector rules that Resolve implements). It also covers short Module:Entity
// selectors that match a qualified contract or an alias, the
// cross-package error even with #99, a non-string result,
// and a 64-hex id vs the same digits as a '#'-prefixed name.
// It matters because it pins the answer a scenario step receives,
// independent of any helper in the package.
func TestOracleResolve(t *testing.T) {
	s := oracleStore(t)
	cases := []struct{ in, want, wantErr string }{
		{"$issue.created[Iou:Iou]", "cid-1", ""},
		{"$issue.created[Iou:Iou]#2", "cid-2", ""},
		{"$issue.created[Iou:Iou]#3", "", "missing #3"},
		{"$issue.created[Offer:Offer]", "cid-o", ""},
		{"$issue.created[my-pkg:Main:Iou]", "cid-p", ""},
		{"$issue.created[#my-pkg:Main:Iou]#2", "", "missing #2"},
		{"$issue.created[Bond:Bond]", "", "unknown template"},
		{"$issue.result", "res", ""},
		{"$empty.result", "", "has no result"},
		{"$nope.result", "", "unknown step"},
		{"$nope.created[Iou:Iou]", "", "unknown step"},
		{"$issue.created[Main:Iou]", "cid-p", ""},
		{"$mixed.created[Main:Iou]", "", "more than one package"},
		{"$mixed.created[Main:Iou]#99", "", "more than one package"},
		{"$mixed.created[#my-pkg:Main:Iou]", "cid-m", ""},
		{"$mixed.created[" + oracleHex + ":Main:Iou]", "cid-h", ""},
		{"$alias.created[vault-pkg:Vault:Loan]", "cid-v", ""},
		{"$alias.created[Vault:Loan]", "cid-v", ""},
		{"$json.result", "", "result is not a string"},
		{"$hexname.created[Main:Iou]", "", "more than one package"},
		{"$hexname.created[" + oracleHexName + ":Main:Iou]", "cid-id", ""},
		{"$hexname.created[#" + oracleHexName + ":Main:Iou]", "cid-nm", ""},
	}
	for _, tc := range cases {
		sel, err := Parse(tc.in) // sel: the parsed selector; err: must be nil, every row is valid text
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.in, err)
		}
		got, err := s.Resolve(sel)
		if tc.wantErr == "" && (err != nil || got != tc.want) {
			t.Errorf("Resolve(%q)=%q err=%v, want %q", tc.in, got, err, tc.want)
		}
		if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("Resolve(%q) err=%v, want %q", tc.in, err, tc.wantErr)
		}
	}
}

// TestResolveRejectsBadSelectors checks that Resolve fails closed on a
// selector Parse would never produce: an unknown Kind, N below 1, or an
// empty template (Resolve). It matters because callers may build a Sel
// by hand, and a bad one must not return a contract id.
func TestResolveRejectsBadSelectors(t *testing.T) {
	s := oracleStore(t)
	cases := []struct {
		sel     Sel
		wantErr string
	}{
		{Sel{Step: "issue", Kind: Kind(2)}, "invalid kind"},  // 2: one past the last kind
		{Sel{Step: "issue", Kind: Kind(-1)}, "invalid kind"}, // a negative kind
		{Sel{Step: "issue", Kind: KindCreated, Template: "Iou:Iou", N: 0}, "invalid created selector"},
		{Sel{Step: "issue", Kind: KindCreated, Template: "Iou:Iou", N: -3}, "invalid created selector"}, // any negative N
		{Sel{Step: "issue", Kind: KindCreated, Template: "", N: 1}, "invalid created selector"},
	}
	for _, tc := range cases {
		if got, err := s.Resolve(tc.sel); err == nil || got != "" || !strings.Contains(err.Error(), tc.wantErr) { // got: must stay ""; err: the refusal
			t.Errorf("Resolve(%+v)=%q err=%v, want %q", tc.sel, got, err, tc.wantErr)
		}
	}
}

// TestStoreNilAndZeroValue checks that a nil *Store refuses Put and
// Resolve with "store is required" instead of panicking, and that a
// zero-value Store works without NewStore (Put and Resolve). It matters
// because a missing store must fail as an error, not crash a run.
// ResolveValue gets the same nil check.
func TestStoreNilAndZeroValue(t *testing.T) {
	var nilStore *Store
	if err := nilStore.Put("issue", Outcome{Result: "r"}); err == nil || !strings.Contains(err.Error(), "store is required") {
		t.Errorf("nil Put err=%v, want store is required", err)
	}
	if _, err := nilStore.Resolve(Sel{Step: "issue", Kind: KindResult}); err == nil || !strings.Contains(err.Error(), "store is required") { // err: the refusal; the value is discarded
		t.Errorf("nil Resolve err=%v, want store is required", err)
	}
	if v, err := nilStore.ResolveValue(Sel{Step: "issue", Kind: KindResult}); v != nil || err == nil || !strings.Contains(err.Error(), "store is required") { // v: must be nil; err: the refusal
		t.Errorf("nil ResolveValue=%v err=%v, want store is required", v, err)
	}
	zero := &Store{}                                                                                                                // zero: a Store made without NewStore, so its map is nil
	if _, err := zero.Resolve(Sel{Step: "issue", Kind: KindResult}); err == nil || !strings.Contains(err.Error(), "unknown step") { // err: the refusal; the value is discarded
		t.Errorf("zero-value Resolve err=%v, want unknown step", err)
	}
	if err := zero.Put("issue", Outcome{Result: "r"}); err != nil {
		t.Fatalf("zero-value Put: %v", err)
	}
	if got, err := zero.Resolve(Sel{Step: "issue", Kind: KindResult}); err != nil || got != "r" {
		t.Errorf("zero-value Resolve=%q err=%v, want r", got, err)
	}
}

// TestStepIDLength checks the step-id cap: a step id is at most MaxStepID
// (128) bytes (ValidStep), and Parse and Put apply the same rule, so
// a selector can never name a step that Put would refuse. An unknown long
// id must still give a short error, so logs stay bounded.
func TestStepIDLength(t *testing.T) {
	longest := strings.Repeat("s", MaxStepID) // longest: the longest valid step id, 128 bytes
	sel, err := Parse("$" + longest + ".result")
	if err != nil || sel.Step != longest {
		t.Errorf("step of %d bytes: len=%d err=%v, want accepted", MaxStepID, len(sel.Step), err)
	}
	if _, err := Parse("$" + longest + "s.result"); err == nil || !strings.Contains(err.Error(), "invalid step id") { // err: the refusal; the Sel is discarded
		t.Errorf("step of %d bytes: err=%v, want invalid step id", MaxStepID+1, err)
	}
	s := NewStore()
	if err := s.Put(longest, Outcome{Result: "r"}); err != nil {
		t.Errorf("Put of a %d-byte step: %v", MaxStepID, err)
	} else if got, err := s.Resolve(Sel{Step: longest, Kind: KindResult}); err != nil || got != "r" {
		t.Errorf("longest step: got %q err=%v, want r", got, err)
	}
	if err := s.Put(longest+"s", Outcome{Result: "r"}); err == nil || !strings.Contains(err.Error(), "invalid step id") {
		t.Errorf("Put of a %d-byte step: err=%v, want invalid step id", MaxStepID+1, err)
	}
	huge := strings.Repeat("s", 4096)                                       // huge: a 4096-byte step id, far past MaxStepID
	if _, err := s.Resolve(Sel{Step: huge, Kind: KindResult}); err == nil { // err: must be unknown step; the value is discarded
		t.Error("unknown huge step resolved")
	} else {
		checkErrShape(t, "Resolve huge", err)
	}
}
