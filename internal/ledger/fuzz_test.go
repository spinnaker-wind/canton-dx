// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Fuzz targets for the token and user-id checks (Y-L8, issue #61).
//
// Each target also runs as an ordinary test: "go test" replays the seeds
// added with f.Add and every file under testdata/fuzz/<Name>/ (the
// committed seed corpus), so a regression fails the go job without
// "-fuzz". To explore new inputs run, for example:
//
//	go test ./internal/ledger -run '^$' -fuzz '^FuzzCheckBearerToken$' -fuzztime 30s
//
// A new failing input is written to testdata/fuzz/<Name>/ by the tool;
// commit it as a regression seed after fixing the bug.

// oracleBearer is an independent, byte-loop statement of the bearer
// token rule (RFC 6750 b64token, 1 to maxBearerTokenBytes bytes). The
// fuzz target compares checkBearerToken with it, so the regular
// expression is not checked against itself.
func oracleBearer(tok string) bool {
	if len(tok) == 0 || len(tok) > maxBearerTokenBytes {
		return false
	}
	i := 0
	for ; i < len(tok); i++ {
		c := tok[i]
		isTokenChar := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~+/", c) >= 0
		if !isTokenChar {
			break
		}
	}
	if i == 0 {
		return false
	}
	for ; i < len(tok); i++ {
		if tok[i] != '=' {
			return false
		}
	}
	return true
}

// FuzzCheckBearerToken checks, for any string: checkBearerToken agrees
// with oracleBearer; an accepted token makes a header value that is one
// visible-ASCII line (no CR, LF, control or non-ASCII byte), which is
// why it cannot inject a header; New succeeds exactly when the token is
// accepted, and its failure is the fixed error; and the token never
// appears in any error from a request whose transport echoes the header
// (Error, %v, %+v and %s of every level, Y-L6).
func FuzzCheckBearerToken(f *testing.F) {
	for _, s := range []string{
		"", "a", "abc.DEF-123_~+/xyz", "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ4In0.c2ln", "abc==", "=", "a=b", "a b", "Bearer abc",
		"abc\r\nX-Evil: 1", "abc\x00", "t\u00e9", "red", "e", "unexpected", "EOF", "msg",
		strings.Repeat("a", maxBearerTokenBytes), strings.Repeat("a", maxBearerTokenBytes+1),
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, tok string) {
		err := checkBearerToken(tok)
		if (err == nil) != oracleBearer(tok) {
			t.Fatalf("checkBearerToken disagrees with the oracle for %q: %v", tok, err)
		}
		if err != nil && err != errInvalidBearerToken {
			t.Fatalf("unexpected error value: %v", err)
		}
		c, newErr := New("http://127.0.0.1:1", WithBearerToken(tok))
		if (newErr == nil) != (err == nil) || (newErr != nil && newErr != errInvalidBearerToken) {
			t.Fatalf("New disagrees with checkBearerToken: %v vs %v", newErr, err)
		}
		if err != nil {
			return
		}
		hdr := "Bearer " + tok
		for i := 0; i < len(hdr); i++ {
			b := hdr[i]
			if (b < 0x21 || b > 0x7e) && (b != ' ' || i != len("Bearer")) {
				t.Fatalf("header has byte %#x at %d", b, i)
			}
		}
		// Redaction: a transport that echoes the header and wraps an EOF.
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, &echoError{header: r.Header.Get("Authorization"), cause: io.ErrUnexpectedEOF}
		})
		c2, err := New("http://127.0.0.1:1", WithHTTPClient(&http.Client{Transport: rt}), WithBearerToken(tok))
		if err != nil || c == nil {
			t.Fatalf("New: %v", err)
		}
		_, reqErr := c2.LedgerEnd(context.Background())
		if reqErr == nil {
			t.Fatal("want an error from the echoing transport")
		}
		assertNoLeakViews(t, reqErr, false, tok, hdr)
	})
}

// oracleUserID is an independent statement of the user-id rule: 1 to
// 128 bytes, each a letter, digit or one of @ ^ $ . ! ` - # + ' ~ _ | : ( ),
// and not "." or "..".
func oracleUserID(id string) bool {
	if len(id) == 0 || len(id) > 128 || id == "." || id == ".." {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		allowed := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("@^$.!`-#+'~_|:()", c) >= 0
		if !allowed {
			return false
		}
	}
	return true
}

// FuzzCheckUserID checks, for any string: checkUserID agrees with
// oracleUserID, and an accepted id stays ONE path segment in the real
// request URL. For an accepted id ListUserRights must either send one
// GET whose decoded path is exactly "/v2/users/<id>/rights" with no
// query and no fragment, or be refused by the legacy-endpoint ban with
// nothing sent; a refused id must send nothing and return the one fixed
// message, which does not depend on the input.
func FuzzCheckUserID(f *testing.F) {
	for _, s := range []string{
		"", "cdx", "observer-alice", "a/b", "a?b", "a%2fb", "a b", ".", "..", "...", "a..b", "a#b", "a\x00b", "\u00e9",
		"user@example.com", "a:b|c(d)", "transaction-by-" + "id", strings.Repeat("u", 128), strings.Repeat("u", 129),
	} {
		f.Add(s)
	}
	var fixedMsg string
	f.Fuzz(func(t *testing.T, id string) {
		err := checkUserID(id)
		if (err == nil) != oracleUserID(id) {
			t.Fatalf("checkUserID disagrees with the oracle for %q: %v", id, err)
		}
		var sent []*http.Request
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			sent = append(sent, r)
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"rights":[]}`)), Request: r}, nil
		})
		c, newErr := New("http://127.0.0.1:1", WithHTTPClient(&http.Client{Transport: rt}))
		if newErr != nil {
			t.Fatal(newErr)
		}
		_, callErr := c.ListUserRights(context.Background(), id)
		if err != nil {
			if len(sent) != 0 || callErr == nil || callErr.Error() != err.Error() {
				t.Fatalf("refused id %q: sent=%d err=%v", id, len(sent), callErr)
			}
			if fixedMsg == "" {
				fixedMsg = err.Error()
			} else if err.Error() != fixedMsg {
				t.Fatalf("refusal message depends on the input: %q", err.Error())
			}
			return
		}
		if callErr != nil {
			// The only allowed failure for an accepted id: the legacy ban
			// (an id that spells a banned path word), and then nothing is sent.
			if callErr.Error() != "ledger: refused legacy JSON API path" || len(sent) != 0 {
				t.Fatalf("accepted id %q failed: sent=%d err=%v", id, len(sent), callErr)
			}
			return
		}
		if len(sent) != 1 {
			t.Fatalf("accepted id %q sent %d requests", id, len(sent))
		}
		u := sent[0].URL
		if sent[0].Method != http.MethodGet || u.Host != "127.0.0.1:1" || u.Path != "/v2/users/"+id+"/rights" || u.RawQuery != "" || u.Fragment != "" {
			t.Fatalf("accepted id %q built %s %s (path %q)", id, sent[0].Method, u.Redacted(), u.Path)
		}
		if strings.Count(u.EscapedPath(), "/") != 4 {
			t.Fatalf("accepted id %q is not one path segment: %s", id, u.EscapedPath())
		}
	})
}

// FuzzRedactErrorChain checks Y-L6 over arbitrary surrounding text: for
// any bearer token the client accepts and any noise string placed
// around it in an error, no level of the redacted chain shows the token
// or the whole header in its Error, %v, %+v or %s form.
func FuzzRedactErrorChain(f *testing.F) {
	f.Add("tok-fuzz-secret", "")
	f.Add("abc", "ab")
	f.Add("a", "a")
	f.Add("red", "[redacted]")
	f.Add("unexpected", "EOF")
	f.Add("e", "ledger: GET /v2/state/ledger-end")
	f.Add("x", "[x]")
	f.Fuzz(func(t *testing.T, tok, noise string) {
		if checkBearerToken(tok) != nil {
			return
		}
		hdr := "Bearer " + tok
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, &echoError{header: noise + r.Header.Get("Authorization") + noise, cause: io.ErrUnexpectedEOF}
		})
		c, err := New("http://127.0.0.1:1", WithHTTPClient(&http.Client{Transport: rt}), WithBearerToken(tok))
		if err != nil {
			t.Fatal(err)
		}
		_, reqErr := c.LedgerEnd(context.Background())
		if reqErr == nil {
			t.Fatal("want an error")
		}
		assertNoLeakViews(t, reqErr, false, tok, hdr)
	})
}
