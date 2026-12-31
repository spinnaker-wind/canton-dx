// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

import (
	"reflect"
	"testing"
)

// referenceSubst is the uncached substitution used to check that memoized
// substitution preserves values, including the depth limit.
func referenceSubst(n *typeNode, env map[string]*typeNode, depth int) *typeNode {
	if n == nil || depth > maxTypeDepth*4 {
		return &typeNode{bad: true}
	}
	if len(env) == 0 {
		return n
	}
	if n.form == formVar {
		if v, ok := env[n.varName]; ok {
			return v
		}
		return &typeNode{bad: true}
	}
	if len(n.args) == 0 {
		return n
	}
	out := *n
	out.args = make([]*typeNode, len(n.args))
	for i, a := range n.args {
		out.args[i] = referenceSubst(a, env, depth+1)
	}
	return &out
}

// TestGenericSubstitutionSharesOnlyIdenticalArguments checks that the
// builder reuses a result for the same node and the same argument nodes,
// keeps different arguments separate, and does not mutate the input.
func TestGenericSubstitutionSharesOnlyIdenticalArguments(t *testing.T) {
	v := &typeNode{form: formVar, varName: "a"}
	shared := &typeNode{form: formOptional, args: []*typeNode{v}}
	root := &typeNode{form: formList, args: []*typeNode{shared, shared}}
	text := &typeNode{form: formPrim, prim: KindText}
	otherText := &typeNode{form: formPrim, prim: KindText}
	party := &typeNode{form: formPrim, prim: KindParty}

	b := &builder{}
	first := b.substitute(root, map[string]*typeNode{"a": text}, 0)
	again := b.substitute(root, map[string]*typeNode{"a": text}, 0)
	if first != again {
		t.Error("same node and arguments did not reuse the result")
	}
	if first.args[0] != first.args[1] {
		t.Error("shared child was copied")
	}
	distinct := b.substitute(root, map[string]*typeNode{"a": otherText}, 0)
	if distinct == first || distinct.args[0].args[0] != otherText {
		t.Error("distinct argument nodes shared a result")
	}
	p := b.substitute(root, map[string]*typeNode{"a": party}, 0)
	if p.args[0].args[0] != party || first.args[0].args[0] != text {
		t.Error("different arguments produced the wrong substituted type")
	}
	missing := b.substitute(root, map[string]*typeNode{"b": text}, 0)
	if !missing.args[0].args[0].bad {
		t.Error("different variable binding reused another environment")
	}
	if root.args[0] != shared || shared.args[0] != v {
		t.Error("substitution mutated the input graph")
	}
}

// TestGenericSubstitutionPreservesDepthLimit compares memoized substitution
// with the uncached walk, visiting a shared graph first at a shallow depth
// and then at deep depths, and in the reverse order.
func TestGenericSubstitutionPreservesDepthLimit(t *testing.T) {
	chain := &typeNode{form: formOptional, args: []*typeNode{
		{form: formVar, varName: "a"},
	}}
	shared := &typeNode{form: formList, args: []*typeNode{chain, nil, chain}}
	root := shared
	for i := 0; i < maxTypeDepth*4+2; i++ {
		root = &typeNode{form: formList, args: []*typeNode{shared, root}}
	}
	env := map[string]*typeNode{"a": {form: formList, args: []*typeNode{{form: formPrim, prim: KindText}}}}
	limit := maxTypeDepth * 4
	for _, reverse := range []bool{false, true} {
		b := &builder{}
		for i := 0; i <= limit+1; i++ {
			depth := i
			if reverse {
				depth = limit + 1 - i
			}
			for _, n := range []*typeNode{shared, root, nil} {
				got := b.substitute(n, env, depth)
				want := referenceSubst(n, env, depth)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("depth %d, reverse %v: memoized substitution differs", depth, reverse)
				}
			}
		}
	}
}

// TestGenericSubstitutionBudgetRemains checks that memoized substitution
// still stops when its budget is exhausted and does not cache the partial
// result for a later call.
func TestGenericSubstitutionBudgetRemains(t *testing.T) {
	shared := &typeNode{form: formOptional, args: []*typeNode{{form: formVar, varName: "a"}}}
	root := &typeNode{form: formList, args: []*typeNode{shared, shared}}
	env := map[string]*typeNode{"a": {form: formPrim, prim: KindText}}
	c := newSubstCache()
	id := c.environment(env)

	budget := 2
	got, _, _ := c.walk(root, env, id, 0, &budget)
	if budget >= 0 {
		t.Fatalf("budget = %d, want exhausted", budget)
	}
	if !got.args[0].args[0].bad || !got.args[1].bad {
		t.Fatalf("budget exhaustion did not produce bad nodes: %+v", got)
	}
	budget = MaxStructuredTypeNodes
	got, _, complete := c.walk(root, env, id, 0, &budget)
	if !complete || !reflect.DeepEqual(got, referenceSubst(root, env, 0)) {
		t.Fatal("fresh budget reused a partial result")
	}
	budget = 0
	got, _, _ = c.walk(root, env, id, 0, &budget)
	if !got.bad {
		t.Fatal("cached result ignored an exhausted budget")
	}
}
