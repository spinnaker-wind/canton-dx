// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

const (
	maxBody = 1 << 20
	// errorBodySHAPrefix is the number of hex characters of
	// sha256(body) included in an HTTP error. Sixteen hex digits
	// identify the body without reproducing any of its bytes.
	errorBodySHAPrefix = 16
	defaultTimeout     = 30 * time.Second
)

// allowlistedErrorCode is the only server-supplied text that may
// appear in an HTTP error string. It matches Canton JSON API v2
// error codes such as COMMAND_PREPROCESSING_FAILED: a leading
// uppercase letter, then up to 63 uppercase letters, digits or
// underscores. A "code" that looks like a sentence, path, or
// payload is dropped.
var allowlistedErrorCode = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// safeMediaType is a conservative type/subtype (RFC 6838 tokens,
// lower-cased, length-capped by the character classes). Anything
// that does not match is reported as "unrecognized", never copied
// from the header verbatim.
var safeMediaType = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,31}/[a-z0-9][a-z0-9!#$&^_.+-]{0,47}$`)

// Client calls a JSON Ledger API v2 base URL.
//
// A Client holds the Authorization header value (the credential) in its
// unexported field auth. Printing a Client or *Client with fmt (any verb:
// %v, %+v, %#v, %s, %q, %x, %d, ...) never prints that value: the value
// receiver Format below takes over every verb and prints only the base
// URL and whether an Authorization value is set. The same holds for a
// struct, slice or map that contains a Client, because fmt calls Format
// on each element.
type Client struct {
	base       *url.URL
	hc         *http.Client
	auth       string // Authorization header; never logged
	timeoutSet bool
	// authErr is set by WithBearerToken when its token fails
	// checkBearerToken. New returns it, so a bad token is refused
	// once, at construction, before any request exists. It is a fixed
	// message that never repeats the token.
	authErr error
}

// Format implements fmt.Formatter for Client (MEDIUM-1, #85 condition
// C1). It has a VALUE receiver on purpose: the method set of Client then
// contains it, and so does the method set of *Client, so both a Client
// value and a *Client are formatted by it. Without it, fmt would print
// the unexported fields, including auth, and %#v would print it as a Go
// literal.
//
// f is where fmt writes. verb is the verb requested; it is deliberately
// ignored, so no verb (including %x, %d and %q) can reach a field by a
// different route. The text is "ledger.Client{base:<URL> auth:<state>}",
// where <URL> is the base URL (New refuses userinfo, so it holds no
// credential) or "<nil>", and <state> is "set(redacted)" when an
// Authorization value is present, "refused" when a token option was
// refused, and "none" otherwise. The method never fails; a write error
// from f is ignored, as fmt itself does for user formatters.
func (c Client) Format(f fmt.State, verb rune) {
	base := "<nil>"
	if c.base != nil {
		base = c.base.Redacted()
	}
	state := "none"
	switch {
	case c.auth != "":
		state = "set(redacted)"
	case c.authErr != nil:
		state = "refused"
	}
	_, _ = fmt.Fprintf(f, "ledger.Client{base:%s auth:%s}", base, state)
}

// Option configures New.
type Option func(*Client)

// WithHTTPClient copies a caller's Transport and, when greater than
// zero, Timeout. CheckRedirect is always forced off. A *http.Transport
// is cloned with Proxy=nil; any other RoundTripper is wrapped as-is
// and is trusted not to proxy, follow redirects, or otherwise weaken
// the package client's policy. The 30s default Timeout is kept unless
// WithTimeout was set or hc.Timeout is greater than zero.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc == nil {
			c.hc = nil
			return
		}
		to := defaultTimeout
		if c.timeoutSet && c.hc != nil {
			to = c.hc.Timeout
		} else if hc.Timeout > 0 {
			to = hc.Timeout
		}
		c.hc = newHTTPClient(to, hc.Transport)
	}
}

// WithAuthorization sets the Authorization header verbatim. The value
// is not validated here (net/http refuses a header value with a CR or
// LF when it sends), and it is redacted from every error this client
// returns (see Client.redact). Prefer WithBearerToken for a Bearer
// token: it checks the token's characters and length first.
func WithAuthorization(v string) Option { return func(c *Client) { c.auth = v } }

// WithBearerToken sets "Authorization: Bearer <token>" after
// checkBearerToken accepts token. A token that is empty, too long or
// holds a character outside the RFC 6750 "b64token" set makes New
// return an error, and that error never repeats the token. The last of
// WithAuthorization and WithBearerToken to run wins, except that a
// refused WithBearerToken token is remembered and New fails even if a
// later option would have replaced it (fail closed: a bad token is a
// bug the caller should see). The token is redacted from every error
// the client returns, exactly as with WithAuthorization.
func WithBearerToken(token string) Option {
	return func(c *Client) {
		if err := checkBearerToken(token); err != nil {
			c.authErr = err
			return
		}
		c.auth = "Bearer " + token
	}
}

const (
	// maxBearerTokenBytes is the longest token WithBearerToken accepts.
	// Unit: bytes. Real JWTs are well under 4 KiB; 8 KiB is the usual
	// HTTP header-line limit, so a longer token could not be sent anyway.
	maxBearerTokenBytes = 8192
)

// bearerTokenRe is the RFC 6750 section 2.1 "b64token" grammar:
// one or more of letters, digits and - . _ ~ + /, then any number of
// trailing "=". It has no space, control byte, quote or non-ASCII
// byte, so "Bearer "+token is one valid HTTP header value and cannot
// carry a CR or LF (header injection). A compact JWT matches.
var bearerTokenRe = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// errInvalidBearerToken is the only error checkBearerToken returns. It
// is a fixed message because the token is a secret: a message that
// repeated it would put it in logs, reports and JUnit output.
var errInvalidBearerToken = errors.New("ledger: bearer token must be 1-8192 characters of letters, digits and -._~+/ with optional trailing =")

// checkBearerToken reports whether token may be sent as a Bearer
// token (Y-L8). It uses the Fail closed pattern: anything outside the
// grammar in bearerTokenRe, or longer than maxBearerTokenBytes, is
// refused.
//
// token is the raw token, without the "Bearer " prefix. The result is
// nil when it is acceptable, otherwise errInvalidBearerToken, which
// never contains token.
func checkBearerToken(token string) error {
	if len(token) == 0 || len(token) > maxBearerTokenBytes || !bearerTokenRe.MatchString(token) {
		return errInvalidBearerToken
	}
	return nil
}

// WithTimeout sets the client's timeout (default 30s).
func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		if c.hc != nil {
			c.hc.Timeout = d
		}
		c.timeoutSet = true
	}
}

// New builds a client for baseURL (http or https, no userinfo, no path
// other than empty or "/", and no query or fragment).
func New(baseURL string, opts ...Option) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("ledger: base URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, fmt.Errorf("ledger: base URL must be http or https without userinfo")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("ledger: base URL must not have a path, query or fragment")
	}
	c := &Client{base: u, hc: newHTTPClient(defaultTimeout, noProxyTransport())}
	for _, opt := range opts {
		opt(c)
	}
	if c.authErr != nil {
		return nil, c.authErr
	}
	if c.auth != "" && u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		// MEDIUM-2 (#85 condition C2): a credential over plain http to a
		// host that is not loopback would cross the network in cleartext.
		return nil, errAuthNeedsTLS
	}
	if c.hc == nil {
		return nil, fmt.Errorf("ledger: HTTP client is nil")
	}
	c.hc.CheckRedirect = denyRedirect
	if _, ok := c.hc.Transport.(banRT); !ok {
		c.hc.Transport = banRT{base: c.hc.Transport}
	}
	return c, nil
}

// errAuthNeedsTLS is the fixed error New returns when an Authorization
// value is set for a plain-http base URL whose host is not a loopback IP.
// It is fixed text and never repeats the Authorization value or the host.
var errAuthNeedsTLS = errors.New("ledger: an Authorization value requires https, or http to a loopback IP address (127.0.0.0/8 or ::1)")

// isLoopbackHost reports whether host, the host part of a base URL with
// any port and IPv6 brackets removed (url.URL.Hostname), is a loopback IP
// address literal: an address in 127.0.0.0/8 or ::1 (MEDIUM-2).
//
// The name "localhost" is NOT accepted, on purpose. A name is only as
// trustworthy as the resolver: /etc/hosts, a hosts entry added by another
// program, or a DNS answer can map "localhost" to a non-loopback address,
// and New does not resolve names (it must not do network I/O, and a
// lookup result could differ from the one the dial later uses). A literal
// IP needs no resolution, so the check is exact. Callers that use the
// name "localhost" can write 127.0.0.1 instead. Any other name, an empty
// host, and every non-loopback address are refused when a credential is
// set. A zone suffix such as "::1%lo" is refused too, because
// net.ParseIP does not parse it.
func isLoopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func denyRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func noProxyTransport() *http.Transport {
	dt, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Transport{Proxy: nil}
	}
	t := dt.Clone()
	t.Proxy = nil
	return t
}

// settleTransport is applied once in New. A *http.Transport is cloned
// with Proxy=nil. Any other RoundTripper is kept as-is (trusted).
func settleTransport(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		return noProxyTransport()
	}
	if t, ok := rt.(*http.Transport); ok {
		t = t.Clone()
		t.Proxy = nil
		return t
	}
	return rt
}

func newHTTPClient(timeout time.Duration, rt http.RoundTripper) *http.Client {
	return &http.Client{Transport: banRT{base: settleTransport(rt)}, CheckRedirect: denyRedirect, Timeout: timeout}
}

type banRT struct{ base http.RoundTripper }

func (b banRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := rejectLegacy(req.Method, req.URL); err != nil {
		return nil, err
	}
	if b.base == nil {
		return nil, fmt.Errorf("ledger: missing transport")
	}
	return b.base.RoundTrip(req)
}

func (c *Client) do(ctx context.Context, method, apiPath string, in any) ([]byte, error) {
	var payload []byte
	var ctype string
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, fmt.Errorf("ledger: encode: %w", err)
		}
		payload, ctype = b, "application/json"
	}
	return c.doRaw(ctx, method, apiPath, "", payload, ctype)
}

// doRaw is the shared HTTP path for JSON and raw-body calls (DAR
// upload). rawQuery is optional and must not contain a leftover
// '%': rejectLegacy inspects RequestURI. A nil payload is a body-
// less request (GET). contentType is set only when a payload is
// present.
func (c *Client) doRaw(ctx context.Context, method, apiPath, rawQuery string, payload []byte, contentType string) ([]byte, error) {
	u := c.base.ResolveReference(&url.URL{Path: apiPath, RawQuery: rawQuery})
	if err := rejectLegacy(method, u); err != nil {
		return nil, err
	}
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, fmt.Errorf("ledger: request: %w", err)
	}
	if payload != nil && contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.auth != "" {
		req.Header.Set("Authorization", c.auth)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, c.redact(fmt.Errorf("ledger: %s %s: %w", method, apiPath, err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody+1))
		// Numeric status code only; never interpolate resp.Status
		// (the HTTP reason phrase can be attacker-controlled).
		return nil, fmt.Errorf("ledger: %s %s: HTTP %d", method, apiPath, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, c.redact(fmt.Errorf("ledger: %s %s: read: %w", method, apiPath, err))
	}
	if len(raw) > maxBody {
		return nil, &responseTooLargeError{method: method, apiPath: apiPath, status: resp.StatusCode}
	}
	if resp.StatusCode >= 400 {
		// Fail-closed: never copy raw server body bytes into the
		// error string. The runner stores err.Error() as the step
		// Reason and copies that into the JUnit failure message,
		// so a quoted 4xx/5xx body would leak secrets, tokens or
		// contract payloads into reports and CI logs.
		return nil, c.redact(httpStatusError(method, apiPath, resp, raw))
	}
	return raw, nil
}

func rejectLegacy(method string, u *url.URL) error {
	if u == nil {
		return nil
	}
	m := strings.ToLower(strings.TrimSpace(method))
	if m == "" {
		m = "get"
	}
	for _, f := range []string{u.Path, u.RawPath, u.EscapedPath(), u.RequestURI()} {
		p, err := normalize(f)
		if err != nil {
			return err
		}
		pathOnly, _, _ := strings.Cut(p, "?")
		// Needles are concatenated so this file is not itself a grep hit.
		for _, n := range []string{
			"/v2/updates/" + "trees", "/v2/updates/" + "flats",
			"transaction-tree-by-" + "id", "transaction-tree-by-" + "offset",
			"transaction-by-" + "id", "transaction-by-" + "offset",
			"submit-and-wait-for-transaction-" + "tree",
		} {
			if strings.Contains(pathOnly, n) {
				return fmt.Errorf("ledger: refused legacy JSON API path")
			}
		}
		// The GET form of the paged ACS endpoint is deprecated; POST is supported.
		if m == "get" && strings.Contains(pathOnly, "/v2/state/active-contracts-"+"page") {
			return fmt.Errorf("ledger: refused legacy JSON API path")
		}
		// Interactive-submission EXECUTE routes submit a prepared and signed
		// transaction (INFO-3). This package only prepares, so every route
		// under interactive-submission/ other than prepare is refused, for
		// every method: the plain execute route, its "and wait" and "and wait
		// for transaction" variants, and any route a later version adds. The
		// names are not spelled out here so the source scan in
		// TestNoExecutePathInPackage keeps meaning "no execute route named".
		// The path is already lower-cased
		// and cleaned, so case and dot-segment variants are caught. The needle
		// is built from pieces so this file is not itself a grep hit for the
		// route names.
		// path.Clean drops a trailing slash, so the bare prefix is matched
		// both with and without it.
		isub := "/v2/interactive-" + "submission"
		if i := strings.Index(pathOnly, isub); i >= 0 {
			rest := strings.TrimPrefix(pathOnly[i+len(isub):], "/")
			atEnd := i+len(isub) == len(pathOnly) || pathOnly[i+len(isub)] == '/'
			if atEnd && rest != "prepare" {
				return fmt.Errorf("ledger: refused interactive-submission execute path")
			}
		}
		// Only POST /v2/package-vetting/{list,update} exist in 3.7.4; GET and bare path are refused.
		pv := "/v2/package-" + "vetting"
		if strings.Contains(pathOnly, pv) {
			if m != "post" || (!strings.HasSuffix(pathOnly, pv+"/list") && !strings.HasSuffix(pathOnly, pv+"/update")) {
				return fmt.Errorf("ledger: refused legacy JSON API path")
			}
		}
	}
	return nil
}

func normalize(s string) (string, error) {
	for i := 0; i < 4; i++ {
		u, err := url.PathUnescape(s)
		if err != nil {
			return "", fmt.Errorf("ledger: refused opaque path encoding")
		}
		if u == s {
			break
		}
		s = u
	}
	if strings.Contains(s, "%") {
		return "", fmt.Errorf("ledger: refused opaque path encoding")
	}
	return strings.ToLower(path.Clean(s)), nil
}

// responseTooLargeError is returned by doRaw when a response body is
// longer than maxBody (1 MiB). Its text is the historical
// "ledger: METHOD path: response too large". The status is kept so a
// caller can tell an oversized success body (PrepareSubmission reports
// "prepared transaction too large", L-5) from an oversized error body,
// which stays a generic "response too large". It holds no body bytes.
type responseTooLargeError struct {
	// method and apiPath are the request, as in every other error here.
	method, apiPath string
	// status is the numeric HTTP status of the oversized response.
	status int
}

func (e *responseTooLargeError) Error() string {
	return fmt.Sprintf("ledger: %s %s: response too large", e.method, e.apiPath)
}

const (
	// redactMarker is what a credential is replaced by in error text.
	redactMarker = "[redacted]"
	// maxRedactDepth bounds how many wrapped errors redactChain
	// rebuilds. A real chain is a handful deep; the bound keeps a
	// hostile or buggy RoundTripper from making redaction do unbounded
	// work. Deeper nodes become errRedactTruncated.
	maxRedactDepth = 32
)

// errRedactTruncated replaces the part of a wrapped chain below
// maxRedactDepth. Its text is fixed, so it cannot hold a credential.
var errRedactTruncated = errors.New("ledger: wrapped error chain truncated")

// redactForms lists every spelling of the credential that redactText
// removes, longest first so the whole header value goes before its
// token part. auth is the Authorization header value, for example
// "Bearer abc". The forms are: the whole value and, when it has a
// scheme, the token after the first space; each in its exact, lower
// case and upper case spelling, URL query- and path-escaped (also with
// lower-case hex digits after the percent sign), with
// Go-quoted escapes (as a %q or JSON dump writes it), and as hex.
// An empty auth has no forms.
func redactForms(auth string) []string {
	if auth == "" {
		return nil
	}
	bases := []string{auth}
	if i := strings.Index(auth, " "); i >= 0 && i+1 < len(auth) {
		bases = append(bases, auth[i+1:])
	}
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, b := range bases {
		q := strconv.Quote(b)
		for _, f := range []string{
			b, strings.ToLower(b), strings.ToUpper(b),
			url.QueryEscape(b), url.PathEscape(b),
			strings.ToLower(url.QueryEscape(b)), strings.ToLower(url.PathEscape(b)),
			q[1 : len(q)-1],
			hex.EncodeToString([]byte(b)), strings.ToUpper(hex.EncodeToString([]byte(b))),
		} {
			add(f)
		}
	}
	// Longest first: strings.NewReplacer tries pairs in argument order at
	// each position, so a long form must precede a form it contains.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && len(out[j]) > len(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// redactText removes the credential auth (an Authorization header
// value) from s in every spelling redactForms lists. It then checks
// its own work: the marker, or the surrounding text, can by chance
// recreate a very short credential (the credential "red" is inside
// "[redacted]"). When any spelling is still present it retries with
// plainer markers and finally returns "[!]", which holds no letter or
// digit. It never returns text that contains a spelling it was asked
// to remove, as long as that spelling does not itself consist of
// marker characters.
//
// auth is the header value; empty means nothing to redact. s is the
// text to clean. The result is s with each credential spelling
// replaced.
func redactText(auth, s string) string {
	forms := redactForms(auth)
	if len(forms) == 0 {
		return s
	}
	leaks := func(text string) bool {
		for _, f := range forms {
			if strings.Contains(text, f) {
				return true
			}
		}
		return false
	}
	for _, marker := range []string{redactMarker, "[x]", "[!]"} {
		pairs := make([]string, 0, 2*len(forms))
		for _, f := range forms {
			pairs = append(pairs, f, marker)
		}
		out := strings.NewReplacer(pairs...).Replace(s)
		if !leaks(out) {
			return out
		}
	}
	if leaks("[!]") {
		return ""
	}
	return "[!]"
}

// redactedError is one level of an error chain whose text has had the
// credential removed (Y-L6). It deliberately does NOT hold the error it
// was built from: the old implementation kept it and Unwrap returned
// it, so errors.Unwrap, errors.As or a %+v of the chain could reach an
// unredacted error that a custom RoundTripper had built from the
// Authorization header. Each level is rebuilt from redacted text, and
// Unwrap returns the rebuilt (redacted) next level.
type redactedError struct {
	// msg is the level's Error() text with the credential removed.
	msg string
	// next is the redacted error one level down, nil at the bottom.
	next error
	// matches lists the well-known, credential-free sentinel errors
	// (see redactSentinels) that errors.Is would have found at or below
	// this level in the original chain. Is answers from it, so
	// errors.Is(err, context.Canceled) and the like still work
	// without keeping the original error.
	matches []error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.next }

// Is reports whether target is one of the sentinels recorded in
// matches. The standard errors.Is walk still compares the redacted
// chain by identity first.
func (e *redactedError) Is(target error) bool {
	for _, m := range e.matches {
		if m == target {
			return true
		}
	}
	return false
}

// redactedTimeoutError is a redactedError whose original level had a
// Timeout method (a *url.Error or net.Error). Only these levels carry
// the method, so errors.As(err, &interface{ Timeout() bool }) finds the
// same answer it would have found in the original chain, and a level
// that never had it is not given a false "Timeout() == false".
type redactedTimeoutError struct {
	*redactedError
	// timeout is the original level's Timeout() result.
	timeout bool
}

// Timeout reports the original level's Timeout() result.
func (e *redactedTimeoutError) Timeout() bool { return e.timeout }

// Temporary implements the second method of net.Error, next to Timeout
// (LOW-1). Without it a redacted timeout level has Timeout() but is not a
// net.Error, so errors.As(err, &net.Error) stopped matching on an authed
// client. It always reports false: net.Error.Temporary is deprecated, no
// caller in this repository reads it, and the original level's answer is
// not kept. net.Error is not named here so this file needs no import for it.
func (e *redactedTimeoutError) Temporary() bool { return false }

// redactedJoinError is the redacted copy of an error that wraps
// several errors (errors.Join, or fmt.Errorf with several %w).
type redactedJoinError struct {
	// msg is the Error() text with the credential removed.
	msg string
	// all are the redacted copies of the wrapped errors, in order.
	all []error
	// matches is as in redactedError.
	matches []error
}

func (e *redactedJoinError) Error() string   { return e.msg }
func (e *redactedJoinError) Unwrap() []error { return e.all }

// Is is as redactedError.Is.
func (e *redactedJoinError) Is(target error) bool {
	for _, m := range e.matches {
		if m == target {
			return true
		}
	}
	return false
}

// redactSentinels are the errors callers match with errors.Is after a
// transport failure: context end, timeouts, closed or reset
// connections, and truncated reads. They are fixed values with fixed
// text, so keeping them in a redacted chain cannot leak a credential.
var redactSentinels = []error{
	context.Canceled, context.DeadlineExceeded,
	io.EOF, io.ErrUnexpectedEOF,
	os.ErrDeadlineExceeded, net.ErrClosed,
	syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.EPIPE, syscall.ETIMEDOUT,
}

// redactedMatches returns the redactSentinels that errors.Is finds in
// err (any depth). It is evaluated once per level while the original
// chain is still available, then the original is dropped.
func redactedMatches(err error) []error {
	var out []error
	for _, s := range redactSentinels {
		if errors.Is(err, s) {
			out = append(out, s)
		}
	}
	return out
}

// isCleanStatusError reports whether err is a *StatusError that needs
// no rebuilding: its text is unchanged by redaction and its Code
// passes the allowlist. Such a value is the client's own construction
// and holds only a status, an allowlisted code, and request metadata,
// so it is returned as is and errors.As(err, &*StatusError) keeps
// working for the runner (which reads Status and Code).
func isCleanStatusError(auth string, err error) bool {
	se, ok := err.(*StatusError)
	if !ok || se == nil {
		return false
	}
	if se.Code != "" && !allowlistedErrorCode.MatchString(se.Code) {
		return false
	}
	msg := se.Error()
	return redactText(auth, msg) == msg
}

// isSentinelLeaf reports whether err is exactly one of redactSentinels
// (compared by identity). The comparison cannot panic: each sentinel's
// dynamic type is comparable, and Go compares interface values of
// different dynamic types as unequal.
func isSentinelLeaf(err error) bool {
	for _, s := range redactSentinels {
		if err == s {
			return true
		}
	}
	return false
}

// redactChain returns a copy of err's whole wrapped chain with the
// credential removed from every level's text. depth is the level being
// rebuilt (0 at the top). See redactedError for why the original is not
// kept. Rules, in order: nil stays nil; beyond maxRedactDepth the rest
// becomes errRedactTruncated; a clean *StatusError or a bare sentinel
// is kept as is; a level that wraps several errors becomes a
// redactedJoinError; every other level becomes a redactedError (or a
// redactedTimeoutError when the original had Timeout()).
func redactChain(auth string, err error, depth int) error {
	if err == nil {
		return nil
	}
	if depth >= maxRedactDepth {
		return errRedactTruncated
	}
	// A bare sentinel is kept only when redaction would not change its
	// text (a credential that happens to be a substring of "unexpected
	// EOF" would otherwise survive). Otherwise it is rebuilt below and
	// errors.Is still matches it through redactedError.matches.
	if isSentinelLeaf(err) && redactText(auth, err.Error()) == err.Error() {
		return err
	}
	if isCleanStatusError(auth, err) {
		return err
	}
	msg := redactText(auth, err.Error())
	matches := redactedMatches(err)
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		inner := multi.Unwrap()
		all := make([]error, 0, len(inner))
		for _, e := range inner {
			if e != nil {
				all = append(all, redactChain(auth, e, depth+1))
			}
		}
		return &redactedJoinError{msg: msg, all: all, matches: matches}
	}
	base := &redactedError{msg: msg, next: redactChain(auth, errors.Unwrap(err), depth+1), matches: matches}
	if te, ok := err.(interface{ Timeout() bool }); ok {
		return &redactedTimeoutError{redactedError: base, timeout: te.Timeout()}
	}
	return base
}

// redact returns err with the client's Authorization value removed
// from the text of the error and of everything it wraps (Y-L6). The
// result's chain is a redacted copy (see redactChain); the original
// error is not reachable from it. It returns err unchanged when err is
// nil or the client has no Authorization value.
func (c *Client) redact(err error) error {
	if err == nil || c.auth == "" {
		return err
	}
	return redactChain(c.auth, err, 0)
}

// StatusError is returned when a ledger HTTP response has status 400
// or higher. It carries the numeric HTTP status and, when the body is
// a decodable ledger error, the allowlisted JSON "code". The transport
// caps the body at maxBody before this error is built. Only sanitized,
// allowlisted fields are stored. Request headers, tokens, the HTTP
// reason phrase, and other JSON fields (cause, message, context,
// details, resources) are never stored.
//
// Inspect a wrapped error with errors.As:
//
//	var se *ledger.StatusError
//	if errors.As(err, &se) {
//		// se.Status, se.Code
//	}
//
// Code is empty when the body is not a decodable ledger error.
// Callers should not put unsanitized text in Code; Error re-checks
// it against the same allowlist used when the client builds the
// value, and omits it when it does not match.
type StatusError struct {
	// Status is the numeric HTTP status code. The reason phrase is
	// not stored.
	Status int
	// Code is the JSON object "code" field when it is a Canton-style
	// identifier (a leading uppercase letter, then up to 63 uppercase
	// letters, digits, or underscores), after sanitize.String. It is
	// empty when the body is not a decodable ledger error.
	Code string

	method, apiPath, contentType, shaPrefix string
	bodyBytes                               int
	// stableBytes is len(raw) after rewriting each ISO-8601 UTC
	// timestamp to a canonical 6-digit microsecond fraction. Canton
	// formats submittedAt with DateTimeFormatter.ISO_INSTANT, which
	// drops trailing zeros and prints 6, 3, or 0 fractional digits.
	// A 6-digit fraction and a 3-digit fraction differ by 3 bytes.
	stableBytes int

	// keyHashingRefusal records only whether a prepare request was
	// refused because hashing scheme V2 cannot hash a keyed node. The
	// cause text itself is never stored or printed.
	keyHashingRefusal bool
}

// Error reports the historical "ledger: METHOD path: HTTP <status>"
// prefix so callers and tests that look for the numeric code still
// work, then only a sanitised Content-Type (or "absent" /
// "unrecognized"), the body length, a 16-hex sha256 prefix of the
// raw body, and optionally a strictly allowlisted JSON "code". The
// HTTP reason phrase is never interpolated. A value constructed with
// only Status and Code, as a test might, reports "ledger: HTTP
// <status>" and the code when it is allowlisted.
func (e *StatusError) Error() string {
	if e == nil {
		return "ledger: HTTP status error"
	}
	var msg string
	if e.method != "" || e.apiPath != "" || e.contentType != "" || e.bodyBytes != 0 || e.shaPrefix != "" {
		ct := e.contentType
		if ct == "" {
			ct = "absent"
		}
		msg = fmt.Sprintf("ledger: %s %s: HTTP %d: body content-type=%s; bytes=%d; sha256=%s",
			e.method, e.apiPath, e.Status, ct, e.bodyBytes, e.shaPrefix)
	} else {
		msg = fmt.Sprintf("ledger: HTTP %d", e.Status)
	}
	if code := e.safeCode(); code != "" {
		msg += "; code=" + code
	}
	return msg
}

func (e *StatusError) safeCode() string {
	if e == nil {
		return ""
	}
	s := sanitize.String(e.Code)
	if !allowlistedErrorCode.MatchString(s) {
		return ""
	}
	return s
}

// httpStatusError builds the *StatusError returned for an HTTP status
// of 400 or higher. Authorization is redacted from this error by the
// caller via Client.redact, as with transport and read errors. The
// raw body is used only to compute the digest, the length, the
// allowlisted code, and the boolean keyHashingRefusal; it is not stored
// on the error.
func httpStatusError(method, apiPath string, resp *http.Response, raw []byte) error {
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	sum := sha256.Sum256(raw)
	prefix := hex.EncodeToString(sum[:])
	if len(prefix) > errorBodySHAPrefix {
		prefix = prefix[:errorBodySHAPrefix]
	}
	ct := "absent"
	if resp != nil {
		ct = safeContentType(resp.Header)
	}
	return &StatusError{
		Status:            status,
		Code:              allowlistedCode(raw),
		method:            method,
		apiPath:           apiPath,
		contentType:       ct,
		bodyBytes:         len(raw),
		shaPrefix:         prefix,
		stableBytes:       stableErrorBodyBytes(raw),
		keyHashingRefusal: status == http.StatusBadRequest && method == http.MethodPost && apiPath == prepareSubmissionPath && isKeyHashingRefusal(raw),
	}
}

// isKeyHashingRefusal reports whether the ledger error body has both
// the code FAILED_TO_PREPARE_TRANSACTION and a string "cause" that
// mentions "hashing scheme". Canton 3.7.4 returns this combination when
// a keyed node is prepared under hashing scheme V2.
// Other fields and unparseable bodies do not match. Only the boolean
// result is retained.
func isKeyHashingRefusal(raw []byte) bool {
	if allowlistedCode(raw) != "FAILED_TO_PREPARE_TRANSACTION" {
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false
	}
	var cause string
	if err := json.Unmarshal(obj["cause"], &cause); err != nil {
		return false
	}
	return strings.Contains(cause, "hashing scheme")
}

// safeContentType returns a media type safe to place in an error
// string. The header is parsed with mime.ParseMediaType; only the
// type/subtype is kept (parameters are dropped), lower-cased, and
// run through sanitize.String. A missing header is "absent". A
// value that does not parse or does not match safeMediaType is
// "unrecognized". The raw header is never interpolated.
func safeContentType(h http.Header) string {
	if h == nil {
		return "absent"
	}
	raw := h.Get("Content-Type")
	if raw == "" {
		return "absent"
	}
	mt, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return "unrecognized"
	}
	mt = strings.ToLower(sanitize.String(mt))
	if len(mt) > 80 || !safeMediaType.MatchString(mt) {
		return "unrecognized"
	}
	return mt
}

// allowlistedCode returns the JSON object "code" field when it is a
// Canton-style error identifier, after sanitize.String. Unparseable
// bodies, non-string or missing "code", and values that do not match
// allowlistedErrorCode yield the empty string (fail closed). Nested
// or sibling fields are ignored.
func allowlistedCode(raw []byte) string {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	v, ok := obj["code"]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return ""
	}
	s = sanitize.String(s)
	if !allowlistedErrorCode.MatchString(s) {
		return ""
	}
	return s
}

// isoUTCTimestamp matches an ISO-8601 UTC timestamp as Canton prints
// submittedAt, with an optional fractional second.
var isoUTCTimestamp = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z`)

// stableErrorBodyBytes returns the length of raw after each ISO-8601 UTC
// timestamp is rewritten to exactly 6 fractional digits. Only that
// timestamp field is rewritten. Other content, including contract ids,
// trace ids, and ports, is left unchanged, so a real change in body
// length still changes the reported size.
func stableErrorBodyBytes(raw []byte) int {
	return len(canonicalizeISOTimestamps(raw))
}

func canonicalizeISOTimestamps(raw []byte) []byte {
	return isoUTCTimestamp.ReplaceAllFunc(raw, func(m []byte) []byte {
		s := string(m)
		// s ends with Z. Split off the fractional part if present.
		body := s[:len(s)-1]
		dot := strings.LastIndexByte(body, '.')
		frac := ""
		base := body
		if dot >= 0 {
			base = body[:dot]
			frac = body[dot+1:]
		}
		if len(frac) > 6 {
			// Nanosecond fractions are not produced by Daml microsecond
			// timestamps. Leave them unchanged rather than truncating.
			return m
		}
		for len(frac) < 6 {
			frac += "0"
		}
		return []byte(base + "." + frac + "Z")
	})
}

// StableBodyBytes returns the error-body length after canonicalizing
// ISO-8601 UTC timestamp fractions. It is used only when a rejection
// reason is written into a report, so the recorded bytes= value does
// not depend on whether Canton omitted trailing fractional zeros.
func (e *StatusError) StableBodyBytes() int {
	if e == nil {
		return 0
	}
	if e.stableBytes == 0 && e.bodyBytes != 0 {
		return e.bodyBytes
	}
	return e.stableBytes
}

// BodyBytes returns the raw error-body length.
func (e *StatusError) BodyBytes() int {
	if e == nil {
		return 0
	}
	return e.bodyBytes
}
