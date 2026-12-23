// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// goldenPrepareRequest is the request that testdata/prepare-submission-request.json
// encodes. Every optional field is set so the golden covers the whole
// body; the minimal shape is checked separately.
func goldenPrepareRequest() PrepareRequest {
	return PrepareRequest{
		CommandID: "cmd-golden-1",
		UserID:    "prepare-user",
		ActAs:     []string{"Alice::1220aaaa"},
		ReadAs:    []string{"Bob::1220bbbb"},
		Commands: []json.RawMessage{json.RawMessage(
			`{"CreateCommand":{"templateId":"#example-pkg:Example:Note","createArguments":{"owner":"Alice::1220aaaa","body":"hello"}}}`)},
		Disclosed:                    []DisclosedContract{{TemplateID: "#example-pkg:Example:Note", ContractID: "00aa11", Blob: "YmxvYg=="}},
		SynchronizerID:               "synchronizer-1::1220cccc",
		PackageIDSelectionPreference: []string{"pkg-pref-1"},
	}
}

// minimalPrepareRequest is the smallest valid request: no readAs, no
// disclosed contracts, nil package preference.
func minimalPrepareRequest() PrepareRequest {
	return PrepareRequest{
		CommandID:      "cmd-min",
		UserID:         "prepare-user",
		ActAs:          []string{"Alice::1220aaaa"},
		Commands:       []json.RawMessage{json.RawMessage(`{"CreateCommand":{"templateId":"#p:M:T","createArguments":{}}}`)},
		SynchronizerID: "synchronizer-1::1220cccc",
	}
}

// captureServer answers every request with status and body and records
// the last request's method, path, Content-Type, Authorization and body.
type captureServer struct {
	method, path, ctype, auth string
	body                      []byte
	calls                     atomic.Int32
}

func (cs *captureServer) handler(status int, reply []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cs.calls.Add(1)
		cs.method, cs.path, cs.ctype, cs.auth = r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("Authorization")
		cs.body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(reply)
	}
}

// TestPrepareSubmissionRequestGolden checks the exact request body, the
// route, the method and the headers for a request with every field set.
// The golden file is hand-written; the body must equal it byte for byte
// after both are compacted (encoding/json already emits compact JSON).
func TestPrepareSubmissionRequestGolden(t *testing.T) {
	cs := &captureServer{}
	c := testClient(t, cs.handler(200, fixture(t, "prepare-submission-response.json")), WithBearerToken("tok-abc.DEF_123"))
	if _, err := c.PrepareSubmission(context.Background(), goldenPrepareRequest()); err != nil {
		t.Fatal(err)
	}
	if cs.method != http.MethodPost || cs.path != "/v2/interactive-submission/prepare" {
		t.Fatalf("got %s %s", cs.method, cs.path)
	}
	if cs.ctype != "application/json" || cs.auth != "Bearer tok-abc.DEF_123" {
		t.Fatalf("headers: content-type=%q authorization=%q", cs.ctype, cs.auth)
	}
	want := bytes.TrimSpace(fixture(t, "prepare-submission-request.json"))
	if !bytes.Equal(cs.body, want) {
		t.Fatalf("request body differs from golden:\n got %s\nwant %s", cs.body, want)
	}
}

// TestPrepareSubmissionAlwaysSendsRequiredFields pins the 3.7.4 facts the
// S0 spike found (run 49173483398): synchronizerId and
// packageIdSelectionPreference are required although the OpenAPI says
// optional, and the hashing scheme is always named. A nil preference must
// encode as [], never null; empty optional fields must be left out.
func TestPrepareSubmissionAlwaysSendsRequiredFields(t *testing.T) {
	cs := &captureServer{}
	c := testClient(t, cs.handler(200, fixture(t, "prepare-submission-response.json")))
	for name, req := range map[string]PrepareRequest{
		"nil preference": minimalPrepareRequest(),
		"empty preference": func() PrepareRequest {
			r := minimalPrepareRequest()
			r.PackageIDSelectionPreference = []string{}
			return r
		}(),
	} {
		if _, err := c.PrepareSubmission(context.Background(), req); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(cs.body, &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got["packageIdSelectionPreference"]) != "[]" {
			t.Errorf("%s: packageIdSelectionPreference=%s, want []", name, got["packageIdSelectionPreference"])
		}
		if string(got["synchronizerId"]) != `"synchronizer-1::1220cccc"` {
			t.Errorf("%s: synchronizerId=%s", name, got["synchronizerId"])
		}
		if string(got["hashingSchemeVersion"]) != `"`+HashingSchemeV2+`"` || HashingSchemeV2 != "HASHING_SCHEME_VERSION_V2" {
			t.Errorf("%s: hashingSchemeVersion=%s", name, got["hashingSchemeVersion"])
		}
		for _, absent := range []string{"readAs", "disclosedContracts"} {
			if _, ok := got[absent]; ok {
				t.Errorf("%s: empty optional field %q must be left out", name, absent)
			}
		}
	}
}

// TestPrepareSubmissionBodyIsMarshalled proves the body comes from
// encoding/json over typed structs. Values that would break out of a
// concatenated string (quotes, backslashes, a closing brace, a key
// injection attempt, U+2028) must round-trip as data and add no key.
func TestPrepareSubmissionBodyIsMarshalled(t *testing.T) {
	cs := &captureServer{}
	c := testClient(t, cs.handler(200, fixture(t, "prepare-submission-response.json")))
	nasty := `Alice","actAs":["Mallory"],"x":"\\ }{ \u2028`
	req := minimalPrepareRequest()
	req.ActAs = []string{nasty}
	req.CommandID = `cmd"},"synchronizerId":"evil`
	if _, err := c.PrepareSubmission(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	var got struct {
		UserID         string          `json:"userId"`
		Commands       json.RawMessage `json:"commands"`
		PackagePref    json.RawMessage `json:"packageIdSelectionPreference"`
		HashingScheme  string          `json:"hashingSchemeVersion"`
		CommandID      string          `json:"commandId"`
		ActAs          []string        `json:"actAs"`
		SynchronizerID string          `json:"synchronizerId"`
	}
	dec := json.NewDecoder(bytes.NewReader(cs.body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("body is not the typed shape: %v", err)
	}
	if len(got.ActAs) != 1 || got.ActAs[0] != nasty || got.CommandID != req.CommandID || got.SynchronizerID != req.SynchronizerID {
		t.Fatalf("values did not round-trip as data: %+v", got)
	}
	// The wire struct has exactly the documented keys and nothing else.
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(cs.body, &keys)
	if len(keys) != 7 {
		t.Fatalf("want 7 keys for a minimal request, got %d", len(keys))
	}
}

// TestPrepareSubmissionValidation lists every local refusal. No request
// may be sent, and no message may repeat a caller value.
func TestPrepareSubmissionValidation(t *testing.T) {
	const secretParty = "Secret-Party-Value-9"
	bad := map[string]func(*PrepareRequest){
		"empty command id":      func(r *PrepareRequest) { r.CommandID = "" },
		"long command id":       func(r *PrepareRequest) { r.CommandID = strings.Repeat("c", 256) },
		"control in command id": func(r *PrepareRequest) { r.CommandID = "a\nb" },
		"empty user id":         func(r *PrepareRequest) { r.UserID = "" },
		"bad user id":           func(r *PrepareRequest) { r.UserID = "a/b" },
		"dot user id":           func(r *PrepareRequest) { r.UserID = ".." },
		"no act as":             func(r *PrepareRequest) { r.ActAs = nil },
		"empty act as":          func(r *PrepareRequest) { r.ActAs = []string{secretParty, ""} },
		"control in act as":     func(r *PrepareRequest) { r.ActAs = []string{secretParty + "\x00"} },
		"empty read as":         func(r *PrepareRequest) { r.ReadAs = []string{secretParty, ""} },
		"no commands":           func(r *PrepareRequest) { r.Commands = nil },
		"command not object":    func(r *PrepareRequest) { r.Commands = []json.RawMessage{json.RawMessage(`[1]`)} },
		"command empty":         func(r *PrepareRequest) { r.Commands = []json.RawMessage{nil} },
		"no synchronizer":       func(r *PrepareRequest) { r.SynchronizerID = "" },
		"empty preference":      func(r *PrepareRequest) { r.PackageIDSelectionPreference = []string{secretParty, ""} },
		"disclosed no blob": func(r *PrepareRequest) {
			r.Disclosed = []DisclosedContract{{TemplateID: "t", ContractID: "c"}}
		},
	}
	for name, mutate := range bad {
		cs := &captureServer{}
		c := testClient(t, cs.handler(200, fixture(t, "prepare-submission-response.json")))
		req := minimalPrepareRequest()
		mutate(&req)
		res, err := c.PrepareSubmission(context.Background(), req)
		if err == nil || res != nil {
			t.Errorf("%s: want an error and nil result, got %v %v", name, res, err)
			continue
		}
		if cs.calls.Load() != 0 {
			t.Errorf("%s: a request was sent", name)
		}
		if strings.Contains(err.Error(), secretParty) {
			t.Errorf("%s: error repeats a caller value: %v", name, err)
		}
	}
	// Invalid JSON inside a command is refused by encoding/json, before any request.
	cs := &captureServer{}
	c := testClient(t, cs.handler(200, nil))
	req := minimalPrepareRequest()
	req.Commands = []json.RawMessage{json.RawMessage(`{"a":`)}
	if _, err := c.PrepareSubmission(context.Background(), req); err == nil || cs.calls.Load() != 0 {
		t.Fatalf("invalid JSON command: err=%v calls=%d", err, cs.calls.Load())
	}
}

// TestPrepareSubmissionResponse decodes the hand-written success fixture.
func TestPrepareSubmissionResponse(t *testing.T) {
	c := testClient(t, (&captureServer{}).handler(200, fixture(t, "prepare-submission-response.json")))
	res, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest())
	if err != nil {
		t.Fatal(err)
	}
	wantTx := append([]byte("cdx-hand-written-prepared-transaction-bytes"), 0, 1, 2, 0xff)
	if !bytes.Equal(res.Transaction, wantTx) {
		t.Errorf("transaction bytes = %q", res.Transaction)
	}
	for i, b := range res.Hash {
		if int(b) != i {
			t.Fatalf("hash byte %d = %d", i, b)
		}
	}
	if res.HashingSchemeVersion != HashingSchemeV2 {
		t.Errorf("scheme=%q", res.HashingSchemeVersion)
	}
	if !strings.Contains(string(res.CostEstimation), "totalTrafficCostEstimation") {
		t.Errorf("cost estimation not kept: %s", res.CostEstimation)
	}
}

// TestPrepareSubmissionBadResponses checks every unusable 2xx answer
// fails closed with no result and no server text in the message.
func TestPrepareSubmissionBadResponses(t *testing.T) {
	b64 := func(n int) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, n)) }
	ok := func(mod func(m map[string]any)) string {
		m := map[string]any{"preparedTransaction": b64(10), "preparedTransactionHash": b64(32), "hashingSchemeVersion": HashingSchemeV2}
		mod(m)
		b, _ := json.Marshal(m)
		return string(b)
	}
	cases := map[string]string{
		"not json":           `not json`,
		"json array":         `[]`,
		"missing tx":         ok(func(m map[string]any) { delete(m, "preparedTransaction") }),
		"missing hash":       ok(func(m map[string]any) { delete(m, "preparedTransactionHash") }),
		"empty tx":           ok(func(m map[string]any) { m["preparedTransaction"] = "" }),
		"tx not base64":      ok(func(m map[string]any) { m["preparedTransaction"] = "***" }),
		"tx url-safe base64": ok(func(m map[string]any) { m["preparedTransaction"] = "_-8=" }),
		"hash not base64":    ok(func(m map[string]any) { m["preparedTransactionHash"] = "***" }),
		"hash 31 bytes":      ok(func(m map[string]any) { m["preparedTransactionHash"] = b64(31) }),
		"hash 33 bytes":      ok(func(m map[string]any) { m["preparedTransactionHash"] = b64(33) }),
		"scheme missing":     ok(func(m map[string]any) { delete(m, "hashingSchemeVersion") }),
		"scheme v3":          ok(func(m map[string]any) { m["hashingSchemeVersion"] = "HASHING_SCHEME_VERSION_V3" }),
		"scheme hostile":     ok(func(m map[string]any) { m["hashingSchemeVersion"] = "SERVER-TEXT-MUST-NOT-APPEAR" }),
		"tx wrong type":      ok(func(m map[string]any) { m["preparedTransaction"] = 5 }),
	}
	for name, body := range cases {
		c := testClient(t, (&captureServer{}).handler(200, []byte(body)))
		res, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest())
		if err == nil || res != nil {
			t.Errorf("%s: want error and nil result, got %v %v", name, res, err)
			continue
		}
		if strings.Contains(err.Error(), "SERVER-TEXT-MUST-NOT-APPEAR") {
			t.Errorf("%s: server text in error: %v", name, err)
		}
	}
	// The real V4 answer shape (hand-written copy) is refused as well.
	c := testClient(t, (&captureServer{}).handler(200, fixture(t, "prepare-submission-response-v4.json")))
	if _, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest()); err == nil || !strings.Contains(err.Error(), HashingSchemeV2) {
		t.Fatalf("V4 answer: %v", err)
	}
}

// TestPrepareSubmissionStatusError: a participant rejection is a
// *StatusError with the allowlisted code; its cause text and the token
// never reach the message.
func TestPrepareSubmissionStatusError(t *testing.T) {
	const tok = "tok-status-secret-77"
	c := testClient(t, (&captureServer{}).handler(400, fixture(t, "prepare-submission-error.json")), WithBearerToken(tok))
	res, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest())
	var se *StatusError
	if res != nil || !errors.As(err, &se) || se.Status != 400 || se.Code != "DAML_AUTHORIZATION_ERROR" {
		t.Fatalf("want *StatusError 400 DAML_AUTHORIZATION_ERROR, got %v (%v)", err, res)
	}
	for _, leak := range []string{"hand-written cause text", "Alice::1220aaaa", tok} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error repeats %q: %v", leak, err)
		}
	}
}

// padTo returns body followed by spaces (valid JSON whitespace) so the
// result is exactly n bytes.
func padTo(body []byte, n int) []byte {
	return append(append([]byte{}, body...), bytes.Repeat([]byte(" "), n-len(body))...)
}

// TestPrepareSubmissionResponseCap is the L-5 behaviour. A response of
// exactly 1 MiB (maxBody) is accepted; one byte more is the clear
// "prepared transaction too large" error, matching
// ErrPreparedTransactionTooLarge. An oversized ERROR body is not
// reported as a prepared transaction, and other calls keep the generic
// "response too large" text.
func TestPrepareSubmissionResponseCap(t *testing.T) {
	if maxBody != 1<<20 {
		t.Fatalf("maxBody=%d; the decoder cap in the plan is derived from 1 MiB", maxBody)
	}
	okBody := fixture(t, "prepare-submission-response.json")
	t.Run("exactly 1 MiB is accepted", func(t *testing.T) {
		c := testClient(t, (&captureServer{}).handler(200, padTo(okBody, maxBody)))
		if _, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("1 MiB plus one byte is too large", func(t *testing.T) {
		c := testClient(t, (&captureServer{}).handler(200, padTo(okBody, maxBody+1)))
		res, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest())
		if res != nil || !errors.Is(err, ErrPreparedTransactionTooLarge) || !strings.Contains(err.Error(), "prepared transaction too large") {
			t.Fatalf("want ErrPreparedTransactionTooLarge, got %v", err)
		}
	})
	t.Run("a huge transaction field is too large, not a decode error", func(t *testing.T) {
		huge := []byte(`{"preparedTransaction":"` + strings.Repeat("A", maxBody) + `"}`)
		c := testClient(t, (&captureServer{}).handler(200, huge))
		if _, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest()); !errors.Is(err, ErrPreparedTransactionTooLarge) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("oversized error body is a plain response too large", func(t *testing.T) {
		c := testClient(t, (&captureServer{}).handler(400, bytes.Repeat([]byte("x"), maxBody+1)))
		_, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest())
		if err == nil || errors.Is(err, ErrPreparedTransactionTooLarge) || !strings.Contains(err.Error(), "response too large") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("other calls keep the generic text", func(t *testing.T) {
		c := testClient(t, (&captureServer{}).handler(200, bytes.Repeat([]byte(" "), maxBody+1)))
		_, err := c.LedgerEnd(context.Background())
		if err == nil || errors.Is(err, ErrPreparedTransactionTooLarge) || !strings.HasSuffix(err.Error(), "response too large") {
			t.Fatalf("got %v", err)
		}
	})
}

// TestPrepareSubmissionHonoursLegacyBan: the prepare route is allowed,
// the legacy routes stay refused, and the client sends nothing to a
// refused route.
func TestPrepareSubmissionHonoursLegacyBan(t *testing.T) {
	if err := rejectLegacy(http.MethodPost, mustURL(t, "http://h"+prepareSubmissionPath)); err != nil {
		t.Fatalf("prepare route refused: %v", err)
	}
	// Needles are concatenated so this file is not itself a grep hit.
	for _, p := range []string{"/v2/updates/" + "trees", "/v2/commands/transaction-tree-by-" + "id", "/v2/updates/" + "flats"} {
		if err := rejectLegacy(http.MethodPost, mustURL(t, "http://h"+p)); err == nil {
			t.Errorf("legacy path %q not refused", p)
		}
	}
	var sent atomic.Int32
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return nil, errors.New("must not be reached")
	})}
	c, err := New("http://127.0.0.1:1", WithHTTPClient(hc))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.do(context.Background(), http.MethodPost, "/v2/updates/"+"trees", map[string]string{}); err == nil || sent.Load() != 0 {
		t.Fatalf("legacy path went out: err=%v sent=%d", err, sent.Load())
	}
}

// TestNoExecutePathInPackage: this package only prepares. No non-test
// source file may name the interactive-submission execute routes.
func TestNoExecutePathInPackage(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v %d", err, len(files))
	}
	// Needles are concatenated so this file is not itself a hit.
	needles := []string{"interactive-submission/" + "execute", "executeAnd" + "Wait", "ExecuteSubmission"}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range needles {
			if strings.Contains(strings.ToLower(string(src)), strings.ToLower(n)) {
				t.Errorf("%s mentions %q: no execute path may exist in internal/ledger", f, n)
			}
		}
	}
}

// TestPrepareSubmissionTokenRedaction: a transport that echoes the
// Authorization header into its error must not leak it through the
// error text or any wrapped level (Y-L6), for a prepare call.
func TestPrepareSubmissionTokenRedaction(t *testing.T) {
	const tok = "tok-prepare-secret-4242"
	echo := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &echoError{header: r.Header.Get("Authorization"), cause: io.ErrUnexpectedEOF}
	})
	c, err := New("http://127.0.0.1:1", WithHTTPClient(&http.Client{Transport: echo}), WithBearerToken(tok))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.PrepareSubmission(context.Background(), minimalPrepareRequest())
	if err == nil {
		t.Fatal("want an error")
	}
	assertNoLeak(t, err, "Bearer "+tok, tok)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("errors.Is(io.ErrUnexpectedEOF) lost: %v", err)
	}
}

// mustURL parses s or fails the test.
func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
