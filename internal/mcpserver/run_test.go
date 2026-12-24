// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Tests of the run loop (run.go), the call gate (gate.go) and the stderr
// vocabulary (design note sections 10, 11.4, 11.5 and 12).
//
// Beginners: three kinds of test live here.
//
//   - Gate tests start the real server on an in-memory pipe and replace one
//     tool's function with a test function that blocks or panics, to see
//     the BUSY, TIMEOUT and INTERNAL answers.
//   - serve tests call serve with a hand-made transport to see how each way
//     a session can end maps to a stderr line and an exit code.
//   - Process tests start this test binary again as a child that runs the
//     real Run on its real stdin and stdout (see runChildMain), and look at
//     the bytes on stdout, the stderr text and the exit code.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/mcptools"
)

// runChildRole selects the child that runs the real Run (see TestMain).
const runChildRole = "CDX_RUN_CHILD"

// runChildWorkspaceEnv names the workspace directory the run child opens.
const runChildWorkspaceEnv = "CDX_RUN_WS"

// runChildMain is the body of the run child: it opens the workspace named
// by runChildWorkspaceEnv, runs the real Run on the real stdin and stdout,
// prints each notice line to stderr with a newline (the job of the real
// command, slice S5c) and exits with Run's code. It never returns.
func runChildMain() {
	ws, err := mcpfs.Open(os.Getenv(runChildWorkspaceEnv), mcpfs.SafeReader)
	if err != nil {
		os.Exit(99)
	}
	code := Run(context.Background(), Host{
		Workspace: ws,
		Notice:    func(l string) { _, _ = io.WriteString(os.Stderr, l+"\n") },
	})
	os.Exit(code)
}

// runRealChild runs the child with the given extra environment variables
// (for example "MCPGODEBUG=") and returns what it produced. The child gets
// only its role variables, no host environment.
func runRealChild(t *testing.T, extraEnv []string, want int, feed func(io.Writer)) childResult {
	t.Helper()
	env := append([]string{runChildRole + "=1", runChildWorkspaceEnv + "=" + t.TempDir()}, extraEnv...)
	return runChildEnv(t, env, want, feed)
}

// withRun returns the tool table with the run function of one tool replaced.
func withRun(name string, f func(*mcpfs.Workspace, json.RawMessage) ([]byte, *mcptools.ToolError)) []toolSpec {
	specs := toolSpecs()
	for i := range specs {
		if specs[i].name == name {
			specs[i].run = f
		}
	}
	return specs
}

// noticeLog collects notice lines from any goroutine.
type noticeLog struct {
	mu    sync.Mutex
	lines []string
}

func (n *noticeLog) add(l string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lines = append(n.lines, l)
}

func (n *noticeLog) get() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.lines...)
}

// fixedInternal, fixedBusy and fixedTimeout are the exact texts of the
// three gate results.
func fixedText(code mcptools.ErrorCode) string {
	b := errorResult(mcptools.NewError(code)).Content[0].(*mcp.TextContent).Text
	return b
}

// TestGateTimeoutBusyAndRelease is design note 11.4: a handler that ignores
// cancellation answers TIMEOUT, keeps the slot, and every later call is BUSY
// until the handler really ends.
func TestGateTimeoutBusyAndRelease(t *testing.T) {
	release := make(chan struct{})
	var started atomic.Int32
	cfg := serverConfig{
		ws:      ttWorkspace(t, nil),
		policy:  DefaultPolicy(),
		timeout: 150 * time.Millisecond,
		specs: withRun("cdx_get_schema", func(*mcpfs.Workspace, json.RawMessage) ([]byte, *mcptools.ToolError) {
			started.Add(1)
			<-release
			return []byte("{}"), nil
		}),
	}
	cs := ttConnectCfg(t, cfg)
	r, err := ttCall(t, cs, "cdx_get_schema", map[string]any{})
	if err != nil || !r.IsError || ttText(t, r) != fixedText(mcptools.CodeTimeout) {
		t.Fatalf("first call: %v %v", r, err)
	}
	// Ten more calls while the first handler still runs: no new handler is
	// started and all ten are BUSY.
	var wg sync.WaitGroup
	var busy atomic.Int32
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := ttCall(t, cs, "cdx_get_schema", map[string]any{})
			if err == nil && r.IsError && ttText(t, r) == fixedText(mcptools.CodeBusy) {
				busy.Add(1)
			}
		}()
	}
	wg.Wait()
	if busy.Load() != 10 || started.Load() != 1 {
		t.Fatalf("pile-up: busy=%d started=%d, want 10 and 1", busy.Load(), started.Load())
	}
	// The slot frees when the handler ends; then a call is answered by a
	// fresh handler (which blocks again on the closed channel: it returns).
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, err := ttCall(t, cs, "cdx_get_schema", map[string]any{})
		if err == nil && !r.IsError {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot never freed: %v %v", r, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestGateNinePileUpWhileOneRuns is the plan's pile-up test: one call in
// flight (not yet timed out) and nine more arrive together: one handler runs,
// nine are BUSY, and the first still completes normally.
func TestGateNinePileUpWhileOneRuns(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	var started atomic.Int32
	cfg := serverConfig{
		ws:      ttWorkspace(t, nil),
		policy:  DefaultPolicy(),
		timeout: 30 * time.Second,
		specs: withRun("cdx_get_schema", func(*mcpfs.Workspace, json.RawMessage) ([]byte, *mcptools.ToolError) {
			started.Add(1)
			entered <- struct{}{}
			<-release
			return []byte("{}"), nil
		}),
	}
	cs := ttConnectCfg(t, cfg)
	first := make(chan *mcp.CallToolResult, 1)
	go func() {
		r, _ := ttCall(t, cs, "cdx_get_schema", map[string]any{})
		first <- r
	}()
	<-entered
	var wg sync.WaitGroup
	var busy atomic.Int32
	for i := 0; i < 9; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := ttCall(t, cs, "cdx_get_schema", map[string]any{})
			if err == nil && r.IsError && ttText(t, r) == fixedText(mcptools.CodeBusy) {
				busy.Add(1)
			}
		}()
	}
	wg.Wait()
	if busy.Load() != 9 || started.Load() != 1 {
		t.Fatalf("busy=%d started=%d, want 9 and 1", busy.Load(), started.Load())
	}
	close(release)
	if r := <-first; r == nil || r.IsError {
		t.Fatalf("the call in flight did not complete normally: %v", r)
	}
	// Twin: a quick call under the same gate is neither BUSY nor TIMEOUT.
	if r, err := ttCall(t, cs, "cdx_get_schema", map[string]any{}); err != nil || r.IsError {
		t.Fatalf("a call after the pile-up: %v %v", r, err)
	}
}

// TestGatePanicIsRecovered is design note 11.5: a panic in a tool gives the
// fixed INTERNAL result, writes V10, never shows the panic value, and leaves
// the server working.
func TestGatePanicIsRecovered(t *testing.T) {
	const secret = "PANIC-VALUE-/etc/passwd-secret"
	var nl noticeLog
	cfg := serverConfig{
		ws:      ttWorkspace(t, nil),
		policy:  DefaultPolicy(),
		timeout: CallDeadline,
		notice:  nl.add,
		specs: withRun("cdx_get_schema", func(*mcpfs.Workspace, json.RawMessage) ([]byte, *mcptools.ToolError) {
			panic(secret)
		}),
	}
	cs := ttConnectCfg(t, cfg)
	r, err := ttCall(t, cs, "cdx_get_schema", map[string]any{})
	if err != nil || !r.IsError || ttText(t, r) != fixedText(mcptools.CodeInternal) {
		t.Fatalf("panic call: %v %v", r, err)
	}
	if got := nl.get(); len(got) != 1 || got[0] != lineV10 {
		t.Fatalf("notices %q, want exactly V10", got)
	}
	if strings.Contains(ttText(t, r), "PANIC") || strings.Contains(strings.Join(nl.get(), ""), "PANIC") {
		t.Fatal("the panic value leaked")
	}
	// The slot was released: another tool answers normally.
	if r, err := ttCall(t, cs, "cdx_explain_error", map[string]any{"code": "CONTRACT_NOT_FOUND"}); err != nil || r.IsError {
		t.Fatalf("server not usable after a recovered panic: %v %v", r, err)
	}
}

// transportFunc is a hand-made transport for serve tests.
type transportFunc func(context.Context) (mcp.Connection, error)

func (f transportFunc) Connect(ctx context.Context) (mcp.Connection, error) { return f(ctx) }

// TestServeMapsEveryEnd checks each way a session can end against the exit
// code and the one notice line of design note section 10.
func TestServeMapsEveryEnd(t *testing.T) {
	ws := ttWorkspace(t, nil)
	base := func(nl *noticeLog) settings {
		return settings{host: Host{Workspace: ws, Notice: nl.add}, policy: DefaultPolicy(), timeout: time.Second}
	}
	t.Run("clean end of input is exit 0 and silent", func(t *testing.T) {
		var nl noticeLog
		st := base(&nl)
		ct, srvT := mcp.NewInMemoryTransports()
		st.transport = srvT
		done := make(chan int, 1)
		go func() { done <- serve(context.Background(), st) }()
		client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, nil)
		cs, err := client.Connect(context.Background(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = cs.Close()
		select {
		case code := <-done:
			if code != int(exitcode.OK) || len(nl.get()) != 0 {
				t.Fatalf("code %d notices %q", code, nl.get())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("serve did not return")
		}
	})
	t.Run("host cancellation is exit 0 and silent", func(t *testing.T) {
		var nl noticeLog
		st := base(&nl)
		_, srvT := mcp.NewInMemoryTransports()
		st.transport = srvT
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan int, 1)
		go func() { done <- serve(ctx, st) }()
		time.Sleep(50 * time.Millisecond)
		cancel()
		select {
		case code := <-done:
			if code != 0 || len(nl.get()) != 0 {
				t.Fatalf("code %d notices %q", code, nl.get())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("serve did not return")
		}
	})
	cases := []struct {
		name   string
		err    error
		panics bool
		line   string
		code   int
	}{
		{"oversize error is V6, exit 4", errors.New("jsonrpc2: " + sdkOversizeText + " (secret path /x)"), false, lineV6, 4},
		{"any other error is V12, exit 4", errors.New("boom: /etc/passwd"), false, lineV12, 4},
		{"a panic on the main path is V11, exit 10", nil, true, lineV11, 10},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var nl noticeLog
			st := base(&nl)
			st.transport = transportFunc(func(context.Context) (mcp.Connection, error) {
				if c.panics {
					panic("PANIC-VALUE")
				}
				return nil, c.err
			})
			code := serve(context.Background(), st)
			got := nl.get()
			if code != c.code || len(got) != 1 || got[0] != c.line {
				t.Fatalf("code %d notices %q, want %d and %q", code, got, c.code, c.line)
			}
			if strings.ContainsAny(got[0], "/") || strings.Contains(got[0], "PANIC") || strings.Contains(got[0], "boom") {
				t.Fatalf("notice carries input or an OS string: %q", got[0])
			}
		})
	}
	t.Run("no workspace is V11, exit 10", func(t *testing.T) {
		var nl noticeLog
		st := base(&nl)
		st.host.Workspace = nil
		if code := serve(context.Background(), st); code != 10 || len(nl.get()) != 1 || nl.get()[0] != lineV11 {
			t.Fatalf("code %d notices %q", code, nl.get())
		}
	})
}

// TestMCPGODEBUGRefusal is design note section 12 with its failing twin: when
// the variable is set the transport is never used; with the refusal stubbed
// out (debugSet false) the same assertion fails, so it can fail.
func TestMCPGODEBUGRefusal(t *testing.T) {
	ws := ttWorkspace(t, nil)
	run := func(debugSet bool) (code int, connected bool, notices []string) {
		var nl noticeLog
		var used atomic.Bool
		st := settings{
			host:     Host{Workspace: ws, Notice: nl.add},
			policy:   DefaultPolicy(),
			timeout:  time.Second,
			debugSet: debugSet,
			transport: transportFunc(func(context.Context) (mcp.Connection, error) {
				used.Store(true)
				return nil, errors.New("stop")
			}),
		}
		code = serve(context.Background(), st)
		return code, used.Load(), nl.get()
	}
	code, used, notices := run(true)
	if code != 4 || used || len(notices) != 1 || notices[0] != lineV4 {
		t.Fatalf("refusal: code %d, transport used %v, notices %q", code, used, notices)
	}
	// Twin: refusal stubbed out, the session starts, so the assertion above
	// (transport unused) would fail.
	if _, used, _ := run(false); !used {
		t.Fatal("twin: with the refusal off the session must start")
	}
}

// TestOversizeTextIsPinned: the production constant equals the text the S5a
// spike recorded from the SDK (the spike test TestSpikeInboundCap checks the
// SDK still produces it).
func TestOversizeTextIsPinned(t *testing.T) {
	if sdkOversizeText != oversizeError {
		t.Fatalf("sdkOversizeText %q differs from the spike constant %q", sdkOversizeText, oversizeError)
	}
}

// TestVocabularyFile: testdata/stderr-vocabulary.txt lists exactly the lines
// of Vocabulary(); every line has the prefix, is printable ASCII, has no
// path separator and no variable part; the exit codes are the table of
// section 10.
func TestVocabularyFile(t *testing.T) {
	v := Vocabulary()
	if len(v) != 13 {
		t.Fatalf("%d lines, want 13", len(v))
	}
	var texts []string
	for i, l := range v {
		if l.ID != "V"+strings.TrimPrefix(l.ID, "V") || !strings.HasPrefix(l.Text, NoticePrefix) {
			t.Errorf("row %d: %+v", i, l)
		}
		if strings.ContainsAny(l.Text, "/\\\n\r\t%$") {
			t.Errorf("%s has a path separator or a format or control character: %q", l.ID, l.Text)
		}
		for _, r := range l.Text {
			if r < 0x20 || r > 0x7e {
				t.Errorf("%s is not printable ASCII: %q", l.ID, l.Text)
				break
			}
		}
		texts = append(texts, strings.Join(strings.Fields(l.Text), " "))
	}
	wantExit := map[string]int{"V1": 4, "V2": 4, "V3": 4, "V4": 4, "V5": 2, "V6": 4, "V7": 2, "V8": 2, "V9": -1, "V10": -1, "V11": 10, "V12": 4, "V13": 4}
	for _, l := range v {
		if wantExit[l.ID] != l.Exit {
			t.Errorf("%s exit %d, want %d", l.ID, l.Exit, wantExit[l.ID])
		}
	}
	sortStrings(texts)
	if d := diffLines(readLines(t, "stderr-vocabulary.txt"), texts); len(d) > 0 {
		t.Errorf("testdata/stderr-vocabulary.txt differs from Vocabulary():\n%s", strings.Join(d, "\n"))
	}
}

// sortStrings sorts in place (readLines returns a sorted list).
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// allowedStderr is the set of lines a process may write.
func allowedStderr(t *testing.T) map[string]bool {
	t.Helper()
	m := map[string]bool{}
	for _, l := range readLines(t, "stderr-vocabulary.txt") {
		m[l] = true
	}
	return m
}

// checkStderr fails on any stderr line outside the vocabulary file.
func checkStderr(t *testing.T, stderr string) {
	t.Helper()
	ok := allowedStderr(t)
	for _, l := range strings.Split(strings.TrimRight(stderr, "\n"), "\n") {
		if l != "" && !ok[l] {
			t.Errorf("stderr line outside testdata/stderr-vocabulary.txt: %q", l)
		}
	}
}

// TestRunProcess runs the real Run in a child process.
func TestRunProcess(t *testing.T) {
	t.Run("MCPGODEBUG set (even empty): V4, exit 4, nothing on stdout", func(t *testing.T) {
		r := runRealChild(t, []string{"MCPGODEBUG="}, 0, lines(msgInit25, msgList))
		if r.exit != 4 || len(r.stdout) != 0 || r.stderr != lineV4+"\n" {
			t.Fatalf("exit %d stdout %q stderr %q", r.exit, r.stdout, r.stderr)
		}
		checkStderr(t, r.stderr)
	})
	t.Run("a normal session ends 0 and writes nothing to stderr", func(t *testing.T) {
		r := runRealChild(t, nil, 2, lines(msgInit25, msgInited, msgList))
		if r.exit != 0 || r.stderr != "" || len(r.stdout) != 2 {
			t.Fatalf("exit %d stderr %q stdout %d lines", r.exit, r.stderr, len(r.stdout))
		}
		res := resultOf(decode(t, r.stdout[1]))
		if res == nil || len(res["tools"].([]any)) != 5 {
			t.Fatalf("tools/list: %q", r.stdout[1])
		}
	})
	t.Run("an oversize line: V6, exit 4", func(t *testing.T) {
		r := runRealChild(t, nil, 2, lines(msgInit25, msgInited, paddedPing(70000), msgList))
		if r.exit != 4 || r.stderr != lineV6+"\n" {
			t.Fatalf("exit %d stderr %q", r.exit, r.stderr)
		}
		checkStderr(t, r.stderr)
	})
	t.Run("an oversize line that is not JSON is V12 (the SDK's decoder fails first)", func(t *testing.T) {
		r := runRealChild(t, nil, 2, lines(msgInit25, msgInited, strings.Repeat("x", 70000), msgList))
		checkStderr(t, r.stderr)
		if r.exit != 4 || r.stderr != lineV12+"\n" {
			t.Fatalf("exit %d stderr %q", r.exit, r.stderr)
		}
	})
	t.Run("a line that is not JSON ends the session: V12, exit 4", func(t *testing.T) {
		r := runRealChild(t, nil, 2, lines(msgInit25, msgInited, "not json", msgList))
		checkStderr(t, r.stderr)
		if r.exit != 4 || r.stderr != lineV12+"\n" {
			t.Fatalf("exit %d stderr %q", r.exit, r.stderr)
		}
		for _, l := range r.stdout {
			decode(t, l) // whatever reached stdout before the end is JSON
		}
	})
	t.Run("stdout carries only JSON lines", func(t *testing.T) {
		r := runRealChild(t, nil, 2, lines(msgInit25, msgInited, msgList))
		for _, l := range r.stdout {
			decode(t, l)
		}
	})
	_ = filepath.Join
}

// TestGateSequentialCallsAreNeverBusy: a client that waits for each answer
// before it sends the next call never gets BUSY, because the slot is released
// before the answer is handed over. Before that order was fixed, the slot was
// released after the send, and under the race detector a sequential call
// sometimes found the slot still taken (CI run 49626499665:
// TestInvalidArgumentsGetFixedText got CDX-E-MCP-BUSY).
func TestGateSequentialCallsAreNeverBusy(t *testing.T) {
	cs := ttConnect(t, ttWorkspace(t, ttFiles(t)), DefaultPolicy())
	for i := 0; i < 300; i++ {
		r, err := ttCall(t, cs, mcptools.ToolExplainError, map[string]any{"code": 12345})
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if r.IsError && ttText(t, r) == fixedText(mcptools.CodeBusy) {
			t.Fatalf("call %d: sequential call answered BUSY", i)
		}
	}
}
