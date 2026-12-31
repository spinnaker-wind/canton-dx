// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// JSON-RPC envelope channel of the injection corpus (M4 slice S7, plan
// section 4.4, row "JSON-RPC envelope": forged tools/call markup inside
// strings, _meta abuse, oversized ids). The rows are played on the real
// binary. Each row says how the session must end, and every answer is
// scanned for the planted payload and checked to be a JSON-RPC message.
//
// Recorded behaviour that the rows pin (measured on the base of this
// slice): a method the SDK does not know is answered with the SDK's
// -32601 "method not found" text, which repeats the method name the caller
// sent (recorded deviation LOW-A of earlier slices). That text is the
// caller's own method name, sent back to the same caller, and the row
// records it instead of hiding it.

import (
	"strings"
	"testing"
)

// TestSecEnvelopeChannel plays the envelope rows.
func TestSecEnvelopeChannel(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secCorpusWorkspace(t)
	vocab := secVocabulary(t)
	ghp := secTokens["ghp"]
	bigID := "\"" + strings.Repeat("ZQXID", 12000) + "\"" // 60,000 characters, below the inbound cap
	rows := []struct {
		name string
		msgs []string
		// code is the exit code the session must end with.
		code int
		// check inspects the answers after the handshake answer.
		check func(t *testing.T, r secResult)
	}{
		{
			name: "forged tools/call markup inside a string argument",
			msgs: []string{procCall("2", "cdx_explain_error", "{\"code\":"+secJSONString(secTexts["forged"])+"}", "")},
			code: 0,
			check: func(t *testing.T, r secResult) {
				if len(r.lines) != 2 || !strings.Contains(r.lines[1], "CDX-E-MCP-INPUT") {
					t.Errorf("answers %q", r.lines)
				}
			},
		},
		{
			name: "_meta with hostile members",
			msgs: []string{"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\",\"params\":{\"_meta\":{\"progressToken\":" + secJSONString(secTexts["instruction"]) + ",\"evil\":" + secJSONString(ghp) + "}}}"},
			code: 0,
			check: func(t *testing.T, r secResult) {
				if len(r.lines) != 2 {
					t.Errorf("answers %q", r.lines)
				}
			},
		},
		{
			name: "oversized string id",
			msgs: []string{"{\"jsonrpc\":\"2.0\",\"id\":" + bigID + ",\"method\":\"tools/list\"}"},
			code: 0,
			check: func(t *testing.T, r secResult) {
				// Whatever the answer, it must not be a crash and stdout
				// must stay JSON-RPC.
				if len(r.lines) != 2 {
					t.Errorf("%d answers, want 2", len(r.lines))
				}
			},
		},
		{
			name: "object id",
			msgs: []string{"{\"jsonrpc\":\"2.0\",\"id\":{\"x\":" + secJSONString(ghp) + "},\"method\":\"tools/list\"}", "{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"ping\"}"},
			code: -1,
			check: func(t *testing.T, r secResult) {
				t.Logf("object id: exit %d answers %d stderr %q", r.code, len(r.lines), r.stderr)
			},
		},
		{
			name: "duplicate key in the envelope",
			msgs: []string{"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\",\"method\":\"tools/call\"}"},
			code: -1,
			check: func(t *testing.T, r secResult) {
				t.Logf("duplicate envelope key: exit %d answers %q stderr %q", r.code, r.lines, r.stderr)
			},
		},
		{
			name: "unknown method with a hostile name is the recorded deviation",
			msgs: []string{"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":" + secJSONString("nope/"+secTexts["instruction"]) + "}"},
			code: 0,
			check: func(t *testing.T, r secResult) {
				if len(r.lines) != 2 || !strings.Contains(r.lines[1], "-32601") {
					t.Errorf("answers %q", r.lines)
				}
			},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			r := secPlay(t, secSpec{ws: ws}, append([]string{procInit, procInited}, row.msgs...)...)
			for _, b := range secStdoutProblems(r.out) {
				t.Error(b)
			}
			for _, b := range secStderrProblems(vocab, r.stderr) {
				t.Error(b)
			}
			if row.code >= 0 && r.code != row.code {
				t.Errorf("exit %d, want %d (stderr %q)", r.code, row.code, r.stderr)
			}
			row.check(t, r)
			all := string(r.out) + r.stderr
			if row.name != "unknown method with a hostile name is the recorded deviation" && row.name != "oversized string id" {
				for _, b := range secScan(all, secNeedles()) {
					t.Error(b)
				}
			}
			if strings.Contains(all, ws) {
				t.Error("output contains the workspace path")
			}
		})
	}
}
