// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Process-level tests of "cdx mcp --policy FILE" (M4 slice S6). They run the
// real cdx binary, so on linux/amd64 and linux/arm64 the server is confined by the kernel
// filter of slice S10, and the policy file is read before that filter is
// installed. Each test checks what the client sees: the exit code, the one
// stderr line, an empty standard output on refusal, and the tools and limits
// of an accepted policy.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// policyFile writes content to a file in a new temporary directory and
// returns its absolute path.
func policyFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "policy-"+procMarker+".json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestMcpProcessPolicyRejected checks every rejected policy: exit 4, exactly
// the line V3 on stderr, nothing on stdout, and neither the path nor the
// file content on stderr.
func TestMcpProcessPolicyRejected(t *testing.T) {
	ws := t.TempDir()
	missing := filepath.Join(t.TempDir(), "missing-"+procMarker+".json")
	link := filepath.Join(t.TempDir(), "link.json")
	good := policyFile(t, "{\"version\":1}")
	haveLink := os.Symlink(good, link) == nil
	cases := []struct {
		name string
		path string
	}{
		{"missing file", missing},
		{"relative path", "policy-" + procMarker + ".json"},
		{"empty path", ""},
		{"a directory", t.TempDir()},
		{"new tool", policyFile(t, "{\"version\":1,\"tools\":[\"cdx_doctor_"+procMarker+"\"]}")},
		{"higher limit", policyFile(t, "{\"version\":1,\"limits\":{\"maxOutputBytes\":65537}}")},
		{"wider root", policyFile(t, "{\"version\":1,\"roots\":[\"../"+procMarker+"\"]}")},
		{"unknown key", policyFile(t, "{\"version\":1,\""+procMarker+"\":1}")},
		{"duplicate key", policyFile(t, "{\"version\":1,\"version\":1}")},
		{"default allow", policyFile(t, "{\"version\":1,\"default\":\"allow\"}")},
		{"malformed", policyFile(t, "{\"version\":1,"+procMarker)},
		{"two documents", policyFile(t, "{\"version\":1} {\"version\":1}")},
	}
	if haveLink {
		cases = append(cases, struct {
			name string
			path string
		}{"symbolic link", link})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := procRun(t, nil, []string{"--workspace", ws, "--policy", c.path})
			if r.code != 4 || r.stderr != "cdx mcp: policy file rejected\n" || len(r.answers) != 0 {
				t.Errorf("exit %d stderr %q stdout %q; want exit 4, V3 and no stdout", r.code, r.stderr, r.answers)
			}
			if strings.Contains(r.stderr, procMarker) {
				t.Errorf("stderr repeats caller text: %q", r.stderr)
			}
		})
	}
	// A repeated --policy is a flag error (V2), not a policy error.
	r := procRun(t, nil, []string{"--workspace", ws, "--policy", good, "--policy", good})
	if r.code != 4 || r.stderr != "cdx mcp: invalid flag or argument\ncdx mcp: Run \"cdx mcp --help\" for options.\n" {
		t.Errorf("repeated --policy: exit %d stderr %q", r.code, r.stderr)
	}
}

// TestMcpProcessPolicyNarrowsTools checks that a tools list hides and
// refuses the tools it leaves out.
func TestMcpProcessPolicyNarrowsTools(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := t.TempDir()
	p := policyFile(t, "{\"version\":1,\"tools\":[\"cdx_explain_error\"]}")
	r := procRun(t, nil, []string{"--workspace", ws, "--policy", p},
		procInit, procInited,
		"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}",
		procCall("3", "cdx_get_schema", "{\"name\":\"scenario.v1\"}", ""),
		procCall("4", "cdx_explain_error", "{\"code\":\"CONTRACT_NOT_FOUND\"}", ""),
	)
	if r.code != 0 || r.stderr != "" || len(r.answers) != 4 {
		t.Fatalf("exit %d stderr %q answers %d:\n%s", r.code, r.stderr, len(r.answers), strings.Join(r.answers, "\n"))
	}
	if got := procToolNames(t, r.answers[1]); strings.Join(got, ",") != "cdx_explain_error" {
		t.Errorf("tools/list %q, want only cdx_explain_error", got)
	}
	if procObj(t, r.answers[2])["error"] == nil {
		t.Errorf("removed tool was not refused: %s", r.answers[2])
	}
	if procObj(t, r.answers[3])["result"] == nil {
		t.Errorf("kept tool failed: %s", r.answers[3])
	}
}

// TestMcpProcessPolicyLimits checks the lowered output cap, the lowered
// inbound cap and maxConcurrent 0 on the real binary.
func TestMcpProcessPolicyLimits(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := t.TempDir()
	// maxOutputBytes: the explain result is larger than 50 bytes.
	p := policyFile(t, "{\"version\":1,\"limits\":{\"maxOutputBytes\":50}}")
	r := procRun(t, nil, []string{"--workspace", ws, "--policy", p},
		procInit, procInited,
		procCall("3", "cdx_explain_error", "{\"code\":\"CONTRACT_NOT_FOUND\"}", ""),
	)
	if len(r.answers) != 2 || !strings.Contains(r.answers[1], "CDX-E-MCP-TOO-LARGE") {
		t.Errorf("lowered output cap not enforced: %q", r.answers)
	}
	// maxConcurrent 0: every call is BUSY.
	p = policyFile(t, "{\"version\":1,\"limits\":{\"maxConcurrent\":0}}")
	r = procRun(t, nil, []string{"--workspace", ws, "--policy", p},
		procInit, procInited,
		procCall("3", "cdx_explain_error", "{\"code\":\"CONTRACT_NOT_FOUND\"}", ""),
	)
	if len(r.answers) != 2 || !strings.Contains(r.answers[1], "CDX-E-MCP-BUSY") {
		t.Errorf("maxConcurrent 0 not enforced: %q", r.answers)
	}
	// maxInboundBytes: a message over the lowered cap ends the session with V6.
	p = policyFile(t, "{\"version\":1,\"limits\":{\"maxInboundBytes\":200}}")
	big := "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"ping\",\"params\":{\"x\":\"" + strings.Repeat("a", 400) + "\"}}"
	// The session ends on the oversized message, so procRun (which waits
	// for an answer) is not used: run the binary with all input at once.
	markInheritedCloexec()
	cmd := exec.Command(procBinary(t), "mcp", "--workspace", ws, "--policy", p)
	cmd.Env = []string{}
	cmd.Stdin = strings.NewReader(procInit + "\n" + procInited + "\n" + big + "\n")
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	if code != 4 || se.String() != "cdx mcp: inbound message exceeds the size limit\n" {
		t.Errorf("lowered inbound cap: exit %d stderr %q stdout %q", code, se.String(), so.String())
	}
	// The same message is accepted without the policy file.
	cmd = exec.Command(procBinary(t), "mcp", "--workspace", ws)
	cmd.Env = []string{}
	cmd.Stdin = strings.NewReader(procInit + "\n" + procInited + "\n" + big + "\n")
	so.Reset()
	se.Reset()
	cmd.Stdout, cmd.Stderr = &so, &se
	if err := cmd.Run(); err != nil || se.Len() != 0 {
		t.Errorf("default inbound cap refused a 400-byte message: %v stderr %q", err, se.String())
	}
}

// TestMcpProcessPolicyRoots checks that roots restrict file reads to the
// named sub-directories.
func TestMcpProcessPolicyRoots(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := t.TempDir()
	if err := os.Mkdir(filepath.Join(ws, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	scenario := "version: 1\n"
	for _, rel := range []string{"top.scenario.yaml", "sub/in.scenario.yaml"} {
		if err := os.WriteFile(filepath.Join(ws, rel), []byte(scenario), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := policyFile(t, "{\"version\":1,\"roots\":[\"sub\"]}")
	r := procRun(t, nil, []string{"--workspace", ws, "--policy", p},
		procInit, procInited,
		procCall("3", "cdx_validate_scenario", "{\"path\":\"sub/in.scenario.yaml\"}", ""),
		procCall("4", "cdx_validate_scenario", "{\"path\":\"top.scenario.yaml\"}", ""),
	)
	if len(r.answers) != 3 {
		t.Fatalf("%d answers: %q", len(r.answers), r.answers)
	}
	if strings.Contains(r.answers[1], "CDX-E-MCP-PATH") || strings.Contains(r.answers[1], "NOT-FOUND") {
		t.Errorf("file inside the root was refused: %s", r.answers[1])
	}
	if !strings.Contains(r.answers[2], "CDX-E-MCP-PATH") {
		t.Errorf("file outside the roots was not refused: %s", r.answers[2])
	}
}
