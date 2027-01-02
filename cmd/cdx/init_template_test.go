// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func shapesDAR(t *testing.T, dir string) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "internal", "darinit", "testdata", "shapes-0.1.0.dar"))
	if err != nil {
		t.Fatal(err)
	}
	dar := filepath.Join(dir, "shapes-0.1.0.dar")
	if err := os.WriteFile(dar, src, 0o600); err != nil {
		t.Fatal(err)
	}
	return dar
}

func TestInitTemplateSelectsNamedTemplate(t *testing.T) {
	proj := t.TempDir()
	dar := shapesDAR(t, proj)
	out := filepath.Join(proj, "invoice.scenario.yaml")
	code, stdout, stderr := cmdRun("init", "--template", "Shapes:Invoice", "--out", out, dar)
	if code != 0 {
		t.Fatalf("init --template: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "Shapes:Invoice") || strings.Contains(string(body), "create-coin") {
		t.Fatalf("selected scenario is not Invoice:\n%s", body)
	}
}

func TestInitTemplateErrorsWriteNothing(t *testing.T) {
	proj := t.TempDir()
	dar := shapesDAR(t, proj)
	cases := []struct {
		name string
		args []string
		out  string
	}{
		{"unknown", []string{"init", "--template", "Shapes:Missing", "--out", filepath.Join(proj, "missing.scenario.yaml"), dar}, filepath.Join(proj, "missing.scenario.yaml")},
		{"bare", []string{"init", "--template", "Invoice", "--out", filepath.Join(proj, "bare.scenario.yaml"), dar}, filepath.Join(proj, "bare.scenario.yaml")},
		{"case", []string{"init", "--template", "shapes:Invoice", "--out", filepath.Join(proj, "case.scenario.yaml"), dar}, filepath.Join(proj, "case.scenario.yaml")},
		{"empty", []string{"init", "--template", "", "--out", filepath.Join(proj, "empty.scenario.yaml"), dar}, filepath.Join(proj, "empty.scenario.yaml")},
		{"space", []string{"init", "--template", "   ", "--out", filepath.Join(proj, "space.scenario.yaml"), dar}, filepath.Join(proj, "space.scenario.yaml")},
	}
	for _, c := range cases {
		code, _, stderr := cmdRun(c.args...)
		if code != 4 {
			t.Errorf("%s: code=%d stderr=%q, want 4", c.name, code, stderr)
		}
		if _, err := os.Stat(c.out); !os.IsNotExist(err) {
			t.Errorf("%s wrote %s", c.name, c.out)
		}
	}
	code, _, stderr := cmdRun("init", "--template")
	if code != 4 {
		t.Errorf("missing --template value: code=%d stderr=%q, want 4", code, stderr)
	}
}

func TestInitTemplateDoesNotOverwriteExistingFile(t *testing.T) {
	proj := t.TempDir()
	dar := shapesDAR(t, proj)
	out := filepath.Join(proj, "kept.scenario.yaml")
	if err := os.WriteFile(out, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := cmdRun("init", "--template", "Shapes:Invoice", "--out", out, dar)
	if code != 4 || !strings.Contains(stderr, "already exists") {
		t.Fatalf("code=%d stderr=%q, want 4 and already exists", code, stderr)
	}
	body, _ := os.ReadFile(out)
	if string(body) != "keep me\n" {
		t.Fatalf("existing file changed: %q", body)
	}
}

// TestInitTemplateLastRepeatedValueWins checks that when --template is given
// more than once, only the last value determines the generated scenario.
func TestInitTemplateLastRepeatedValueWins(t *testing.T) {
	proj := t.TempDir()
	dar := shapesDAR(t, proj)
	// render runs cdx init with the given template arguments and returns the
	// exit code and the generated file, or nil when no file was written.
	n := 0
	render := func(args ...string) (int, []byte, string) {
		n++
		out := filepath.Join(proj, fmt.Sprintf("repeated-%d.scenario.yaml", n))
		full := append([]string{"init"}, args...)
		full = append(full, "--out", out, dar)
		code, _, stderr := cmdRun(full...)
		body, err := os.ReadFile(out)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return code, body, stderr
	}
	wantCode, invoice, stderr := render("--template", "Shapes:Invoice")
	if wantCode != 0 {
		t.Fatalf("Invoice: code=%d stderr=%q", wantCode, stderr)
	}
	wantCode, coin, stderr := render("--template", "Shapes:Coin")
	if wantCode != 0 {
		t.Fatalf("Coin: code=%d stderr=%q", wantCode, stderr)
	}
	for i, c := range []struct {
		name string
		args []string
		want []byte
		fail bool
	}{
		{name: "coin then invoice", args: []string{"--template", "Shapes:Coin", "--template", "Shapes:Invoice"}, want: invoice},
		{name: "invoice then coin", args: []string{"--template=Shapes:Invoice", "--template=Shapes:Coin"}, want: coin},
		{name: "unknown then invoice", args: []string{"--template", "Shapes:Missing", "--template", "Shapes:Invoice"}, want: invoice},
		{name: "invoice then unknown", args: []string{"--template", "Shapes:Invoice", "--template", "Shapes:Missing"}, fail: true},
		{name: "invoice then empty", args: []string{"--template", "Shapes:Invoice", "--template", ""}, fail: true},
	} {
		code, body, stderr := render(c.args...)
		if c.fail {
			if code != 4 || body != nil {
				t.Errorf("%d %s: code=%d wrote=%v stderr=%q, want 4 and no file", i, c.name, code, body != nil, stderr)
			}
			continue
		}
		// The output path differs between runs, but the scenario content
		// records only the DAR path, so the files must be identical.
		if code != 0 || !bytes.Equal(body, c.want) {
			t.Errorf("%d %s: code=%d stderr=%q\ngot:\n%s\nwant:\n%s", i, c.name, code, stderr, body, c.want)
		}
	}
}
