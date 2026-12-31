// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
)

var decimalRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// DefaultUserID is the command userId the runner sends on an
// unauthenticated sandbox. Canton still requires a non-empty
// Commands.userId; an empty value is rejected as HTTP 400
// code=INVALID_TOKEN (AuthorizationChecks, category
// InvalidIndependentOfSystemState / gRPC INVALID_ARGUMENT).
// That is not a JWT or Authorization-header failure: those
// map to UNAUTHENTICATED (401) or PERMISSION_DENIED (403).
const DefaultUserID = "cdx"

// SubmitRequest is the caller-supplied part of a 3.7 submit-and-wait.
type SubmitRequest struct {
	CommandID string
	// UserID is Commands.userId. It must be non-empty; see DefaultUserID.
	UserID   string
	ActAs    []string
	Commands []json.RawMessage
	// Disclosed are contracts disclosed to this submission
	// (Commands.disclosedContracts). Empty means none.
	Disclosed []DisclosedContract
	// IncludeBlobs asks the response to carry each created event's
	// createdEventBlob, so a later step can disclose the contract.
	IncludeBlobs bool
}

// DisclosedContract is one explicitly disclosed contract. The blob is
// an opaque created-event blob: it is never decoded, and it prints as
// "[redacted]" under every fmt verb.
type DisclosedContract struct {
	TemplateID string
	ContractID string
	Blob       string
}

// String, GoString and Format keep the blob out of any formatted value.
func (DisclosedContract) String() string   { return "ledger.DisclosedContract{[redacted]}" }
func (DisclosedContract) GoString() string { return "ledger.DisclosedContract{[redacted]}" }
func (d DisclosedContract) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprint(f, d.String())
}

// Update is a committed update id and its events.
type Update struct {
	ID     string
	Events json.RawMessage
}

// Decimal encodes a ledger decimal as a JSON string, never a number.
func Decimal(s string) (json.RawMessage, error) {
	if !decimalRe.MatchString(s) {
		return nil, fmt.Errorf("ledger: invalid decimal")
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// LedgerEnd returns the current offset (GET /v2/state/ledger-end).
// Offset is a JSON number (int64); 0 is valid on an empty ledger.
func (c *Client) LedgerEnd(ctx context.Context) (int64, error) {
	raw, err := c.do(ctx, http.MethodGet, "/v2/state/ledger-end", nil)
	if err != nil {
		return 0, err
	}
	var out struct {
		Offset int64 `json:"offset"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, fmt.Errorf("ledger: ledger-end: %w", err)
	}
	if out.Offset < 0 {
		return 0, fmt.Errorf("ledger: ledger-end: negative offset")
	}
	return out.Offset, nil
}

// ListKnownParties returns every party ID currently known to this
// participant (GET /v2/parties), paging through nextPageToken up to a
// conservative page cap. Multi-participant runs use it to wait for
// party-to-participant topology convergence across participants before
// submitting cross-participant transactions.
func (c *Client) ListKnownParties(ctx context.Context) ([]string, error) {
	const maxPages = 64
	var parties []string
	var pageToken string
	seenTokens := make(map[string]bool)
	for page := 0; page < maxPages; page++ {
		rawQuery := "pageSize=1000"
		if pageToken != "" {
			rawQuery += "&pageToken=" + url.QueryEscape(pageToken)
		}
		raw, err := c.doRaw(ctx, http.MethodGet, "/v2/parties", rawQuery, nil, "")
		if err != nil {
			return nil, err
		}
		var out struct {
			PartyDetails []struct {
				Party string `json:"party"`
			} `json:"partyDetails"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("ledger: list parties: %w", err)
		}
		for _, pd := range out.PartyDetails {
			if pd.Party != "" {
				parties = append(parties, pd.Party)
			}
		}
		if out.NextPageToken == "" {
			return parties, nil
		}
		if seenTokens[out.NextPageToken] {
			return nil, fmt.Errorf("ledger: list parties: repeated nextPageToken")
		}
		seenTokens[out.NextPageToken] = true
		pageToken = out.NextPageToken
	}
	return nil, fmt.Errorf("ledger: list parties: exceeded %d pages", maxPages)
}

// AllocateParty allocates a party with hint (POST /v2/parties).
func (c *Client) AllocateParty(ctx context.Context, hint string) (string, error) {
	if hint == "" {
		return "", fmt.Errorf("ledger: party id hint is required")
	}
	raw, err := c.do(ctx, http.MethodPost, "/v2/parties", map[string]string{"partyIdHint": hint})
	if err != nil {
		return "", err
	}
	var out struct {
		PartyDetails struct {
			Party string `json:"party"`
		} `json:"partyDetails"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.PartyDetails.Party == "" {
		return "", fmt.Errorf("ledger: allocate party: missing party id")
	}
	return out.PartyDetails.Party, nil
}

// SubmitAndWait commits commands (POST /v2/commands/submit-and-wait-for-transaction)
// with TRANSACTION_SHAPE_LEDGER_EFFECTS.
func (c *Client) SubmitAndWait(ctx context.Context, req SubmitRequest) (*Update, error) {
	if req.CommandID == "" || req.UserID == "" || len(req.ActAs) == 0 || len(req.Commands) == 0 {
		return nil, fmt.Errorf("ledger: submit: commandId, userId, actAs and commands are required")
	}
	cmds := map[string]any{
		"commandId": req.CommandID, "userId": req.UserID,
		"actAs": req.ActAs, "commands": req.Commands,
	}
	if len(req.Disclosed) > 0 {
		dc := make([]map[string]string, len(req.Disclosed))
		for i, d := range req.Disclosed {
			dc[i] = map[string]string{"templateId": d.TemplateID, "contractId": d.ContractID, "createdEventBlob": d.Blob}
		}
		cmds["disclosedContracts"] = dc
	}
	body := map[string]any{
		"commands":          cmds,
		"transactionFormat": effectsFormat(req.ActAs, req.IncludeBlobs),
	}
	raw, err := c.do(ctx, http.MethodPost, "/v2/commands/submit-and-wait-for-transaction", body)
	if err != nil {
		return nil, err
	}
	return parseUpdate(raw)
}

// UpdateByID fetches one update as LEDGER_EFFECTS (POST /v2/updates/update-by-id).
func (c *Client) UpdateByID(ctx context.Context, updateID, party string) (*Update, error) {
	if updateID == "" || party == "" {
		return nil, fmt.Errorf("ledger: update-by-id: updateId and party are required")
	}
	body := map[string]any{
		"updateId":     updateID,
		"updateFormat": map[string]any{"includeTransactions": effectsFormat([]string{party}, false)},
	}
	raw, err := c.do(ctx, http.MethodPost, "/v2/updates/update-by-id", body)
	if err != nil {
		return nil, err
	}
	return parseUpdate(raw)
}

// UploadDAR posts a DAR to POST /v2/dars as application/octet-stream
// (JSON Ledger API v2). vetAllPackages=true is set so the packages
// are usable immediately on an unauthenticated sandbox. An empty
// payload is an error. The path is not a legacy X3 endpoint.
func (c *Client) UploadDAR(ctx context.Context, dar []byte) error {
	if len(dar) == 0 {
		return fmt.Errorf("ledger: upload dar: empty payload")
	}
	_, err := c.doRaw(ctx, http.MethodPost, "/v2/dars", "vetAllPackages=true", dar, "application/octet-stream")
	return err
}

func effectsFormat(parties []string, blobs bool) map[string]any {
	filters := make(map[string]any, len(parties))
	for _, p := range parties {
		filters[p] = map[string]any{}
		if blobs {
			filters[p] = map[string]any{"cumulative": []any{map[string]any{"identifierFilter": map[string]any{
				"WildcardFilter": map[string]any{"value": map[string]any{"includeCreatedEventBlob": true}}}}}}
		}
	}
	return map[string]any{
		"eventFormat":      map[string]any{"filtersByParty": filters, "verbose": false},
		"transactionShape": "TRANSACTION_SHAPE_LEDGER_EFFECTS",
	}
}

func parseUpdate(raw []byte) (*Update, error) {
	var top struct {
		UpdateID    string          `json:"updateId"`
		Events      json.RawMessage `json:"events"`
		Transaction json.RawMessage `json:"transaction"`
		Update      json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("ledger: decode update: %w", err)
	}
	if top.UpdateID != "" {
		return &Update{ID: top.UpdateID, Events: top.Events}, nil
	}
	if u, ok := updateFromRaw(top.Transaction); ok {
		return u, nil
	}
	var wrap struct {
		Transaction json.RawMessage `json:"Transaction"`
	}
	if err := json.Unmarshal(top.Update, &wrap); err != nil || len(wrap.Transaction) == 0 {
		return nil, fmt.Errorf("ledger: response missing updateId")
	}
	var inner struct {
		Value    json.RawMessage `json:"value"`
		UpdateID string          `json:"updateId"`
		Events   json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(wrap.Transaction, &inner); err != nil {
		return nil, fmt.Errorf("ledger: decode update: %w", err)
	}
	if inner.UpdateID != "" {
		return &Update{ID: inner.UpdateID, Events: inner.Events}, nil
	}
	if u, ok := updateFromRaw(inner.Value); ok {
		return u, nil
	}
	return nil, fmt.Errorf("ledger: response missing updateId")
}

func updateFromRaw(b []byte) (*Update, bool) {
	var s struct {
		UpdateID string          `json:"updateId"`
		Events   json.RawMessage `json:"events"`
	}
	if json.Unmarshal(b, &s) != nil || s.UpdateID == "" {
		return nil, false
	}
	return &Update{ID: s.UpdateID, Events: s.Events}, true
}
