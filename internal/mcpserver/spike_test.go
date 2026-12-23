// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// The S5a spike tests (M4 plan questions Q-M4-2, Q-M4-3, Q-M4-4 and Q-M4-4a;
// design note section 11.1 and the "S5a spike results" in section 19).
//
// A spike answers "what does SDK v1.9.1 actually do?" before the adapter
// of slice S5b is written on top of it. Each test below runs the real
// code against the real SDK and PINS the observed behaviour as assertions,
// so that a later SDK bump (which needs a new intake anyway) that changes
// any of it fails here and forces the adapter and the golden transcripts
// to be reviewed. Where the SDK's behaviour is something S5b must work
// around, the test comment says "S5b MUST" and the design note repeats it.
//
// Two kinds of session are used:
//
//   - in-process: a test server (the skeleton plus one test-only tool)
//     and an SDK client joined by in-memory transports; used where the
//     question is about the SDK's tool machinery;
//   - process level: the test binary re-executes itself as a child that
//     runs [Run] on its real standard input and output (see [TestMain]),
//     and the test speaks raw JSON-RPC lines to it; used where the question
//     is about the wire (bytes on stdout, exit behaviour, size cap).
//
// The child maps the session's error to exit status 4 for these tests only;
// the real mapping (vocabulary V6, V12 and exit codes) is slice S5c.
// Test files are not scanned by the guards (G1 and G2 scan production
// code), so the test-only use of os/exec here does not touch them.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spinnaker-wind/canton-dx/internal/version"
)

// spikeChildEnv selects the child role of the test binary.
const spikeChildEnv = "CDX_SPIKE_CHILD"

// TestMain makes the test binary double as the spike child: with
// CDX_SPIKE_CHILD=1 it serves MCP on standard input and output and exits
// (0 for a clean end of input, 4 with the error text on stderr otherwise),
// otherwise it runs the tests.
func TestMain(m *testing.M) {
	if os.Getenv(spikeChildEnv) == "1" {
		if err := run(context.Background(), stdioTransport()); err != nil {
			fmt.Fprintf(os.Stderr, "child: %v\n", err)
			os.Exit(4)
		}
		os.Exit(0)
	}
	if os.Getenv(runChildRole) == "1" {
		runChildMain()
	}
	os.Exit(m.Run())
}

// newServer builds the S5a skeleton server: explicit empty capabilities and
// no tools. Since slice S5b it is test-only: the spikes below measure the
// SDK on this bare server, which keeps their findings independent of the
// tool adapter. The production server is newToolServer.
func newServer() *mcp.Server {
	return mcp.NewServer(
		&mcp.Implementation{Name: serverName, Version: version.Version},
		&mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{}},
	)
}

// run serves one session of the skeleton server on t.
func run(ctx context.Context, t mcp.Transport) error {
	return newServer().Run(ctx, t)
}

// childResult is what one process-level session produced.
type childResult struct {
	// stdout holds the stdout lines, without the newline.
	stdout []string
	// stderr is the child's whole standard error text.
	stderr string
	// exit is the child's exit status.
	exit int
	// endedEarly is true when the child closed stdout before want lines
	// arrived (it ended the session on its own).
	endedEarly bool
	// maxRSSKiB is the child's peak resident set in KiB (Linux units), or
	// 0 when the platform does not report it.
	maxRSSKiB int64
}

// runChild starts the child, calls feed with its stdin (feed writes the
// input and must not close it), waits for want stdout lines (at most 10
// seconds), then closes stdin and waits for the exit. A client that keeps
// stdin open until it has its answers is how real MCP clients behave; a
// pre-filled pipe would let the server see end of input before it replies.
func runChild(t *testing.T, want int, feed func(io.Writer)) childResult {
	t.Helper()
	return runChildEnv(t, []string{spikeChildEnv + "=1"}, want, feed)
}

// runChildEnv is runChild with the child's whole environment given (the role
// variable included): no host environment leaks into the child.
func runChildEnv(t *testing.T, env []string, want int, feed func(io.Writer)) childResult {
	t.Helper()
	cmd := exec.Command(os.Args[0])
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
	go feed(in)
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
	res := childResult{}
	deadline := time.After(10 * time.Second)
loop:
	for len(res.stdout) < want {
		select {
		case l, ok := <-lines:
			if !ok {
				res.endedEarly = true
				break loop
			}
			res.stdout = append(res.stdout, l)
		case <-deadline:
			break loop
		}
	}
	_ = in.Close()
	for l := range lines {
		res.stdout = append(res.stdout, l)
	}
	_ = cmd.Wait()
	res.stderr = se.String()
	res.exit = cmd.ProcessState.ExitCode()
	if runtime.GOOS == "linux" {
		res.maxRSSKiB = reflect.ValueOf(cmd.ProcessState.SysUsage()).Elem().FieldByName("Maxrss").Int()
	}
	return res
}

// lines returns a feed function that writes each line plus a newline.
func lines(ls ...string) func(io.Writer) {
	return func(w io.Writer) {
		for _, l := range ls {
			if _, err := io.WriteString(w, l+"\n"); err != nil {
				return
			}
		}
	}
}

// Wire messages used by several spikes. The legacy (handshake) family sends
// initialize and then notifications/initialized; the stateless family of
// protocol 2026-07-28 sends no handshake and carries its identity in the
// "_meta" object of every request.
const (
	msgInit25 = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"c","version":"0"}}}`
	msgInit26 = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"c","version":"0"}}}`
	msgInited = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	msgList   = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	// metaOK and metaFuture are the per-request metadata of the stateless family.
	metaOK     = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"c","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}`
	metaFuture = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2030-01-01","io.modelcontextprotocol/clientInfo":{"name":"c","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}`
)

// decode parses one stdout line as a JSON object.
func decode(t *testing.T, line string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatalf("stdout line is not a JSON object: %q: %v", line, err)
	}
	return m
}

// errorOf returns the "error" object of a response line, or nil.
func errorOf(m map[string]any) map[string]any {
	e, _ := m["error"].(map[string]any)
	return e
}

// resultOf returns the "result" object of a response line, or nil.
func resultOf(m map[string]any) map[string]any {
	r, _ := m["result"].(map[string]any)
	return r
}

// TestSpikeCapabilities answers Q-M4-4 (capabilities). Measured at v1.9.1:
//
//   - a nil Capabilities advertises {"logging":{}} "for historical reasons"
//     (the SDK's own words), which a read-only tool server must not offer;
//   - an empty non-nil value switches that off; a registered tool then adds
//     {"tools":{"listChanged":true}};
//   - an explicit Tools value overrides the inferred one, and a
//     listChanged of false is serialized as {"tools":{}} (the field is
//     omitted when false), which is the shape the five-tool server must
//     advertise (X1: capabilities exactly "tools", listChanged false).
//
// So S5b MUST set Capabilities explicitly with a non-nil Tools value, and
// the golden transcript has {"tools":{}}, not {"tools":{"listChanged":false}}.
func TestSpikeCapabilities(t *testing.T) {
	type echoIn struct {
		S string `json:"s"`
	}
	type echoOut struct {
		R string `json:"r"`
	}
	tool := func(s *mcp.Server) {
		mcp.AddTool(s, &mcp.Tool{Name: "echo", Description: "test tool"},
			func(context.Context, *mcp.CallToolRequest, echoIn) (*mcp.CallToolResult, echoOut, error) {
				return nil, echoOut{}, nil
			})
	}
	cases := []struct {
		name string
		caps *mcp.ServerCapabilities
		tool bool
		want string
	}{
		{"nil, no tool", nil, false, `{"logging":{}}`},
		{"nil, one tool", nil, true, `{"logging":{},"tools":{"listChanged":true}}`},
		{"empty, no tool", &mcp.ServerCapabilities{}, false, `{}`},
		{"empty, one tool", &mcp.ServerCapabilities{}, true, `{"tools":{"listChanged":true}}`},
		{"Tools{false}, one tool", &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: false}}, true, `{"tools":{}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			s := mcp.NewServer(&mcp.Implementation{Name: "spike", Version: "0"}, &mcp.ServerOptions{Capabilities: c.caps})
			if c.tool {
				tool(s)
			}
			ct, st := mcp.NewInMemoryTransports()
			go func() { _ = s.Run(ctx, st) }()
			cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, nil).Connect(ctx, ct, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cs.Close() }()
			got, _ := json.Marshal(cs.InitializeResult().Capabilities)
			if string(got) != c.want {
				t.Errorf("capabilities = %s, want %s", got, c.want)
			}
		})
	}
	// The skeleton itself advertises nothing.
	cs, _ := connectInMemory(t)
	defer func() { _ = cs.Close() }()
	if got, _ := json.Marshal(cs.InitializeResult().Capabilities); string(got) != `{}` {
		t.Errorf("skeleton capabilities = %s, want {}", got)
	}
}

// TestSpikeValidationFailure answers Q-M4-2. A test-only tool is registered
// with the generic mcp.AddTool on the skeleton. Measured at v1.9.1:
//
//   - the generic AddTool infers "additionalProperties": false for the
//     input and the output schema, and lists every non-omitempty field as
//     required;
//   - an argument that fails the schema (wrong type, missing field, extra
//     property, non-integer number, non-object) is NOT a JSON-RPC error: the
//     call returns a normal result with isError true and one text content
//     block that begins with `validating "arguments":`;
//   - an unknown tool name IS a JSON-RPC error (code -32602, message
//     `unknown tool "<name>"`);
//   - the SDK's validation message QUOTES THE CALLER'S VALUE ("x has type
//     string" for a string given where an integer is wanted, and the
//     names of extra properties). S5b MUST therefore intercept the
//     validation failure (the tool handler's input type is permissive and
//     the handler validates, or a middleware replaces the text) so that the
//     result carries a fixed CDX-E-MCP-INPUT message and no caller text
//     (design note section 9: "messages never contain input text").
//
// The same test pins that text, so a fix on the SDK side shows up here.
func TestSpikeValidationFailure(t *testing.T) {
	type in struct {
		N int    `json:"n"`
		S string `json:"s"`
	}
	type out struct {
		R string `json:"r"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := newServer()
	mcp.AddTool(s, &mcp.Tool{Name: "echo", Description: "test tool"},
		func(_ context.Context, _ *mcp.CallToolRequest, a in) (*mcp.CallToolResult, out, error) {
			return nil, out{R: a.S}, nil
		})
	ct, st := mcp.NewInMemoryTransports()
	go func() { _ = s.Run(ctx, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	lt, err := cs.ListTools(ctx, nil)
	if err != nil || len(lt.Tools) != 1 {
		t.Fatalf("list: %v %+v", err, lt)
	}
	schema, _ := json.Marshal(lt.Tools[0].InputSchema)
	if want := `{"additionalProperties":false,"properties":{"n":{"type":"integer"},"s":{"type":"string"}},"required":["n","s"],"type":"object"}`; string(schema) != want {
		t.Errorf("inferred input schema = %s, want %s", schema, want)
	}

	cases := []struct {
		name string
		args any
		// want is a substring of the text of the isError result.
		want string
	}{
		{"wrong type", map[string]any{"n": "CALLERVALUE", "s": "x"}, `validating /properties/n: type: CALLERVALUE has type "string", want "integer"`},
		{"missing field", map[string]any{"s": "x"}, `missing properties: ["n"]`},
		{"extra property", map[string]any{"n": 1, "s": "x", "CALLERNAME": 1}, `unexpected additional properties ["CALLERNAME"]`},
		{"non-integer number", map[string]any{"n": 1.5, "s": "x"}, `1.5 has type "number", want "integer"`},
		{"non-object", []any{1}, `unmarshaling arguments`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: c.args})
			if err != nil {
				t.Fatalf("a validation failure is an isError result, not a protocol error; got %v", err)
			}
			if !res.IsError || len(res.Content) != 1 {
				t.Fatalf("want one isError content block, got %+v", res)
			}
			text := res.Content[0].(*mcp.TextContent).Text
			if !strings.HasPrefix(text, `validating "arguments":`) || !strings.Contains(text, c.want) {
				t.Errorf("validation text = %q, want prefix and substring %q", text, c.want)
			}
		})
	}
	t.Run("valid call", func(t *testing.T) {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"n": 1, "s": "hi"}})
		if err != nil || res.IsError {
			t.Fatalf("valid call failed: %v %+v", err, res)
		}
		if b, _ := json.Marshal(res.StructuredContent); string(b) != `{"r":"hi"}` {
			t.Errorf("structuredContent = %s", b)
		}
	})
	t.Run("unknown tool", func(t *testing.T) {
		_, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "nope", Arguments: map[string]any{}})
		if err == nil || !strings.Contains(err.Error(), `unknown tool "nope"`) {
			t.Errorf("unknown tool error = %v", err)
		}
	})
}

// TestSpikeProtocolFamilies answers Q-M4-3, over the real wire. Measured at
// v1.9.1 with the skeleton (no tool):
//
// Legacy handshake family (protocol 2025-11-25 and older):
//   - initialize answers protocolVersion "2025-11-25" and serverInfo
//     {name "cdx-mcp", version <cdx version>};
//   - a client asking for 2026-07-28 in initialize is answered 2025-11-25
//     (the handshake never negotiates into the new protocol), and an
//     unknown future version is answered the same way: initialize never
//     fails on version;
//   - tools/list before initialize is refused with -32600 "invalid during
//     session initialization".
//
// Stateless family (protocol 2026-07-28, no handshake, identity in the
// request's _meta):
//   - server/discover WITHOUT that _meta is -32601 (method not found);
//   - with a complete _meta it answers supportedVersions
//     ["2026-07-28","2025-11-25","2025-06-18","2025-03-26","2024-11-05"]
//     and the capabilities, plus resultType "complete", ttlMs 0 and
//     cacheScope "public";
//   - a complete _meta naming an unsupported version is an
//     UnsupportedProtocolVersionError: code -32022, data {supported, requested};
//   - tools/list with the _meta works with no handshake, and its result and
//     _meta carry the serverInfo; ping is -32601 in this family;
//   - a stateless request on a connection that has also done the handshake
//     is accepted.
//
// JSON-RPC batch (an array of requests): CORRECTED by the S5a hotfix. The
// S5a text said a batch is accepted and answered with an array. That was
// only ever observed because the spike wrote initialize, initialized and
// the batch back to back, and the batch was sometimes read before the SDK
// had recorded the negotiated version (a read race). Once the handshake
// has negotiated 2025-11-25, SDK v1.9.1 refuses the batch and ends the
// session; see the subtest "batch after the handshake is refused".
//
// Decision for S5b: serve both families (plan default Q5), set no
// SupportedProtocolVersions restriction, and have golden transcripts for
// both. The version list is part of the golden, so an SDK bump shows.
func TestSpikeProtocolFamilies(t *testing.T) {
	one := func(t *testing.T, msgs ...string) []string {
		t.Helper()
		// want counts the messages that have an id: notifications get no answer.
		want := 0
		for _, m := range msgs {
			if strings.Contains(m, `"id":`) {
				want++
			}
		}
		r := runChild(t, want, lines(msgs...))
		if r.exit != 0 || r.stderr != "" {
			t.Fatalf("exit %d stderr %q", r.exit, r.stderr)
		}
		return r.stdout
	}
	t.Run("handshake 2025-11-25", func(t *testing.T) {
		out := one(t, msgInit25, msgInited, msgList)
		if len(out) != 2 {
			t.Fatalf("want 2 responses, got %q", out)
		}
		res := resultOf(decode(t, out[0]))
		info, _ := res["serverInfo"].(map[string]any)
		if res["protocolVersion"] != "2025-11-25" || info["name"] != "cdx-mcp" {
			t.Errorf("initialize result = %v", res)
		}
		if got, _ := json.Marshal(res["capabilities"]); string(got) != "{}" {
			t.Errorf("capabilities = %s", got)
		}
		if tools, ok := resultOf(decode(t, out[1]))["tools"].([]any); !ok || len(tools) != 0 {
			t.Errorf("tools/list result = %s", out[1])
		}
	})
	t.Run("initialize never negotiates into 2026-07-28", func(t *testing.T) {
		for _, msg := range []string{msgInit26, strings.Replace(msgInit26, "2026-07-28", "2030-01-01", 1), strings.Replace(msgInit26, "2026-07-28", "1999-01-01", 1)} {
			out := one(t, msg)
			if v := resultOf(decode(t, out[0]))["protocolVersion"]; v != "2025-11-25" {
				t.Errorf("initialize answered protocolVersion %v for %s", v, msg)
			}
		}
	})
	t.Run("legacy request before initialize", func(t *testing.T) {
		e := errorOf(decode(t, one(t, msgList)[0]))
		if e == nil || e["code"] != float64(-32600) || !strings.Contains(e["message"].(string), "invalid during session initialization") {
			t.Errorf("error = %v", e)
		}
	})
	t.Run("server/discover needs the per-request metadata", func(t *testing.T) {
		e := errorOf(decode(t, one(t, `{"jsonrpc":"2.0","id":1,"method":"server/discover"}`)[0]))
		if e == nil || e["code"] != float64(-32601) {
			t.Errorf("error without _meta = %v", e)
		}
		res := resultOf(decode(t, one(t, `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+metaOK+`}}`)[0]))
		if got, _ := json.Marshal(res["supportedVersions"]); string(got) != `["2026-07-28","2025-11-25","2025-06-18","2025-03-26","2024-11-05"]` {
			t.Errorf("supportedVersions = %s", got)
		}
		if got, _ := json.Marshal(res["capabilities"]); string(got) != "{}" || res["resultType"] != "complete" || res["cacheScope"] != "public" {
			t.Errorf("discover result = %v", res)
		}
	})
	t.Run("unsupported version in the metadata", func(t *testing.T) {
		e := errorOf(decode(t, one(t, `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+metaFuture+`}}`)[0]))
		data, _ := e["data"].(map[string]any)
		if e["code"] != float64(-32022) || data["requested"] != "2030-01-01" || len(data["supported"].([]any)) != 5 {
			t.Errorf("error = %v", e)
		}
	})
	t.Run("stateless tools/list and ping", func(t *testing.T) {
		res := resultOf(decode(t, one(t, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{`+metaOK+`}}`)[0]))
		meta, _ := res["_meta"].(map[string]any)
		info, _ := meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
		if res["resultType"] != "complete" || info["name"] != "cdx-mcp" {
			t.Errorf("stateless tools/list = %v", res)
		}
		e := errorOf(decode(t, one(t, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{`+metaOK+`}}`)[0]))
		if e == nil || e["code"] != float64(-32601) {
			t.Errorf("stateless ping = %v", e)
		}
	})
	t.Run("stateless request after a handshake", func(t *testing.T) {
		out := one(t, msgInit25, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+metaOK+`}}`)
		if resultOf(decode(t, out[1])) == nil {
			t.Errorf("response = %s", out[1])
		}
	})
	t.Run("unknown method", func(t *testing.T) {
		out := one(t, msgInit25, msgInited, `{"jsonrpc":"2.0","id":2,"method":"nope/x"}`)
		if e := errorOf(decode(t, out[1])); e == nil || e["code"] != float64(-32601) {
			t.Errorf("unknown method = %v", e)
		}
	})
	// "batch after the handshake is refused" (renamed from "batch is
	// accepted" by the S5a hotfix, because the old expectation was wrong).
	//
	// Why the old subtest was flaky. It used "one", which writes every line
	// back to back, and required exit 0 and a second stdout line that starts
	// with "[". SDK v1.9.1 decides whether a batch is allowed from the
	// protocol version recorded on the connection, and that record is only
	// filled in when initialize has been handled:
	//
	//   - mcp/transport.go ioConn.Read reads one line, splits it with
	//     readBatch, then copies t.protocolVersion under t.sessionMu and, if
	//     the line was a batch and protocolVersion >= "2025-06-18", returns
	//     the error "JSON-RPC batching is not supported in 2025-06-18 and
	//     later (request version: ...)". A Read error ends the session, so
	//     [Run] returns it and the child exits 4 with that text on stderr.
	//   - Before initialize, t.protocolVersion is "" (the zero value), and
	//     "" >= "2025-06-18" is false, so a batch read before initialize is
	//     accepted and answered as an array.
	//   - mcp/server.go ServerSession.initialize stores the negotiated
	//     version through updateState, and updateState calls
	//     ioConn.serverSessionUpdated, which sets t.protocolVersion, BEFORE
	//     initialize returns its result. The result is written to stdout
	//     only after the handler returns. So once the client has READ the
	//     initialize response, the connection has certainly recorded the
	//     negotiated version.
	//
	// With the three lines written back to back, whether the batch was read
	// before or after that record was a matter of scheduling. On the box
	// the batch was nearly always read first and so ACCEPTED (the earlier
	// pipelined version of this subtest passed 100 runs out of 100, which
	// is the result the S5a spike pinned); only on a slower or loaded
	// machine, such as a CI runner, did the handshake finish first, and then
	// the batch was REFUSED and the subtest failed. (An earlier wording of
	// this comment had the two outcomes the wrong way round.)
	//
	// The fix is explicit ordering. The subtest writes initialize and waits
	// for its response, then writes initialized, then the batch. From that
	// point the negotiated version is 2025-11-25 (msgInit25 asks for
	// 2025-11-25, which the server supports, so negotiatedVersion returns it;
	// mcp/shared.go), and 2025-11-25 >= 2025-06-18, so the SDK guarantees
	// the refusal. notifications/initialized also calls updateState, but it
	// does not change NegotiatedProtocolVersion, so it cannot undo the
	// record. The batch is therefore refused on every run.
	//
	// What is asserted: the initialize response negotiates 2025-11-25; the
	// batch gets no answer at all (stdout closes with only the initialize
	// response); the child exits 4; and stderr is exactly the child's
	// prefix plus the SDK's error text for request version 2025-11-25. The
	// exact text is pinned so that an SDK bump that changes it is reviewed.
	t.Run("batch after the handshake is refused", func(t *testing.T) {
		cmd := exec.Command(os.Args[0])
		// Same child role and environment rule as runChild.
		cmd.Env = []string{spikeChildEnv + "=1"}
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
		// out carries every stdout line; it is closed when the child closes
		// stdout, which happens when the session ends.
		out := make(chan string, 8)
		go func() {
			rd := bufio.NewReaderSize(so, 1<<20)
			for {
				l, err := rd.ReadString('\n')
				if l != "" {
					out <- strings.TrimRight(l, "\n")
				}
				if err != nil {
					close(out)
					return
				}
			}
		}()
		// fail kills the child and stops the subtest, so a hung child never
		// leaves a process behind.
		fail := func(format string, args ...any) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf(format, args...)
		}
		// Step 1: initialize, then wait for its response. Reading the
		// response is the ordering point: it proves the negotiated version
		// has been recorded on the connection (see above).
		if _, err := io.WriteString(in, msgInit25+"\n"); err != nil {
			fail("write initialize: %v", err)
		}
		var initLine string
		select {
		case l, ok := <-out:
			if !ok {
				fail("stdout closed before the initialize response")
			}
			initLine = l
		case <-time.After(10 * time.Second):
			fail("no initialize response within 10 seconds")
		}
		if v := resultOf(decode(t, initLine))["protocolVersion"]; v != "2025-11-25" {
			t.Errorf("initialize answered protocolVersion %v, want 2025-11-25", v)
		}
		// Step 2: the initialized notification, then step 3: the batch.
		// Both are written only now, after the ordering point.
		if _, err := io.WriteString(in, msgInited+"\n"+"["+msgList+"]\n"); err != nil {
			fail("write initialized and batch: %v", err)
		}
		// The refusal ends the session, so stdout closes. Any line here
		// would be an answer to the batch, which must not happen.
		var extra []string
		closed := false
		deadline := time.After(10 * time.Second)
		for !closed {
			select {
			case l, ok := <-out:
				if !ok {
					closed = true
				} else {
					extra = append(extra, l)
				}
			case <-deadline:
				fail("the session did not end within 10 seconds after the batch")
			}
		}
		_ = in.Close()
		_ = cmd.Wait()
		if len(extra) != 0 {
			t.Errorf("the batch was answered: %q", extra)
		}
		const wantErr = "child: JSON-RPC batching is not supported in 2025-06-18 and later (request version: 2025-11-25)\n"
		if code := cmd.ProcessState.ExitCode(); code != 4 || se.String() != wantErr {
			t.Errorf("exit %d stderr %q, want exit 4 stderr %q", code, se.String(), wantErr)
		}
	})
}

// TestSpikeStdoutDiscipline answers Q-M4-4 (stdout and failure behaviour).
// Measured at v1.9.1, over the real process:
//
//   - every stdout line of every session above, including the failing ones
//     below, is one valid JSON object; nothing else is ever written to
//     stdout, and stderr is empty in every session that ends cleanly (the
//     default logger discards);
//   - end of input after a handshake ends the session with a nil error, exit 0;
//   - a line that is not JSON ends the session with an error from
//     encoding/json (text not pinned here, it is the standard library's) and
//     nothing is written to stdout for that line;
//   - a valid JSON message followed by trailing text ends the session with
//     "invalid trailing data at the end of stream" (pinned);
//   - an unknown method does not end the session.
//
// S5b/S5c: any Run error that is neither the oversize error (V6) nor a
// recovered panic is vocabulary line V12 with exit 4.
func TestSpikeStdoutDiscipline(t *testing.T) {
	allJSON := func(t *testing.T, r childResult) {
		t.Helper()
		for _, l := range r.stdout {
			var v any
			if err := json.Unmarshal([]byte(l), &v); err != nil {
				t.Errorf("stdout line is not JSON: %q", l)
			}
		}
	}
	t.Run("clean end of input", func(t *testing.T) {
		r := runChild(t, 1, lines(msgInit25, msgInited))
		allJSON(t, r)
		if r.exit != 0 || r.stderr != "" {
			t.Errorf("exit %d stderr %q", r.exit, r.stderr)
		}
	})
	t.Run("not json", func(t *testing.T) {
		r := runChild(t, 1, lines(msgInit25, msgInited, "not json", msgList))
		allJSON(t, r)
		if r.exit != 4 || !strings.HasPrefix(r.stderr, "child: invalid character") {
			t.Errorf("exit %d stderr %q", r.exit, r.stderr)
		}
	})
	t.Run("trailing text", func(t *testing.T) {
		r := runChild(t, 1, lines(msgInit25, msgInited, msgList+" xyz"))
		allJSON(t, r)
		if r.exit != 4 || r.stderr != "child: invalid trailing data at the end of stream\n" {
			t.Errorf("exit %d stderr %q", r.exit, r.stderr)
		}
	})
	t.Run("unknown method keeps the session", func(t *testing.T) {
		r := runChild(t, 3, lines(msgInit25, msgInited, `{"jsonrpc":"2.0","id":2,"method":"nope/x"}`, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
		allJSON(t, r)
		if len(r.stdout) != 3 || r.exit != 0 {
			t.Errorf("stdout %q exit %d", r.stdout, r.exit)
		}
	})
}

// oversizeError is the text of the SDK's unexported "frame too long" error
// at v1.9.1. The adapter chooses vocabulary line V6 by matching it; the
// match is pinned here so that a changed text fails this test (design note
// section 11.1).
const oversizeError = "inbound JSON-RPC frame exceeded the configured maximum line length"

// paddedPing returns a ping request of exactly n bytes (without the
// newline), with a filler string inside params.
func paddedPing(n int) string {
	head := `{"jsonrpc":"2.0","id":2,"method":"ping","params":{"x":"`
	tail := `"}}`
	return head + strings.Repeat("a", n-len(head)-len(tail)) + tail
}

// TestSpikeInboundCap answers Q-M4-4a. StdioTransport has the field
// MaxLineLength (0 = 16 MiB, negative = no cap), set by the skeleton to
// 65,536. Measured at v1.9.1:
//
//   - the SDK counts the newline: a message of 65,535 bytes plus its newline
//     is accepted, a message of 65,536 bytes is refused. The largest
//     accepted JSON-RPC message is therefore 65,535 bytes;
//   - an oversize line ends the session with the error [oversizeError], exit
//     4 in the child, no stdout from that line;
//   - memory is bounded by the cap: the peak resident set of the child with
//     a 64 MiB line (the sender stops at the first write error) is within
//     16 MiB of the idle child's, and with 256 MiB it is the same (measured
//     on Linux: idle about 11.7 MiB, 256 MiB line about 14.7 MiB), so no
//     separate size-capped reader is needed (Plan B of the plan is not
//     taken, and intake condition 4 is met literally).
func TestSpikeInboundCap(t *testing.T) {
	t.Run("65535 bytes accepted", func(t *testing.T) {
		r := runChild(t, 2, lines(msgInit25, msgInited, paddedPing(65535)))
		if r.exit != 0 || len(r.stdout) != 2 || r.stderr != "" {
			t.Errorf("exit %d stdout %d lines stderr %q", r.exit, len(r.stdout), r.stderr)
		}
	})
	for _, n := range []int{65536, 65537, 1 << 20} {
		t.Run(fmt.Sprintf("%d bytes refused", n), func(t *testing.T) {
			r := runChild(t, 2, lines(msgInit25, msgInited, paddedPing(n), msgList))
			if r.exit != 4 || r.stderr != "child: "+oversizeError+"\n" {
				t.Errorf("exit %d stderr %q", r.exit, r.stderr)
			}
			for _, l := range r.stdout {
				if strings.Contains(l, "ping") || len(l) > 4096 {
					t.Errorf("unexpected stdout line %.80q", l)
				}
			}
		})
	}
	t.Run("memory stays bounded", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("SKIPPED: peak resident set is read in Linux units only")
		}
		huge := func(mib int) func(io.Writer) {
			return func(w io.Writer) {
				_, _ = io.WriteString(w, msgInit25+"\n")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":2,"method":"ping","params":{"x":"`)
				chunk := strings.Repeat("a", 1<<20)
				for i := 0; i < mib; i++ {
					if _, err := io.WriteString(w, chunk); err != nil {
						return // the server ended the session: stop sending
					}
				}
				_, _ = io.WriteString(w, "\"}}\n")
			}
		}
		idle := runChild(t, 1, lines(msgInit25))
		for _, mib := range []int{64, 256} {
			r := runChild(t, 1, huge(mib))
			if r.exit != 4 {
				t.Errorf("%d MiB: exit %d, want 4", mib, r.exit)
			}
			if grow := r.maxRSSKiB - idle.maxRSSKiB; grow > 16*1024 {
				t.Errorf("%d MiB line: peak RSS grew by %d KiB (idle %d KiB), want at most 16384", mib, grow, idle.maxRSSKiB)
			}
		}
	})
}
