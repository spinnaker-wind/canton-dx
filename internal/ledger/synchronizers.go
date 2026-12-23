// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
)

// connectedSynchronizersPath is the JSON Ledger API 3.7.4 endpoint that
// lists the synchronizers a party is connected to (schema
// "GetConnectedSynchronizersResponse"). It is a read: it changes nothing
// on the ledger. It is not a legacy path, so rejectLegacy lets it through.
const connectedSynchronizersPath = "/v2/state/connected-synchronizers"

// ConnectedSynchronizer returns the one synchronizer id the party is
// connected to (GET /v2/state/connected-synchronizers?party=<party>).
//
// Why it exists: the real 3.7.4 participant refuses a prepare request
// without "synchronizerId" (M3 S0 spike run 49173483398), so cdx dry-run
// (M3 S8) must name the synchronizer, and the throw-away sandbox has
// exactly one. This is the same call tooling/spike/prepare_spike.py
// (synchronizer_id) makes.
//
// ctx bounds the request. party is the ledger party id (not a symbolic
// scenario name); it must be non-empty and free of control characters,
// and it is sent URL-encoded as a query parameter, never spliced into
// the path.
//
// The result is the synchronizer id. The error is non-nil when party is
// invalid (no request is sent), on any transport or HTTP error (the same
// redacted errors as every other call of this client), when the body is
// not the documented JSON object, or when the answer does not hold
// EXACTLY one distinct non-empty synchronizer id: zero means the party
// cannot prepare anything, and more than one would make the choice
// ambiguous, so both fail closed instead of guessing. The message never
// repeats a server-supplied value.
func (c *Client) ConnectedSynchronizer(ctx context.Context, party string) (string, error) {
	if party == "" || hasControl(party) {
		return "", fmt.Errorf("ledger: connected synchronizers: party is empty or has a control character")
	}
	// q is the encoded query string "party=<url-escaped id>".
	q := url.Values{"party": []string{party}}.Encode()
	raw, err := c.doRaw(ctx, http.MethodGet, connectedSynchronizersPath, q, nil, "")
	if err != nil {
		return "", err
	}
	// out is the documented response: a list of objects, each with a
	// synchronizerId (other fields such as synchronizerAlias are ignored).
	var out struct {
		ConnectedSynchronizers []struct {
			SynchronizerID string `json:"synchronizerId"`
		} `json:"connectedSynchronizers"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("ledger: connected synchronizers: response is not the documented JSON object")
	}
	// ids is the set of distinct non-empty ids, sorted for a stable answer.
	seen := map[string]bool{}
	var ids []string
	for _, s := range out.ConnectedSynchronizers {
		if s.SynchronizerID != "" && !hasControl(s.SynchronizerID) && !seen[s.SynchronizerID] {
			seen[s.SynchronizerID] = true
			ids = append(ids, s.SynchronizerID)
		}
	}
	sort.Strings(ids)
	if len(ids) != 1 {
		return "", fmt.Errorf("ledger: connected synchronizers: want exactly 1 synchronizer id, got %d", len(ids))
	}
	return ids[0], nil
}
