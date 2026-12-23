// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

import "fmt"

// MatrixState is what one cell of the visibility matrix (the party by
// template table of the planned "cdx matrix" command) may say.
type MatrixState string

// The three cell states. There is no fourth: a cell the evidence cannot
// decide is MatrixInconclusive and is never drawn as MatrixNotVisible
// (issue #291: "cdx matrix must never render an inconclusive result as
// not visible").
const (
	// MatrixVisible: the party's stream held an event of the template.
	// This is the observed oracle (SPEC section 5, rule 1): a false
	// "visible" is the safe direction, so it needs no other source.
	MatrixVisible MatrixState = "visible"
	// MatrixNotVisible: every condition of a not_visible pass holds
	// (rules 1 and 2, and no open unverified case).
	MatrixNotVisible MatrixState = "not visible"
	// MatrixInconclusive: anything else.
	MatrixInconclusive MatrixState = "inconclusive"
)

// MatrixCell is one rendered cell: a state and, for an inconclusive
// cell, the reason code that explains it (the same codes as an
// assertion's reason, for example INCOMPLETE-READ:TIMEOUT).
type MatrixCell struct {
	State MatrixState
	// Reason is empty unless State is MatrixInconclusive.
	Reason string
}

// VisibilityCell decides the matrix cell of (party, ref) for one step.
// It applies exactly the rules of a not_visible assertion, through the
// same code path (evaluator.absent), so the matrix can never be more
// optimistic than an assertion: observed presence is "visible"; a pass
// of the not_visible rules is "not visible"; every other outcome,
// including a step that was rejected or did not run, a read that did
// not complete, an unconfirmed commit, a missing derived view, a
// derived witness that the read does not show, and an open unverified
// case, is "inconclusive" with the reason.
//
// ref is "Module:Entity" or "#<package name>:Module:Entity"; verified
// is Input.VerifiedCases. Malformed evidence, party or ref is refused
// with ErrInvalidEvidence and a zero cell.
func VisibilityCell(ev StepEvidence, party, ref string, verified []string) (MatrixCell, error) {
	return visibilityCell(ev, party, ref, verified, fullGuards)
}

// visibilityCell is VisibilityCell with switchable guards, for the
// guard mutation tests.
func visibilityCell(ev StepEvidence, party, ref string, verified []string, cfg config) (MatrixCell, error) {
	in := Input{Steps: []Step{{ID: "cell", Evidence: ev}}, VerifiedCases: verified}
	if err := checkInput(in, cfg); err != nil {
		return MatrixCell{}, err
	}
	if cfg.shape && (party == "" || !validRef(ref)) {
		return MatrixCell{}, fmt.Errorf("%w: the matrix cell needs a party and a template reference", ErrInvalidEvidence)
	}
	e := evaluator{cfg: cfg, verified: map[string]bool{}}
	for _, c := range verified {
		e.verified[c] = true
	}
	o, reason, _ := e.absent(ev, party, ref)
	switch {
	case o == "pass":
		return MatrixCell{State: MatrixNotVisible}, nil
	case reason == ReasonObservedPresent:
		return MatrixCell{State: MatrixVisible}, nil
	}
	return MatrixCell{State: MatrixInconclusive, Reason: reason}, nil
}
