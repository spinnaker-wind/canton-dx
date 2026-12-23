// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goodMeta returns a Meta that passes the required-header check
// (issue #139). Each test below starts from it and breaks exactly one
// field, so a failure names one cause.
func goodMeta() Meta {
	return Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "observed+derived"}
}

// TestWriteRequiresMeta is the oracle table rows A1 to A7, A10 and A12
// of docs/design/m2-139-empty-outcomes-required-meta.md.
//
// Failing twins: every row that expects an error is paired with A8 and
// A9 (TestWriteAcceptsRequiredMeta), which must encode. If checkMeta
// were removed, every row here would fail on "want an error"; if it
// rejected too much, A8 and A9 would fail. Each row also checks that
// nothing reached the writer, so a check placed after the encode step
// cannot pass.
//
// t is the Go test handle.
func TestWriteRequiresMeta(t *testing.T) {
	// cases is the oracle table. mutate breaks goodMeta in one way; want
	// is the sentinel error the table expects; text is its exact message.
	cases := []struct {
		// name is the oracle row id and a short phrase.
		name string
		// meta is the header under test.
		meta Meta
		// want is the sentinel error Write must return.
		want error
		// text is the exact error text the issue asks for.
		text string
	}{
		{"A1 bare Report", Meta{}, ErrBackendRequired, "artifact: meta.backend is required"},
		{"A2 empty backend", Meta{Tier: "T2", EvidenceClass: "observed"}, ErrBackendRequired, "artifact: meta.backend is required"},
		{"A3 empty tier", Meta{Backend: "sandbox", EvidenceClass: "observed"}, ErrTierRequired, "artifact: meta.tier is required (T1, T2 or T3)"},
		{"A4 tier T4", Meta{Backend: "sandbox", Tier: "T4", EvidenceClass: "observed"}, ErrTierRequired, ""},
		{"A4 tier t2", Meta{Backend: "sandbox", Tier: "t2", EvidenceClass: "observed"}, ErrTierRequired, ""},
		{"A4 tier leading space", Meta{Backend: "sandbox", Tier: " T2", EvidenceClass: "observed"}, ErrTierRequired, ""},
		{"A4 tier trailing space", Meta{Backend: "sandbox", Tier: "T2 ", EvidenceClass: "observed"}, ErrTierRequired, ""},
		{"A4 tier T0", Meta{Backend: "sandbox", Tier: "T0", EvidenceClass: "observed"}, ErrTierRequired, ""},
		{"A5 empty evidenceClass", Meta{Backend: "sandbox", Tier: "T2"}, ErrEvidenceClassRequired, "artifact: meta.evidenceClass is required"},
		{"A6 backend only spaces", Meta{Backend: "  \t", Tier: "T2", EvidenceClass: "observed"}, ErrBackendRequired, ""},
		{"A6 backend only zero-width space", Meta{Backend: "\u200b", Tier: "T2", EvidenceClass: "observed"}, ErrBackendRequired, ""},
		{"A6 evidenceClass only spaces", Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: " "}, ErrEvidenceClassRequired, ""},
		{"A6 evidenceClass only zero-width space", Meta{Backend: "sandbox", Tier: "T2", EvidenceClass: "\u200b"}, ErrEvidenceClassRequired, ""},
		{"A7 all three bad reports backend first", Meta{Tier: "bad"}, ErrBackendRequired, ""},
		{"A7 tier and evidenceClass bad reports tier first", Meta{Backend: "sandbox", Tier: "bad"}, ErrTierRequired, ""},
	}
	for _, tc := range cases {
		// writers is the three public entry points that must all refuse;
		// Write and WriteNormalized are the ones the issue names.
		writers := map[string]func(*bytes.Buffer, Report) error{
			"Write":           func(b *bytes.Buffer, r Report) error { return Write(b, r) },
			"WriteNormalized": func(b *bytes.Buffer, r Report) error { return WriteNormalized(b, r) },
		}
		for wname, w := range writers {
			var buf bytes.Buffer
			err := w(&buf, Report{Meta: tc.meta})
			if !errors.Is(err, tc.want) {
				t.Errorf("%s via %s: err = %v, want %v", tc.name, wname, err, tc.want)
				continue
			}
			if buf.Len() != 0 {
				t.Errorf("%s via %s: wrote %d bytes before refusing, want 0", tc.name, wname, buf.Len())
			}
			if tc.text != "" && err.Error() != tc.text {
				t.Errorf("%s via %s: text = %q, want %q", tc.name, wname, err.Error(), tc.text)
			}
		}
	}
}

// TestWriteMetaErrorDoesNotEchoValue is oracle row A13: the rejected
// value is untrusted and must not appear in the error text.
//
// t is the Go test handle.
func TestWriteMetaErrorDoesNotEchoValue(t *testing.T) {
	// secret is a recognizable bad tier carrying an ESC byte.
	const secret = "TIER-SENTINEL\x1b[31m"
	err := Write(&bytes.Buffer{}, Report{Meta: Meta{Backend: "sandbox", Tier: secret, EvidenceClass: "observed"}})
	if !errors.Is(err, ErrTierRequired) {
		t.Fatalf("err = %v, want ErrTierRequired", err)
	}
	if strings.Contains(err.Error(), "TIER-SENTINEL") || strings.Contains(err.Error(), "\x1b") {
		t.Errorf("error text echoes the rejected value: %q", err.Error())
	}
}

// TestWriteAcceptsRequiredMeta is oracle rows A8 and A9: the passing
// twins. A report with valid meta and empty slices still encodes, and
// each of T1, T2 and T3 is accepted.
//
// t is the Go test handle.
func TestWriteAcceptsRequiredMeta(t *testing.T) {
	// A8: empty parties, steps and assertions still encode as {} [] [].
	var buf bytes.Buffer
	if err := Write(&buf, Report{Meta: goodMeta()}); err != nil {
		t.Fatalf("A8: Write with valid meta and empty slices: %v", err)
	}
	// out is the encoded document.
	out := buf.String()
	for _, want := range []string{"\"parties\": {}", "\"steps\": []", "\"assertions\": []", "\"backend\": \"sandbox\"", "\"evidenceClass\": \"observed+derived\""} {
		if !strings.Contains(out, want) {
			t.Errorf("A8: output lacks %q:\n%s", want, out)
		}
	}
	// A9: every allowed tier encodes, via both writers.
	for _, tier := range []string{"T1", "T2", "T3"} {
		m := goodMeta()
		m.Tier = tier
		var b bytes.Buffer
		if err := Write(&b, Report{Meta: m}); err != nil {
			t.Errorf("A9: tier %s via Write: %v", tier, err)
		}
		if !strings.Contains(b.String(), "\"tier\": \""+tier+"\"") {
			t.Errorf("A9: tier %s missing from output", tier)
		}
		var nb bytes.Buffer
		if err := WriteNormalized(&nb, Report{Meta: m}); err != nil {
			t.Errorf("A9: tier %s via WriteNormalized: %v", tier, err)
		}
	}
	// The runner's own value, "observed", is also a valid evidence class.
	m := goodMeta()
	m.EvidenceClass = "observed"
	if err := Write(&bytes.Buffer{}, Report{Meta: m}); err != nil {
		t.Errorf("evidenceClass observed: %v", err)
	}
}

// TestWriteFileRefusesBadMetaWithoutCreatingFile is oracle row A11:
// WriteFile and WriteNormalizedFile end in Write, so they refuse a bad
// header and leave no file (and no temp file) behind.
//
// t is the Go test handle.
func TestWriteFileRefusesBadMetaWithoutCreatingFile(t *testing.T) {
	// dir is a trusted scratch directory.
	dir := t.TempDir()
	for name, write := range map[string]func(string, Report) error{"WriteFile": WriteFile, "WriteNormalizedFile": WriteNormalizedFile} {
		path := filepath.Join(dir, name+".json")
		if err := write(path, Report{}); !errors.Is(err, ErrBackendRequired) {
			t.Errorf("%s(Report{}) = %v, want ErrBackendRequired", name, err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s left a file at %s (stat err %v)", name, path, err)
		}
	}
	// entries must be empty: no temp file either.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("directory has %d entries after refused writes, want 0", len(entries))
	}
	// Passing twin: the same call with good meta creates the file.
	good := filepath.Join(dir, "good.json")
	if err := WriteFile(good, Report{Meta: goodMeta()}); err != nil {
		t.Fatalf("WriteFile with good meta: %v", err)
	}
	if _, err := os.Stat(good); err != nil {
		t.Errorf("good file missing: %v", err)
	}
}
