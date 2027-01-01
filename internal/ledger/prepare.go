// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"
)

// This file is the PrepareSubmission client (M3 slice S7, issue #61).
//
// "Prepare" is the first half of the Canton interactive-submission
// protocol. The caller sends the commands it WANTS to run; the
// participant works out what they would do and answers with a
// "prepared transaction" (a serialized protobuf describing every node
// of the transaction) and the hash an external party would sign. This
// client only PREPARES. It never signs and it never executes: no
// execute or submit-prepared call exists in this package, nothing
// here changes the ledger, and a prepare call leaves the ledger end
// where it was. The decoder for the returned bytes is a separate
// package (internal/prepared); this file only transports them.

// prepareSubmissionPath is the JSON Ledger API v2 route for prepare.
// It is not a legacy path, so the package's legacy-endpoint ban
// (rejectLegacy) lets it through; the ban is unchanged.
const prepareSubmissionPath = "/v2/interactive-submission/prepare"

// HashingSchemeV2 is the hashing scheme this client requests first.
// Canton's hashing scheme decides how the prepared transaction is
// hashed for signing. V2 is the scheme the project's architecture
// decision #2 and #5 pin for v0.1. The client sets it explicitly on
// every request: the participant's default is V2 today, but a default
// can change, and a request that names the scheme cannot silently be
// answered under another one (the response is checked against it).
const HashingSchemeV2 = "HASHING_SCHEME_VERSION_V2"

// HashingSchemeV3 is requested only after the participant refuses the
// V2 prepare with FAILED_TO_PREPARE_TRANSACTION and a cause mentioning
// the hashing scheme. Canton 3.7.4 refuses a
// keyed node under hashing scheme V2 ("Cannot hash node with LF
// serialization version V2 using hashing scheme V2") and prepares the
// same command under V3. The hash is still the participant's value and
// is not recomputed locally.
const HashingSchemeV3 = "HASHING_SCHEME_VERSION_V3"

const (
	// maxIDBytes caps CommandID, in bytes. Canton limits a command id to
	// 255 characters; checking here fails locally, before a request.
	maxIDBytes = 255
	// preparedHashBytes is the length of preparedTransactionHash: a
	// SHA-256 digest, 32 bytes.
	preparedHashBytes = 32
)

// ErrPreparedTransactionTooLarge is wrapped by the error
// PrepareSubmission returns when the participant's successful response
// is longer than the client's 1 MiB response cap (L-5). Match it with
// errors.Is. The message reads "prepared transaction too large". The
// body is base64 inside JSON, so the cap leaves room for about 768 KiB
// of raw transaction bytes; the decoder's own input cap is derived from
// this number (M3 plan section 4.1 item 1).
var ErrPreparedTransactionTooLarge = errors.New("prepared transaction too large")

// PrepareRequest is the caller-supplied part of a prepare call. The
// zero value is not valid: CommandID, UserID, ActAs, Commands and
// SynchronizerID are required. It is a plain value; copies share the
// slices. PrepareSubmission reads it and never changes it.
type PrepareRequest struct {
	// CommandID identifies the command for deduplication and tracing.
	// Valid values: 1 to 255 bytes, no control characters. Sent as
	// "commandId".
	CommandID string
	// UserID is the Ledger API user the command is prepared for
	// (Commands.userId). Valid values: the user-id rule in userIDRe,
	// the same one CreateUser enforces; see DefaultUserID. Sent as
	// "userId".
	UserID string
	// ActAs are the parties that would authorize the command: the
	// signatories an external party would sign for. Valid values: at
	// least one entry, none empty or holding a control character.
	// Sent as "actAs".
	ActAs []string
	// ReadAs are extra parties whose contracts the command may read
	// without authorizing. Valid values: none empty; may be empty. Left
	// out of the JSON when empty. Sent as "readAs".
	ReadAs []string
	// Commands are the commands to prepare, each one JSON object in the
	// JSON API's command wrapper form, for example
	// {"CreateCommand":{...}} or {"ExerciseCommand":{...}}. They are
	// embedded as given, after encoding/json checks each is valid JSON.
	// Valid values: at least one entry; each a JSON object. Sent as
	// "commands".
	Commands []json.RawMessage
	// Disclosed are contracts disclosed to this preparation, for a
	// contract the acting parties cannot otherwise see. Valid values:
	// every field of every entry non-empty; may be empty. Left out of
	// the JSON when empty. Sent as "disclosedContracts".
	Disclosed []DisclosedContract
	// SynchronizerID is the synchronizer (the domain the transaction
	// would be sequenced on) to prepare for. It is REQUIRED: the real
	// Canton 3.7.4 participant refuses a prepare request without it
	// even though its OpenAPI marks the field optional (S0 spike run
	// 49173483398). Valid values: non-empty. Sent as "synchronizerId".
	SynchronizerID string
	// PackageIDSelectionPreference lists package ids the participant
	// should prefer when it picks package versions. Valid values: none
	// empty; nil and empty both mean "no preference". The field is
	// ALWAYS sent, as [] when empty, because the real 3.7.4 participant
	// refuses a request that omits it (same run) and a JSON null is not
	// the same as []. Sent as "packageIdSelectionPreference".
	PackageIDSelectionPreference []string
}

// PreparedSubmission is a successful prepare answer. The transaction
// is returned as bytes, undecoded, and its hash is NOT verified here
// or anywhere in v0.1: "decoded, hash not verified" (M3 plan I-5).
type PreparedSubmission struct {
	// Transaction is the serialized prepared transaction, base64-decoded
	// from "preparedTransaction". It is never empty. It is untrusted
	// input for internal/prepared.
	Transaction []byte
	// Hash is the participant's "preparedTransactionHash", base64-decoded:
	// 32 bytes. It is what an external party would sign. It is reported,
	// not recomputed.
	Hash [preparedHashBytes]byte
	// HashingSchemeVersion is the scheme the participant used. On
	// success it always equals HashingSchemeV2: any other value is an
	// error, so a caller never holds a transaction hashed under a scheme
	// it did not ask for.
	HashingSchemeVersion string
	// CostEstimation is the participant's "costEstimation" object, raw,
	// or nil when absent or null. It is volatile (it holds a timestamp)
	// and must stay out of golden files. It is not interpreted here.
	CostEstimation json.RawMessage
}

// disclosedContractWire is the JSON shape of one disclosed contract
// (schema "DisclosedContract" in the Canton 3.7.4 JSON Ledger API
// OpenAPI). It is a separate type from DisclosedContract so the public
// type keeps its redacting formatter and this one only carries bytes
// to encoding/json.
type disclosedContractWire struct {
	TemplateID       string `json:"templateId"`
	ContractID       string `json:"contractId"`
	CreatedEventBlob string `json:"createdEventBlob"`
}

// prepareWire is the JSON request body of POST
// /v2/interactive-submission/prepare (schema "JsPrepareSubmissionRequest"
// in the Canton 3.7.4 JSON Ledger API OpenAPI). It is the ONLY way the
// body is built: a typed struct handed to encoding/json, never string
// concatenation, so a value holding a quote, a backslash or a control
// character is escaped, not interpreted. Field order is the struct
// order, which makes the encoding deterministic.
type prepareWire struct {
	// UserID is "userId".
	UserID string `json:"userId"`
	// CommandID is "commandId".
	CommandID string `json:"commandId"`
	// Commands is "commands".
	Commands []json.RawMessage `json:"commands"`
	// ActAs is "actAs".
	ActAs []string `json:"actAs"`
	// ReadAs is "readAs"; left out when empty.
	ReadAs []string `json:"readAs,omitempty"`
	// DisclosedContracts is "disclosedContracts"; left out when empty.
	DisclosedContracts []disclosedContractWire `json:"disclosedContracts,omitempty"`
	// SynchronizerID is "synchronizerId"; always sent, never empty.
	SynchronizerID string `json:"synchronizerId"`
	// PackageIDSelectionPreference is "packageIdSelectionPreference";
	// always sent, never nil (so it encodes as [], not null).
	PackageIDSelectionPreference []string `json:"packageIdSelectionPreference"`
	// HashingSchemeVersion is "hashingSchemeVersion": HashingSchemeV2,
	// or HashingSchemeV3 on the one retry after a V2 prepare refusal.
	HashingSchemeVersion string `json:"hashingSchemeVersion"`
}

// hasControl reports whether s holds a control character (below 0x20
// or 0x7f) or is not valid UTF-8. Such text has no place in an id or
// party id and would only be useful for injection into logs.
func hasControl(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// newPrepareWireScheme validates req and builds the typed request body. It
// reads req and never changes it. The error is fixed text that does not
// repeat any caller value, because values (party ids, blobs) may be
// sensitive; it names the field and the rule only.
func newPrepareWireScheme(req PrepareRequest, scheme string) (prepareWire, error) {
	if req.CommandID == "" || len(req.CommandID) > maxIDBytes || hasControl(req.CommandID) {
		return prepareWire{}, fmt.Errorf("ledger: prepare: commandId must be 1-%d bytes without control characters", maxIDBytes)
	}
	if err := checkUserID(req.UserID); err != nil {
		return prepareWire{}, err
	}
	if len(req.ActAs) == 0 {
		return prepareWire{}, fmt.Errorf("ledger: prepare: at least one actAs party is required")
	}
	for _, group := range []struct {
		name    string
		parties []string
	}{{"actAs", req.ActAs}, {"readAs", req.ReadAs}} {
		for i, p := range group.parties {
			if p == "" || hasControl(p) {
				return prepareWire{}, fmt.Errorf("ledger: prepare: %s party %d is empty or has a control character", group.name, i)
			}
		}
	}
	if len(req.Commands) == 0 {
		return prepareWire{}, fmt.Errorf("ledger: prepare: at least one command is required")
	}
	for i, c := range req.Commands {
		// A command is one JSON object. The first non-space byte must be
		// '{'; encoding/json later rejects the whole body if it is not
		// valid JSON at all.
		first := byte(0)
		for _, b := range c {
			if b != ' ' && b != '\t' && b != '\n' && b != '\r' {
				first = b
				break
			}
		}
		if first != '{' {
			return prepareWire{}, fmt.Errorf("ledger: prepare: command %d is not a JSON object", i)
		}
	}
	if req.SynchronizerID == "" || hasControl(req.SynchronizerID) {
		return prepareWire{}, fmt.Errorf("ledger: prepare: synchronizerId is required (the participant refuses a request without it)")
	}
	for i, p := range req.PackageIDSelectionPreference {
		if p == "" || hasControl(p) {
			return prepareWire{}, fmt.Errorf("ledger: prepare: package id preference %d is empty or has a control character", i)
		}
	}
	w := prepareWire{
		UserID:                       req.UserID,
		CommandID:                    req.CommandID,
		Commands:                     req.Commands,
		ActAs:                        req.ActAs,
		ReadAs:                       req.ReadAs,
		SynchronizerID:               req.SynchronizerID,
		PackageIDSelectionPreference: req.PackageIDSelectionPreference,
		HashingSchemeVersion:         scheme,
	}
	if w.PackageIDSelectionPreference == nil {
		// Never null: the participant needs the field present as [].
		w.PackageIDSelectionPreference = []string{}
	}
	for i, d := range req.Disclosed {
		if d.TemplateID == "" || d.ContractID == "" || d.Blob == "" {
			return prepareWire{}, fmt.Errorf("ledger: prepare: disclosed contract %d needs a template id, contract id and blob", i)
		}
		w.DisclosedContracts = append(w.DisclosedContracts, disclosedContractWire{TemplateID: d.TemplateID, ContractID: d.ContractID, CreatedEventBlob: d.Blob})
	}
	return w, nil
}

// PrepareSubmission asks the participant to prepare commands for
// external signing (POST /v2/interactive-submission/prepare) with
// hashingSchemeVersion HASHING_SCHEME_VERSION_V2 set explicitly. It
// does not sign, execute or submit anything and does not change the
// ledger.
//
// ctx bounds the request; cancelling it returns an error that matches
// the context error with errors.Is.
//
// req describes the commands; see PrepareRequest for every field and
// rule. It is read, never changed.
//
// The first result is the prepared transaction. It is nil exactly when
// the error is non-nil.
//
// The error result is non-nil, and no request is sent, when req breaks
// a PrepareRequest rule (the message names the rule, never a value).
// After the request it is non-nil on a transport failure, a non-2xx
// status (a status of 400 or higher is a *StatusError, found with
// errors.As; its Code is the participant's allowlisted error code such
// as DAML_AUTHORIZATION_ERROR; the body is never quoted), or a
// successful response that is not usable: not JSON, no
// preparedTransaction, preparedTransaction or preparedTransactionHash
// not standard base64, a hash that is not 32 bytes, or a
// hashingSchemeVersion other than HashingSchemeV2. A successful
// response longer than 1 MiB returns an error that wraps
// ErrPreparedTransactionTooLarge ("prepared transaction too large");
// that is the L-5 behaviour. An oversized error response stays a
// generic "response too large". Any Authorization value is redacted
// from every message and from the whole wrapped chain (Y-L6).
//
// The path passes the package's legacy-endpoint ban. It is safe to
// call from several goroutines.
func (c *Client) PrepareSubmission(ctx context.Context, req PrepareRequest) (*PreparedSubmission, error) {
	res, err := c.prepareOnce(ctx, req, HashingSchemeV2)
	if err == nil {
		return res, nil
	}
	// A keyed command is refused under hashing scheme V2 with
	// FAILED_TO_PREPARE_TRANSACTION and a cause mentioning the
	// hashing scheme. Retry once under V3 only for that combination.
	// Any other failure, and a failed V3 retry, returns the original V2 error,
	// so existing rejections keep the same status and code.
	var se *StatusError
	if !errors.As(err, &se) || se == nil || se.Status != 400 || se.Code != "FAILED_TO_PREPARE_TRANSACTION" || !se.keyHashingRefusal {
		return nil, err
	}
	res3, err3 := c.prepareOnce(ctx, req, HashingSchemeV3)
	if err3 != nil {
		return nil, err
	}
	return res3, nil
}

func (c *Client) prepareOnce(ctx context.Context, req PrepareRequest, scheme string) (*PreparedSubmission, error) {
	// body is the validated, typed request; c.do marshals it with
	// encoding/json.
	body, err := newPrepareWireScheme(req, scheme)
	if err != nil {
		return nil, err
	}
	// raw is the 2xx response body, at most 1 MiB.
	raw, err := c.do(ctx, http.MethodPost, prepareSubmissionPath, body)
	if err != nil {
		var big *responseTooLargeError
		if errors.As(err, &big) && big.status >= 200 && big.status < 300 {
			return nil, fmt.Errorf("ledger: prepare submission: %w (response body over %d bytes)", ErrPreparedTransactionTooLarge, maxBody)
		}
		return nil, err
	}
	// out is the response (schema "JsPrepareSubmissionResponse");
	// pointers tell "absent" from "empty". Unknown fields, such as
	// hashingDetails, are ignored.
	var out struct {
		PreparedTransaction     *string         `json:"preparedTransaction"`
		PreparedTransactionHash *string         `json:"preparedTransactionHash"`
		HashingSchemeVersion    string          `json:"hashingSchemeVersion"`
		CostEstimation          json.RawMessage `json:"costEstimation"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.PreparedTransaction == nil || out.PreparedTransactionHash == nil {
		return nil, fmt.Errorf("ledger: prepare submission: response is not a JSON object with preparedTransaction and preparedTransactionHash")
	}
	tx, err := base64.StdEncoding.DecodeString(*out.PreparedTransaction)
	if err != nil || len(tx) == 0 {
		return nil, fmt.Errorf("ledger: prepare submission: preparedTransaction is empty or not standard base64")
	}
	hash, err := base64.StdEncoding.DecodeString(*out.PreparedTransactionHash)
	if err != nil || len(hash) != preparedHashBytes {
		return nil, fmt.Errorf("ledger: prepare submission: preparedTransactionHash is not %d bytes of standard base64", preparedHashBytes)
	}
	if out.HashingSchemeVersion != scheme {
		// The server value is not repeated: it is untrusted text.
		return nil, fmt.Errorf("ledger: prepare submission: response hashingSchemeVersion is not %s", scheme)
	}
	res := &PreparedSubmission{Transaction: tx, HashingSchemeVersion: scheme}
	copy(res.Hash[:], hash)
	if len(out.CostEstimation) > 0 && string(out.CostEstimation) != "null" {
		res.CostEstimation = out.CostEstimation
	}
	return res, nil
}
