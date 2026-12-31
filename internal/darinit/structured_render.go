// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

// Starter-value generation for record, enum, variant, and ContractId fields.
//
// A template is scaffolded when every field has a starter value:
//   - primitive fields keep the exact starter values used before;
//   - a record becomes a YAML mapping of its fields, in declaration order;
//   - an enum becomes its first constructor, as a quoted string;
//   - a variant becomes {tag: <first constructor>, value: <payload>}, where a
//     constructor without a payload uses {};
//   - Optional becomes null and List becomes [], as before, whatever the
//     element type, so a recursive type that recurses only through Optional
//     or List terminates;
//   - TextMap and GenMap become {};
//   - a ContractId becomes "$<step>.created[<Module>:<Template>]", naming a
//     create step for the target template placed earlier in the scenario.
//
// A field that cannot be filled makes its template unscaffoldable, and the
// reason is reported: a recursive type that recurses directly, nesting
// deeper than MaxStructuredDepth, a type from an imported package, a type
// synonym, an unknown or malformed type, a ContractId whose target template
// is not in the main package, or a cycle of ContractId references.

import (
	"fmt"
	"strings"
)

// yamlNode is a generated YAML value.
type yamlNode struct {
	scalar string      // scalar text, already quoted if needed
	isMap  bool        // mapping with keys
	keys   []string    // mapping keys, in order
	vals   []*yamlNode // mapping values
	empty  bool        // {}
	list   bool        // []
	null   bool        // null
}

func scalarNode(s string) *yamlNode { return &yamlNode{scalar: s} }

// builder carries state while generating one scenario.
type builder struct {
	info *structuredInfo
	// templates maps "Module:Template" to the template.
	templates map[string]Template
	lines     int
}

// subst replaces type variables using env.
func subst(n *typeNode, env map[string]*typeNode, depth int) *typeNode {
	budget := MaxStructuredTypeNodes
	return substBudget(n, env, depth, &budget)
}

// substBudget is subst with a shared node budget. When env is empty no type
// variable can be replaced, so the node is returned unchanged and shared
// subgraphs stay shared. Otherwise each visited node is counted, and the
// walk stops with a bad node once the budget is exhausted, so a shared type
// graph cannot be copied into a tree of unbounded size.
func substBudget(n *typeNode, env map[string]*typeNode, depth int, budget *int) *typeNode {
	if n == nil || depth > maxTypeDepth*4 {
		return &typeNode{bad: true}
	}
	if len(env) == 0 {
		return n
	}
	*budget--
	if *budget < 0 {
		return &typeNode{bad: true}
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
		out.args[i] = substBudget(a, env, depth+1, budget)
	}
	return &out
}

// safeName reports whether s is a plain Daml identifier that can be written
// into YAML without quoting concerns.
func safeName(s string) bool {
	if s == "" || len(s) > MaxIdentifierBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || (i > 0 && (c >= '0' && c <= '9' || c == '\''))
		if !ok {
			return false
		}
	}
	return true
}

// value builds a starter value for type n. stack holds the data types being
// expanded, to detect recursion. parties collects Party symbols in order.
func (b *builder) value(n *typeNode, depth int, stack []string, parties *partySet) (*yamlNode, []*dep, string) {
	if n == nil || n.bad {
		return nil, nil, "unknown or malformed type"
	}
	if depth > MaxStructuredDepth {
		return nil, nil, fmt.Sprintf("nesting deeper than %d levels", MaxStructuredDepth)
	}
	b.lines++
	if b.lines > MaxStructuredOutputLines {
		return nil, nil, "generated values exceed the size limit"
	}
	switch n.form {
	case formPrim:
		switch n.prim {
		case KindParty:
			return scalarNode("$" + parties.add("")), nil, ""
		case KindText:
			return scalarNode("\"example\""), nil, ""
		case KindInt64:
			return scalarNode("1"), nil, ""
		case KindBool:
			return scalarNode("false"), nil, ""
		case KindNumeric:
			return scalarNode("\"1.0\""), nil, ""
		case KindTimestamp:
			return scalarNode("\"2026-01-01T00:00:00Z\""), nil, ""
		case KindDate:
			return scalarNode("\"2026-01-01\""), nil, ""
		case KindUnit:
			return &yamlNode{empty: true}, nil, ""
		}
		return nil, nil, "unsupported primitive type"
	case formList:
		return &yamlNode{list: true}, nil, ""
	case formOptional:
		return &yamlNode{null: true}, nil, ""
	case formTextMap, formGenMap:
		return &yamlNode{empty: true}, nil, ""
	case formContractID:
		if len(n.args) != 1 || n.args[0] == nil || n.args[0].form != formCon {
			return nil, nil, "ContractId without a template type"
		}
		tgt := n.args[0]
		if tgt.foreign {
			return nil, nil, "ContractId of a template from an imported package"
		}
		key := typeKey(tgt.module, tgt.name)
		if _, ok := b.templates[key]; !ok {
			return nil, nil, "ContractId of " + key + ", which is not a template in the main package"
		}
		return scalarNode(""), []*dep{{key: key}}, ""
	case formCon:
		if n.foreign {
			return nil, nil, "type " + n.module + ":" + n.name + " from an imported package"
		}
		key := typeKey(n.module, n.name)
		d, ok := b.info.defs[key]
		if !ok {
			return nil, nil, "unknown type " + key
		}
		for _, s := range stack {
			if s == key {
				return nil, nil, "recursive type " + key
			}
		}
		stack = append(append([]string{}, stack...), key)
		env := map[string]*typeNode{}
		for i, p := range d.params {
			if i < len(n.args) {
				env[p] = n.args[i]
			}
		}
		switch d.form {
		case dataRecord:
			m := &yamlNode{isMap: true}
			var deps []*dep
			for _, f := range d.fields {
				if f.name == "" || !safeName(f.name) {
					return nil, nil, "record " + key + " has a field name that cannot be written safely"
				}
				v, dd, why := b.value(subst(f.typ, env, 0), depth+1, stack, parties)
				if why != "" {
					return nil, nil, why
				}
				if f.typ != nil && subst(f.typ, env, 0).form == formPrim && subst(f.typ, env, 0).prim == KindParty {
					// Replace the placeholder party with one named after the field.
					v = scalarNode("$" + parties.renameLast(f.name))
				}
				m.keys = append(m.keys, f.name)
				m.vals = append(m.vals, v)
				deps = append(deps, dd...)
			}
			if len(m.keys) == 0 {
				return &yamlNode{empty: true}, deps, ""
			}
			return m, deps, ""
		case dataEnum:
			if len(d.ctors) == 0 {
				return nil, nil, "enum " + key + " has no constructors"
			}
			c := d.ctors[0]
			if !safeName(c) {
				return nil, nil, "enum " + key + " has a constructor name that cannot be written safely"
			}
			return scalarNode("\"" + c + "\""), nil, ""
		case dataVariant:
			if len(d.fields) == 0 {
				return nil, nil, "variant " + key + " has no constructors"
			}
			c := d.fields[0]
			if !safeName(c.name) {
				return nil, nil, "variant " + key + " has a constructor name that cannot be written safely"
			}
			payload, dd, why := b.value(subst(c.typ, env, 0), depth+1, stack, parties)
			if why != "" {
				return nil, nil, why
			}
			m := &yamlNode{isMap: true, keys: []string{"tag", "value"}, vals: []*yamlNode{scalarNode("\"" + c.name + "\""), payload}}
			return m, dd, ""
		}
		return nil, nil, "type " + key + " is not a record, variant, or enum"
	}
	return nil, nil, "unsupported type (for example a type synonym or type variable)"
}

// dep is a template that must be created before the step that uses it.
type dep struct {
	key string
}

// partySet assigns party symbols, keeping declaration order.
type partySet struct {
	order []string
	seen  map[string]bool
	last  int
}

func newPartySet() *partySet { return &partySet{seen: map[string]bool{}} }

// add reserves a placeholder symbol and returns it. The caller renames it
// with renameLast when the field name is known.
func (p *partySet) add(sym string) string {
	if sym == "" {
		sym = "Party"
	}
	p.order = append(p.order, "")
	p.last = len(p.order) - 1
	return sym
}

// renameLast names the most recently added party after its field, matching
// the existing top-level naming, and reuses an earlier party with the same
// symbol.
func (p *partySet) renameLast(field string) string {
	sym := toPartySymbol(field)
	p.order[p.last] = sym
	return sym
}

// renderNode writes v as YAML. indent is the column of the value's own
// lines when it is written on following lines. inline says the value follows
// "key:" on the same line.
func renderNode(sb *strings.Builder, v *yamlNode, indent int, inline bool) {
	pad := strings.Repeat(" ", indent)
	switch {
	case v.null:
		sb.WriteString("null\n")
	case v.list:
		sb.WriteString("[]\n")
	case v.empty:
		sb.WriteString("{}\n")
	case v.isMap:
		if inline {
			sb.WriteString("\n")
		}
		for i, k := range v.keys {
			sb.WriteString(pad + k + ":")
			child := v.vals[i]
			if child.isMap {
				renderNode(sb, child, indent+2, true)
			} else {
				sb.WriteString(" ")
				renderNode(sb, child, indent+2, true)
			}
		}
	default:
		sb.WriteString(v.scalar + "\n")
	}
}
