// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// withTeardown returns rawReport(run) with the run-level teardown code
// set to code.
func withTeardown(run, code string) Report {
	r := rawReport(run)
	r.Teardown = code
	return r
}

// TestTeardownOmittedWhenEmpty checks the field is left out of both
// views when teardown succeeded, so a report without a teardown failure
// keeps the bytes it had before the field existed (the existing
// normalized golden, TestWriteNormalizedGoldenAndStable, pins them).
func TestTeardownOmittedWhenEmpty(t *testing.T) {
	for name, write := range map[string]func(*bytes.Buffer, Report) error{
		"raw":        func(b *bytes.Buffer, r Report) error { return Write(b, r) },
		"normalized": func(b *bytes.Buffer, r Report) error { return WriteNormalized(b, r) },
	} {
		var buf bytes.Buffer
		if err := write(&buf, rawReport("runA")); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(buf.String(), "teardown") {
			t.Errorf("%s view mentions teardown without a code:\n%s", name, buf.String())
		}
	}
}

// TestTeardownGolden checks a report with a teardown code: the
// normalized view equals the checked-in golden, the field sits between
// sensitivity and meta, the code survives normalization, and two runs
// with different ids stay byte-identical.
func TestTeardownGolden(t *testing.T) {
	var a, b bytes.Buffer
	if err := WriteNormalized(&a, withTeardown("runA", TeardownLoopbackViolation)); err != nil {
		t.Fatal(err)
	}
	if err := WriteNormalized(&b, withTeardown("runB", TeardownLoopbackViolation)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatalf("normalized teardown report differed across runs\nA:\n%s\nB:\n%s", a.Bytes(), b.Bytes())
	}
	path := filepath.Join("testdata", "report-teardown.normalized.golden.json")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if !bytes.Equal(a.Bytes(), want) {
		t.Errorf("normalized JSON does not match golden (%s)\n got %s\nwant %s", path, a.Bytes(), want)
	}
	got := a.String()
	iSens, iTear, iMeta := strings.Index(got, `"sensitivity"`), strings.Index(got, `"teardown": "LOOPBACK-VIOLATION"`), strings.Index(got, `"meta"`)
	if iSens < 0 || iTear < iSens || iMeta < iTear {
		t.Errorf("teardown is not between sensitivity and meta:\n%s", got)
	}
	// The raw view keeps it too.
	var raw bytes.Buffer
	if err := Write(&raw, withTeardown("runA", TeardownLoopbackViolation)); err != nil || !strings.Contains(raw.String(), `"teardown": "LOOPBACK-VIOLATION"`) {
		t.Errorf("raw view lost the teardown code (err %v):\n%s", err, raw.String())
	}
}

// TestTeardownRejectsUnknownCode checks the closed set: any value that
// is not in TeardownCodes, including free text and a near miss, is
// refused by Write, WriteNormalized and Normalize with
// ErrTeardownCode, and nothing is written.
func TestTeardownRejectsUnknownCode(t *testing.T) {
	for _, code := range []string{"loopback-violation", "LOOPBACK-VIOLATION ", "sandbox exploded\x1b[31m", "OTHER"} {
		r := withTeardown("runA", code)
		var buf bytes.Buffer
		if err := Write(&buf, r); !errors.Is(err, ErrTeardownCode) || buf.Len() != 0 {
			t.Errorf("Write(%q): err %v, %d bytes written; want ErrTeardownCode and none", code, err, buf.Len())
		}
		if err := WriteNormalized(&buf, r); !errors.Is(err, ErrTeardownCode) || buf.Len() != 0 {
			t.Errorf("WriteNormalized(%q): err %v, %d bytes written; want ErrTeardownCode and none", code, err, buf.Len())
		}
		if _, err := Normalize(r); !errors.Is(err, ErrTeardownCode) {
			t.Errorf("Normalize(%q): err %v; want ErrTeardownCode", code, err)
		}
		if err := WriteNormalizedFile(filepath.Join(t.TempDir(), "r.json"), r); !errors.Is(err, ErrTeardownCode) {
			t.Errorf("WriteNormalizedFile(%q): err %v; want ErrTeardownCode", code, err)
		}
	}
	// The error text must not echo raw control characters.
	if err := Write(&bytes.Buffer{}, withTeardown("runA", "x\x1b[31m")); err == nil || strings.ContainsRune(err.Error(), '\x1b') {
		t.Errorf("error text echoes a control character: %q", err)
	}
}

// TestTeardownSchema checks the schema file and the Go constants agree:
// "teardown" is an optional string property (not in required) whose
// enum is exactly TeardownCodes, and the checked-in golden validates
// against that enum.
func TestTeardownSchema(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "schemas", "report.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type string   `json:"type"`
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	td, ok := doc.Properties["teardown"]
	if !ok || td.Type != "string" {
		t.Fatalf("schema has no string property %q: %+v", "teardown", td)
	}
	if slices.Contains(doc.Required, "teardown") {
		t.Error("teardown must be optional in the schema")
	}
	if !slices.Equal(td.Enum, TeardownCodes) {
		t.Errorf("schema enum %v differs from TeardownCodes %v", td.Enum, TeardownCodes)
	}
	golden, err := os.ReadFile(filepath.Join("testdata", "report-teardown.normalized.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rep map[string]any
	if err := json.Unmarshal(golden, &rep); err != nil {
		t.Fatal(err)
	}
	code, _ := rep["teardown"].(string)
	if !slices.Contains(td.Enum, code) {
		t.Errorf("golden teardown %q is not in the schema enum %v", code, td.Enum)
	}
}
