// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Platform support of "cdx mcp" in the process-level tests.
//
// "cdx mcp" installs a seccomp filter only where internal/confine decides to
// install one (linux/amd64 and linux/arm64). On Linux on any other architecture,
// confine.Decide returns confine.PlanRefuse, and the command refuses to start
// with "cdx mcp: unsupported platform" (line V8) and exit 2. Tests that start
// the real binary and expect an MCP session cannot pass there. They call
// skipUnlessMcpSessionSupported as their first statement, so they skip
// themselves on exactly the platforms where the command refuses, using the
// same predicate. On every other platform the call does nothing, so the tests
// run unchanged.
//
// TestMcpUnsupportedPlatformRefuses checks the other side: on a platform
// where confine.Decide returns PlanRefuse, the real binary must refuse to
// start with exactly line V8, exit 2 and empty standard output.

import (
	"bytes"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/confine"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/mcpserver"
)

// mcpSessionUnsupported reports whether "cdx mcp" refuses to start on the
// platform running the tests because that platform has no seccomp filter.
// It is confine.Decide, the rule the command itself applies.
func mcpSessionUnsupported() bool {
	return confine.Decide(runtime.GOOS, runtime.GOARCH) == confine.PlanRefuse
}

// skipUnlessMcpSessionSupported skips t when "cdx mcp" refuses to start on
// this platform. Call it first in every test that needs an MCP session from
// the real binary.
func skipUnlessMcpSessionSupported(t *testing.T) {
	t.Helper()
	if mcpSessionUnsupported() {
		t.Skipf("cdx mcp refuses to start on %s/%s (no seccomp filter for this platform); TestMcpUnsupportedPlatformRefuses checks that refusal", runtime.GOOS, runtime.GOARCH)
	}
}

// TestMcpUnsupportedPlatformRefuses runs the real "cdx mcp" with a valid
// workspace on a platform where confine.Decide returns PlanRefuse, and
// requires exit 2, exactly "cdx mcp: unsupported platform" on standard error,
// and nothing on standard output. On platforms where "cdx mcp" can start
// (linux/amd64, linux/arm64, and systems without kernel confinement) it does nothing
// beyond checking the predicate, because the session tests cover them.
func TestMcpUnsupportedPlatformRefuses(t *testing.T) {
	if !mcpSessionUnsupported() {
		if runtime.GOOS == "linux" && runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
			t.Fatalf("confine.Decide(%s, %s) does not refuse, but linux on an architecture other than amd64 or arm64 must refuse", runtime.GOOS, runtime.GOARCH)
		}
		return
	}
	markInheritedCloexec()
	cmd := exec.Command(procBinary(t), "mcp", "--workspace", t.TempDir())
	cmd.Env = []string{}
	cmd.Stdin = strings.NewReader("")
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	_ = cmd.Run()
	if cmd.ProcessState == nil {
		t.Fatal("no process state")
	}
	code := cmd.ProcessState.ExitCode()
	if code != int(exitcode.Environment) || se.String() != mcpserver.LineV8+"\n" || so.Len() != 0 {
		t.Fatalf("cdx mcp on unsupported %s/%s: exit %d, stderr %q, stdout %q; want exit %d, %q, empty stdout", runtime.GOOS, runtime.GOARCH, code, se.String(), so.String(), int(exitcode.Environment), mcpserver.LineV8+"\n")
	}
}
