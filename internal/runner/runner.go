// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/parties"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// maxReason is the cap, in bytes, on a StepOutcome.Reason (and the
// JUnit failure message copied from it). Longer ledger or
// substitution errors are cut and given a Unicode ellipsis so a
// verbose error cannot inflate the report. HTTP error bodies are
// not included in those errors: internal/ledger reports only
// status, a sanitised Content-Type, length, a sha256 prefix, and
// an allowlisted JSON code.
const maxReason = 256

// unexpectedCommitReason is the diagnostic placed on both junit.Case
// and artifact.Assertion when a step marked Fails commits on the
// ledger instead of failing. It exists so an unexpected commit never
// produces an empty failure message, because SubmitAndWait returns no
// error text when a transaction succeeds; changing or emptying it
// breaks test and CI diagnostics.
const unexpectedCommitReason = "expected failure, but step committed"

// Ledger is the subset of the JSON API v2 client the runner needs.
// *ledger.Client implements it, as does the in-memory Fake used in
// tests. A nil or typed-nil Ledger is rejected by Run and RunWith
// (via checkLedger) before any work starts.
// AllocateParty is used as parties.Allocator; SubmitAndWait is used
// for every create and exercise.
type Ledger interface {
	// AllocateParty creates a ledger party whose identifier is
	// derived from hint. The runner never retries a failed allocate.
	AllocateParty(ctx context.Context, hint string) (string, error)
	// SubmitAndWait submits one command and waits for the transaction
	// or a definite rejection. A returned error marks Committed false.
	// It is evaluated against Step.Fails only when isRejection finds a
	// ledger rejection in it. On a step marked Fails, an error that
	// isHardAnswer reads as a hard-failure answer fails the step; any
	// other error, or any error once the run context is done, makes the
	// step inconclusive. Either way the run stops.
	// The error text becomes the step's reason in the report, and a
	// transport error's text includes the request URL, so callers must
	// not put tokens or other secrets in the ledger base URL.
	SubmitAndWait(ctx context.Context, req ledger.SubmitRequest) (*ledger.Update, error)
}

// ledgerAnswer matches the whole error text *ledger.Client returns for
// an HTTP answer of 400 or more: "ledger: POST <path>: HTTP <status>:
// body ...; code=<CODE>", where "; code=" is present only when the
// answer body decoded as a JSON ledger error with an allowlisted code.
// It is anchored at both ends, so a wrapped or quoted text never
// matches. Only isHardAnswer uses it; isRejection reads the typed
// *ledger.StatusError instead. TestHardFailAnswersFromLedgerClient
// pins it against the real client, so a wording change fails that test.
var ledgerAnswer = regexp.MustCompile(`^ledger: POST \S+: HTTP (\d{3}): body .*; code=([A-Z][A-Z0-9_]*)$`)

// rejectionStatus lists the HTTP statuses whose answer, with a code in
// rejectionCode, counts as a ledger rejection. Any other status never
// does: a 404, 429, or 5xx is inconclusive, and on a step marked Fails
// a 3xx, 401, or 403 is a hard failure (see hardAnswer).
var rejectionStatus = map[string]bool{"400": true, "409": true}

// rejectionCode lists the Canton error codes that, on a 400 or 409,
// mean the ledger evaluated the command and rejected it: Daml
// authorization, contention (locked contracts), Daml interpretation,
// contract-key, and inactive contract errors. Any other code is
// inconclusive, such as DUPLICATE_COMMAND, LEDGER_TIME_OUTSIDE_BOUNDS,
// INVALID_TOKEN, the request-format codes (INVALID_ARGUMENT,
// INVALID_FIELD, MISSING_FIELD, COMMAND_PREPROCESSING_FAILED, and
// DAML_INTERPRETER_INVALID_ARGUMENT), and unknown codes, except the
// auth codes in hardCode.
var rejectionCode = map[string]bool{
	"DAML_AUTHORIZATION_ERROR":       true,
	"LOCAL_VERDICT_LOCKED_CONTRACTS": true,
	"DAML_INTERPRETATION_ERROR":      true,
	"UNHANDLED_EXCEPTION":            true,
	"INTERPRETATION_USER_ERROR":      true,
	"TEMPLATE_PRECONDITION_VIOLATED": true,
	"DUPLICATE_CONTRACT_KEY":         true,
	"INCONSISTENT_CONTRACT_KEY":      true,
	"CONTRACT_NOT_ACTIVE":            true,
}

// hardAnswer matches the whole client error text for an answer that is
// a hard failure on a step marked Fails: a 3xx (the client reports
// only "HTTP <status>"), a 401 or 403 whatever its body, or a 2xx
// whose body the client could not decode or that had no update id.
var hardAnswer = regexp.MustCompile(`^ledger: (?:POST \S+: HTTP (?:3\d\d|40[13]: body .*)|decode update: .*|response missing updateId)$`)

// hardCode lists the auth codes that are a hard failure on a step
// marked Fails even on a 400 or 409, so an auth or config problem is
// never hidden as inconclusive.
var hardCode = map[string]bool{"UNAUTHENTICATED": true, "PERMISSION_DENIED": true}

// hardFailPrefix starts the reason of a step marked Fails that ended
// on a hard-failure answer, so it reads differently from an
// inconclusive reason.
const hardFailPrefix = "hard failure: "

// Scenario, Step, Create and Exercise are defined in internal/runmodel
// (a net-free package, so the MCP server can describe scenarios without
// linking this package's ledger client) and re-exported here as type
// aliases: they are the identical types, and their documentation lives
// there (M4 slice S3, decision M4S3-D10).
type (
	// Scenario is an in-memory list of steps; see [runmodel.Scenario].
	Scenario = runmodel.Scenario
	// Step is one create or one exercise; see [runmodel.Step].
	Step = runmodel.Step
	// Create is a template create; see [runmodel.Create].
	Create = runmodel.Create
	// Exercise is a choice exercise; see [runmodel.Exercise].
	Exercise = runmodel.Exercise
)

// StepOutcome is the commit-or-rejection record for one step. A
// rejected submit, a substitution error, or a failure to store
// events after SubmitAndWait sets Committed to false and fills
// Reason. Committed stays true when SubmitAndWait returned an
// update and the events were stored, even if Step.Fails expected
// a failure.
type StepOutcome struct {
	// ID copies Step.ID so the report can be read without the Scenario.
	ID string
	// Committed is true only when SubmitAndWait returned an update
	// and the created events / result were stored.
	Committed bool
	// UpdateID is the ledger update id on a committed step.
	UpdateID string
	// Reason is a sanitized, then clipped, error when Committed is false.
	Reason string
	// interrupted is true when the submit failed without being read as
	// a ledger rejection or, on a step marked Fails, a hard-failure
	// answer (for example a context deadline or cancellation, a
	// transport error, a 404, 429, or 5xx, an inconclusive code, or an
	// answer cut off mid-body), so the step's outcome is unknown.
	interrupted bool
	// events is the committed update's events array from the submit
	// response (the acting parties' LEDGER_EFFECTS view), kept so
	// RunWith can build the step's diff with diffOf together with the
	// observed projections. Nil for a step that did not commit.
	events json.RawMessage
	// rejected is true when isRejection read the submit error as a
	// ledger rejection; only then can the step satisfy Step.Fails.
	rejected bool
	// rejectCode is the Canton error code of a rejection, else "".
	rejectCode string
	// prep is the Preparer's answer for this step (M3 S10, issue #313),
	// or nil when no Preparer is set or the step failed before its
	// submit request could be built.
	prep *PrepareResult
}

// StepRecord is what the run learned about one executed step, kept for
// the assertion evaluator in cmd/cdx (testevaluate.go, issue #292 slice
// 2). It is the raw material of an evaluate.StepEvidence: the runner
// itself decides nothing from it. Steps that did not run have no record.
type StepRecord struct {
	// ID is the scenario step id.
	ID string
	// Committed is true when the step committed (StepOutcome.Committed).
	Committed bool
	// UpdateID is the committed update id, or "".
	UpdateID string
	// Rejected is true when isRejection read the submit error as a
	// ledger rejection (the ledger evaluated and refused the command).
	Rejected bool
	// RejectCode is, for a rejected step, the Canton error code of the
	// answer (ledger.StatusError.Code), else "".
	RejectCode string
	// Events is the committed update's events array from the submit
	// response: the acting parties' LEDGER_EFFECTS view. Nil when the
	// step did not commit.
	Events json.RawMessage
	// Projections is every party's observed view of the step's window
	// (nil without an Observer, or when the read was inconclusive).
	Projections []Projection
	// ObserveErr is the *InconclusiveError of an untrusted read, else nil.
	ObserveErr error
	// Prepare is the Preparer's answer for this step (M3 S10, issue
	// #313): the decoded prepared transaction of the step's exact
	// command, made right before its submit. Nil when Deps.Preparer is
	// nil (cdx dry-run's setup steps, unit tests) or when the step failed
	// before its submit request could be built. cmd/cdx builds the step's
	// steps[].derived and the evaluator's derived view from it
	// (docs/design/m3-s10-steps-derived.md).
	Prepare *PrepareResult
}

// Preparer is the optional per-step prepare seam of M3 S10 (issue #313,
// design note docs/design/m3-s10-steps-derived.md section 1). RunWith
// calls Prepare once per step, right before SubmitAndWait, with the very
// same ledger.SubmitRequest value the step then submits (same command id,
// act-as parties, encoded command and disclosed contracts), so the
// prepared tree is the transaction the submit is about to commit.
// Prepare must not change req (its slices are shared with the submit) and
// must never commit, execute or submit anything.
//
// The production implementation is cmd/cdx sandboxPreparer, which uses
// internal/dryrun: ledger-end reads before and after the prepare call,
// the closed rejection list, and the fail-closed decoder.
type Preparer interface {
	// Prepare prepares req without committing it. The PrepareResult says
	// what the participant answered. A non-nil error is fatal: RunWith
	// stops before the step is submitted and returns the error (cdx test
	// exits 2). The production Preparer returns an error only when the
	// ledger end moved across the prepare call (it wraps
	// ErrPrepareMovedLedger); every other failure is a PrepareResult with
	// Unavailable set, which makes the step's derived view unavailable
	// (inconclusive), never a pass.
	Prepare(ctx context.Context, req ledger.SubmitRequest) (PrepareResult, error)
}

// PrepareResult is the participant's answer to one step's prepare. At
// most one of Tree, Rejected and Unavailable is set.
type PrepareResult struct {
	// Tree is the decoded, validated prepared transaction
	// (internal/prepared, "decoded, hash not verified"); nil otherwise.
	Tree *prepared.Tree
	// Rejected is true when the participant interpreted the command and
	// refused it (a ledger decision, dryrun.IsRejection).
	Rejected bool
	// Unavailable is a short sanitized reason when the prepare failed
	// without a ledger decision, or its answer did not decode; else "".
	Unavailable string
}

// ErrPrepareMovedLedger is wrapped by a Preparer error when the ledger
// end read right after a prepare call differs from the one read right
// before it. A prepare must never commit (issue #313 acceptance), so the
// run stops at once, before the step is submitted, and no report is
// produced.
var ErrPrepareMovedLedger = errors.New("runner: the ledger end moved across a prepare call; nothing more was submitted")

// Report is the run result, holding raw step outcomes, a JUnit suite
// (classname = scenario name, name = step id, PreserveOrder set), and
// the Report v1 document.
type Report struct {
	// Steps is one entry per executed step, in execution order.
	// Steps after an unexpected outcome are not included.
	Steps []StepOutcome
	// Suite is the JUnit view of Steps, with PreserveOrder set.
	Suite junit.Suite
	// Records holds one StepRecord per executed step, in execution order
	// (the same steps as Steps). It is not written to any report.
	Records []StepRecord
	// Document is the structured Report v1 record (schema "cdx.report.v1",
	// sensitivity "cross-party", allocated party map, executed steps,
	// and fails assertions) encoded by WriteReport.
	Document artifact.Report
}

// WriteReport encodes r.Document as deterministic Report v1 JSON to w
// via artifact.Write. It uses the Fail closed pattern: a nil Report
// receiver or a nil w returns an error before touching artifact.Write
// so a caller bug cannot panic.
//
// r is the run result whose Document field holds the populated Report v1
// payload; must be non-nil.
//
// w is the destination io.Writer receiving indented JSON ending with a
// newline; must be non-nil.
//
// The error result is non-nil when r or w is nil, or when
// artifact.Write rejects the report size/fields or fails to write.
func (r *Report) WriteReport(w io.Writer) error {
	if r == nil {
		return fmt.Errorf("runner: report is required")
	}
	if w == nil {
		return fmt.Errorf("runner: writer is required")
	}
	return artifact.Write(w, r.Document)
}

// Deps carries optional caller-supplied configuration for RunWith. The
// zero value fills Report v1 metadata with default sandbox settings
// (Backend "sandbox", Tier "T2" (the live observed-evidence tier), and
// EvidenceClass "observed" (ledger-observed, not model-derived)) and
// leaves optional fields unset. It is safe to copy: Meta holds only
// strings and pointers to read-only metadata structs, the seams
// (Uploader, End, Observer, Tokens) are interface values the caller
// owns (RunWith calls the first three and never calls Tokens), and the
// rest are strings and a Duration.
type Deps struct {
	// Meta overrides Report v1 header fields on Document.Meta. Any
	// empty Backend, Tier, EvidenceClass, or ClaimsScope receives its
	// default; a supplied ReadInterval is always cleared to nil here
	// because only the runner knows the offsets: with an Observer it
	// publishes the (before, after] window it read itself.
	Meta artifact.Meta
	// Workspace is the directory Scenario.DARs are relative to.
	Workspace string
	// Uploader uploads Scenario.DARData or Scenario.DARs; required when either is set.
	Uploader DARUploader
	// End reads ledger end offsets around each step; required with Observer.
	End LedgerEnder
	// Observer, when set, is provisioned once and reads each committed
	// step's events per party into Document.Steps[i].Observed.
	Observer Observer
	// AdminUserID is the admin user for the run; Observer.Provision
	// acts as it. It is always required; there is no default.
	AdminUserID string
	// ActingUserID is Commands.userId on every submit. When empty it
	// defaults to ledger.DefaultUserID, but only if Tokens is nil; with
	// a token source set an empty value fails closed.
	ActingUserID string
	// Tokens, when set, is the token source the caller's ledger client
	// authenticates with; a set source means auth is configured. RunWith
	// never calls it and never formats Deps. Deps has no Format method,
	// so callers must not format Deps either: a value-typed TokenSource
	// that carries a token prints it under %v, %+v, %s, and %#v.
	Tokens TokenSource
	// Participants supplies per-participant seams when Scenario.Participants
	// is non-empty, keyed by Participant.Name. Nil for single-participant runs.
	Participants map[string]ParticipantDeps
	// Timeout bounds the whole run. Zero means DefaultRunTimeout;
	// negative values are rejected.
	Timeout time.Duration
	// Preparer, when set, prepares every step's exact submit request
	// right before it is submitted (M3 S10, issue #313); the answer is
	// kept on StepRecord.Prepare. cdx test and cdx matrix always set it;
	// cdx dry-run's setup run does not.
	Preparer Preparer
}

// Run allocates parties, walks sc.Steps with Deps holding only
// adminUserID, and returns a Report holding step outcomes, JUnit
// cases, and the Report v1 document. It is for callers that need no
// other Deps; see RunWith for parameter and result details.
//
// ctx bounds ledger calls for party allocation and step submission.
//
// led is the Ledger implementation used for allocation and submission;
// nil or typed-nil values fail closed before any scenario work.
//
// sc is the in-memory Scenario to validate and execute.
//
// adminUserID becomes Deps.AdminUserID; an empty value fails closed.
//
// The first result is the populated Report, or nil when validation,
// party allocation, or internal state recording fails.
//
// The error result is non-nil on nil/invalid inputs, allocation errors,
// or internal runner bugs; step rejections are recorded inside Report.
func Run(ctx context.Context, led Ledger, sc Scenario, adminUserID string) (*Report, error) {
	return RunWith(ctx, led, sc, Deps{AdminUserID: adminUserID})
}

// RunWith validates sc and deps, uploads sc.DARData or sc.DARs, allocates
// sc.Parties, and provisions deps.Observer. It then walks sc.Steps,
// evaluates each step's Fails expectation, observes committed steps,
// and fills both Suite and Document. An expected failure passes, and
// the run continues. The run stops after an expectation mismatch
// (shouldStopAfterStep), a hard failure (a substitution or selector
// error, unparseable events, or, on a step marked Fails, a
// hard-failure answer (see isHardAnswer)), a step ended by any other
// submit error that is not a ledger rejection (recorded as
// inconclusive, never as an expected failure), or an inconclusive
// read. The steps after a stop are listed in Document.Steps as
// "skipped". The ledger commandId is
// <runID>-<stepID>. With an Observer, Document.Meta.ReadInterval is the
// ledger offset window (before, after] from the ledger end before the
// first submitted step to the ledger end after the last step that ran;
// see finishReadWindow.
//
// ctx is wrapped with the run timeout (deps.Timeout, or
// DefaultRunTimeout when zero) and passed to every seam and ledger
// call; cancellation fails an allocation directly, and a submit it
// ends is recorded as an inconclusive step.
//
// led is the Ledger interface used to allocate parties and submit
// commands; nil or typed-nil values are rejected by checkLedger before
// touching sc.
//
// sc is the in-memory Scenario to run. Must pass checkScenario.
//
// deps provides optional RunWith configuration: Deps.Meta overrides
// for Document.Meta and the DAR, observe, user id, and timeout settings
// that checkDeps validates before any ledger call.
//
// The first result is the assembled *Report when allocation succeeds
// and no internal store error occurs; nil on returned error.
//
// The error result is non-nil when led is nil/typed-nil, sc fails
// checkScenario, deps fails checkDeps, a DAR read or upload fails,
// NewRun, AllocateParty, or Provision fails, a LedgerEnd read after a
// committed step fails, Observe fails other than inconclusively, or
// store.Put rejects a duplicate/invalid step id. A ledger-end read that
// fails before a step is submitted, or the trailing read, is not an error
// result: the report is returned with the run-level "run.ledger-end"
// inconclusive case and assertion (see ledgerEndAssertionID).
func RunWith(ctx context.Context, led Ledger, sc Scenario, deps Deps) (*Report, error) {
	if len(sc.Participants) > 0 {
		return runMultiParticipant(ctx, sc, deps)
	}
	// err holds validation or ledger setup failures returned to the caller.
	if err := checkLedger(led); err != nil {
		return nil, err
	}
	// err is the checkScenario validation failure, if any.
	if err := checkScenario(sc); err != nil {
		return nil, err
	}
	// userID is Commands.userId for every submit; err is a Deps check failure.
	userID, err := checkDeps(sc, deps)
	if err != nil {
		return nil, err
	}
	// timeout is the run bound; zero selects DefaultRunTimeout.
	timeout := deps.Timeout
	if timeout == 0 {
		timeout = DefaultRunTimeout
	}
	// cancel releases the run deadline's timer when RunWith returns.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// err is the first DAR read or upload failure, if any.
	if err := uploadDARs(ctx, sc, deps); err != nil {
		return nil, err
	}
	// run holds the unique 32-hex run identifier shared by commandIds.
	// err captures random-source failure from parties.NewRun.
	run, err := parties.NewRun()
	if err != nil {
		return nil, err
	}
	// pmap maps symbolic scenario party names to allocated ledger ids.
	pmap := parties.NewMap()
	// docParties mirrors pmap for Report.Document.Parties so
	// artifact.Normalize can symbolize per-run ledger party ids.
	docParties := make(map[string]string, len(sc.Parties))
	// ids lists allocated ledger party ids in sc.Parties order for Provision.
	ids := make([]string, 0, len(sc.Parties))
	// name is each declared symbolic party name in sc.Parties order.
	for _, name := range sc.Parties {
		// pid is the ledger-assigned party id returned by AllocateParty.
		// err captures any party-allocation or duplicate-name failure.
		pid, err := parties.Allocate(ctx, led, run, pmap, name)
		if err != nil {
			return nil, err
		}
		docParties[name] = pid
		ids = append(ids, pid)
	}
	if deps.Observer != nil {
		// err is the Provision failure; a failed Provision leaves the
		// Observer unusable, so the run stops.
		if err := deps.Observer.Provision(ctx, deps.AdminUserID, ids); err != nil {
			return nil, err
		}
	}
	// store retains created contracts and exercise results across steps.
	store := selector.NewStore()
	// rep accumulates StepOutcomes, JUnit cases, and the Report v1 doc.
	rep := &Report{
		Suite: junit.Suite{Name: sc.Name, PreserveOrder: true},
		Document: artifact.Report{
			Schema:      artifact.SchemaV1,
			Sensitivity: artifact.SensitivityCrossParty,
			Meta:        defaultMeta(deps.Meta),
			Parties:     docParties,
			Steps:       []artifact.Step{},
			Assertions:  []artifact.Assertion{},
		},
	}
	// dc holds the created-event blobs later steps disclose; nil when none.
	dc := newDisclosure(sc.Steps)
	// win collects the two ends of Meta.ReadInterval; lastObserved is
	// true when the step that ran last was observed, so its observe
	// read already gave the "after" end.
	var win readWindow
	var lastObserved bool
	// st is the current Scenario Step being executed and evaluated.
	// i is st's index, used to record later steps as skipped after a stop.
	for i, st := range sc.Steps {
		// before is the ledger end just before submit; set only when observing.
		var before int64
		lastObserved = false
		if deps.Observer != nil {
			// A failed read here means st never ran: st and every later
			// step are skipped, the run is inconclusive, and the report
			// is kept (issue #70 part 4).
			if before, err = readLedgerEnd(ctx, deps.End); err != nil {
				appendSkippedSteps(rep, sc.Steps[i:])
				appendLedgerEndFailure(rep, sc.Name, err)
				return rep, nil
			}
			win.noteBefore(before)
		}
		// out records whether st committed on the ledger or failed.
		// err is non-nil only on an internal store.Put invariant failure.
		out, err := runStep(ctx, led, deps.Preparer, run.ID(), userID, pmap, store, dc, st)
		if err != nil {
			return nil, err
		}
		rep.Steps = append(rep.Steps, out)
		// status is "ok" or "failed" for Document.Steps.
		// outcome is OutcomePass or OutcomeFail for JUnit and Assertions.
		// reason is empty on a committed pass, and the error on an
		// expected failure that passes or on a fail.
		status, outcome, reason := evalStepExpectation(st, out)
		// interrupted marks a step whose submit failed without a ledger
		// rejection or, on a step marked Fails, a hard-failure answer,
		// or that failed once the run context was done; it is
		// inconclusive with the error kept as its reason, never a pass.
		interrupted := !out.Committed && (out.interrupted || ctx.Err() != nil)
		if interrupted {
			outcome, reason = exitcode.OutcomeInconclusive, nonEmptyReason(out.Reason, "run interrupted")
		}
		// hard marks a step that failed without a ledger decision, such
		// as a selector typo, unparseable events, or a hard-failure
		// answer on a step marked Fails; it always fails.
		hard := !out.Committed && !out.rejected && !interrupted
		if hard {
			outcome, reason = exitcode.OutcomeFail, nonEmptyReason(out.Reason, "step failed")
		}
		// obs is st's per-party observation; inc is an untrusted read.
		var obs *artifact.Observed
		var inc *InconclusiveError
		// caseOutcome and caseReason are the JUnit view; an untrusted
		// read turns a passing case inconclusive.
		caseOutcome, caseReason := outcome, reason
		// projs is every party's raw view of the step's window, kept
		// for the diff; nil without an Observer or on a failed read.
		var projs []Projection
		if deps.Observer != nil && out.Committed {
			var after int64
			obs, projs, after, err = observeStep(ctx, deps, before, ids)
			if errors.As(err, &inc) && outcome == exitcode.OutcomePass {
				caseOutcome, caseReason = exitcode.OutcomeInconclusive, clip(sanitize.String(inc.Reason))
			} else if inc == nil && err != nil {
				return nil, err
			}
			if err == nil {
				win.noteAfter(after)
				lastObserved = true
			}
		}
		rec := StepRecord{ID: st.ID, Committed: out.Committed, UpdateID: out.UpdateID, Rejected: out.rejected,
			RejectCode: out.rejectCode, Events: out.events, Projections: projs, Prepare: out.prep}
		if inc != nil {
			rec.ObserveErr = inc
		}
		rep.Records = append(rep.Records, rec)
		rep.Suite.Cases = append(rep.Suite.Cases, junit.Case{
			Name:      st.ID,
			Classname: sc.Name,
			Outcome:   caseOutcome,
			Reason:    caseReason,
		})
		rep.Document.Steps = append(rep.Document.Steps, artifact.Step{
			ID:       st.ID,
			Status:   status,
			UpdateID: out.UpdateID,
			Observed: obs,
			Diff:     stepDiff(out, projs),
		})
		rep.Document.Assertions = append(rep.Document.Assertions, artifact.Assertion{
			ID:      st.ID + ".fails",
			Outcome: string(outcome),
			Reason:  reason,
		})
		if inc != nil {
			rep.Document.Assertions = append(rep.Document.Assertions, artifact.Assertion{
				ID:      st.ID + ".observe",
				Outcome: string(exitcode.OutcomeInconclusive),
				Reason:  clip(sanitize.String(inc.Reason)),
			})
		}
		if hard || interrupted || inc != nil || shouldStopAfterStep(st, out) {
			// The steps after the stop are recorded, not run.
			appendSkippedSteps(rep, sc.Steps[i+1:])
			break
		}
	}
	finishReadWindow(ctx, deps, sc.Name, rep, &win, lastObserved)
	return rep, nil
}

// finishReadWindow completes Meta.ReadInterval after the walk. When the
// step that ran last was not observed (an expected rejection, a hard
// failure, an inconclusive submit or an observe stop) it makes the one
// trailing ledger-end read that closes the window. A trailing read that
// fails, or a window that runs backwards, leaves ReadInterval nil and
// records the run-level "run.ledger-end" inconclusive result; the steps
// that ran stay as recorded. It does nothing without an Observer, so a
// run that read no ledger end claims no window.
//
// ctx is the run context. deps supplies End and Observer. scenarioName
// is Scenario.Name. rep is the report being built (non-nil). win holds
// the ends read so far. lastObserved says the last step that ran was
// observed, so win already has its "after" end.
func finishReadWindow(ctx context.Context, deps Deps, scenarioName string, rep *Report, win *readWindow, lastObserved bool) {
	if deps.Observer == nil || !win.haveBefore {
		return
	}
	if !lastObserved {
		after, err := readLedgerEnd(ctx, deps.End)
		if err != nil {
			appendLedgerEndFailure(rep, scenarioName, err)
			return
		}
		win.noteAfter(after)
	}
	if err := win.assign(&rep.Document.Meta); err != nil {
		appendLedgerEndFailure(rep, scenarioName, err)
	}
}

// checkLedger rejects a nil or typed-nil Ledger interface before any
// scenario validation or allocation runs (Fail closed pattern).
//
// led is the Ledger interface value supplied to RunWith.
//
// The error result is "runner: ledger is required" when led is nil or
// wraps a typed nil pointer/interface/func; nil otherwise.
func checkLedger(led Ledger) error {
	if led == nil || isTypedNil(led) {
		return fmt.Errorf("runner: ledger is required")
	}
	return nil
}

// isTypedNil reports whether v is nil or a typed nil (a nil pointer,
// interface, slice, map, func, or chan wrapped inside an interface).
// It uses reflect.Pointer rather than reflect.Ptr to satisfy modern
// Go vet checks.
//
// v is any interface value to inspect.
//
// The result is true when calling methods on v would dereference nil.
func isTypedNil(v any) bool {
	if v == nil {
		return true
	}
	// rv inspects the concrete dynamic kind and nilness of v.
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

// defaultMeta returns override with default Report v1 metadata values
// filled in for unset Backend ("sandbox"), Tier ("T2", the live
// observed-evidence tier), EvidenceClass ("observed", ledger-observed,
// not model-derived), and ClaimsScope (claims.Scope). ReadInterval is
// always cleared to nil here: the caller cannot know the offsets, so a
// supplied window is discarded. RunWith writes the window itself, after
// the walk, from ledger ends it read (finishReadWindow), and only when
// it read both ends.
//
// override is the caller-supplied Meta from Deps.Meta.
//
// The result is a copy of override with required defaults populated.
func defaultMeta(override artifact.Meta) artifact.Meta {
	// meta copies override so caller values are preserved when non-empty.
	meta := override
	if meta.Backend == "" {
		meta.Backend = "sandbox"
	}
	if meta.Tier == "" {
		meta.Tier = "T2"
	}
	if meta.EvidenceClass == "" {
		meta.EvidenceClass = "observed"
	}
	if meta.ClaimsScope == "" {
		meta.ClaimsScope = claims.Scope
	}
	meta.ReadInterval = nil
	return meta
}

// stepExpectsFailure reports whether st expects execution to fail
// instead of committing on the ledger. Isolating this check behind a
// small helper lets a future change expand Step.Fails beyond a bool
// without touching RunWith.
//
// st is the scenario Step being evaluated.
//
// The result is true when st.Fails is set.
func stepExpectsFailure(st Step) bool {
	return st.Fails
}

// shouldStopAfterStep reports whether RunWith must stop walking
// sc.Steps after st produced out. Expected failures continue so
// subsequent negative steps still run; any mismatch between expectation
// and ledger commit stops the run so later steps do not execute against
// unexpected ledger state.
//
// st is the executed Scenario Step.
//
// out is the StepOutcome returned by runStep for st.
//
// The result is true when st expected failure and committed, or
// expected commit and failed.
func shouldStopAfterStep(st Step, out StepOutcome) bool {
	return out.Committed == stepExpectsFailure(st)
}

// evalStepExpectation compares st's expectation against out and returns
// the Report v1 step status, the JUnit/assertion Outcome, and a
// non-empty failure Reason when Outcome is OutcomeFail (Fail closed).
//
// st is the evaluated Scenario Step.
//
// out is the StepOutcome returned by runStep for st.
//
// status is "ok" when out.Committed is true, and "failed" otherwise.
//
// outcome is OutcomePass when out.Committed matches !stepExpectsFailure(st),
// and OutcomeFail on either unexpected failure or unexpected commit.
//
// reason is empty on a committed OutcomePass, out.Reason on an expected
// failure (so the report shows why it failed as expected), out.Reason
// (with fallback) on unexpected failure, and unexpectedCommitReason on
// unexpected commit.
func evalStepExpectation(st Step, out StepOutcome) (status string, outcome exitcode.Outcome, reason string) {
	// expectsFail holds whether st expected failure rather than commit.
	expectsFail := stepExpectsFailure(st)
	if out.Committed {
		status = "ok"
	} else {
		status = "failed"
	}
	switch {
	case !expectsFail && out.Committed:
		return status, exitcode.OutcomePass, ""
	case expectsFail && !out.Committed:
		return status, exitcode.OutcomePass, out.Reason
	case !expectsFail && !out.Committed:
		return status, exitcode.OutcomeFail, nonEmptyReason(out.Reason, "step failed")
	default:
		return status, exitcode.OutcomeFail, unexpectedCommitReason
	}
}

// nonEmptyReason returns reason when it contains non-whitespace text,
// or fallback otherwise so failing JUnit cases and Report assertions
// never carry a blank failure diagnostic.
//
// reason is the sanitized, clipped error text already stored on
// StepOutcome.Reason (control and escape sequences removed, truncated
// on a UTF-8 rune boundary to at most maxReason bytes, with an
// ellipsis appended when truncated).
//
// fallback is the non-empty default string returned when reason is blank.
//
// The result is reason if non-blank, or fallback.
func nonEmptyReason(reason, fallback string) string {
	if strings.TrimSpace(reason) != "" {
		return reason
	}
	return fallback
}

// checkScenario validates the in-memory scenario before any ledger
// call. It requires at least one step, a unique selector.ValidStep
// id on every step, exactly one of Create or Exercise, and a
// non-empty ActAs. Invalid ids such as "step 1" or a 129-byte name
// fail here. Party names are not pre-checked; parties.Allocate
// validates them when the run starts.
func checkScenario(sc Scenario) error {
	if len(sc.Steps) == 0 {
		return fmt.Errorf("runner: steps are required")
	}
	seen := make(map[string]struct{}, len(sc.Steps))
	for _, st := range sc.Steps {
		if st.ID == "" {
			return fmt.Errorf("runner: step id is required")
		}
		if !selector.ValidStep(st.ID) {
			return fmt.Errorf("runner: invalid step id %q", clip(st.ID))
		}
		if _, ok := seen[st.ID]; ok {
			return fmt.Errorf("runner: duplicate step %q", st.ID)
		}
		seen[st.ID] = struct{}{}
		if (st.Create == nil) == (st.Exercise == nil) {
			return fmt.Errorf("runner: step %q needs exactly one of create or exercise", st.ID)
		}
		if len(st.ActAs) == 0 {
			return fmt.Errorf("runner: step %q actAs is required", st.ID)
		}
	}
	return nil
}

// runStep substitutes parties and selectors, submits one command,
// and records the outcome in store. Substitution or submit errors
// become a failed StepOutcome with a nil error so Run can record the
// JUnit case and stop. A store.Put failure is returned: it indicates
// a runner bug (duplicate or invalid id) rather than a ledger
// rejection. commandId is <runID>-<stepID>; userID is sent
// as Commands.userId and was chosen by checkDeps.
//
// prep, when non-nil, is called with the exact submit request right
// before SubmitAndWait (M3 S10); its answer is kept on the outcome's prep
// field, and its error is returned as is (fatal: the step is not
// submitted).
func runStep(ctx context.Context, led Ledger, prep Preparer, runID, userID string, pmap *parties.Map, store *selector.Store, dc *disclosure, st Step) (StepOutcome, error) {
	actAs, err := resolveActAs(pmap, st.ActAs)
	if err != nil {
		return fail(st.ID, err), nil
	}
	var cmd json.RawMessage
	var tmpl string
	switch {
	case st.Create != nil:
		args, err := substValue(st.Create.Args, pmap, store)
		if err != nil {
			return fail(st.ID, err), nil
		}
		tmpl = selector.Normalize(st.Create.Template)
		cmd, err = encodeCreate(tmpl, args)
		if err != nil {
			return fail(st.ID, err), nil
		}
	case st.Exercise != nil:
		cid, err := resolveContract(st.Exercise.Contract, pmap, store)
		if err != nil {
			return fail(st.ID, err), nil
		}
		args, err := substValue(st.Exercise.Args, pmap, store)
		if err != nil {
			return fail(st.ID, err), nil
		}
		tmpl, err = templateOf(st.Exercise.Contract, store)
		if err != nil {
			return fail(st.ID, err), nil
		}
		// A direct interface exercise names the interface in the
		// ExerciseCommand templateId: the JSON Ledger API v2
		// ExerciseCommand.templateId is "the template or interface of
		// the contract", and "to exercise a choice on an interface,
		// specify the interface identifier in the template_id field".
		// Without the key the implementing template is sent as before.
		if st.Exercise.Interface != "" {
			tmpl = selector.Normalize(st.Exercise.Interface)
		}
		cmd, err = encodeExercise(tmpl, cid, st.Exercise.Choice, args)
		if err != nil {
			return fail(st.ID, err), nil
		}
	}
	disclosed, err := dc.forStep(st, pmap, store)
	if err != nil {
		return fail(st.ID, err), nil
	}
	// req is the one submit request of the step. The same value goes to
	// the Preparer and then to SubmitAndWait, so the prepared tree and
	// the committed transaction come from identical input.
	req := ledger.SubmitRequest{
		CommandID:    commandID(runID, st.ID),
		UserID:       userID,
		ActAs:        actAs,
		Commands:     []json.RawMessage{cmd},
		Disclosed:    disclosed,
		IncludeBlobs: dc != nil && dc.need[st.ID],
	}
	// pr is the Preparer's answer, kept on every outcome below.
	var pr *PrepareResult
	if prep != nil {
		res, err := prep.Prepare(ctx, req)
		if err != nil {
			return StepOutcome{}, fmt.Errorf("runner: step %q: %w", sanitize.String(st.ID), err)
		}
		pr = &res
	}
	upd, err := led.SubmitAndWait(ctx, req)
	if err != nil {
		// failed is the non-committed outcome, marked rejected only when
		// err is a ledger rejection, and interrupted unless it is
		// a rejection or a hard-failure answer.
		failed := fail(st.ID, err)
		failed.rejected = isRejection(err)
		if failed.rejected {
			failed.rejectCode = rejectionCodeOf(err)
			// The body digest differs on every run (the ledger error body
			// carries per-run ids), so a rejection's reason keeps only the
			// stable status and Canton code: the report stays reproducible
			// byte for byte (issue #292 slice 3, corpus C-05).
			failed.Reason = stripBodyDigest(failed.Reason)
			// Canton prints submittedAt with ISO_INSTANT, which omits
			// trailing fractional zeros. A microsecond value divisible by
			// 1000 is printed with 3 fractional digits instead of 6, so
			// the error body is 3 bytes shorter and bytes= changes.
			// Rewrite only that length difference. Do not drop bytes=.
			failed.Reason = stabilizeRejectionBodyBytes(failed.Reason, err)
		}
		// hard is a hard-failure answer on a step marked Fails; its
		// reason says so.
		hard := stepExpectsFailure(st) && isHardAnswer(err)
		if hard {
			failed.Reason = clip(sanitize.String(hardFailPrefix + err.Error()))
		}
		failed.interrupted = !failed.rejected && !hard
		failed.prep = pr
		return failed, nil
	}
	events, err := dc.capture(st.ID, upd.Events)
	if err != nil {
		return fail(st.ID, err), nil
	}
	upd.Events = events
	out, err := parseEvents(upd.Events)
	if err != nil {
		return fail(st.ID, err), nil
	}
	if err := store.Put(st.ID, out); err != nil {
		return StepOutcome{}, err
	}
	return StepOutcome{ID: st.ID, Committed: true, UpdateID: upd.ID, events: upd.Events, prep: pr}, nil
}

// isRejection reports whether err is a ledger rejection: errors.As
// finds a *ledger.StatusError in it with a status in rejectionStatus
// and a code in rejectionCode, so the ledger answered 400 or 409 with
// a decoded ledger error saying it evaluated and rejected the command.
//
// err is the SubmitAndWait error.
//
// The result is false for every other error, including nil and an
// untyped error whose text reads as a rejection.
func isRejection(err error) bool {
	// se is the client's typed HTTP answer, when err carries one.
	var se *ledger.StatusError
	if !errors.As(err, &se) {
		return false
	}
	// A 404 whose body decoded as a ledger error with exactly
	// CONTRACT_NOT_FOUND is the ledger refusing a use of a contract it
	// does not know for the submitter (design decision D-4 of
	// docs/design/m2-test-runner-corpus.md; seen live in Spike C for a use
	// without disclosure). Every other 404 stays inconclusive.
	if se.Status == 404 {
		return se.Code == contractNotFound
	}
	return rejectionStatus[fmt.Sprint(se.Status)] && rejectionCode[se.Code]
}

// contractNotFound is the one Canton error code that makes an HTTP 404
// answer a ledger rejection (category not_found), see isRejection.
const contractNotFound = "CONTRACT_NOT_FOUND"

// rejectionCodeOf returns the Canton error code of a rejection error,
// or "" when err carries no *ledger.StatusError.
func rejectionCodeOf(err error) string {
	var se *ledger.StatusError
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

// isHardAnswer reports whether err is a hard-failure answer for a step
// marked Fails: its whole text matches hardAnswer, or it matches
// ledgerAnswer with a status in rejectionStatus and a code in hardCode.
//
// err is the SubmitAndWait error.
//
// The result is true only for the client's own error text.
func isHardAnswer(err error) bool {
	// m holds the whole match, the HTTP status, and the code, or is nil.
	m := ledgerAnswer.FindStringSubmatch(err.Error())
	return hardAnswer.MatchString(err.Error()) || (m != nil && rejectionStatus[m[1]] && hardCode[m[2]])
}

// commandID builds the ledger commandId as <runID>-<stepID>.
// runID is the 32-character hex parties.Run id; stepID may itself
// contain hyphens, so callers that parse the commandId must split
// on the first hyphen after the 32 hex characters, not on every '-'.
func commandID(runID, stepID string) string {
	return runID + "-" + stepID
}

// bodyDigest matches the per-run "; sha256=<hex>" part that the ledger
// client puts in a status error's text (internal/ledger StatusError).
var bodyDigest = regexp.MustCompile("; sha256=[0-9a-f]{1,64}")

// stripBodyDigest removes the body digest from a rejection reason and
// leaves everything else (method, path, status, content-type, length and
// the allowlisted Canton code) as it was.
func stripBodyDigest(reason string) string { return bodyDigest.ReplaceAllString(reason, "") }

// fail returns a non-committed StepOutcome whose Reason is the
// sanitized, then clipped, error text. The error itself is not
// returned to Run.
func fail(id string, err error) StepOutcome {
	return StepOutcome{ID: id, Reason: clip(sanitize.String(err.Error()))}
}

// resolveActAs maps each scenario party name to a ledger party id.
// An unknown name fails the step; the order of names is preserved.
func resolveActAs(pmap *parties.Map, names []string) ([]string, error) {
	out := make([]string, 0, len(names))
	for _, n := range names {
		p, err := pmap.Party(n)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// resolveContract returns a literal contract id, or the string a
// $... selector resolves to. A non-string $step.result (a JSON
// object, array, number, or bool) is rejected: it is not a contract
// id. An empty value, with or without substitution, is also
// rejected.
func resolveContract(s string, pmap *parties.Map, store *selector.Store) (string, error) {
	if s == "" {
		return "", fmt.Errorf("runner: contract is required")
	}
	if !strings.HasPrefix(s, "$") {
		return s, nil
	}
	v, err := substToken(s, pmap, store)
	if err != nil {
		return "", err
	}
	str, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("runner: result is not a string contract id")
	}
	if str == "" {
		return "", fmt.Errorf("runner: contract is required")
	}
	return str, nil
}

// templateOf returns the templateId to send on an ExerciseCommand.
// A literal contract id or a KindResult selector has no template,
// so the caller omits templateId. A KindCreated selector normally
// contributes Normalize(sel.Template).
//
// When that selector is the short Module:Entity form, send
// the matched contract's stored Template instead. A live JSON API
// v2 ledger may reject a templateId with no package qualifier. A
// qualified selector still sends its own Normalize'd text. The
// stored Template is also used if the short form would otherwise
// be sent as-is (the Fake ledger stores the create templateId
// unchanged when it does not rewrite to a 64-hex id).
func templateOf(contract string, store *selector.Store) (string, error) {
	if !strings.HasPrefix(contract, "$") {
		return "", nil
	}
	sel, err := selector.Parse(contract)
	if err != nil || sel.Kind != selector.KindCreated {
		return "", err
	}
	if shortTemplate(sel.Template) && store != nil {
		c, err := store.ResolveCreated(sel)
		if err != nil {
			return "", err
		}
		if c.Template != "" {
			return selector.Normalize(c.Template), nil
		}
	}
	return selector.Normalize(sel.Template), nil
}

// shortTemplate reports whether tmpl, after Normalize, is the
// Module:Entity form with no package qualifier.
func shortTemplate(tmpl string) bool {
	n := selector.Normalize(tmpl)
	return n != "" && strings.Count(n, ":") == 1 && !strings.HasPrefix(n, "#")
}

// substValue walks a JSON-like value and replaces string tokens
// ($Party, $step.created[...], $step.result) with their resolved
// values. Non-string $step.result values are inserted as
// json.RawMessage so a later json.Marshal emits the raw JSON.
// Maps and slices are copied; the input is not mutated. Integers
// (the loader yields int64 for a plain base-10 YAML integer) become decimal
// JSON strings: the Canton JSON Ledger API v2 of SDK 3.7.4 decodes a Daml Int
// (Int64) argument only from a JSON string and answers a JSON number with
// HTTP 500 LEDGER_API_INTERNAL_ERROR "Expected ujson.Str (data: 7500)"
// (CI run 49280961480, sandbox log). Every Daml value type that is a number in
// a scenario (Int64, and Numeric which the loader already requires quoted)
// is a string in that API, so converting every integer is safe: no field
// accepts a bare JSON number. Bools and other non-string leaves are
// returned as-is.
func substValue(v any, pmap *parties.Map, store *selector.Store) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		return substToken(x, pmap, store)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, child := range x {
			s, err := substValue(child, pmap, store)
			if err != nil {
				return nil, err
			}
			out[k] = s
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, child := range x {
			s, err := substValue(child, pmap, store)
			if err != nil {
				return nil, err
			}
			out[i] = s
		}
		return out, nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case int:
		return strconv.Itoa(x), nil
	default:
		return v, nil
	}
}

// substToken resolves a single string that may be a $Party name or a
// typed selector. Strings that do not start with '$' are returned
// unchanged. A $name without a '.' is looked up in the party map. A
// typed selector is parsed and resolved with ResolveValue so a
// non-string result can be passed through as json.RawMessage.
// substToken expands a leading-$ token. An unknown token is an
// error (fail closed). There is no "$$" escape; add one
// only if a scenario needs a literal '$' in an argument.
func substToken(s string, pmap *parties.Map, store *selector.Store) (any, error) {
	if !strings.HasPrefix(s, "$") {
		return s, nil
	}
	if !strings.Contains(s, ".") {
		p, err := pmap.Party(s[1:])
		if err != nil {
			return nil, err
		}
		return p, nil
	}
	sel, err := selector.Parse(s)
	if err != nil {
		return nil, err
	}
	return store.ResolveValue(sel)
}

// encodeCreate builds a JSON API v2 CreateCommand wrapper. An empty
// template is rejected; args may be nil (encoded as null).
func encodeCreate(template string, args any) (json.RawMessage, error) {
	if template == "" {
		return nil, fmt.Errorf("runner: template is required")
	}
	return marshalCmd("CreateCommand", map[string]any{
		"templateId":      template,
		"createArguments": args,
	})
}

// encodeExercise builds a JSON API v2 ExerciseCommand wrapper.
// contract and choice are required; templateId is omitted when empty
// so a literal contract id can be exercised without a selector.
func encodeExercise(template, contract, choice string, args any) (json.RawMessage, error) {
	if contract == "" || choice == "" {
		return nil, fmt.Errorf("runner: contract and choice are required")
	}
	body := map[string]any{"contractId": contract, "choice": choice, "choiceArgument": args}
	if template != "" {
		body["templateId"] = template
	}
	return marshalCmd("ExerciseCommand", body)
}

// marshalCmd wraps body in a one-key object named kind, as the JSON
// API v2 command oneof expects ({"CreateCommand": {...}} or
// {"ExerciseCommand": {...}}). A json.RawMessage in body is emitted
// as raw JSON, which is how a non-string $step.result is passed on.
func marshalCmd(kind string, body any) (json.RawMessage, error) {
	b, err := json.Marshal(map[string]any{kind: body})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// parseEvents decodes a JSON API v2 events array into a selector
// Outcome. Each CreatedEvent contributes a Created with Normalize'd
// templateId, contractId, and AliasesFor(templateId, packageName) so
// a 64-hex ledger id also matches #name:Module:Entity and the short
// form. Each ExercisedEvent's exerciseResult is unquoted if
// it is a JSON string, or stored as ResultJSON otherwise.
// null and empty results are ignored. A malformed array is an error;
// a single malformed event is skipped so a well-formed sibling can
// still be recorded.
func parseEvents(raw json.RawMessage) (selector.Outcome, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return selector.Outcome{}, nil
	}
	var arr []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return selector.Outcome{}, fmt.Errorf("runner: events: %w", err)
	}
	var out selector.Outcome
	for _, ev := range arr {
		if body, ok := ev["CreatedEvent"]; ok {
			var ce struct {
				ContractID  string `json:"contractId"`
				TemplateID  string `json:"templateId"`
				PackageName string `json:"packageName"`
			}
			if json.Unmarshal(body, &ce) == nil && ce.ContractID != "" {
				tmpl := selector.Normalize(ce.TemplateID)
				out.Created = append(out.Created, selector.Created{
					Template: tmpl,
					ID:       ce.ContractID,
					Aliases:  selector.AliasesFor(tmpl, ce.PackageName),
				})
			}
		}
		if body, ok := ev["ExercisedEvent"]; ok {
			var ee struct {
				ExerciseResult json.RawMessage `json:"exerciseResult"`
			}
			if json.Unmarshal(body, &ee) != nil {
				continue
			}
			rawRes := bytes.TrimSpace(ee.ExerciseResult)
			if len(rawRes) == 0 || string(rawRes) == "null" {
				continue
			}
			var s string
			if err := json.Unmarshal(rawRes, &s); err == nil {
				out.Result = s
				out.ResultJSON = nil
				continue
			}
			out.Result = ""
			out.ResultJSON = append(json.RawMessage(nil), rawRes...)
		}
	}
	return out, nil
}

// clip shortens s to at most maxReason bytes on a UTF-8 rune
// boundary and appends "…" when it cuts. It is used for JUnit
// reasons and invalid-step-id errors. The cap unit is bytes; the
// appended ellipsis may make the result slightly longer than
// maxReason.
func clip(s string) string {
	if len(s) <= maxReason {
		return s
	}
	// n is the end of the last complete rune at or before maxReason.
	n := maxReason
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// stepDiff is the Report v1 diff of one step: diffOf over the submit
// response and the observed projections for a committed step, and nil
// for a step that did not commit (a rejected or interrupted step
// changed no ledger state that the run can vouch for).
func stepDiff(out StepOutcome, projs []Projection) *artifact.Diff {
	if !out.Committed {
		return nil
	}
	return diffOf(out.UpdateID, out.events, projs)
}

// bodyBytesField matches the body length part of a ledger status error.
var bodyBytesField = regexp.MustCompile(`bytes=[0-9]+`)

// stabilizeRejectionBodyBytes replaces bytes=<raw length> in a rejection
// reason with the length after ISO-8601 UTC timestamp fractions are
// canonicalized to 6 digits. If the error is not a ledger StatusError,
// or the stable length equals the raw length, the reason is unchanged.
func stabilizeRejectionBodyBytes(reason string, err error) string {
	var se *ledger.StatusError
	if !errors.As(err, &se) || se == nil {
		return reason
	}
	stable := se.StableBodyBytes()
	raw := se.BodyBytes()
	if stable == raw {
		return reason
	}
	return bodyBytesField.ReplaceAllString(reason, "bytes="+strconv.Itoa(stable))
}
