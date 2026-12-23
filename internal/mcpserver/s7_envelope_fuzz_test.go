// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Fuzz target of the JSON-RPC envelope path of "cdx mcp" (M4 slice S7,
// review row of plan section 5.2: the independent security reviewer runs a bounded fuzz of at least
// 60 seconds of the report reader and the envelope path). The report reader
// already has internal/artifact FuzzRead. This target feeds arbitrary bytes
// to the real server through an IOTransport, so the SDK's decoder, the
// method gate, the argument decoder and the tools all see the input.
//
// Under plain "go test" only the seed corpus runs. The search runs only
// when asked for, for example:
//
//	go test -run '^$' -fuzz '^FuzzEnvelope$' -fuzztime 60s ./internal/mcpserver
//
// Checks for every input: serve returns an exit code of the vocabulary; every
// notice line is a vocabulary line; every output line is one JSON object.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// nopCloser adds a Close that does nothing.
type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func FuzzEnvelope(f *testing.F) {
	init := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-11-25\",\"capabilities\":{},\"clientInfo\":{\"name\":\"c\",\"version\":\"0\"}}}\n"
	f.Add([]byte(init + "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}\n"))
	f.Add([]byte(init + "{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"cdx_explain_error\",\"arguments\":{\"code\":\"CONTRACT_NOT_FOUND\"}}}\n"))
	f.Add([]byte(init + "{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"tools/call\",\"params\":{\"name\":\"cdx_validate_scenario\",\"arguments\":{\"path\":\"../x\"}}}\n"))
	f.Add([]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"server/discover\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/protocolVersion\":\"2026-07-28\"}}}\n"))
	f.Add([]byte("{not json\n"))
	f.Add([]byte("[1,2]\n"))
	f.Add([]byte("\xff\xfe\n"))
	f.Fuzz(func(t *testing.T, in []byte) {
		var out bytes.Buffer
		var notices []string
		st := settings{
			host:      Host{Workspace: ttWorkspace(t, nil), Notice: func(l string) { notices = append(notices, l) }},
			policy:    DefaultPolicy(),
			timeout:   2 * time.Second,
			transport: &mcp.IOTransport{Reader: io.NopCloser(bytes.NewReader(in)), Writer: nopCloser{&out}, MaxLineLength: MaxInboundBytes},
		}
		code := serve(context.Background(), st)
		if code != 0 && code != 2 && code != 4 && code != 10 {
			t.Fatalf("exit code %d is not a vocabulary exit code", code)
		}
		allowed := map[string]bool{}
		for _, l := range Vocabulary() {
			allowed[l.Text] = true
		}
		for _, n := range notices {
			if !allowed[n] {
				t.Fatalf("notice outside the vocabulary: %q", n)
			}
		}
		for _, l := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
			if l == "" {
				continue
			}
			var m map[string]json.RawMessage
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("output line is not one JSON object: %q", l)
			}
		}
	})
}
