// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// aliceUpdateFormat is the "updateFormat" GetUpdatesPage must send for
// alicePartyID: ledger-effects shape, verbose off, and one explicit
// wildcard filter (all templates) with created-event blobs off.
const aliceUpdateFormat = `{"includeTransactions":{"eventFormat":{"filtersByParty":{"Alice::fingerprint":{"cumulative":[{"identifierFilter":{"WildcardFilter":{"value":{"includeCreatedEventBlob":false}}}}]}},"verbose":false},"transactionShape":"TRANSACTION_SHAPE_LEDGER_EFFECTS"}}`

// TestGetUpdatesPageRequestShape checks the exact body for a continued
// page (offsets, page size, page token) and for a first page on an
// empty ledger, where an end offset of 0 must still be sent, since a
// missing end offset puts the participant in tailing mode and the read
// never ends. Both decode testdata/get-updates-page.json.
func TestGetUpdatesPageRequestShape(t *testing.T) {
	// zero is the end offset of an empty ledger.
	// nine is a recorded ledger end of 9.
	zero, nine := int64(0), int64(9)
	// tc is one request shape and the JSON body it must produce.
	for _, tc := range []struct {
		// name describes the case as a sentence for test logs.
		name string
		// req is the page request passed to GetUpdatesPage.
		req UpdatesPageRequest
		// want is the expected JSON request body.
		want string
		// empty is true for the empty-ledger case, which uses a 2xx
		// body whose offsets are 0, not testdata/get-updates-page.json.
		empty bool
	}{
		{
			name: "Continued page sends offsets, max page size, and page token.",
			req:  UpdatesPageRequest{Parties: []string{alicePartyID}, BeginOffsetExclusive: 4, EndOffsetInclusive: &nine, MaxPageSize: 2, PageToken: "page-token-1"},
			want: `{"updateFormat":` + aliceUpdateFormat + `,"beginOffsetExclusive":4,"endOffsetInclusive":9,"maxPageSize":2,"pageToken":"page-token-1"}`,
			// reply is testdata/get-updates-page.json; checked below.
			empty: false,
		},
		{
			name: "Empty ledger first page sends explicit zero end offset.",
			req:  UpdatesPageRequest{Parties: []string{alicePartyID}, EndOffsetInclusive: &zero},
			want: `{"updateFormat":` + aliceUpdateFormat + `,"beginOffsetExclusive":0,"endOffsetInclusive":0}`,
			// empty selects a 2xx body whose offsets sit inside [0, 0].
			empty: true,
		},
	} {
		// sub is the subtest context for this case.
		t.Run(tc.name, func(sub *testing.T) {
			// body is the 2xx reply: the recorded fixture, or an empty
			// last page at offset 0 so a requested end of 0 stays valid.
			body := fixture(sub, "get-updates-page.json")
			if tc.empty {
				body = []byte(`{"updates":[],"lowestPageOffsetExclusive":0,"highestPageOffsetInclusive":0}`)
			}
			// page is the decoded reply.
			// err is the call's failure, or nil on success.
			page, err := fakeParticipant(sub, "/v2/updates/get-updates-page", tc.want, 200, body).GetUpdatesPage(context.Background(), tc.req)
			if tc.empty {
				if err != nil || page == nil || len(page.Updates) != 0 || page.LowestPageOffsetExclusive != 0 || page.HighestPageOffsetInclusive != 0 || page.NextPageToken != "" {
					sub.Fatalf("page = %+v, err = %v", page, err)
				}
				return
			}
			if err != nil || len(page.Updates) != 2 || !strings.Contains(string(page.Updates[0]), "update-5") || page.LowestPageOffsetExclusive != 4 || page.HighestPageOffsetInclusive != 6 || page.NextPageToken != "page-token-2" {
				sub.Fatalf("page = %+v, err = %v", page, err)
			}
		})
	}
}

// TestGetUpdatesPagePagesUntilEmptyToken checks the paging loop a caller
// writes: the first request has no page token, the second sends the
// first page's token, and the read ends when the reply has no next
// token (testdata/get-updates-page-last.json, an empty last page). The
// fake participant checks the method and path, decodes the token, and
// picks its reply by token, so two pages ending cleanly prove the token
// was sent back. It matters because an empty next token is the only
// rule that ends a read.
func TestGetUpdatesPagePagesUntilEmptyToken(t *testing.T) {
	// c serves the two pages by token. The handler's w is the response
	// writer; r is the request. An unknown token selects no fixture
	// name, and fixture then fails the test.
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/updates/get-updates-page" {
			t.Errorf("got %s %s, want POST /v2/updates/get-updates-page", r.Method, r.URL.Path)
		}
		// body holds the one request field this handler routes on.
		var body struct {
			// PageToken is the token the client sent; empty on page 1.
			PageToken string `json:"pageToken"`
		}
		// err is the JSON request decode error; failing here rejects
		// malformed request bodies instead of treating them as page 1.
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// The write result is discarded; the client's decode is checked.
		_, _ = w.Write(fixture(t, map[string]string{"": "get-updates-page.json", "page-token-2": "get-updates-page-last.json"}[body.PageToken]))
	})
	// end is the recorded ledger end the read stops at.
	end := int64(9)
	// req is the next request; only PageToken changes between pages.
	req := UpdatesPageRequest{Parties: []string{alicePartyID}, EndOffsetInclusive: &end}
	// pages counts pages read. Unit: pages. Expected: 2.
	pages := 0
	// updates counts updates over all pages. Unit: updates. Expected: 2.
	updates := 0
	for {
		// page is the current page.
		// err is the call's failure, or nil on success.
		page, err := c.GetUpdatesPage(context.Background(), req)
		if err != nil || pages > 2 {
			t.Fatalf("page %d: err = %v", pages, err)
		}
		pages, updates = pages+1, updates+len(page.Updates)
		if page.NextPageToken == "" {
			break
		}
		req.PageToken = page.NextPageToken
	}
	if pages != 2 || updates != 2 {
		t.Fatalf("pages = %d, updates = %d, want 2 and 2", pages, updates)
	}
}

// TestUpdatesPageRefusesInvalidRequestsBeforeSending checks that
// GetUpdatesPage rejects an invalid request locally, with no request
// sent (the fake participant fails the test if one arrives). It matters
// most for a missing end offset, which would start a read that never
// ends.
func TestUpdatesPageRefusesInvalidRequestsBeforeSending(t *testing.T) {
	// c is a Client whose participant fails the test on any request.
	// Its handler's w is unused and r is the unexpected request.
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	})
	// bg is the context for every call; it is never cancelled.
	bg := context.Background()
	// alice is a valid one-party list.
	alice := []string{alicePartyID}
	// nine is a valid end offset of 9, used by cases invalid for
	// another reason.
	nine := int64(9)
	// tc is one invalid page request.
	for _, tc := range []struct {
		// name describes the case as a sentence for test logs.
		name string
		// req is the invalid UpdatesPageRequest under test.
		req UpdatesPageRequest
	}{
		{name: "Missing parties list is refused.", req: UpdatesPageRequest{EndOffsetInclusive: &nine}},
		{name: "Empty party ID is refused.", req: UpdatesPageRequest{Parties: []string{""}, EndOffsetInclusive: &nine}},
		{name: "Missing end offset is refused.", req: UpdatesPageRequest{Parties: alice}},
		{name: "Negative begin offset is refused.", req: UpdatesPageRequest{Parties: alice, BeginOffsetExclusive: -1, EndOffsetInclusive: &nine}},
		{name: "Begin offset past end offset is refused.", req: UpdatesPageRequest{Parties: alice, BeginOffsetExclusive: 10, EndOffsetInclusive: &nine}},
		{name: "Negative max page size is refused.", req: UpdatesPageRequest{Parties: alice, EndOffsetInclusive: &nine, MaxPageSize: -1}},
	} {
		// sub is the subtest context for this case.
		t.Run(tc.name, func(sub *testing.T) {
			// page must stay nil for a refused request.
			// err is the refusal; nil means the bad request was accepted.
			if page, err := c.GetUpdatesPage(bg, tc.req); err == nil || page != nil {
				sub.Fatal("bad updates page request was accepted")
			}
		})
	}
}

// TestUpdatesPageRejectsBadResponses checks that GetUpdatesPage fails
// closed on bad replies without quoting the reply body: malformed JSON,
// an error status, a missing, wrong-typed, or negative offset, a lowest
// offset greater than the highest, or a highest greater than the
// requested end. It matters because an untrusted reply must never look
// like success, or let a caller advance from a bad offset, or leak
// contract data into errors.
func TestUpdatesPageRejectsBadResponses(t *testing.T) {
	// end is a valid upper offset of 9 for the page call.
	end := int64(9)
	// okPage is a valid page request.
	okPage := UpdatesPageRequest{Parties: []string{alicePartyID}, EndOffsetInclusive: &end}
	// tc is one bad reply.
	for _, tc := range []struct {
		// name describes the case as a sentence for test logs.
		name string
		// status is the HTTP status of the reply.
		status int
		// body is the reply body.
		body string
		// want is the exact error message when set; empty skips the check.
		want string
	}{
		{name: "Malformed JSON is rejected.", status: 200, body: `{"x":`},
		{name: "Non-2xx status is rejected without quoting the body.", status: 503, body: `{"code":"UNAVAILABLE","cause":"cdx-marker-0001"}`},
		{name: "A missing highest offset is rejected.", status: 200, body: `{"lowestPageOffsetExclusive":0}`},
		{name: "A missing lowest offset is rejected.", status: 200, body: `{"highestPageOffsetInclusive":9}`},
		{name: "A string-typed offset is rejected.", status: 200, body: `{"lowestPageOffsetExclusive":"0","highestPageOffsetInclusive":9}`},
		{name: "A negative lowest offset is rejected.", status: 200, body: `{"lowestPageOffsetExclusive":-1,"highestPageOffsetInclusive":9}`},
		{name: "A negative highest offset is rejected.", status: 200, body: `{"lowestPageOffsetExclusive":0,"highestPageOffsetInclusive":-1}`},
		{name: "A lowest offset greater than the highest is rejected.", status: 200, body: `{"lowestPageOffsetExclusive":6,"highestPageOffsetInclusive":5}`, want: `ledger: get updates page: response has an inverted page range or a highest offset past the requested end`},
		{name: "A highest offset greater than the requested end is rejected.", status: 200, body: `{"lowestPageOffsetExclusive":0,"highestPageOffsetInclusive":10}`, want: `ledger: get updates page: response has an inverted page range or a highest offset past the requested end`},
	} {
		// sub is the subtest context for this case.
		t.Run(tc.name, func(sub *testing.T) {
			// page must stay nil on failure.
			// err is the call's error; it must exist and quote nothing.
			page, err := fakeParticipant(sub, "", "", tc.status, []byte(tc.body)).GetUpdatesPage(context.Background(), okPage)
			if err == nil || page != nil || strings.Contains(err.Error(), tc.body) || strings.Contains(err.Error(), "cdx-marker") || (tc.want != "" && err.Error() != tc.want) {
				sub.Errorf("reply %d %s: page = %v, err = %v", tc.status, tc.body, page, err)
			}
		})
	}
}

// TestUpdatesPageStatusError checks that a status of 400 or higher comes
// back as a *StatusError that errors.As finds, with the numeric status
// and the allowlisted code, so a caller can tell a refusal from a bad
// reply.
func TestUpdatesPageStatusError(t *testing.T) {
	// end is a valid upper offset of 9 for the page call.
	end := int64(9)
	// err is the call's error for a 503 reply.
	_, err := fakeParticipant(t, "", "", 503, []byte(`{"code":"UNAVAILABLE","cause":"cdx-marker-0001"}`)).GetUpdatesPage(context.Background(), UpdatesPageRequest{Parties: []string{alicePartyID}, EndOffsetInclusive: &end})
	// se is the *StatusError inside err.
	var se *StatusError
	if !errors.As(err, &se) || se.Status != 503 || se.Code != "UNAVAILABLE" {
		t.Errorf("err = %v, want *StatusError with status 503 and code UNAVAILABLE", err)
	}
}
