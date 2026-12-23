// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

// Tests of the per-step prepare seam (M3 S10, issue #313; design note
// docs/design/m3-s10-steps-derived.md, oracle rows M13, M15 and the
// record rows M10 to M12). The runner calls Deps.Preparer once per step
// with the exact submit request, before the submit; a Preparer error
// stops the run before that step is submitted; the answer is kept on
// StepRecord.Prepare.

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
)

// fakePreparer records every request it receives and how many submits
// the fake ledger had seen at that moment, and answers from answer.
type fakePreparer struct {
	f           *Fake
	reqs        []ledger.SubmitRequest
	submitsSeen []int
	answer      func(i int, req ledger.SubmitRequest) (PrepareResult, error)
}

func (p *fakePreparer) Prepare(_ context.Context, req ledger.SubmitRequest) (PrepareResult, error) {
	i := len(p.reqs)
	p.reqs = append(p.reqs, req)
	p.f.mu.Lock()
	p.submitsSeen = append(p.submitsSeen, len(p.f.Submits))
	p.f.mu.Unlock()
	if p.answer == nil {
		return PrepareResult{Tree: &prepared.Tree{}}, nil
	}
	return p.answer(i, req)
}

// TestPreparerGetsExactSubmit is row M15: the Preparer receives, for
// every step, the same request value that is then submitted (command id,
// user, act-as, command bytes, disclosed contracts), and it is called
// before that step's submit (the step's own submit has not happened yet).
func TestPreparerGetsExactSubmit(t *testing.T) {
	f := &Fake{}
	p := &fakePreparer{f: f}
	rep, err := RunWith(context.Background(), f, iouScenario(), Deps{AdminUserID: "admin", Preparer: p})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.reqs) != 2 || len(f.Submits) != 2 {
		t.Fatalf("prepares=%d submits=%d, want 2 and 2", len(p.reqs), len(f.Submits))
	}
	for i := range p.reqs {
		if !reflect.DeepEqual(p.reqs[i], f.Submits[i]) {
			t.Errorf("step %d: prepare request differs from the submit request:\n prepare %+v\n submit  %+v", i, p.reqs[i], f.Submits[i])
		}
		if p.submitsSeen[i] != i {
			t.Errorf("step %d: the preparer saw %d earlier submits, want %d (prepare runs right before its own submit)", i, p.submitsSeen[i], i)
		}
	}
	for i, rec := range rep.Records {
		if rec.Prepare == nil || rec.Prepare.Tree == nil {
			t.Errorf("record %d has no prepare answer", i)
		}
	}
}

// TestNoPreparerMeansNoPrepare: without a Preparer the records carry no
// prepare answer (cdx dry-run's setup run, plain unit tests).
func TestNoPreparerMeansNoPrepare(t *testing.T) {
	rep, err := Run(context.Background(), &Fake{}, iouScenario(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	for i, rec := range rep.Records {
		if rec.Prepare != nil {
			t.Errorf("record %d has a prepare answer without a Preparer", i)
		}
	}
}

// TestPrepareMovedLedgerStopsRun is row M13: when the Preparer reports
// that the ledger end moved across a prepare, RunWith returns that error
// and the step whose prepare moved the ledger is never submitted. The
// failing twin is the same run where the Preparer answers normally: both
// steps submit.
func TestPrepareMovedLedgerStopsRun(t *testing.T) {
	f := &Fake{}
	p := &fakePreparer{f: f, answer: func(i int, _ ledger.SubmitRequest) (PrepareResult, error) {
		if i == 1 {
			return PrepareResult{}, errors.Join(ErrPrepareMovedLedger, errors.New("offset 4 before, 5 after"))
		}
		return PrepareResult{Tree: &prepared.Tree{}}, nil
	}}
	rep, err := RunWith(context.Background(), f, iouScenario(), Deps{AdminUserID: "admin", Preparer: p})
	if !errors.Is(err, ErrPrepareMovedLedger) || rep != nil {
		t.Fatalf("rep=%v err=%v, want nil report and ErrPrepareMovedLedger", rep, err)
	}
	if len(f.Submits) != 1 {
		t.Fatalf("submits=%d, want 1: the step whose prepare moved the ledger must not be submitted", len(f.Submits))
	}
	twin := &Fake{}
	if _, err := RunWith(context.Background(), twin, iouScenario(), Deps{AdminUserID: "admin", Preparer: &fakePreparer{f: twin}}); err != nil || len(twin.Submits) != 2 {
		t.Fatalf("twin: err=%v submits=%d, want both steps submitted", err, len(twin.Submits))
	}
}

// TestPrepareRecorded covers rows M10 to M12 at the record level: a
// rejected and an unavailable prepare are kept as they are, on committed
// steps; a step whose submit is rejected still carries its prepare
// answer.
func TestPrepareRecorded(t *testing.T) {
	f := &Fake{}
	p := &fakePreparer{f: f, answer: func(i int, _ ledger.SubmitRequest) (PrepareResult, error) {
		if i == 0 {
			return PrepareResult{Rejected: true}, nil
		}
		return PrepareResult{Unavailable: "no ledger decision"}, nil
	}}
	rep, err := RunWith(context.Background(), f, iouScenario(), Deps{AdminUserID: "admin", Preparer: p})
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Records[0].Prepare; got == nil || !got.Rejected || got.Tree != nil {
		t.Errorf("record 0 prepare = %+v, want Rejected", got)
	}
	if got := rep.Records[1].Prepare; got == nil || got.Unavailable != "no ledger decision" {
		t.Errorf("record 1 prepare = %+v, want Unavailable", got)
	}
	// A rejected submit keeps its prepare answer too.
	f2 := &Fake{Reject: func(ledger.SubmitRequest) error {
		return &ledger.StatusError{Status: 400, Code: "DAML_AUTHORIZATION_ERROR"}
	}}
	sc := iouScenario()
	sc.Steps[0].Fails = true
	rep2, err := RunWith(context.Background(), f2, sc, Deps{AdminUserID: "admin", Preparer: &fakePreparer{f: f2, answer: func(int, ledger.SubmitRequest) (PrepareResult, error) {
		return PrepareResult{Rejected: true}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep2.Records) == 0 || !rep2.Records[0].Rejected || rep2.Records[0].Prepare == nil || !rep2.Records[0].Prepare.Rejected {
		t.Fatalf("records = %+v", rep2.Records)
	}
}
