// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

// Scenario assembly for templates with structured fields.

import (
	"fmt"
	"strings"
)

// templatePlan is the generated content for one scaffoldable template.
type templatePlan struct {
	tmpl Template
	// args are the rendered args lines of the template's own create step,
	// each ending in a newline, relative to indent 8.
	args string
	// deps are templates to create earlier, in creation order.
	deps []string
	// parties are party symbols in encounter order, without the outsider.
	parties []string
	// structured is true when the template has fields the old decoder
	// classified as complex.
	structured bool
}

// planTemplate decides whether t can be scaffolded and builds its values.
func planTemplate(sum *Summary, t Template) (*templatePlan, string) {
	return planTemplateVisiting(sum, t, map[string]bool{t.QualifiedName(): true})
}

// planTemplateVisiting carries the ContractId dependency chain so a cycle
// of ContractId references is refused instead of recursing forever.
func planTemplateVisiting(sum *Summary, t Template, visiting map[string]bool) (*templatePlan, string) {
	if !t.HasComplexFields() {
		parties, _ := deriveParties(t)
		return &templatePlan{tmpl: t, parties: parties[:len(parties)-1]}, ""
	}
	if sum.structured == nil {
		return nil, "structured type information is unavailable"
	}
	fields, ok := sum.structured.fields[t.QualifiedName()]
	if !ok || len(fields) != len(t.Fields) {
		return nil, "field types could not be decoded"
	}
	b := &builder{info: sum.structured, templates: map[string]Template{}}
	for _, x := range sum.Templates {
		b.templates[x.QualifiedName()] = x
	}
	ps := newPartySet()
	m := &yamlNode{isMap: true}
	var depKeys []string
	for i, f := range t.Fields {
		tf := fields[i]
		if tf.name != f.Name {
			return nil, "field types could not be matched"
		}
		before := len(ps.order)
		v, deps, why := b.value(tf.typ, 1, []string{t.QualifiedName()}, ps)
		if why != "" {
			return nil, f.Name + ": " + why
		}
		if tf.typ != nil && tf.typ.form == formPrim && tf.typ.prim == KindParty && len(ps.order) > before {
			v = scalarNode("$" + ps.renameLast(f.Name))
		}
		for _, d := range deps {
			depKeys = append(depKeys, d.key)
		}
		m.keys = append(m.keys, f.Name)
		m.vals = append(m.vals, v)
	}
	// Resolve ContractId dependencies: each dependency template must be
	// scaffoldable itself, and the chain must not cycle.
	var order []string
	done := map[string]bool{}
	var addDeps func(keys []string) string
	addDeps = func(keys []string) string {
		for _, k := range keys {
			if visiting[k] {
				return "ContractId reference cycle through " + k
			}
			if done[k] {
				continue
			}
			dt, ok := b.templates[k]
			if !ok {
				return "ContractId of " + k + ", which is not a template in the main package"
			}
			visiting[k] = true
			sub, why := planTemplateVisiting(sum, dt, visiting)
			if why != "" {
				return "ContractId of " + k + ", which cannot be scaffolded (" + why + ")"
			}
			if why := addDeps(sub.deps); why != "" {
				return why
			}
			delete(visiting, k)
			done[k] = true
			order = append(order, k)
			if len(order) > MaxDependencySteps {
				return "more than the supported number of ContractId dependencies"
			}
			ps.order = append(ps.order, sub.parties...)
		}
		return ""
	}
	if why := addDeps(depKeys); why != "" {
		return nil, why
	}
	// Fill ContractId selectors now that dependency step ids are known.
	fillSelectors(m, t, fields, sum)
	var sb strings.Builder
	if len(m.keys) == 0 {
		sb.WriteString("      args: {}\n")
	} else {
		sb.WriteString("      args:\n")
		for i, k := range m.keys {
			child := m.vals[i]
			if child.isMap {
				sb.WriteString("        " + k + ":")
				renderNode(&sb, child, 10, true)
			} else {
				sb.WriteString("        " + k + ": ")
				renderNode(&sb, child, 10, true)
			}
		}
	}
	var parties []string
	seen := map[string]bool{}
	for _, p := range ps.order {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		parties = append(parties, p)
	}
	if len(parties) == 0 {
		parties = append(parties, "Alice")
	}
	return &templatePlan{tmpl: t, args: sb.String(), deps: order, parties: parties, structured: true}, ""
}

// fillSelectors replaces empty ContractId scalars with selectors. It walks
// the template fields in the same order as value().
func fillSelectors(m *yamlNode, t Template, fields []typedField, sum *Summary) {
	stepIDs := contractStepIDs(sum)
	var walk func(v *yamlNode, n *typeNode)
	walk = func(v *yamlNode, n *typeNode) {
		if v == nil || n == nil {
			return
		}
		switch n.form {
		case formContractID:
			if len(n.args) == 1 && n.args[0] != nil && v.scalar == "" {
				key := typeKey(n.args[0].module, n.args[0].name)
				v.scalar = fmt.Sprintf("%q", "$"+stepIDs[key]+".created["+key+"]")
			}
		case formCon:
			d := sum.structured.defs[typeKey(n.module, n.name)]
			if d == nil {
				return
			}
			if d.form == dataRecord && v.isMap {
				for i, k := range v.keys {
					for _, f := range d.fields {
						if f.name == k {
							walk(v.vals[i], f.typ)
						}
					}
				}
			}
			if d.form == dataVariant && v.isMap && len(v.vals) == 2 && len(d.fields) > 0 {
				walk(v.vals[1], d.fields[0].typ)
			}
		}
	}
	for i, k := range m.keys {
		for j, f := range fields {
			if f.name == k && j < len(fields) {
				walk(m.vals[i], fields[j].typ)
				break
			}
		}
	}
	_ = t
}

// contractStepIDs assigns a unique step id to every template.
func contractStepIDs(sum *Summary) map[string]string {
	out := map[string]string{}
	used := map[string]int{}
	for _, t := range sum.Templates {
		id := "create-" + normalizeStepID(t.Name)
		used[id]++
		if used[id] > 1 {
			id = fmt.Sprintf("%s-%d", id, used[id])
		}
		out[t.QualifiedName()] = id
	}
	return out
}
