// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

// intercept.go: scenario mode ("cdx dry-run SCENARIO --step ID"). The
// target step usually depends on earlier steps (an exercise on a
// contract an earlier step created), so those steps must really run on
// the throw-away sandbox first. Rather than duplicate the scenario
// runner's party allocation, selector resolution and disclosure logic,
// the command runs internal/runner unchanged over Interceptor: earlier
// steps are delegated to the real ledger (they commit, on the throw-away
// sandbox only), and the target step's submit is CAPTURED and refused,
// so it never reaches the ledger. The captured request (resolved party
// ids, encoded command, disclosed contracts) is then prepared instead.

import (
	"context"
	"errors"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// ErrIntercepted is what Interceptor returns to the runner for the
// target step. It is not a ledger rejection, so the runner records the
// step as interrupted and stops: no later step runs.
var ErrIntercepted = errors.New("dry-run: target step captured for prepare; not submitted")

// errEarlyTarget is returned when a submit BEFORE the target position
// already carries the target step's own command id (M3 S9, independent security review LOW-2
// of PR #329). The runner submits each step once, in order, so this can
// only mean the position count and the step ids disagree (a runner change,
// a reordered step list): capturing or committing the wrong step would make
// the dry-run answer a different question, so it fails closed instead of
// committing what may be the target.
var errEarlyTarget = errors.New("dry-run: an earlier submit carries the target step's command id; refused")

// errPastTarget is returned for any submit after the target. The runner
// stops at the target, so reaching it means a runner change broke the
// contract this file relies on; it fails closed.
var errPastTarget = errors.New("dry-run: submit after the target step refused")

// Interceptor is a runner.Ledger. Build it with NewInterceptor.
type Interceptor struct {
	// real is the sandbox ledger the earlier steps commit to.
	real runner.Ledger
	// targetID and targetIndex identify the step to capture: its id and
	// its 0-based position, which equals the number of submits before it
	// because the runner submits each step exactly once, in order.
	targetID    string
	targetIndex int
	// calls counts SubmitAndWait calls so far.
	calls int
	// captured is the target step's request; ok says it was captured.
	captured ledger.SubmitRequest
	ok       bool
}

// NewInterceptor wraps real so the step targetID at position
// targetIndex is captured instead of submitted.
func NewInterceptor(real runner.Ledger, targetID string, targetIndex int) *Interceptor {
	return &Interceptor{real: real, targetID: targetID, targetIndex: targetIndex}
}

// AllocateParty delegates to the real ledger: parties are needed before
// any step, including the target.
func (i *Interceptor) AllocateParty(ctx context.Context, hint string) (string, error) {
	return i.real.AllocateParty(ctx, hint)
}

// SubmitAndWait commits steps before the target, captures the target
// (returning ErrIntercepted, nothing is sent), and refuses anything
// after it. The target is recognized by position AND by its command id
// suffix "-<step id>" (internal/runner commandID); a mismatch fails
// closed rather than capturing the wrong step. The converse is checked
// too (LOW-2): a submit BEFORE the target position whose command id is
// exactly the target step's own command id (see isTargetCommandID) is
// refused with errEarlyTarget and is never delegated to the real ledger.
func (i *Interceptor) SubmitAndWait(ctx context.Context, req ledger.SubmitRequest) (*ledger.Update, error) {
	idx := i.calls
	i.calls++
	switch {
	case idx < i.targetIndex:
		if isTargetCommandID(req.CommandID, i.targetID) {
			return nil, errEarlyTarget
		}
		return i.real.SubmitAndWait(ctx, req)
	case idx == i.targetIndex && strings.HasSuffix(req.CommandID, "-"+i.targetID) && !i.ok:
		i.captured, i.ok = req, true
		return nil, ErrIntercepted
	}
	return nil, errPastTarget
}

// Captured returns the target step's request and whether the runner
// reached it.
func (i *Interceptor) Captured() (ledger.SubmitRequest, bool) { return i.captured, i.ok }

// runIDLen is the length of the run id that internal/runner puts in front of
// every command id: 32 lowercase hex characters (internal/parties Run id),
// then "-", then the step id (internal/runner commandID).
const runIDLen = 32

// isTargetCommandID reports whether commandID has the exact shape of the
// target step's own command id: a 32-character lowercase-hex run id, a
// hyphen, then exactly targetID. It is deliberately NOT a bare HasSuffix on
// "-<targetID>": step ids may contain hyphens, so an earlier step "pre-arch"
// has a command id that ends in "-arch" although it is a different step, and
// refusing it would break a valid scenario. Anything that does not have the
// 32-hex-plus-hyphen prefix (a command id of another shape) is not the
// target by this rule.
func isTargetCommandID(commandID, targetID string) bool {
	if len(commandID) != runIDLen+1+len(targetID) || commandID[runIDLen] != '-' || commandID[runIDLen+1:] != targetID {
		return false
	}
	for _, c := range commandID[:runIDLen] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
