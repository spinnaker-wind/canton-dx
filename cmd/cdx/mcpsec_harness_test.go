// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Process harness of the M4 slice S7 security suite (plan section 4.0, row
// S7). Every test of the suite starts the REAL "cdx" binary (built once by
// procBinary, see mcpprocess_test.go) as a child process, the way an MCP
// client starts it, so on linux/amd64 and linux/arm64 the child runs behind the kernel
// filter of slice S10. Unlike procRun, this harness
//
//   - keeps the RAW bytes of standard output and standard error, so a test
//     can look for stray bytes, for a missing newline and for planted text;
//   - can look at the live child (its /proc entries) between two messages,
//     which the descriptor and socket checks need;
//   - can start the child through a wrapper command, with its own working
//     directory and a chosen binary;
//   - can send raw bytes that are not JSON.
//
// The child gets exactly the environment the test names (never the test
// process's own environment), and the descriptors the test harness inherited
// are marked close-on-exec first (markInheritedCloexec), as in the other
// process tests.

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
	"syscall"
	"testing"
	"time"
)

// secWait is how long the harness waits for one answer, and for the child to
// end after its standard input is closed.
const secWait = 20 * time.Second

// secRoot is the repository root, seen from the cmd/cdx package directory.
func secRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// secWorkspace makes a workspace directory that holds the corpus scenario
// c01 and its normalized report under the fixed names c01.scenario.yaml and
// c01.json, so that committed goldens do not depend on a temporary path.
func secWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	root := secRoot(t)
	for src, dst := range map[string]string{
		"corpus/c01-create-observers/c01-create-observers.scenario.yaml":          "c01.scenario.yaml",
		"corpus/c01-create-observers/c01-create-observers.normalized.golden.json": "c01.json",
	} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(src)))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, dst), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

// secSpec describes one child process.
type secSpec struct {
	bin     string   // the cdx binary; "" means the shared build of procBinary
	wrapper []string // a command placed in front of the binary
	args    []string // arguments after "mcp"; nil means --workspace ws
	ws      string   // the workspace
	env     []string // the child's whole environment; nil means empty
	dir     string   // the child's working directory; "" means the default
	rawIn   []byte   // bytes written before the messages
}

// secProc is one running child.
type secProc struct {
	t     *testing.T
	cmd   *exec.Cmd
	in    io.WriteCloser
	lines chan string
	raw   bytes.Buffer // every byte of standard output, in order
	se    bytes.Buffer
	mu    sync.Mutex
	done  chan struct{} // closed when the output reader has finished
}

// secStart starts "cdx mcp" as described by spec and returns the running
// child. The caller must end it with finish.
func secStart(t *testing.T, spec secSpec) *secProc {
	t.Helper()
	markInheritedCloexec()
	bin := spec.bin
	if bin == "" {
		bin = procBinary(t)
	}
	args := spec.args
	if args == nil {
		args = []string{"--workspace", spec.ws}
	}
	argv := append(append([]string{}, spec.wrapper...), bin, "mcp")
	argv = append(argv, args...)
	cmd := exec.Command(argv[0], argv[1:]...)
	env := spec.env
	if env == nil {
		env = []string{}
	}
	cmd.Env = env
	cmd.Dir = spec.dir
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	so, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &secProc{t: t, cmd: cmd, in: in, lines: make(chan string, 256), done: make(chan struct{})}
	cmd.Stderr = &p.se
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(p.done)
		rd := bufio.NewReaderSize(so, 1<<20)
		for {
			l, err := rd.ReadString('\n')
			if l != "" {
				p.mu.Lock()
				p.raw.WriteString(l)
				p.mu.Unlock()
				p.lines <- l
			}
			if err != nil {
				close(p.lines)
				return
			}
		}
	}()
	if len(spec.rawIn) > 0 {
		if _, err := in.Write(spec.rawIn); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	return p
}

// pid is the process id of the child.
func (p *secProc) pid() int { return p.cmd.Process.Pid }

// send writes one message followed by a newline. A broken pipe is not an
// error here: the server ends the session on a malformed or oversized
// message and closes its standard input, and under load that can happen
// before the next message of the script is written. The caller checks the
// recorded output, the standard error and the exit code. Any other write
// error is a failure.
func (p *secProc) send(m string) {
	p.t.Helper()
	if _, err := io.WriteString(p.in, m+"\n"); err != nil && !errors.Is(err, syscall.EPIPE) && !errors.Is(err, os.ErrClosed) {
		p.t.Fatalf("write: %v", err)
	}
}

// answer waits for the next standard-output line and returns it without its
// newline. ok is false when the child closed standard output first.
func (p *secProc) answer() (line string, ok bool) {
	p.t.Helper()
	select {
	case l, open := <-p.lines:
		if !open {
			return "", false
		}
		return strings.TrimSuffix(l, "\n"), true
	case <-time.After(secWait):
		_ = p.cmd.Process.Kill()
		p.t.Fatal("no answer within the wait")
		return "", false
	}
}

// secResult is what a finished child produced.
type secResult struct {
	out    []byte   // raw standard output
	lines  []string // standard-output lines, without the newline
	stderr string
	code   int
}

// finish closes the child's standard input, waits for it to end, and
// returns everything it wrote.
func (p *secProc) finish() secResult {
	p.t.Helper()
	_ = p.in.Close()
	select {
	case <-p.done:
	case <-time.After(secWait):
		_ = p.cmd.Process.Kill()
		<-p.done
		p.t.Fatal("the process did not end after its input was closed")
	}
	_ = p.cmd.Wait()
	p.mu.Lock()
	out := append([]byte(nil), p.raw.Bytes()...)
	p.mu.Unlock()
	var lines []string
	if len(out) > 0 {
		lines = strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	}
	code := -1
	if p.cmd.ProcessState != nil {
		code = p.cmd.ProcessState.ExitCode()
	}
	return secResult{out: out, lines: lines, stderr: p.se.String(), code: code}
}

// secPlay starts a child, plays msgs in order (a message that carries an id
// and is valid JSON is sent only after the previous answer arrived; any
// other line is sent at once and not waited for), closes the input and
// returns the result. A request that gets no answer because the session
// ended is not an error here: the caller checks the result.
func secPlay(t *testing.T, spec secSpec, msgs ...string) secResult {
	t.Helper()
	p := secStart(t, spec)
	for _, m := range msgs {
		p.send(m)
		if !strings.Contains(m, "\"id\":") || strings.HasPrefix(m, "[") || !json.Valid([]byte(m)) {
			continue
		}
		if _, ok := p.answer(); !ok {
			break
		}
	}
	return p.finish()
}

// secIsJSONRPC reports whether line is one JSON-RPC 2.0 message: one JSON
// object with "jsonrpc":"2.0" and either a method (a request or a
// notification) or an id together with a result or an error (a response).
func secIsJSONRPC(line string) bool {
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &m); err != nil || m == nil {
		return false
	}
	if string(m["jsonrpc"]) != "\"2.0\"" {
		return false
	}
	_, hasMethod := m["method"]
	_, hasID := m["id"]
	_, hasResult := m["result"]
	_, hasError := m["error"]
	if hasResult && hasError {
		return false
	}
	return hasMethod || (hasID && (hasResult || hasError))
}

// secStdoutProblems lists what is wrong with the raw standard output of a
// session: a last line without its newline, an empty line, or a line that is
// not one JSON-RPC message. An empty output has no problem.
func secStdoutProblems(out []byte) []string {
	var bad []string
	if len(out) == 0 {
		return nil
	}
	if out[len(out)-1] != '\n' {
		bad = append(bad, "standard output does not end with a newline")
	}
	for i, l := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		if l == "" {
			bad = append(bad, "empty standard output line "+strconv.Itoa(i+1))
			continue
		}
		if !secIsJSONRPC(l) {
			bad = append(bad, "standard output line "+strconv.Itoa(i+1)+" is not a JSON-RPC message: "+secQuote(l))
		}
	}
	return bad
}

// secQuote quotes s for a failure message and shortens a long value.
func secQuote(s string) string {
	if len(s) > 120 {
		s = s[:120] + "..."
	}
	return strconv.Quote(s)
}

// secVocabulary reads the committed stderr vocabulary (a guard-allowlist
// file) and returns the set of lines it lists.
func secVocabulary(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(secRoot(t), "internal", "mcpserver", "testdata", "stderr-vocabulary.txt"))
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		set[l] = true
	}
	if len(set) < 10 {
		t.Fatalf("vocabulary has only %d lines", len(set))
	}
	return set
}

// secStderrProblems lists every standard-error line that is not in the
// vocabulary, and reports a last line without its newline.
func secStderrProblems(vocab map[string]bool, stderr string) []string {
	var bad []string
	if stderr == "" {
		return nil
	}
	if !strings.HasSuffix(stderr, "\n") {
		bad = append(bad, "standard error does not end with a newline")
	}
	for _, l := range strings.Split(strings.TrimSuffix(stderr, "\n"), "\n") {
		if !vocab[l] {
			bad = append(bad, "standard error line is not in the vocabulary: "+secQuote(l))
		}
	}
	return bad
}
