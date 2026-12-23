// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package junit

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

func goldenSuite() Suite {
	return Suite{
		Name: "corpus",
		Cases: []Case{
			{Classname: "C-02", Name: "rollback node", Outcome: exitcode.OutcomeInconclusive, Reason: "UNVERIFIED-SEMANTICS:C-08"},
			{Classname: "C-01", Name: "visible Alice", Outcome: exitcode.OutcomePass},
			{Classname: "C-01", Name: "not_visible Bob", Outcome: exitcode.OutcomeFail, Reason: "DERIVED-MISMATCH"},
			{Classname: "C-03", Name: "special <&\"]]>\x1b[31mANSI\x1b[0m", Outcome: exitcode.OutcomeFail, Reason: "msg <&\"]]>\x1b[31m"},
			{Classname: "C-04", Name: "blank fail", Outcome: exitcode.OutcomeFail},
			{Classname: "C-05", Name: "blank inconclusive", Outcome: exitcode.OutcomeInconclusive},
		},
	}
}

func TestWriteGolden(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, goldenSuite()); err != nil {
		t.Fatal(err)
	}
	got := buf.Bytes()
	path := filepath.Join("testdata", "suite.golden.xml")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("JUnit XML does not match golden (%s)\n got %q\nwant %q", path, got, want)
	}

	var buf2 bytes.Buffer
	if err := Write(&buf2, goldenSuite()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, buf2.Bytes()) {
		t.Errorf("two writes were not byte-identical")
	}
}

func TestWriteOrderIndependent(t *testing.T) {
	a := goldenSuite()
	b := goldenSuite()
	// Reverse the input order; output must still match.
	for i, j := 0, len(b.Cases)-1; i < j; i, j = i+1, j-1 {
		b.Cases[i], b.Cases[j] = b.Cases[j], b.Cases[i]
	}
	var outA, outB bytes.Buffer
	if err := Write(&outA, a); err != nil {
		t.Fatal(err)
	}
	if err := Write(&outB, b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(outA.Bytes(), outB.Bytes()) {
		t.Errorf("order changed the XML\nA:\n%s\nB:\n%s", outA.Bytes(), outB.Bytes())
	}
}

func TestWriteInconclusiveIsFailureNotSkipped(t *testing.T) {
	var buf bytes.Buffer
	suite := Suite{Name: "s", Cases: []Case{
		{Name: "open read", Classname: "C-04", Outcome: exitcode.OutcomeInconclusive, Reason: "INCOMPLETE-READ"},
	}}
	if err := Write(&buf, suite); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !strings.Contains(got, `<failure type="inconclusive" message="INCOMPLETE-READ">`) {
		t.Errorf("missing inconclusive failure element:\n%s", got)
	}
	if strings.Contains(got, "skipped") {
		t.Errorf("output contains %q:\n%s", "skipped", got)
	}
	if strings.Contains(got, "timestamp") || strings.Contains(got, "time=") || strings.Contains(got, "duration") {
		t.Errorf("output has timing fields:\n%s", got)
	}
}

func TestWriteEscapesAndStripsANSI(t *testing.T) {
	var buf bytes.Buffer
	suite := Suite{Name: "n", Cases: []Case{
		{Name: `<&"]]>` + "\x1b[31mX\x1b[0m", Classname: "c", Outcome: exitcode.OutcomeFail, Reason: `<&"]]>` + "\x1b[1m"},
	}}
	if err := Write(&buf, suite); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if strings.Contains(got, "\x1b") {
		t.Errorf("ANSI escape leaked into XML: %q", got)
	}
	if !strings.Contains(got, "X") {
		t.Errorf("stripped name lost non-ANSI text:\n%s", got)
	}
	if strings.Contains(got, "<&") && !strings.Contains(got, "&lt;") {
		t.Errorf("raw <& not escaped:\n%s", got)
	}
	if !strings.Contains(got, "&lt;") || !strings.Contains(got, "&amp;") {
		t.Errorf("expected XML escaping of < and &:\n%s", got)
	}
	if !strings.Contains(got, "]]>") && !strings.Contains(got, "]]&gt;") {
		// ]]> in an attribute is safe as-is; accept either raw or escaped '>'
		t.Errorf("missing ]]> sequence (raw or escaped):\n%s", got)
	}
}

func TestWriteCounts(t *testing.T) {
	var buf bytes.Buffer
	suite := Suite{Name: "counts", Cases: []Case{
		{Name: "a", Outcome: exitcode.OutcomePass},
		{Name: "b", Outcome: exitcode.OutcomeFail, Reason: "x"},
		{Name: "c", Outcome: exitcode.OutcomeInconclusive, Reason: "y"},
		{Name: "d", Outcome: exitcode.OutcomePass},
	}}
	if err := Write(&buf, suite); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !strings.Contains(got, `tests="4"`) {
		t.Errorf("tests count: %s", got)
	}
	if !strings.Contains(got, `failures="2"`) {
		t.Errorf("failures should be fail+inconclusive=2:\n%s", got)
	}
	// tests = pass + failures = 2 + 2
	if strings.Count(got, "<testcase") != 4 {
		t.Errorf("testcase count:\n%s", got)
	}
	if strings.Count(got, "<failure") != 2 {
		t.Errorf("failure element count:\n%s", got)
	}
}

func TestWriteDefaultSuiteName(t *testing.T) {
	if SuiteName != "cdx" {
		t.Fatalf("SuiteName %q, want cdx so it does not collide with dpm trace test", SuiteName)
	}
	var buf bytes.Buffer
	if err := Write(&buf, Suite{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `name="cdx"`) {
		t.Fatalf("empty Suite name not defaulted to cdx:\n%s", buf.String())
	}
}

func TestWriteEmptySuite(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, Suite{Name: "empty"}); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !strings.Contains(got, `tests="0"`) || !strings.Contains(got, `failures="0"`) {
		t.Errorf("empty suite counts:\n%s", got)
	}
	if strings.Contains(got, "skipped") {
		t.Errorf("empty suite contains skipped:\n%s", got)
	}
}

func TestWriteUnknownOutcome(t *testing.T) {
	err := Write(&bytes.Buffer{}, Suite{Cases: []Case{{Name: "x", Outcome: "maybe"}}})
	if err == nil {
		t.Fatal("expected error for unrecognized outcome")
	}
}

func TestWriteSanitizesControls(t *testing.T) {
	cases := []struct {
		name  string
		field string
	}{
		{name: "CSI private", field: "pre\x1b[>csuf"},
		{name: "CSI intermediate", field: "pre\x1b[1 qsuf"},
		{name: "OSC ST", field: "pre\x1b]8;;http://evil\x1b\\suf"},
		{name: "C1 CSI U+009B", field: "pre\u009b31msuf"},
		{name: "DEL and C0", field: "pre\x00\x07\x7fsuf"},
		{name: "bidi", field: "pre\u202E\u200E\u061C\u2066suf"},
		{name: "U+FFFD", field: "pre\uFFFDsuf"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			suite := Suite{Name: tc.field, Cases: []Case{
				{Name: tc.field, Classname: tc.field, Outcome: exitcode.OutcomeFail, Reason: tc.field},
			}}
			if err := Write(&buf, suite); err != nil {
				t.Fatal(err)
			}
			got := buf.String()
			if strings.ContainsRune(got, 0x1b) {
				t.Errorf("ESC remains: %q", got)
			}
			if strings.ContainsRune(got, 0x9b) {
				t.Errorf("U+009B remains: %q", got)
			}
			if strings.ContainsRune(got, '\uFFFD') {
				t.Errorf("U+FFFD remains: %q", got)
			}
			if !strings.Contains(got, "pre") || !strings.Contains(got, "suf") {
				t.Errorf("lost surrounding text:\n%s", got)
			}
			if !utf8.ValidString(got) {
				t.Errorf("invalid UTF-8")
			}
		})
	}
}

func TestWriteCaps(t *testing.T) {
	t.Run("too many cases", func(t *testing.T) {
		suite := Suite{Name: "s", Cases: make([]Case, MaxCases+1)}
		for i := range suite.Cases {
			suite.Cases[i] = Case{Name: "c", Outcome: exitcode.OutcomePass}
		}
		err := Write(&bytes.Buffer{}, suite)
		if !errors.Is(err, safeio.ErrTooLarge) {
			t.Errorf("got %v, want ErrTooLarge", err)
		}
	})
	t.Run("field too long", func(t *testing.T) {
		long := strings.Repeat("a", MaxFieldBytes+1)
		err := Write(&bytes.Buffer{}, Suite{Name: long})
		if !errors.Is(err, safeio.ErrTooLarge) {
			t.Errorf("name: got %v, want ErrTooLarge", err)
		}
		err = Write(&bytes.Buffer{}, Suite{Cases: []Case{{Name: long, Outcome: exitcode.OutcomePass}}})
		if !errors.Is(err, safeio.ErrTooLarge) {
			t.Errorf("case: got %v, want ErrTooLarge", err)
		}
	})
}

func TestWriteFileOKAndRefusals(t *testing.T) {
	dir := t.TempDir()
	okPath := filepath.Join(dir, "out.xml")
	if err := WriteFile(okPath, goldenSuite()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(okPath)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "suite.golden.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("WriteFile bytes do not match golden")
	}
	st, err := os.Lstat(okPath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %04o, want 0600", st.Mode().Perm())
	}

	outside := t.TempDir()
	target := filepath.Join(outside, "secret.xml")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "link.xml")); err != nil {
		t.Fatal(err)
	}

	refusals := []struct {
		name string
		path string
	}{
		{name: "dotdot", path: dir + "/../out.xml"},
		{name: "symlink", path: filepath.Join(dir, "link.xml")},
		{name: "empty", path: ""},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			err := WriteFile(tc.path, goldenSuite())
			if !errors.Is(err, safeio.ErrRefused) {
				t.Errorf("WriteFile(%q) = %v, want ErrRefused", tc.path, err)
			}
		})
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Errorf("symlink target mutated: %q", got)
	}
}

func TestWriteStripsNoncharactersNoFFFD(t *testing.T) {
	field := "pre" + "\u200B\u200C\u200D\u2060\uFEFF" + "\u2028\u2029" + "\uFDD0\uFFFE" + string(rune(0xE0061)) + string(rune(0x1FFFE)) + "suf"
	var buf bytes.Buffer
	suite := Suite{Name: field, Cases: []Case{
		{Name: field, Classname: field, Outcome: exitcode.OutcomeFail, Reason: field},
	}}
	if err := Write(&buf, suite); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if strings.ContainsRune(got, '\uFFFD') {
		t.Errorf("U+FFFD emitted: %q", got)
	}
	if strings.ContainsRune(got, '\uFFFE') || strings.ContainsRune(got, '\u200B') || strings.ContainsRune(got, '\u2028') {
		t.Errorf("stripped rune remains: %q", got)
	}
	if !strings.Contains(got, "pre") || !strings.Contains(got, "suf") {
		t.Errorf("lost surrounding text:\n%s", got)
	}
	if !utf8.ValidString(got) {
		t.Errorf("invalid UTF-8")
	}
}

func TestWritePreserveOrder(t *testing.T) {
	suite := Suite{
		Name:          "order",
		PreserveOrder: true,
		Cases: []Case{
			{Name: "zebra", Classname: "S", Outcome: exitcode.OutcomePass},
			{Name: "alpha", Classname: "S", Outcome: exitcode.OutcomePass},
		},
	}
	var buf bytes.Buffer
	if err := Write(&buf, suite); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	zi := strings.Index(out, `name="zebra"`)
	ai := strings.Index(out, `name="alpha"`)
	if zi < 0 || ai < 0 || zi > ai {
		t.Fatalf("expected zebra before alpha in\n%s", out)
	}
	// Default (PreserveOrder false) still sorts, so alpha comes first.
	suite.PreserveOrder = false
	buf.Reset()
	if err := Write(&buf, suite); err != nil {
		t.Fatal(err)
	}
	out = buf.String()
	zi = strings.Index(out, `name="zebra"`)
	ai = strings.Index(out, `name="alpha"`)
	if zi < 0 || ai < 0 || ai > zi {
		t.Fatalf("expected alpha before zebra when sorted in\n%s", out)
	}
}
