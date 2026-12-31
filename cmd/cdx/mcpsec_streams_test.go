// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Standard-output and standard-error discipline of M4 slice S7 (criteria
// M4-X1 and M4-X8 (iii)), and the process-level MCPGODEBUG twin (M4-X7 (f)),
// on the real "cdx mcp" binary.
//
// Standard output: every line of every session is one JSON-RPC message, and
// the output ends with a newline, including sessions whose input is
// malformed, truncated, batched, empty or not UTF-8. Standard error: every
// line is one of the committed vocabulary lines, and no line holds a path.
//
// The twins are TEST BUILDS made with "go build -overlay" (see
// secOverlayBinary): one prints a stray line to standard output from a tool
// handler, one writes an unlisted line to standard error, and one stubs out
// the MCPGODEBUG refusal. Each planted fault must be reported by the same
// check that the real binary passes.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secStreamCase is one input script.
type secStreamCase struct {
	name string
	raw  []byte   // bytes written first
	msgs []string // messages written after raw
}

// secStreamCases are the sessions of the discipline check: normal sessions
// of both families, malformed and odd input, and refusals.
func secStreamCases() []secStreamCase {
	list := "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}"
	call := procCall("3", "cdx_validate_scenario", "{\"path\":\"c01.scenario.yaml\"}", "")
	disc := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"server/discover\",\"params\":{" + secMeta + "}}"
	return []secStreamCase{
		{"handshake session", nil, []string{procInit, procInited, list, call}},
		{"stateless session", nil, []string{disc, "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\",\"params\":{" + secMeta + "}}", procCall("3", "cdx_explain_error", "{\"code\":\"CONTRACT_NOT_FOUND\"}", secMeta)}},
		{"malformed line after a good one", nil, []string{procInit, procInited, list, "{not json", list}},
		{"malformed first line", nil, []string{"{not json", procInit}},
		{"empty lines", []byte("\n\n"), []string{procInit, procInited, list}},
		{"truncated JSON at end of input", []byte(procInit + "\n" + procInited + "\n" + "{\"jsonrpc\":\"2.0\",\"id\":2"), nil},
		{"batch array", nil, []string{procInit, procInited, "[" + list + "," + list + "]"}},
		{"not UTF-8", []byte(procInit + "\n\xff\xfe\xfd\n"), []string{list}},
		{"JSON null", nil, []string{"null", procInit}},
		{"JSON number", nil, []string{"42", procInit}},
		{"deep nesting", nil, []string{strings.Repeat("[", 2000) + strings.Repeat("]", 2000), procInit}},
		{"unknown method", nil, []string{procInit, procInited, "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"resources/list\"}"}},
		// A response line carries an id but gets no answer, so it is written as
		// raw bytes, which the harness does not wait for.
		{"response instead of a request", []byte(procInit + "\n" + procInited + "\n" + "{\"jsonrpc\":\"2.0\",\"id\":9,\"result\":{}}\n"), nil},
		{"notification only", nil, []string{procInited}},
		{"no input at all", nil, nil},
		{"carriage return line ends", []byte(strings.ReplaceAll(procInit+"\n"+procInited+"\n"+list+"\n", "\n", "\r\n")), nil},
		{"oversized line", nil, []string{procInit, procInited, "{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"ping\",\"params\":{\"p\":\"" + strings.Repeat("a", 70000) + "\"}}"}},
	}
}

// secDisciplineProblems returns the stdout and stderr problems of r.
func secDisciplineProblems(vocab map[string]bool, r secResult, ws string) []string {
	bad := append(secStdoutProblems(r.out), secStderrProblems(vocab, r.stderr)...)
	if ws != "" && strings.Contains(r.stderr, ws) {
		bad = append(bad, "standard error contains the workspace path")
	}
	if strings.Contains(r.stderr, "/") {
		bad = append(bad, "standard error contains a slash, so possibly a path")
	}
	return bad
}

// TestSecStreamDiscipline plays every stream case on the real binary.
func TestSecStreamDiscipline(t *testing.T) {
	ws := secCorpusWorkspace(t)
	vocab := secVocabulary(t)
	for _, c := range secStreamCases() {
		t.Run(c.name, func(t *testing.T) {
			r := secPlay(t, secSpec{ws: ws, rawIn: c.raw}, c.msgs...)
			t.Logf("exit %d stdout lines %d stderr %q", r.code, len(r.lines), r.stderr)
			for _, b := range secDisciplineProblems(vocab, r, ws) {
				t.Error(b)
			}
		})
	}
}

// TestSecStreamDisciplineRefusals plays the start refusals and checks the
// same discipline.
func TestSecStreamDisciplineRefusals(t *testing.T) {
	ws := secCorpusWorkspace(t)
	vocab := secVocabulary(t)
	for name, args := range map[string][]string{
		"no workspace":       {},
		"relative workspace": {"--workspace", "rel"},
		"root workspace":     {"--workspace", "/"},
		"absent workspace":   {"--workspace", filepath.Join(ws, "absent")},
		"unknown flag":       {"--workspace", ws, "--nope"},
		"operand":            {"--workspace", ws, "extra"},
	} {
		t.Run(name, func(t *testing.T) {
			r := secPlay(t, secSpec{args: args}, procInit)
			if len(r.out) != 0 {
				t.Errorf("a refused start wrote to standard output: %q", r.out)
			}
			for _, b := range secDisciplineProblems(vocab, r, ws) {
				t.Error(b)
			}
		})
	}
}

// secAddImport adds the import path imp to src when it is not imported.
func secAddImport(src, imp string) string {
	if strings.Contains(src, "\n\t\""+imp+"\"\n") {
		return src
	}
	return strings.Replace(src, "\nimport (\n", "\nimport (\n\t\""+imp+"\"\n", 1)
}

// TestSecStdoutStrayByteTwin: a test build whose cdx_get_schema handler
// prints a stray line to standard output is reported by the stdout check.
func TestSecStdoutStrayByteTwin(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	src := secAddImport(secPatchedTools(t, "fmt.Println(\"stray\")"), "fmt")
	bin := secOverlayBinary(t, "internal/mcpserver/tools.go", src)
	ws := secCorpusWorkspace(t)
	r := secPlay(t, secSpec{bin: bin, ws: ws}, procInit, procInited, procCall("2", "cdx_get_schema", "{\"name\":\"scenario.v1\"}", ""))
	if got := secStdoutProblems(r.out); len(got) == 0 {
		t.Errorf("a planted stray line on stdout was not reported: %q", r.out)
	}
}

// TestSecStderrUnlistedLineTwin: a test build whose handler writes an
// unlisted line to standard error is reported by the vocabulary check.
func TestSecStderrUnlistedLineTwin(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	src := secAddImport(secPatchedTools(t, "_, _ = os.Stderr.WriteString(\"debug: something\\n\")"), "os")
	bin := secOverlayBinary(t, "internal/mcpserver/tools.go", src)
	ws := secCorpusWorkspace(t)
	r := secPlay(t, secSpec{bin: bin, ws: ws}, procInit, procInited, procCall("2", "cdx_get_schema", "{\"name\":\"scenario.v1\"}", ""))
	if got := secStderrProblems(secVocabulary(t), r.stderr); len(got) == 0 {
		t.Errorf("a planted unlisted stderr line was not reported: %q", r.stderr)
	}
}

// TestSecDisciplineCheckerTwins checks the pure checkers on planted bytes:
// a stray byte, a missing final newline, an empty line, a JSON value that
// is not JSON-RPC, and an unlisted stderr line are each reported.
func TestSecDisciplineCheckerTwins(t *testing.T) {
	good := "{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n"
	if got := secStdoutProblems([]byte(good)); len(got) != 0 {
		t.Fatalf("good output reported: %q", got)
	}
	for name, out := range map[string]string{
		"stray line":       "stray\n" + good,
		"no final newline": strings.TrimSuffix(good, "\n"),
		"empty line":       "\n" + good,
		"not JSON-RPC":     "{\"a\":1}\n",
		"trailing text":    strings.TrimSuffix(good, "\n") + " x\n",
		"result and error": "{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{},\"error\":{}}\n",
	} {
		if got := secStdoutProblems([]byte(out)); len(got) == 0 {
			t.Errorf("%s was not reported", name)
		}
	}
	vocab := secVocabulary(t)
	if got := secStderrProblems(vocab, "cdx mcp: internal error\n"); len(got) != 0 {
		t.Errorf("a vocabulary line was reported: %q", got)
	}
	for name, se := range map[string]string{
		"unlisted line":    "debug: x\n",
		"no final newline": "cdx mcp: internal error",
		"panic text":       "panic: boom\n",
	} {
		if got := secStderrProblems(vocab, se); len(got) == 0 {
			t.Errorf("%s was not reported", name)
		}
	}
}

// secGodebugProblems checks the MCPGODEBUG refusal of one run: exit 4, the
// fixed line V4 on standard error, and nothing on standard output.
func secGodebugProblems(r secResult) []string {
	var bad []string
	if r.code != 4 {
		bad = append(bad, "exit code is not 4")
	}
	if r.stderr != "cdx mcp: MCPGODEBUG is set; refusing to start\n" {
		bad = append(bad, "standard error is not the fixed refusal line: "+secQuote(r.stderr))
	}
	if len(r.out) != 0 {
		bad = append(bad, "standard output is not empty")
	}
	return bad
}

// TestSecMCPGODEBUGProcess: on the real binary, MCPGODEBUG set to a
// well-formed value refuses the start (exit 4, fixed line, empty stdout).
func TestSecMCPGODEBUGProcess(t *testing.T) {
	ws := secCorpusWorkspace(t)
	for _, v := range []string{"nointernalerrorcode=1", "", "x=1"} {
		r := secPlay(t, secSpec{ws: ws, env: []string{"MCPGODEBUG=" + v}}, procInit, procInited, "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}")
		for _, b := range secGodebugProblems(r) {
			t.Errorf("MCPGODEBUG=%q: %s", v, b)
		}
	}
}

// TestSecMCPGODEBUGProcessTwin: a test build in which the early refusal is
// stubbed out starts the session, so the same check reports it.
func TestSecMCPGODEBUGProcessTwin(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(secRoot(t), "internal", "earlyenv", "earlyenv.go"))
	if err != nil {
		t.Fatal(err)
	}
	anchor := "func shouldRefuse(args []string, lookup func(string) (string, bool)) bool {\n"
	if strings.Count(string(b), anchor) != 1 {
		t.Fatal("anchor of shouldRefuse not found exactly once")
	}
	// The stub never refuses, and drops the variable so that the SDK's own
	// initialization does not act on it.
	src := strings.Replace(string(b), anchor, anchor+"\t_ = os.Unsetenv(Variable)\n\treturn false\n", 1)
	bin := secOverlayBinary(t, "internal/earlyenv/earlyenv.go", src)
	ws := secCorpusWorkspace(t)
	r := secPlay(t, secSpec{bin: bin, ws: ws, env: []string{"MCPGODEBUG=nointernalerrorcode=1"}}, procInit, procInited, "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}")
	if got := secGodebugProblems(r); len(got) == 0 {
		t.Errorf("the stubbed refusal was not reported: exit %d stderr %q", r.code, r.stderr)
	}
}
