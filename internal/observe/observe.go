// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package observe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/partyid"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// MaxPages is the most pages one party's read may take. Unit: pages. A
// read still holding a next-page token after this many pages ends
// inconclusive. It exists so a participant that keeps returning tokens
// cannot hang the run. With PageSize it allows 6,400 updates per window,
// far more than one scenario step commits; lowering it can turn large
// but valid reads inconclusive.
// PageSize is the page size asked for on every request. Unit: updates
// per page. It is a request, not a promise: the participant may return
// fewer. Together with MaxPages it bounds the work of one read.
const MaxPages, PageSize = 64, 100

// Ledger is the narrow set of participant calls this package needs. One
// value acts as one Ledger API user, chosen by the bearer token it was
// dialed with (see Dialer). It is consumer-side: the method shapes are
// written to match the #61 JSON Ledger API client (not yet on main), so
// that client, or a thin adapter around it, can be passed in once it
// lands, while tests use an in-memory Fake (test double).
// This is the Adapter (backend interface) pattern: this package talks
// only to the interface, so it builds and is tested without a running
// participant.
//
// Every method takes a context that bounds the call. Errors may hold
// any text the participant sent; this package redacts bearer tokens
// before passing them on.
type Ledger interface {
	// CreateUser creates the Ledger API user userID with no rights and
	// primaryParty as its default party. It fails if the user exists.
	CreateUser(ctx context.Context, userID, primaryParty string) error
	// GrantReadAs grants userID one CanReadAs right per entry of
	// parties. A CanReadAs right lets the user read what that party can
	// see, and never lets it submit commands.
	GrantReadAs(ctx context.Context, userID string, parties []string) error
	// GetUpdatesPage reads one page of committed updates in the ledger
	// effects shape for req.Parties, within req's offset bounds. The
	// implementation must use a one-party wildcard filter and leave
	// created-event blobs off; this request type does not carry those
	// format fields.
	GetUpdatesPage(ctx context.Context, req UpdatesPageRequest) (*UpdatesPage, error)
	// ListUserRights returns every right userID holds, in the order the
	// participant sent them (issue #292 slice 3, C-12). A malformed
	// answer must be an error, never an empty list.
	ListUserRights(ctx context.Context, userID string) ([]Right, error)
}

// Dialer returns a Ledger that authenticates every call with
// bearerToken. The token is a credential: a Dialer must not log it or
// store it anywhere except the outgoing Authorization header. The #61
// adapter must refuse a bearer token over plain http:// to any
// non-loopback host (allowing https:// anywhere, and plain http:// only
// to loopback hosts such as localhost, 127.0.0.0/8, or ::1). The error
// result is non-nil when the token or transport is refused before any
// call is made.
type Dialer func(bearerToken string) (Ledger, error)

// UpdatesPageRequest selects one page of updates. Its fields, their
// order and their types are written to match the UpdatesPageRequest type
// in the #61 ledger client (not yet on main), so a value can convert to
// that type with a plain Go conversion once that client lands.
// An offset is a ledger position: an integer that grows with every
// committed update on this participant.
type UpdatesPageRequest struct {
	// Parties are the party IDs whose view is read, for example
	// ["Alice::1220ab"]. This package always sends exactly one, so each
	// read shows one party's view.
	Parties []string
	// BeginOffsetExclusive is the lower bound: only updates with a
	// larger offset are returned. Unit: ledger offset. It is the same on
	// every page of a read.
	BeginOffsetExclusive int64
	// EndOffsetInclusive is the upper bound: only updates at or below
	// it are returned. Unit: ledger offset. It is always set, because
	// without it the participant keeps handing out next-page tokens for
	// new updates and the read never ends.
	EndOffsetInclusive *int64
	// MaxPageSize caps the updates on one page. Unit: updates. This
	// package sends PageSize.
	MaxPageSize int32
	// PageToken is the NextPageToken of the previous page, or empty for
	// the first page.
	PageToken string
}

// UpdatesPage is one page of updates. Its fields, their order and their
// types are written to match the UpdatesPage type in the #61 ledger
// client (not yet on main), so a value can convert to that type with a
// plain Go conversion once that client lands.
type UpdatesPage struct {
	// Updates are the page's raw update objects in ascending offset
	// order, each an {"update": {<Kind>: {"value": ...}}} wrapper. May
	// be empty.
	Updates []json.RawMessage
	// LowestPageOffsetExclusive and HighestPageOffsetInclusive are the
	// page's lower and upper bounds as the participant reports them.
	// Unit: ledger offset.
	LowestPageOffsetExclusive, HighestPageOffsetInclusive int64
	// NextPageToken continues the read when non-empty; empty means this
	// is the last page. It is opaque server text.
	NextPageToken string
}

// Reason names why a read is inconclusive. Values are the two constants
// below; they are the reason text in JUnit and reports.
type Reason string

// IncompleteRead means the read did not provably cover the whole window:
// a request failed (including authorization), paging did not end, the
// pages did not join up, or an update fell outside the window.
const IncompleteRead Reason = "INCOMPLETE-READ"

// WrongPartyRead means an event's witness parties were not exactly the
// one party read, so the view is not that party's own.
const WrongPartyRead Reason = "WRONG-PARTY-READ"

// Cause says which SPEC section 5 rule 2 failure made a read
// inconclusive. It is the finer label under Reason: Reason says that the
// read cannot be trusted (and, for WrongPartyRead, that the view is not
// the party's own), Cause says how it failed. Each value is spelled
// exactly like the matching ReadStatus value of internal/evaluate, so a
// caller can turn a Cause into the evaluator's evidence with a plain
// conversion; a test in internal/evaluate fails if the two lists differ.
// The type is a string so reports can print it unchanged.
type Cause string

// The causes. Every inconclusive read has exactly one; there is no
// "unknown" value, because anything this package cannot name more
// precisely is CauseStreamError (the Fail closed pattern).
const (
	// CausePermissionDenied: the participant refused the reader's
	// rights (HTTP 403 or the error code PERMISSION_DENIED).
	CausePermissionDenied Cause = "permission_denied"
	// CauseUnauthenticated: the participant refused the reader's token
	// (HTTP 401 or the error code UNAUTHENTICATED).
	CauseUnauthenticated Cause = "unauthenticated"
	// CauseTimeout: a request did not finish in time (a deadline, a
	// client timeout, HTTP 408 or 504).
	CauseTimeout Cause = "timeout"
	// CauseStreamError: the read broke in any other way: a transport
	// failure, another error status, a malformed or out-of-window page,
	// pages that do not join up, a repeated page token, a witness set
	// that is not the party's own, or a window that was empty.
	CauseStreamError Cause = "stream_error"
	// CausePruned: data at the start of the window is gone (the error
	// code PARTICIPANT_PRUNED_DATA_ACCESSED, or a first page that
	// starts after the window's start).
	CausePruned Cause = "pruned"
	// CauseNotReachedAfter: the read ended, or was cut off at the page
	// cap, without provably reaching the window's end (rule 2 (d)).
	CauseNotReachedAfter Cause = "not_reached_after"
)

// Causes lists every Cause, in a fixed order. Tests use it to prove the
// list matches the evaluator's vocabulary and that every cause has a
// fault that produces it. The result is a fresh slice.
func Causes() []Cause {
	return []Cause{CausePermissionDenied, CauseUnauthenticated, CauseTimeout, CauseStreamError, CausePruned, CauseNotReachedAfter}
}

// InconclusiveError reports a read that cannot be trusted. Inconclusive
// is a failure, not a warning: the caller must record the scenario as
// inconclusive and never pass it. Test for it with errors.As. Its text
// never holds a bearer token.
type InconclusiveError struct {
	// Reason is why the read is inconclusive: IncompleteRead or
	// WrongPartyRead. Reports print it as the inconclusive reason.
	Reason Reason
	// Party is the party whose read failed, for example "Alice::1220ab".
	// Detail is a fixed sentence saying which check failed, followed by
	// the underlying error text when there is one. Both are redacted
	// and sanitized when the value is built, so a report can name the
	// party without parsing the message, and neither field holds a
	// bearer token or a control sequence.
	Party, Detail string
	// Cause is which rule 2 failure it was; see Cause. It is never
	// empty on an error this package returns: a failure with no better
	// label is CauseStreamError. The zero value is only possible in a
	// value built by hand, and consumers must treat it like
	// CauseStreamError.
	Cause Cause
}

// Error returns "observe: <reason> for party <party>: <detail>". Party
// and Detail are sanitized when the value is built; they are sanitized
// here as well so a value constructed by hand cannot inject a control
// sequence either.
func (e *InconclusiveError) Error() string {
	return fmt.Sprintf("observe: %s for party %s: %s", e.Reason, sanitize.String(e.Party), sanitize.String(e.Detail))
}

// Event is one create or exercise event that a party's read returned. An
// event is one node of a committed transaction: a contract being created
// ("CreatedEvent") or a choice being exercised on one ("ExercisedEvent").
// The zero value is not a real event. It is a plain value, safe to copy;
// copies share Body.
type Event struct {
	// UpdateID identifies the transaction that holds the event, as the
	// participant reports it. Format: opaque server text, never empty.
	UpdateID string
	// Offset is the event's ledger offset, always inside the window;
	// NodeID is its position in the transaction. Together they identify
	// the event, so reads of different parties can be paired.
	Offset, NodeID int64
	// Kind is "CreatedEvent" or "ExercisedEvent", the two event kinds in
	// the ledger effects shape.
	Kind string
	// Body is the event's raw JSON object as the participant sent it,
	// for example {"offset":5,"nodeId":0,"witnessParties":["Alice"],...}.
	// It is kept undecoded so later checks can read any field (template,
	// choice, arguments) without this package choosing which matter.
	Body json.RawMessage
}

// Projection is one party's complete view of a window: every event the
// party witnessed, in offset order. A projection with no events is a
// valid, complete result for a party that saw nothing; deciding whether
// an empty view is acceptable for a given check is the caller's job. The
// zero value is an empty projection for no party. It is safe to copy;
// copies share Events.
type Projection struct {
	// Party is the party read, for example "Alice::1220ab". UserID is
	// the read-only user the read ran as, for example
	// "cdx-run-<22 characters>-reader-0". It is kept so a report can say
	// which user saw what.
	Party, UserID string
	// Events are the party's events in the window, in the order the
	// participant returned them (ascending offset). Nil when the party
	// witnessed nothing.
	Events []Event
}

// Observer provisions one read-only user per scenario party and reads
// each party's view of a window of offsets. Use it in three steps: New,
// then Provision once with the scenario's parties, then Observe after
// each step with the offsets recorded around it. The zero value is not
// usable; call New. It is not safe for concurrent use, because Provision
// changes it.
//
// Tokens this Observer mints carry no "jti" (JWT ID) claim, so the same
// token can be presented again within its life of at most 5 minutes
// (connect always passes MaxTokenLifetime). Within a run, a token can
// be presented again until it expires. The per-run audience every token
// carries stops another run's participant from accepting it — the
// Planned sandbox wiring is to configure the participant to accept only
// that audience — and the package is to be used only against a loopback
// sandbox. This package does not check that the participant is on
// loopback. A unique jti is required before any use outside a loopback
// sandbox.
//
// Callers must never pass an Observer or *Observer to text/template,
// html/template, or any other printer that calls methods by name.
// {{.Minter.Secret}} on a *Observer calls Minter and then Secret, and
// writes a decimal byte list of the key (see the Minter type comment).
// An Observer value passed directly as the template's data does not
// call Minter, which has a pointer receiver, and the template stops
// with an error that does not include the key. An Observer in an
// addressable slot — a field of a pointer-to-struct, or a slice
// element — does call Minter, and {{.O.Minter.Secret}} writes the key.
// New returns a *Observer, which is the usual value.
type Observer struct {
	// minter signs every token this Observer uses, so all of them carry
	// the same per-run audience and verify under the same secret.
	minter *Minter
	// dial opens a Ledger for one bearer token. It is called once for
	// provisioning and once per party per Observe call.
	dial Dialer
	// readers holds one entry per provisioned party, in Provision order,
	// with Party and UserID set and Events nil. It is nil before a
	// successful Provision and is set once, so Observe can refuse to run
	// with no users and Provision can refuse to run twice.
	readers []Projection
}

// New returns an Observer with a fresh Minter (a new random secret and
// audience). Call it once per suite.
//
// dial opens a Ledger for a bearer token. Valid values: non-nil; nil
// is rejected here so New fails closed instead of panicking on the
// first call. Planned: a thin adapter around the JSON Ledger API
// client, once #61 lands. In tests it returns a Fake (test double).
//
// The first result is the Observer, nil on error.
//
// The error result is non-nil when dial is nil or when NewMinter fails
// because the system random source failed; the caller should stop.
func New(dial Dialer) (*Observer, error) {
	if dial == nil {
		return nil, errors.New("observe: dialer is required")
	}
	// m is the suite's minter; err is the random-source failure.
	m, err := NewMinter()
	if err != nil {
		return nil, err
	}
	return &Observer{minter: m, dial: dial}, nil
}

// Minter returns the Observer's Minter. It is for the Planned sandbox
// wiring only: that code reads Audience and Secret from it to configure
// the participant to accept exactly this Observer's tokens. Secret is
// the signing key, and a token signed with it for any subject is accepted
// by this run's participant, so a holder can act as any user there,
// including the administrator. Do not hand the result to scenario code, a
// log, or an error, and do not keep it past the sandbox setup.
//
// The result is the Observer's own Minter, never nil for an Observer made
// by New. Every call returns the same pointer; a Minter never changes
// after NewMinter, so sharing it is safe. A text/template or
// html/template that evaluates {{.Minter}} or {{.Minter.Secret}} on a
// *Observer reaches this method (see the Observer type comment).
func (o *Observer) Minter() *Minter { return o.minter }

// connect mints a fresh token for userID and dials it. A fresh token per
// connection keeps every token's life at 5 minutes from its first use.
//
// userID is the Ledger API user to act as. Valid values: non-empty.
//
// The first result is the Ledger, nil on error. The second result is the
// token, returned only so the caller can redact it from later errors;
// the caller must never log it. It is empty when minting failed.
//
// The error result is non-nil when minting fails (empty userID) or the
// dialer refuses the token. It is the raw error; the caller runs it
// through clean so the token is redacted once and the text is sanitized.
func (o *Observer) connect(userID string) (Ledger, string, error) {
	// tok is the bearer token; err is a mint failure.
	tok, err := o.minter.Mint(userID, MaxTokenLifetime)
	// l is the Ledger acting as userID; nil until the dial succeeds.
	var l Ledger
	if err == nil {
		l, err = o.dial(tok)
	}
	return l, tok, err
}

// Provision creates one new read-only user per party and grants each
// user CanReadAs for its own party only. A CanReadAs right lets a user
// read what one party can see and never lets it submit commands, so
// reading through these users can never change the ledger, and each
// user's view is exactly one party's view.
//
// The users are new and separate from the user that submits the
// scenario's commands and from any user that prepares transactions, so
// no read runs with more rights than one party's. Each user ID is the
// run audience followed by "-reader-" and the party's position, for
// example "cdx-run-<22 characters>-reader-0"; the random audience keeps
// IDs from colliding with users made by other runs on the same
// participant.
//
// ctx bounds every call; cancelling it stops provisioning with an error.
//
// adminUserID is the Ledger API user allowed to create users and grant
// rights, for example the participant's built-in administrator. A token
// for it is minted and used only for these calls.
//
// parties are the scenario's party IDs, for example
// ["Alice::1220ab", "Bob::1220cd"]. Valid values: at least one, none
// empty, none repeated. The slice is read, never changed.
//
// The error result is non-nil, and no call is made, when adminUserID is
// empty, parties is empty, has an empty or repeated entry, or Provision
// already succeeded on this Observer. Those are argument errors and do
// not unwrap to ErrLedger. It is also non-nil when the admin token is
// refused or any create or grant call fails. Those failures are passed
// through clean and unwrap to ErrLedger, so the admin token is redacted,
// the text is sanitized, and the raw error is not wrapped. After a
// failure the Observer holds no users, Observe refuses to run, and the
// run should stop: users created before the failure stay on the
// participant, so retrying with the same Observer fails.
func (o *Observer) Provision(ctx context.Context, adminUserID string, parties []string) error {
	// seen records the parties already checked ("" is pre-marked so an
	// empty party ID counts as a repeat); bad turns true on any breach.
	seen, bad := map[string]bool{"": true}, adminUserID == "" || len(parties) == 0 || o.readers != nil
	// p is one party ID from parties.
	for _, p := range parties {
		bad, seen[p] = bad || seen[p], true
	}
	if bad {
		return errors.New("observe: provision runs once, with a non-empty admin user, at least one party and no empty or repeated party")
	}
	// admin acts as adminUserID; tok is its token, kept for redaction;
	// err is the first failure, which stops the loop below.
	admin, tok, err := o.connect(adminUserID)
	// i is the position of the party being provisioned, from 0.
	for i := 0; err == nil && i < len(parties); i++ {
		// user is the new read-only user's ID for parties[i].
		user := fmt.Sprintf("%s-reader-%d", o.minter.Audience(), i)
		// The grant is made only after the create succeeds, and grants
		// exactly one party, parties[i:i+1], so no user can read as two.
		if err = admin.CreateUser(ctx, user, parties[i]); err == nil {
			err = admin.GrantReadAs(ctx, user, parties[i:i+1])
		}
		o.readers = append(o.readers, Projection{Party: parties[i], UserID: user})
	}
	if err != nil {
		o.readers = nil // fail closed: a partly provisioned Observer must not read
	}
	return clean(err, tok, ErrLedger)
}

// Observe reads every provisioned party's view of the window (before,
// after]: the updates whose offset is greater than before and at most
// after. Each party is read with a fresh token for its own read-only
// user. It stops at the first party whose read is inconclusive, because
// one untrusted view makes the whole observation untrusted.
//
// ctx bounds every request; cancelling it makes the current read
// inconclusive.
//
// before is the ledger end recorded just before the step being checked.
// Unit: ledger offset. Valid values: 0 or more.
//
// after is the ledger end recorded just after the step committed. Unit:
// ledger offset. Valid values: greater than before, because a committed
// step always moves the ledger end.
//
// The first result holds one Projection per party, in Provision order;
// nil on error.
//
// The error result is non-nil when Provision has not succeeded. Otherwise
// a non-nil error is an *InconclusiveError (test with errors.As): the
// window is empty or inverted, a token was refused, a request failed
// (including authorization failures), or a completeness or witness check
// failed (see collect). The token is redacted and the party and detail
// are sanitized before the InconclusiveError is built.
func (o *Observer) Observe(ctx context.Context, before, after int64) ([]Projection, error) {
	if o.readers == nil {
		return nil, errors.New("observe: Observe needs a successful Provision first")
	}
	// The rights guard (C-12) runs before every read of every window, so
	// a right granted to a reader after Provision is refused before the
	// read it would widen is made.
	if err := o.CheckRights(ctx); err != nil {
		return nil, err
	}
	// out collects the finished projections, one per party.
	out := make([]Projection, 0, len(o.readers))
	// r is one provisioned party and user; its Events are filled in on a
	// copy, so readers stays free of events.
	for _, r := range o.readers {
		// l is the Ledger acting as r.UserID; tok is its token, kept only
		// for redaction; err is a mint or dial failure.
		l, tok, err := o.connect(r.UserID)
		// reason and detail describe why the read is inconclusive; an
		// empty detail means the read succeeded. They start as the
		// dial-failure outcome and are replaced by collect's result when
		// the dial worked.
		reason, cause, detail := IncompleteRead, classify(err), "cannot open the read: "+fmt.Sprint(err)
		if err == nil {
			r.Events, reason, cause, detail = collect(ctx, l, r.Party, before, after)
		}
		if detail != "" {
			return nil, &InconclusiveError{Reason: reason, Party: sanitize.String(r.Party), Detail: clean(errors.New(detail), tok, nil).Error(), Cause: cause}
		}
		out = append(out, r)
	}
	return out, nil
}

// collect pages one party's view of (before, after] and checks that it
// is complete and is that party's own. The checks, each of which ends
// the read with the reason and cause shown, are:
//
//   - the window is not empty: after > before >= 0 (IncompleteRead,
//     CauseStreamError; no request is sent);
//   - every request succeeds (IncompleteRead; the cause is classify of
//     the error: CausePermissionDenied, CauseUnauthenticated,
//     CauseTimeout, CausePruned or CauseStreamError);
//   - the first page starts exactly at before, and each later page
//     starts exactly where the previous one ended, so no offsets are
//     skipped (IncompleteRead; a first page that starts after before is
//     CausePruned, every other mismatch is CauseStreamError);
//   - every update is a transaction or an offset checkpoint (a marker
//     the participant may send to show progress; it carries no events
//     and is skipped) (IncompleteRead, CauseStreamError);
//   - every event is a create or exercise event whose offset lies in
//     (before, after] (IncompleteRead, CauseStreamError);
//   - every event's witness parties are exactly [party] (WrongPartyRead,
//     CauseStreamError);
//   - the last page, the first with an empty next-page token, ends at or
//     after after (IncompleteRead, CauseNotReachedAfter);
//   - no next-page token repeats, including a token that comes back
//     unchanged (IncompleteRead, CauseStreamError), and the read ends
//     within MaxPages pages (IncompleteRead, CauseNotReachedAfter).
//
// The witness parties of an event are the requested parties that the
// participant says were told about ("witnessed") that event. Because
// each read asks for one party only, any other value means the read did
// not show that party's own view. These rules follow
// docs/adr/0009-choice-arg-visibility.md. Every request sets the end
// offset to after, because without an end offset the participant keeps
// handing out next-page tokens and the read never ends; the empty token
// is what ends it. This is the Fail closed pattern: anything unexpected
// makes the read inconclusive rather than producing a partial view.
// The fault-injection matrix in docs/design/m2-x5-not-visible-faults.md
// has one row for every check above.
//
// ctx bounds every request.
//
// l is the Ledger acting as party's read-only user.
//
// party is the party ID to read, for example "Alice::1220ab".
//
// before and after bound the window (before, after]. Unit: ledger
// offset; see Observe.
//
// The first result is the party's events in the order received; nil
// when the party witnessed nothing or the read failed.
//
// The second result is the inconclusive reason, empty on success.
//
// The third result is the inconclusive cause, empty on success.
//
// The fourth result is a fixed sentence naming the failed check, followed
// by the request error text when a request failed; empty on success. The
// caller redacts the token from it.
func collect(ctx context.Context, l Ledger, party string, before, after int64) ([]Event, Reason, Cause, string) {
	return collectWith(ctx, l, party, before, after, fullGuards)
}

// guards switches the rule 2 completeness checks of collectWith on or
// off. Production code always uses fullGuards; only tests build a value
// with one field false, to prove that the check is needed: with it off,
// the fault it catches must slip through (or be mislabelled). This is the
// same pattern as the evaluator's config. The page cap and the
// request-error check have no switch: the cap is the only loop bound
// (switching it off could hang), and a failed request has no page to
// accept.
type guards struct {
	// window: after > before >= 0.
	window bool
	// contiguity: the first page starts at before, each later page where
	// the previous one ended, and a page range is not inverted.
	contiguity bool
	// reachesAfter: the last page ends at or after after.
	reachesAfter bool
	// repeatedToken: no next-page token comes back twice.
	repeatedToken bool
}

// fullGuards is the production setting: every check on.
var fullGuards = guards{window: true, contiguity: true, reachesAfter: true, repeatedToken: true}

// collectWith is collect with explicit guards; see guards. The other
// parameters and results are collect's.
func collectWith(ctx context.Context, l Ledger, party string, before, after int64, g guards) ([]Event, Reason, Cause, string) {
	if g.window && (before < 0 || after <= before) {
		return nil, IncompleteRead, CauseStreamError, "the offset window is empty or inverted"
	}
	// req is the request for every page. Only PageToken changes between
	// pages, because the participant requires the same bounds and format
	// on every page of one read.
	req := UpdatesPageRequest{Parties: []string{party}, BeginOffsetExclusive: before, EndOffsetInclusive: &after, MaxPageSize: PageSize}
	// events collects the checked events from every page, in order.
	// seen holds every next-page token already used, to catch a
	// participant that sends the same token again (a loop).
	// prevHigh is the upper bound of the previous page (before, for the
	// first page). Unit: ledger offset. The next page must start there.
	events, seen, prevHigh := []Event(nil), map[string]bool{}, before
	// n counts the pages requested so far, from 0 to MaxPages-1.
	for n := 0; n < MaxPages; n++ {
		// pg is the page received; err is the request failure.
		pg, err := l.GetUpdatesPage(ctx, req)
		if err != nil {
			return nil, IncompleteRead, classify(err), "a page request failed: " + err.Error()
		}
		if pg == nil {
			return nil, IncompleteRead, CauseStreamError, "the participant sent no page"
		}
		if g.contiguity && (pg.LowestPageOffsetExclusive != prevHigh || pg.HighestPageOffsetInclusive < pg.LowestPageOffsetExclusive) {
			// A first page that starts after the window's start means
			// the offsets in between are no longer served: pruned.
			cause := CauseStreamError
			if n == 0 && pg.LowestPageOffsetExclusive > prevHigh && pg.HighestPageOffsetInclusive >= pg.LowestPageOffsetExclusive {
				cause = CausePruned
			}
			return nil, IncompleteRead, cause, "a page does not start where the window or the previous page ended"
		}
		// raw is one update object from the page.
		for _, raw := range pg.Updates {
			// wrap is the update decoded two levels deep:
			// {"update": {<Kind>: <body>}}, where Kind names the variant.
			var wrap map[string]map[string]json.RawMessage
			if json.Unmarshal(raw, &wrap) != nil || len(wrap) != 1 || len(wrap["update"]) != 1 {
				return nil, IncompleteRead, CauseStreamError, "an update is not a single-kind update object"
			} else if wrap["update"]["OffsetCheckpoint"] != nil {
				continue // a progress marker with no events
			}
			// tx is the transaction variant: {"value": {"updateId", "events"}}.
			// A missing "Transaction" key (another variant, such as a
			// reassignment that was not requested) leaves UpdateID empty.
			var tx struct {
				// Value is the transaction itself.
				Value struct {
					// UpdateID identifies the transaction; required.
					UpdateID string `json:"updateId"`
					// Events are the transaction's events, each
					// {<Kind>: <body>}.
					Events []map[string]json.RawMessage `json:"events"`
				} `json:"value"`
			}
			if json.Unmarshal(wrap["update"]["Transaction"], &tx) != nil || tx.Value.UpdateID == "" {
				return nil, IncompleteRead, CauseStreamError, "an update is neither a transaction nor an offset checkpoint"
			}
			// ev is one event wrapper, which must hold exactly one kind.
			for _, ev := range tx.Value.Events {
				if len(ev) != 1 {
					return nil, IncompleteRead, CauseStreamError, "an event is not a single-kind event object"
				}
				// kind is the event variant name; body is its JSON object.
				for kind, body := range ev {
					// e holds the event fields the checks need. Pointers
					// tell a missing field from a zero value.
					var e struct {
						// Offset is the event's ledger offset.
						Offset *int64 `json:"offset"`
						// NodeID is the event's position in its transaction.
						NodeID *int64 `json:"nodeId"`
						// Witnesses are the event's witness parties.
						Witnesses []string `json:"witnessParties"`
					}
					if (kind != "CreatedEvent" && kind != "ExercisedEvent") || json.Unmarshal(body, &e) != nil || e.Offset == nil || e.NodeID == nil || *e.Offset <= before || *e.Offset > after {
						return nil, IncompleteRead, CauseStreamError, "an event is not a create or exercise event inside the window"
					} else if len(e.Witnesses) == 1 && !partyid.Valid(e.Witnesses[0]) {
						// A witness that is not an acceptable Daml-LF party
						// identifier (internal/partyid) cannot be trusted even
						// if it equals the party read, so the read is
						// inconclusive rather than accepted.
						return nil, WrongPartyRead, CauseStreamError, "an event's witness party is not a valid party identifier"
					} else if len(e.Witnesses) != 1 || e.Witnesses[0] != party {
						return nil, WrongPartyRead, CauseStreamError, "an event's witness parties are not exactly the party read"
					}
					events = append(events, Event{tx.Value.UpdateID, *e.Offset, *e.NodeID, kind, body})
				}
			}
		}
		prevHigh = pg.HighestPageOffsetInclusive
		if pg.NextPageToken == "" && g.reachesAfter && prevHigh < after {
			return nil, IncompleteRead, CauseNotReachedAfter, "the last page ends before the window does"
		} else if pg.NextPageToken == "" {
			return events, "", "", ""
		} else if g.repeatedToken && seen[pg.NextPageToken] {
			return nil, IncompleteRead, CauseStreamError, "the participant repeated a page token"
		}
		seen[pg.NextPageToken], req.PageToken = true, pg.NextPageToken
	}
	return nil, IncompleteRead, CauseNotReachedAfter, "the read reached the page cap without a last page"
}

// classify maps the error of a failed ledger call to the Cause that the
// SPEC section 5 rule 2 branch it belongs to gives. The first match wins:
//
//   - a *ledger.StatusError with the code PERMISSION_DENIED or HTTP 403:
//     CausePermissionDenied;
//   - one with the code UNAUTHENTICATED or HTTP 401: CauseUnauthenticated;
//   - one with the code PARTICIPANT_PRUNED_DATA_ACCESSED: CausePruned
//     (the code is from the Canton error-code catalogue and is not yet
//     confirmed on the pinned sandbox; a wrong code only changes the
//     label, because every other code is CauseStreamError, which is
//     inconclusive too);
//   - one with HTTP 408 or 504: CauseTimeout;
//   - any other *ledger.StatusError: CauseStreamError;
//   - an error that matches context.DeadlineExceeded, or a net.Error
//     whose Timeout reports true (the HTTP client timeout):
//     CauseTimeout;
//   - anything else, including a cancelled context, a reset connection
//     and a refused dial: CauseStreamError.
//
// err is the raw error, before clean redacts it; classify reads only its
// type, numeric status and allowlisted code, never its text. A nil err
// is CauseStreamError, because classify is called only for a failure.
func classify(err error) Cause {
	// se is the ledger's HTTP status error, when err wraps one.
	var se *ledger.StatusError
	if errors.As(err, &se) {
		switch {
		case se.Code == "PERMISSION_DENIED" || se.Status == 403:
			return CausePermissionDenied
		case se.Code == "UNAUTHENTICATED" || se.Status == 401:
			return CauseUnauthenticated
		case se.Code == "PARTICIPANT_PRUNED_DATA_ACCESSED":
			return CausePruned
		case se.Status == 408 || se.Status == 504:
			return CauseTimeout
		}
		return CauseStreamError
	}
	// ne is a network error, when err wraps one.
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return CauseTimeout
	}
	return CauseStreamError
}

// ErrLedger is the observe-local sentinel for a failed ledger call
// during Provision (a refused dial, CreateUser, or GrantReadAs). Test
// for it with errors.Is. Its own text is a fixed phrase and holds no
// token or participant output; the cleaned message is in the wrapper.
var ErrLedger = errors.New("observe: ledger call failed")

// clean redacts tok from err, as sent and in the lower- and upper-case
// hex that fmt's %x and %X print, runs the text through sanitize.String,
// and returns a new error that does not wrap err. This is the Sanitize at
// the boundary pattern: untrusted text and bearer tokens never leave
// this package, including through errors.Is or errors.As unwrapping a
// *url.Error or similar. A non-nil sent is attached with %w so the
// caller can classify the failure (see ErrLedger) without seeing the
// raw text.
//
// err is the error to clean; nil is returned unchanged.
//
// tok is the bearer token to remove. Each of three forms of it is
// replaced by "[redacted]": the token exactly as handed to the Dialer,
// its unbroken lower-case hex (what fmt's %x prints), and its unbroken
// upper-case hex (what %X prints). A participant or HTTP layer may echo
// a request header as hex in its error, which is why the hex forms are
// covered. No other form is removed: mixed-case hex, hex with spaces or
// a 0x prefix (fmt's "% x" and "%#x"), a hex dump with offsets (such as
// hex.Dump), base64, a partial token, or a token split across lines. A
// quoted (%q) echo needs no extra form: a JWT holds only base64url
// characters (letters, digits, "-" and "_") and ".", so quoting leaves
// it intact and the as-sent form matches. When tok is empty, ReplaceAll
// is not called (an empty old string would insert "[redacted]" between
// every rune); the text is still sanitized.
//
// The result is nil when err is nil. Otherwise it is a new error with
// the cleaned text, wrapping sent when sent is non-nil.
//
// sent is an observe-local sentinel to wrap, or nil. It must not hold
// untrusted text; ErrLedger is the only sentinel this package passes.
func clean(err error, tok string, sent error) error {
	if err == nil {
		return nil
	}
	// msg is err's text, with every form of tok removed when there is a
	// token.
	msg := err.Error()
	if tok != "" {
		// form is one printing of tok: as sent, then %x and %X hex. The
		// raw form goes first; hex digits cannot recreate it.
		for _, form := range []string{tok, fmt.Sprintf("%x", tok), fmt.Sprintf("%X", tok)} {
			msg = strings.ReplaceAll(msg, form, "[redacted]")
		}
	}
	if sent == nil {
		return errors.New(sanitize.String(msg))
	}
	return fmt.Errorf("%s: %w", sanitize.String(msg), sent)
}

// Right is one Ledger API user right (see Ledger.ListUserRights). Kind
// is the variant name ("CanReadAs", "CanReadAsAnyParty", ...); Party is
// the party of a party-scoped right, else "".
type Right struct {
	// Kind is the right's variant name, exactly as the participant sent it.
	Kind string
	// Party is the party id of a party-scoped right; "" otherwise.
	Party string
}

// ReasonObserverRights is the reason code of a reader refused by the
// rights guard (SPEC section 4 and section 15 C-12; design note
// m2-test-runner-corpus.md D-5).
const ReasonObserverRights = "OBSERVER-RIGHTS"

// ErrObserverRights is matched (errors.Is) by every *RightsError.
var ErrObserverRights = errors.New("observe: " + ReasonObserverRights)

// RightsError is the C-12 refusal: a reader user whose rights are not
// exactly one CanReadAs right for its own party. It is a policy
// outcome (cdx test exit 5), never an inconclusive read, and no read is
// made with that user. Party is the reader's party id; Detail names the
// kind of breach and never quotes a right's party id or a token.
type RightsError struct {
	// Party is the party id whose reader was refused.
	Party string
	// Detail is a fixed phrase: "holds no right", "holds more than one
	// right", "holds <Kind>" or "reads as another party".
	Detail string
}

// Error returns "observe: OBSERVER-RIGHTS: reader of <party> <detail>".
func (e *RightsError) Error() string {
	return "observe: " + ReasonObserverRights + ": reader of " + e.Party + " " + e.Detail
}

// Is makes errors.Is(err, ErrObserverRights) true for a *RightsError.
func (e *RightsError) Is(target error) bool { return target == ErrObserverRights }

// ReaderUserID returns the reader user provisioned for party id party,
// or "" when there is none (before Provision, or an unknown party).
func (o *Observer) ReaderUserID(party string) string {
	for _, r := range o.readers {
		if r.Party == party {
			return r.UserID
		}
	}
	return ""
}

// CheckRights is the C-12 observer rights guard. For every provisioned
// reader, in Provision order, it lists the reader's own rights with the
// reader's own token (a user may list its own rights) and requires them
// to be exactly one right: CanReadAs for that reader's party. Any other
// shape (no right, two rights, CanReadAsAnyParty, CanActAs,
// ParticipantAdmin, or CanReadAs for another party) is a *RightsError.
// Spike A showed that a participant lets a CanReadAsAnyParty user read
// any party's projection, so this refusal cannot be left to the ledger.
//
// The error is non-nil before a successful Provision, on the first
// refused reader (*RightsError, errors.Is ErrObserverRights), or an
// *InconclusiveError (INCOMPLETE-READ, token redacted) when a reader's
// dial or rights listing fails.
func (o *Observer) CheckRights(ctx context.Context) error {
	if o.readers == nil {
		return errors.New("observe: CheckRights needs a successful Provision first")
	}
	for _, r := range o.readers {
		l, tok, err := o.connect(r.UserID)
		var rights []Right
		if err == nil {
			rights, err = l.ListUserRights(ctx, r.UserID)
		}
		if err != nil {
			// A reader whose rights cannot be listed is untrusted: the
			// read is inconclusive (rule 2), never a pass and never a
			// silent skip of the guard.
			return &InconclusiveError{Reason: IncompleteRead, Party: sanitize.String(r.Party), Detail: clean(errors.New("cannot list the reader's rights: "+fmt.Sprint(err)), tok, nil).Error(), Cause: classify(err)}
		}
		if detail := rightsBreach(rights, r.Party); detail != "" {
			return &RightsError{Party: r.Party, Detail: detail}
		}
	}
	return nil
}

// rightsBreach returns "" when rights is exactly [CanReadAs(party)],
// else the fixed phrase that RightsError.Detail carries.

func rightsBreach(rights []Right, party string) string {
	switch {
	case len(rights) == 0:
		return "holds no right"
	case len(rights) > 1:
		for _, x := range rights {
			if x.Kind != "CanReadAs" {
				return "holds " + safeKind(x.Kind)
			}
		}
		return "holds more than one right"
	case rights[0].Kind != "CanReadAs":
		return "holds " + safeKind(rights[0].Kind)
	case rights[0].Party != party:
		return "reads as another party"
	}
	return ""
}

// safeKind returns kind when it is a short ASCII identifier, else
// "an unknown right", so a participant's text is never echoed raw.

func safeKind(kind string) string {
	if kind == "" || len(kind) > 64 {
		return "an unknown right"
	}
	for _, c := range kind {
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return "an unknown right"
		}
	}
	return kind
}

// EmptyProjections returns one projection per provisioned party, with no
// events, after the same rights guard Observe runs before every read.
// It is used only when a non-submitting participant's ledger end did not
// advance, so the offset window (before, after] is empty and there is no
// update to request. The result is a complete read with no events, not a
// skipped read. A rights failure is returned and is never treated as empty.
func (o *Observer) EmptyProjections(ctx context.Context) ([]Projection, error) {
	if o.readers == nil {
		return nil, errors.New("observe: EmptyProjections needs a successful Provision first")
	}
	if err := o.CheckRights(ctx); err != nil {
		return nil, err
	}
	out := make([]Projection, 0, len(o.readers))
	for _, r := range o.readers {
		out = append(out, Projection{Party: r.Party, UserID: r.UserID})
	}
	return out, nil
}
