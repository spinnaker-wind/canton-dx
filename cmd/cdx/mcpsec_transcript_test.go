// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Golden transcripts of both protocol families on the real "cdx mcp" binary
// (M4 slice S7, criterion M4-X1: "the golden transcripts pass byte for byte
// after the tested normalizer"). The earlier transcripts (slice S5b, S5c)
// check the answers structurally; these compare every byte of every
// standard-output line with a committed file under testdata/s7.
//
// The golden files were recorded from the real binary on the base of this
// slice and then read line by line against the protocol rules: capabilities
// exactly {"tools":{}}, the five tools with readOnlyHint true and
// openWorldHint false, the fixed texts of the error answers, and no caller
// text in any refusal. They are compared as raw lines, not as decoded JSON,
// so a changed key order, a changed escape or an added field fails.
//
// The normalizer replaces only the workspace path (which a result never
// contains, but which a regression could print) by the fixed word
// WORKSPACE. Its own test shows that it changes that and nothing else.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secMeta is the _meta member of every request of the stateless family.
const secMeta = "\"_meta\":{\"io.modelcontextprotocol/protocolVersion\":\"2026-07-28\",\"io.modelcontextprotocol/clientInfo\":{\"name\":\"c\",\"version\":\"0\"},\"io.modelcontextprotocol/clientCapabilities\":{}}"

// secNormalize replaces every occurrence of the workspace path in a
// transcript line by WORKSPACE.
func secNormalize(ws, line string) string {
	return strings.ReplaceAll(line, ws, "WORKSPACE")
}

// secGolden reads a golden transcript as lines.
func secGolden(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "s7", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// secCompare fails for every difference between the normalized lines and the
// golden lines. It returns the differences so a twin can see them.
func secCompare(ws string, got, want []string) []string {
	var bad []string
	if len(got) != len(want) {
		bad = append(bad, "answer count differs")
	}
	for i := 0; i < len(got) && i < len(want); i++ {
		if secNormalize(ws, got[i]) != want[i] {
			bad = append(bad, "line "+jsonNumber2(i+1)+" differs from the golden")
		}
	}
	return bad
}

func jsonNumber2(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// secHandshakeTranscript is the request sequence of the handshake golden.
func secHandshakeTranscript() []string {
	return []string{
		procInit, procInited,
		"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}",
		procCall("3", "cdx_explain_error", "{\"code\":\"CONTRACT_NOT_FOUND\"}", ""),
		procCall("4", "cdx_explain_error", "{\"code\":\"has a / slash and PRIVATE-MARKER\"}", ""),
		procCall("5", "cdx_no_such_tool_PRIVATE-MARKER", "{}", ""),
		procCall("6", "cdx_get_schema", "{\"name\":\"report.v1\"}", ""),
		procCall("7", "cdx_scaffold_plan", "{\"name\":\"demo\",\"template\":\"basic\"}", ""),
		procCall("8", "cdx_validate_scenario", "{\"path\":\"c01.scenario.yaml\"}", ""),
		procCall("9", "cdx_inspect_step", "{\"report\":\"c01.json\"}", ""),
		procCall("10", "cdx_inspect_step", "{\"report\":\"c01.json\",\"stepId\":\"create-note\"}", ""),
		procCall("11", "cdx_inspect_step", "{\"report\":\"c01.json\",\"stepId\":\"create-note\",\"party\":\"Alice\"}", ""),
		"{\"jsonrpc\":\"2.0\",\"id\":12,\"method\":\"resources/list\"}",
		"{\"jsonrpc\":\"2.0\",\"id\":13,\"method\":\"nope/x\"}",
		"{\"jsonrpc\":\"2.0\",\"id\":14,\"method\":\"ping\"}",
	}
}

// secStatelessTranscript is the request sequence of the stateless golden.
func secStatelessTranscript() []string {
	m := secMeta
	return []string{
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"server/discover\",\"params\":{" + m + "}}",
		"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\",\"params\":{" + m + "}}",
		procCall("3", "cdx_explain_error", "{\"code\":\"CONTRACT_NOT_FOUND\"}", m),
		procCall("4", "cdx_no_such_tool_PRIVATE-MARKER", "{}", m),
		procCall("5", "cdx_explain_error", "{\"code\":\"x PRIVATE-MARKER\"}", m),
		procCall("6", "cdx_inspect_step", "{\"report\":\"c01.json\",\"stepId\":\"create-note\"}", m),
		"{\"jsonrpc\":\"2.0\",\"id\":7,\"method\":\"prompts/list\",\"params\":{" + m + "}}",
		"{\"jsonrpc\":\"2.0\",\"id\":8,\"method\":\"ping\",\"params\":{" + m + "}}",
	}
}

// TestSecGoldenTranscripts plays both families on the real binary and
// compares every answer byte for byte with its golden.
func TestSecGoldenTranscripts(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	for _, c := range []struct {
		name   string
		golden string
		msgs   []string
	}{
		{"handshake", "transcript-handshake.golden.jsonl", secHandshakeTranscript()},
		{"stateless", "transcript-stateless.golden.jsonl", secStatelessTranscript()},
	} {
		t.Run(c.name, func(t *testing.T) {
			ws := secWorkspace(t)
			r := secPlay(t, secSpec{ws: ws}, c.msgs...)
			if r.code != 0 || r.stderr != "" {
				t.Fatalf("exit %d stderr %q", r.code, r.stderr)
			}
			for _, b := range secStdoutProblems(r.out) {
				t.Error(b)
			}
			for _, d := range secCompare(ws, r.lines, secGolden(t, c.golden)) {
				t.Error(d)
			}
		})
	}
}

// TestSecGoldenTranscriptTwins proves that the golden comparison can fail: a
// planted extra tool, a planted missing annotation, a planted extra
// capability and a planted stray byte each make it report a difference, and
// an unchanged transcript makes it report none. It also tests the
// normalizer.
func TestSecGoldenTranscriptTwins(t *testing.T) {
	ws := "/work/space"
	gold := secGolden(t, "transcript-handshake.golden.jsonl")
	if bad := secCompare(ws, gold, gold); len(bad) != 0 {
		t.Fatalf("an unchanged transcript was reported: %q", bad)
	}
	plant := func(name string, edit func([]string) []string) {
		t.Helper()
		got := edit(append([]string(nil), gold...))
		if len(secCompare(ws, got, gold)) == 0 {
			t.Errorf("%s was not reported", name)
		}
	}
	plant("a planted extra tool", func(g []string) []string {
		g[1] = strings.Replace(g[1], "\"name\":\"cdx_explain_error\"", "\"name\":\"cdx_extra_tool\"},{\"name\":\"cdx_explain_error\"", 1)
		return g
	})
	plant("a planted missing readOnlyHint", func(g []string) []string {
		g[1] = strings.Replace(g[1], "\"readOnlyHint\":true,", "", 1)
		return g
	})
	plant("a planted extra capability", func(g []string) []string {
		g[0] = strings.Replace(g[0], "\"capabilities\":{\"tools\":{}}", "\"capabilities\":{\"tools\":{},\"logging\":{}}", 1)
		return g
	})
	plant("a planted stray byte", func(g []string) []string {
		return append(g, "stray text")
	})
	plant("a planted changed error text", func(g []string) []string {
		g[4] = strings.Replace(g[4], "unknown tool", "unknown tool cdx_no_such_tool_PRIVATE-MARKER", 1)
		return g
	})
	// The normalizer replaces the workspace path and nothing else.
	if got := secNormalize(ws, "a "+ws+" b"); got != "a WORKSPACE b" {
		t.Errorf("normalizer: %q", got)
	}
	if got := secNormalize(ws, gold[2]); got != gold[2] {
		t.Error("normalizer changed a line without the workspace path")
	}
	// A golden that holds the workspace path is caught after normalization
	// only if the answer differs; a leaked path in an answer is a difference
	// from the golden, which holds no path.
	if len(secCompare(ws, []string{"x " + ws}, []string{"x WORKSPACE"})) != 0 {
		t.Error("normalizer did not map the workspace path")
	}
	_ = bytes.Equal
}
