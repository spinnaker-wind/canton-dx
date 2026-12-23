// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package observe_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"strconv"
	"strings"
	"testing"
	texttemplate "text/template"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/observe"
)

// fakeLedger is a Fake (test double): an in-memory participant that
// records user calls and serves scripted pages. One value plays every
// user, so a test sees all calls in one place. It is not safe for
// concurrent use; the code under test calls it from one goroutine.
type fakeLedger struct {
	// pages maps "party|pageToken" to the page served for that request,
	// for example "Alice|" for Alice's first page. A missing key is
	// answered with an error that repeats the last bearer token and
	// contains an ESC sequence, like a participant refusing a token
	// and echoing it. A nil map plays a participant that never ends a
	// read: every page is empty and points to a fresh token.
	pages map[string]*observe.UpdatesPage
	// calls logs "create <user> <party>" and "grant <user> [<parties>]"
	// entries in call order; tokens lists every bearer token passed to dial.
	calls, tokens []string
	// reqs lists every page request in call order.
	reqs []observe.UpdatesPageRequest
	// rightsOverride, when set, answers ListUserRights instead of the
	// grant log (the C-12 rights guard tests plant over-broad rights).
	rightsOverride func(userID string) []observe.Right
	// fail names the call that should fail: "dial" (the first dial, the
	// admin token in Provision), "redial" (any later dial, a reader
	// token in Observe), "create" or "grant". Empty means those calls
	// succeed.
	fail string
	// echo is the fmt verb the fake uses to repeat the bearer token in
	// its errors, for example "%x" for a participant that echoes a
	// request header as unbroken hex. Empty means "%s", the token as
	// sent.
	echo string
}

// errIf returns a dirty error when fail equals op: the message echoes
// the last dialed bearer token, printed with echo, and includes an ESC
// CSI sequence, the worst case for redaction and sanitization.
// Otherwise it returns nil.
//
// op is the hook name, one of "dial", "redial", "create" or "grant".
//
// The result is nil when this hook should succeed.
func (f *fakeLedger) errIf(op string) error {
	if f.fail != op {
		return nil
	}
	return fmt.Errorf("HTTP 401 \x1b[31m for Authorization: Bearer "+cmp.Or(f.echo, "%s"), f.tokens[len(f.tokens)-1])
}

// CreateUser logs the call, then fails if fail is "create".
//
// ctx is unused; the fake does no I/O.
//
// userID and primaryParty are logged as "create <userID> <primaryParty>".
//
// The error result is nil on success. On failure it holds the last
// dialed token and an ESC sequence.
func (f *fakeLedger) CreateUser(ctx context.Context, userID, primaryParty string) error {
	f.calls = append(f.calls, "create "+userID+" "+primaryParty)
	return f.errIf("create")
}

// GrantReadAs logs the call, then fails if fail is "grant".
//
// ctx is unused; the fake does no I/O.
//
// userID and parties are logged as "grant <userID> [<parties>]".
//
// The error result is nil on success. On failure it holds the last
// dialed token and an ESC sequence.
func (f *fakeLedger) GrantReadAs(ctx context.Context, userID string, parties []string) error {
	f.calls = append(f.calls, fmt.Sprint("grant ", userID, " ", parties))
	return f.errIf("grant")
}

// ListUserRights returns exactly the CanReadAs rights this fake granted
// to userID (from the "grant" log), or rightsOverride when it is set
// (C-12 guard tests). It fails when fail is "rights".
func (f *fakeLedger) ListUserRights(ctx context.Context, userID string) ([]observe.Right, error) {
	if err := f.errIf("rights"); err != nil {
		return nil, err
	}
	if f.rightsOverride != nil {
		return f.rightsOverride(userID), nil
	}
	out := []observe.Right{}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "grant "+userID+" [") {
			for _, p := range strings.Fields(strings.TrimSuffix(strings.TrimPrefix(c, "grant "+userID+" ["), "]")) {
				out = append(out, observe.Right{Kind: "CanReadAs", Party: p})
			}
		}
	}
	return out, nil
}

// GetUpdatesPage logs req and returns the scripted page for its first
// party and token.
//
// ctx is unused; the fake does no I/O.
//
// req is the page request; it is appended to reqs.
//
// The first result is the scripted page, nil on error. With a nil pages
// map it is an empty page over (4, 4] whose token "t<n>" counts the
// requests, so no token repeats.
//
// The error result is non-nil when the request is not for exactly one
// party over (4, 6] at observe.PageSize, the only window the tests
// read; this is how the tests check that every page of a read repeats
// the same bounds. It is also non-nil when no page is scripted for the
// request, standing in for an authorization failure. That error repeats
// the last bearer token, printed with echo, and includes an ESC sequence, so tests can
// check that neither reaches the Observer's error or its exported
// fields.
func (f *fakeLedger) GetUpdatesPage(ctx context.Context, req observe.UpdatesPageRequest) (*observe.UpdatesPage, error) {
	f.reqs = append(f.reqs, req)
	if req.BeginOffsetExclusive != 4 || *req.EndOffsetInclusive != 6 || req.MaxPageSize != observe.PageSize || len(req.Parties) != 1 {
		return nil, fmt.Errorf("request bounds are not (4, 6] for one party at the standard page size")
	} else if f.pages == nil {
		return pg(4, 4, fmt.Sprint("t", len(f.reqs))), nil
	} else if p := f.pages[req.Parties[0]+"|"+req.PageToken]; p != nil {
		return p, nil
	}
	return nil, fmt.Errorf("HTTP 401 \x1b[31m for Authorization: Bearer "+cmp.Or(f.echo, "%s"), f.tokens[len(f.tokens)-1])
}

// dial is an observe.Dialer that logs each token and hands back f,
// unless fail is "dial" and this is the first dial, or fail is "redial"
// and this is a later one.
//
// token is the bearer token the Observer minted for one connection.
//
// The first result is f, or nil when the call is scripted to fail.
//
// The error result is nil on success. On failure it holds token and an
// ESC sequence.
func (f *fakeLedger) dial(token string) (observe.Ledger, error) {
	f.tokens = append(f.tokens, token)
	// op names this dial for errIf: "dial" for the first, which carries
	// the admin token, and "redial" for any later one, a reader's token.
	op := "dial"
	if len(f.tokens) > 1 {
		op = "redial"
	}
	if err := f.errIf(op); err != nil {
		return nil, err
	}
	return f, nil
}

// tx builds one raw update: a transaction at offset holding one created
// event at the same offset, witnessed by witnesses. The shape matches
// the participant's JSON: an "update" wrapper whose single key names the
// variant, with the transaction under "value".
//
// offset is the ledger offset of the transaction and its event.
//
// witnesses are the event's witness party IDs, for example "Alice".
//
// The result is the raw JSON update.
func tx(offset int64, witnesses ...string) json.RawMessage {
	// w is witnesses as a JSON array; a []string always marshals.
	w, _ := json.Marshal(witnesses)
	return json.RawMessage(fmt.Sprintf(`{"update":{"Transaction":{"value":{"updateId":"u","offset":%d,"events":[{"CreatedEvent":{"offset":%d,"nodeId":0,"witnessParties":%s}}]}}}}`, offset, offset, w))
}

// pg builds a scripted page.
//
// low and high are the page's reported lower (exclusive) and upper
// (inclusive) offsets.
//
// next is the page's next-page token; empty marks the last page.
//
// updates are the page's raw updates, in offset order.
//
// The result is the page.
func pg(low, high int64, next string, updates ...json.RawMessage) *observe.UpdatesPage {
	return &observe.UpdatesPage{Updates: updates, LowestPageOffsetExclusive: low, HighestPageOffsetInclusive: high, NextPageToken: next}
}

// claimsOf checks that tok is a three-part JSON Web Token (JWT) with the
// fixed HS256 header and a signature that verifies under secret, and
// returns its decoded claims. Any problem fails the calling test at once.
//
// t is the running test; failures are reported on it.
//
// tok is the token text: three base64url parts without padding, joined
// by ".", for example "eyJ...header.eyJ...claims.signature".
//
// secret is the HMAC signing key the token must verify under; 43 ASCII
// bytes for tokens from a Minter.
//
// The result maps each claim name ("aud", "sub", "exp") to its decoded
// JSON value; "exp" decodes as a float64 count of seconds.
func claimsOf(t *testing.T, tok string, secret []byte) map[string]any {
	// parts holds the header, claims and signature segments in order.
	// The two extra dots keep indexing safe for a malformed token; the
	// dot count is checked below.
	parts := strings.Split(tok+"..", ".")
	// mac recomputes the HS256 signature over "header.claims", so the
	// test proves the token was signed with secret and nothing else.
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1]) // empty on decode failure, so Unmarshal fails
	// claims is the decoded payload returned to the caller.
	var claims map[string]any
	if strings.Count(tok, ".") != 2 || parts[0] != base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`)) || parts[2] != base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) || json.Unmarshal(payload, &claims) != nil {
		t.Fatalf("token is not an HS256 JWT signed with the minter secret")
	}
	return claims
}

// TestMinter checks token claims, refused inputs, a fresh secret and
// audience per suite, and that no fmt printing reveals the secret:
// fmt.Sprint, fmt.Sprintln (the Println path), and the verbs %v, %+v,
// %#v, %s, %q, %x, %X, %d, %c, %e, %f, %g, %t, %U, %O, %p, %w and %T on
// a Minter value or pointer, an exported value or pointer field, an
// embedded value, and an unexported value or pointer field (a holder
// struct, by value and by pointer). It also covers a Minter inside a
// slice, a map, or an interface value (the last two in an unexported
// field too). fmt never calls Format through an unexported field, so
// those holders print Minter's fields directly.
//
// Secret must return a fresh copy on every call: changing one copy must
// not change the key, the next copy, or the tokens Mint signs. This
// matters because Secret hands the key to callers, and a shared backing
// array would let any caller corrupt, or read a change made by, every
// other holder of the key.
//
// A token must carry exactly the run audience, the requested subject
// and an expiry 5 minutes after minting. An empty subject and lifetimes
// outside (0, 5 minutes] are refused. Each Minter has its own 43-byte
// base64url secret and audience. It matters because the participant refuses tokens
// with any other audience or a longer life, and a shared or leaked
// secret lets one run's tokens be forged or replayed.
func TestMinter(t *testing.T) {
	// a and b are two independent minters, as two suites would create.
	// errA and errB are their creation failures, nil when the system
	// random source worked.
	a, errA := observe.NewMinter()
	b, errB := observe.NewMinter()
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	// start is the Unix second just before minting, so the expiry must
	// fall between start and the time just after, plus 5 minutes.
	start := time.Now().Unix()
	// tok is a token for the maximum 5-minute lifetime; err is a refusal.
	tok, err := a.Mint("observer-alice", observe.MaxTokenLifetime)
	// c is tok's claims. "exp" decodes as float64 seconds; the type
	// assertion panics, failing the test, if the claim is missing.
	if c := claimsOf(t, tok, a.Secret()); err != nil || len(c) != 3 || c["aud"] != a.Audience() || c["sub"] != "observer-alice" || c["exp"].(float64) < float64(start+300) || c["exp"].(float64) > float64(time.Now().Unix()+300) {
		t.Errorf("claims = %v, err %v", c, err)
	}
	if tok, err := a.Mint("", time.Minute); err == nil || tok != "" {
		t.Errorf("Mint empty subject was accepted")
	}
	// ttl is one lifetime Mint must refuse: zero, negative, or over 5 minutes.
	for _, ttl := range []time.Duration{0, -time.Second, observe.MaxTokenLifetime + time.Second} {
		if tok, err := a.Mint("u", ttl); err == nil || tok != "" {
			t.Errorf("Mint(%v) was accepted", ttl)
		}
	}
	// sec is a's secret: 43 base64url bytes, the exact HMAC key.
	sec := a.Secret()
	if len(sec) != 43 || strings.Trim(string(sec), "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") != "" || string(sec) == string(b.Secret()) || !strings.HasPrefix(a.Audience(), "cdx-run-") || a.Audience() == b.Audience() {
		t.Errorf("each minter needs its own 43-byte base64url secret and cdx-run- audience")
	}
	// want is a's key as text, taken before the change below. A string
	// cannot be changed through a slice, so it is a safe reference even
	// if Secret wrongly returned the key's own backing array (in which
	// case sec would change too, which is why sec is not the reference).
	want := string(sec)
	// cp is one copy from Secret. Its first byte is changed on purpose;
	// a correct Secret leaves the key itself untouched.
	cp := a.Secret()
	cp[0]++
	// again is a second copy, taken after the change. It must equal the
	// original key and must not share cp's backing array.
	if again := a.Secret(); string(again) != want || &again[0] == &cp[0] {
		t.Errorf("Secret must return a fresh copy: changing one copy changed the key")
	}
	// afterTok is a token minted after the change. claimsOf fails the
	// test unless it verifies under the original key; its error is dropped
	// because the same arguments were accepted above.
	afterTok, _ := a.Mint("u", time.Minute)
	claimsOf(t, afterTok, []byte(want))
	// bad is "%w", kept in a variable so go vet's printf check allows it.
	bad := "%w"
	// i numbers the shape; the first five reach Format, so their usual
	// verbs must print "[redacted]". v is one shape carrying a: value,
	// pointer, exported value field, exported pointer field, embedded
	// value, then unexported value field, unexported pointer field, a
	// pointer to the unexported value holder, a slice and a map of
	// Minter values, an unexported interface field holding a Minter
	// and one holding a *Minter, and unexported slice and map fields.
	for i, v := range []any{*a, a, struct{ M observe.Minter }{*a}, struct{ P *observe.Minter }{a}, struct{ observe.Minter }{*a}, struct{ m observe.Minter }{*a}, struct{ m *observe.Minter }{a}, &struct{ m observe.Minter }{*a}, []observe.Minter{*a}, map[string]observe.Minter{"k": *a}, struct{ m any }{*a}, struct{ m any }{a}, struct{ m []observe.Minter }{[]observe.Minter{*a}}, struct{ m map[string]observe.Minter }{map[string]observe.Minter{"k": *a}}} {
		// r pairs one fmt call or verb with v printed that way.
		for _, r := range [][2]string{{"Sprint", fmt.Sprint(v)}, {"Sprintln", fmt.Sprintln(v)}, {"%v", fmt.Sprintf("%v", v)}, {"%+v", fmt.Sprintf("%+v", v)}, {"%#v", fmt.Sprintf("%#v", v)}, {"%s", fmt.Sprintf("%s", v)}, {"%q", fmt.Sprintf("%q", v)}, {"%x", fmt.Sprintf("%x", v)}, {"%X", fmt.Sprintf("%X", v)}, {"%d", fmt.Sprintf("%d", v)}, {"%c", fmt.Sprintf("%c", v)}, {"%e", fmt.Sprintf("%e", v)}, {"%f", fmt.Sprintf("%f", v)}, {"%g", fmt.Sprintf("%g", v)}, {"%t", fmt.Sprintf("%t", v)}, {"%U", fmt.Sprintf("%U", v)}, {"%O", fmt.Sprintf("%O", v)}, {"%p", fmt.Sprintf("%p", v)}, {"%w", fmt.Sprintf(bad, v)}, {"%T", fmt.Sprintf("%T", v)}} {
			// need is the key printed with this row's own verb, with the
			// outer brackets trimmed, for example "U+0033 U+004D" for %U.
			// Sprint, Sprintln, %w, %T and %p are not verbs that print the
			// bytes (Sprintf with them gives error text or a type name,
			// which is no key text), so those rows use the raw key.
			need := string(sec)
			if strings.HasPrefix(r[0], "%") && !strings.ContainsAny(r[0], "wTp") {
				need = strings.Trim(fmt.Sprintf(r[0], sec), "[]")
			}
			// The secret must not appear raw, in hex, in base64, as a
			// decimal byte list, or (for the verb rows) as that verb
			// applied to its bytes.
			if strings.Contains(r[1], string(sec)) || strings.Contains(r[1], fmt.Sprintf("%x", sec)) || strings.Contains(r[1], fmt.Sprintf("%X", sec)) || strings.Contains(r[1], base64.RawURLEncoding.EncodeToString(sec)) || strings.Contains(r[1], fmt.Sprintf("%d", sec)) || strings.Contains(r[1], need) || (i < 5 && r[0] != "%p" && r[0] != "%w" && r[0] != "%T" && !strings.Contains(r[1], "[redacted]")) {
				t.Errorf("leaked or missed redaction (shape %d %T, %s): %q", i, v, r[0], r[1])
			}
		}
	}
}

// TestTemplateSecretReach pins that text/template and html/template
// {{.Secret}} on a *Minter, text/template {{printf "%s" .Secret}} on a
// *Minter, and text/template {{.Minter.Secret}} on a *Observer call
// Secret, so a copy of the signing key appears in the output.
// {{.Secret}} writes a decimal byte list of the key; {{printf "%s"
// .Secret}} writes the key as ASCII.
// A Minter value passed directly as the template's data does not call
// Secret, and {{.Audience}} does not write the key. A Minter in an
// addressable slot — a field of a pointer-to-struct, or a slice
// element — does call Secret; this test does not pin those paths.
// It matters because fmt no longer prints the
// key, but any printer that calls methods by name still can, and callers
// must never pass these values to such a printer.
func TestTemplateSecretReach(t *testing.T) {
	// a is a fresh minter whose key the templates below must reach only
	// on the paths this test names.
	// errA is a creation failure, nil when the system random source worked.
	a, errA := observe.NewMinter()
	if errA != nil {
		t.Fatal(errA)
	}
	// sec is a's 43-byte ASCII signing key. dec is that key as a decimal
	// byte list, for example "[57 80 117 ...]", which is what a template
	// writes for {{.Secret}}.
	sec := a.Secret()
	dec := fmt.Sprintf("%d", sec)
	// out is the executed template text; execErr is a parse or execute
	// failure. They are reused for each case.
	out, execErr := execTemplate("text", "{{.Secret}}", a)
	if execErr != nil || !strings.Contains(out, dec) {
		t.Errorf("text {{.Secret}} on *Minter = %q, %v", out, execErr)
	}
	out, execErr = execTemplate("text", `{{printf "%s" .Secret}}`, a)
	if execErr != nil || !strings.Contains(out, string(sec)) {
		t.Errorf("text printf %%s on *Minter = %q, %v", out, execErr)
	}
	out, execErr = execTemplate("html", "{{.Secret}}", a)
	if execErr != nil || !strings.Contains(out, dec) {
		t.Errorf("html {{.Secret}} on *Minter = %q, %v", out, execErr)
	}
	out, execErr = execTemplate("text", "{{.Audience}}", a)
	if execErr != nil || strings.Contains(out, string(sec)) || strings.Contains(out, dec) || strings.Contains(out, fmt.Sprintf("%x", sec)) {
		t.Errorf("text {{.Audience}} leaked the key: %q, %v", out, execErr)
	}
	out, execErr = execTemplate("text", "{{.Secret}}", *a)
	if execErr == nil || out != "" || strings.Contains(out, string(sec)) || strings.Contains(out, dec) {
		t.Errorf("text {{.Secret}} on Minter value = %q, %v", out, execErr)
	}
	// o is a fresh Observer; New requires a Dialer even though this test
	// never dials. errO is a creation failure, nil on success.
	o, errO := observe.New(unusedDial)
	if errO != nil {
		t.Fatal(errO)
	}
	// oDec is o's signing key as a decimal byte list, the form
	// {{.Minter.Secret}} writes.
	oDec := fmt.Sprintf("%d", o.Minter().Secret())
	out, execErr = execTemplate("text", "{{.Minter.Secret}}", o)
	if execErr != nil || !strings.Contains(out, oDec) {
		t.Errorf("text {{.Minter.Secret}} on *Observer = %q, %v", out, execErr)
	}
}

// unusedDial is a Dialer that returns a nil Ledger and no error. It
// exists so tests that only need an Observer, and never Provision or
// Observe, can call New with a non-nil Dialer.
//
// token is the bearer the Observer would present. It is ignored
// because these tests never dial.
//
// The first result is always nil.
//
// The error result is always nil.
func unusedDial(token string) (observe.Ledger, error) { return nil, nil }

// execTemplate parses src and executes it with data, in the text or
// HTML template language named by kind. It exists so the reachability
// test can drive both standard-library template packages with one
// helper.
//
// kind is which package to use: "text" for text/template, or "html"
// for html/template. Valid values: those two words only.
//
// src is the template body, for example "{{.Secret}}" or
// "{{printf \"%s\" .Secret}}".
//
// data is the value the template reads, for example a *Minter or
// *Observer, or a Minter value when the test checks a pointer-receiver
// miss.
//
// The first result is the executed text. It is empty when execution
// fails before writing.
//
// The error result is a parse or execute failure, for example when
// data is a Minter value and src refers to Secret, a pointer-receiver
// method the template cannot call.
func execTemplate(kind, src string, data any) (string, error) {
	// buf collects the executed text.
	var buf bytes.Buffer
	if kind == "html" {
		// tmpl is the parsed HTML template; parseErr is a parse failure.
		tmpl, parseErr := htmltemplate.New("t").Parse(src)
		if parseErr != nil {
			return "", parseErr
		}
		// execErr is why execution failed, nil when the template wrote
		// to buf.
		execErr := tmpl.Execute(&buf, data)
		return buf.String(), execErr
	}
	// tmpl is the parsed text template; parseErr is a parse failure.
	tmpl, parseErr := texttemplate.New("t").Parse(src)
	if parseErr != nil {
		return "", parseErr
	}
	// execErr is why execution failed, nil when the template wrote to
	// buf.
	execErr := tmpl.Execute(&buf, data)
	return buf.String(), execErr
}

// check runs one Observe case: provision party, read (before, 6], and
// assert success with events or an inconclusive reason.
//
// name is the case label printed on failure.
//
// before is the exclusive start of the window. Unit: ledger offset.
//
// pages is the fake's script, keyed by party+"|"+page token.
//
// want is the expected inconclusive reason; empty means success.
//
// events is the number of events expected in the party's projection on
// success.
//
// party is the party to provision, for example "Alice".
func check(t *testing.T, name string, before int64, pages map[string]*observe.UpdatesPage, want observe.Reason, events int, party string) {
	// f is the fake serving this case's script.
	f := &fakeLedger{pages: pages}
	// o is a fresh Observer; err is the first failure, from setup or the read.
	o, err := observe.New(f.dial)
	if err == nil {
		err = o.Provision(context.Background(), "participant_admin", []string{party})
	}
	// views holds the party's projection when the read succeeds.
	var views []observe.Projection
	if err == nil {
		views, err = o.Observe(context.Background(), before, 6)
	}
	// ie is err as an InconclusiveError, nil if it is not one.
	var ie *observe.InconclusiveError
	if (want == "" && (err != nil || len(views[0].Events) != events)) || (want != "" && (!errors.As(err, &ie) || ie.Reason != want || ie.Party != "Alice" || strings.Contains(err.Error()+ie.Detail, "\x1b") || strings.Contains(err.Error()+ie.Detail, f.tokens[len(f.tokens)-1]))) || len(f.reqs) > observe.MaxPages {
		t.Errorf("%s: got %+v, err %v, %d requests", name, views, err, len(f.reqs))
	}
}

// TestObserveOutcomes checks every read outcome for one party, Alice,
// over the window ending at offset 6.
//
// Normal, multi-page and empty-view reads succeed with the right events
// (the fake refuses any request whose bounds are not exactly (4, 6]).
// An empty window, a wrong or extra witness, an event outside the
// window, pages that do not cover the window, a repeated or never-ending
// token, an unrequested update kind, and a request refused for
// authorization end inconclusive with the right reason and with no
// bearer token or ESC sequence in the error text or the exported
// fields. A party ID that contains ESC is stored sanitized. It matters
// because a projection built from a partial or mis-aimed read could pass
// a privacy check that should fail, and a leaked token is a usable
// credential.
func TestObserveOutcomes(t *testing.T) {
	check(t, "one page with one event is read", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 6, "", tx(5, "Alice"))}, "", 1, "Alice")
	check(t, "two pages are joined in order", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 5, "t", tx(5, "Alice")), "Alice|t": pg(5, 6, "", tx(6, "Alice"))}, "", 2, "Alice")
	check(t, "a party that saw nothing gets an empty complete view, checkpoints skipped", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 6, "", json.RawMessage(`{"update":{"OffsetCheckpoint":{"value":{"offset":6}}}}`))}, "", 0, "Alice")
	check(t, "an empty window is incomplete", 6, map[string]*observe.UpdatesPage{"Alice|": pg(6, 6, "")}, observe.IncompleteRead, 0, "Alice")
	check(t, "an event witnessed by another party is a wrong-party read", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 6, "", tx(5, "Bob"))}, observe.WrongPartyRead, 0, "Alice")
	check(t, "an event with an extra witness is a wrong-party read", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 6, "", tx(5, "Alice", "Bob"))}, observe.WrongPartyRead, 0, "Alice")
	check(t, "an event after the window is incomplete", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 7, "", tx(7, "Alice"))}, observe.IncompleteRead, 0, "Alice")
	check(t, "a first page that starts late is incomplete", 4, map[string]*observe.UpdatesPage{"Alice|": pg(5, 6, "")}, observe.IncompleteRead, 0, "Alice")
	check(t, "a gap between pages is incomplete", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 4, "t"), "Alice|t": pg(5, 6, "")}, observe.IncompleteRead, 0, "Alice")
	check(t, "a last page that stops short is incomplete", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 5, "")}, observe.IncompleteRead, 0, "Alice")
	check(t, "a repeated page token is incomplete", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 4, "t"), "Alice|t": pg(4, 4, "t")}, observe.IncompleteRead, 0, "Alice")
	check(t, "a read that never ends stops at the page cap", 4, nil, observe.IncompleteRead, 0, "Alice")
	check(t, "an unrequested update kind is incomplete", 4, map[string]*observe.UpdatesPage{"Alice|": pg(4, 6, "", json.RawMessage(`{"update":{"Reassignment":{"value":{}}}}`))}, observe.IncompleteRead, 0, "Alice")
	check(t, "a page request refused for authorization is incomplete, token and ESC removed", 4, map[string]*observe.UpdatesPage{}, observe.IncompleteRead, 0, "Alice")
	check(t, "party and detail drop ESC from the party id", 6, map[string]*observe.UpdatesPage{}, observe.IncompleteRead, 0, "Al\x1b[31mice")
}

// TestObserverUsers checks that each party gets its own read-only user
// and is read with that user's token.
//
// Provision signs in as the admin user and creates one new user per
// party holding CanReadAs for that party only. It refuses empty or
// repeated parties, and an empty admin user ID, before any call; the
// empty-admin case is an argument error, not ErrLedger, and must not
// insert "[redacted]" into the message. Observe then reads each party
// with a token for that party's own user. A Provision dial, CreateUser,
// or GrantReadAs failure, or an Observe reader-dial or refused page
// read, whose error echoes the token (as sent, quoted, or as unbroken
// %x or %X hex) and an ESC sequence comes back with neither the token
// as sent nor its %x or %X hex, and no ESC, including after the
// returned error is printed with %s, %q, %x or %X and decoded back.
// Provision failures are still classified as ErrLedger; the Observe
// failures must not be. It matters because a
// user that reads as two parties, or a read made with another party's
// user, would hide a wrong-party read, and a leaked token is a usable
// credential.
func TestObserverUsers(t *testing.T) {
	if _, err := observe.New(nil); err == nil {
		t.Errorf("New(nil) was accepted")
	}
	// f serves one event for each of Alice and Bob.
	f := &fakeLedger{pages: map[string]*observe.UpdatesPage{"Alice|": pg(4, 6, "", tx(5, "Alice")), "Bob|": pg(4, 6, "", tx(6, "Bob"))}}
	// o is the observer under test; err is any setup failure.
	o, err := observe.New(f.dial)
	if err != nil {
		t.Fatal(err)
	}
	// bad is a party list Provision must refuse without any call.
	for _, bad := range [][]string{nil, {"Alice", "Alice"}, {""}} {
		// err must be non-nil, with no dial made, for every bad list.
		if err := o.Provision(context.Background(), "participant_admin", bad); err == nil || len(f.tokens) != 0 {
			t.Errorf("Provision(%q) = %v after %d dials, want a refusal before any call", bad, err, len(f.tokens))
		}
	}
	// An empty admin user is a config error, not a ledger call, and must
	// not inflate the message with "[redacted]" between every rune.
	if err := o.Provision(context.Background(), "", []string{"Alice"}); err == nil || errors.Is(err, observe.ErrLedger) || strings.Contains(err.Error(), "[redacted]") || len(err.Error()) > 200 || len(f.tokens) != 0 {
		t.Errorf("Provision empty admin = %q after %d dials", err, len(f.tokens))
	}
	// err is the failure of the valid provisioning; it must be nil.
	if err := o.Provision(context.Background(), "participant_admin", []string{"Alice", "Bob"}); err != nil {
		t.Fatal(err)
	}
	// u0 and u1 are the user IDs Provision must have chosen for Alice
	// and Bob.
	u0, u1 := o.Minter().Audience()+"-reader-0", o.Minter().Audience()+"-reader-1"
	if fmt.Sprint(f.calls) != fmt.Sprintf("[create %s Alice grant %s [Alice] create %s Bob grant %s [Bob]]", u0, u0, u1, u1) || claimsOf(t, f.tokens[0], o.Minter().Secret())["sub"] != "participant_admin" {
		t.Fatalf("calls = %v", f.calls)
	}
	// views is one projection per party, in Provision order; err is an
	// inconclusive read, which must not happen here.
	views, err := o.Observe(context.Background(), 4, 6)
	if err != nil || len(views) != 2 || views[0].UserID != u0 || views[1].Party != "Bob" || len(views[1].Events) != 1 || claimsOf(t, f.tokens[1], o.Minter().Secret())["sub"] != u0 || claimsOf(t, f.tokens[2], o.Minter().Secret())["sub"] != u1 {
		t.Fatalf("Observe = %+v, %v", views, err)
	}
	// fail is the call that fails: a Provision hook ("dial", "create",
	// "grant"), or an Observe one ("redial" for the reader's dial,
	// "page" for a refused page read).
	for _, fail := range []string{"dial", "create", "grant", "redial", "page"} {
		// echo is how the participant repeats the token in its error:
		// as sent, quoted, or as lower- or upper-case hex.
		for _, echo := range []string{"%s", "%q", "%x", "%X"} {
			// f fails on the named call, or serves no page for "page", and
			// echoes the token with echo next to an ESC sequence.
			f := &fakeLedger{fail: fail, echo: echo, pages: map[string]*observe.UpdatesPage{}}
			// o is a fresh Observer over f; New cannot fail for a non-nil
			// Dialer, so its error is dropped.
			o, _ := observe.New(f.dial)
			// err is the Provision failure, or for an Observe call the
			// Observe failure after a successful Provision.
			err := o.Provision(context.Background(), "participant_admin", []string{"Alice"})
			// inObserve is true when fail is an Observe call, whose error
			// must not be ErrLedger.
			inObserve := fail == "redial" || fail == "page"
			if inObserve && err == nil {
				_, err = o.Observe(context.Background(), 4, 6)
			}
			// tok is the token the fake echoed, the last one dialed.
			tok := f.tokens[len(f.tokens)-1]
			if err == nil || errors.Is(err, observe.ErrLedger) == inObserve || strings.Contains(err.Error(), "\x1b") {
				t.Errorf("%s echoed with %s: err = %v", fail, echo, err)
				continue
			}
			// verb is how a caller might log the returned error.
			for _, verb := range []string{"%s", "%q", "%x", "%X"} {
				// out is err printed with verb, as a log line would hold it.
				out := fmt.Sprintf(verb, err)
				// text is out decoded back to the message a log reader
				// could recover from it; empty if out does not decode.
				text := unprint(verb, out)
				if text == "" || strings.Contains(text, tok) || strings.Contains(text, fmt.Sprintf("%x", tok)) || strings.Contains(text, fmt.Sprintf("%X", tok)) {
					t.Errorf("%s echoed with %s, logged with %s: %q", fail, echo, verb, out)
				}
			}
		}
	}
}

// unprint turns one fmt printing of an error back into the error's
// message, so a test checks what a log reader could recover rather
// than the printed bytes. Under %x the printed text is the hex of the
// message, so a hex token inside the message would show up only as hex
// of hex; decoding first makes the token and both of its hex forms
// visible to a plain substring check.
//
// verb is the verb that made out: "%s", "%q", "%x" or "%X".
//
// out is the printed text, for example a quoted message for "%q".
//
// The result is the recovered message: out itself for "%s", out
// unquoted for "%q", and out hex-decoded for "%x" and "%X". It is empty
// when out does not decode, which the caller treats as a failure.
func unprint(verb, out string) string {
	// b is out hex-decoded; nil when out is not valid hex.
	b, _ := hex.DecodeString(out)
	// q is out unquoted; empty when out is not a Go string literal.
	q, _ := strconv.Unquote(out)
	return map[string]string{"%s": out, "%q": q, "%x": string(b), "%X": string(b)}[verb]
}
