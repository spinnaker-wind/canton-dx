// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package derive computes the ledger-model projection of a transaction:
// for every node, the parties that are informees of it and the parties
// that witness it. It is criterion M2-X2 (issue #288).
//
// Derive is pure: it starts no sandbox, reads no file and makes no
// network call. Its rules come from SPEC-cdx-v0.3.md section 5,
// "Derived projection rules (ledger model)", and live in one table,
// [rules], plus a separate witness-closure stage. The design note
// docs/design/m2-x2-derive-engine.md holds the expected-result oracle
// table that derive_oracle_test.go implements row by row, and the
// mutation tests there remove each rule in turn (and the closure stage)
// to prove every rule is needed.
//
// Derive is fail closed: a malformed tree returns a sentinel error and
// an empty Result, never a partial one. Error text names a node by its
// pre-order index only, so no input string is ever echoed.
package derive

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/partyid"
)

// Kind is the kind of a transaction node.
type Kind string

// The node kinds of the Daml ledger model that the engine knows.
const (
	// KindCreate creates a contract.
	KindCreate Kind = "create"
	// KindExercise exercises a choice; it may have children.
	KindExercise Kind = "exercise"
	// KindFetch fetches a contract inside a choice body.
	KindFetch Kind = "fetch"
	// KindLookupByKey looks a contract up by key (SPEC rule 6: C-07).
	KindLookupByKey Kind = "lookupByKey"
	// KindRollback wraps a rolled-back subtree (SPEC rule 6: C-08).
	KindRollback Kind = "rollback"
)

// Unverified-semantics case ids (SPEC section 5, rule 6).
const (
	// CaseInterface marks an interface exercise and its subtree.
	CaseInterface = "C-06"
	// CaseKeyLookup marks a key lookup.
	CaseKeyLookup = "C-07"
	// CaseRollback marks a rollback node and everything inside it.
	CaseRollback = "C-08"
)

// Limits that bound the work Derive does on any input.
const (
	// MaxNodes is the largest number of nodes in one transaction.
	MaxNodes = 10000
	// MaxDepth is the deepest nesting allowed; a root has depth 1.
	MaxDepth = 128
	// MaxPartyLen is the longest party string accepted, in characters.
	// It equals partyid.MaxLen, the Canton 3.7.4 Daml-LF Party limit of
	// 255 (it was 256 bytes before the grammar check was added).
	MaxPartyLen = partyid.MaxLen
	// MaxParties is the largest number of distinct parties one
	// transaction may name, across every party list of every node.
	// Because every single list is a subset of that set, it is also the
	// cap on the length of any one list (signatories, observers,
	// actors, choice observers or key maintainers), and that per-list
	// check runs before the list's entries are hashed, so a huge list
	// is refused in time proportional to one length compare.
	//
	// Why it exists: witness closure copies a node's witnesses into
	// every descendant, so the memory of a result grows with
	// (nodes x distinct parties). Without a cap, 400 choice observers
	// on a root with 9,999 children cost about 567 MB and 1.24 s
	// (measured in the review of PR #303). With the cap, the worst
	// case is MaxNodes x MaxParties witness entries; the test
	// TestMaxPartiesBoundsWork pins the time and allocation of that
	// worst case. 256 is far above any corpus case (the largest names
	// six parties) and above a realistic Daml transaction. Exceeding
	// it returns ErrTooLarge, like MaxNodes and MaxDepth.
	MaxParties = 256
)

// Sentinel errors; match them with errors.Is.
var (
	// ErrInvalidTx is a transaction with no roots or a rollback root.
	ErrInvalidTx = errors.New("derive: invalid transaction")
	// ErrInvalidNode is a node with a bad id or kind, a missing
	// required field, or a field its kind does not have.
	ErrInvalidNode = errors.New("derive: invalid node")
	// ErrInvalidParty is an empty, overlong, control-character or
	// repeated party in one list.
	ErrInvalidParty = errors.New("derive: invalid party")
	// ErrTooLarge is a tree over MaxNodes, MaxDepth or MaxParties.
	ErrTooLarge = errors.New("derive: transaction too large")
)

// Node is one node of a transaction tree. Which fields a kind may set
// is checked by Derive (see the design note, section 4).
type Node struct {
	// ID names the node; it must be non-empty and unique in the tree.
	ID string
	// Kind is the node kind.
	Kind Kind
	// Signatories are the contract's signatories (create, exercise,
	// fetch).
	Signatories []string
	// Observers are the contract's observers (create, exercise, fetch).
	Observers []string
	// Actors are the acting parties (exercise, fetch).
	Actors []string
	// ChoiceObservers are the exercised choice's observers (exercise).
	ChoiceObservers []string
	// Consuming says an exercise archives its contract (exercise).
	Consuming bool
	// Interface says an exercise goes through an interface (exercise).
	Interface bool
	// KeyMaintainers are the maintainers of a looked-up key (lookup, and
	// optionally fetch or exercise on a keyed contract).
	KeyMaintainers []string
	// ByKey says the contract was resolved by key (fetch, exercise).
	ByKey bool
	// LookupExhaustive says a lookupByKey (QueryByKey) query was exhaustive
	// (did not stop early at a cap). Zero value false fails closed as C-07.
	LookupExhaustive bool
	// LookupFound says a lookupByKey (QueryByKey) query returned at least
	// one contract id (positive lookup). A positive lookup is decided.
	LookupFound bool
	// Children are the nested nodes, in order (exercise, rollback).
	Children []Node
}

// Tx is one transaction: its root nodes, in order.
type Tx struct {
	Roots []Node
}

// NodeResult is the derived projection of one node.
type NodeResult struct {
	// ID and Kind are copied from the node.
	ID   string
	Kind Kind
	// Parent is the parent's ID, empty for a root.
	Parent string
	// Depth is 1 for a root.
	Depth int
	// Informees are the parties the node's own rules inform.
	Informees []string
	// Witnesses are the informees of the node and of every ancestor.
	Witnesses []string
	// ViaAncestor are the witnesses that are not informees: the
	// parties that see the node only through an ancestor (divulgence).
	ViaAncestor []string
	// Unverified lists the rule-6 cases affecting the node.
	Unverified []string
	// ByKey is true when this Fetch or Exercise node resolved its contract
	// by key. Its C-07 case still makes assertions inconclusive, but the
	// agreement check keeps comparing this node as it did before such
	// nodes were marked C-07, so no earlier mismatch diagnostic is lost.
	// It is internal to evaluation and is not written to reports.
	ByKey bool `json:"-"`
}

// Result is the projection of a whole transaction.
type Result struct {
	// Nodes are the per-node results in pre-order.
	Nodes []NodeResult
	// RootInformees is the union of the informees of the roots.
	RootInformees []string
	// Witnesses is the union of every node's witnesses.
	Witnesses []string
}

// ReportDerived is the Report v1 "steps[].derived" value of the result:
// informees are the root informees, witnesses every witness. Empty
// lists are nil so they are omitted from JSON.
//
// The Report v1 "derived" object has no field for the rule-6
// unverified cases (C-06, C-07, C-08) or for the via-ancestor parties
// (C-05), so they are not in this value. They are not lost: the
// assertion evaluator (internal/evaluate) reads NodeResult.Unverified
// and NodeResult.ViaAncestor of the target nodes and turns every
// affected assertion inconclusive with reason
// UNVERIFIED-SEMANTICS:<case>, listing the cases in its evidence.
func (r Result) ReportDerived() *artifact.Derived {
	return &artifact.Derived{Informees: nilIfEmpty(r.RootInformees), Witnesses: nilIfEmpty(r.Witnesses)}
}

// rule is one row of the ledger-model rule table: when applies holds
// for a node, the parties returned by parties are informees of it.
type rule struct {
	name    string
	applies func(Node) bool
	parties func(Node) []string
}

func isKind(k Kind) func(Node) bool { return func(n Node) bool { return n.Kind == k } }

func sigs(n Node) []string            { return n.Signatories }
func obs(n Node) []string             { return n.Observers }
func actors(n Node) []string          { return n.Actors }
func choiceObservers(n Node) []string { return n.ChoiceObservers }
func maintainers(n Node) []string     { return n.KeyMaintainers }

// rules is the informee table of SPEC section 5. A rollback matches no
// row and so has no informees. Order does not matter.
var rules = []rule{
	{"create.signatories", isKind(KindCreate), sigs},
	{"create.observers", isKind(KindCreate), obs},
	{"exercise.signatories", isKind(KindExercise), sigs},
	{"exercise.actors", isKind(KindExercise), actors},
	{"exercise.choiceObservers", isKind(KindExercise), choiceObservers},
	{"exercise.consuming.observers", func(n Node) bool { return n.Kind == KindExercise && n.Consuming }, obs},
	{"fetch.signatories", isKind(KindFetch), sigs},
	{"fetch.actors", isKind(KindFetch), actors},
	{"lookupByKey.maintainers", isKind(KindLookupByKey), maintainers},
}

// config is the engine configuration; the mutation tests change it.
type config struct {
	rules   []rule
	closure bool
}

// Derive validates tx and returns its projection, or a sentinel error
// and an empty Result.
func Derive(tx Tx) (Result, error) {
	return derive(tx, config{rules: rules, closure: true})
}

func derive(tx Tx, cfg config) (Result, error) {
	if err := validate(tx); err != nil {
		return Result{}, err
	}
	w := walker{cfg: cfg}
	for _, root := range tx.Roots {
		w.visit(root, "", 1, nil, nil)
	}
	res := Result{Nodes: w.out}
	roots, all := map[string]bool{}, map[string]bool{}
	for _, nr := range w.out {
		if nr.Depth == 1 {
			for _, p := range nr.Informees {
				roots[p] = true
			}
		}
		for _, p := range nr.Witnesses {
			all[p] = true
		}
	}
	res.RootInformees, res.Witnesses = sortedKeys(roots), sortedKeys(all)
	return res, nil
}

// walker does the pre-order walk once the tree is known to be valid.
type walker struct {
	cfg config
	out []NodeResult
}

func (w *walker) visit(n Node, parent string, depth int, parentWitnesses, inherited []string) {
	// The sets below are built as sorted, repeat-free slices rather
	// than maps. Witness closure copies a parent's witnesses into every
	// child, so a per-node map would allocate (nodes x parties) hash
	// buckets; sorted slices keep the cost to one slice per list per
	// node (see MaxParties).
	//
	// inf is the node's informees: the union of the parties of every
	// rule that applies to it.
	var inf []string
	for _, r := range w.cfg.rules {
		if r.applies(n) {
			inf = append(inf, r.parties(n)...)
		}
	}
	slices.Sort(inf)
	inf = slices.Compact(inf)
	// witnesses is inf merged with the parent's witnesses (closure),
	// or inf alone when the closure stage is switched off.
	witnesses := inf
	if w.cfg.closure {
		witnesses = mergeSorted(parentWitnesses, inf)
	}
	// via is every witness that is not an informee. Every informee is
	// a witness, so its exact length is known and it is allocated once.
	var via []string
	if n := len(witnesses) - len(inf); n > 0 {
		via = make([]string, 0, n)
	}
	for _, p := range witnesses {
		if _, found := slices.BinarySearch(inf, p); !found {
			via = append(via, p)
		}
	}
	// Empty sets are stored as nil so they are omitted from JSON. The
	// slices are already fresh (built above), so they are not copied
	// again: a second copy per node would add another
	// (nodes x parties) allocation.
	if len(witnesses) == 0 {
		witnesses = nil
	}
	if len(inf) == 0 {
		inf = nil
	}
	// unv is what this node passes down: interface and rollback mark
	// their whole subtree; a key lookup is a leaf.
	unv := slices.Clone(inherited)
	// Interface exercises use the same informee rules as template
	// exercises (Canton Node.Exercise.informeesOfNode does not depend
	// on interfaceId). The prepared node records signatories,
	// stakeholders, acting parties, choice observers and consuming.
	// They are therefore not marked C-06.
	if n.Kind == KindRollback {
		unv = addCase(unv, CaseRollback)
	}
	own := slices.Clone(unv)
	keyUnv := nodeKeyUnverified(n)
	if keyUnv {
		own = addCase(own, CaseKeyLookup)
	}
	w.out = append(w.out, NodeResult{
		ID: n.ID, Kind: n.Kind, Parent: parent, Depth: depth,
		Informees: inf, Witnesses: witnesses, ViaAncestor: via, Unverified: own,
		ByKey: n.ByKey || (keyUnv && (n.Kind == KindFetch || n.Kind == KindExercise)),
	})
	for _, c := range n.Children {
		w.visit(c, n.ID, depth+1, witnesses, unv)
	}
}

// mergeSorted returns a new sorted, repeat-free slice holding every
// element of a and b, which must each be sorted and repeat-free. The
// result never aliases a or b, so no two NodeResults share a backing
// array and a caller may change one without changing another.
func mergeSorted(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] < b[j]:
			out = append(out, a[i])
			i++
		case a[i] > b[j]:
			out = append(out, b[j])
			j++
		default:
			out = append(out, a[i])
			i, j = i+1, j+1
		}
	}
	out = append(out, a[i:]...)
	return append(out, b[j:]...)
}

// nodeKeyUnverified reports whether a node still requires the C-07
// unverified-semantics gate.
//
//   - KindFetch / KindExercise with ByKey: decided when KeyMaintainers is
//     non-empty and every maintainer is a signatory (Daml ledger model:
//     maintainers are always signatories, so Fetch/Exercise informees
//     already include them). Otherwise fails closed as C-07.
//   - KindFetch / KindExercise without ByKey: if KeyMaintainers is present
//     and contains any party outside Signatories, fails closed as C-07 even
//     though by_key is unset.
//   - KindLookupByKey: decided for an exhaustive lookup, and for a positive
//     lookup that is not exhaustive. Canton Node.QueryByKey.informeesOfNode
//     is the key's maintainers, independent of the result and of the
//     exhaustive flag. A non-exhaustive lookup with an empty result stays C-07.
func nodeKeyUnverified(n Node) bool {
	switch n.Kind {
	case KindLookupByKey:
		// Exhaustive lookups are decided, and so is a positive lookup that
		// is not exhaustive. A non-exhaustive lookup with an empty result
		// stays C-07.
		return !n.LookupExhaustive && !n.LookupFound
	case KindFetch, KindExercise:
		if n.ByKey {
			return len(n.KeyMaintainers) == 0 || !isSubset(n.KeyMaintainers, n.Signatories)
		}
		if len(n.KeyMaintainers) > 0 && !isSubset(n.KeyMaintainers, n.Signatories) {
			return true
		}
		return false
	default:
		return false
	}
}

func isSubset(sub, sup []string) bool {
	for _, p := range sub {
		if !slices.Contains(sup, p) {
			return false
		}
	}
	return true
}

func addCase(list []string, c string) []string {
	if !slices.Contains(list, c) {
		list = append(list, c)
		slices.Sort(list)
	}
	return list
}

// validate checks the whole tree before any derivation.
func validate(tx Tx) error {
	if len(tx.Roots) == 0 {
		return fmt.Errorf("%w: no roots", ErrInvalidTx)
	}
	for i, r := range tx.Roots {
		if r.Kind == KindRollback {
			return fmt.Errorf("%w: root %d is a rollback", ErrInvalidTx, i)
		}
	}
	v := validator{ids: map[string]bool{}, parties: map[string]bool{}}
	for _, r := range tx.Roots {
		if err := v.node(r, 1); err != nil {
			return err
		}
	}
	return nil
}

// validator walks the tree once, before any derivation, and keeps the
// state that spans nodes.
type validator struct {
	// ids is the set of node ids already seen (ids must be unique).
	ids map[string]bool
	// count is the number of nodes visited so far (pre-order).
	count int
	// parties is the set of distinct parties named anywhere in the
	// tree so far; its size is capped at MaxParties.
	parties map[string]bool
}

func (v *validator) node(n Node, depth int) error {
	idx := v.count
	v.count++
	if v.count > MaxNodes {
		return fmt.Errorf("%w: more than %d nodes", ErrTooLarge, MaxNodes)
	}
	if depth > MaxDepth {
		return fmt.Errorf("%w: deeper than %d", ErrTooLarge, MaxDepth)
	}
	bad := func(what string) error { return fmt.Errorf("%w: node #%d: %s", ErrInvalidNode, idx, what) }
	if n.ID == "" {
		return bad("empty id")
	}
	if v.ids[n.ID] {
		return bad("repeated id")
	}
	v.ids[n.ID] = true
	lists := map[string][]string{"signatories": n.Signatories, "observers": n.Observers, "actors": n.Actors,
		"choiceObservers": n.ChoiceObservers, "keyMaintainers": n.KeyMaintainers}
	for _, name := range []string{"signatories", "observers", "actors", "choiceObservers", "keyMaintainers"} {
		// The length check comes first so an oversized list is refused
		// before any of its entries is examined or hashed.
		if len(lists[name]) > MaxParties {
			return fmt.Errorf("%w: node #%d %s: more than %d parties", ErrTooLarge, idx, name, MaxParties)
		}
		if err := checkParties(lists[name]); err != nil {
			return fmt.Errorf("%w: node #%d %s", err, idx, name)
		}
		for _, p := range lists[name] {
			v.parties[p] = true
		}
		if len(v.parties) > MaxParties {
			return fmt.Errorf("%w: more than %d distinct parties", ErrTooLarge, MaxParties)
		}
	}
	has := func(name string) bool { return len(lists[name]) > 0 }
	// allowed lists the party fields and flags each kind may set;
	// required lists the party fields it must set.
	var allowed, required []string
	children, consumingOK := false, false
	switch n.Kind {
	case KindCreate:
		allowed, required = []string{"signatories", "observers"}, []string{"signatories"}
	case KindExercise:
		allowed = []string{"signatories", "observers", "actors", "choiceObservers", "keyMaintainers"}
		required, children, consumingOK = []string{"signatories", "actors"}, true, true
	case KindFetch:
		allowed, required = []string{"signatories", "observers", "actors", "keyMaintainers"}, []string{"signatories", "actors"}
	case KindLookupByKey:
		allowed, required = []string{"keyMaintainers"}, []string{"keyMaintainers"}
	case KindRollback:
		children = true
		if len(n.Children) == 0 {
			return bad("rollback with no children")
		}
	default:
		return bad("unknown kind")
	}
	for _, name := range []string{"signatories", "observers", "actors", "choiceObservers", "keyMaintainers"} {
		if has(name) && !slices.Contains(allowed, name) {
			return bad(name + " not allowed for this kind")
		}
	}
	for _, name := range required {
		if !has(name) {
			return bad("missing " + name)
		}
	}
	if !consumingOK && (n.Consuming || n.Interface) {
		return bad("consuming or interface on a non-exercise")
	}
	if n.ByKey && n.Kind != KindFetch && n.Kind != KindExercise {
		return bad("byKey on a node that is not a fetch or exercise")
	}
	if (n.LookupExhaustive || n.LookupFound) && n.Kind != KindLookupByKey {
		return bad("lookup flags on a node that is not a lookupByKey")
	}
	if !children && len(n.Children) > 0 {
		return bad("children not allowed for this kind")
	}
	for _, c := range n.Children {
		if err := v.node(c, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// checkParties refuses a party that is not an acceptable Daml-LF party
// identifier (internal/partyid: empty, whitespace only, longer than
// MaxPartyLen, or containing a character outside the grammar, which
// includes control characters and every non-ASCII character), or a party
// repeated in one list. Direct callers of Derive are covered because
// every node list passes through here.
func checkParties(list []string) error {
	seen := map[string]bool{}
	for _, p := range list {
		if why := partyid.Problem(p); why != "" {
			return fmt.Errorf("%w: %s", ErrInvalidParty, why)
		}
		if seen[p] {
			return fmt.Errorf("%w: repeated", ErrInvalidParty)
		}
		seen[p] = true
	}
	return nil
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return slices.Clone(s)
}
