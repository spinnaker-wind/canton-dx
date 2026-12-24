// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// testprepare.go is the production per-step prepare seam of "cdx test"
// and "cdx matrix" (M3 plan slice S10, issue #313; design note
// docs/design/m3-s10-steps-derived.md, sections 1 and 2).
//
// The runner (internal/runner) calls runner.Deps.Preparer once per step,
// right before it submits the step, with the very same
// ledger.SubmitRequest. sandboxPreparer turns that request into one
// PrepareSubmission on the same throw-away sandbox, reusing the cdx
// dry-run building blocks so the safety rules are the same ones:
//
//   - dryrun.Reencode re-validates the runner-encoded command (one create
//     or one exercise, nothing else);
//   - dryrun.BuildRequest adds the sandbox synchronizer and the default
//     user (the user cdx test submits as on the auth-off sandbox);
//   - dryrun.Prepare reads the ledger end before and after the call and
//     refuses the answer if it moved, classifies a refusal with the
//     closed rejection list (dryrun.IsRejection), and decodes the
//     prepared transaction fail-closed (internal/prepared).
//
// The prepare uses its own command id, "<submit command id>-derive", so
// it can never be confused with the submit in any ledger log or
// deduplication table. Nothing here commits, executes or submits.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/dryrun"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// prepareCommandSuffix is appended to the step's submit command id to
// form the prepare's command id.
const prepareCommandSuffix = "-derive"

// maxCommandIDBytes is the ledger's command id limit (internal/ledger
// maxIDBytes: Canton allows 255).
const maxCommandIDBytes = 255

// prepareSettleDelays are the bounded backoff intervals used when a
// prepare call observes a transient ledger-end movement (for example an
// asynchronous background topology or package-vetting tick in the local
// Canton sandbox). At most len(prepareSettleDelays) retries are made, so
// total attempts are capped at 1 + len(prepareSettleDelays) = 3. A
// prepare that genuinely moves the ledger end still fails closed with
// dryrun.ErrLedgerEndMoved on every attempt.
var prepareSettleDelays = []time.Duration{200 * time.Millisecond, 500 * time.Millisecond}

// prepareSettleSleep waits for d or until ctx is done. Tests override it
// to avoid real sleeps.
var prepareSettleSleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// prepareSettled calls dryrun.Prepare and, only when the ledger end moved
// across the call (dryrun.ErrLedgerEndMoved), retries up to
// len(prepareSettleDelays) times after short settle waits. Each retry
// runs a full dryrun.Prepare ledger-end bracket; a result is returned
// only when a prepare call completes with before == after. Any other
// error is returned immediately without retry.
func prepareSettled(ctx context.Context, led dryrun.Ledger, req ledger.PrepareRequest) (*dryrun.Answer, error) {
	ans, err := dryrun.Prepare(ctx, led, req)
	for _, d := range prepareSettleDelays {
		if !errors.Is(err, dryrun.ErrLedgerEndMoved) {
			return ans, err
		}
		if serr := prepareSettleSleep(ctx, d); serr != nil {
			return nil, err
		}
		ans, err = dryrun.Prepare(ctx, led, req)
	}
	return ans, err
}

// prepareCommandID returns the prepare's command id for a submit command
// id: "<submit id>-derive" when that fits the 255-byte ledger limit, else
// "derive-" plus the SHA-256 (64 hex characters) of the submit id, so a
// very long step id can never make the prepare request fail locally. It
// is deterministic, distinct from the submit id, and always short enough.
func prepareCommandID(submit string) string {
	if id := submit + prepareCommandSuffix; len(id) <= maxCommandIDBytes {
		return id
	}
	sum := sha256.Sum256([]byte(submit))
	return "derive-" + hex.EncodeToString(sum[:])
}

// sandboxPreparer is the runner.Preparer of the production pipeline. led
// is the booted sandbox's JSON Ledger API client (*ledger.Client), seen
// only through dryrun.Ledger, which has no method that commits.
type sandboxPreparer struct {
	led dryrun.Ledger
}

// sandboxPreparerOf is testPipeline.prepare in osTestPipeline: it wraps
// the booted sandbox's client. A sandbox without a client gives no
// Preparer (nil), which only the in-memory test pipelines ever see.
func sandboxPreparerOf(env *lifecycle.Env) runner.Preparer {
	if env == nil || env.Ledger == nil {
		return nil
	}
	return sandboxPreparer{led: env.Ledger}
}

// unavailable is the PrepareResult of a prepare that did not give a
// ledger decision; reason is sanitized and clipped by the caller's
// report path before it is ever shown.
func unavailable(reason string) runner.PrepareResult {
	return runner.PrepareResult{Unavailable: sanitize.String(reason)}
}

// Prepare implements runner.Preparer (see that interface for the
// contract). req is the step's exact submit request; it is read, never
// changed.
//
// The result is a PrepareResult holding the decoded tree, or Rejected
// for a ledger refusal, or Unavailable with a short reason for anything
// else (a command that does not re-validate, a synchronizer lookup or a
// prepare that fails without a ledger decision, an answer the decoder
// refuses). The error is non-nil only when the ledger end moved across
// the prepare call; it wraps runner.ErrPrepareMovedLedger and stops the
// run before the step is submitted.
func (s sandboxPreparer) Prepare(ctx context.Context, req ledger.SubmitRequest) (runner.PrepareResult, error) {
	if len(req.Commands) != 1 {
		return unavailable("the step does not hold exactly one command"), nil
	}
	cmd, err := dryrun.Reencode(req.Commands[0])
	if err != nil {
		return unavailable("the step's command could not be re-validated for prepare"), nil
	}
	preq, err := dryrun.BuildRequest(ctx, s.led, prepareCommandID(req.CommandID), req.ActAs, cmd, req.Disclosed)
	if err != nil {
		return unavailable("the prepare request could not be built: " + err.Error()), nil
	}
	ans, err := prepareSettled(ctx, s.led, preq)
	switch {
	case errors.Is(err, dryrun.ErrLedgerEndMoved):
		return runner.PrepareResult{}, fmt.Errorf("%w: %s", runner.ErrPrepareMovedLedger, sanitize.String(err.Error()))
	case err != nil:
		return unavailable(err.Error()), nil
	case ans.Outcome == dryrun.OutcomeRejected:
		return runner.PrepareResult{Rejected: true}, nil
	case ans.Tree == nil:
		return unavailable("the prepare answer holds no prepared transaction"), nil
	}
	return runner.PrepareResult{Tree: ans.Tree}, nil
}
