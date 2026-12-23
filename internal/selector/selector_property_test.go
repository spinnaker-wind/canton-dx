// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// More property tests, built on the generators in selector_gen_test.go
// and the checks in selector_fuzz_test.go. Same fixed seed. Stdlib only.

package selector

import (
	"errors"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/quick"
)

// TestPropertyParseRejectsStrictPrefixes checks that cutting a valid
// selector short always makes it invalid: a created selector without an
// index needs its closing ']', and a result selector needs the whole word
// "result" (Parse).
func TestPropertyParseRejectsStrictPrefixes(t *testing.T) {
	r := newPropRand()
	for i := 0; i < propIters; i++ {
		sel := genSel(r)
		if sel.Kind == KindCreated {
			sel.N = 1 // no "#N" suffix, so the text ends with ']'
		}
		text := formatSel(sel)
		for cut := 0; cut < len(text); cut++ {
			if got, err := Parse(text[:cut]); err == nil {
				t.Fatalf("Parse(%q) accepted a strict prefix of %q: %+v", text[:cut], text, got)
			}
		}
	}
}

// TestPropertyParseRejectsPositional checks that an all-digit template
// (created[0], created[12]) is always refused as positional, with or
// without "#N", and that created[-N] is refused as an invalid template,
// so a sign cannot slip past the positional check (the scenario selector
// format allows typed selectors only, never positional indexes; Parse).
func TestPropertyParseRejectsPositional(t *testing.T) {
	r := newPropRand()
	for i := 0; i < propIters; i++ {
		head := "$" + genStep(r) + ".created["
		digits := propString(r, propDigits, 1+r.Intn(30)) // digits: 1 to 30 decimal digits
		for _, in := range []string{head + digits + "]", head + digits + "]#2"} {
			if _, err := Parse(in); err == nil || !strings.Contains(err.Error(), "positional index not allowed") { // err: Parse's refusal; the Sel is discarded
				t.Fatalf("Parse(%q) err=%v, want positional index error", in, err)
			}
		}
		if _, err := Parse(head + "-" + digits + "]"); err == nil || !strings.Contains(err.Error(), "invalid template") { // err: Parse's refusal; the Sel is discarded
			t.Fatalf("Parse(%q) err=%v, want invalid template", head+"-"+digits+"]", err)
		}
	}
}

// TestPropertyParseIndexSpelling checks the "#N" rules: "#N" with N >= 1
// and no leading zero sets N; "#0", "#07", a bare "#", a sign, or any
// other trailing text fails with "invalid index" (Parse).
func TestPropertyParseIndexSpelling(t *testing.T) {
	r := newPropRand()
	for i := 0; i < propIters; i++ {
		step, tmpl := genStep(r), genTemplate(r)
		n := 1 + r.Intn(1<<31-1) // n: the index, 1 to 2^31-1
		base, num := "$"+step+".created["+tmpl+"]", strconv.Itoa(n)
		if got, err := Parse(base + "#" + num); err != nil || got != (Sel{Step: step, Kind: KindCreated, Template: tmpl, N: n}) {
			t.Fatalf("Parse(%q)=%+v err=%v, want N=%d", base+"#"+num, got, err, n)
		}
		for _, bad := range []string{"#0", "#0" + num, "#", "#+" + num, "#-" + num, "x", "#" + num + "x"} {
			if _, err := Parse(base + bad); err == nil || !strings.Contains(err.Error(), "invalid index") { // err: Parse's refusal; the Sel is discarded
				t.Fatalf("Parse(%q) err=%v, want invalid index", base+bad, err)
			}
		}
	}
}

// TestPropertyParseArbitraryStrings uses testing/quick to feed random
// strings (including non-ASCII) to Parse, alone and inside selector-shaped
// text so they reach deeper checks. checkParseInvariants must hold.
func TestPropertyParseArbitraryStrings(t *testing.T) {
	check := func(s string) bool { // check: the property for one random string s; it fails t itself, so it always reports true
		for _, in := range []string{s, "$" + s, "$step." + s, "$step.created[" + s + "]", "$step.created[Iou:Iou]" + s} {
			checkParseInvariants(t, in)
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: propIters, Rand: newPropRand()}); err != nil {
		t.Fatal(err)
	}
}

// TestPropertyNormalizeForms checks Normalize per form (its doc comment):
// a bare package name gets a leading '#', also when it is all hex but
// shorter than 64 characters, so short hex-only names stay package
// names; a '#' name, a 64-char hex id and a short Module:Entity are
// unchanged. Cases run in a fixed order, so
// failures are repeatable.
func TestPropertyNormalizeForms(t *testing.T) {
	r := newPropRand()
	for i := 0; i < propIters; i++ {
		tail := genIdent(r) + ":" + genIdent(r)
		bare := genPkgName(r) + ":" + tail
		hex := propString(r, "0123456789abcdef", 64) + ":" + tail                                          // hex: 64 is the canonical hex id length
		hexName := propString(r, "abcdef", 1) + propString(r, "0123456789abcdef", r.Intn(63)) + ":" + tail // hexName: 1 to 63 hex bytes, letter first
		for _, c := range [][2]string{{bare, "#" + bare}, {"#" + bare, "#" + bare}, {hex, hex}, {tail, tail}, {hexName, "#" + hexName}} {
			if got := Normalize(c[0]); got != c[1] {
				t.Fatalf("Normalize(%q)=%q, want %q", c[0], got, c[1])
			}
		}
	}
}

// refHex and refHex2 are two fixed 64-character hex package ids for the model pool.
var refHex, refHex2 = strings.Repeat("0a", 32), strings.Repeat("0b", 32)

// refNotHex64 is a 64-character package name used as a fixture, not a
// package id. A package id is a 64-character string of lowercase
// hexadecimal digits (0-9 and a-f). This value is the letter "g" followed
// by 63 "a" characters, so it is 64 characters long but starts with a
// letter that is not a hexadecimal digit. Invariant: isHexPkgID(refNotHex64)
// is false, and the bare spelling and the "#"-prefixed spelling share the
// package key "#"+refNotHex64. It exists so the Resolve reference model
// (the independent test oracle in this file) and the literal pins can
// check that a length-64 qualifier is classified by its alphabet, not by
// length alone; a length-only check would treat the bare spelling as a
// package id and would fail to match the "#"-prefixed spelling.
var refNotHex64 = "g" + strings.Repeat("a", 63) // 63 "a"s plus leading "g" = 64 characters

// refTemplates is the fixed pool of template strings used by the Resolve
// reference model (the independent test oracle in this file) and by the
// generators that feed it. Each entry is either a short Module:Entity
// form, such as "Main:Iou", or a qualified form "[#]package:Module:Entity".
// The pool includes the bare and "#"-prefixed spellings of one ordinary
// package name, a 64-character hexadecimal package id, that same id written
// as a "#"-prefixed name (a different package, because a leading "#" is a
// name even when the name is 64 hexadecimal characters), and the bare and
// "#"-prefixed spellings of refNotHex64, a 64-character non-hexadecimal
// name. Those last two entries exist so the model and the pins exercise a
// length-64 qualifier that is a name, not a package id. "Main:Iou" and
// "Vault:Loan" also appear as the tails of qualified entries, so a short
// selector can match one package or several, including the cross-package
// ambiguity case.
var refTemplates = []string{
	"Iou:Iou", "Offer:Offer", "DA.Finance.Asset:Bond", "Main:Iou", "Vault:Loan",
	"my-pkg:Main:Iou", "#my-pkg:Main:Iou",
	refHex + ":Main:Iou", refHex + ":Vault:Loan", "#" + refHex + ":Main:Iou",
	refHex2 + ":Main:Iou",
	refNotHex64 + ":Main:Iou", "#" + refNotHex64 + ":Main:Iou",
}

// refParts splits a pool template into a package key and a Module:Entity
// tail. It does not call packageOf or packageKey, so the reference model
// stays independent of the production helpers under test. It uses
// isHexPkgID to tell a 64-character lowercase hexadecimal package id from
// a 64-character name; a length-only check would misclassify refNotHex64
// as an id.
//
// tmpl is the template string to split. Format: one refTemplates entry,
// either a short Module:Entity form or a qualified
// "[#]package:Module:Entity" form. Example: "my-pkg:Main:Iou". Valid
// values are the pool entries and the same shapes built in the literal
// pins. It is only read.
//
// pkg is the package key for that template. Format: an empty string for a
// short Module:Entity; "#name" for a package name, including a
// 64-character hexadecimal "#name" and a 64-character non-hexadecimal
// name such as "#"+refNotHex64; or a 64-character lowercase hexadecimal
// package id. Example: tmpl "my-pkg:Main:Iou" yields pkg "#my-pkg".
// Invariant: a leading "#" is a name even when that name is 64
// hexadecimal characters, so "#"+hex and hex are different packages; a
// bare package name and "#"+name share the key "#"+name.
//
// tail is the Module:Entity part after the package qualifier. Format:
// "Module:Entity", for example "Main:Iou". For a short template it is
// the whole string. It exists so the model can match contracts by
// entity independently of how the package was written.
//
// Why: the model must classify package keys the same way Store.Resolve
// does (the scenario selector rules, which the selector unit tests must
// pin), including the
// isHexPkgID rule, without calling packageOf or packageKey.
func refParts(tmpl string) (pkg, tail string) {
	hashed := strings.HasPrefix(tmpl, "#")
	parts := strings.Split(strings.TrimPrefix(tmpl, "#"), ":")
	if len(parts) != 3 {
		return "", strings.Join(parts, ":")
	}
	tail = parts[1] + ":" + parts[2]
	if hashed {
		return "#" + parts[0], tail // name form, including a 64-hex name
	}
	// isHexPkgID, not length 64: only a 64-character lowercase
	// hexadecimal string is a package id. A 64-character non-hexadecimal
	// name such as refNotHex64 must take the name-key branch below.
	if isHexPkgID(parts[0]) {
		return parts[0], tail // bare 64-hex package id
	}
	return "#" + parts[0], tail // bare package name, including a 64-character non-hexadecimal name
}

// refKey returns the package key of a created contract, taken from its
// Template and Aliases. It does not call packageOf or packageKey; it uses
// isHexPkgID only through refParts, so the model stays independent of
// those production helpers.
//
// c is the created contract whose package key is needed. Format: a
// Created value with a Template and optional Aliases, each a template
// string of the same shapes as refTemplates. Example: Template
// refHex+":Main:Iou" with alias "#pa:Main:Iou". It is only read.
//
// The result is that contract's package key. Format: "#name" when any
// Template or alias is a package name (including a letter-leading
// 64-character hexadecimal name, and a 64-character non-hexadecimal
// name such as refNotHex64), or a 64-character lowercase hexadecimal
// package id when only an id is present, or empty when nothing qualified
// is found. Invariant: a "#name" key wins over a 64-character hexadecimal
// id (first-wins among names, then among ids). Example: Template
// refHex+":Main:Iou" with alias "#pa:Main:Iou" yields "#pa".
//
// Why: Store grouping and the first-wins rule depend on this key (the
// scenario selector rules, which the selector unit tests must pin). The
// model must compute the same key as production, including classifying
// a 64-character non-hexadecimal qualifier as a name.
func refKey(c Created) string {
	var hex string
	for _, t := range append([]string{c.Template}, c.Aliases...) {
		k, _ := refParts(t)
		if k == "" {
			continue
		}
		if strings.HasPrefix(k, "#") {
			return k
		}
		if hex == "" {
			hex = k
		}
	}
	return hex
}

// refResolve models Resolve for a created selector, from the rules as read
// in resolveCreated: a short tmpl matches every contract with the same
// Module:Entity, a qualified tmpl only its own package; a short tmpl whose
// matches span more than one package is an error, even in range (the cross-package ambiguity rule).
//   - created: the step's contracts, in creation order.
//   - tmpl: the queried template, one refTemplates entry.
//   - n: the queried #N, any int.
//   - id: the n-th matching contract id, or "" when ok is false.
//   - count: how many contracts match tmpl.
//   - ambiguous: true when tmpl is short and its matches span packages.
//   - ok: true when Resolve should succeed.
func refResolve(created []Created, tmpl string, n int) (id string, count int, ambiguous, ok bool) {
	qPkg, qTail := refParts(tmpl)
	var ids []string
	pkgs := map[string]bool{} // pkgs: the packages ("" for short) among the matches; only its size is read
	for _, c := range created {
		for _, t := range append([]string{c.Template}, c.Aliases...) {
			p, tail := refParts(t)
			if tail == qTail && (qPkg == "" || p == qPkg) {
				ids = append(ids, c.ID)
				pkgs[refKey(c)] = true
				break
			}
		}
	}
	ambiguous = qPkg == "" && len(pkgs) > 1
	if ambiguous || n < 1 || n > len(ids) {
		return "", len(ids), ambiguous, false
	}
	return ids[n-1], len(ids), false, true
}

// genCreated returns 0 to 8 contracts from refTemplates with unique,
// non-empty ids (empty created contract ids are pending an upstream issue), in creation order.
// About half of the qualified templates also get a package-name alias ("pa" or a letter-leading 64-hex name).
//
//   - r: the test's seeded generator.
//   - prefix: starts every id, so two calls give different ids.
//   - The result: the contracts, for example {Iou:Iou, "s-cid-0"}.
func genCreated(r *rand.Rand, prefix string) []Created {
	names := []string{"pa", strings.Repeat("ce", 32)} // "ce"*32: a letter-leading 64-hex name
	out := make([]Created, r.Intn(9))
	for i := range out {
		tmpl := refTemplates[r.Intn(len(refTemplates))]
		c := Created{Template: tmpl, ID: prefix + "-cid-" + strconv.Itoa(i)}
		if _, tail := refParts(tmpl); strings.Count(tmpl, ":") == 2 && r.Intn(2) == 0 {
			c.Aliases = []string{"#" + names[r.Intn(len(names))] + ":" + tail}
		}
		out[i] = c
	}
	return out
}

// TestPropertyResolveMatchesModel checks Resolve against refResolve for
// every pool template and every N from 0 to one past the match count:
// in-range N gives the model's id; N < 1 fails; no match fails with
// "unknown template"; a short selector over several packages fails with
// "more than one package"; otherwise #(count+1) fails with "missing #N"
// (the scenario selector rules that Resolve implements). Literal pins also
// check a 64-character non-hexadecimal package name (bare and "#"-prefixed
// spellings share one key) and a qualified refHex #2 that must miss
// rather than return a contract from another package.
func TestPropertyResolveMatchesModel(t *testing.T) {
	check := func(created []Created) *Store {
		t.Helper()
		s := NewStore()
		if err := s.Put("s", Outcome{Created: created}); err != nil {
			t.Fatal(err)
		}
		for _, tmpl := range refTemplates {
			_, count, ambiguous, _ := refResolve(created, tmpl, 1) // count, ambiguous: the model's match facts; id and ok are not needed here
			for n := 0; n <= count+1; n++ {
				got, err := s.Resolve(Sel{Step: "s", Kind: KindCreated, Template: tmpl, N: n})
				want, _, _, ok := refResolve(created, tmpl, n) // want, ok: the model answer; count and ambiguous are known
				switch {
				case ok:
					if err != nil || got != want {
						t.Fatalf("%s#%d=%q err=%v, want %q", tmpl, n, got, err, want)
					}
				case err == nil:
					t.Fatalf("%s#%d=%q, want an error", tmpl, n, got)
				case n < 1 && !matchResolveCreatedErr(err, "invalid created selector"),
					n >= 1 && count == 0 && !matchResolveCreatedErr(err, "unknown template"),
					n >= 1 && ambiguous && !matchResolveCreatedErr(err, "more than one package"),
					n >= 1 && count > 0 && !ambiguous && !matchResolveCreatedErr(err, "missing #"+strconv.Itoa(n)):
					t.Fatalf("%s#%d err=%v, want the model's error", tmpl, n, err)
				}
			}
		}
		return s
	}

	// Literal pins from the store rules, not from refKey. nameHex is a letter-leading 64-hex name.
	nameHex := strings.Repeat("ce", 32)
	for _, name := range []string{"pa", nameHex} {
		alias, key := "#"+name+":Main:Iou", "#"+name
		shared := []Created{{Template: refHex + ":Main:Iou", ID: "a", Aliases: []string{alias}}, {Template: refHex2 + ":Main:Iou", ID: "b", Aliases: []string{alias}}}
		missing := []Created{{Template: refHex + ":Main:Iou", ID: "named", Aliases: []string{alias}}, {Template: refHex + ":Main:Iou", ID: "bare"}}
		s, sm := check(shared), check(missing)
		if refKey(shared[0]) != key || refKey(shared[1]) != key || refKey(missing[0]) != key || refKey(missing[1]) != refHex {
			t.Fatalf("alias keys %q %q %q %q, want %q/%s", refKey(shared[0]), refKey(shared[1]), refKey(missing[0]), refKey(missing[1]), key, refHex)
		}
		for _, row := range []struct {
			store       *Store
			tmpl        string
			n           int
			id, wantErr string
		}{
			{s, "Main:Iou", 1, "a", ""}, {s, "Main:Iou", 2, "b", ""},
			{s, refHex + ":Main:Iou", 1, "a", ""}, {s, refHex + ":Main:Iou", 2, "", "missing #2"}, {s, refHex2 + ":Main:Iou", 1, "b", ""}, // only "a" carries refHex, so refHex:Main:Iou #2 must fail with "missing #2" rather than resolve to "b"
			{s, "#" + name + ":Main:Iou", 1, "a", ""}, {s, "#" + name + ":Main:Iou", 2, "b", ""},
			{sm, "Main:Iou", 1, "", "more than one package"}, {sm, "Main:Iou", 2, "", "more than one package"}, {sm, "Main:Iou", 99, "", "more than one package"}, {sm, refHex + ":Main:Iou", 1, "named", ""}, {sm, refHex + ":Main:Iou", 2, "bare", ""},
		} {
			got, err := row.store.Resolve(Sel{Step: "s", Kind: KindCreated, Template: row.tmpl, N: row.n})
			if (row.wantErr == "" && (err != nil || got != row.id)) || (row.wantErr != "" && !matchResolveCreatedErr(err, row.wantErr)) {
				t.Fatalf("%s#%d=%q err=%v, want %q / %q", row.tmpl, row.n, got, err, row.id, row.wantErr)
			}
		}
	}

	// A 64-character qualifier that is not lowercase hexadecimal is a
	// package name, not a package id (the isHexPkgID rule, not length 64).
	// The bare and "#"-prefixed spellings therefore share the key
	// "#"+refNotHex64. This pin checks that short, bare, and "#" selectors
	// all resolve #1 to the one contract in that package, and that #2
	// fails with an exact "selector: missing #2" match via matchResolveCreatedErr. Why: a
	// length-only model would treat the bare spelling as a package id and
	// would not match the "#" spelling.
	//
	// The range index is discarded because each case is identified by how
	// the contract's Template is spelled, not by position.
	// tc is one pin: a single-contract store and the contract id that
	// every matching #1 selector must return. Format: an anonymous struct
	// with fields c and id, documented on those fields. Valid values: the
	// two rows below (bare Template, then "#"-prefixed). Example: the bare
	// row, id "nh". It exists so the same checks run once per spelling.
	for _, tc := range []struct {
		// c is the single created contract stored for this pin. Format: a
		// Created value whose Template is refNotHex64+":Main:Iou" in either
		// the bare or the "#"-prefixed spelling, with a unique non-empty
		// ID and no aliases. Example: Template refNotHex64+":Main:Iou",
		// ID "nh". Invariant: refKey(c) equals "#"+refNotHex64. It exists
		// so the store under test holds exactly one contract in that
		// name-keyed package.
		c Created
		// id is the contract id that every matching selector must return
		// at #1. Format: a non-empty contract id string, equal to c.ID.
		// Valid values: "nh" for the bare spelling, "nh2" for the
		// "#"-prefixed spelling. Example: "nh". It exists so the pin
		// compares Resolve's result to a known id without reading c.ID at
		// each call site.
		id string
	}{
		{Created{Template: refNotHex64 + ":Main:Iou", ID: "nh"}, "nh"},
		{Created{Template: "#" + refNotHex64 + ":Main:Iou", ID: "nh2"}, "nh2"},
	} {
		if refKey(tc.c) != "#"+refNotHex64 {
			t.Fatalf("not-hex key %q, want #%s", refKey(tc.c), refNotHex64)
		}
		// s is the Store after Put of this pin's one contract under step
		// "s". Format: a *Store returned by check, which also runs the
		// reference-model property over the pool. It is non-nil. Example:
		// a store whose only created contract is tc.c. It exists so the
		// selectors below call the same production Resolve path as the
		// other pins.
		s := check([]Created{tc.c})
		// The range index is discarded because the three selector
		// spellings are identified by tmpl itself.
		// tmpl is the template text of one selector to resolve against
		// this pin's store. Format: a short, bare, or "#"-prefixed
		// Module:Entity for this package; valid values are "Main:Iou",
		// refNotHex64+":Main:Iou", and "#"+refNotHex64+":Main:Iou".
		// Example: "Main:Iou". Invariant: all three must match the same
		// single contract, because they share the name key.
		for _, tmpl := range []string{"Main:Iou", refNotHex64 + ":Main:Iou", "#" + refNotHex64 + ":Main:Iou"} {
			// got, err: the contract id and error from Resolve at #1;
			// success must equal tc.id.
			got, err := s.Resolve(Sel{Step: "s", Kind: KindCreated, Template: tmpl, N: 1})
			if err != nil || got != tc.id {
				t.Fatalf("%s#1=%q err=%v, want %q", tmpl, got, err, tc.id)
			}
			// N is 2 because this store has only one matching contract, so
			// the selector is out of range. "selector: missing #2" is the
			// exact error from the out-of-range branch of matchCreated in
			// selector.go for that case.
			// got, err: #2 must error with "selector: missing #2", not return an id.
			if got, err := s.Resolve(Sel{Step: "s", Kind: KindCreated, Template: tmpl, N: 2}); !matchResolveCreatedErr(err, "missing #2") {
				t.Fatalf("%s#2=%q err=%v, want selector: missing #2", tmpl, got, err)
			}
		}
	}

	r := newPropRand()
	for i := 0; i < propIters; i++ {
		check(genCreated(r, "s"))
	}
}

// TestPropertyPutFirstWriteWins checks that a second Put for a step id
// fails with "already recorded" and keeps the first outcome (Put).
func TestPropertyPutFirstWriteWins(t *testing.T) {
	r := newPropRand()
	for i := 0; i < propIters; i++ {
		s, step, first := NewStore(), genStep(r), genCreated(r, "a")
		if err := s.Put(step, Outcome{Created: first, Result: "first"}); err != nil {
			t.Fatal(err)
		}
		err := s.Put(step, Outcome{Created: genCreated(r, "b"), Result: "second"}) // err: must be "already recorded"
		if err == nil || !strings.Contains(err.Error(), "already recorded") {
			t.Fatalf("second Put(%q) err=%v, want already recorded", step, err)
		}
		if got, err := s.Resolve(Sel{Step: step, Kind: KindResult}); err != nil || got != "first" {
			t.Fatalf("after duplicate Put: result=%q err=%v, want first", got, err)
		}
		checkAgainstModel(t, s, step, first)
	}
}

// classifyResolveCreatedError returns the production error substring
// that Store.Resolve must contain for a created-selector failure, or
// an empty string when the reference model says the lookup succeeds.
//
// n is the 1-based created index on the selector (Sel.N). Unit: contract
// positions in the match list, 1-based. Valid values: any int, including
// 0 and negatives, which the production matcher rejects. Example: 2
// selects the second match, or is out of range when count is 1. It
// exists because matchCreated inspects N before and after building the
// match list: N < 1 is "invalid created selector", and a known,
// unambiguous template still fails with "missing #N" when N is past
// the match count.
//
// count is how many created contracts the reference model says match
// the queried template, in creation order. Unit: matching contracts.
// Range: 0 through the length of the step's created list. Example: 0
// when the template is not in the store, which is "unknown template".
// It exists so the classifier can distinguish "unknown template" (no
// matches) from "missing #N" (some matches, but N is past the last
// one).
//
// ambiguous is whether the queried template is short (Module:Entity
// only, no package qualifier) and its matches span more than one
// package. Valid values: true or false; true only when the template
// is short and the unique package keys among the matches are two or
// more. Example: short "Main:Iou" matching both "#pkg-a:Main:Iou" and
// "#pkg-b:Main:Iou". It exists because matchCreated reports the
// cross-package error before applying the index, so an out-of-range
// #99 on an ambiguous short selector is "more than one package", not
// "missing #99".
//
// The result is a stable substring of the production error text from
// matchCreated, not the full sentence. Format: one of "invalid created
// selector", "unknown template", "more than one package", or
// "missing #N" with N in decimal, or empty when the lookup should
// succeed. Valid values are only those four fragments plus empty.
// Example: n=2, count=1, ambiguous=false yields "missing #2".
// Invariant: the result is empty if and only if n >= 1, count > 0,
// not ambiguous, and n <= count, which is the same success condition
// as refResolve. Precedence follows matchCreated: invalid N, then
// unknown template, then cross-package, then missing index.
//
// Why: accepting any error when the model says the lookup should fail
// would let a wrong kind (for example "missing #99" instead of "more
// than one package") pass. This helper reuses the four matchCreated
// fragments already checked in TestPropertyResolveMatchesModel so the
// model walk also pins the failure kind (issue #3 leftover). Typed or
// sentinel errors are deferred until the planned stable error codes land
// (see the TODO(#3) in selector_fuzz_test.go). Empty templates are
// also "invalid created selector" in matchCreated, but this helper
// keys that fragment off n < 1 only, because that is the case
// TestPropertyResolveMatchesModel already pins and because
// refTemplates has no empty entry.
func classifyResolveCreatedError(n, count int, ambiguous bool) string {
	switch {
	case n >= 1 && count > 0 && !ambiguous && n <= count:
		return ""
	case n < 1:
		return "invalid created selector"
	case count == 0:
		return "unknown template"
	case ambiguous:
		return "more than one package"
	default:
		// n >= 1, count > 0, not ambiguous, and n > count: the selector
		// is out of range on a known, unambiguous template (matchCreated
		// in selector.go).
		return "missing #" + strconv.Itoa(n)
	}
}

// checkAgainstModel fails the test unless #1..#len(want) of every pool
// template in step resolves exactly as refResolve says for want,
// including the failure kind. On a successful lookup the contract id
// must match the model. On a failed lookup the production error must
// satisfy matchResolveCreatedErr for the fragment returned by
// classifyResolveCreatedError (exact "selector: missing #N" when out
// of range, substring for the three template/selector classes), so a
// wrong kind (for example "missing #99" instead of "more than one
// package") or a prefix collision ("missing #1" matching "missing #12")
// cannot pass. The walk uses n from 1 through len(want); N < 1 ("invalid
// created selector") is already pinned in TestPropertyResolveMatchesModel.
//
// t is the running test. Failures are reported with t.Errorf and then
// the helper returns, so the first mismatch is the one shown. It is
// never nil. Example: the t passed in from TestPropertyPutFirstWriteWins.
// It exists so this helper can fail the caller's test without repeating
// the walk in each caller.
//
// s is the store under test. Format: a *Store that already holds step;
// it is only read. Example: a store after Put of want under step. It
// must not be nil. It exists so the helper compares production Resolve
// to the model rather than re-deriving the contracts from the store.
//
// step is the step id to query. Format: a valid step id already
// recorded in s, for example "s" or a generated id from genStep. It
// is only read. It exists so every selector in the walk uses the same
// recorded outcome.
//
// want is the created-contract list that step should hold, in
// creation order. Format: a []Created equal to what was Put, for
// example the "first" slice in TestPropertyPutFirstWriteWins.
// Invariant: it is the model's input, not a second read from s. It
// exists so the helper and refResolve share one expected list.
//
// Why: callers such as TestPropertyPutFirstWriteWins need a single
// walk that the stored contracts still resolve as the reference
// model says, including the error kind, after other store operations
// (issue #3 leftover; the scenario selector rules).
func checkAgainstModel(t *testing.T, s *Store, step string, want []Created) {
	t.Helper()
	// tmpl is one template string from the fixed reference-model pool
	// refTemplates, used as Sel.Template for this walk. Format: a short
	// Module:Entity or a qualified "[#]package:Module:Entity", for
	// example "Main:Iou" or refHex+":Main:Iou". Valid values are the
	// refTemplates entries only. It exists so every pool shape is
	// resolved against the contracts in want, including short selectors
	// that can be cross-package.
	for _, tmpl := range refTemplates {
		// n is the 1-based created index asked of both the model and
		// Store.Resolve. Unit: contract positions, 1-based. Range: 1
		// through len(want) inclusive, so the walk stays inside the
		// stored list length and does not add out-of-band N < 1 cases
		// already checked in TestPropertyResolveMatchesModel. Example:
		// n=2 when want has two contracts. It exists so each in-range
		// index, and each template whose match count is smaller than
		// len(want), is classified (unknown template, cross-package, or
		// missing #N).
		for n := 1; n <= len(want); n++ {
			// id is the contract id the reference model says Resolve
			// must return for tmpl and n. Format: the id string
			// refResolve returns, which is empty when ok is false.
			// Example: "a-cid-0" when the first generated contract
			// matches. It exists so the helper can compare
			// production's result to the model, not to another
			// Resolve call.
			//
			// count is how many contracts in want the model says match
			// tmpl, in creation order. Unit: matching contracts. Range:
			// 0 through len(want). Example: 0 when tmpl is not in want.
			// It is passed to classifyResolveCreatedError to pick
			// "unknown template" versus "missing #N".
			//
			// ambiguous is whether tmpl is a short Module:Entity and
			// its matches in want span more than one package. Valid
			// values: true or false. Example: true for "Main:Iou" when
			// want holds both "#pkg-a:Main:Iou" and "#pkg-b:Main:Iou".
			// It exists so a wrong "missing #N" cannot pass when the
			// production error must be "more than one package".
			//
			// ok is whether the model says Store.Resolve must succeed
			// for this tmpl and n. Valid values: true when n >= 1,
			// count > 0, not ambiguous, and n <= count (refResolve's
			// success condition); otherwise false. Invariant: ok is
			// true if and only if classifyResolveCreatedError returns
			// an empty string for this n, count, and ambiguous. It
			// exists so a classifier and model disagreement is
			// reported before the production check.
			id, count, ambiguous, ok := refResolve(want, tmpl, n)
			// wantErr is the production error substring the classifier
			// requires when the model says this lookup fails, or empty
			// when it should succeed. Format: one of the four
			// matchCreated fragments, or empty. Example: "missing #2".
			// Invariant: (wantErr == "") == ok. It exists so
			// checkAgainstModel pins the failure kind, not only
			// success versus error.
			wantErr := classifyResolveCreatedError(n, count, ambiguous)
			if ok != (wantErr == "") {
				t.Errorf("%s %s#%d: model ok=%v classifier %q", step, tmpl, n, ok, wantErr)
				return
			}
			// got is the contract id returned by production Resolve
			// for this step, tmpl, and n. Format: a contract id string
			// on success, or empty when Resolve returns an error.
			// Example: "a-cid-0". It must equal id.
			//
			// err is the error returned by production Resolve for this
			// selector. Format: a Go error; nil on success. On failure it
			// must satisfy matchResolveCreatedErr(err, wantErr), which
			// requires exact "selector: missing #N" (matchCreated's out-of-range
			// branch) when
			// out of range. It exists so a wrong kind or prefix collision
			// is rejected.
			got, err := s.Resolve(Sel{Step: step, Kind: KindCreated, Template: tmpl, N: n})
			if wantErr == "" {
				if err != nil || got != id {
					t.Errorf("%s %s#%d=%q err=%v, want %q", step, tmpl, n, got, err, id)
					return
				}
				continue
			}
			if got != id || !matchResolveCreatedErr(err, wantErr) {
				t.Errorf("%s %s#%d=%q err=%v, want %q / %q", step, tmpl, n, got, err, id, wantErr)
				return
			}
		}
	}
}

// TestPropertyPutCopiesCreatedRandom checks that overwriting every element
// of the caller's Created slice after Put does not change what Resolve
// returns (Put copies the slice).
func TestPropertyPutCopiesCreatedRandom(t *testing.T) {
	r := newPropRand()
	for i := 0; i < propIters; i++ {
		created := genCreated(r, "s")
		saved := append([]Created(nil), created...)
		s := NewStore()
		if err := s.Put("s", Outcome{Created: created}); err != nil {
			t.Fatal(err)
		}
		for j := range created {
			created[j] = Created{Template: "Mutated:Mutated", ID: "MUTATED"}
		}
		checkAgainstModel(t, s, "s", saved)
	}
}

// TestPropertyStoreConcurrentUse checks "safe for concurrent use" (the
// Store doc comment): readers of a fixed step agree with the model while
// writers add other steps. CI runs -race, which reports any data race.
func TestPropertyStoreConcurrentUse(t *testing.T) {
	created := []Created{ // created: a fixed, non-empty set of contracts, so readers always check something
		{Template: "Iou:Iou", ID: "fixed-1"}, {Template: "#my-pkg:Main:Iou", ID: "fixed-2"},
		{Template: "Iou:Iou", ID: "fixed-3"}, {Template: "my-pkg:Main:Iou", ID: "fixed-4"},
	}
	s := NewStore()
	if err := s.Put("fixed", Outcome{Created: created}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ { // w: worker number; 8 writer and 8 reader goroutines
		wg.Add(2) // one writer and one reader per w
		go func() {
			defer wg.Done()
			for k := 0; k < 50; k++ { // k: round number; 50 rounds each
				if err := s.Put("w"+strconv.Itoa(w)+"x"+strconv.Itoa(k), Outcome{Result: "x"}); err != nil {
					t.Errorf("writer Put: %v", err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for k := 0; k < 50; k++ { // k: round number; 50 rounds each
				checkAgainstModel(t, s, "fixed", created)
			}
		}()
	}
	wg.Wait()
}

// TestResolveHexOnlyNameMatchesHashedForm checks that a bare
// package name made only of hex characters ("cafe") is a name, so it is
// normalized and matches the stored "#cafe:Main:Iou". It guards the
// selector a scenario writes by hand.
func TestResolveHexOnlyNameMatchesHashedForm(t *testing.T) {
	s := NewStore()
	if err := s.Put("issue", Outcome{Created: []Created{{Template: "#cafe:Main:Iou", ID: "cid"}}}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Resolve(Sel{Step: "issue", Kind: KindCreated, Template: "cafe:Main:Iou", N: 1}); err != nil || got != "cid" {
		t.Fatalf("got %q err=%v, want cid", got, err)
	}
}

// TestKnownEmptyContractID is the repro for a created contract with an
// empty id that resolves as success. Skipped until the owners decide
// whether Put or Resolve should refuse it.
func TestKnownEmptyContractID(t *testing.T) {
	t.Skip("empty created contract id (pending upstream issue)")
	s := NewStore()
	err := s.Put("issue", Outcome{Created: []Created{{Template: "Iou:Iou", ID: ""}}})                                      // err: Put's answer; nil today
	if _, rerr := s.Resolve(Sel{Step: "issue", Kind: KindCreated, Template: "Iou:Iou", N: 1}); err == nil && rerr == nil { // rerr: the Resolve error; the id is discarded
		t.Fatal("an empty contract id was accepted by Put and returned by Resolve")
	}
}

// TestPropertyResolveDeterministic fills a store with generated contracts
// and asks generated selectors, including an unknown kind, N <= 0 and
// unknown steps. Resolve must not panic, must answer the same twice, and
// errors must be short and prefixed, so logs stay bounded. A fixed case
// first reaches the cross-package ambiguity error on a short Module:Entity.
func TestPropertyResolveDeterministic(t *testing.T) {
	s0 := NewStore()
	if err := s0.Put("xpkg", Outcome{Created: []Created{
		{Template: "#pkg-a:Main:Iou", ID: "a"}, {Template: "#pkg-b:Main:Iou", ID: "b"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s0.Resolve(Sel{Step: "xpkg", Kind: KindCreated, Template: "Main:Iou", N: 1}); err == nil || !strings.Contains(err.Error(), "more than one package") {
		t.Fatalf("cross-package short selector: err=%v, want more than one package", err)
	}

	r := newPropRand()
	for i := 0; i < propIters; i++ {
		s, step := NewStore(), genStep(r)
		var created []Created
		for j := r.Intn(6); j > 0; j-- {
			created = append(created, Created{Template: genTemplate(r), ID: genIdent(r)})
		}
		if err := s.Put(step, Outcome{Created: created, Result: genIdent(r)}); err != nil {
			t.Fatal(err)
		}
		q := genSel(r)
		q.Step, q.Kind = []string{step, q.Step}[r.Intn(2)], Kind(r.Intn(3)) // known or other step; Kind 2 is unknown
		q.N = []int{q.N, 0, -1, 1, 2}[r.Intn(5)]                            // keep N, or a bad or small one
		if len(created) > 0 && r.Intn(2) == 0 {                             // half ask for a stored template
			q.Template = created[r.Intn(len(created))].Template
		}
		got, err := s.Resolve(q)
		if got2, err2 := s.Resolve(q); got != got2 || errText(err) != errText(err2) {
			t.Fatalf("Resolve(%+v) not deterministic: %q/%v then %q/%v", q, got, err, got2, err2)
		}
		if err != nil {
			checkErrShape(t, "Resolve", err)
		}
	}
}

// TestPropertyErrorEchoBounded checks that errors stay short and carry the "…" marker even when the echoed text is long and multi-byte (clip may cut mid-character); pieces mix multi-byte runes, invalid UTF-8, and quote/backslash escapes, so logs stay bounded.
func TestPropertyErrorEchoBounded(t *testing.T) {
	r := newPropRand()
	pieces := []string{"é", "…", "\u2028", "\U0001F600", "\x80", "\"", "\\", "A"}
	for i := 0; i < propIters; i++ {
		var b strings.Builder
		for b.Len() <= maxEcho+8 { // 8 bytes past the echo cap
			b.WriteString(pieces[r.Intn(len(pieces))])
		}
		junk := b.String()
		_, err := Parse("$s.created[" + junk + "]") // err: Parse's refusal; the Sel is discarded
		if err == nil || !strings.Contains(err.Error(), truncMark) {
			t.Fatalf("Parse of junk: err=%v, want a clipped error", err)
		}
		checkErrShape(t, "Parse", err)
		s := NewStore()
		if _, err := s.Resolve(Sel{Step: junk, Kind: KindResult}); err == nil { // err: must be unknown step; the value is discarded
			t.Fatal("Resolve on an empty store succeeded")
		} else {
			checkErrShape(t, "Resolve step", err)
		}
		if err := s.Put("s", Outcome{Created: []Created{{Template: "Iou:Iou", ID: "cid"}}}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Resolve(Sel{Step: "s", Kind: KindCreated, Template: junk, N: 1}); err == nil { // err: must be unknown template; the value is discarded
			t.Fatal("Resolve of an unknown template succeeded")
		} else {
			checkErrShape(t, "Resolve template", err)
		}
	}
}

// TestMatchResolveCreatedErrMissingNExact checks that "missing #N" error
// expectations require an exact "selector: missing #N" match
// (matchCreated's out-of-range branch), that the helper still
// substring-matches the other three matchCreated classes (invalid
// selector, unknown template, and more than one package) on synthetic
// rows (not via Store.Resolve), and that requesting #12
// from a one-contract store produces "selector: missing #12" and never
// satisfies a "missing #1" expectation (issue #23).
//
// t is the Go test runner handle used to record assertion failures and
// stop on setup failure; it is never nil.
func TestMatchResolveCreatedErrMissingNExact(t *testing.T) {
	// cases is the fixed table of error-matching pins covering prefix
	// collisions (#12 vs #1, #20 vs #2), trailing text, wrong prefixes,
	// nil errors, and all four matchCreated classes. Format: non-empty
	// slice of test-row structs. It exists so one loop checks every pin.
	cases := []struct {
		// name identifies the pin in failure output. Format: non-empty
		// phrase, for example "missing #12 does not match missing #1". It
		// exists so failures pinpoint the exact case.
		name string
		// err is the candidate Go error passed to matchResolveCreatedErr
		// (for example "selector: missing #12"); nil simulates no error. It
		// exists as the actual error under test.
		err error
		// wantErr is the non-empty expectation passed to
		// matchResolveCreatedErr, such as "missing #1" or "unknown
		// template". It exists to test exact vs substring matching.
		wantErr string
		// want is the Go bool result matchResolveCreatedErr must return
		// (true only on a valid match); exists as the expected oracle.
		want bool
	}{
		{"exact missing #12 matches", errors.New("selector: missing #12"), "missing #12", true},
		{"missing #12 does not match missing #1", errors.New("selector: missing #12"), "missing #1", false},
		{"missing #20 does not match missing #2", errors.New("selector: missing #20"), "missing #2", false},
		{"missing #1 with trailing text fails", errors.New("selector: missing #1 extra"), "missing #1", false},
		{"missing #1 with wrong prefix fails", errors.New("other: missing #1"), "missing #1", false},
		{"exact missing #1 matches", errors.New("selector: missing #1"), "missing #1", true},
		{"invalid created selector matches", errors.New("selector: invalid created selector"), "invalid created selector", true},
		{"unknown template matches", errors.New(`selector: unknown template "Iou:Iou"`), "unknown template", true},
		{"more than one package matches", errors.New(`selector: short template "Main:Iou" matches more than one package`), "more than one package", true},
		{"nil error fails non-empty expectation", nil, "missing #1", false},
	}
	// The range index is discarded because tc.name identifies each row.
	// tc is the single expectation row from cases checked in this pass;
	// it supplies err, wantErr, and the expected match boolean.
	for _, tc := range cases {
		// got is matchResolveCreatedErr's Go bool decision for tc.err and
		// tc.wantErr; invariant: must equal tc.want so collisions fail.
		if got := matchResolveCreatedErr(tc.err, tc.wantErr); got != tc.want {
			t.Errorf("%s: matchResolveCreatedErr(%v, %q)=%v, want %v", tc.name, tc.err, tc.wantErr, got, tc.want)
		}
	}

	// s is a non-nil Store holding one Iou:Iou contract so resolving #12
	// enters matchCreated's missing-#N branch (N above the match count).
	s := NewStore()
	// err is Put's Go error (nil on success); non-nil aborts setup so the
	// store holds the single contract before Resolve runs.
	if err := s.Put("s", Outcome{Created: []Created{{Template: "Iou:Iou", ID: "cid-1"}}}); err != nil {
		t.Fatal(err)
	}
	// got is the contract id string returned by Resolve (empty on error).
	// err is Resolve's Go error for #12; must equal "selector: missing #12".
	got, err := s.Resolve(Sel{Step: "s", Kind: KindCreated, Template: "Iou:Iou", N: 12})
	// wantExact is the exact error string formatted by matchCreated's
	// out-of-range branch ("selector: missing #12"); pins exact
	// production text.
	wantExact := fmt.Sprintf("selector: missing #%d", 12)
	if got != "" || err == nil || err.Error() != wantExact {
		t.Fatalf("Resolve(#12)=%q err=%v, want empty id and %q", got, err, wantExact)
	}
	// wantClass is the classifier fragment for N=12, count=1,
	// ambiguous=false (must be "missing #12"); verifies classifier wiring.
	wantClass := classifyResolveCreatedError(12, 1, false)
	if wantClass != "missing #12" || !matchResolveCreatedErr(err, wantClass) {
		t.Fatalf("classifier=%q did not match Resolve(#12) err=%v", wantClass, err)
	}
	if matchResolveCreatedErr(err, "missing #1") {
		t.Fatalf("Resolve(#12) err=%v must not satisfy missing #1", err)
	}
}
