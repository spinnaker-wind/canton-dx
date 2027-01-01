// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package fromprepared turns one decoded prepared transaction
// (internal/prepared, M3 S5, issue #68) into the input of the derive
// engine (internal/derive), and checks that the prepared tree is the same
// transaction as the step's committed LEDGER_EFFECTS events before the
// derived view is trusted. It is M3 plan slice S10 (issue #313); the
// design note is docs/design/m3-s10-steps-derived.md.
//
// Why it exists. Until S10 the derived view of a "cdx test" step was
// built from the committed LEDGER_EFFECTS events, which carry no choice
// observers. cmd/cdx therefore inferred an exercise's choice observers
// from the parties that observed it (decision D-1), so for the exercise
// node itself the observed-versus-derived agreement check compared the
// observation with itself (independent security review M2 finding F1). The prepared
// transaction carries choice_observers as a declared proto field, so the
// derived view can now be computed independently of what any reader
// observed.
//
// The three rules this package enforces, each pinned by a test:
//
//  1. Declared fields only (design note section 3). Every party set of a
//     derive.Node comes from a declared field of prepared.Node:
//     Signatories, Stakeholders (contract observers are stakeholders minus
//     signatories), ActingParties, ChoiceObservers and KeyMaintainers, plus
//     Kind, Consuming, InterfaceID, InRollback, ByKey, QueryExhaustive,
//     QueryFound, TemplateID, PackageName and Children for the shape. No participant-computed list (for example a
//     committed event's witnessParties) and no observation is ever read.
//     TestDeclaredFieldsOnly scans this package's source with go/ast and
//     fails on any other prepared.Node field.
//  2. A deterministic mapping (design note section 4). The committed
//     effects of the prepared tree, in pre-order, must match the committed
//     events sorted by nodeId, one to one, on kind, template, parent,
//     choice, consuming flag, interface presence, acting parties and
//     create stakeholders. Any unmapped, extra or disagreeing node is
//     ErrUnmapped. The rule depends on list order only, never on the
//     prepared node_id strings.
//  3. Two trees (design note section 3). The report tree is the full
//     ledger-model projection (fetch, key-query and rollback nodes
//     included). The comparison tree is the same tree without fetch nodes,
//     because the observed source never carries fetch events (decision D-3,
//     kept); a rollback left with no child is dropped with them.
//
// The package is pure: it reads no file, starts nothing and makes no
// network call. Errors name nodes by index and rule number only, never by
// text taken from the ledger.
package fromprepared

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
)

// ErrUnmapped is returned by Map when the prepared tree and the committed
// events are not the same transaction under the mapping rule (design
// note section 4). The caller must then give the step no derived view and
// report it inconclusive (exit 6), never pass.
var ErrUnmapped = errors.New("fromprepared: the prepared tree does not map onto the committed events")

// ErrNoTree is returned when the prepared tree is nil or has no root.
var ErrNoTree = errors.New("fromprepared: no prepared tree")

// Committed is one CreatedEvent or ExercisedEvent of the step's committed
// LEDGER_EFFECTS events, reduced to the fields the mapping compares. The
// caller (cmd/cdx/testevaluate.go) fills it from the submit response.
type Committed struct {
	// Created is true for a CreatedEvent, false for an ExercisedEvent.
	Created bool
	// NodeID is the event's nodeId; LastDescendantNodeID its
	// lastDescendantNodeId (equal to NodeID for a create or a leaf).
	NodeID, LastDescendantNodeID int64
	// TemplateID is the event's templateId ("<package>:Module:Entity").
	TemplateID string
	// PackageName is the event's packageName, or "" when absent.
	PackageName string
	// Choice is an exercise's choice name; "" for a create.
	Choice string
	// Consuming is an exercise's consuming flag.
	Consuming bool
	// Interface is true when an exercise's interfaceId is set.
	Interface bool
	// ActingParties are an exercise's acting parties (ledger ids).
	ActingParties []string
	// Signatories and Observers are a create's stakeholder lists (ledger
	// ids). HasStakeholders says the event carried both lists (the independent security reviewer
	// PR #308 LOW-2); only then are they compared.
	Signatories, Observers []string
	HasStakeholders        bool
}

// Template is the template of one node of a built tree, keyed by the
// node id used in the tree.
type Template struct {
	// ID is the prepared node's template_id ("package_id:Module:Entity").
	ID string
	// PackageName is the prepared node's package_name.
	PackageName string
}

// Trees is what Build returns for one step.
type Trees struct {
	// Report is the full ledger-model tree (every prepared node kind).
	// Its derive result is the step's Report v1 steps[].derived value.
	Report derive.Tx
	// Compare is Report without fetch nodes (decision D-3): the tree the
	// assertion evaluator compares with the observed reads.
	Compare derive.Tx
	// Templates maps every non-rollback node id of Compare (and of
	// Report) to its template.
	Templates map[string]Template
}

// Options switches parts of Build. Production uses the zero value.
type Options struct {
	// DropChoiceObservers builds every exercise without its choice
	// observers. It exists only for the mutation test that proves the
	// prepared choice-observer source is needed (issue #313 acceptance:
	// "removing the prepared-tree choice-observer source makes a test
	// fail"). Production never sets it.
	DropChoiceObservers bool
}

// effect is one committed effect of the prepared tree: a create or an
// exercise outside any rollback subtree, with the index (in the effects
// list) of its nearest effect ancestor, or -1.
type effect struct {
	node   *prepared.Node
	parent int
}

// effects walks t in pre-order (roots in transaction order, then each
// node's children in transaction order) and returns its committed
// effects. Fetch, query_by_key and rollback nodes, and every node inside
// a rollback, are skipped (design note section 4, prepared side P).
func effects(t *prepared.Tree) []effect {
	var out []effect
	// walk visits n whose nearest kept ancestor has index parent.
	var walk func(n *prepared.Node, parent int)
	walk = func(n *prepared.Node, parent int) {
		if n.InRollback || n.Kind == "rollback" {
			return
		}
		switch n.Kind {
		case "create", "exercise":
		default:
			return
		}
		out = append(out, effect{node: n, parent: parent})
		self := len(out) - 1
		for _, c := range n.Children {
			walk(c, self)
		}
	}
	for _, r := range t.Roots {
		walk(r, -1)
	}
	return out
}

// committedParents returns, for every event of cs (already sorted by
// NodeID), the index of its parent event, or -1: the nearest earlier
// exercise whose [NodeID, LastDescendantNodeID] range holds it (design
// note section 4, committed side C).
func committedParents(cs []Committed) []int {
	parents := make([]int, len(cs))
	var stack []int
	for i, c := range cs {
		for len(stack) > 0 && cs[stack[len(stack)-1]].LastDescendantNodeID < c.NodeID {
			stack = stack[:len(stack)-1]
		}
		parents[i] = -1
		if len(stack) > 0 {
			parents[i] = stack[len(stack)-1]
		}
		if !c.Created && c.LastDescendantNodeID > c.NodeID {
			stack = append(stack, i)
		}
	}
	return parents
}

// sameSet reports whether a and b hold the same parties, ignoring order
// and repeats.
func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

// observersOf returns the contract observers of a prepared node:
// stakeholders minus signatories, sorted, without repeats.
func observersOf(n *prepared.Node) []string {
	var out []string
	for _, p := range n.Stakeholders {
		if !slices.Contains(n.Signatories, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// unmapped is the ErrUnmapped error for node index i and rule number r of
// the design note's section 4 list (0 for the length rule).
func unmapped(i, r int, what string) error {
	return fmt.Errorf("%w: committed node #%d: rule %d (%s)", ErrUnmapped, i, r, what)
}

// Map checks the mapping rule of the design note, section 4, and returns,
// for every committed effect of t in pre-order, the committed node id it
// maps to (as a map from the prepared node to the id string).
//
// t is the decoded prepared tree of the step. cs are the step's committed
// events in any order; Map sorts a copy by NodeID.
//
// The error is ErrNoTree for a nil or empty tree, and ErrUnmapped (with a
// node index and rule number) when the two lists differ in length or any
// pair disagrees on kind (1), template (2), parent (3), exercise choice,
// consuming flag, interface presence or acting parties (4), or create
// signatories or observers (5). Contract ids are not compared: a contract
// created in the same transaction has a local id when prepared and a
// suffixed id when committed.
func Map(t *prepared.Tree, cs []Committed) (map[*prepared.Node]string, error) {
	if t == nil || len(t.Roots) == 0 {
		return nil, ErrNoTree
	}
	sorted := slices.Clone(cs)
	slices.SortStableFunc(sorted, func(a, b Committed) int {
		switch {
		case a.NodeID < b.NodeID:
			return -1
		case a.NodeID > b.NodeID:
			return 1
		}
		return 0
	})
	ps := effects(t)
	if len(ps) != len(sorted) {
		return nil, unmapped(min(len(ps), len(sorted)), 0, "the prepared tree and the committed events have a different number of nodes")
	}
	parents := committedParents(sorted)
	out := make(map[*prepared.Node]string, len(ps))
	for i, p := range ps {
		c := sorted[i]
		n := p.node
		if (n.Kind == "create") != c.Created {
			return nil, unmapped(i, 1, "kind")
		}
		pt, okP := artifact.ShortTemplate(n.TemplateID)
		ct, okC := artifact.ShortTemplate(c.TemplateID)
		if !okP || !okC || pt != ct || (c.PackageName != "" && c.PackageName != n.PackageName) {
			return nil, unmapped(i, 2, "template")
		}
		if p.parent != parents[i] {
			return nil, unmapped(i, 3, "parent")
		}
		if !c.Created {
			if n.Choice != c.Choice || n.Consuming != c.Consuming || (n.InterfaceID != "") != c.Interface || !sameSet(n.ActingParties, c.ActingParties) {
				return nil, unmapped(i, 4, "exercise choice, consuming flag, interface or acting parties")
			}
		} else {
			// Fail closed (independent security review of PR #308 LOW-2 stance): a committed
			// create without both stakeholder lists cannot be compared.
			if !c.HasStakeholders || !sameSet(n.Signatories, c.Signatories) || !sameSet(observersOf(n), c.Observers) {
				return nil, unmapped(i, 5, "create signatories or observers")
			}
		}
		out[n] = strconv.FormatInt(c.NodeID, 10)
	}
	return out, nil
}

// Build maps t onto cs (Map) and builds the report and comparison trees.
//
// party maps a ledger party id to the name used in the trees: the
// identity for the report value, the scenario's symbolic names for the
// evaluator. A mapped node takes the committed node id; any other node
// (fetch, key query, rollback, or a node inside a rollback) takes
// "p<pre-order index>", which can never equal a decimal id.
//
// The error is Map's error; a tree Build returns has not yet been checked
// by derive.Derive, which the caller runs (and whose refusal also means
// "no derived view").
func Build(t *prepared.Tree, cs []Committed, party func(string) string, opt Options) (Trees, error) {
	ids, err := Map(t, cs)
	if err != nil {
		return Trees{}, err
	}
	tr := Trees{Templates: map[string]Template{}}
	seq := 0
	names := func(in []string) []string {
		if len(in) == 0 {
			return nil
		}
		out := make([]string, 0, len(in))
		for _, p := range in {
			out = append(out, party(p))
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	// conv converts one prepared node and its subtree. The second result
	// is the comparison-tree node, and keep says whether it exists there.
	var conv func(n *prepared.Node) (rep derive.Node, cmp derive.Node, keep bool)
	conv = func(n *prepared.Node) (derive.Node, derive.Node, bool) {
		id, ok := ids[n]
		if !ok {
			id = "p" + strconv.Itoa(seq)
		}
		seq++
		d := derive.Node{ID: id}
		switch n.Kind {
		case "create":
			d.Kind = derive.KindCreate
			d.Signatories, d.Observers = names(n.Signatories), names(observersOf(n))
		case "exercise":
			d.Kind = derive.KindExercise
			d.Signatories, d.Observers = names(n.Signatories), names(observersOf(n))
			d.Actors = names(n.ActingParties)
			if !opt.DropChoiceObservers {
				d.ChoiceObservers = names(n.ChoiceObservers)
			}
			d.Consuming, d.Interface = n.Consuming, n.InterfaceID != ""
			d.KeyMaintainers = names(n.KeyMaintainers)
			d.ByKey = n.ByKey
		case "fetch":
			d.Kind = derive.KindFetch
			d.Signatories, d.Observers = names(n.Signatories), names(observersOf(n))
			d.Actors = names(n.ActingParties)
			d.KeyMaintainers = names(n.KeyMaintainers)
			d.ByKey = n.ByKey
		case "query_by_key":
			d.Kind = derive.KindLookupByKey
			d.KeyMaintainers = names(n.KeyMaintainers)
			d.LookupExhaustive = n.QueryExhaustive
			d.LookupFound = n.QueryFound
		default:
			// "rollback": the decoder knows no other kind.
			d.Kind = derive.KindRollback
		}
		if d.Kind != derive.KindRollback {
			tr.Templates[id] = Template{ID: n.TemplateID, PackageName: n.PackageName}
		}
		c := d
		c.Children = nil
		for _, ch := range n.Children {
			r, k, keep := conv(ch)
			d.Children = append(d.Children, r)
			if keep {
				c.Children = append(c.Children, k)
			}
		}
		keep := d.Kind != derive.KindFetch && (d.Kind != derive.KindRollback || len(c.Children) > 0)
		return d, c, keep
	}
	for _, r := range t.Roots {
		rep, cmp, keep := conv(r)
		tr.Report.Roots = append(tr.Report.Roots, rep)
		if keep {
			tr.Compare.Roots = append(tr.Compare.Roots, cmp)
		}
	}
	return tr, nil
}
