// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Native Go fuzz tests (rules that must hold for every input) and checking
// helpers shared with the property tests. Plain "go test" replays the f.Add
// seeds and testdata/fuzz/<FuzzName>/; "go test -fuzz" also generates inputs.

package selector

import (
	"strconv"
	"strings"
	"testing"
)

// fuzzMaxErrLen is the longest allowed error text, in bytes, so errors stay
// bounded for logs. A quoted echo is at most 4*64 + 2 quotes + 3 = 261 bytes;
// the longest fixed text is 55 bytes (the cross-package short-template error),
// and 261 + 55 = 316, which is <= 320.
const fuzzMaxErrLen = 320

// fuzzShort returns at most the first 80 bytes of s, so a failure message
// for a 512-byte input does not flood the test log.
func fuzzShort(s string) string {
	return s[:min(len(s), 80)] // 80 bytes: enough to recognize the input
}

// errText returns the error message, or "" when err is nil, so two
// results that may or may not be errors can be compared.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// checkErrShape fails the test unless err (not nil) starts with the
// package prefix "selector: " and is at most fuzzMaxErrLen bytes, so
// errors stay bounded for logs. what is a short call label for the
// failure message, for example Parse("$a").
func checkErrShape(t *testing.T, what string, err error) {
	t.Helper()
	// TODO(#3): most tests match error text by substring until the planned
	// stable error codes land; missing #N is already an exact "selector: missing #N"
	// match via matchResolveCreatedErr; the other classes, and the oracle_test
	// and selector_test optional sites, still use substrings; then match codes.
	msg := err.Error()
	if !strings.HasPrefix(msg, "selector: ") {
		t.Fatalf("%s: error %q lacks the \"selector: \" prefix", what, fuzzShort(msg))
	}
	if len(msg) > fuzzMaxErrLen {
		t.Fatalf("%s: error is %d bytes, cap is %d", what, len(msg), fuzzMaxErrLen)
	}
}

// matchResolveCreatedErr reports whether err satisfies the expected
// created-selector error text wantErr from matchCreated in selector.go.
//
// err is the error under test: usually Store.Resolve or
// Store.ResolveCreated, or a synthetic error in the helper's own test.
// Format: a Go error, or nil on success. Example: fmt.Errorf("selector:
// missing #12"). Invariant: a nil error matches only an empty wantErr.
// When wantErr starts with "missing #", the helper requires exact
// equality with "selector: "+wantErr; the other classes use Contains.
// The helper does not itself require the "selector: " prefix; FuzzResolve
// still calls checkErrShape separately. It exists so property and fuzz
// tests enforce the exact error contract in one place.
//
// wantErr is the expected fragment from classifyResolveCreatedError or a
// table row. Format: empty string for success, "missing #N" with decimal N
// (for example "missing #2"), or one of the other three matchCreated
// substrings ("invalid created selector", "unknown template", "more than
// one package"). When wantErr starts with "missing #", err.Error() must
// equal "selector: "+wantErr; the other classes match as substrings because
// the unknown-template and more-than-one-package errors in matchCreated
// embed clipped template text.
//
// The result is true when err matches wantErr under those rules and false
// otherwise, so "selector: missing #12" never satisfies "missing #1".
//
// Why: substring matching lets "missing #1" pass on "selector: missing #12"
// or "missing #2" pass on "selector: missing #20" (issue #23). Exact
// equality for "missing #N" closes that prefix collision without adding
// production sentinels before the planned stable error codes land.
func matchResolveCreatedErr(err error, wantErr string) bool {
	if wantErr == "" {
		return err == nil
	}
	if err == nil {
		return false
	}
	if strings.HasPrefix(wantErr, "missing #") {
		return err.Error() == "selector: "+wantErr
	}
	return strings.Contains(err.Error(), wantErr)
}

// formatSel writes a selector back as its shortest text, from Parse's grammar:
// "$step.result", or "$step.created[T]" plus "#N" only when N is not 1.
// It assumes sel.Kind is KindResult or KindCreated.
func formatSel(sel Sel) string {
	if sel.Kind == KindResult {
		return "$" + sel.Step + ".result"
	}
	s := "$" + sel.Step + ".created[" + sel.Template + "]"
	if sel.N != 1 {
		s += "#" + strconv.Itoa(sel.N)
	}
	return s
}

// checkParseInvariants runs Parse on in and checks the rules taken from
// Parse: same answer twice; on error a zero Sel, a short "selector: " error
// (bounded for logs) and "input too long" over maxSelectorLen; on success a valid step
// and a canonical spelling, and Normalize keeps the template valid.
func checkParseInvariants(t *testing.T, in string) {
	t.Helper()
	sel, err := Parse(in)
	sel2, err2 := Parse(in)
	if sel != sel2 || errText(err) != errText(err2) {
		t.Fatalf("Parse(%q) not deterministic: %+v/%v then %+v/%v", fuzzShort(in), sel, err, sel2, err2)
	}
	if err != nil {
		if sel != (Sel{}) {
			t.Fatalf("Parse(%q) returned %+v with error %v", fuzzShort(in), sel, err)
		}
		checkErrShape(t, "Parse("+strconv.Quote(fuzzShort(in))+")", err)
		if len(in) > maxSelectorLen && err.Error() != "selector: input too long" {
			t.Fatalf("Parse of %d bytes: err=%q, want input too long", len(in), fuzzShort(err.Error()))
		}
		return
	}
	if len(in) > maxSelectorLen || !ValidStep(sel.Step) {
		t.Fatalf("Parse(%q) accepted %d bytes / step %q", fuzzShort(in), len(in), sel.Step)
	}
	canon := formatSel(sel)
	switch sel.Kind {
	case KindResult:
		if sel.Template != "" || sel.N != 0 || in != canon {
			t.Fatalf("Parse(%q)=%+v: bad result selector (canonical %q)", fuzzShort(in), sel, canon)
		}
	case KindCreated:
		if !validTemplate(sel.Template) || digitsOnly(sel.Template) || sel.N < 1 {
			t.Fatalf("Parse(%q)=%+v: bad created selector", fuzzShort(in), sel)
		}
		if in != canon && (sel.N != 1 || in != canon+"#1") {
			t.Fatalf("Parse(%q) accepted a non-canonical spelling (canonical %q)", fuzzShort(in), canon)
		}
		if !validTemplate(Normalize(sel.Template)) {
			t.Fatalf("Normalize(%q)=%q is not valid", sel.Template, Normalize(sel.Template))
		}
	default:
		t.Fatalf("Parse(%q) returned unknown kind %d", fuzzShort(in), sel.Kind)
	}
	back, err := Parse(canon)
	if err != nil || back != sel {
		t.Fatalf("round trip: Parse(%q)=%+v err=%v, want %+v", canon, back, err, sel)
	}
}

// FuzzParse checks that Parse never panics and that every rule in
// checkParseInvariants holds for any string. The seeds cover each
// accepted form, each error branch of Parse, and tricky bytes:
// Alice::1220abcd is a Canton party-id shape; \x00:\xff tests
// control and non-UTF-8 escaping; 40 "é" runes exceed the 64-byte echo cap
// (the mid-character cut is the echo-clip-splits-utf8 corpus file).
func FuzzParse(f *testing.F) {
	pre := "$issue.created[Iou:Iou]"
	seeds := []string{
		pre, pre + "#1", pre + "#2", pre + "#2147483647", pre + "#9223372036854775807",
		pre + "#0", pre + "#01", pre + "#", pre + "#-1", pre + "]", pre + "x",
		"$alice-double-spend.result", "$a.result ", "$issue.result.extra",
		"$t.created[#pkg:Mod:T]", "$t.created[#daml-prim:DA.Internal.Prelude:Text]",
		"$t.created[deadbeef:Iou:Iou]", "$t.created[my-pkg:Main:Iou]", "$t.created[DA.Finance.Asset:Iou]",
		"$t.created[0]", "$t.created[12]", "$t.created[-1]", "$t.created[1.0]", "$t.created[0x1]",
		"$t.created[:]", "$t.created[::]", "$t.created[#]", "$t.created[##a:B:C]", "$t.created[a-:B:C]",
		"$t.created[a--b:B:C]", "$t.created[A..B:C]", "$t.created[Alice::1220abcd]",
		"$t.created[]", "$t.created[", "$t.created", "$.created[Iou:Iou]", "$1issue.created[Iou:Iou]",
		"$issue", "$", "", "issue.created[Iou:Iou]", "$é.result", "$t.created[Iou:Ioé]", "$t.created[\x00:\xff]",
		"$t.created[" + strings.Repeat("é", 40) + "]", "$t.created[0:" + strings.Repeat("B", 200) + "]",
		"$" + strings.Repeat("s", 128) + ".result", "$" + strings.Repeat("s", 129) + ".result",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		checkParseInvariants(t, in)
	})
}

// FuzzNormalize checks Normalize on any string (rules from its doc comment):
// it is idempotent; the output is the input or "#"+input; only a valid
// unhashed pkg:Module:Entity gains "#"; a valid template stays valid;
// short hex-only names stay package names, and only a 64-character hex
// package id keeps its bare form.
func FuzzNormalize(f *testing.F) {
	for _, s := range []string{
		"", "#", "Iou:Iou", "DA.Finance.Asset:Iou", "my-pkg:Main:Iou", "#my-pkg:Main:Iou",
		strings.Repeat("ab", 32) + ":Main:Iou", "daml-prim:DA.Internal.Prelude:Text", // first: a 64-char hex id
		"cafe:Main:Iou", "deadbeef:Main:Iou", strings.Repeat("ab", 31) + "a:Main:Iou", // hex-only names stay package names
		"a-:Main:Iou", "a:b:c:d", "1pkg:Main:Iou", "pkg:main.:Iou", "pkg:Main:Iou#2", "é:Main:Iou",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out := Normalize(in)
		if again := Normalize(out); again != out {
			t.Fatalf("Normalize not idempotent: %q -> %q -> %q", in, out, again)
		}
		if out != in {
			if out != "#"+in || strings.HasPrefix(in, "#") || strings.Count(in, ":") != 2 {
				t.Fatalf("Normalize(%q)=%q: want the input or \"#\"+an unhashed pkg:Module:Entity", in, out)
			}
			if !validTemplate(in) || !validTemplate(out) {
				t.Fatalf("Normalize(%q)=%q rewrote an invalid template or made one", in, out)
			}
		}
		if validTemplate(in) && !validTemplate(out) {
			t.Fatalf("Normalize(%q)=%q made a valid template invalid", in, out)
		}
		pkg, _, _ := strings.Cut(in, ":") // the rest and the found flag are not needed
		if out == in && validTemplate(in) && strings.Count(in, ":") == 2 && !strings.HasPrefix(in, "#") && !isHexPkgID(pkg) {
			t.Fatalf("Normalize(%q) kept a bare package-name template unhashed", in)
		}
	})
}

// FuzzResolve stores one step with two contracts of one template and checks
// Put and Resolve (the scenario selector rules). Put rejects every
// invalid step id (ValidStep, at most MaxStepID bytes) and may refuse only an
// invalid template (that input is skipped). .result returns the result, or an
// error for ""; #1 and #2 come in creation order; #3+ fails with "missing #N";
// N < 1 or an empty template fails; Normalize(T) answers like T; an unknown
// step fails; errors stay short enough for logs. Both contracts share one
// template, so the cross-package ambiguity check never fires. Ids get a
// "cid:" prefix so they are never empty (empty contract ids are not yet
// rejected; pending an upstream issue).
func FuzzResolve(f *testing.F) {
	// Each seed is step, template, N, id suffix, and exercise result.
	f.Add("issue", "Iou:Iou", 1, "a", "ok") // N of 1, 2 and 3 hit #1, #2 and "missing #3"; 0 is out of range
	f.Add("issue", "Iou:Iou", 2, "a", "")
	f.Add("issue", "Iou:Iou", 3, "a", "ok")
	f.Add("issue", "my-pkg:Main:Iou", 0, "b", "r")
	f.Add("issue", "", 1, "c", "r")
	f.Add("1bad", "Iou:Iou", 1, "d", "r")
	f.Add("s"+strings.Repeat("t", 100), "Missing:"+strings.Repeat("Z", 200), 1, "e", "r") // 101-byte step; 200: over the echo cap
	f.Add("s"+strings.Repeat("t", 128), "Iou:Iou", 1, "g", "r")                           // 129 bytes: one past MaxStepID
	f.Fuzz(func(t *testing.T, step, tmpl string, n int, id, result string) {
		first, second := "cid:"+id, "cid:"+id+"-2"
		s := NewStore()
		err := s.Put(step, Outcome{
			Created: []Created{{Template: tmpl, ID: first}, {Template: tmpl, ID: second}},
			Result:  result,
		})
		if !ValidStep(step) {
			if err == nil {
				t.Fatalf("Put(%q) accepted an invalid step id", fuzzShort(step))
			}
			checkErrShape(t, "Put", err)
			return
		}
		if err != nil { // Put may refuse only an invalid template
			if validTemplate(tmpl) {
				t.Fatalf("Put(%q) refused valid template %q: %v", fuzzShort(step), fuzzShort(tmpl), err)
			}
			t.Skipf("Put refused invalid template %q: %v", fuzzShort(tmpl), err)
		}
		got, err := s.Resolve(Sel{Step: step, Kind: KindResult})
		if result == "" {
			if err == nil || got != "" {
				t.Fatalf("empty result: got %q err=%v, want an error", got, err)
			}
			checkErrShape(t, "Resolve result", err)
		} else if err != nil || got != result {
			t.Fatalf("result: got %q err=%v, want %q", fuzzShort(got), err, fuzzShort(result))
		}

		query := Sel{Step: step, Kind: KindCreated, Template: tmpl, N: n}
		got, err = s.Resolve(query)
		switch {
		case n < 1 || tmpl == "":
			if err == nil {
				t.Fatalf("Resolve(%+v) = %q, want an error", query, fuzzShort(got))
			}
			checkErrShape(t, "Resolve created", err)
		case n == 1 || n == 2:
			want := []string{first, second}[n-1] // N is 1-based
			if err != nil || got != want {
				t.Fatalf("#%d: got %q err=%v, want %q", n, fuzzShort(got), err, fuzzShort(want))
			}
		default:
			if !matchResolveCreatedErr(err, "missing #"+strconv.Itoa(n)) {
				t.Fatalf("#%d: got %q err=%v, want selector: missing #%d", n, fuzzShort(got), err, n)
			}
			checkErrShape(t, "Resolve missing", err)
		}

		norm := query
		norm.Template = Normalize(tmpl)
		if got2, err2 := s.Resolve(norm); got2 != got || (err == nil) != (err2 == nil) { // messages echo T, so compare value and failure only
			t.Fatalf("Resolve with Normalize(T)=%q gave %q/%v, with T gave %q/%v",
				fuzzShort(norm.Template), fuzzShort(got2), err2, fuzzShort(got), err)
		}

		_, err = s.Resolve(Sel{Step: step + "x", Kind: KindResult}) // the value is discarded: only the unknown-step error matters
		if err == nil || !strings.Contains(err.Error(), "unknown step") {
			t.Fatalf("unknown step: err=%v", err)
		}
		checkErrShape(t, "Resolve unknown step", err)
	})
}
