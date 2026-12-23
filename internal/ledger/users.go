// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
)

// userIDRe is the Ledger API user identifier rule from the Canton 3.7.4
// JSON Ledger API OpenAPI ("User.id"): 1 to 128 characters, each an
// ASCII letter or digit or one of @ ^ $ . ! ` - # + ' ~ _ | : ( ).
// Parity with what a Canton 3.7.4 participant actually accepts is
// unverified: this follows the OpenAPI text only and has not been
// checked against a participant.
// Example: "observer-alice". A Ledger API user is a named account on one
// participant node that holds rights such as "can read as party P".
// The set has no "/", "?", "%", or space, so a valid ID stays one path
// segment in "/v2/users/{user-id}/rights". It exists so a bad ID fails
// locally, before any request, instead of reaching the participant.
var userIDRe = regexp.MustCompile("^[A-Za-z0-9@^$.!`#+'~_|:()-]{1,128}$")

// checkUserID reports whether id is safe to send as a Ledger API user ID
// and to place in a URL path. It uses the Fail closed pattern: any ID
// outside the OpenAPI character or length rules, or equal to "." or
// "..", is rejected locally rather than sent in a URL path.
//
// id is the candidate user ID. Format and valid values: see userIDRe.
// The two dot segments "." and ".." also match userIDRe, but URL
// resolution would turn "/v2/users/../rights" into a different path, so
// they are refused here.
//
// The error result is nil when id is valid. Otherwise it is a fixed
// message that does not repeat id, because id comes from the caller and
// could hold anything. The caller should correct the ID.
func checkUserID(id string) error {
	if !userIDRe.MatchString(id) || id == "." || id == ".." {
		return fmt.Errorf("ledger: user id must be 1-128 characters of letters, digits or @^$.!`-#+'~_|:() and not \".\" or \"..\"")
	}
	return nil
}

// newUser is the "user" object of a create-user request and response
// (schema "User" in the Canton 3.7.4 JSON Ledger API OpenAPI). The zero
// value is not a valid request: ID must be set. It is a plain value,
// safe to copy.
type newUser struct {
	// ID is the Ledger API user ID. Format and valid values: see
	// userIDRe. Example: "observer-alice". The OpenAPI marks it required
	// in both the request and the response.
	ID string `json:"id"`
	// PrimaryParty is the party ID the user reads and acts as by default,
	// once it also holds a matching right. Format: a Canton party ID,
	// for example "Alice::1220ab". Valid values: any string; empty means
	// "no primary party" and the field is left out of the JSON, which
	// the OpenAPI allows. It exists because the OpenAPI says clients
	// SHOULD set it for every user.
	PrimaryParty string `json:"primaryParty,omitempty"`
}

// userEnvelope is the {"user": {...}} wrapper that both the
// create-user request ("CreateUserRequest") and its response
// ("CreateUserResponse") use. Sharing one type keeps the request and
// the check of the response in step. The zero value holds an empty
// user.
type userEnvelope struct {
	// User is the user being created, or the user the participant
	// stored; the OpenAPI marks it required in both directions.
	User newUser `json:"user"`
}

// CreateUser creates a Ledger API user (POST /v2/users) with no rights.
// Rights are granted in a separate call (see GrantReadAs), so a user
// never holds more than the caller grants it next. The request body is
// {"user":{"id":...,"primaryParty":...}}; "rights" is left out, which
// the OpenAPI allows ("Optional: can be empty").
//
// ctx bounds the request. Cancelling it, or its deadline passing, stops
// the request and returns an error that matches the context error with
// errors.Is.
//
// userID is the user to create. Format and valid values: see userIDRe.
// It is supplied by the caller at runtime; this package hardcodes no
// user IDs.
//
// primaryParty is the user's default party, for example "Alice::1220ab".
// Empty leaves the field out.
//
// The error result is nil when the participant answered 2xx with a JSON
// body whose "user.id" equals userID. It is non-nil, and no request is
// sent, when userID is invalid. It is non-nil after the request when the
// call fails in transport, the status is not 2xx (a status of 400 or
// higher is a *StatusError, found with errors.As; a 3xx is a plain error
// that interpolates only the numeric status; neither message quotes the
// body), the body is not JSON, or the returned "user.id" is missing or
// different. Any Authorization header value is redacted from the message.
// This call does not special-case a user that already exists; a non-2xx
// reply is an HTTP error, and a 2xx body is checked only for the user id.
//
// It is safe to call from several goroutines.
func (c *Client) CreateUser(ctx context.Context, userID, primaryParty string) error {
	// err is why userID was refused; nil means it is valid.
	if err := checkUserID(userID); err != nil {
		return err
	}
	// raw is the 2xx response body, at most 1 MiB (the transport cap).
	// err is the transport, status, or size failure, with any Authorization
	// value already removed; nil on success.
	raw, err := c.do(ctx, http.MethodPost, "/v2/users", userEnvelope{User: newUser{ID: userID, PrimaryParty: primaryParty}})
	if err != nil {
		return err
	}
	// out is the decoded response; only out.User.ID is checked.
	var out userEnvelope
	// err is the JSON decode failure, or nil when raw parsed.
	if err := json.Unmarshal(raw, &out); err != nil || out.User.ID != userID {
		return fmt.Errorf("ledger: create user: response is not valid JSON or its user id is missing or different from the request")
	}
	return nil
}

// GrantReadAs grants a user read-only rights, one CanReadAs right per
// party (POST /v2/users/{user-id}/rights). A CanReadAs right lets the
// user read the updates and contracts that party can see; it never lets
// the user submit commands as that party. These rights are meant for a
// read-only observation user, not for command submission.
//
// Each right is sent as {"kind":{"CanReadAs":{"value":{"party":"P"}}}},
// the JSON shape the Canton 3.7.4 OpenAPI gives for schema "Right". The
// nesting is the JSON encoding of a protobuf "oneof" (a field that
// holds exactly one of several variants): the variant name is the key,
// and its message sits under "value".
//
// ctx bounds the request; cancelling it returns an error that matches
// the context error with errors.Is.
//
// userID is the user that receives the rights. Format and valid values:
// see userIDRe. It is sent twice, as the path segment and as the body
// field "userId", because the OpenAPI requires both.
//
// parties lists the party IDs to grant CanReadAs for, for example
// ["Alice::1220ab"]. Valid values: at least one entry, and no entry may
// be empty. The slice is read, never changed.
//
// The error result is nil when the participant answered 2xx with a JSON
// object body. This call does not inspect "newlyGrantedRights"; a 2xx
// JSON object is enough for this call to succeed, whether or not the
// body lists the right as newly granted. The error is non-nil, and no
// request is sent, when userID is invalid or parties is empty or has an
// empty entry. It is non-nil after the request on a transport failure,
// a non-2xx status (a status of 400 or higher is a *StatusError, found
// with errors.As; a 3xx is a plain error that interpolates only the
// numeric status; neither message quotes the body), or a body that is
// not a JSON object. Any Authorization header value (see
// WithAuthorization) is redacted from the message.
//
// It is safe to call from several goroutines.
func (c *Client) GrantReadAs(ctx context.Context, userID string, parties []string) error {
	// err is why userID was refused; nil means it is valid.
	if err := checkUserID(userID); err != nil {
		return err
	}
	if len(parties) == 0 {
		return fmt.Errorf("ledger: grant read-as: at least one party is required")
	}
	// rights is the request's "rights" array: one CanReadAs entry per
	// party, in the order given. Length: len(parties).
	rights := make([]any, len(parties))
	// i is the position in parties and rights, from 0 to len(parties)-1.
	// party is the party ID at position i, for example "Alice::1220ab".
	for i, party := range parties {
		if party == "" {
			return fmt.Errorf("ledger: grant read-as: party %d is empty", i)
		}
		rights[i] = map[string]any{"kind": map[string]any{"CanReadAs": map[string]any{"value": map[string]string{"party": party}}}}
	}
	// raw is the 2xx response body.
	// err is the transport, status, or size failure, with any Authorization
	// value already removed; nil on success.
	raw, err := c.do(ctx, http.MethodPost, "/v2/users/"+userID+"/rights", map[string]any{"userId": userID, "rights": rights})
	if err != nil {
		return err
	}
	// out checks only that the body is a JSON object (a JSON null leaves
	// it nil, which is also refused); the newly granted rights it lists
	// are not needed by any caller yet.
	var out map[string]json.RawMessage
	// err is the JSON decode failure, or nil when raw parsed.
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return fmt.Errorf("ledger: grant read-as: response is not a JSON object")
	}
	return nil
}

// UserRight is one Ledger API user right as GET /v2/users/{id}/rights
// returns it (issue #292 slice 3, C-12 observer rights guard).
//
// Kind is the variant name of the protobuf "oneof" Right.kind, for
// example "CanReadAs", "CanActAs", "CanReadAsAnyParty" or
// "ParticipantAdmin". Party is the party of a party-scoped right
// (CanReadAs, CanActAs), empty for a right that names no party.
type UserRight struct {
	// Kind is the right's variant name, exactly as the participant sent it.
	Kind string
	// Party is the value.party field of the variant; "" when absent.
	Party string
}

// ListUserRights reads every right the user holds
// (GET /v2/users/{user-id}/rights). The response body is
// {"rights":[{"kind":{"<Variant>":{"value":{...}}}}, ...]}, the shape
// the Canton 3.7.4 JSON API returned in the M2 Spike A rights matrix.
//
// ctx bounds the request. userID is the user to read; see userIDRe.
//
// The first result lists the rights in the order sent; it is never nil
// on success (an empty list is a user with no rights). The error is
// non-nil, and no request is sent, for an invalid userID; after the
// request on a transport or status failure, a body that is not a JSON
// object with a "rights" array, or a right whose "kind" does not hold
// exactly one variant. A malformed answer is an error, never an empty
// list, so the rights guard that reads it fails closed.
func (c *Client) ListUserRights(ctx context.Context, userID string) ([]UserRight, error) {
	if err := checkUserID(userID); err != nil {
		return nil, err
	}
	raw, err := c.do(ctx, http.MethodGet, "/v2/users/"+userID+"/rights", nil)
	if err != nil {
		return nil, err
	}
	// out is the decoded body; Rights is a pointer so a missing or null
	// "rights" key is told apart from an empty list.
	var out struct {
		Rights *[]struct {
			Kind map[string]struct {
				Value struct {
					Party string `json:"party"`
				} `json:"value"`
			} `json:"kind"`
		} `json:"rights"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Rights == nil {
		return nil, fmt.Errorf("ledger: list user rights: response is not a JSON object with a rights list")
	}
	rights := make([]UserRight, 0, len(*out.Rights))
	for i, r := range *out.Rights {
		if len(r.Kind) != 1 {
			return nil, fmt.Errorf("ledger: list user rights: right %d does not hold exactly one kind", i)
		}
		for kind, v := range r.Kind {
			rights = append(rights, UserRight{Kind: kind, Party: v.Value.Party})
		}
	}
	return rights, nil
}

// GrantReadAsAnyParty grants a user the CanReadAsAnyParty right
// (POST /v2/users/{user-id}/rights). It exists ONLY for the C-12 corpus
// fault injection (cdx test --plant-any-party-reader): it plants the
// over-broad reader that the observer rights guard must refuse. No
// production path calls it. The error result follows GrantReadAs.
func (c *Client) GrantReadAsAnyParty(ctx context.Context, userID string) error {
	if err := checkUserID(userID); err != nil {
		return err
	}
	right := map[string]any{"kind": map[string]any{"CanReadAsAnyParty": map[string]any{"value": map[string]any{}}}}
	raw, err := c.do(ctx, http.MethodPost, "/v2/users/"+userID+"/rights", map[string]any{"userId": userID, "rights": []any{right}})
	if err != nil {
		return err
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return fmt.Errorf("ledger: grant read-as-any-party: response is not a JSON object")
	}
	return nil
}
