// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// alicePartyID is the party ID these tests read and act as. Format: a
// Canton party ID ("hint::fingerprint"); the fingerprint is a
// placeholder, matching testdata/allocate-party.json.
const alicePartyID = "Alice::fingerprint"

// fakeParticipant returns a Client whose fake participant checks each
// request with assertPost and then answers with status and body. It
// keeps each test below down to the request it expects and the reply
// it gets.
//
// t is the running test.
//
// path is the URL path every request must use, after percent-decoding,
// for example "/v2/users".
//
// want is the JSON body every request must carry. Empty skips the
// request check, for tests about replies only.
//
// status is the HTTP status of the reply, for example 200.
//
// body is the reply body, sent as-is.
//
// opts are extra Client options, for example WithTimeout.
//
// The result is the Client. Its test server is closed when the test
// ends.
func fakeParticipant(t *testing.T, path, want string, status int, body []byte, opts ...Option) *Client {
	t.Helper()
	// The handler's w is the response writer and r the request.
	return testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if want != "" {
			assertPost(t, r, path, want)
		}
		w.WriteHeader(status)
		// The write result is discarded; the client's handling of the
		// reply is what each test checks.
		_, _ = w.Write(body)
	}, opts...)
}

// assertPost checks that r is a POST to path whose JSON body equals
// want, ignoring key order and spacing. It reports with t.Errorf, not
// t.Fatal, because it runs on an httptest handler goroutine.
//
// t is the running test.
//
// r is the request the fake participant received.
//
// path is the expected URL path after percent-decoding.
//
// want is the expected body as JSON text. Decoded values are compared,
// not bytes, so the test is about the wire shape rather than how
// encoding/json orders map keys.
func assertPost(t *testing.T, r *http.Request, path, want string) {
	t.Helper()
	// raw is the request body as sent. A read error leaves it short,
	// which fails the comparison below, so the error is discarded.
	raw, _ := io.ReadAll(r.Body)
	// got is raw decoded into generic JSON values.
	// wantValue is want decoded the same way.
	var got, wantValue any
	if r.Method != http.MethodPost || r.URL.Path != path || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(want), &wantValue) != nil || !reflect.DeepEqual(got, wantValue) {
		t.Errorf("got %s %s %s, want POST %s %s", r.Method, r.URL.Path, raw, path, want)
	}
}

// TestCreateUser checks the create-user request (POST /v2/users with
// the user ID, the primary party only when given, and no rights)
// against the hand-written testdata/create-user.json reply. It matters
// because rights must come only from the separate read-only grant.
func TestCreateUser(t *testing.T) {
	// tc is one primary-party input and the expected JSON body.
	for _, tc := range []struct {
		// name describes the case as a sentence for test logs.
		name string
		// primary is the primary party ID passed to CreateUser.
		primary string
		// want is the exact JSON request body expected.
		want string
	}{
		{name: "Primary party is included when given.", primary: alicePartyID, want: `{"user":{"id":"observer-alice","primaryParty":"Alice::fingerprint"}}`},
		{name: "Primary party is omitted when empty.", primary: "", want: `{"user":{"id":"observer-alice"}}`},
	} {
		// sub is the subtest context for this case.
		t.Run(tc.name, func(sub *testing.T) {
			// err is CreateUser's failure, or nil on success.
			if err := fakeParticipant(sub, "/v2/users", tc.want, 200, fixture(sub, "create-user.json")).CreateUser(context.Background(), "observer-alice", tc.primary); err != nil {
				sub.Fatal(err)
			}
		})
	}
}

// TestGrantReadAs checks the grant request: POST
// /v2/users/{user-id}/rights, the user ID repeated in the body, and one
// CanReadAs right per party, in order, in the oneof JSON shape. The user
// ID holds "#" and parentheses, which must travel as one escaped path
// segment, since an unescaped "#" would cut the path at a URL fragment.
// The reply is testdata/grant-user-rights.json. It matters because a
// wrong right kind would let an observer user act, or read nothing.
func TestGrantReadAs(t *testing.T) {
	// err is the call's failure, or nil on success.
	err := fakeParticipant(t, "/v2/users/obs#1(alice)/rights", `{"userId":"obs#1(alice)","rights":[{"kind":{"CanReadAs":{"value":{"party":"Alice::fingerprint"}}}},{"kind":{"CanReadAs":{"value":{"party":"Bob::fingerprint"}}}}]}`, 200, fixture(t, "grant-user-rights.json")).GrantReadAs(context.Background(), "obs#1(alice)", []string{alicePartyID, "Bob::fingerprint"})
	if err != nil {
		t.Fatal(err)
	}
}

// TestUserCallsRefuseInvalidInputBeforeSending checks that CreateUser
// and GrantReadAs refuse an invalid user ID, and GrantReadAs refuses a
// missing or empty party, before any request is built. It matters
// because the user ID becomes a URL path segment, and a "/", ".." or
// percent escape in it would reach a different participant endpoint.
func TestUserCallsRefuseInvalidInputBeforeSending(t *testing.T) {
	// c is a Client whose participant fails the test on any request.
	// Its handler's w is unused and r is the unexpected request.
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	})
	// bg is the context for every call; it is never cancelled.
	bg := context.Background()
	// id is an invalid user ID: empty, a dot segment, a slash, a space,
	// a percent escape, or one character over the 128 limit.
	for _, id := range []string{"", ".", "..", "a/b", "a b", "a%2e", strings.Repeat("a", 129)} {
		if c.CreateUser(bg, id, "") == nil || c.GrantReadAs(bg, id, []string{alicePartyID}) == nil {
			t.Errorf("user id %q accepted", id)
		}
	}
	// parties is one invalid party list passed to GrantReadAs.
	for _, parties := range [][]string{nil, {""}, {alicePartyID, ""}} {
		if c.GrantReadAs(bg, "observer-alice", parties) == nil {
			t.Errorf("parties %q accepted", parties)
		}
	}
}

// TestUserCallsRejectBadResponses checks that CreateUser and
// GrantReadAs fail closed on bad replies without quoting the reply
// body. It matters because an untrusted reply must never look like
// success or leak participant data into errors.
func TestUserCallsRejectBadResponses(t *testing.T) {
	// bg is the context for every call; it is never cancelled.
	bg := context.Background()
	// calls maps a short name to one call with valid inputs that returns
	// only the call's error. Each function's parameter c is the Client
	// to call.
	calls := map[string]func(c *Client) error{
		"create": func(c *Client) error { return c.CreateUser(bg, "observer-alice", "") },
		"grant":  func(c *Client) error { return c.GrantReadAs(bg, "observer-alice", []string{alicePartyID}) },
	}
	// tc is one bad reply and the calls that must reject it.
	for _, tc := range []struct {
		// name describes the case as a sentence for test logs.
		name string
		// status is the HTTP status of the reply.
		status int
		// body is the reply body.
		body string
		// names lists the calls (keys of calls) to try.
		names []string
	}{
		{name: "Malformed JSON is rejected by both calls.", status: 200, body: `{"x":`, names: []string{"create", "grant"}},
		{name: "Non-2xx status is rejected without quoting the body.", status: 503, body: `{"code":"UNAVAILABLE","cause":"cdx-marker-0001"}`, names: []string{"create", "grant"}},
		{name: "CreateUser rejects a response with a different user ID.", status: 200, body: `{"user":{"id":"someone-else"}}`, names: []string{"create"}},
		{name: "CreateUser rejects a body whose user ID decodes but another field is malformed.", status: 200, body: `{"user":{"id":"observer-alice","primaryParty":5}}`, names: []string{"create"}},
		{name: "GrantReadAs rejects a non-object JSON array.", status: 200, body: `[]`, names: []string{"grant"}},
		{name: "GrantReadAs rejects a JSON null.", status: 200, body: `null`, names: []string{"grant"}},
	} {
		// sub is the subtest context for this case.
		t.Run(tc.name, func(sub *testing.T) {
			// name is the call to try against this reply.
			for _, name := range tc.names {
				// err is the call's error; it must exist and quote nothing.
				err := calls[name](fakeParticipant(sub, "", "", tc.status, []byte(tc.body)))
				if err == nil || strings.Contains(err.Error(), tc.body) || strings.Contains(err.Error(), "cdx-marker") {
					sub.Errorf("%s with reply %d %s: err = %v", name, tc.status, tc.body, err)
				}
			}
		})
	}
}

// TestUserIDLengthBoundaryAndSpecialChars checks that a 128-character
// user ID is accepted, a 129-character ID is refused before any
// request is sent, and user IDs that contain "~" or "$" are
// accepted. It matters because the Ledger API rule in userIDRe is 1
// to 128 characters of a fixed set that includes both "~" and "$",
// and earlier tests only refused 129 characters.
func TestUserIDLengthBoundaryAndSpecialChars(t *testing.T) {
	// bg is the context for every call; it is never cancelled.
	bg := context.Background()
	// tc is one user ID that CreateUser and GrantReadAs must accept.
	for _, tc := range []struct {
		// name describes the case as a sentence for test logs.
		name string
		// id is the user ID under test. Format and valid values: see
		// userIDRe. Examples: 128 letters "a", "user~1", "user$1".
		// Each value is also safe to paste into JSON text.
		id string
	}{
		{name: "A 128-character user ID is accepted.", id: strings.Repeat("a", 128)},
		{name: "A user ID that contains a tilde is accepted.", id: "user~1"},
		{name: "A user ID that contains a dollar sign is accepted.", id: "user$1"},
	} {
		// sub is the subtest context for this case.
		t.Run(tc.name, func(sub *testing.T) {
			// createBody is the CreateUser request JSON for this id,
			// with no primary party.
			createBody := `{"user":{"id":"` + tc.id + `"}}`
			// createReply is a 2xx JSON body whose user.id equals this
			// id, which is what CreateUser requires.
			createReply := []byte(`{"user":{"id":"` + tc.id + `"}}`)
			// err is CreateUser's failure, or nil on success.
			if err := fakeParticipant(sub, "/v2/users", createBody, 200, createReply).CreateUser(bg, tc.id, ""); err != nil {
				sub.Fatal(err)
			}
			// grantPath is the GrantReadAs URL path, with id as one
			// segment, for example "/v2/users/user~1/rights".
			grantPath := "/v2/users/" + tc.id + "/rights"
			// grantBody is the GrantReadAs request JSON: id repeated
			// as userId, and one CanReadAs right for alicePartyID.
			grantBody := `{"userId":"` + tc.id + `","rights":[{"kind":{"CanReadAs":{"value":{"party":"Alice::fingerprint"}}}}]}`
			// err is GrantReadAs's failure, or nil on success.
			if err := fakeParticipant(sub, grantPath, grantBody, 200, []byte(`{}`)).GrantReadAs(bg, tc.id, []string{alicePartyID}); err != nil {
				sub.Fatal(err)
			}
		})
	}

	// longID is one character over the 128 limit (129 letters "a"),
	// so both calls must refuse it and send no request.
	longID := strings.Repeat("a", 129)
	// c is a Client whose participant fails the test on any request.
	// Its handler's w is unused and r is the unexpected request.
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	})
	if c.CreateUser(bg, longID, "") == nil || c.GrantReadAs(bg, longID, []string{alicePartyID}) == nil {
		t.Errorf("129-character user id accepted")
	}
}

// TestUserCallErrorsDoNotEchoUserID checks that CreateUser and
// GrantReadAs error text never contains the user ID, both when the
// ID is refused locally and when a later reply is rejected. It
// matters because the ID is supplied by the caller and could hold
// anything, and checkUserID's contract is a fixed message that does
// not repeat it.
func TestUserCallErrorsDoNotEchoUserID(t *testing.T) {
	// bg is the context for every call; it is never cancelled.
	bg := context.Background()
	// c is a Client whose participant fails the test on any request,
	// so a leaked ID cannot come from a server body. Its handler's w
	// is unused and r is the unexpected request.
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	})
	// id is an invalid user ID chosen so it cannot appear as a
	// substring of the fixed checkUserID message (that message
	// mentions "." and ".." and the allowed character set, so those
	// values are not used here).
	for _, id := range []string{"xyzzy-user/slash", "xyzzy-user space", "xyzzy%2e", strings.Repeat("z", 129)} {
		// errCreate is CreateUser's refusal of this invalid id.
		errCreate := c.CreateUser(bg, id, "")
		// errGrant is GrantReadAs's refusal of this invalid id.
		errGrant := c.GrantReadAs(bg, id, []string{alicePartyID})
		if errCreate == nil || strings.Contains(errCreate.Error(), id) {
			t.Errorf("CreateUser id %q: err = %v", id, errCreate)
		}
		if errGrant == nil || strings.Contains(errGrant.Error(), id) {
			t.Errorf("GrantReadAs id %q: err = %v", id, errGrant)
		}
	}

	// validID is a legal user ID used only to provoke a later error.
	// It is not a substring of the "response is not valid JSON..."
	// message.
	validID := "xyzzy-observer"
	// err is CreateUser's rejection of a 2xx body whose user.id does
	// not match validID.
	err := fakeParticipant(t, "/v2/users", "", 200, []byte(`{"user":{"id":"someone-else"}}`)).CreateUser(bg, validID, "")
	if err == nil || strings.Contains(err.Error(), validID) {
		t.Errorf("CreateUser mismatched reply for %q: err = %v", validID, err)
	}
}
