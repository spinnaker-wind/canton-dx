// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// This file tests Y-L6 (token redaction through wrapped errors) and the
// bearer-token option. The tests here use only WithAuthorization or
// WithBearerToken and the public calls, so each one fails against the
// pre-S7 redact (whose Unwrap returned the raw error): see the S7 notes.

// echoError is what a custom transport or proxy might return: an error
// whose text AND field hold the Authorization header it was given, that
// wraps a cause, and that can claim to be a timeout.
type echoError struct {
	// header is the echoed Authorization header value (the secret).
	header string
	// cause is the wrapped error, may be nil.
	cause error
	// timeout is the value of Timeout().
	timeout bool
	// withTimeout adds the Timeout method (via echoTimeoutError).
}

func (e *echoError) Error() string { return "proxy rejected header " + e.header }
func (e *echoError) Unwrap() error { return e.cause }

// echoTimeoutError is echoError with a Timeout method.
type echoTimeoutError struct{ echoError }

func (e *echoTimeoutError) Timeout() bool { return e.timeout }

// walkErrors calls visit for err and every error reachable by Unwrap()
// error and Unwrap() []error, depth first, at most limit nodes.
func walkErrors(err error, limit int, visit func(error)) {
	count := 0
	var rec func(error)
	rec = func(e error) {
		if e == nil || count >= limit {
			return
		}
		count++
		visit(e)
		switch u := e.(type) {
		case interface{ Unwrap() []error }:
			for _, c := range u.Unwrap() {
				rec(c)
			}
		case interface{ Unwrap() error }:
			rec(u.Unwrap())
		}
	}
	rec(err)
}

// assertNoLeak fails if any secret appears in the Error() text of err or
// of any level reachable with errors.Unwrap or Unwrap() []error, or in
// the %v, %+v, %s, %q or %#v rendering of any level. secrets are the
// exact strings that must not appear.
func assertNoLeak(t *testing.T, err error, secrets ...string) {
	t.Helper()
	assertNoLeakViews(t, err, true, secrets...)
}

// assertNoLeakViews is assertNoLeak with a switch for the %q and %#v
// views. %#v prints Go type and field names ("ledger.redactedError{msg:")
// and %q escapes control bytes as \x01, so a very short secret (a fuzzed
// token such as "msg" or "0") can appear there by coincidence; the fuzz
// targets turn both off and keep Error, %v, %+v and %s. The fixed-token
// tests keep every view.
func assertNoLeakViews(t *testing.T, err error, goSyntax bool, secrets ...string) {
	t.Helper()
	walkErrors(err, 200, func(e error) {
		views := []string{e.Error(), fmt.Sprintf("%v", e), fmt.Sprintf("%+v", e), fmt.Sprintf("%s", e)}
		if goSyntax {
			views = append(views, fmt.Sprintf("%q", e), fmt.Sprintf("%#v", e))
		}
		for _, view := range views {
			for _, s := range secrets {
				if strings.Contains(view, s) {
					t.Errorf("secret %q leaked at %T: %s", s, e, view)
				}
			}
		}
	})
}

// echoClient builds a client whose transport fails every request with
// the error make builds from the Authorization header it received.
func echoClient(t *testing.T, make func(hdr string) error, opt Option) *Client {
	t.Helper()
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, make(r.Header.Get("Authorization")) })
	c, err := New("http://127.0.0.1:1", WithHTTPClient(&http.Client{Transport: rt}), opt)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestRedactedChainLeaksNothing (Y-L6): the unredacted header is
// reachable by none of errors.Unwrap, errors.As or fmt, for several
// shapes of wrapped error, and for both token options.
func TestRedactedChainLeaksNothing(t *testing.T) {
	const tok = "tok-Y-L6-secret_Value.123"
	shapes := map[string]func(hdr string) error{
		"custom error with header in text and field": func(h string) error { return &echoError{header: h} },
		"wrapped twice": func(h string) error {
			return fmt.Errorf("outer %q: %w", h, fmt.Errorf("middle: %w", &echoError{header: h, cause: io.ErrUnexpectedEOF}))
		},
		"joined errors": func(h string) error {
			return errors.Join(&echoError{header: h}, fmt.Errorf("second %s", h), io.EOF)
		},
		"multi %w": func(h string) error { return fmt.Errorf("a %s: %w, %w", h, &echoError{header: h}, io.EOF) },
		"lower, upper and escaped spellings": func(h string) error {
			return fmt.Errorf("%s | %s | %q | %x", strings.ToLower(h), strings.ToUpper(h), h, h)
		},
	}
	for _, opt := range []struct {
		name string
		o    Option
		auth string
	}{{"WithAuthorization", WithAuthorization("Bearer " + tok), "Bearer " + tok}, {"WithBearerToken", WithBearerToken(tok), "Bearer " + tok}} {
		for name, mk := range shapes {
			c := echoClient(t, mk, opt.o)
			_, err := c.LedgerEnd(context.Background())
			if err == nil {
				t.Fatalf("%s/%s: want error", opt.name, name)
			}
			assertNoLeak(t, err, tok, opt.auth, strings.ToLower(tok), strings.ToUpper(tok))
			// The raw echoError must not be reachable with errors.As either.
			var raw *echoError
			if errors.As(err, &raw) {
				t.Errorf("%s/%s: errors.As reached the raw custom error holding %q", opt.name, name, raw.header)
			}
		}
	}
}

// TestRedactedChainKeepsMatching: redaction must not break the matching
// callers rely on: errors.Is for the common sentinels, a Timeout()
// method where the original had one (and none where it did not), and
// errors.As for *StatusError.
func TestRedactedChainKeepsMatching(t *testing.T) {
	const tok = "tok-keep-matching-5"
	opt := WithBearerToken(tok)
	t.Run("errors.Is sentinels through wraps", func(t *testing.T) {
		for _, s := range []error{context.Canceled, context.DeadlineExceeded, io.EOF, io.ErrUnexpectedEOF} {
			c := echoClient(t, func(h string) error { return fmt.Errorf("x %s: %w", h, &echoError{header: h, cause: s}) }, opt)
			_, err := c.LedgerEnd(context.Background())
			if !errors.Is(err, s) {
				t.Errorf("errors.Is(%v) lost: %v", s, err)
			}
			assertNoLeak(t, err, tok)
		}
	})
	t.Run("Timeout is kept where it existed", func(t *testing.T) {
		c := echoClient(t, func(h string) error { return &echoTimeoutError{echoError{header: h, timeout: true}} }, opt)
		_, err := c.LedgerEnd(context.Background())
		var te interface{ Timeout() bool }
		if !errors.As(err, &te) || !te.Timeout() {
			t.Fatalf("Timeout() lost: %v", err)
		}
		assertNoLeak(t, err, tok)
	})
	t.Run("a level without Timeout does not gain one", func(t *testing.T) {
		err := redactChain("Bearer "+tok, fmt.Errorf("wrap: %w", &echoError{header: "Bearer " + tok}), 0)
		var te interface{ Timeout() bool }
		if errors.As(err, &te) {
			t.Fatalf("a Timeout method appeared: %v", err)
		}
		assertNoLeak(t, err, tok)
	})
	t.Run("client timeout is still a timeout", func(t *testing.T) {
		started := make(chan struct{})
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
		}, opt, WithTimeout(80*time.Millisecond))
		_, err := c.LedgerEnd(context.Background())
		var te interface{ Timeout() bool }
		if !errors.As(err, &te) || !te.Timeout() || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout identity lost: %v", err)
		}
		assertNoLeak(t, err, tok)
	})
	t.Run("StatusError is still found", func(t *testing.T) {
		c := testClient(t, (&captureServer{}).handler(400, []byte(`{"code":"INVALID_ARGUMENT"}`)), opt)
		_, err := c.LedgerEnd(context.Background())
		var se *StatusError
		if !errors.As(err, &se) || se.Status != 400 || se.Code != "INVALID_ARGUMENT" {
			t.Fatalf("StatusError lost: %v", err)
		}
	})
}

// TestRedactedChainDepthBound: a very deep chain is cut at
// maxRedactDepth; the cut is a fixed message and no secret survives.
func TestRedactedChainDepthBound(t *testing.T) {
	const tok = "tok-deep-chain-9"
	c := echoClient(t, func(h string) error {
		var e error = &echoError{header: h}
		for i := 0; i < 3*maxRedactDepth; i++ {
			e = fmt.Errorf("level %d %s: %w", i, h, e)
		}
		return e
	}, WithBearerToken(tok))
	_, err := c.LedgerEnd(context.Background())
	depth := 0
	walkErrors(err, 1000, func(error) { depth++ })
	if depth > maxRedactDepth+2 {
		t.Fatalf("chain not bounded: %d levels", depth)
	}
	if !errors.Is(err, errRedactTruncated) {
		t.Errorf("truncation marker missing")
	}
	assertNoLeak(t, err, tok)
}

// TestRedactTextShortTokens: a token that is a substring of the marker
// or of ordinary error text must still be removed. The text may become
// ugly; it must not contain the token.
func TestRedactTextShortTokens(t *testing.T) {
	for _, tok := range []string{"red", "e", "d", "redacted", "ledger", "1", "x"} {
		out := redactText("Bearer "+tok, "ledger: GET /v2/x: Bearer "+tok+" rejected 127.0.0.1 [redacted] "+tok)
		if strings.Contains(out, tok) {
			t.Errorf("token %q survives: %q", tok, out)
		}
	}
	if got := redactText("", "keep me"); got != "keep me" {
		t.Errorf("empty auth changed text: %q", got)
	}
	if got := redactText("Bearer abcdef", "plain text"); got != "plain text" {
		t.Errorf("clean text changed: %q", got)
	}
}

// TestRedactSpellings: the escaped spellings are removed too.
func TestRedactSpellings(t *testing.T) {
	const tok = "abc+/def=="
	for _, s := range []string{tok, strings.ToUpper(tok), "abc%2B%2Fdef%3D%3D", "abc%2b%2fdef%3d%3d", `abc+/def==`} {
		if out := redactText("Bearer "+tok, "x "+s+" y"); strings.Contains(strings.ToLower(out), "abc") && strings.Contains(strings.ToLower(out), "def") {
			t.Errorf("spelling %q survives: %q", s, out)
		}
	}
}

// TestBearerTokenOption covers WithBearerToken: what it sends, what it
// refuses, and that a refusal never repeats the token.
func TestBearerTokenOption(t *testing.T) {
	good := []string{"a", "abc.DEF-123_~+/xyz", "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ4In0.c2ln", "abc==", strings.Repeat("a", maxBearerTokenBytes)}
	for _, tok := range good {
		cs := &captureServer{}
		c := testClient(t, cs.handler(200, fixture(t, "ledger-end.json")), WithBearerToken(tok))
		if _, err := c.LedgerEnd(context.Background()); err != nil {
			t.Fatalf("token %.20q: %v", tok, err)
		}
		if cs.auth != "Bearer "+tok {
			t.Errorf("sent %.30q", cs.auth)
		}
	}
	bad := []string{"", "a b", "Bearer abc", "abc\r\nX-Evil: 1", "abc\n", "abc\x00", "a=b", "=", "tok\"en", "t\u00e9", strings.Repeat("a", maxBearerTokenBytes+1), "a\tb", "tok;x"}
	for _, tok := range bad {
		c, err := New("http://127.0.0.1:1", WithBearerToken(tok))
		if err == nil || c != nil {
			t.Errorf("token %.20q accepted", tok)
			continue
		}
		if err != errInvalidBearerToken {
			t.Errorf("unexpected error for %.20q: %v", tok, err)
		}
		if len(tok) >= 8 && len(tok) < 40 && strings.Contains(err.Error(), tok) {
			t.Errorf("error repeats the token %q", tok)
		}
	}
	// A refused token is remembered: a later option cannot hide it.
	if _, err := New("http://127.0.0.1:1", WithBearerToken("bad token"), WithBearerToken("good")); err == nil {
		t.Error("a later valid token hid an earlier refused one")
	}
	// The last valid option wins.
	cs := &captureServer{}
	c := testClient(t, cs.handler(200, fixture(t, "ledger-end.json")), WithBearerToken("first"), WithAuthorization("Basic second"))
	if _, err := c.LedgerEnd(context.Background()); err != nil || cs.auth != "Basic second" {
		t.Errorf("last option should win: %q %v", cs.auth, err)
	}
}
