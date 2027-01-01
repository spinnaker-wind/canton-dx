// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

// prepare.go: one prepare call, bracketed by ledger-end reads, and the
// classification of its answer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Ledger is everything a dry-run needs from the sandbox's JSON Ledger
// API. *ledger.Client implements it; tests use fakes. There is
// deliberately no method here that commits, executes or submits.
type Ledger interface {
	// LedgerEnd reads the current ledger offset.
	LedgerEnd(ctx context.Context) (int64, error)
	// ConnectedSynchronizer returns the one synchronizer a party is
	// connected to; prepare requires it.
	ConnectedSynchronizer(ctx context.Context, party string) (string, error)
	// PrepareSubmission interprets commands without committing them.
	PrepareSubmission(ctx context.Context, req ledger.PrepareRequest) (*ledger.PreparedSubmission, error)
}

var (
	// ErrEnvironment is wrapped by every failure of the sandbox or the
	// ledger to answer (a read that fails, a transport error, an answer
	// that is not a ledger decision, an undecodable prepared transaction).
	// The command maps it to exit 2.
	ErrEnvironment = errors.New("dry-run: environment")
	// ErrLedgerEndMoved is wrapped (together with ErrEnvironment) when
	// the ledger end read right after a prepare differs from the one read
	// right before it. The dry-run is then not reported at all.
	ErrLedgerEndMoved = errors.New("ledger end changed across a prepare call")
)

// envErr wraps ErrEnvironment with a sanitized cause.
func envErr(what string, err error) error {
	return fmt.Errorf("%w: %s: %s", ErrEnvironment, what, sanitize.String(strings.TrimPrefix(err.Error(), "ledger: ")))
}

// Outcome is the participant's decision on the command.
type Outcome string

const (
	// OutcomeInterpretable: prepare returned a prepared transaction.
	OutcomeInterpretable Outcome = "interpretable"
	// OutcomeRejected: the participant answered with a definite ledger
	// error (for example DAML_AUTHORIZATION_ERROR). This is still an
	// answer: exit 0 unless --expect-success was given (then exit 3).
	OutcomeRejected Outcome = "rejected"
)

// Answer is the result of one Prepare call.
type Answer struct {
	// Outcome is interpretable or rejected.
	Outcome Outcome
	// RejectCode is the participant's allowlisted error code on a
	// rejection (already sanitized by internal/ledger), else "".
	RejectCode string
	// RejectStatus is the HTTP status of a rejection, else 0.
	RejectStatus int
	// Tree is the decoded prepared transaction; nil on a rejection.
	Tree *prepared.Tree
	// Hash is the participant's preparedTransactionHash (NOT verified:
	// "decoded, hash not verified").
	Hash [32]byte
	// CostEstimation is the raw costEstimation object, or nil. Volatile.
	CostEstimation json.RawMessage
	// LedgerEndBefore and LedgerEndAfter are the offsets read right
	// before and right after the prepare call. They are always equal in
	// a returned Answer (otherwise Prepare fails).
	LedgerEndBefore, LedgerEndAfter int64
}

// rejectionCode is the CLOSED list of Canton error codes that, on an HTTP
// 400 or 409, mean "the participant interpreted this command and refused
// it", which is what a dry-run reports as a rejection (M3 S9, fixing
// Independent security review LOW-1 of PR #329). Before S9 every 400, 404 or 409 that merely
// carried some allowlisted code counted, so a request-format error such as
// INVALID_ARGUMENT or MISSING_FIELD, or a transient code such as
// LOCAL_VERDICT_LOCKED_CONTRACTS, would have been shown as an answer
// (exit 0) instead of an environment failure (exit 2). Any code that is not
// listed here, with any status, is environment. The list is:
//
//   - DAML_AUTHORIZATION_ERROR and COMMAND_PREPROCESSING_FAILED: the two
//     codes of the REAL sdk-3.7.4 prepare answers captured in slice S0
//     (internal/prepared/testdata/real/sdk-3.7.4, rows
//     interp-fail-missing-authorization and
//     interp-fail-contract-not-found, both HTTP 400).
//     COMMAND_PREPROCESSING_FAILED is a rejection HERE although the
//     scenario runner treats it as inconclusive (internal/runner
//     rejectionCode): for a dry-run it is exactly the participant's
//     answer to a command it cannot even preprocess (for example a
//     malformed contract id), and the docs promise that answer exits 0.
//   - DAML_INTERPRETATION_ERROR, UNHANDLED_EXCEPTION,
//     INTERPRETATION_USER_ERROR, TEMPLATE_PRECONDITION_VIOLATED,
//     DUPLICATE_CONTRACT_KEY, INCONSISTENT_CONTRACT_KEY and
//     CONTRACT_NOT_ACTIVE: the Daml interpretation, contract-key and
//     inactive-contract codes the scenario runner already counts as
//     rejections (internal/runner rejectionCode); the same participant
//     interprets prepare and submit, so the same codes apply.
//
// The map is read only; TestRejectionCodeListIsClosed pins its exact
// content, so adding a code is a deliberate, reviewed change.
var rejectionCode = map[string]bool{
	"DAML_AUTHORIZATION_ERROR":       true,
	"COMMAND_PREPROCESSING_FAILED":   true,
	"DAML_INTERPRETATION_ERROR":      true,
	"UNHANDLED_EXCEPTION":            true,
	"INTERPRETATION_USER_ERROR":      true,
	"TEMPLATE_PRECONDITION_VIOLATED": true,
	"DUPLICATE_CONTRACT_KEY":         true,
	"INCONSISTENT_CONTRACT_KEY":      true,
	"CONTRACT_NOT_ACTIVE":            true,
}

// contractNotFound is the one code that makes an HTTP 404 a rejection: the
// participant refusing the use of a contract it does not know for the
// submitter (the same rule as internal/runner isRejection, design decision
// D-4 of docs/design/m2-test-runner-corpus.md). Every other 404 is environment.
const contractNotFound = "CONTRACT_NOT_FOUND"

// IsRejection reports whether a prepare answer with this HTTP status and
// this allowlisted Canton error code is a ledger rejection of the command
// (reported, exit 0 or 3) rather than an environment failure (exit 2).
//
// status is the HTTP status of the answer. code is the participant's
// allowlisted error code ("" when the body had none, which is never a
// rejection). The rule: status 404 needs exactly CONTRACT_NOT_FOUND; status
// 400 or 409 needs a code in the closed rejectionCode list; every other
// status (401, 403, 429, 5xx, ...) and every unlisted code is false.
func IsRejection(status int, code string) bool {
	if code == "" {
		return false
	}
	if status == 404 {
		return code == contractNotFound
	}
	return (status == 400 || status == 409) && rejectionCode[code]
}

// Prepare reads the ledger end, calls PrepareSubmission once, reads the
// ledger end again and classifies the answer.
//
// ctx bounds every call. led is the sandbox. req is the full prepare
// request (built by BuildRequest).
//
// The result is an Answer on an interpretable or rejected outcome. The
// error wraps ErrEnvironment when either ledger-end read fails, when the
// two offsets differ (also wrapping ErrLedgerEndMoved, checked after
// EVERY call, rejected or not), when prepare fails without a ledger
// decision, or when the returned prepared transaction does not decode
// (internal/prepared fails closed: V4, unknown fields, broken graph).
func Prepare(ctx context.Context, led Ledger, req ledger.PrepareRequest) (*Answer, error) {
	before, err := led.LedgerEnd(ctx)
	if err != nil {
		return nil, envErr("could not read the ledger end before prepare", err)
	}
	ps, perr := led.PrepareSubmission(ctx, req)
	// The second read happens whatever prepare returned.
	after, err := led.LedgerEnd(ctx)
	if err != nil {
		return nil, envErr("could not read the ledger end after prepare", err)
	}
	if after != before {
		return nil, fmt.Errorf("%w: %w (offset %d before, %d after); the result is not reported", ErrEnvironment, ErrLedgerEndMoved, before, after)
	}
	ans := &Answer{LedgerEndBefore: before, LedgerEndAfter: after}
	if perr != nil {
		var se *ledger.StatusError
		if errors.As(perr, &se) && IsRejection(se.Status, se.Code) {
			ans.Outcome, ans.RejectCode, ans.RejectStatus = OutcomeRejected, se.Code, se.Status
			return ans, nil
		}
		return nil, envErr("prepare failed without a ledger decision", perr)
	}
	scheme, err := prepared.ParseHashingScheme(ps.HashingSchemeVersion)
	if err != nil {
		return nil, envErr("the prepared transaction could not be decoded (fail closed)", err)
	}
	tree, err := prepared.Decode(ps.Transaction, scheme)
	if err != nil {
		return nil, envErr("the prepared transaction could not be decoded (fail closed)", err)
	}
	ans.Outcome, ans.Tree, ans.Hash, ans.CostEstimation = OutcomeInterpretable, tree, ps.Hash, ps.CostEstimation
	return ans, nil
}

// BuildRequest assembles the prepare request for one command.
//
// ctx bounds the synchronizer lookup. led supplies it. commandID is the
// request's command id (1-255 bytes). actAs are ledger party ids (at
// least one); the synchronizer is looked up for actAs[0]. cmd is the
// validated command; it is encoded only through Command.Encode.
// disclosed are explicitly disclosed contracts (scenario mode only).
//
// The user id is ledger.DefaultUserID, the same user the scenario runner
// submits as on the auth-off sandbox (M3 S8 sends no token). Errors wrap
// ErrInput (encoding) or ErrEnvironment (synchronizer lookup).
func BuildRequest(ctx context.Context, led Ledger, commandID string, actAs []string, cmd Command, disclosed []ledger.DisclosedContract) (ledger.PrepareRequest, error) {
	raw, err := cmd.Encode()
	if err != nil {
		return ledger.PrepareRequest{}, err
	}
	if len(actAs) == 0 {
		return ledger.PrepareRequest{}, inputErr("at least one acting party is required")
	}
	sync, err := led.ConnectedSynchronizer(ctx, actAs[0])
	if err != nil {
		return ledger.PrepareRequest{}, envErr("could not find the sandbox synchronizer", err)
	}
	return ledger.PrepareRequest{
		CommandID:                    commandID,
		UserID:                       ledger.DefaultUserID,
		ActAs:                        actAs,
		Commands:                     []json.RawMessage{raw},
		Disclosed:                    disclosed,
		SynchronizerID:               sync,
		PackageIDSelectionPreference: []string{},
	}, nil
}
