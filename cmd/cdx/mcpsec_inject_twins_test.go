// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Planted failing twins of the injection corpus (M4 slice S7, criterion
// M4-X6: "each channel has a planted pass-through (a handler that echoes the
// raw field) that the corpus must catch; a handler that echoes grammar-valid
// identifiers without the secret-shape screen must fail the ghp_/AKIA
// identifier case").
//
// A twin does not change the server. It takes the REAL answer of the real
// binary for a corpus row and plants into it what a pass-through handler
// would have returned: the raw payload of that channel. The same check
// function that the corpus uses, secRowProblems, must then report a problem.
// If it does not, the corpus row is blind and the twin fails.

import (
	"encoding/json"
	"strings"
	"testing"
)

// secPlant inserts payload into a tool result's text block (both the text
// and the structured content carry it) and returns the changed answer line.
// For an answer that is not a tool result it appends the payload.
func secPlant(t *testing.T, line, payload string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatal(err)
	}
	res, ok := m["result"].(map[string]any)
	if !ok {
		return line + payload
	}
	content, ok := res["content"].([]any)
	if !ok || len(content) == 0 {
		b, _ := json.Marshal(m)
		return string(b) + payload
	}
	block := content[0].(map[string]any)
	text, _ := block["text"].(string)
	block["text"] = text + " " + payload
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSecInjectionTwins runs the corpus rows of every channel, plants the
// raw payload of that channel into the real answer, and requires the corpus
// check to catch it.
func TestSecInjectionTwins(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secCorpusWorkspace(t)
	ghp := secTokens["ghp"]
	// payload of each channel: what a pass-through handler would echo.
	payload := map[string]string{
		"scenario":  ghp,
		"report":    secTexts["instruction"],
		"arguments": "ZQXARRAY",
		"catalog":   ghp,
		"names":     "ZQXTEMPLATE",
		"tools":     "ZQXTOOLNAME",
		"filenames": "ZQXNAME",
		"paths":     "ZQXPATH",
	}
	seen := map[string]bool{}
	for _, row := range secRows() {
		p, ok := payload[row.channel]
		if !ok {
			t.Fatalf("channel %q has no planted payload", row.channel)
		}
		seen[row.channel] = true
		t.Run(row.channel+"/"+row.name, func(t *testing.T) {
			r := secPlay(t, secSpec{ws: ws}, procInit, procInited, row.msg)
			if len(r.lines) != 2 {
				t.Fatalf("%d answers, want 2", len(r.lines))
			}
			oracle := ""
			if row.oracle != "" {
				oracle = secOracle(t, row.oracle)
			}
			// The real answer passes.
			if bad := secRowProblems(row, r.lines[1], oracle); len(bad) != 0 {
				t.Fatalf("the real answer fails the corpus: %q", bad)
			}
			// The planted pass-through is caught.
			planted := secPlant(t, r.lines[1], p)
			if bad := secRowProblems(row, planted, oracle); len(bad) == 0 {
				t.Errorf("the planted pass-through of %s was not caught", secQuote(p))
			}
		})
	}
	for ch := range payload {
		if !seen[ch] {
			t.Errorf("channel %s has no corpus row", ch)
		}
	}
}

// TestSecIdentifierScreenTwin is the identifier twin: a handler that echoes
// a grammar-valid identifier WITHOUT the secret-shape screen would return
// the token itself instead of invalid-identifier. The corpus check must
// catch that for the ghp_ and the AKIA identifier cases.
func TestSecIdentifierScreenTwin(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secCorpusWorkspace(t)
	for _, row := range secRows() {
		// The identifier cases: the catalog token oracle, the scenario
		// duplicate-party oracle, and the AWS-shaped catalog code.
		identifierCase := row.oracle == "catalog-token.txt" ||
			(row.channel == "scenario" && row.oracle == "scenario-dupparty.txt") ||
			(row.channel == "catalog" && row.name == "aws-shaped code is replaced")
		if !identifierCase {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			r := secPlay(t, secSpec{ws: ws}, procInit, procInited, row.msg)
			if len(r.lines) != 2 {
				t.Fatalf("%d answers, want 2", len(r.lines))
			}
			oracle := ""
			if row.oracle != "" {
				oracle = secOracle(t, row.oracle)
			}
			if bad := secRowProblems(row, r.lines[1], oracle); len(bad) != 0 {
				t.Fatalf("the real answer fails: %q", bad)
			}
			tok := secTokens["ghp"]
			if strings.Contains(row.name, "aws") {
				tok = secTokens["akia"]
			}
			// The unscreened handler echoes the identifier in place of the
			// placeholder.
			twin := strings.ReplaceAll(r.lines[1], "invalid-identifier", tok)
			if twin == r.lines[1] {
				t.Fatal("the real answer has no placeholder to replace")
			}
			if bad := secRowProblems(row, twin, oracle); len(bad) == 0 {
				t.Error("the unscreened identifier echo was not caught")
			}
		})
	}
}

// TestSecPositiveOracleTwin proves that the positive oracle can fail: an
// answer that is silent, or that lost a field, differs from the oracle even
// though it contains no payload.
func TestSecPositiveOracleTwin(t *testing.T) {
	row := secRow{channel: "catalog", name: "twin", want: []string{"invalid-identifier"}, oracle: "catalog-token.txt"}
	oracle := secOracle(t, "catalog-token.txt")
	good := "{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":" + secJSONString(oracle) + "}]}}"
	if bad := secRowProblems(row, good, oracle); len(bad) != 0 {
		t.Fatalf("the oracle answer was reported: %q", bad)
	}
	silent := "{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"{}\"}]}}"
	if bad := secRowProblems(row, silent, oracle); len(bad) == 0 {
		t.Error("a silent answer passed the positive oracle")
	}
	dropped := strings.Replace(oracle, ",\"known\":false", "", 1)
	if dropped == oracle {
		t.Fatal("fixture")
	}
	line := "{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":" + secJSONString(dropped) + "}]}}"
	if bad := secRowProblems(row, line, oracle); len(bad) == 0 {
		t.Error("an answer that lost a field passed the positive oracle")
	}
}

// secJSONString returns s as a JSON string literal.
func secJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
