// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Process-level tests of "cdx mcp" (M4 slice S5c; design note
// docs/design/m4-mcp-readonly.md section 20.7.5).
//
// The tests in mcpcmd_test.go call runMcpCmd inside the test process. These
// tests build the real ./cmd/cdx binary once and run it as a child process,
// the way an MCP client does: its real standard input, standard output and
// standard error, its real exit code, and a minimal environment (the child
// gets no variable at all unless the test sets one). Two complete sessions
// are played, one for each protocol family the server serves (handshake:
// protocol 2025-11-25 and older; stateless: protocol 2026-07-28), and the
// refusals of the command line are played with the real binary.
//
// What every session pins: each standard-output line is one JSON object;
// standard error is empty; the exit code is 0 when the client closes standard
// input; a refused method gets the one fixed error and a refused notification
// gets nothing; and neither stream ever contains the workspace path, the
// operating-system error text or a marker string the caller put into a request.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// procMarker is planted into caller-controlled strings; it must never
	// come back on either stream.
	procMarker = "PRIVATE-MARKER-9f3a"

	procInit   = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"c","version":"0"}}}`
	procInited = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	procMeta   = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"c","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}`
)

// procTools is the tools/list answer's tool names, in order (the same list as
// the in-process transcripts pin).
var procTools = []string{"cdx_explain_error", "cdx_get_schema", "cdx_inspect_step", "cdx_scaffold_plan", "cdx_validate_scenario"}

var (
	procBuildOnce sync.Once
	procBin       string
	procBuildErr  error
)

// procBinary builds ./cmd/cdx once per test run into a temporary directory
// with the settings that forbid downloads and toolchain switches, and returns
// the path of the binary.
func procBinary(t *testing.T) string {
	t.Helper()
	procBuildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "cdx-mcp-proc-")
		if err != nil {
			procBuildErr = err
			return
		}
		procBin = filepath.Join(dir, "cdx")
		cmd := exec.Command("go", "build", "-o", procBin, ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-mod=readonly", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			procBuildErr = errors.New("go build ./cmd/cdx: " + err.Error() + "\n" + string(out))
		}
	})
	if procBuildErr != nil {
		t.Fatal(procBuildErr)
	}
	return procBin
}

// procResult is what one run of the real binary produced.
type procResult struct {
	answers []string // standard-output lines, in order
	stderr  string
	code    int
}

// procRun runs "cdx mcp args..." with the given extra environment and, when
// msgs is not empty, plays them like a client: a message that carries an id is
// sent only after the previous answer arrived, a notification at once; then it
// closes standard input. It fails the test when a standard-output line is not
// one JSON object or when the process does not answer within 10 s.
func procRun(t *testing.T, env []string, args []string, msgs ...string) procResult {
	t.Helper()
	markInheritedCloexec()
	cmd := exec.Command(procBinary(t), append([]string{"mcp"}, args...)...)
	// exec.Cmd inherits the parent's environment when Env is nil, so a nil
	// list is replaced by an empty one: the child gets exactly env, no more.
	if env == nil {
		env = []string{}
	}
	cmd.Env = env
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	so, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var se bytes.Buffer
	cmd.Stderr = &se
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string)
	go func() {
		rd := bufio.NewReaderSize(so, 1<<20)
		for {
			l, err := rd.ReadString('\n')
			if l != "" {
				lines <- strings.TrimRight(l, "\n")
			}
			if err != nil {
				close(lines)
				return
			}
		}
	}()
	var got []string
	for _, m := range msgs {
		if _, err := io.WriteString(in, m+"\n"); err != nil {
			t.Fatalf("write: %v", err)
		}
		if !strings.Contains(m, `"id":`) {
			continue
		}
		select {
		case l, ok := <-lines:
			if !ok {
				_ = cmd.Wait()
				t.Fatalf("the process ended before answering %.60q (exit %d, stderr %q)", m, cmd.ProcessState.ExitCode(), se.String())
			}
			got = append(got, l)
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("no answer to %.60q within 10 s", m)
		}
	}
	_ = in.Close()
	timeout := time.After(10 * time.Second)
	for done := false; !done; {
		select {
		case l, ok := <-lines:
			if !ok {
				done = true
				break
			}
			got = append(got, l)
		case <-timeout:
			_ = cmd.Process.Kill()
			t.Fatal("the process did not end within 10 s of the end of its input")
		}
	}
	_ = cmd.Wait()
	for _, l := range got {
		var v map[string]any
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			t.Fatalf("standard output line is not one JSON object: %.100q", l)
		}
	}
	return procResult{answers: got, stderr: se.String(), code: cmd.ProcessState.ExitCode()}
}

// procObj decodes one answer line.
func procObj(t *testing.T, line string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// procCall builds a tools/call request line; meta is "" or the _meta member.
func procCall(id, tool, args, meta string) string {
	p := `"name":"` + tool + `","arguments":` + args
	if meta != "" {
		p += "," + meta
	}
	return `{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{` + p + "}}"
}

// procRefused reports whether an answer is the one fixed refusal.
func procRefused(t *testing.T, line string) bool {
	e, _ := procObj(t, line)["error"].(map[string]any)
	return e != nil && e["code"] == float64(-32600) && e["message"] == "method not supported" && !strings.Contains(line, procMarker)
}

// procLeaks returns what is wrong with a finished session: a stream that
// leaks the workspace path, the marker or an operating-system error text, a
// non-empty standard error, or an exit code other than 0.
func procLeaks(ws string, r procResult) []string {
	var bad []string
	all := strings.Join(r.answers, "\n") + "\n" + r.stderr
	for _, s := range []string{ws, filepath.Base(ws), procMarker, "no such file", "permission denied", "/tmp/"} {
		if strings.Contains(all, s) {
			bad = append(bad, "output contains "+strconv.Quote(s))
		}
	}
	if r.stderr != "" {
		bad = append(bad, "stderr is not empty")
	}
	if r.code != 0 {
		bad = append(bad, "exit code "+strconv.Itoa(r.code)+", want 0")
	}
	return bad
}

// procClean fails the test on every problem procLeaks reports.
func procClean(t *testing.T, ws string, r procResult) {
	t.Helper()
	for _, b := range procLeaks(ws, r) {
		t.Error(b)
	}
}

// TestMcpProcessLeakTwins proves that procLeaks can fail: one broken result
// per rule, and a clean one.
func TestMcpProcessLeakTwins(t *testing.T) {
	ws := "/work/space-1"
	clean := procResult{answers: []string{`{"jsonrpc":"2.0","id":1,"result":{}}`}}
	if got := procLeaks(ws, clean); len(got) != 0 {
		t.Fatalf("a clean result was reported: %q", got)
	}
	for name, r := range map[string]procResult{
		"workspace path on stdout": {answers: []string{"x " + ws}},
		"workspace name on stdout": {answers: []string{"x space-1"}},
		"marker on stderr":         {stderr: procMarker},
		"OS error text":            {answers: []string{"open: no such file or directory"}},
		"any stderr":               {stderr: "cdx mcp: internal error\n"},
		"exit code":                {code: 4},
	} {
		if len(procLeaks(ws, r)) == 0 {
			t.Errorf("%s was not reported", name)
		}
	}
}

// procToolNames returns the names of a tools/list answer.
func procToolNames(t *testing.T, line string) []string {
	t.Helper()
	res, _ := procObj(t, line)["result"].(map[string]any)
	var names []string
	for _, x := range res["tools"].([]any) {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	return names
}

// TestMcpProcessHandshake plays a whole session of the handshake family.
func TestMcpProcessHandshake(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := t.TempDir()
	r := procRun(t, nil, []string{"--workspace", ws},
		procInit, procInited,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		procCall("3", "cdx_explain_error", `{"code":"CONTRACT_NOT_FOUND"}`, ""),
		procCall("4", "cdx_explain_error", `{"code":"x/`+procMarker+`"}`, ""),
		procCall("5", "cdx_no_such_tool_"+procMarker, `{}`, ""),
		procCall("6", "cdx_validate_scenario", `{"path":"absent.scenario.yaml"}`, ""),
		`{"jsonrpc":"2.0","id":7,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","method":"notifications/roots/list_changed"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`,
		`{"jsonrpc":"2.0","id":8,"method":"ping"}`,
	)
	// 8 requests with an id and 3 notifications (initialized, one refused,
	// cancelled): one answer per request in order, and none for any notification.
	if len(r.answers) != 8 {
		t.Fatalf("%d answers, want 8:\n%s", len(r.answers), strings.Join(r.answers, "\n"))
	}
	res, _ := procObj(t, r.answers[0])["result"].(map[string]any)
	if res["protocolVersion"] != "2025-11-25" {
		t.Errorf("initialize answer: %s", r.answers[0])
	}
	caps, _ := json.Marshal(res["capabilities"])
	if string(caps) != `{"tools":{}}` {
		t.Errorf("capabilities %s, want only tools", caps)
	}
	if got := procToolNames(t, r.answers[1]); strings.Join(got, ",") != strings.Join(procTools, ",") {
		t.Errorf("tools/list %q", got)
	}
	if e := procObj(t, r.answers[4])["error"]; e == nil {
		t.Errorf("unknown tool was not an error: %s", r.answers[4])
	}
	if !procRefused(t, r.answers[6]) {
		t.Errorf("resources/list was not refused with the fixed error: %s", r.answers[6])
	}
	if procObj(t, r.answers[7])["result"] == nil {
		t.Errorf("ping answer: %s", r.answers[7])
	}
	procClean(t, ws, r)
}

// TestMcpProcessStateless plays a whole session of the 2026-07-28 family.
func TestMcpProcessStateless(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := t.TempDir()
	r := procRun(t, nil, []string{"--workspace", ws},
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+procMeta+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+procMeta+`}}`,
		procCall("3", "cdx_explain_error", `{"code":"CONTRACT_NOT_FOUND"}`, procMeta),
		procCall("4", "cdx_no_such_tool_"+procMarker, `{}`, procMeta),
		procCall("5", "cdx_explain_error", `{"code":"x/`+procMarker+`"}`, procMeta),
		`{"jsonrpc":"2.0","id":6,"method":"prompts/list","params":{`+procMeta+`}}`,
		`{"jsonrpc":"2.0","method":"notifications/progress","params":{`+procMeta+`}}`,
	)
	if len(r.answers) != 6 {
		t.Fatalf("%d answers, want 6:\n%s", len(r.answers), strings.Join(r.answers, "\n"))
	}
	disc, _ := procObj(t, r.answers[0])["result"].(map[string]any)
	if v, _ := json.Marshal(disc["supportedVersions"]); !strings.HasPrefix(string(v), `["2026-07-28"`) {
		t.Errorf("supportedVersions %s", v)
	}
	if got := procToolNames(t, r.answers[1]); strings.Join(got, ",") != strings.Join(procTools, ",") {
		t.Errorf("tools/list %q", got)
	}
	if !procRefused(t, r.answers[5]) {
		t.Errorf("prompts/list was not refused with the fixed error: %s", r.answers[5])
	}
	procClean(t, ws, r)
}

// TestMcpProcessRefusals runs the real binary through the refusals that need
// a real process: the exit code, the one vocabulary line, an empty standard
// output, and no path or caller text on standard error.
func TestMcpProcessRefusals(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plain-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "gone-"+procMarker)
	cases := []struct {
		name string
		env  []string
		args []string
		code int
		line string
	}{
		{"no flags", nil, nil, 4, "cdx mcp: --workspace DIR is required (absolute path)"},
		{"relative", nil, []string{"--workspace", "rel-" + procMarker}, 4, "cdx mcp: --workspace DIR is required (absolute path)"},
		{"root", nil, []string{"--workspace", "/"}, 4, "cdx mcp: --workspace DIR is required (absolute path)"},
		{"unknown flag", nil, []string{"--workspace", t.TempDir(), "--" + procMarker}, 4, "cdx mcp: invalid flag or argument"},
		{"operand", nil, []string{"--workspace", t.TempDir(), procMarker}, 4, "cdx mcp: invalid flag or argument"},
		{"missing directory", nil, []string{"--workspace", missing}, 2, "cdx mcp: workspace is not an existing directory"},
		{"a file", nil, []string{"--workspace", file}, 2, "cdx mcp: workspace is not an existing directory"},
		// MCPGODEBUG set at all, even empty, refuses before the SDK can
		// panic on it (internal/earlyenv, design note 20.7.2).
		{"MCPGODEBUG set", []string{"MCPGODEBUG=" + procMarker}, []string{"--workspace", t.TempDir()}, 4, "cdx mcp: MCPGODEBUG is set; refusing to start"},
		{"MCPGODEBUG empty", []string{"MCPGODEBUG="}, []string{"--workspace", t.TempDir()}, 4, "cdx mcp: MCPGODEBUG is set; refusing to start"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := procRun(t, c.env, c.args)
			wantLine := c.line
			wantLines := 1
			if c.line == "cdx mcp: --workspace DIR is required (absolute path)" || c.line == "cdx mcp: invalid flag or argument" {
				wantLine = c.line + "\ncdx mcp: Run \"cdx mcp --help\" for options."
				wantLines = 2
			}
			if r.code != c.code || strings.TrimRight(r.stderr, "\n") != wantLine || len(r.answers) != 0 {
				t.Errorf("exit %d stderr %q stdout %q; want exit %d stderr %q and no stdout", r.code, r.stderr, r.answers, c.code, wantLine)
			}
			if !strings.HasSuffix(r.stderr, "\n") || strings.Count(r.stderr, "\n") != wantLines || strings.Contains(r.stderr, procMarker) {
				t.Errorf("stderr does not match expected %d line(s) without caller text: %q", wantLines, r.stderr)
			}
		})
	}
}
