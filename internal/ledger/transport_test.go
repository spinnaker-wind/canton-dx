// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "secret-token-xyz"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNewRejects(t *testing.T) {
	for _, u := range []string{
		"",
		"ftp://localhost",
		"http://user:pass@localhost:1/",
		"http://127.0.0.1/v2",
		"http://127.0.0.1/?q=1",
		"http://127.0.0.1/#frag",
	} {
		if _, err := New(u); err == nil {
			t.Errorf("New(%q) = nil error", u)
		}
	}
	if _, err := New("http://127.0.0.1:1"); err != nil {
		t.Fatalf("bare host: %v", err)
	}
	if _, err := New("http://127.0.0.1:1/"); err != nil {
		t.Fatalf("root path: %v", err)
	}
}

func TestAuthorizationRedacted(t *testing.T) {
	auth := "Bearer " + testToken
	body := []byte(`{"error":"rejected ` + testToken + `"}`)
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != auth {
			t.Errorf("Authorization=%q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(body)
	}, WithAuthorization(auth))
	_, err := c.LedgerEnd(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Contains(msg, testToken) || strings.Contains(msg, auth) {
		t.Fatalf("token leaked in error: %s", msg)
	}
	if strings.Contains(msg, "rejected") {
		t.Fatalf("error body leaked in error: %s", msg)
	}
	assertHTTPErrorMeta(t, msg, "401", "application/json", body)
}

func TestHTTPErrorBodyNotQuotedWhenLong(t *testing.T) {
	// Replaces the old "redact the token, then truncate to 256
	// bytes" path. A body that used to leak past a mid-token cut
	// is now identified only by length and digest.
	token := strings.Repeat("Tk", 40) // 80 bytes
	auth := "Bearer " + token
	body := []byte(strings.Repeat("A", 200) + token + strings.Repeat("B", 50))
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(body)
	}, WithAuthorization(auth))
	_, err := c.LedgerEnd(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Contains(msg, token) || strings.Contains(msg, "TkTk") {
		t.Fatalf("token leaked in error: %s", msg)
	}
	if strings.Contains(msg, "AAA") || strings.Contains(msg, "BBB") {
		t.Fatalf("body content leaked in error: %s", msg)
	}
	assertHTTPErrorMeta(t, msg, "401", "application/json", body)
}

func TestHTTPErrorBodyOmitsControlCharacters(t *testing.T) {
	raw := "err:\x1b[31m\x07boom"
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(raw))
	})
	_, err := c.LedgerEnd(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.ContainsRune(msg, '') || strings.ContainsRune(msg, '') {
		t.Fatalf("raw control bytes in error: %q", msg)
	}
	if strings.Contains(msg, "boom") || strings.Contains(msg, `err:`) {
		t.Fatalf("body content leaked in error: %s", msg)
	}
	assertHTTPErrorMeta(t, msg, "400", "text/plain", []byte(raw))
}

func TestRedactUnwrapsContextCancel(t *testing.T) {
	started := make(chan struct{})
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}, WithAuthorization("Bearer "+testToken), WithTimeout(5*time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	_, err := c.LedgerEnd(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("errors.Is Canceled = false: %v", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("token leaked: %v", err)
	}
}

func TestClientTimeout(t *testing.T) {
	started := make(chan struct{})
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}, WithTimeout(80*time.Millisecond))
	start := time.Now()
	_, err := c.LedgerEnd(context.Background())
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout")
	}
	if elapsed > time.Second {
		t.Fatalf("timeout too slow: %s", elapsed)
	}
	var te interface{ Timeout() bool }
	if !errors.As(err, &te) || !te.Timeout() {
		if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "Timeout") {
			t.Fatalf("not a timeout error: %v", err)
		}
	}
	select {
	case <-started:
	default:
		t.Fatal("handler was not reached")
	}
}

func TestRejectLegacyPaths(t *testing.T) {
	failRT := roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("banned path must not be sent")
		return nil, nil
	})
	c, err := New("http://127.0.0.1:1", WithHTTPClient(&http.Client{Transport: failRT}))
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{
		"/v2/updates/" + "trees",
		"/v2/updates/" + "flats",
		"/v2/updates/transaction-tree-by-" + "id",
		"/v2/updates/transaction-tree-by-" + "offset",
		"/v2/updates/transaction-by-" + "id",
		"/v2/updates/transaction-by-" + "offset",
		"/v2/commands/submit-and-wait-for-transaction-" + "tree",
		"/v2/state/active-contracts-" + "page",
		"/v2/package-" + "vetting",
		// normalize: case, slash collapse, percent-encoding
		"/V2/UPDATES/" + "TREES",
		"/v2//updates/" + "trees",
		"/v2/updates/%74" + "rees",
	}
	for _, p := range paths {
		_, err := c.do(context.Background(), http.MethodGet, p, nil)
		if err == nil || !strings.Contains(err.Error(), "refused legacy") {
			t.Errorf("GET %s: err=%v", p, err)
		}
	}
	// Deprecated/unsupported variants that remain refused even with non-GET or subpaths.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{"", "/v2/state/active-contracts-" + "page"},
		{http.MethodGet, "/V2//STATE/active-contracts-%70" + "age"},
		{http.MethodGet, "/v2/package-" + "vetting/list"},
		{http.MethodPost, "/v2/package-" + "vetting"},
		{http.MethodPost, "/v2/updates/" + "trees"},
	} {
		_, err := c.do(context.Background(), tc.method, tc.path, nil)
		if err == nil || !strings.Contains(err.Error(), "refused legacy") {
			t.Errorf("%s %s: err=%v", tc.method, tc.path, err)
		}
	}
}

func TestAllowsSupportedPostEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{
			name: "post_active_contracts_page",
			path: "/v2/state/active-contracts-" + "page",
			want: `{"activeContracts":[],"nextPageToken":""}`,
		},
		{
			name: "post_package_vetting_list",
			path: "/v2/package-" + "vetting/list",
			want: `{"vettedPackages":[]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Fatalf("method = %s, want POST", r.Method)
				}
				if r.URL.Path != tc.path {
					t.Fatalf("path = %s, want %s", r.URL.Path, tc.path)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.want))
			})
			got, err := c.do(context.Background(), http.MethodPost, tc.path, map[string]any{})
			if err != nil {
				t.Fatalf("POST %s unexpectedly refused: %v", tc.path, err)
			}
			if string(got) != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func setProxyEnv(t *testing.T) {
	t.Helper()
	const proxy = "http://203.0.113.2:8080"
	t.Setenv("HTTP_PROXY", proxy)
	t.Setenv("HTTPS_PROXY", proxy)
	t.Setenv("http_proxy", proxy)
	t.Setenv("https_proxy", proxy)
	t.Setenv("ALL_PROXY", proxy)
	t.Setenv("all_proxy", proxy)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
}

func innerTransport(t *testing.T, c *Client) *http.Transport {
	t.Helper()
	rt := c.hc.Transport
	if b, ok := rt.(banRT); ok {
		rt = b.base
	}
	tr, ok := rt.(*http.Transport)
	if !ok {
		t.Fatalf("transport type %T", rt)
	}
	return tr
}

func stubDial(tr *http.Transport) *[]string {
	var dialed []string
	tr.DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		return nil, errors.New("stub dial")
	}
	return &dialed
}

func TestNoHTTPProxy(t *testing.T) {
	setProxyEnv(t)
	c, err := New("http://203.0.113.1:9")
	if err != nil {
		t.Fatal(err)
	}
	tr := innerTransport(t, c)
	if tr.Proxy != nil {
		t.Fatal("Transport.Proxy is set")
	}
	dialed := stubDial(tr)
	_, err = c.LedgerEnd(context.Background())
	if err == nil {
		t.Fatal("expected stub dial error")
	}
	if len(*dialed) != 1 || (*dialed)[0] != "203.0.113.1:9" {
		t.Fatalf("dialed %v, want the target (not a proxy)", *dialed)
	}
}

func TestWithHTTPClientDefaultTransportNoProxy(t *testing.T) {
	setProxyEnv(t)
	c, err := New("http://203.0.113.1:9", WithHTTPClient(&http.Client{Transport: http.DefaultTransport}))
	if err != nil {
		t.Fatal(err)
	}
	tr := innerTransport(t, c)
	if tr == http.DefaultTransport {
		t.Fatal("DefaultTransport was not cloned")
	}
	if tr.Proxy != nil {
		t.Fatal("Transport.Proxy is set")
	}
	dialed := stubDial(tr)
	_, err = c.LedgerEnd(context.Background())
	if err == nil {
		t.Fatal("expected stub dial error")
	}
	if len(*dialed) != 1 || (*dialed)[0] != "203.0.113.1:9" {
		t.Fatalf("dialed %v, want the target (not a proxy)", *dialed)
	}
}

func TestWithHTTPClientZeroTimeoutKeepsDefault(t *testing.T) {
	c, err := New("http://127.0.0.1:1", WithHTTPClient(&http.Client{}))
	if err != nil {
		t.Fatal(err)
	}
	if c.hc.Timeout != defaultTimeout {
		t.Fatalf("Timeout=%s, want %s", c.hc.Timeout, defaultTimeout)
	}
}

func TestTransportBuiltOnce(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"offset":16}`))
	})
	tr := innerTransport(t, c)
	for i := 0; i < 50; i++ {
		if _, err := c.LedgerEnd(context.Background()); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if innerTransport(t, c) != tr {
			t.Fatalf("transport pointer changed on call %d", i)
		}
	}
}

func TestRejectLegacyOpaquePercent(t *testing.T) {
	failRT := roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("opaque path must not be sent")
		return nil, nil
	})
	c, err := New("http://127.0.0.1:1", WithHTTPClient(&http.Client{Transport: failRT}))
	if err != nil {
		t.Fatal(err)
	}
	// Five nestings of %25 so four PathUnescape steps still leave a '%'.
	p := "/v2/updates/%2525252574" + "rees"
	_, err = c.do(context.Background(), http.MethodGet, p, nil)
	if err == nil || !strings.Contains(err.Error(), "opaque path encoding") {
		t.Fatalf("err=%v", err)
	}
}

func TestRedirectNotFollowedLegacy(t *testing.T) {
	var follow atomic.Int32
	auth := "Bearer " + testToken
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(strings.ToLower(r.URL.Path), "trees") || strings.Contains(strings.ToLower(r.URL.Path), "flats") {
			follow.Add(1)
			if r.Header.Get("Authorization") != "" {
				t.Error("Authorization sent on follow-up")
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Location", "/v2/updates/"+"trees")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, WithAuthorization(auth))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.LedgerEnd(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("expected HTTP 302 error, got %v", err)
	}
	if strings.Contains(err.Error(), "Found") {
		t.Fatalf("reason phrase leaked: %v", err)
	}
	if strings.Contains(err.Error(), "Location") || strings.Contains(err.Error(), "trees") {
		t.Fatalf("error carried Location: %v", err)
	}
	if follow.Load() != 0 {
		t.Fatalf("follow-up requests=%d", follow.Load())
	}
}

func TestRedirectNotFollowedOtherPort(t *testing.T) {
	var hits atomic.Int32
	auth := "Bearer " + testToken
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("Authorization leaked to second server")
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(dst.Close)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", dst.URL+"/v2/parties")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	t.Cleanup(src.Close)
	c, err := New(src.URL, WithAuthorization(auth))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.AllocateParty(context.Background(), "Alice")
	if err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Fatalf("expected HTTP 307 error, got %v", err)
	}
	if strings.Contains(err.Error(), "Temporary Redirect") {
		t.Fatalf("reason phrase leaked: %v", err)
	}
	if strings.Contains(err.Error(), "Location") || strings.Contains(err.Error(), dst.URL) {
		t.Fatalf("error carried Location: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("follow-up requests=%d", hits.Load())
	}
}

func TestRedirectNotFollowedHTTPSToHTTP(t *testing.T) {
	var hits atomic.Int32
	auth := "Bearer " + testToken
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("Authorization leaked to HTTP server")
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(httpSrv.Close)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", httpSrv.URL+"/v2/state/ledger-end")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(tlsSrv.Close)
	c, err := New(tlsSrv.URL, WithHTTPClient(tlsSrv.Client()), WithAuthorization(auth))
	if err != nil {
		t.Fatal(err)
	}
	if c.hc.CheckRedirect == nil {
		t.Fatal("CheckRedirect was not forced")
	}
	_, err = c.LedgerEnd(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("expected HTTP 302 error, got %v", err)
	}
	if strings.Contains(err.Error(), "Found") {
		t.Fatalf("reason phrase leaked: %v", err)
	}
	if strings.Contains(err.Error(), "Location") || strings.Contains(err.Error(), httpSrv.URL) {
		t.Fatalf("error carried Location: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("follow-up requests=%d", hits.Load())
	}
}

func writeRawStatus(t *testing.T, w http.ResponseWriter, statusLine, contentType, body string) {
	t.Helper()
	hj, ok := w.(http.Hijacker)
	if !ok {
		t.Fatal("ResponseWriter is not a Hijacker")
	}
	conn, bufrw, err := hj.Hijack()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if contentType == "" {
		_, _ = fmt.Fprintf(bufrw, "HTTP/1.1 %s\r\nConnection: close\r\nContent-Length: 0\r\n\r\n", statusLine)
	} else {
		_, _ = fmt.Fprintf(bufrw, "HTTP/1.1 %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
			statusLine, contentType, len(body), body)
	}
	if err := bufrw.Flush(); err != nil {
		t.Errorf("flush: %v", err)
	}
}

func TestHTTPStatusReasonNotInterpolated(t *testing.T) {
	secret := "cdx-marker-STATUS-REASON-should-never-leak"
	// Unit: a crafted 4xx/5xx Status string must not appear; only the code.
	resp := &http.Response{
		Status:     "400 " + secret,
		StatusCode: 400,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
	err := httpStatusError("POST", "/v2/commands/submit-and-wait-for-transaction", resp, []byte(`{"error":"`+secret+`"}`))
	msg := err.Error()
	if !strings.Contains(msg, "HTTP 400") {
		t.Fatalf("missing HTTP 400 in %s", msg)
	}
	if strings.Contains(msg, secret) {
		t.Fatalf("reason/body leaked: %s", msg)
	}

	auth := "Bearer " + testToken
	for _, tc := range []struct {
		name       string
		statusLine string
		code       string
		body       string
		ct         string
	}{
		{name: "4xx crafted status line", statusLine: "400 " + secret, code: "400", body: `{"error":"` + secret + `"}`, ct: "application/json"},
		{name: "3xx secret reason", statusLine: "302 " + secret, code: "302", body: "", ct: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeRawStatus(t, w, tc.statusLine, tc.ct, tc.body)
			}))
			t.Cleanup(srv.Close)
			c, err := New(srv.URL, WithAuthorization(auth))
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.LedgerEnd(context.Background())
			if err == nil {
				t.Fatal("expected status error")
			}
			got := err.Error()
			if !strings.Contains(got, "HTTP "+tc.code) {
				t.Fatalf("missing HTTP %s in %s", tc.code, got)
			}
			if strings.Contains(got, secret) {
				t.Fatalf("reason phrase leaked: %s", got)
			}
			if strings.Contains(got, tc.statusLine) {
				t.Fatalf("status line leaked: %s", got)
			}
		})
	}
}

// assertHTTPErrorMeta checks that msg is a fail-closed HTTP error:
// it names the status, the sanitised content-type, the body length
// and the 16-hex sha256 prefix, and it does not contain the body.
func assertHTTPErrorMeta(t *testing.T, msg, status, contentType string, body []byte) {
	t.Helper()
	if !strings.Contains(msg, "HTTP "+status) {
		t.Fatalf("missing HTTP %s in %s", status, msg)
	}
	if !strings.Contains(msg, "content-type="+contentType) {
		t.Fatalf("missing content-type=%s in %s", contentType, msg)
	}
	if !strings.Contains(msg, fmt.Sprintf("bytes=%d", len(body))) {
		t.Fatalf("missing bytes=%d in %s", len(body), msg)
	}
	sum := sha256.Sum256(body)
	prefix := hex.EncodeToString(sum[:])[:errorBodySHAPrefix]
	if !strings.Contains(msg, "sha256="+prefix) {
		t.Fatalf("missing sha256=%s in %s", prefix, msg)
	}
	if len(body) > 0 && strings.Contains(msg, string(body)) {
		t.Fatalf("raw body leaked in error: %s", msg)
	}
}

func TestHTTPErrorBodyNeverQuoted(t *testing.T) {
	marker := "cdx-marker-SECRET-should-never-leak-9f86d081"
	token := "ghp_notarealtoken_LEAKME_0123456789abcdef"
	contract := `{"contractId":"00abcdeadbeef","templateId":"#iou:Iou:Iou","payload":{"issuer":"Bank","secret":"` + marker + `"}}`
	longUTF8 := strings.Repeat("コントラクト内容泄漏测试", 40) // well over the old 256-byte quote cap
	cases := []struct {
		name     string
		status   int
		ctype    string
		body     string
		wantCT   string
		wantCode string
		leaks    []string
	}{
		{
			name:   "4xx secret and token",
			status: http.StatusUnauthorized,
			ctype:  "application/json; charset=utf-8",
			body:   `{"error":"rejected ` + token + `","hint":"` + marker + `"}`,
			wantCT: "application/json",
			leaks:  []string{marker, token, "rejected", "hint"},
		},
		{
			name:   "5xx contract payload",
			status: http.StatusInternalServerError,
			ctype:  "application/json",
			body:   contract,
			wantCT: "application/json",
			leaks:  []string{marker, "00abcdeadbeef", "issuer", "Bank"},
		},
		{
			name:   "long UTF-8 body",
			status: http.StatusBadGateway,
			ctype:  "text/plain; charset=utf-8",
			body:   longUTF8,
			wantCT: "text/plain",
			leaks:  []string{"コントラクト", "泄漏"},
		},
		{
			name:     "allowlisted Canton code only",
			status:   http.StatusBadRequest,
			ctype:    "application/json",
			body:     `{"code":"COMMAND_PREPROCESSING_FAILED","cause":"` + marker + `","context":{"contractId":"00abc"}}`,
			wantCT:   "application/json",
			wantCode: "COMMAND_PREPROCESSING_FAILED",
			leaks:    []string{marker, "00abc", "cause"},
		},
		{
			name:   "code that looks like a payload is dropped",
			status: http.StatusBadRequest,
			ctype:  "application/json",
			body:   `{"code":"see cause: ` + marker + `","cause":"` + marker + `"}`,
			wantCT: "application/json",
			leaks:  []string{marker, "see cause"},
		},
		{
			name:   "empty body, missing content-type",
			status: http.StatusForbidden,
			ctype:  "",
			body:   "",
			wantCT: "absent",
		},
		{
			name:   "unrecognized content-type",
			status: http.StatusTeapot,
			ctype:  "application/json\nX-Inject: " + marker,
			body:   marker,
			wantCT: "unrecognized",
			leaks:  []string{marker, "X-Inject"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.ctype != "" {
					w.Header().Set("Content-Type", tc.ctype)
				}
				w.WriteHeader(tc.status)
				if len(body) > 0 {
					_, _ = w.Write(body)
				}
			})
			_, err := c.LedgerEnd(context.Background())
			if err == nil {
				t.Fatal("expected error")
			}
			msg := err.Error()
			for _, leak := range tc.leaks {
				if strings.Contains(msg, leak) {
					t.Fatalf("leaked %q in error: %s", leak, msg)
				}
			}
			assertHTTPErrorMeta(t, msg, fmt.Sprintf("%d", tc.status), tc.wantCT, body)
			if tc.wantCode != "" {
				if !strings.Contains(msg, "code="+tc.wantCode) {
					t.Fatalf("missing code=%s in %s", tc.wantCode, msg)
				}
			} else if strings.Contains(msg, "; code=") {
				t.Fatalf("unexpected code in %s", msg)
			}
			var se *StatusError
			if !errors.As(err, &se) || se == nil {
				t.Fatalf("errors.As(*StatusError) failed: %T %v", err, err)
			}
			if se.Status != tc.status {
				t.Fatalf("Status=%d want %d", se.Status, tc.status)
			}
			if se.Code != tc.wantCode {
				t.Fatalf("Code=%q want %q", se.Code, tc.wantCode)
			}
			for _, leak := range tc.leaks {
				if strings.Contains(se.Code, leak) {
					t.Fatalf("leaked %q in Code", leak)
				}
			}
		})
	}
}

func TestAllowlistedCode(t *testing.T) {
	if got := allowlistedCode([]byte(`{"code":"CONTRACT_NOT_FOUND"}`)); got != "CONTRACT_NOT_FOUND" {
		t.Fatalf("got %q", got)
	}
	if got := allowlistedCode([]byte(`{"code":"command_failed"}`)); got != "" {
		t.Fatalf("lowercase code accepted: %q", got)
	}
	if got := allowlistedCode([]byte(`{"code":3}`)); got != "" {
		t.Fatalf("numeric code accepted: %q", got)
	}
	if got := allowlistedCode([]byte(`{"error":{"code":"CONTRACT_NOT_FOUND"}}`)); got != "" {
		t.Fatalf("nested code accepted: %q", got)
	}
	if got := allowlistedCode([]byte(`not json`)); got != "" {
		t.Fatalf("non-json accepted: %q", got)
	}
	// A code long enough to be a payload is dropped (64+1 after the first letter).
	long := "A" + strings.Repeat("B", 64)
	if got := allowlistedCode([]byte(`{"code":"` + long + `"}`)); got != "" {
		t.Fatalf("oversized code accepted: %q", got)
	}
}

func TestSafeContentType(t *testing.T) {
	if got := safeContentType(nil); got != "absent" {
		t.Fatalf("nil header: %q", got)
	}
	h := make(http.Header)
	if got := safeContentType(h); got != "absent" {
		t.Fatalf("empty: %q", got)
	}
	h.Set("Content-Type", "Application/JSON; charset=utf-8")
	if got := safeContentType(h); got != "application/json" {
		t.Fatalf("json: %q", got)
	}
	h.Set("Content-Type", "not a media type at all;;;")
	if got := safeContentType(h); got != "unrecognized" {
		t.Fatalf("junk: %q", got)
	}
}

func TestStatusError(t *testing.T) {
	marker := "cdx-marker-STATUSERROR-should-never-leak"
	auth := "Bearer " + testToken
	bodyWithCode := []byte(`{"code":"COMMAND_PREPROCESSING_FAILED","cause":"` + marker + `","token":"` + testToken + `"}`)
	resp := &http.Response{
		Status:     "400 " + marker,
		StatusCode: http.StatusBadRequest,
		Header: http.Header{
			"Content-Type":  []string{"application/json; charset=utf-8"},
			"Authorization": []string{auth},
			"Set-Cookie":    []string{"session=" + testToken},
		},
	}
	err := httpStatusError("POST", "/v2/commands/submit-and-wait-for-transaction", resp, bodyWithCode)
	var se *StatusError
	if !errors.As(err, &se) || se == nil {
		t.Fatalf("httpStatusError is not *StatusError: %T %v", err, err)
	}
	if se.Status != http.StatusBadRequest {
		t.Fatalf("Status=%d", se.Status)
	}
	if se.Code != "COMMAND_PREPROCESSING_FAILED" {
		t.Fatalf("Code=%q", se.Code)
	}

	leaks := []string{marker, testToken, auth, "Authorization", "Set-Cookie", "session=", "cause", "400 " + marker}
	assertNoStatusErrorLeaks(t, se, leaks)
	assertHTTPErrorMeta(t, se.Error(), "400", "application/json", bodyWithCode)
	if !strings.Contains(se.Error(), "code=COMMAND_PREPROCESSING_FAILED") {
		t.Fatalf("missing code in %s", se.Error())
	}

	// Through Client.redact: errors.As still finds *StatusError, and
	// neither the wrapper message nor the typed value carries tokens.
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Authorization", auth)
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write(bodyWithCode)
	}, WithAuthorization(auth))
	_, got := c.LedgerEnd(context.Background())
	if got == nil {
		t.Fatal("expected error")
	}
	var wrapped *StatusError
	if !errors.As(got, &wrapped) || wrapped == nil {
		t.Fatalf("errors.As(*StatusError) failed through redact: %T %v", got, got)
	}
	if wrapped.Status != http.StatusConflict {
		t.Fatalf("wrapped Status=%d", wrapped.Status)
	}
	if wrapped.Code != "COMMAND_PREPROCESSING_FAILED" {
		t.Fatalf("wrapped Code=%q", wrapped.Code)
	}
	assertNoStatusErrorLeaks(t, wrapped, leaks)
	if strings.Contains(got.Error(), testToken) || strings.Contains(got.Error(), marker) {
		t.Fatalf("token or body leaked through redact: %s", got.Error())
	}

	// Undecodable body: Status is set, Code is empty.
	raw := []byte(`{"error":"` + marker + `"}`)
	err = httpStatusError("GET", "/v2/state/ledger-end", &http.Response{StatusCode: 401, Header: http.Header{"Content-Type": []string{"application/json"}}}, raw)
	var undecoded *StatusError
	if !errors.As(err, &undecoded) {
		t.Fatal("expected *StatusError")
	}
	if undecoded.Status != 401 || undecoded.Code != "" {
		t.Fatalf("Status=%d Code=%q", undecoded.Status, undecoded.Code)
	}
	if strings.Contains(undecoded.Error(), "; code=") {
		t.Fatalf("unexpected code in %s", undecoded.Error())
	}
	assertNoStatusErrorLeaks(t, undecoded, []string{marker})

	// Nil response: numeric status 0, no panic, no body leak.
	err = httpStatusError("POST", "/v2/commands/submit-and-wait-for-transaction", nil, raw)
	var nilResp *StatusError
	if !errors.As(err, &nilResp) || nilResp.Status != 0 || nilResp.Code != "" {
		t.Fatalf("nil resp: %+v", err)
	}
	assertNoStatusErrorLeaks(t, nilResp, []string{marker})

	if msg := (*StatusError)(nil).Error(); msg != "ledger: HTTP status error" {
		t.Fatalf("nil Error()=%q", msg)
	}

	// A hand-built value with only Status and Code, as a later
	// caller test might construct, reports both when Code is
	// allowlisted and drops a Code that looks like a payload.
	hand := &StatusError{Status: http.StatusConflict, Code: "DAML_AUTHORIZATION_ERROR"}
	if hand.Error() != "ledger: HTTP 409; code=DAML_AUTHORIZATION_ERROR" {
		t.Fatalf("hand-built Error()=%q", hand.Error())
	}
	dirty := &StatusError{Status: 400, Code: "see cause: " + marker}
	if dirty.Error() != "ledger: HTTP 400" {
		t.Fatalf("dirty Code printed: %q", dirty.Error())
	}
	if strings.Contains(dirty.Error(), marker) {
		t.Fatalf("dirty Code leaked: %s", dirty.Error())
	}
}

func assertNoStatusErrorLeaks(t *testing.T, se *StatusError, leaks []string) {
	t.Helper()
	texts := []string{
		se.Error(),
		fmt.Sprintf("%v", se),
		fmt.Sprintf("%+v", se),
		fmt.Sprintf("%#v", se),
		fmt.Sprintf("%s", se),
		se.Code,
		se.method,
		se.apiPath,
		se.contentType,
		se.shaPrefix,
	}
	for _, leak := range leaks {
		if leak == "" {
			continue
		}
		for _, text := range texts {
			if strings.Contains(text, leak) {
				t.Fatalf("leaked %q in %q", leak, text)
			}
		}
	}
}
