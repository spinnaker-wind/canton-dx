// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package junit

import (
	"bytes"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// TestPreserveOrderVsSorted verifies [Write] with PreserveOrder true vs
// false across classnames, names, and ties, plus caller slice immutability
// ("Table-driven test" pattern).
//
// t is the Go test handle used to report order, Extensible Markup
// Language (XML) decode, or slice-mutation errors.
func TestPreserveOrderVsSorted(t *testing.T) {
	// cases defines ordering scenarios for PreserveOrder true and false.
	cases := []struct {
		// name describes the ordering invariant under test.
		name string
		// preserve controls Suite.PreserveOrder for this row.
		preserve bool
		// in holds the input Case slice passed to Write.
		in []Case
		// wantKeys lists expected "<classname>/<name>/<reason>" in XML order.
		wantKeys []string
	}{
		{name: "PreserveOrder true keeps class and name order", preserve: true, in: []Case{{Classname: "C-03", Name: "s3", Outcome: exitcode.OutcomePass}, {Classname: "C-01", Name: "zeta", Outcome: exitcode.OutcomePass}, {Classname: "C-01", Name: "alpha", Outcome: exitcode.OutcomeFail, Reason: "r1"}}, wantKeys: []string{"C-03/s3/", "C-01/zeta/", "C-01/alpha/r1"}},
		{name: "PreserveOrder false sorts by classname then name", preserve: false, in: []Case{{Classname: "C-03", Name: "s3", Outcome: exitcode.OutcomePass}, {Classname: "C-01", Name: "zeta", Outcome: exitcode.OutcomePass}, {Classname: "C-01", Name: "alpha", Outcome: exitcode.OutcomeFail, Reason: "r1"}}, wantKeys: []string{"C-01/alpha/r1", "C-01/zeta/", "C-03/s3/"}},
		{name: "equal classname and name keep stable tie order", preserve: false, in: []Case{{Classname: "S", Name: "dup", Outcome: exitcode.OutcomeFail, Reason: "first"}, {Classname: "S", Name: "dup", Outcome: exitcode.OutcomeInconclusive, Reason: "second"}}, wantKeys: []string{"S/dup/first", "S/dup/second"}},
	}
	// err captures Write or xml.Unmarshal errors for the current row.
	var err error
	// Index unused because each row carries a sentence name; tc is the row.
	for _, tc := range cases {
		// suite is the Suite built for this row; before guards immutability.
		suite := Suite{Name: "order", PreserveOrder: tc.preserve, Cases: slices.Clone(tc.in)}
		// before snapshots suite.Cases before Write runs.
		before := slices.Clone(suite.Cases)
		// buf receives the encoded JUnit XML document from Write.
		var buf bytes.Buffer
		if err = Write(&buf, suite); err != nil || !slices.Equal(suite.Cases, before) {
			t.Fatalf("%s: Write err=%v mutated=%v", tc.name, err, !slices.Equal(suite.Cases, before))
		}
		// decoded holds the parsed XML testsuite to verify emitted order.
		var decoded testsuite
		if err = xml.Unmarshal(buf.Bytes(), &decoded); err != nil || len(decoded.Cases) != len(tc.wantKeys) {
			t.Fatalf("%s: decode len=%d err=%v", tc.name, len(decoded.Cases), err)
		}
		// i is emitted case index; gotCase is decoded testcase element.
		for i, gotCase := range decoded.Cases {
			// msg holds failure message attribute or "" for passes.
			msg := ""
			if gotCase.Failure != nil {
				msg = gotCase.Failure.Message
			}
			// gotKey formats decoded fields to compare with tc.wantKeys[i].
			if gotKey := gotCase.Classname + "/" + gotCase.Name + "/" + msg; gotKey != tc.wantKeys[i] {
				t.Errorf("%s: case[%d] = %q, want %q", tc.name, i, gotKey, tc.wantKeys[i])
			}
		}
	}
}

// TestFieldAndWriteCapsValidUTF8AndXML pins the four fail-closed size-cap
// cases in checkCaps and Write using the "Table-driven test" and
// "Fail closed" patterns:
// (a) exactly [MaxFieldBytes] with multi-byte Unicode Transformation
// Format - 8-bit (UTF-8) runes and XML-special characters succeeds and
// yields valid UTF-8 that encoding/xml parses back; (b) [MaxFieldBytes]+1,
// (c) [MaxCases]+1, and (d) an encoded size over [MaxWriteBytes] each
// return [safeio.ErrTooLarge] with zero bytes written. The writer rejects
// over-cap input; it does not truncate.
//
// t is the Go test handle used to report cap, UTF-8, or XML errors.
func TestFieldAndWriteCapsValidUTF8AndXML(t *testing.T) {
	// exactName is 8192 bytes (MaxFieldBytes) of 2-byte UTF-8 "é" runes.
	exactName := strings.Repeat("é", MaxFieldBytes/2)
	// exactReason pads XML specials and 3-byte UTF-8 "€" (10 bytes) to MaxFieldBytes.
	exactReason := `<&">]]>€` + strings.Repeat("a", MaxFieldBytes-10)
	// overUTF8 is 8193 bytes (MaxFieldBytes + 1) to trigger the field cap in checkCaps.
	overUTF8 := exactName + "x"
	// manyCases holds 1100 cases (< MaxCases) whose XML exceeds MaxWriteBytes (8 MiB) in Write.
	manyCases := slices.Repeat([]Case{{Classname: "C", Name: "n", Outcome: exitcode.OutcomeFail, Reason: strings.Repeat("r", MaxFieldBytes)}}, 1100)
	// overCases holds MaxCases+1 (10001) short passing cases so
	// checkCaps fails the case-count cap without also exceeding
	// MaxWriteBytes.
	overCases := slices.Repeat([]Case{{Classname: "C", Name: "n", Outcome: exitcode.OutcomePass}}, MaxCases+1)
	// cases covers at-cap valid encoding and over-cap ErrTooLarge rejection.
	cases := []struct {
		// name describes the cap boundary case being verified.
		name string
		// suite is the Suite input passed to Write.
		suite Suite
		// wantTooLarge is true when Write must fail with safeio.ErrTooLarge.
		wantTooLarge bool
		// wantText is expected Name (pass) or Failure.Message (fail) on success.
		wantText string
	}{
		{name: "at-cap UTF-8 Case.Name writes valid UTF-8 and XML", suite: Suite{Name: "s", Cases: []Case{{Classname: "C", Name: exactName, Outcome: exitcode.OutcomePass}}}, wantText: exactName},
		{name: "at-cap XML-escaped UTF-8 Case.Reason writes valid UTF-8 and XML", suite: Suite{Name: "s", Cases: []Case{{Classname: "C", Name: "n", Outcome: exitcode.OutcomeFail, Reason: exactReason}}}, wantText: exactReason},
		{name: "over-cap UTF-8 Case.Name rejects with ErrTooLarge", suite: Suite{Name: "s", Cases: []Case{{Classname: "C", Name: overUTF8, Outcome: exitcode.OutcomePass}}}, wantTooLarge: true},
		{name: "over-cap UTF-8 Case.Reason rejects with ErrTooLarge", suite: Suite{Name: "s", Cases: []Case{{Classname: "C", Name: "n", Outcome: exitcode.OutcomeFail, Reason: overUTF8}}}, wantTooLarge: true},
		{name: "over-cap Case.Classname rejects with ErrTooLarge", suite: Suite{Name: "s", Cases: []Case{{Classname: overUTF8, Name: "n", Outcome: exitcode.OutcomePass}}}, wantTooLarge: true},
		{name: "over-cap Suite.Name rejects with ErrTooLarge", suite: Suite{Name: overUTF8}, wantTooLarge: true},
		{name: "MaxCases+1 rejects with ErrTooLarge and 0 bytes", suite: Suite{Name: "s", Cases: overCases}, wantTooLarge: true},
		{name: "encoded suite over MaxWriteBytes rejects with ErrTooLarge", suite: Suite{Name: "s", Cases: manyCases}, wantTooLarge: true},
	}
	// err captures Write or xml.Unmarshal errors for the current row.
	var err error
	// Index unused because each row carries a sentence name; tc is the row.
	for _, tc := range cases {
		// buf collects written bytes to assert 0-byte output on ErrTooLarge.
		var buf bytes.Buffer
		if err = Write(&buf, tc.suite); tc.wantTooLarge {
			if !errors.Is(err, safeio.ErrTooLarge) || buf.Len() != 0 {
				t.Errorf("%s: err=%v len=%d, want ErrTooLarge and 0", tc.name, err, buf.Len())
			}
			continue
		}
		if err != nil || !utf8.Valid(buf.Bytes()) {
			t.Fatalf("%s: err=%v validUTF8=%v", tc.name, err, utf8.Valid(buf.Bytes()))
		}
		// decoded verifies XML tags balance and fields round-trip cleanly.
		var decoded testsuite
		if err = xml.Unmarshal(buf.Bytes(), &decoded); err != nil || len(decoded.Cases) != 1 {
			t.Fatalf("%s: decode failed len=%d err=%v", tc.name, len(decoded.Cases), err)
		}
		// gotText is decoded Failure.Message for failed cases, else decoded Name.
		gotText := decoded.Cases[0].Name
		if decoded.Cases[0].Failure != nil {
			gotText = decoded.Cases[0].Failure.Message
		}
		if gotText != tc.wantText {
			t.Errorf("%s: decoded text mismatch", tc.name)
		}
	}
}

// TestWriteFileSymlinkRefusals checks [WriteFile] refuses symlink leaves
// (inside, outside, dangling, directory) with [safeio.ErrRefused] without
// creating or altering targets ("Table-driven test" and "Root-relative
// safe file access" patterns).
//
// t is the Go test handle used to allocate temp dirs and report failures.
func TestWriteFileSymlinkRefusals(t *testing.T) {
	// dir holds symlink leaves inside the tested output directory.
	dir := t.TempDir()
	// outside holds an out-of-root target file to verify escape refusal.
	outside := t.TempDir()
	// insideTarget is a pre-existing file inside dir that must stay untouched.
	insideTarget := filepath.Join(dir, "inside.xml")
	// outsideTarget is a pre-existing file outside dir that must stay untouched.
	outsideTarget := filepath.Join(outside, "outside.xml")
	// danglingTarget is a nonexistent path targeted by a broken symlink.
	danglingTarget := filepath.Join(dir, "missing.xml")
	// subDir is an existing directory targeted by a symlink leaf.
	subDir := filepath.Join(dir, "subdir")
	// err holds setup, WriteFile, or verification errors across steps.
	var err error
	// path is each pre-existing regular target file created before symlink tests.
	for _, path := range []string{insideTarget, outsideTarget} {
		if err = os.WriteFile(path, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// suite is the minimal valid Suite passed to WriteFile on every check.
	suite := Suite{Name: "s", Cases: []Case{{Classname: "C", Name: "n", Outcome: exitcode.OutcomePass}}}
	// cases maps each symlink kind to its target and symlink leaf path.
	cases := []struct {
		// name describes the symlink kind under test.
		name string
		// target is the filesystem path referenced by the symlink.
		target string
		// linkPath is the symlink destination passed to WriteFile.
		linkPath string
	}{
		{name: "symlink inside dir", target: insideTarget, linkPath: filepath.Join(dir, "link-inside.xml")},
		{name: "symlink outside dir", target: outsideTarget, linkPath: filepath.Join(dir, "link-outside.xml")},
		{name: "dangling symlink", target: danglingTarget, linkPath: filepath.Join(dir, "link-dangling.xml")},
		{name: "symlink to directory", target: subDir, linkPath: filepath.Join(dir, "link-dir.xml")},
	}
	// Index is unused because each row carries a sentence name; tc is the row.
	for _, tc := range cases {
		if err = os.Symlink(tc.target, tc.linkPath); err != nil {
			t.Fatal(err)
		}
		if err = WriteFile(tc.linkPath, suite); !errors.Is(err, safeio.ErrRefused) {
			t.Errorf("%s: WriteFile(%q) = %v, want safeio.ErrRefused", tc.name, tc.linkPath, err)
		}
	}
	// got reads back each pre-existing target file to confirm no mutation.
	var got []byte
	// targetPath is each pre-existing regular target verified after refusals.
	for _, targetPath := range []string{insideTarget, outsideTarget} {
		if got, err = os.ReadFile(targetPath); err != nil || string(got) != "keep" {
			t.Errorf("target %s altered: got=%q err=%v", targetPath, got, err)
		}
	}
	// Discard FileInfo with _; only os.ErrNotExist matters for danglingTarget.
	if _, err = os.Lstat(danglingTarget); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dangling target exists or failed lstat: %v", err)
	}
}
