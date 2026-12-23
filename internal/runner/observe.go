// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// MaxDARBytes, MaxDARCount and MaxDARAggregateBytes are defined in
// internal/runmodel (net-free) and re-exported here with the same values;
// see the constants there for their meaning (M4 slice S3, M4S3-D10).
const (
	// MaxDARBytes is the largest DAR file RunWith reads; see [runmodel.MaxDARBytes].
	MaxDARBytes = runmodel.MaxDARBytes
	// MaxDARCount is the largest DAR count of a scenario; see [runmodel.MaxDARCount].
	MaxDARCount = runmodel.MaxDARCount
	// MaxDARAggregateBytes is the combined DAR cap; see [runmodel.MaxDARAggregateBytes].
	MaxDARAggregateBytes = runmodel.MaxDARAggregateBytes
)

// ErrTooManyDARs is returned by checkDeps when a scenario lists more
// than MaxDARCount paths in DARs, or more than MaxDARCount already-
// read archives in DARData. The count is checked before any upload
// or ledger call. The caller should list at most MaxDARCount
// archives.
var ErrTooManyDARs = errors.New("runner: too many DARs")

// ErrDARAggregateTooLarge is returned when the combined size of a
// scenario's DARs or DARData would exceed MaxDARAggregateBytes.
// For DARData the check runs in checkDeps before any upload. For
// path-based DARs it runs in uploadDARs after each file is read and
// before any of those files is uploaded, so an over-cap set cannot
// leave a partial package on the ledger. The error text carries no
// archive bytes.
var ErrDARAggregateTooLarge = errors.New("runner: DAR aggregate size exceeds the cap")

// wrongPartyReason is the inconclusive reason when the observer returns
// a projection for a party that was not provisioned, or a second one
// for the same party. It reuses the observe component's name for a read
// that is not the party's own view, though the check differs: that
// component checks each event's witness parties, and the runner checks
// which parties the projections are for.
const wrongPartyReason = "WRONG-PARTY-READ"

// DefaultRunTimeout bounds a whole RunWith call when Deps.Timeout is
// zero: 10 minutes. It is a conservative default, not a measured
// value: long enough for DAR upload and many steps on a local sandbox,
// short enough that a hung ledger fails CI instead of holding it open.
const DefaultRunTimeout = 10 * time.Minute

// DARUploader uploads one DAR to the ledger. *ledger.Client
// implements it.
type DARUploader interface {
	// UploadDAR sends the DAR bytes and returns once the ledger has
	// accepted or rejected the package.
	UploadDAR(ctx context.Context, dar []byte) error
}

// LedgerEnder reads the current ledger end offset. *ledger.Client
// implements it.
type LedgerEnder interface {
	// LedgerEnd returns the offset of the latest ledger update.
	LedgerEnd(ctx context.Context) (int64, error)
}

// errNegativeLedgerEnd is the error readLedgerEnd returns for a ledger
// end below zero. *ledger.Client already refuses a negative offset; this
// guards a LedgerEnder that does not. The text carries no number, because
// the offset is untrusted ledger data.
var errNegativeLedgerEnd = errors.New("runner: ledger-end: negative offset")

// errLedgerEndBackwards is the reason when the window's "after" end is
// below its "before" end. A window is only (before, after] when after >=
// before; a pair that runs backwards is a broken read, not a claim about
// the ledger. The text carries no numbers, for the same reason as above.
var errLedgerEndBackwards = errors.New("runner: ledger-end moved backwards")

// ledgerEndAssertionID is the id of the run-level assertion and the name
// of the run-level JUnit case that record a ledger-end read that failed
// or could not be used (issue #70 part 4, id accepted on #70). It is
// "run." plus a name so it can never equal a step id: selector.ValidStep
// does not allow a dot.
const ledgerEndAssertionID = "run.ledger-end"

// ledgerEndFallbackReason is the reason used when the failing error's
// text is blank after sanitizing, so a run-level inconclusive result
// never carries an empty message.
const ledgerEndFallbackReason = "ledger end unreadable"

// formatOffset writes a ledger offset as plain decimal text: no sign for
// a non-negative value, no padding, no hex. It is the only formatter for
// both PartyObservation.Offset and Meta.ReadInterval, so equal offsets
// give equal text, which is what lets artifact.Normalize give them one
// symbol.
//
// n is a ledger offset; callers pass only values readLedgerEnd accepted.
//
// The result is strconv.FormatInt(n, 10).
func formatOffset(n int64) string {
	return strconv.FormatInt(n, 10)
}

// readLedgerEnd reads the ledger end through end and refuses a negative
// offset, so every offset the runner keeps or publishes is usable.
//
// ctx is the run context, already bounded by the run timeout.
//
// end is Deps.End; callers read it only when Deps.Observer is set, which
// is when checkDeps has required a non-nil End.
//
// The first result is the offset (0 is a real offset on an empty
// ledger). The error result is end's error unchanged, or
// errNegativeLedgerEnd for a negative offset.
func readLedgerEnd(ctx context.Context, end LedgerEnder) (int64, error) {
	off, err := end.LedgerEnd(ctx)
	if err != nil {
		return 0, err
	}
	if off < 0 {
		return 0, errNegativeLedgerEnd
	}
	return off, nil
}

// readWindow collects the two ends of Meta.ReadInterval while RunWith
// walks the steps. The zero value means "nothing read yet".
type readWindow struct {
	// before is the ledger end read just before the first submitted step.
	before int64
	// after is the ledger end that closes the last step that ran.
	after int64
	// haveBefore and haveAfter say the matching end was read. Offset 0 is
	// legal, so a zero value cannot stand for "missing".
	haveBefore, haveAfter bool
}

// noteBefore records the pre-submit ledger end of one step. Only the
// first call sticks: the window starts at the first submitted step.
//
// off is a ledger end accepted by readLedgerEnd.
func (w *readWindow) noteBefore(off int64) {
	if !w.haveBefore {
		w.before, w.haveBefore = off, true
	}
}

// noteAfter records the ledger end that closed the step that ran last.
// A later call replaces an earlier one.
//
// off is a ledger end accepted by readLedgerEnd.
func (w *readWindow) noteAfter(off int64) {
	w.after, w.haveAfter = off, true
}

// assign publishes the window into meta.ReadInterval when both ends were
// read and after >= before. It does nothing when either end is missing.
//
// meta is &Report.Document.Meta.
//
// The error result is errLedgerEndBackwards when after < before; the
// field is then left nil. It is nil otherwise.
func (w *readWindow) assign(meta *artifact.Meta) error {
	if !w.haveBefore || !w.haveAfter {
		return nil
	}
	if w.after < w.before {
		return errLedgerEndBackwards
	}
	meta.ReadInterval = &artifact.ReadInterval{Before: formatOffset(w.before), After: formatOffset(w.after)}
	return nil
}

// appendSkippedSteps lists steps in rep.Document.Steps with status
// "skipped" and nothing else: no update id, observation, diff, JUnit
// case or assertion, because they did not run. Every stop path in
// RunWith uses it so the skipped shape cannot drift.
//
// rep is the report being built; it must be non-nil.
//
// steps are the steps after a stop, or from the step whose pre-submit
// ledger-end read failed.
func appendSkippedSteps(rep *Report, steps []Step) {
	for _, st := range steps {
		rep.Document.Steps = append(rep.Document.Steps, artifact.Step{ID: st.ID, Status: "skipped"})
	}
}

// appendLedgerEndFailure records a ledger-end read that failed or could
// not be used as one inconclusive JUnit case and one inconclusive
// assertion, both named ledgerEndAssertionID. The assertion is what makes
// cdx test exit 6: the command folds Document.Assertions, so a case with
// no assertion would let a run in which nothing ran exit 0.
//
// rep is the report being built; it must be non-nil.
//
// scenarioName is Scenario.Name, the classname of every case.
//
// err is the read failure; a nil err or blank text still produces
// ledgerEndFallbackReason, so the message is never empty. The text is
// sanitized and clipped like a step reason.
func appendLedgerEndFailure(rep *Report, scenarioName string, err error) {
	reason := ledgerEndFallbackReason
	if err != nil {
		reason = nonEmptyReason(clip(sanitize.String(err.Error())), ledgerEndFallbackReason)
	}
	rep.Suite.Cases = append(rep.Suite.Cases, junit.Case{
		Name:      ledgerEndAssertionID,
		Classname: scenarioName,
		Outcome:   exitcode.OutcomeInconclusive,
		Reason:    reason,
	})
	rep.Document.Assertions = append(rep.Document.Assertions, artifact.Assertion{
		ID:      ledgerEndAssertionID,
		Outcome: string(exitcode.OutcomeInconclusive),
		Reason:  reason,
	})
}

// TokenSource is the caller's source of ledger bearer tokens, the
// same source its ledger client authenticates with. RunWith never
// calls Token: a set TokenSource only tells the runner that auth is
// configured, so no token value passes through this package. An
// implementation that carries a token must redact itself under fmt,
// because callers that format Deps would otherwise print it.
type TokenSource interface {
	// Token returns a bearer token for one ledger request.
	Token(ctx context.Context) (string, error)
}

// Observer reads what each scenario party sees on the ledger, through
// per-party reader users. A caller adapts its observe component to
// this interface; the runner never calls the ledger for it directly.
type Observer interface {
	// Provision prepares reader users for parties, acting as the
	// admin user adminUserID. RunWith calls it once, after parties
	// are allocated and before the first step.
	Provision(ctx context.Context, adminUserID string, parties []string) error
	// Observe returns each party's events in the offset window
	// (before, after]. A read it cannot trust is an *InconclusiveError.
	Observe(ctx context.Context, before, after int64) ([]Projection, error)
}

// Projection is one party's events in one observe window.
type Projection struct {
	// Party is the ledger party id the events were read for.
	Party string
	// UserID is the reader user that performed the read.
	UserID string
	// Events are the party's events, in ledger order.
	Events []Event
}

// Event is one ledger event as one party saw it.
type Event struct {
	// UpdateID is the ledger update the event belongs to.
	UpdateID string
	// Offset is the ledger offset of the update.
	Offset int64
	// NodeID is the event's node id within the update.
	NodeID int64
	// Kind names the event type, for example "CreatedEvent".
	Kind string
	// Body is the event's JSON object as read from the ledger.
	Body json.RawMessage
}

// InconclusiveError reports a read the runner cannot trust, for
// example an incomplete page or a read for the wrong party. RunWith
// turns it into an inconclusive outcome and stops the run.
type InconclusiveError struct {
	// Reason is a short code such as "INCOMPLETE-READ".
	Reason string
	// Party is the ledger party id whose read was untrusted.
	Party string
	// Detail is free text explaining the reason.
	Detail string
	// Cause is the SPEC section 5 rule 2 failure behind Reason, spelled
	// as an evaluate.ReadStatus word ("permission_denied",
	// "unauthenticated", "timeout", "stream_error", "pruned",
	// "not_reached_after"), or "" when the observer did not say. It is
	// carried unchanged from observe.InconclusiveError.Cause by the
	// adapter in cmd/cdx/testobserve.go (issue #292), so the evaluator
	// can name the exact branch. It never changes the outcome: any
	// InconclusiveError is inconclusive whatever its Cause, and an empty
	// or unknown Cause is read as "stream_error" by
	// evaluate.PartyReadsFromObserve, never as a complete read. It is not
	// part of Error(), so the text of existing reports is unchanged.
	Cause string
}

// Error formats e as sanitized text so ledger-supplied detail cannot
// carry control sequences into logs.
//
// The result is "runner: inconclusive read <Reason> for <Party>: <Detail>".
func (e *InconclusiveError) Error() string {
	return sanitize.String(fmt.Sprintf("runner: inconclusive read %s for %q: %s", e.Reason, e.Party, e.Detail))
}

// checkDeps validates deps against sc before any ledger call (Fail
// closed pattern) and picks the acting user id for submits.
//
// sc is the scenario; its DARs and Parties decide which seams are needed.
//
// deps is the caller-supplied configuration.
//
// The first result is deps.ActingUserID when set, or
// ledger.DefaultUserID when no auth is configured; empty on error.
//
// The error result is non-nil for a typed-nil seam, DARData and DARs
// both set, DARs or DARData without an uploader, more than
// MaxDARCount DARs or DARData entries, a DARData set whose combined
// size exceeds MaxDARAggregateBytes, an empty admin
// user id, an Observer without End or parties, a negative Timeout,
// or an empty acting user while auth is configured.
func checkDeps(sc Scenario, deps Deps) (string, error) {
	// seam is each optional interface; a typed nil would panic on use.
	for _, seam := range []any{deps.Uploader, deps.End, deps.Observer, deps.Tokens} {
		if seam != nil && isTypedNil(seam) {
			return "", errors.New("runner: a Deps interface holds a nil pointer")
		}
	}
	switch {
	case len(sc.DARs) > 0 && len(sc.DARData) > 0:
		return "", errors.New("runner: DARData and DARs cannot both be set")
	case (len(sc.DARs) > 0 || len(sc.DARData) > 0) && deps.Uploader == nil:
		return "", errors.New("runner: a DAR uploader is required when DARs or DARData are set")
	}
	if err := checkDARLimits(sc); err != nil {
		return "", err
	}
	switch {
	case deps.AdminUserID == "":
		return "", errors.New("runner: an admin user id is required")
	case deps.Observer != nil && (deps.End == nil || len(sc.Parties) == 0):
		return "", errors.New("runner: observe needs a ledger end reader and parties")
	case deps.Timeout < 0:
		return "", errors.New("runner: timeout must not be negative")
	case deps.ActingUserID != "":
		return deps.ActingUserID, nil
	case authConfigured(deps):
		return "", errors.New("runner: an acting user id is required when auth is configured")
	}
	return ledger.DefaultUserID, nil
}

// authConfigured reports whether the run sends ledger credentials,
// so that no default acting user id may be assumed: true exactly when
// a token source is set. It only compares Deps.Tokens with nil and
// never calls it.
//
// d is the caller-supplied configuration.
//
// The result is d.Tokens != nil.
func authConfigured(d Deps) bool {
	return d.Tokens != nil
}

// checkDARLimits applies MaxDARCount and MaxDARAggregateBytes
// to sc. It is called from checkDeps after the both-set and
// uploader checks, so those existing errors keep their text.
// The count is checked for DARs and for DARData. The aggregate
// is checked here only for DARData, whose sizes are already in
// memory; path-based DARs are measured in uploadDARs after each
// read and before any upload.
//
// sc is the scenario whose DARs or DARData are bounded.
//
// The error result is ErrTooManyDARs, ErrDARAggregateTooLarge,
// or nil.
func checkDARLimits(sc Scenario) error {
	// n is the number of archives on the path that is set.
	// Unit: count of entries. Only one of DARs or DARData is
	// non-empty here: checkDeps already refused both.
	n := len(sc.DARs)
	if len(sc.DARData) > n {
		n = len(sc.DARData)
	}
	if n > MaxDARCount {
		return fmt.Errorf("%w: %d, cap %d", ErrTooManyDARs, n, MaxDARCount)
	}
	if len(sc.DARData) == 0 {
		return nil
	}
	// total is the running combined length of DARData entries.
	// Unit: bytes.
	var total int64
	// dar is each already-read archive; its length is added
	// only if it would stay within the cap.
	for _, dar := range sc.DARData {
		// size is this entry's length. Unit: bytes.
		size := int64(len(dar))
		if total+size > MaxDARAggregateBytes {
			return ErrDARAggregateTooLarge
		}
		total += size
	}
	return nil
}

// uploadDARs uploads the scenario's DARs, in order. When
// sc.DARData is non-empty it uploads those bytes and opens no path.
// Otherwise it reads each of sc.DARs from deps.Workspace through
// safeio.ReadFile and uploads it. checkDeps has already refused a
// scenario that sets both.
//
// ctx bounds each upload.
//
// sc supplies DARData, or the workspace-relative DAR paths.
//
// deps supplies Workspace and Uploader; checkDeps has checked them.
//
// The error result is non-nil when an upload fails, or, for paths,
// when a path is unsafe or unreadable or a file is empty or larger
// than MaxDARBytes, or when the combined size of the path-based
// DARs exceeds MaxDARAggregateBytes. An over-cap set is refused
// while reading, before any upload, so
// no partial package is left on the ledger. An upload failure for
// DARData names the entry by its position, not a path.
func uploadDARs(ctx context.Context, sc Scenario, deps Deps) error {
	// i is the entry's position; dar is its bytes.
	for i, dar := range sc.DARData {
		if err := deps.Uploader.UploadDAR(ctx, dar); err != nil {
			return fmt.Errorf("runner: DAR entry %d: %w", i, err)
		}
	}
	if len(sc.DARData) > 0 {
		return nil
	}
	// bufs holds every path-based archive in scenario order,
	// so the aggregate can be checked before the first upload.
	bufs := make([][]byte, 0, len(sc.DARs))
	// total is the running combined length of those archives.
	// Unit: bytes.
	var total int64
	// ref is each workspace-relative DAR path, in scenario order.
	for _, ref := range sc.DARs {
		// dar is the file's bytes; err is any read failure.
		dar, err := safeio.ReadFile(deps.Workspace, ref, MaxDARBytes)
		if err == nil && len(dar) == 0 {
			err = errors.New("file is empty")
		}
		if err == nil && total+int64(len(dar)) > MaxDARAggregateBytes {
			err = ErrDARAggregateTooLarge
		}
		if err != nil {
			return fmt.Errorf("runner: DAR %q: %w", clip(sanitize.String(ref)), err)
		}
		total += int64(len(dar))
		bufs = append(bufs, dar)
	}
	// i is the index of the archive being uploaded; dar is its bytes.
	for i, dar := range bufs {
		if err := deps.Uploader.UploadDAR(ctx, dar); err != nil {
			return fmt.Errorf("runner: DAR %q: %w", clip(sanitize.String(sc.DARs[i])), err)
		}
	}
	return nil
}

// observeStep reads the ledger end after a committed step and returns
// each party's events in (before, after] as Report v1 observations.
//
// ctx bounds the ledger end read and the observe call.
//
// deps supplies End and Observer; checkDeps has checked them.
//
// before is the ledger end read just before the step was submitted.
//
// ids are the party ids given to Provision; every projection must be
// for one of them, and for each at most once.
//
// The first result maps each projection's party to its decoded event
// bodies and the window end offset; nil on error. The second result is
// the projections as the Observer returned them, which RunWith passes
// to diffOf so the step's diff is built from every party's view; nil on
// error. The third result is the ledger end that closed the window, the
// same offset every PartyObservation carries; RunWith keeps it as the
// "after" end of Meta.ReadInterval so no second read is needed. It is 0,
// and must be ignored, whenever the error result is non-nil.
//
// The error result is any LedgerEnd (including a negative offset, see
// readLedgerEnd) or Observe error, including
// *InconclusiveError; an *InconclusiveError with wrongPartyReason for
// a projection whose party is not in ids or is repeated; or an event
// body that is not valid JSON.
func observeStep(ctx context.Context, deps Deps, before int64, ids []string) (*artifact.Observed, []Projection, int64, error) {
	// after is the ledger end that closes the window; err is any read failure.
	after, err := readLedgerEnd(ctx, deps.End)
	if err != nil {
		return nil, nil, 0, err
	}
	// projs is each party's events in the window.
	projs, err := deps.Observer.Observe(ctx, before, after)
	if err != nil {
		return nil, nil, 0, err
	}
	// obs collects one PartyObservation per projected party.
	obs := &artifact.Observed{ByParty: make(map[string]artifact.PartyObservation, len(projs))}
	// p is each party's projection.
	for _, p := range projs {
		// A projection for an unprovisioned or already-seen party is
		// untrusted, so it is never recorded or allowed to overwrite.
		if _, dup := obs.ByParty[p.Party]; dup || !slices.Contains(ids, p.Party) {
			return nil, nil, 0, &InconclusiveError{Reason: wrongPartyReason, Party: p.Party, Detail: "projection for an unprovisioned or repeated party"}
		}
		// po is p's decoded events and the window end offset.
		po := artifact.PartyObservation{Offset: formatOffset(after)}
		// ev is each event; its body is decoded so report caps count nodes.
		for _, ev := range p.Events {
			// body is ev.Body as a generic JSON value.
			var body any
			// err is a body that is not valid JSON.
			if err := json.Unmarshal(ev.Body, &body); err != nil {
				return nil, nil, 0, fmt.Errorf("runner: event body for %q: %w", sanitize.String(p.Party), err)
			}
			po.Events = append(po.Events, body)
		}
		obs.ByParty[p.Party] = po
	}
	return obs, projs, after, nil
}
