// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Command-line tests: exit codes and the refusal of output directories
// inside the repository. The fixture repository is built in a temporary
// directory. Output of the command is checked not to contain findings.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fixture creates a small clean repository and a synthetic denylist file.
func fixture(t *testing.T) (repo, deny string) {
	t.Helper()
	base := t.TempDir()
	repo = filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"LICENSE": "Apache License\nVersion 2.0, January 2004\nhttp://www.apache.org/licenses/\nTERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION\n",
		"NOTICE":  "fixture\n",
		"go.mod":  "module example.com/fixture\n\ngo 1.27\n",
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(repo, n), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "-A"},
		{"-c", "user.name=Fixture", "-c", "user.email=1+fixture@users.noreply.github.com", "commit", "-q", "-m", "fixture\n\nSigned-off-by: Fixture <1+fixture@users.noreply.github.com>"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	deny = filepath.Join(base, "deny.txt")
	if err := os.WriteFile(deny, []byte("zzquuxsyntheticprivate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return repo, deny
}

func noEnv(string) (string, bool) { return "", false }

func TestCLIExitCodes(t *testing.T) {
	repo, deny := fixture(t)
	base := filepath.Dir(repo)
	var so, se bytes.Buffer

	if rc := run([]string{"--repo", repo, "--out", filepath.Join(base, "out1"), "--denylist-file", deny}, &so, &se, noEnv); rc != 0 {
		t.Errorf("clean run exit %d, want 0; stderr: %s", rc, se.String())
	}
	if !strings.Contains(so.String(), "PREPUBLISH-AUDIT OVERALL: PASS") {
		t.Errorf("unexpected stdout: %s", so.String())
	}
	so.Reset()
	if rc := run([]string{"--repo", repo, "--out", filepath.Join(base, "out2")}, &so, &se, noEnv); rc != 4 {
		t.Errorf("run without denylist exit %d, want 4 (SKIPPED)", rc)
	}
	if rc := run([]string{"--repo", repo}, &so, &se, noEnv); rc != 2 {
		t.Errorf("missing --out exit %d, want 2", rc)
	}

	link := filepath.Join(base, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	for i, out := range []string{filepath.Join(repo, "out"), repo, filepath.Join(link, "out")} {
		se.Reset()
		if rc := run([]string{"--repo", repo, "--out", out, "--denylist-file", deny}, &so, &se, noEnv); rc != 2 {
			t.Errorf("in-repo case %d exit %d, want 2", i, rc)
		}
		if !strings.Contains(se.String(), "refused") {
			t.Errorf("in-repo case %d: refusal not reported", i)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "out")); err == nil {
		t.Error("refused run created a directory inside the repository")
	}

	// Planted licence fault gives exit 1.
	if err := os.Remove(filepath.Join(repo, "LICENSE")); err != nil {
		t.Fatal(err)
	}
	if rc := run([]string{"--repo", repo, "--out", filepath.Join(base, "out3"), "--denylist-file", deny}, &so, &se, noEnv); rc != 1 {
		t.Errorf("missing LICENSE exit %d, want 1", rc)
	}
}
