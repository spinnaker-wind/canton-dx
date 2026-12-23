// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Seeded generators and the parse/format property test, from a fixed seed
// so every run tries the same inputs.

package selector

import (
	"math/rand"
	"testing"
)

const (
	propSeed    int64 = 20261125                                               // any int64 PRNG seed; here the date 20261125, so runs are repeatable
	propIters         = 500                                                    // cases per property; fast under -race
	propLetters       = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz" // identifiers start with one
	propDigits        = "0123456789"                                           // the decimal digits
)

// newPropRand returns a generator seeded with propSeed, one per test.
func newPropRand() *rand.Rand { return rand.New(rand.NewSource(propSeed)) }

// propString returns n random bytes taken from alphabet.
func propString(r *rand.Rand, alphabet string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

// genWord returns a letter followed by 0 to limit-1 bytes from rest.
// limit must be at least 1.
func genWord(r *rand.Rand, rest string, limit int) string {
	return propString(r, propLetters, 1) + propString(r, rest, r.Intn(limit)) // 1 leading letter
}

// genStep returns a valid step id of 1 to 16 bytes (under MaxStepID, 128).
func genStep(r *rand.Rand) string { return genWord(r, propLetters+propDigits+"_-", 16) } // 16: ids up to 16 bytes

// genIdent returns a valid Daml identifier of 1 to 11 bytes.
func genIdent(r *rand.Rand) string { return genWord(r, propLetters+propDigits+"_", 11) } // 11: up to 11 bytes

// genPkgName returns a valid package name; a hex-only name like "cafe" is still a name, not a 64-character hex package id.
func genPkgName(r *rand.Rand) string {
	name := propString(r, propLetters, 1) + propString(r, propLetters+propDigits+"_", r.Intn(8))
	if r.Intn(2) == 0 { // half the names get one "-part" of 1 to 4 bytes
		name += "-" + propString(r, propLetters+propDigits, 1+r.Intn(4))
	}
	return name
}

// genTemplate returns a valid Module:Entity, optionally with a 64-hex id, a package name, or "#"+name.
func genTemplate(r *rand.Rand) string {
	tail := genIdent(r) + ":" + genIdent(r)
	if r.Intn(2) == 0 { // half get a dotted module
		tail = genIdent(r) + "." + tail
	}
	switch r.Intn(4) { // the four forms, equally often
	case 0:
		return tail
	case 1:
		return propString(r, "0123456789abcdef", 64) + ":" + tail // 64: canonical id length
	case 2:
		return genPkgName(r) + ":" + tail
	default:
		return "#" + genPkgName(r) + ":" + tail
	}
}

// genSel returns a valid selector: one in five is $step.result, the rest
// are $step.created[T] with N of 1, small, or up to 2^31-1.
func genSel(r *rand.Rand) Sel {
	if r.Intn(5) == 0 { // one in five
		return Sel{Step: genStep(r), Kind: KindResult}
	}
	n := []int{1, 1 + r.Intn(9), 1 + r.Intn(1<<31-1)}[r.Intn(3)] // n: 1, 1-9, or 1 to 2^31-1
	return Sel{Step: genStep(r), Kind: KindCreated, Template: genTemplate(r), N: n}
}

// TestPropertyParseFormatRoundTrip checks that formatSel then Parse gives
// the same Sel, that "#1" equals no index, that checkParseInvariants holds,
// and that Normalize of the template is valid and idempotent (Parse).
func TestPropertyParseFormatRoundTrip(t *testing.T) {
	r := newPropRand()
	for i := 0; i < propIters; i++ {
		want := genSel(r)
		text := formatSel(want)
		if got, err := Parse(text); err != nil || got != want {
			t.Fatalf("Parse(%q)=%+v err=%v, want %+v", text, got, err, want)
		}
		checkParseInvariants(t, text)
		if got, err := Parse(text + "#1"); want.N == 1 && (err != nil || got != want) {
			t.Fatalf("Parse(%q)=%+v err=%v, want %+v", text+"#1", got, err, want)
		}
		if norm := Normalize(want.Template); want.Kind == KindCreated && (Normalize(norm) != norm || !validTemplate(norm)) {
			t.Fatalf("Normalize(%q)=%q: not idempotent or not valid", want.Template, norm)
		}
	}
}
