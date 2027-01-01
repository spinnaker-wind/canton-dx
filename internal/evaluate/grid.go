// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// This file builds the whole visibility matrix of the "cdx matrix"
// command (issue #293, criterion M2-X7; design note
// docs/design/m2-cdx-matrix.md). Every observed cell goes through
// visibilityCell (matrix.go), the same code path as a not_visible
// assertion, so the matrix can never be more optimistic than an
// assertion. Every cell is also compared with the derived projection
// through evaluator.agreement, the same rule that writes
// CDX-W-DERIVED-MISMATCH into a report (SPEC section 5, rule 1).

import (
	"fmt"
	"slices"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

// DerivedState is what one cell of the derived view says. It is a
// derived claim about the ledger model, never an observed one, so it
// has no "not visible" value at all.
type DerivedState string

// The derived cell states.
const (
	// DerivedWitness: the derive engine says the party witnesses a node
	// of the template (informee of it or of an ancestor).
	DerivedWitness DerivedState = "witness"
	// DerivedNonWitness: the derive engine says the party witnesses no
	// node of the template.
	DerivedNonWitness DerivedState = "non-witness"
	// DerivedUnavailable: the step has no derived view.
	DerivedUnavailable DerivedState = "unavailable"
	// DerivedAmbiguous: a node's template could not be matched.
	DerivedAmbiguous DerivedState = "ambiguous"
)

// DerivedCell is one cell of the derived view: the state and the SPEC
// rule 6 cases that are still open on a node of the template (sorted).
type DerivedCell struct {
	State      DerivedState
	Unverified []string
}

// GridCell is one (party, template) cell of one step.
type GridCell struct {
	// Party is the symbolic party name.
	Party string
	// Observed is the observed cell (visible, not visible, inconclusive).
	Observed MatrixCell
	// Derived is the derived view of the same cell.
	Derived DerivedCell
	// Diagnostic is the CDX-W-DERIVED-MISMATCH of this cell, with Case
	// and Divergence filled in; nil when observed and derived agree or
	// cannot be compared.
	Diagnostic *Diagnostic
}

// GridRow is one template row of one step: a cell per party, in the
// order of the parties given to BuildGrid.
type GridRow struct {
	// Template is the "Module:Entity" reference of the row.
	Template string
	Cells    []GridCell
}

// GridStep is one scenario step of the matrix.
type GridStep struct {
	// ID is the scenario step id.
	ID string
	// Status is the step's ledger outcome.
	Status StepStatus
	// Rows are the template rows, sorted by template. Only a committed
	// step has rows.
	Rows []GridRow
}

// Grid is the whole matrix.
type Grid struct {
	// Parties are the column order: the scenario's declared parties.
	Parties []string
	Steps   []GridStep
}

// Counts are the totals of a grid.
type Counts struct {
	Visible, NotVisible, Inconclusive int
	// Unexplained and Explained count the cells with a diagnostic.
	Unexplained, Explained int
	// NotRun counts the steps that did not run (each is inconclusive).
	NotRun int
	// EmptyCommitted counts committed steps with no template at all (no
	// derived view and no observed event): nothing could be shown, which
	// is inconclusive, never an empty "nothing is visible".
	EmptyCommitted int
}

// Counts returns the totals of g.
func (g Grid) Counts() Counts {
	var c Counts
	for _, st := range g.Steps {
		switch {
		case st.Status == StepNotRun:
			c.NotRun++
		case st.Status == StepCommitted && len(st.Rows) == 0:
			c.EmptyCommitted++
		}
		for _, r := range st.Rows {
			for _, cell := range r.Cells {
				switch cell.Observed.State {
				case MatrixVisible:
					c.Visible++
				case MatrixNotVisible:
					c.NotVisible++
				default:
					c.Inconclusive++
				}
				if cell.Diagnostic != nil {
					if cell.Diagnostic.Explained() {
						c.Explained++
					} else {
						c.Unexplained++
					}
				}
			}
		}
	}
	return c
}

// BuildGrid builds the matrix of in for the given parties (the column
// order). Expect blocks and invariants of in are ignored: the matrix
// shows evidence, not assertions. The template rows of a committed step
// are every template of a derived node (rollback nodes excluded) and of
// an observed event, as "Module:Entity", sorted. An observed event whose
// template id cannot be read adds no row, but it makes that party's
// absence cells AMBIGUOUS-TEMPLATE (inconclusive), never "not visible".
// Evidence that breaks the contract of Evaluate, an empty or repeated
// party, is refused with ErrInvalidEvidence and an empty grid.
func BuildGrid(in Input, parties []string) (Grid, error) {
	return buildGrid(in, parties, fullGuards)
}

func buildGrid(in Input, parties []string, cfg config) (Grid, error) {
	if err := checkInput(in, cfg); err != nil {
		return Grid{}, err
	}
	seen := map[string]bool{}
	for _, p := range parties {
		if p == "" || seen[p] {
			return Grid{}, fmt.Errorf("%w: the matrix parties are empty or repeated", ErrInvalidEvidence)
		}
		seen[p] = true
	}
	e := evaluator{cfg: cfg, verified: map[string]bool{}, caseID: in.Case, allow: in.Divergences}
	for _, c := range in.VerifiedCases {
		e.verified[c] = true
	}
	g := Grid{Parties: slices.Clone(parties)}
	for _, st := range in.Steps {
		gs := GridStep{ID: st.ID, Status: st.Evidence.Status}
		if st.Evidence.Status == StepCommitted {
			for _, ref := range stepTemplates(st.Evidence) {
				row := GridRow{Template: ref}
				for _, p := range parties {
					cell, err := visibilityCell(st.Evidence, p, ref, in.VerifiedCases, cfg)
					if err != nil {
						return Grid{}, err
					}
					dv := e.derivedView(st.Evidence.Derived, p, ref)
					gc := GridCell{Party: p, Observed: cell, Derived: DerivedCell{State: DerivedState(dv.state), Unverified: e.open(dv)}}
					if d, ok := e.agreement(st.ID, st.Evidence, p, ref); ok {
						d = e.explain(d)
						gc.Diagnostic = &d
					}
					row.Cells = append(row.Cells, gc)
				}
				gs.Rows = append(gs.Rows, row)
			}
		}
		g.Steps = append(g.Steps, gs)
	}
	return g, nil
}

// stepTemplates returns the sorted "Module:Entity" names of every
// derived node (not a rollback node) and every observed event of ev.
func stepTemplates(ev StepEvidence) []string {
	var out []string
	add := func(t Template) {
		if s, ok := artifact.ShortTemplate(t.ID); ok {
			out = append(out, s)
		}
	}
	if ev.Derived != nil {
		for _, n := range ev.Derived.Result.Nodes {
			if n.Kind != derive.KindRollback {
				add(ev.Derived.Templates[n.ID])
			}
		}
		// A template fetched by key gets a matrix row even when no
		// observed event or comparison-tree node names it, so the
		// matrix shows its C-07 verdict.
		for _, t := range ev.Derived.KeyFetches {
			add(t)
		}
	}
	for _, r := range ev.Reads {
		for _, t := range r.Events {
			add(t)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
