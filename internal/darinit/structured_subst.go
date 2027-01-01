// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

import (
	"encoding/binary"
	"sort"
)

// substDepthLimit is the deepest type level starter-value substitution walks.
const substDepthLimit = maxTypeDepth * 4

// substKey identifies one substitution. node is the identity of the input
// type node, and env identifies a set of variable bindings whose values are
// distinguished by node identity.
type substKey struct {
	node *typeNode
	env  int
}

// substDepthKey identifies a substitution at one particular depth. It is
// used only when the substitution reaches the depth limit, because then the
// result depends on the depth at which the node is reached.
type substDepthKey struct {
	key   substKey
	depth int
}

// substEntry is a cached substitution result.
type substEntry struct {
	// result is the substituted node. Cached results are never mutated.
	result *typeNode
	// height is the number of levels below the input node that substitution
	// visits. A complete result is valid at any depth where
	// depth+height does not exceed substDepthLimit.
	height int
}

// substCache shares substitution results across one builder. It is local to
// that builder, so concurrent plans never share mutable cache state.
type substCache struct {
	// nodeIDs assigns identifiers to binding values. Holding the pointers as
	// map keys also keeps those nodes alive while the cache uses them.
	nodeIDs map[*typeNode]int
	// envIDs maps a canonical encoding of variable bindings to an identifier.
	envIDs map[string]int
	// results holds complete substitutions, which did not reach the depth
	// limit.
	results map[substKey]substEntry
	// truncated holds depth-limited substitutions.
	truncated map[substDepthKey]substEntry
}

// newSubstCache creates an empty substitution cache.
func newSubstCache() *substCache {
	return &substCache{
		nodeIDs:   make(map[*typeNode]int),
		envIDs:    make(map[string]int),
		results:   make(map[substKey]substEntry),
		truncated: make(map[substDepthKey]substEntry),
	}
}

// environment returns the identifier for env. Two environments get the same
// identifier only when they bind the same variable names to the same nodes.
func (c *substCache) environment(env map[string]*typeNode) int {
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	var b []byte
	for _, name := range names {
		v := env[name]
		id, ok := c.nodeIDs[v]
		if !ok {
			id = len(c.nodeIDs) + 1
			c.nodeIDs[v] = id
		}
		// Length-prefix each name so different bindings cannot produce the
		// same encoding.
		b = binary.AppendUvarint(b, uint64(len(name)))
		b = append(b, name...)
		b = binary.AppendUvarint(b, uint64(id))
	}
	if id, ok := c.envIDs[string(b)]; ok {
		return id
	}
	id := len(c.envIDs) + 1
	c.envIDs[string(b)] = id
	return id
}

// substitute is the builder's substitution entry point. Results are shared
// between fields, repeated checks of one field, and separate instantiations
// whose arguments are the same nodes. Each call keeps its own node budget.
func (b *builder) substitute(n *typeNode, env map[string]*typeNode, depth int) *typeNode {
	budget := MaxStructuredTypeNodes
	if n == nil || depth > substDepthLimit || len(env) == 0 {
		return substBudget(n, env, depth, &budget)
	}
	// Bound retained memory: start a fresh cache before a new call once the
	// previous cache has grown large. Nodes already returned stay valid.
	if b.subst == nil || len(b.subst.results)+len(b.subst.truncated) >= MaxStructuredTypeNodes || len(b.subst.envIDs) >= MaxStructuredTypeNodes {
		b.subst = newSubstCache()
	}
	out, _, _ := b.subst.walk(n, env, b.subst.environment(env), depth, &budget)
	return out
}

// substBudget replaces type variables using env and a shared node budget. When env is empty no type
// variable can be replaced, so the node is returned unchanged and shared
// subgraphs stay shared. Otherwise each visited node is counted, and the
// walk stops with a bad node once the budget is exhausted.
func substBudget(n *typeNode, env map[string]*typeNode, depth int, budget *int) *typeNode {
	if n == nil || depth > substDepthLimit {
		return &typeNode{bad: true}
	}
	if len(env) == 0 {
		return n
	}
	c := newSubstCache()
	out, _, _ := c.walk(n, env, c.environment(env), depth, budget)
	return out
}

// walk substitutes env into n. It returns the result, the height of n, and
// whether the result is complete, meaning no depth limit or budget
// exhaustion cut the walk short. A shared node is substituted once per
// environment and the result is reused for every other reference to it.
func (c *substCache) walk(n *typeNode, env map[string]*typeNode, envID, depth int, budget *int) (*typeNode, int, bool) {
	// A nil child is malformed at every depth.
	if n == nil {
		return &typeNode{bad: true}, 0, true
	}
	if depth > substDepthLimit {
		return &typeNode{bad: true}, 0, false
	}
	*budget--
	if *budget < 0 {
		return &typeNode{bad: true}, 0, false
	}
	if n.form == formVar {
		if v, ok := env[n.varName]; ok {
			return v, 0, true
		}
		return &typeNode{bad: true}, 0, true
	}
	if len(n.args) == 0 {
		return n, 0, true
	}

	key := substKey{node: n, env: envID}
	if e, ok := c.results[key]; ok && depth+e.height <= substDepthLimit {
		return e.result, e.height, true
	}
	dk := substDepthKey{key: key, depth: depth}
	if e, ok := c.truncated[dk]; ok {
		return e.result, e.height, false
	}

	out := *n
	out.args = make([]*typeNode, len(n.args))
	height := 0
	complete := true
	for i, a := range n.args {
		child, h, ok := c.walk(a, env, envID, depth+1, budget)
		out.args[i] = child
		if h+1 > height {
			height = h + 1
		}
		if !ok {
			complete = false
		}
	}
	e := substEntry{result: &out, height: height}
	switch {
	case *budget < 0:
		// Do not retain a result affected by budget exhaustion: a later
		// call starts with a fresh budget and must compute it again.
	case complete:
		c.results[key] = e
	default:
		c.truncated[dk] = e
	}
	return &out, height, complete
}
