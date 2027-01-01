// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package confine

// bpf_golden_version_test.go: makes TestBPFGolden independent of the Go
// patch version. Only the "# go: " header line is normalized, and only its
// patch number; every other byte of the listing is still compared exactly.

import (
	"regexp"
	"strings"
	"testing"
)

// goHeaderLine matches the golden header line that names the Go toolchain,
// capturing the "go<major>.<minor>" prefix and the patch number.
var goHeaderLine = regexp.MustCompile(`(?m)^# go: (go[0-9]+\.[0-9]+)\.[0-9]+$`)

// normalizeGoPatch rewrites the patch number of a well-formed "# go: goX.Y.Z"
// header line to "x". A line that does not have that exact form is left as
// it is, so a malformed or missing version line still fails the comparison.
// A different major or minor version still differs after normalization.
func normalizeGoPatch(s string) string {
	return goHeaderLine.ReplaceAllString(s, "# go: ${1}.x")
}

// sameGoMinor reports whether the golden text names a Go version with the
// same major and minor version as the running toolchain.
func sameGoMinor(golden, running string) bool {
	want := normalizeGoPatch("# go: " + running)
	for _, line := range strings.Split(golden, "\n") {
		if strings.HasPrefix(line, "# go: ") {
			return goHeaderLine.MatchString(line) && normalizeGoPatch(line) == want
		}
	}
	return false
}

func TestNormalizeGoPatchOnlyTouchesThePatchNumber(t *testing.T) {
	listing := "0001  0015 01 00 c000003e  jeq  #0xc000003e\n"
	a := "# go: go1.27.3\n" + listing
	b := "# go: go1.27.5\n" + listing
	if normalizeGoPatch(a) != normalizeGoPatch(b) {
		t.Errorf("patch versions of the same minor version differ after normalization")
	}
	if normalizeGoPatch("# go: go1.26.5\n") == normalizeGoPatch(b) || normalizeGoPatch("# go: go1.28.0\n") == normalizeGoPatch(b) {
		t.Errorf("a different minor version was normalized away")
	}
	changed := "# go: go1.27.5\n" + "0001  0015 01 00 c000003e  jeq  #0xc000003f\n"
	if normalizeGoPatch(changed) == normalizeGoPatch(b) {
		t.Errorf("a changed instruction was normalized away")
	}
	for _, bad := range []string{"# go: devel", "# go: go1.27", "# go: go1.27.5 extra", "x# go: go1.27.5"} {
		if normalizeGoPatch(bad) != bad {
			t.Errorf("malformed version line %q was rewritten", bad)
		}
	}
	if !sameGoMinor(a, "go1.27.5") || sameGoMinor("# go: go1.26.9\n", "go1.27.5") || sameGoMinor("# go: devel\n", "go1.27.5") || sameGoMinor(listing, "go1.27.5") {
		t.Errorf("sameGoMinor misclassified a header")
	}
}
