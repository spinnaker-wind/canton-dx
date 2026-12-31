// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Ordering and read-once checks of the --policy file (M4 slice S6).

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMcpPolicyReadBeforeConfinement checks in the syntax tree of
// mcpcmd.go that the policy file is loaded (loadPolicy) before
// confine.Apply is called, and that loadPolicy is called exactly once.
func TestMcpPolicyReadBeforeConfinement(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "mcpcmd.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	loadPos, applyPos := token.NoPos, token.NoPos
	loads := 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			if fun.Name == "loadPolicy" {
				loads++
				if loadPos == token.NoPos {
					loadPos = call.Pos()
				}
			}
		case *ast.SelectorExpr:
			if x, ok := fun.X.(*ast.Ident); ok && x.Name == "confine" && fun.Sel.Name == "Apply" {
				applyPos = call.Pos()
			}
		}
		return true
	})
	if loads != 1 || applyPos == token.NoPos || loadPos == token.NoPos {
		t.Fatalf("loadPolicy calls %d, load found %v, Apply found %v", loads, loadPos != token.NoPos, applyPos != token.NoPos)
	}
	if loadPos > applyPos {
		t.Errorf("loadPolicy is called after confine.Apply")
	}
}

// TestMcpPolicyReadOnce checks that the server reads the policy file once:
// the process is started, the file is then replaced by one that allows every
// tool, and tools/list still shows only the tool of the policy read at start.
func TestMcpPolicyReadOnce(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := t.TempDir()
	p := policyFile(t, "{\"version\":1,\"tools\":[\"cdx_explain_error\"]}")
	markInheritedCloexec()
	cmd := exec.Command(procBinary(t), "mcp", "--workspace", ws, "--policy", p)
	cmd.Env = []string{}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	so, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	rd := bufio.NewReader(so)
	send := func(m string) { _, _ = io.WriteString(in, m+"\n") }
	send(procInit)
	if _, err := rd.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	send(procInited)
	// Replace the file with one that allows every tool.
	if err := os.WriteFile(p, []byte("{\"version\":1}"), 0o600); err != nil {
		t.Fatal(err)
	}
	send("{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}")
	line, err := rd.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	_ = cmd.Wait()
	if got := procToolNames(t, strings.TrimSpace(line)); strings.Join(got, ",") != "cdx_explain_error" {
		t.Errorf("tools/list after the file changed: %q; the policy was re-read", got)
	}
}

// TestMcpPolicyMissingIsNotFallback: a missing policy file never starts the
// server with the default policy.
func TestMcpPolicyMissingIsNotFallback(t *testing.T) {
	r := procRun(t, nil, []string{"--workspace", t.TempDir(), "--policy", filepath.Join(t.TempDir(), "nope.json")})
	if r.code != 4 || len(r.answers) != 0 {
		t.Errorf("missing policy: exit %d answers %q", r.code, r.answers)
	}
}
