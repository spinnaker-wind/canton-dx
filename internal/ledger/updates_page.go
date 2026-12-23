// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// UpdatesPageRequest selects one page of committed updates for
// GetUpdatesPage. An update is one committed change to the ledger, such
// as a transaction; each has an offset, a position in this participant's
// ledger that only grows. The zero value is not valid: Parties and
// EndOffsetInclusive must be set. It is a plain value, safe to copy, but
// copies share the Parties slice and the EndOffsetInclusive pointer.
type UpdatesPageRequest struct {
	// Parties are the party IDs whose view is read, for example
	// ["Alice::1220ab"]. Each gets the same wildcard filter (all
	// templates, created-event blobs off). Valid values: at least one
	// entry, none empty. They are sent as "filtersByParty" keys, so the
	// participant returns only events these parties witness.
	Parties []string
	// BeginOffsetExclusive is the lower bound: only updates with an
	// offset strictly greater than this are returned. Unit: ledger
	// offset. Valid values: 0 or more; 0 means "from the start of the
	// ledger, or from the pruning point if the ledger was pruned". It is
	// always sent, and must stay the same on every page of one read.
	BeginOffsetExclusive int64
	// EndOffsetInclusive is the upper bound: only updates with an offset
	// at most this are returned. Unit: ledger offset. Valid values:
	// non-nil, 0 or more, and at least BeginOffsetExclusive. It is a
	// pointer so "not set" is an error rather than a silent 0. It is
	// required because, without it, an ascending read never ends: the
	// participant keeps returning a next-page token so a client can
	// follow ("tail") new updates. Callers set it to the ledger end they
	// recorded after the step being checked. It must stay the same on
	// every page of one read.
	EndOffsetInclusive *int64
	// MaxPageSize caps how many updates one page may hold. Unit:
	// updates. Valid values: 0 or more; 0 leaves the field out and lets
	// the participant choose its default. The participant may reject a
	// value above its own limit.
	MaxPageSize int32
	// PageToken continues a read. Format: the opaque NextPageToken
	// string from the previous page of the same read. Empty asks for the
	// first page. The other fields must be unchanged between pages, or
	// the participant may reject the token or return the wrong section.
	PageToken string
}

// UpdatesPage is one page returned by GetUpdatesPage. The zero value is
// an empty last page covering offsets (0, 0]. It is safe to copy; copies
// share the Updates slice and its byte slices.
type UpdatesPage struct {
	// Updates holds the page's updates in ascending offset order, each
	// as the raw JSON object the participant sent (an {"update": {...}}
	// wrapper whose single key names the variant, for example
	// "Transaction" or "OffsetCheckpoint"). They are left undecoded so
	// the caller, not this package, decides how to read events. May be
	// empty on any page, including the last.
	Updates []json.RawMessage
	// LowestPageOffsetExclusive is the page's lower bound as reported by
	// the participant. Unit: ledger offset. The OpenAPI marks it
	// required, and offsets are never negative; missing or negative
	// values are errors.
	LowestPageOffsetExclusive int64
	// HighestPageOffsetInclusive is the page's upper bound as reported
	// by the participant. Unit: ledger offset. Required and non-negative
	// like the lower bound. Callers may compare it with
	// EndOffsetInclusive as a secondary completeness check.
	HighestPageOffsetInclusive int64
	// NextPageToken continues the read when non-empty: pass it as
	// UpdatesPageRequest.PageToken with every other field unchanged.
	// Empty means this is the last page, which is the rule that ends a
	// read. It is opaque server text and is never put in an error.
	NextPageToken string
}

// GetUpdatesPage reads one page of committed updates (POST
// /v2/updates/get-updates-page) in the "ledger effects" shape. Ledger
// effects is the transaction shape that returns every create and
// exercise event a requested party witnessed, with exercised-choice
// arguments, rather than only the net creates and archives ("ACS
// delta"). Each party gets a wildcard filter (all templates) with
// "includeCreatedEventBlob" false. A created-event blob is an opaque
// copy of a contract used to disclose it in another submission; this
// read path does not re-submit contracts, so the blob is left out to
// keep pages small. "verbose" is false, the same as the other reads in
// this package.
//
// To read a whole section, call it with an empty PageToken, then again
// with each returned NextPageToken, keeping every other field the same,
// until NextPageToken is empty. That loop belongs to the caller, so the
// caller controls how many pages it accepts.
//
// ctx bounds this one request; cancelling it returns an error that
// matches the context error with errors.Is.
//
// req selects the page; see UpdatesPageRequest for each field's rules.
// It is read, never changed.
//
// The first result is the page. It is nil exactly when the error is
// non-nil.
//
// The error result is non-nil, and no request is sent, when Parties is
// empty or has an empty entry, EndOffsetInclusive is nil or negative,
// BeginOffsetExclusive is negative or greater than EndOffsetInclusive,
// or MaxPageSize is negative. (A negative end offset is caught by the
// begin check, because the begin offset is never negative.) After the
// request it is non-nil on a transport failure, a non-2xx status (a
// status of 400 or higher is a *StatusError, found with errors.As; a
// 3xx is a plain error that interpolates only the numeric status;
// neither message quotes the body), a body over 1 MiB, a body that
// is not JSON, or a body whose "lowestPageOffsetExclusive" or
// "highestPageOffsetInclusive" is missing or negative, whose lowest
// offset is greater than its highest, or whose highest is greater
// than EndOffsetInclusive. It uses the Fail closed pattern: invalid
// bounds, missing or negative offsets, and bad JSON all fail before
// returning a page, so callers never advance from untrusted offsets.
// Any Authorization header value is redacted. The path passes the
// package's legacy-endpoint ban; the old tree and flat update paths
// stay refused.
//
// It is safe to call from several goroutines.
func (c *Client) GetUpdatesPage(ctx context.Context, req UpdatesPageRequest) (*UpdatesPage, error) {
	if len(req.Parties) == 0 || req.EndOffsetInclusive == nil || req.BeginOffsetExclusive < 0 || req.BeginOffsetExclusive > *req.EndOffsetInclusive || req.MaxPageSize < 0 {
		return nil, fmt.Errorf("ledger: get updates page: need at least one party, an endOffsetInclusive, 0 <= beginOffsetExclusive <= endOffsetInclusive, and maxPageSize >= 0")
	}
	// blobsOff is the wildcard filter's message with created-event blobs
	// turned off. A created-event blob is an opaque copy of a contract
	// used to disclose it to another submission; this read path does
	// not re-submit contracts, so the blob is left out to keep pages
	// small.
	blobsOff := map[string]any{"value": map[string]bool{"includeCreatedEventBlob": false}}
	// wildcard is one party's "Filters" object: a single cumulative
	// entry whose identifier filter is the WildcardFilter variant, which
	// matches every template.
	wildcard := map[string]any{"cumulative": []any{map[string]any{"identifierFilter": map[string]any{"WildcardFilter": blobsOff}}}}
	// byParty maps each requested party ID to the same wildcard filter.
	// Its keys are exactly req.Parties.
	byParty := make(map[string]any, len(req.Parties))
	// i is the position in req.Parties.
	// party is the party ID at position i, for example "Alice::fingerprint".
	for i, party := range req.Parties {
		if party == "" {
			return nil, fmt.Errorf("ledger: get updates page: party %d is empty", i)
		}
		byParty[party] = wildcard
	}
	// format is the request's "updateFormat": only "includeTransactions"
	// is set, so reassignments and topology events are left out of the
	// page; the shape is ledger effects and "verbose" is false.
	format := map[string]any{"includeTransactions": map[string]any{"eventFormat": map[string]any{"filtersByParty": byParty, "verbose": false}, "transactionShape": "TRANSACTION_SHAPE_LEDGER_EFFECTS"}}
	// body is the JSON request body (schema "GetUpdatesPageRequest" in
	// the Canton 3.7.4 JSON Ledger API OpenAPI; keys follow that schema).
	// Both offsets are always sent, even when 0, because a missing end
	// offset means tailing mode. "maxPageSize" and "pageToken" are added
	// only when set, so the participant's defaults apply otherwise.
	body := map[string]any{"updateFormat": format, "beginOffsetExclusive": req.BeginOffsetExclusive, "endOffsetInclusive": *req.EndOffsetInclusive}
	if req.MaxPageSize > 0 {
		body["maxPageSize"] = req.MaxPageSize
	}
	if req.PageToken != "" {
		body["pageToken"] = req.PageToken
	}
	// raw is the 2xx response body.
	// err is the transport, status, or size failure, with any Authorization
	// header value already removed; nil on success.
	raw, err := c.do(ctx, http.MethodPost, "/v2/updates/get-updates-page", body)
	if err != nil {
		return nil, err
	}
	// out is the decoded response (schema "JsGetUpdatesPageResponse").
	var out struct {
		// Updates are the raw update objects; absent means none.
		Updates []json.RawMessage `json:"updates"`
		// Lowest is the page lower bound; nil means the field was absent.
		Lowest *int64 `json:"lowestPageOffsetExclusive"`
		// Highest is the page upper bound; nil means the field was absent.
		Highest *int64 `json:"highestPageOffsetInclusive"`
		// NextPageToken is empty on the last page.
		NextPageToken string `json:"nextPageToken"`
	}
	// err is the JSON decode failure, or nil when raw parsed.
	if err := json.Unmarshal(raw, &out); err != nil || out.Lowest == nil || out.Highest == nil || *out.Lowest < 0 || *out.Highest < 0 {
		return nil, fmt.Errorf("ledger: get updates page: response is not valid JSON or has a missing or negative page offset")
	}
	if *out.Lowest > *out.Highest || *out.Highest > *req.EndOffsetInclusive {
		return nil, fmt.Errorf("ledger: get updates page: response has an inverted page range or a highest offset past the requested end")
	}
	return &UpdatesPage{Updates: out.Updates, LowestPageOffsetExclusive: *out.Lowest, HighestPageOffsetInclusive: *out.Highest, NextPageToken: out.NextPageToken}, nil
}
