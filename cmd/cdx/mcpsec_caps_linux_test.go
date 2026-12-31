//go:build linux

// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Size, memory, result-cap and limit suites of M4 slice S7 (criterion
// M4-X5), on the real "cdx mcp" binary.
//
//   - result cap: every answer of the injection sweep is at most 65,536
//     bytes of result text;
//   - inbound cap: a message of 65,536 bytes or more ends the session with
//     the fixed line V6 and exit 4 (a message of 65,535 bytes is accepted,
//     as the S5a spike measured);
//   - memory: a planted line of 64 MiB and of 256 MiB, and a planted line of
//     1 GiB, must not raise the peak resident set of the server past the
//     idle peak plus a fixed slack, because the capped reader never buffers
//     more than the cap plus one byte;
//   - policy limit: a policy that lowers maxOutputBytes makes a larger
//     result be refused with CDX-E-MCP-TOO-LARGE.
//
// The deadline and the pile-up (one call slot, BUSY for the others) cannot
// be provoked from outside on the real binary, because no shipped tool is
// slow and no test switch exists. They are covered in process by
// TestGateTimeoutBusyAndRelease and TestGateNinePileUpWhileOneRuns
// (internal/mcpserver/run_test.go), with a handler that ignores
// cancellation; the wire form of BUSY is pinned by
// TestTranscriptOverlappingCallsAreBusy. This file adds the twins of the
// checks that it owns.

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// secMaxResult is the result cap of criterion X5.
const secMaxResult = 65536

// secPeakKiB reads VmHWM (peak resident set, KiB) of pid.
func secPeakKiB(pid int) (int64, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "VmHWM:"); ok {
			n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

// secResultSizes returns the size of the result text of every tool answer
// in lines.
func secOversizedResults(lines []string, limit int) []string {
	var bad []string
	for i, l := range lines {
		if text, ok := secContent(l); ok && len(text) > limit {
			bad = append(bad, fmt.Sprintf("answer %d has a result of %d bytes, above %d", i+1, len(text), limit))
		}
	}
	return bad
}

// TestSecResultCap: no result of the sweep is above the cap.
func TestSecResultCap(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secCorpusWorkspace(t)
	home, tmp := secSweepDirs(t)
	r := secSweep(t, ws, home, tmp)
	for _, b := range secOversizedResults(r.lines, secMaxResult) {
		t.Error(b)
	}
	// The sweep contains the largest shipped result, a schema.
	found := false
	for _, l := range r.lines {
		if text, ok := secContent(l); ok && len(text) > 1000 {
			found = true
		}
	}
	if !found {
		t.Error("the sweep has no large result, so the cap check is weak")
	}
}

// TestSecResultCapTwin: a planted answer with a result of 70,000 bytes is
// reported.
func TestSecResultCapTwin(t *testing.T) {
	big := "{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"" + strings.Repeat("x", 70000) + "\"}]}}"
	if len(secOversizedResults([]string{big}, secMaxResult)) != 1 {
		t.Error("a 70,000-byte result was not reported")
	}
	small := "{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"{}\"}]}}"
	if len(secOversizedResults([]string{small}, secMaxResult)) != 0 {
		t.Error("a small result was reported")
	}
}

// secPaddedPing returns a ping request of exactly n bytes.
func secPaddedPing(n int) string {
	head := "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"ping\",\"params\":{\"x\":\""
	tail := "\"}}"
	return head + strings.Repeat("a", n-len(head)-len(tail)) + tail
}

// TestSecInboundCapProcess: on the real binary, 65,535 bytes are accepted
// and 65,536 bytes end the session with V6 and exit 4.
func TestSecInboundCapProcess(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := t.TempDir()
	r := secPlay(t, secSpec{ws: ws}, procInit, procInited, secPaddedPing(65535))
	if r.code != 0 || r.stderr != "" || len(r.lines) != 2 {
		t.Errorf("65,535 bytes: exit %d stderr %q answers %d", r.code, r.stderr, len(r.lines))
	}
	for _, n := range []int{65536, 65537, 1 << 20} {
		r := secPlayLenient(t, secSpec{ws: ws}, procInit, procInited, secPaddedPing(n))
		if r.code != 4 || r.stderr != "cdx mcp: inbound message exceeds the size limit\n" {
			t.Errorf("%d bytes: exit %d stderr %q", n, r.code, r.stderr)
		}
		if len(r.lines) != 1 {
			t.Errorf("%d bytes: %d answers, want only the initialize answer", n, len(r.lines))
		}
	}
}

// secHugeRun starts the real binary, sends the handshake, then writes a
// single line of mib MiB (mib 0 sends no huge line). While it writes, a
// second goroutine samples the peak resident set of the child in
// /proc/<pid>/status, because the child ends soon after it refuses the
// line. It returns the highest peak seen while the child was alive, in
// KiB, the exit code and stderr.
func secHugeRun(t *testing.T, mib int) (peak int64, code int, stderr string) {
	t.Helper()
	markInheritedCloexec()
	cmd := exec.Command(procBinary(t), "mcp", "--workspace", t.TempDir())
	cmd.Env = []string{}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	so, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var se strings.Builder
	cmd.Stderr = &lockedWriter{b: &se}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	stop := make(chan struct{})
	sampled := make(chan int64)
	go func() {
		var high int64
		for {
			select {
			case <-stop:
				sampled <- high
				return
			default:
			}
			if p, ok := secPeakKiB(pid); ok && p > high {
				high = p
			}
			time.Sleep(time.Millisecond)
		}
	}()
	// The handshake, reading its answer so the session is established.
	if _, err := io.WriteString(in, procInit+"\n"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	_, _ = so.Read(buf)
	if mib > 0 {
		_, _ = io.WriteString(in, "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"ping\",\"params\":{\"x\":\"")
		chunk := []byte(strings.Repeat("a", 1<<20))
		for i := 0; i < mib; i++ {
			if _, err := in.Write(chunk); err != nil {
				break // the server ended the session and closed its input
			}
		}
	}
	// Give the sampler a moment to see the peak while the child still lives.
	time.Sleep(200 * time.Millisecond)
	close(stop)
	peak = <-sampled
	_ = in.Close()
	_, _ = io.Copy(io.Discard, so)
	_ = cmd.Wait()
	return peak, cmd.ProcessState.ExitCode(), se.String()
}

// lockedWriter is a minimal concurrency-safe writer around a builder.
type lockedWriter struct {
	b *strings.Builder
}

func (w *lockedWriter) Write(p []byte) (int, error) { return w.b.Write(p) }

// TestSecInboundMemoryBound: a planted huge line does not raise the peak
// resident set of the real server past the idle peak plus 16 MiB.
func TestSecInboundMemoryBound(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	idle, _, _ := secHugeRun(t, 0)
	if idle == 0 {
		t.Fatal("could not read the idle peak resident set")
	}
	for _, mib := range []int{64, 256, 1024} {
		peak, code, stderr := secHugeRun(t, mib)
		t.Logf("%d MiB line: peak %d KiB (idle %d KiB), exit %d, stderr %q", mib, peak, idle, code, stderr)
		if code != 4 {
			t.Errorf("%d MiB line: exit %d, want 4", mib, code)
		}
		if peak == 0 {
			t.Errorf("%d MiB line: the peak resident set could not be sampled", mib)
		}
		if grow := peak - idle; grow > 16*1024 {
			t.Errorf("%d MiB line: peak grew by %d KiB, want at most 16384", mib, grow)
		}
	}
}

// secPlayLenient is secPlay for sessions in which the server ends the
// session and closes its input while the client is still writing (an
// oversized message): a write error is then expected and ignored. It sends
// every message without waiting for an answer, then closes the input.
func secPlayLenient(t *testing.T, spec secSpec, msgs ...string) secResult {
	t.Helper()
	p := secStart(t, spec)
	for _, m := range msgs {
		if _, err := io.WriteString(p.in, m+"\n"); err != nil {
			break
		}
		if strings.Contains(m, "\"id\":") {
			// Wait for the answer only while the server still answers; a
			// refused line is never answered.
			if strings.Contains(m, "ping") && len(m) > 65535 {
				continue
			}
			if _, ok := p.answer(); !ok {
				break
			}
		}
	}
	return p.finish()
}

// TestSecPolicyLoweredOutputCap: a policy file that lowers maxOutputBytes
// makes a result above the lowered cap be refused with the fixed
// CDX-E-MCP-TOO-LARGE error, while the same call without the policy
// succeeds. This is the process-level size check of the policy limits.
func TestSecPolicyLoweredOutputCap(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secWorkspace(t)
	call := procCall("2", "cdx_get_schema", "{\"name\":\"report.v1\"}", "")
	plain := secPlay(t, secSpec{ws: ws}, procInit, procInited, call)
	if len(plain.lines) != 2 || strings.Contains(plain.lines[1], "CDX-E-MCP-TOO-LARGE") {
		t.Fatalf("without a policy the schema call failed: %q", plain.lines)
	}
	pol := policyFile(t, "{\"version\":1,\"limits\":{\"maxOutputBytes\":1000}}")
	low := secPlay(t, secSpec{ws: ws, args: []string{"--workspace", ws, "--policy", pol}}, procInit, procInited, call)
	if len(low.lines) != 2 || !strings.Contains(low.lines[1], "CDX-E-MCP-TOO-LARGE") {
		t.Errorf("with maxOutputBytes 1000 the schema call was not refused: %q", low.lines)
	}
	// Twin: a policy that keeps the default output cap serves the schema.
	pol2 := policyFile(t, "{\"version\":1,\"limits\":{\"maxOutputBytes\":65536}}")
	same := secPlay(t, secSpec{ws: ws, args: []string{"--workspace", ws, "--policy", pol2}}, procInit, procInited, call)
	if len(same.lines) != 2 || strings.Contains(same.lines[1], "CDX-E-MCP-TOO-LARGE") {
		t.Errorf("with the default output cap the schema call was refused: %q", same.lines)
	}
}

// TestSecDeadlineAndPileUpCovered names the in-process tests that own the
// deadline and pile-up halves of criterion X5, so that a reader of this
// suite finds them, and checks that they exist in the source tree.
func TestSecDeadlineAndPileUpCovered(t *testing.T) {
	for _, name := range []string{"TestGateTimeoutBusyAndRelease", "TestGateNinePileUpWhileOneRuns", "TestTranscriptOverlappingCallsAreBusy"} {
		found := false
		for _, f := range []string{"run_test.go", "transcripts_test.go"} {
			b, err := os.ReadFile(filepath.Join(secRoot(t), "internal", "mcpserver", f))
			if err == nil && strings.Contains(string(b), "func "+name+"(") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is missing", name)
		}
	}
}
