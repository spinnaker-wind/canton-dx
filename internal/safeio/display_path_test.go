// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package safeio

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// TestDisplayPath pins the path text that appears in ReadFile and
// WriteFile errors. displayPath first drops the controls that
// sanitize.String removes, then rewrites a newline as the two
// characters backslash and "n", and a tab as backslash and "t". That
// matters because a wrapped *os.PathError or *os.LinkError prints its
// path fields without quotes, so a raw newline in a caller-supplied
// name could split one log line into two. Escaping rather than
// deleting keeps a name with a newline distinct from the same name
// without it. A carriage return, DEL, and invalid UTF-8 are dropped,
// not escaped, because sanitize.String already removes them. A
// literal backslash is left as is, so a name that already contains
// the two characters backslash and "n" displays the same as one that
// holds a real newline; neither spelling can split the line.
//
// t is the Go test harness used to report assertion failures for each
// table row.
func TestDisplayPath(t *testing.T) {
	// cases lists one input spelling per displayPath rule this test
	// pins: the two escapes, the three dropped forms, and the
	// accepted literal-backslash residual. It exists so a later
	// change to either step of the cleaning can fail on the exact
	// spelling that changed.
	cases := []struct {
		// name identifies the cleaning rule this row pins, so a
		// failure points at that rule rather than at a generic
		// input. Format: a short sentence such as "newline becomes
		// a visible backslash-n".
		name string
		// in is the raw path spelling fed to displayPath. Format: a
		// single path element or a short relative name that may
		// contain a newline, a tab, a carriage return, DEL, an
		// invalid UTF-8 byte, or a literal backslash, for example
		// the Go string "a\nb.json", which holds a real newline.
		// It exists so the row can name the exact bytes under test
		// without going through ReadFile or WriteFile.
		in string
		// want is the exact cleaned spelling displayPath must
		// return. Format: a single-line string with no raw
		// newline, tab, carriage return, or DEL, for example the
		// raw string `a\nb.json`, which holds a backslash and the
		// letter n. It exists so the test pins the full result,
		// not only the absence of a control byte.
		want string
	}{
		{
			name: "newline becomes a visible backslash-n",
			in:   "a\nb.json",
			want: `a\nb.json`,
		},
		{
			name: "tab becomes a visible backslash-t",
			in:   "a\tb.json",
			want: `a\tb.json`,
		},
		{
			name: "carriage return is dropped",
			in:   "a\rb.json",
			want: "ab.json",
		},
		{
			name: "DEL is dropped",
			in:   "a\x7fb.json",
			want: "ab.json",
		},
		{
			name: "invalid UTF-8 is dropped",
			in:   "a\xffb.json",
			want: "ab.json",
		},
		{
			name: "literal backslash-n is left as is",
			in:   `a\nb.json`,
			want: `a\nb.json`,
		},
	}

	// tc is one cleaning-rule row in the table. It carries the raw
	// input and the exact spelling the helper must return.
	for _, tc := range cases {
		// t is the subtest harness running this table row.
		t.Run(tc.name, func(t *testing.T) {
			// got is the cleaned path text displayPath returned
			// for this row's input. Format: a single-line string,
			// for example `a\nb.json`. It exists so the row can
			// compare the full spelling and then reject a raw
			// control that a typo in want might have missed.
			got := displayPath(tc.in)
			if got != tc.want {
				t.Errorf("displayPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if strings.ContainsAny(got, "\n\t\r\x7f") {
				t.Errorf("displayPath(%q) still holds a raw newline, tab, carriage return, or DEL: %q", tc.in, got)
			}
		})
	}
}

// TestReadFileErrorPathsSanitize sends a newline and a tab through a
// ReadFile operating-system error. Each row uses a missing leaf whose
// name holds one of those two runes, so checkPathSegments fails at
// Lstat with os.ErrNotExist and the wrapped *os.PathError Path would
// carry a raw line break or tab until cleanFSErr runs it through
// displayPath. This matters because that Path field is printed
// without quotes: a raw newline could forge a second log line, and a
// deleted one would make two different names display the same. The
// test also checks that an OS failure does not match ErrRefused, that
// the error text and the Path field stay on one line, and that the
// escaped name is visible both as PathError.Path and in the Lstat
// wrap's quoted path (for example `"miss\\ning.json"`), so that last
// check is not satisfied by the unquoted PathError text alone.
// Existing TestReadFileNotExist already covers a missing leaf and a
// CSI sequence; it does not send a newline or a tab.
//
// t is the Go test harness used to create a scratch directory and
// report assertion failures for each table row.
func TestReadFileErrorPathsSanitize(t *testing.T) {
	// rootDir is an empty scratch workspace root with no files in it.
	// Format: an absolute directory from t.TempDir, for example
	// "/tmp/TestReadFileErrorPathsSanitize123". It exists so each
	// row can Lstat a missing leaf under a real, trusted root.
	rootDir := t.TempDir()

	// cases lists one missing-leaf ReadFile error per rune that
	// displayPath escapes. It exists so a later change that stops
	// escaping the unquoted PathError path, or that starts treating
	// the miss as a refusal, or that stops running displayPath at
	// the Lstat %q site, fails on the exact row.
	cases := []struct {
		// name identifies the ReadFile error this row is meant to
		// hit, so a failure points at that spelling rather than
		// at a generic missing file. Format: a short sentence
		// such as "missing leaf with a newline escapes LF in the
		// text and Path".
		name string
		// relPath is the caller-supplied relative name under
		// rootDir. Format: a single path element that passes
		// every lexical check and holds either a newline or a
		// tab, for example the Go string "miss\ning.json". It
		// exists so Lstat is the error site and the unquoted
		// PathError path is forced to mention the raw rune
		// until it is escaped.
		relPath string
		// wantEscaped is the cleaned leaf that must appear as
		// PathError.Path and in the unquoted PathError text.
		// Format: the same name with the newline or tab rewritten
		// as the two visible escape characters, for example the
		// raw string `miss\ning.json`. It exists so the test
		// pins the escape, not only the absence of a raw control.
		wantEscaped string
		// wantQuoted is the Lstat wrap's %q operand as it appears
		// in the printed error text. Format: the escaped leaf
		// inside Go double quotes, with each backslash written
		// twice, for example the raw string `"miss\\ning.json"`.
		// It exists so the check is not satisfied by the unquoted
		// PathError part, which holds only one backslash; without
		// this, a change that stopped running displayPath at the
		// %q site would still pass, because %q of a raw newline
		// already writes a backslash and "n".
		wantQuoted string
	}{
		{
			name:        "missing leaf with a newline escapes LF in the text and Path",
			relPath:     "miss\ning.json",
			wantEscaped: `miss\ning.json`,
			wantQuoted:  `"miss\\ning.json"`,
		},
		{
			name:        "missing leaf with a tab escapes tab in the text and Path",
			relPath:     "miss\ting.json",
			wantEscaped: `miss\ting.json`,
			wantQuoted:  `"miss\\ting.json"`,
		},
	}

	// tc is one missing-leaf row in the table. It carries the raw
	// relative name and the escaped and quoted spellings that must
	// appear in the error.
	for _, tc := range cases {
		// t is the subtest harness running this table row.
		t.Run(tc.name, func(t *testing.T) {
			// data must be nil because the leaf is missing; it is
			// the byte slice ReadFile returns on success, so a
			// non-nil value would mean the missing leaf was read.
			// err is the ReadFile failure that must unwrap to
			// os.ErrNotExist, must not match ErrRefused, and
			// must not carry a raw newline or tab.
			data, err := ReadFile(rootDir, tc.relPath, 64)
			if data != nil {
				t.Fatalf("ReadFile(%q) data = %q, want nil", tc.relPath, data)
			}
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("ReadFile(%q) err = %v, want os.ErrNotExist", tc.relPath, err)
			}
			if errors.Is(err, ErrRefused) {
				t.Errorf("ReadFile(%q) err = %v, an OS failure must not match ErrRefused", tc.relPath, err)
			}
			// got is the printed error text inspected for a
			// leaked newline or tab, for the escaped leaf, and
			// for the Lstat wrap's quoted path. Format: the
			// safeio-prefixed wrap of the cleaned *os.PathError,
			// which also quotes the leaf with %q, so a backslash
			// in the name is written twice in that quoted part.
			got := err.Error()
			if strings.ContainsAny(got, "\n\t") {
				t.Errorf("error text leaked a raw newline or tab: %q", got)
			}
			if !strings.Contains(got, tc.wantEscaped) {
				t.Errorf("error text %q does not contain escaped leaf %q", got, tc.wantEscaped)
			}
			if !strings.Contains(got, tc.wantQuoted) {
				t.Errorf("error text %q does not contain quoted Lstat path %q", got, tc.wantQuoted)
			}
			// pe is the wrapped *os.PathError whose Path must
			// be the escaped leaf while Op and Err stay intact
			// for errors.As and errors.Is.
			var pe *os.PathError
			if !errors.As(err, &pe) {
				t.Fatalf("errors.As(*os.PathError) failed for %v", err)
			}
			if pe.Path != tc.wantEscaped {
				t.Errorf("PathError.Path = %q, want %q", pe.Path, tc.wantEscaped)
			}
			if strings.ContainsAny(pe.Path, "\n\t") {
				t.Errorf("PathError.Path leaked a raw newline or tab: %q", pe.Path)
			}
		})
	}
}
