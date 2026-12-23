// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Transcripts: complete sessions of the real server (the test binary as a
// child process running the real Run on its real standard input and output,
// see run_test.go) for both protocol families the SDK serves, checked on the
// bytes that reach standard output (design note sections 2.2, 19.1 and 20).
//
//   - Handshake family (protocol 2025-11-25 and older): initialize, the
//     initialized notification, then requests.
//   - Stateless family (protocol 2026-07-28): no handshake; every request
//     carries its protocol version, client information and capabilities in
//     its "_meta" object.
//
// What every transcript pins: the capabilities are exactly {"tools":{}}; the
// tools/list answer has the five tools; a tools/call answer carries the same
// JSON as text and as structuredContent; an unknown tool is the one fixed
// JSON-RPC error that does not repeat the name the caller sent; invalid
// arguments are the fixed tool error that does not repeat the argument;
// nothing but JSON is ever written to standard output; and stderr stays
// empty. The supported-versions array is part of the golden, so an SDK
// upgrade that changes it fails here and is reviewed.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/mcptools"
)

// callMsg builds a tools/call request line. meta is "" for the handshake
// family or the _meta object (without braces) for the stateless family.
func callMsg(id int, tool, argsJSON, meta string) string {
	params := `"name":"` + tool + `","arguments":` + argsJSON
	if meta != "" {
		params += "," + meta
	}
	return `{"jsonrpc":"2.0","id":` + itoa(id) + `,"method":"tools/call","params":{` + params + "}}"
}

// itoa is strconv.Itoa without the import.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

// session runs the real server as a child process and plays msgs in order:
// each message that has an id is sent only AFTER the answer to the previous
// one has arrived (a message without an id, such as a notification, is sent
// at once). This is how a real MCP client behaves, and it keeps the one-call
// gate from answering BUSY; overlapping calls are pinned separately in
// TestTranscriptOverlappingCallsAreBusy. It returns the answers in order and
// requires every stdout line to be JSON, exit 0 and an empty stderr.
func session(t *testing.T, msgs ...string) []string {
	t.Helper()
	out, code, stderr := playSession(t, msgs...)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	return out
}

// playSession is session without the check of the end: it returns the answers
// that arrived, the exit code and the stderr text. A message that starts with
// "[" (a JSON-RPC batch) is sent without waiting for an answer, because the
// server may end the session instead of answering it.
func playSession(t *testing.T, msgs ...string) ([]string, int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	// The child gets only its role variables: no host environment leaks in.
	cmd.Env = []string{runChildRole + "=1", runChildWorkspaceEnv + "=" + t.TempDir()}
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
	answers := make(chan string)
	go func() {
		rd := bufio.NewReaderSize(so, 1<<20)
		for {
			l, err := rd.ReadString('\n')
			if l != "" {
				answers <- strings.TrimRight(l, "\n")
			}
			if err != nil {
				close(answers)
				return
			}
		}
	}()
	var out []string
	for _, m := range msgs {
		if _, err := io.WriteString(in, m+"\n"); err != nil {
			t.Fatalf("write: %v", err)
		}
		if !strings.Contains(m, `"id":`) || strings.HasPrefix(m, "[") {
			continue
		}
		select {
		case l, ok := <-answers:
			if !ok {
				_ = cmd.Wait()
				t.Fatalf("the server ended the session before answering %.60q (exit %d, stderr %q)", m, cmd.ProcessState.ExitCode(), se.String())
			}
			out = append(out, l)
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("no answer to %.60q within 10 s", m)
		}
	}
	_ = in.Close()
	var extra []string
	for l := range answers {
		extra = append(extra, l)
	}
	out = append(out, extra...)
	_ = cmd.Wait()
	for _, l := range out {
		var v any
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			t.Fatalf("stdout line is not JSON: %.100q", l)
		}
	}
	return out, cmd.ProcessState.ExitCode(), se.String()
}

// toolNames returns the names in a tools/list result, in order.
func toolNames(t *testing.T, res map[string]any) []string {
	t.Helper()
	var names []string
	for _, x := range res["tools"].([]any) {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	return names
}

// wantTools is the exact tool list, in the order the SDK answers it.
var wantTools = []string{"cdx_explain_error", "cdx_get_schema", "cdx_inspect_step", "cdx_scaffold_plan", "cdx_validate_scenario"}

// capsOf returns the capabilities object of an initialize or discover result
// as compact JSON.
func capsOf(res map[string]any) string {
	b, _ := json.Marshal(res["capabilities"])
	return string(b)
}

// checkCall validates a successful or failed tools/call answer and returns
// its result.
func checkCall(t *testing.T, line string, wantErr bool) map[string]any {
	t.Helper()
	m := decode(t, line)
	if errorOf(m) != nil {
		t.Fatalf("JSON-RPC error: %s", line)
	}
	res := resultOf(m)
	content := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content blocks: %s", line)
	}
	text := content[0].(map[string]any)["text"].(string)
	isErr, _ := res["isError"].(bool)
	if isErr != wantErr {
		t.Fatalf("isError %v, want %v: %s", isErr, wantErr, line)
	}
	if wantErr {
		if _, has := res["structuredContent"]; has {
			t.Fatalf("an error result has structuredContent: %s", line)
		}
		return res
	}
	var fromText any
	if err := json.Unmarshal([]byte(text), &fromText); err != nil {
		t.Fatalf("text block is not JSON: %v", err)
	}
	if !reflect.DeepEqual(fromText, res["structuredContent"]) {
		t.Fatalf("text and structuredContent differ: %s", line)
	}
	return res
}

// TestTranscriptHandshake is a whole session of the handshake family.
func TestTranscriptHandshake(t *testing.T) {
	out := session(t,
		msgInit25, msgInited, msgList,
		callMsg(3, "cdx_explain_error", `{"code":"CONTRACT_NOT_FOUND"}`, ""),
		callMsg(4, "cdx_explain_error", `{"code":"has a / slash and PRIVATE-MARKER"}`, ""),
		callMsg(5, "cdx_no_such_tool_PRIVATE-MARKER", `{}`, ""),
		callMsg(6, "cdx_get_schema", `{"name":"report.v1"}`, ""),
	)
	init := resultOf(decode(t, out[0]))
	info, _ := init["serverInfo"].(map[string]any)
	if init["protocolVersion"] != "2025-11-25" || info["name"] != "cdx-mcp" || capsOf(init) != `{"tools":{}}` {
		t.Errorf("initialize result: %s", out[0])
	}
	if got := toolNames(t, resultOf(decode(t, out[1]))); !reflect.DeepEqual(got, wantTools) {
		t.Errorf("tools/list: %q, want %q", got, wantTools)
	}
	checkCall(t, out[2], false)
	// Invalid arguments: the fixed tool error, no echo of the argument.
	bad := checkCall(t, out[3], true)
	text := bad["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(text, "PRIVATE-MARKER") || !strings.Contains(text, "CDX-E-MCP-INPUT") {
		t.Errorf("invalid-argument text: %s", text)
	}
	// Unknown tool: the fixed JSON-RPC error, no echo of the name.
	e := errorOf(decode(t, out[4]))
	if e == nil || e["code"] != float64(-32602) || e["message"] != "unknown tool" || strings.Contains(out[4], "PRIVATE-MARKER") {
		t.Errorf("unknown tool answer: %s", out[4])
	}
	checkCall(t, out[5], false)
}

// TestTranscriptStateless is a whole session of the 2026-07-28 family.
func TestTranscriptStateless(t *testing.T) {
	out := session(t,
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+metaOK+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+metaOK+`}}`,
		callMsg(3, "cdx_explain_error", `{"code":"CONTRACT_NOT_FOUND"}`, metaOK),
		callMsg(4, "cdx_no_such_tool_PRIVATE-MARKER", `{}`, metaOK),
		callMsg(5, "cdx_explain_error", `{"code":"x PRIVATE-MARKER"}`, metaOK),
	)
	disc := resultOf(decode(t, out[0]))
	if got, _ := json.Marshal(disc["supportedVersions"]); string(got) != `["2026-07-28","2025-11-25","2025-06-18","2025-03-26","2024-11-05"]` {
		t.Errorf("supportedVersions = %s", got)
	}
	if capsOf(disc) != `{"tools":{}}` {
		t.Errorf("discover capabilities = %s", capsOf(disc))
	}
	if got := toolNames(t, resultOf(decode(t, out[1]))); !reflect.DeepEqual(got, wantTools) {
		t.Errorf("tools/list: %q", got)
	}
	checkCall(t, out[2], false)
	if e := errorOf(decode(t, out[3])); e == nil || e["message"] != "unknown tool" || strings.Contains(out[3], "PRIVATE-MARKER") {
		t.Errorf("unknown tool answer: %s", out[3])
	}
	bad := checkCall(t, out[4], true)
	if strings.Contains(bad["content"].([]any)[0].(map[string]any)["text"].(string), "PRIVATE-MARKER") {
		t.Error("the invalid argument was echoed")
	}
}

// TestTranscriptVersionsAndEdges pins the remaining measured behaviour.
func TestTranscriptVersionsAndEdges(t *testing.T) {
	t.Run("initialize answers 2025-11-25 for any requested version", func(t *testing.T) {
		for _, v := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28", "2030-01-01", "1999-01-01"} {
			out := session(t, strings.Replace(msgInit25, "2025-11-25", v, 1))
			res := resultOf(decode(t, out[0]))
			if res["protocolVersion"] == nil || capsOf(res) != `{"tools":{}}` {
				t.Errorf("requested %s: %s", v, out[0])
			}
			if v == "2026-07-28" || v == "2030-01-01" || v == "1999-01-01" {
				if res["protocolVersion"] != "2025-11-25" {
					t.Errorf("requested %s, answered %v", v, res["protocolVersion"])
				}
			}
		}
	})
	t.Run("a request before initialize is -32600", func(t *testing.T) {
		out := session(t, msgList)
		if e := errorOf(decode(t, out[0])); e == nil || e["code"] != float64(-32600) {
			t.Errorf("answer: %s", out[0])
		}
	})
	t.Run("an unknown method is -32601 and does not end the session", func(t *testing.T) {
		out := session(t, msgInit25, msgInited, `{"jsonrpc":"2.0","id":2,"method":"nope/x"}`, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
		if e := errorOf(decode(t, out[1])); e == nil || e["code"] != float64(-32601) {
			t.Errorf("answer: %s", out[1])
		}
		if resultOf(decode(t, out[2])) == nil {
			t.Errorf("the session ended early: %s", out[2])
		}
	})
	// Methods the server does not offer (resources/*, prompts/*, completion,
	// logging, subscriptions, and the notifications other than
	// notifications/initialized) are refused by the method gate with one
	// fixed error; the transcripts of that, in both protocol families, and
	// the answers the SDK gives before the gate runs, are in methods_test.go
	// (slice S5c; design note 20.7). This replaces the S5b subtest that
	// pinned the SDK's empty lists for resources/list and prompts/list.
	// RECORDED FINDING (S5b, SDK v1.9.1): a JSON-RPC batch sent after the
	// handshake has negotiated 2025-11-25 is not answered; the SDK ends the
	// session with an error, which the server maps to V12 and exit 4 (nothing
	// on stdout for the batch). (The S5a spike, which fed all lines at once,
	// saw the batch answered because it was read before the handshake had
	// finished; that was a race, not a feature.) Batches are not supported.
	t.Run("a batch after the handshake ends the session: V12, exit 4", func(t *testing.T) {
		out, code, stderr := playSession(t, msgInit25, msgInited, `[`+msgList+`]`)
		if code != 4 || stderr != lineV12+"\n" || len(out) != 1 {
			t.Errorf("exit %d stderr %q answers %q", code, stderr, out)
		}
	})
}

// TestTranscriptOverlappingCallsAreBusy pins, on the wire, the one-call gate
// of design note 11.4: while one tool call is running, a second call that
// arrives is answered at once with the fixed CDX-E-MCP-BUSY result, and the
// first call still completes normally. The server runs in this process on
// pipes (an mcp.IOTransport) with one tool replaced by a function that
// blocks until released, so the overlap is certain, not a matter of timing.
func TestTranscriptOverlappingCallsAreBusy(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	cfg := serverConfig{
		ws:      ttWorkspace(t, nil),
		policy:  DefaultPolicy(),
		timeout: 30 * time.Second,
		specs: withRun("cdx_get_schema", func(*mcpfs.Workspace, json.RawMessage) ([]byte, *mcptools.ToolError) {
			entered <- struct{}{}
			<-release
			return []byte("{}"), nil
		}),
	}
	srvIn, clientOut := io.Pipe()
	clientIn, srvOut := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- newToolServer(cfg).Run(ctx, &mcp.IOTransport{Reader: srvIn, Writer: srvOut})
	}()
	answers := make(chan string, 8)
	go func() {
		rd := bufio.NewReader(clientIn)
		for {
			l, err := rd.ReadString('\n')
			if l != "" {
				answers <- strings.TrimRight(l, "\n")
			}
			if err != nil {
				close(answers)
				return
			}
		}
	}()
	send := func(m string) {
		if _, err := io.WriteString(clientOut, m+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	next := func() string {
		select {
		case l, ok := <-answers:
			if !ok {
				t.Fatal("server closed its output")
			}
			return l
		case <-time.After(10 * time.Second):
			t.Fatal("no answer within 10 s")
			return ""
		}
	}
	send(msgInit25)
	next()
	send(msgInited)
	send(callMsg(2, "cdx_get_schema", `{"name":"report.v1"}`, ""))
	<-entered // the first call is inside its handler and holds the slot
	send(callMsg(3, "cdx_get_schema", `{"name":"report.v1"}`, ""))
	busy := next() // the only possible answer now: the first call is blocked
	m := decode(t, busy)
	if m["id"] != float64(3) {
		t.Fatalf("expected the answer to call 3 first: %s", busy)
	}
	res := checkCall(t, busy, true)
	if got := res["content"].([]any)[0].(map[string]any)["text"].(string); got != fixedText(mcptools.CodeBusy) {
		t.Fatalf("overlapping call: %s", got)
	}
	close(release)
	first := next()
	if decode(t, first)["id"] != float64(2) {
		t.Fatalf("expected the answer to call 2: %s", first)
	}
	checkCall(t, first, false)
	_ = clientOut.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("session ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("session did not end after input closed")
	}
}
