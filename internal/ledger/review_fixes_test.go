// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Tests for the independent security review of PR #327 (report
// review-327-b705afc5-2026-12-13): MEDIUM-1 (fmt must not print the
// token), MEDIUM-2 (no credential over plain http to a non-loopback
// host), LOW-1 (net.Error through the redacted chain) and INFO-3 (the
// transport refuses the interactive execute routes).

// printVerbs are the seven verbs the independent security reviewer asked to cover (#85 Z-L2).
var printVerbs = []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"}

// TestClientFormatNeverPrintsToken (MEDIUM-1): for both token options,
// none of the seven verbs prints the token or the Authorization value,
// for a Client value or a *Client, nor when the client sits inside a
// struct, a slice or a map. The printed text must still say it is a
// ledger.Client, so the check cannot pass by printing nothing.
func TestClientFormatNeverPrintsToken(t *testing.T) {
	const tok = "tok-MEDIUM1-secret_Value.77"
	for _, opt := range []struct {
		name string
		o    Option
	}{{"WithAuthorization", WithAuthorization("Bearer " + tok)}, {"WithBearerToken", WithBearerToken(tok)}} {
		c, err := New("http://127.0.0.1:1", opt.o)
		if err != nil {
			t.Fatalf("%s: %v", opt.name, err)
		}
		type holder struct{ C *Client }
		shapes := map[string]any{
			"*Client":         c,
			"Client value":    *c,
			"struct field":    holder{C: c},
			"struct value":    struct{ C Client }{C: *c},
			"slice":           []*Client{c},
			"slice of values": []Client{*c},
			"map":             map[string]*Client{"k": c},
		}
		for shape, v := range shapes {
			for _, verb := range printVerbs {
				out := fmt.Sprintf(verb, v)
				for _, secret := range []string{tok, "Bearer " + tok} {
					if strings.Contains(out, secret) {
						t.Errorf("%s, %s, %s: token leaked: %s", opt.name, shape, verb, out)
					}
				}
				if !strings.Contains(out, "ledger.Client{") {
					t.Errorf("%s, %s, %s: unexpected text %q", opt.name, shape, verb, out)
				}
			}
		}
	}
	// A client without a credential says so, and a refused token is not printed either.
	c, err := New("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%v", c); !strings.Contains(got, "auth:none") || !strings.Contains(got, "base:http://127.0.0.1:1") {
		t.Errorf("no-auth client printed %q", got)
	}
}

// TestNewRefusesCredentialOverPlainHTTP (MEDIUM-2): https remote is ok,
// http loopback is ok, http remote is refused with a fixed error that
// does not repeat the token or the host, and http remote without a
// credential is ok. Both token options are covered.
func TestNewRefusesCredentialOverPlainHTTP(t *testing.T) {
	const tok = "tok-MEDIUM2-secret-31"
	opts := map[string]Option{
		"WithAuthorization": WithAuthorization("Bearer " + tok),
		"WithBearerToken":   WithBearerToken(tok),
	}
	for name, opt := range opts {
		for _, ok := range []string{
			"https://ledger.example.invalid:7575",
			"https://10.0.0.5",
			"http://127.0.0.1:7575",
			"http://127.0.0.2",
			"http://127.255.255.254:1",
			"http://[::1]:7575",
		} {
			if c, err := New(ok, opt); err != nil || c == nil {
				t.Errorf("%s: New(%q) refused: %v", name, ok, err)
			}
		}
		for _, bad := range []string{
			"http://ledger.example.invalid:7575",
			"http://localhost:7575",
			"http://LOCALHOST",
			"http://10.0.0.5:7575",
			"http://192.168.1.10",
			"http://[2001:db8::1]:7575",
			"http://0.0.0.0:7575",
			"http://127.0.0.1.example.invalid",
		} {
			c, err := New(bad, opt)
			if err == nil || c != nil {
				t.Errorf("%s: New(%q) with a credential was accepted", name, bad)
				continue
			}
			if err != errAuthNeedsTLS {
				t.Errorf("%s: New(%q): unexpected error %v", name, bad, err)
			}
			if strings.Contains(err.Error(), tok) || strings.Contains(err.Error(), "example.invalid") {
				t.Errorf("%s: error repeats the token or host: %v", name, err)
			}
		}
		// http remote with NO credential stays allowed.
		for _, plain := range []string{"http://ledger.example.invalid:7575", "http://localhost:7575"} {
			if c, err := New(plain); err != nil || c == nil {
				t.Errorf("New(%q) without auth refused: %v", plain, err)
			}
		}
		// An empty Authorization value is not a credential.
		if _, err := New("http://ledger.example.invalid", WithAuthorization("")); err != nil {
			t.Errorf("empty Authorization refused: %v", err)
		}
	}
}

// TestRedactedTimeoutIsNetError (LOW-1): on an authed client whose
// timeout fires, errors.As to net.Error matches again, and the value
// reports Timeout() true.
func TestRedactedTimeoutIsNetError(t *testing.T) {
	const tok = "tok-LOW1-secret-9"
	for name, opt := range map[string]Option{"auth": WithBearerToken(tok), "no auth": WithTimeout(80 * time.Millisecond)} {
		started := make(chan struct{})
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
		}, opt, WithTimeout(80*time.Millisecond))
		_, err := c.LedgerEnd(context.Background())
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Errorf("%s: errors.As(net.Error) failed or not a timeout: %v", name, err)
		}
		// Only the redacted level is ours: it reports Temporary() false.
		// Without auth the original error is returned unchanged.
		var tmp interface{ Temporary() bool }
		if name == "auth" && ne != nil && errors.As(err, &tmp) && tmp.Temporary() {
			t.Errorf("%s: Temporary() = true", name)
		}
		assertNoLeak(t, err, tok)
	}
	// A level that never had Timeout() must still not become a net.Error.
	err := redactChain("Bearer "+tok, fmt.Errorf("wrap: %w", &echoError{header: "Bearer " + tok}), 0)
	var ne net.Error
	if errors.As(err, &ne) {
		t.Errorf("a level without Timeout became a net.Error: %v", err)
	}
}

// TestTransportRefusesInteractiveExecuteRoutes (INFO-3): every route
// under interactive-submission other than prepare is refused before it
// is sent, for any method, case and percent-encoding; prepare passes.
func TestTransportRefusesInteractiveExecuteRoutes(t *testing.T) {
	base := "/v2/interactive-" + "submission/"
	refused := []string{
		base + "execute",
		base + "executeAndWait",
		base + "executeAndWaitForTransaction",
		base + "EXECUTE",
		base + "execute/",
		base + "%65xecute",
		base + "prepare/../execute",
		base + "prepareX",
		base + "",
		base + "somethingNew",
		"/v2/x/" + base + "execute",
	}
	for _, p := range refused {
		for _, m := range []string{http.MethodPost, http.MethodGet} {
			if err := rejectLegacy(m, mustURL(t, "http://h"+p)); err == nil {
				t.Errorf("%s %s was not refused", m, p)
			}
		}
	}
	for _, p := range []string{base + "prepare", base + "prepare/"} {
		if err := rejectLegacy(http.MethodPost, mustURL(t, "http://h"+p)); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
	}
	// Through the client: nothing reaches the network.
	var sent atomic.Int32
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return nil, errors.New("must not be reached")
	})}
	c, err := New("http://127.0.0.1:1", WithHTTPClient(hc))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range refused[:3] {
		_, err := c.do(context.Background(), http.MethodPost, p, map[string]string{})
		if err == nil || !strings.Contains(err.Error(), "refused interactive-submission execute path") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if sent.Load() != 0 {
		t.Fatalf("%d requests were sent", sent.Load())
	}
	// The ban wrapper on custom transports refuses it too.
	if _, err := (banRT{base: hc.Transport}).RoundTrip(mustReq(t, base+"execute")); err == nil || sent.Load() != 0 {
		t.Errorf("banRT let the execute route through: %v", err)
	}
}

func mustReq(t *testing.T, path string) *http.Request {
	t.Helper()
	r, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:1"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
