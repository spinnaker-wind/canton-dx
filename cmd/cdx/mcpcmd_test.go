// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// In-process tests of "cdx mcp" (slice M4-S5c commit 4): the help golden, the
// command's own refusals (flags and workspace), and the rule that every line
// it writes to standard error is a line of the fixed vocabulary and repeats
// nothing the caller typed. The whole-session tests (real binary, both
// protocol families, exit codes, stdout and stderr discipline) are in
// mcpcmd_process_test.go.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/mcpserver"
)

// TestMcpHelp: --help, -h and "cdx help mcp" print the golden help and the
// top-level help lists the command.
func TestMcpHelp(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "mcp-help.stdout.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wantText := strings.ReplaceAll(string(want), "@SCOPE@", claims.Scope)
	for _, args := range [][]string{{"mcp", "--help"}, {"mcp", "-h"}, {"help", "mcp"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 || out.String() != wantText || errb.Len() != 0 {
			t.Errorf("run(%q) = %d\n%s\nstderr %q", args, code, out.String(), errb.String())
		}
	}
	if !strings.Contains(usageText(), "  mcp       ") {
		t.Errorf("top-level help does not list mcp")
	}
	if !strings.HasSuffix(wantText, claims.Scope+"\n") {
		t.Error("the golden does not end with the scope sentence")
	}
}

// vocabLines returns the set of lines of the committed vocabulary file.
func vocabLines(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "mcpserver", "testdata", "stderr-vocabulary.txt"))
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, mcpserver.NoticePrefix) {
			set[l] = true
		}
	}
	if len(set) < 12 {
		t.Fatalf("only %d vocabulary lines found", len(set))
	}
	return set
}

// TestMcpRefusals: each start-up refusal writes exactly one vocabulary line,
// uses the exit code of design note section 10, writes nothing to standard
// output, and repeats nothing the caller typed (the marker is in every
// argument that carries caller text, and in the workspace path).
func TestMcpRefusals(t *testing.T) {
	vocab := vocabLines(t)
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
		line string
		code int
	}{
		{"no flag", []string{"mcp"}, mcpserver.LineV1, 4},
		{"empty value", []string{"mcp", "--workspace="}, mcpserver.LineV1, 4},
		{"relative", []string{"mcp", "--workspace", "PRIVATE-MARKER/dir"}, mcpserver.LineV1, 4},
		{"dot", []string{"mcp", "--workspace", "."}, mcpserver.LineV1, 4},
		{"root", []string{"mcp", "--workspace", "/"}, mcpserver.LineV1, 4},
		{"root with dots", []string{"mcp", "--workspace", "/a/.."}, mcpserver.LineV1, 4},
		{"missing directory", []string{"mcp", "--workspace", "/PRIVATE-MARKER-does-not-exist"}, mcpserver.LineV5, 2},
		{"a file", []string{"mcp", "--workspace", file}, mcpserver.LineV5, 2},
		{"unknown flag", []string{"mcp", "--PRIVATE-MARKER", "x"}, mcpserver.LineV2, 4},
		{"policy flag with a relative path is a rejected policy", []string{"mcp", "--policy", "PRIVATE-MARKER", "--workspace", "/tmp"}, mcpserver.LineV3, 4},
		{"flag without a value", []string{"mcp", "--workspace"}, mcpserver.LineV2, 4},
		{"repeated workspace", []string{"mcp", "--workspace", "/tmp", "--workspace", "/tmp"}, mcpserver.LineV2, 4},
		{"operand", []string{"mcp", "PRIVATE-MARKER", "--workspace", "/tmp"}, mcpserver.LineV2, 4},
		{"operand after dashes", []string{"mcp", "--workspace", "/tmp", "--", "PRIVATE-MARKER"}, mcpserver.LineV2, 4},
		{"bad flag syntax", []string{"mcp", "---PRIVATE-MARKER"}, mcpserver.LineV2, 4},
	}
	for _, c := range cases {
		var out, errb bytes.Buffer
		code := run(c.args, &out, &errb)
		wantStderr := c.line + "\n"
		if c.line == mcpserver.LineV1 || c.line == mcpserver.LineV2 {
			wantStderr += mcpserver.LineHint + "\n"
		}
		if code != c.code || out.Len() != 0 || errb.String() != wantStderr || !vocab[c.line] || strings.Contains(errb.String(), "PRIVATE-MARKER") {
			t.Errorf("%s: run(%q) = %d, stdout %q, stderr %q; want %d and %q", c.name, c.args, code, out.String(), errb.String(), c.code, wantStderr)
		}
	}
}

// TestMcpLinesAreVocabulary: the exported line constants equal the committed
// vocabulary rows V1, V2, V5 and V11, with their exit codes.
func TestMcpLinesAreVocabulary(t *testing.T) {
	vocab := vocabLines(t)
	want := map[string]struct {
		line string
		exit int
	}{"V1": {mcpserver.LineV1, 4}, "V2": {mcpserver.LineV2, 4}, "V5": {mcpserver.LineV5, 2}, "V11": {mcpserver.LineV11, 10}}
	for _, l := range mcpserver.Vocabulary() {
		if w, ok := want[l.ID]; ok {
			if l.Text != w.line || l.Exit != w.exit || !vocab[l.Text] {
				t.Errorf("%s: %+v, want %+v (in file: %v)", l.ID, l, w, vocab[l.Text])
			}
			delete(want, l.ID)
		}
	}
	if len(want) != 0 {
		t.Errorf("rows not found: %v", want)
	}
}

// TestMcpGodebugOtherCommandsDoNotPanic is independent security review S5c LOW-B on the real
// binary: a malformed MCPGODEBUG used to panic in the SDK's initialization
// for every command but "mcp". Now it is removed before that for the other
// commands, while "cdx mcp" keeps its refusal.
func TestMcpGodebugOtherCommandsDoNotPanic(t *testing.T) {
	bin := procBinary(t)
	run := func(env []string, args ...string) (string, string, int) {
		markInheritedCloexec()
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		var so, se bytes.Buffer
		cmd.Stdout, cmd.Stderr = &so, &se
		_ = cmd.Run()
		if cmd.ProcessState == nil {
			t.Fatal("no process state")
		}
		return so.String(), se.String(), cmd.ProcessState.ExitCode()
	}
	for _, args := range [][]string{{"version"}, {"help"}, {"--help"}, {}} {
		wo, we, wc := run([]string{}, args...)
		for _, v := range []string{"x", "1", ""} {
			go_, ge, gc := run([]string{"MCPGODEBUG=" + v}, args...)
			if go_ != wo || ge != we || gc != wc || strings.Contains(ge, "panic") {
				t.Errorf("cdx %q with MCPGODEBUG=%q: exit %d stdout %q stderr %.200q; without it: exit %d stdout %q stderr %.200q", args, v, gc, go_, ge, wc, wo, we)
			}
		}
	}
	markInheritedCloexec()
	cmd := exec.Command(bin, "mcp", "--workspace", t.TempDir())
	cmd.Env = []string{"MCPGODEBUG=x"}
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	_ = cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 4 || se.String() != "cdx mcp: MCPGODEBUG is set; refusing to start\n" || so.Len() != 0 {
		t.Errorf("cdx mcp with MCPGODEBUG=x: exit %v stderr %q stdout %q", cmd.ProcessState, se.String(), so.String())
	}
}
