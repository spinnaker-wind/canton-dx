// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Normalize returns a copy of r suitable for golden comparison:
// tool versions, timestamps, durations and costEstimation are omitted;
// party IDs, contract IDs, update IDs and offsets become symbolic
// names; maps and slices are in a stable order; claimsScope is the
// canonical claims-scope text (claims.Scope) if it was empty; every
// observed event is reduced to {contractId, template} by
// ProjectObservedEvent (observed.go), and an event of an unknown shape
// is kept whole so a golden compare fails on it. Two
// calls on equivalent raw reports (different run IDs, same
// structure) are byte-identical after Write. Size caps are applied before any tree walk. Key
// collisions after sanitizing, or values that cannot be sanitized,
// return an error (CLI maps these to exit 4).
func Normalize(r Report) (Report, error) {
	r = prepare(r)
	if err := checkCaps(r); err != nil {
		return Report{}, err
	}
	if err := checkTeardown(r); err != nil {
		return Report{}, err
	}
	// Sanitize (and reject colliding keys) before the symbol walk so
	// typed trees become JSON-generic and "Alice"/("Alice"+RLO) cannot
	// be rewritten into distinct $party.N symbols.
	r, err := sanitizeReport(r)
	if err != nil {
		return Report{}, err
	}
	// Reduce every observed event to the golden subset
	// ({contractId, template}) before symbols are assigned, so
	// per-run fields such as createdAt never reach the output.
	r = projectObserved(r)
	r = assignSymbols(r)
	r = dropVolatiles(r)
	return r, nil
}

func dropVolatiles(r Report) Report {
	r.Meta.Cdx = ""
	r.Meta.SDK = ""
	r.Meta.DPM = ""
	r.Meta.Timestamps = nil
	for i := range r.Steps {
		r.Steps[i].Duration = ""
		r.Steps[i].CostEstimation = nil
	}
	return r
}

type symbols struct {
	party    map[string]string
	contract map[string]string
	update   map[string]string
	offset   map[string]string
}

func (s *symbols) lookup(v string) string {
	if v == "" {
		return v
	}
	if n, ok := s.party[v]; ok {
		return n
	}
	if n, ok := s.contract[v]; ok {
		return n
	}
	if n, ok := s.update[v]; ok {
		return n
	}
	if n, ok := s.offset[v]; ok {
		return n
	}
	return v
}

func assignSymbols(r Report) Report {
	s := &symbols{
		party:    map[string]string{},
		contract: map[string]string{},
		update:   map[string]string{},
		offset:   map[string]string{},
	}

	// Symbolic party names win. Hints (raw ledger IDs) map to them.
	names := make([]string, 0, len(r.Parties))
	for name := range r.Parties {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		s.party[name] = name
		if hint := r.Parties[name]; hint != "" {
			s.party[hint] = name
		}
	}

	unknownParty := 0
	rememberParty := func(id string) {
		if id == "" {
			return
		}
		if _, ok := s.party[id]; ok {
			return
		}
		unknownParty++
		s.party[id] = fmt.Sprintf("$party.%d", unknownParty)
	}

	// Offsets: meta interval first, then per-step observations.
	if r.Meta.ReadInterval != nil {
		if b := r.Meta.ReadInterval.Before; b != "" {
			s.offset[b] = "$read.before"
		}
		if a := r.Meta.ReadInterval.After; a != "" {
			s.offset[a] = "$read.after"
		}
	}

	for i, st := range r.Steps {
		if st.ID == "" {
			st.ID = fmt.Sprintf("step%d", i+1)
			r.Steps[i].ID = st.ID
		}
		if st.UpdateID != "" {
			s.update[st.UpdateID] = "$" + st.ID + ".update"
		}
		// Contracts first-seen in created, then archived, then the tree.
		perTemplate := map[string]int{}
		rememberCID := func(cid, template string) {
			if cid == "" {
				return
			}
			if _, ok := s.contract[cid]; ok {
				return
			}
			tmpl := templateSimple(template)
			perTemplate[tmpl]++
			s.contract[cid] = fmt.Sprintf("$%s.%s#%d", st.ID, tmpl, perTemplate[tmpl])
		}
		if st.Diff != nil {
			for _, ref := range st.Diff.Created {
				rememberCID(ref.ContractID, ref.Template)
			}
			for _, ref := range st.Diff.Archived {
				rememberCID(ref.ContractID, ref.Template)
			}
		}
		walkCIDs(st.NormalizedTree, rememberCID)

		if st.Derived != nil {
			for _, p := range st.Derived.Informees {
				rememberParty(p)
			}
			for _, p := range st.Derived.Witnesses {
				rememberParty(p)
			}
		}
		if st.Observed != nil {
			pnames := make([]string, 0, len(st.Observed.ByParty))
			for p := range st.Observed.ByParty {
				pnames = append(pnames, p)
				rememberParty(p)
			}
			slices.Sort(pnames)
			for _, p := range pnames {
				obs := st.Observed.ByParty[p]
				if obs.Offset != "" {
					if _, ok := s.offset[obs.Offset]; !ok {
						symParty := s.lookup(p)
						s.offset[obs.Offset] = "$" + st.ID + "." + symParty + ".offset"
					}
				}
				walkOffsets(obs.Events, s, st.ID)
			}
		}
	}

	// Apply substitutions.
	if r.Meta.ReadInterval != nil {
		ri := *r.Meta.ReadInterval
		ri.Before = s.lookup(ri.Before)
		ri.After = s.lookup(ri.After)
		r.Meta.ReadInterval = &ri
	}
	// Hints in the party table are volatile per-run IDs; drop them in
	// the normalized view (symbolic names remain as keys).
	normParties := make(map[string]string, len(r.Parties))
	for _, name := range names {
		normParties[name] = name
	}
	r.Parties = normParties

	for i, st := range r.Steps {
		st.UpdateID = s.lookup(st.UpdateID)
		st.NormalizedTree = rewriteValue(st.NormalizedTree, s)
		if st.Derived != nil {
			d := *st.Derived
			d.Informees = rewriteList(d.Informees, s)
			d.Witnesses = rewriteList(d.Witnesses, s)
			slices.Sort(d.Informees)
			slices.Sort(d.Witnesses)
			st.Derived = &d
		}
		if st.Observed != nil {
			o := Observed{ByParty: make(map[string]PartyObservation, len(st.Observed.ByParty))}
			for p, obs := range st.Observed.ByParty {
				obs.Offset = s.lookup(obs.Offset)
				obs.Events = rewriteSlice(obs.Events, s)
				o.ByParty[s.lookup(p)] = obs
			}
			st.Observed = &o
		}
		if st.Diff != nil {
			d := *st.Diff
			d.Created = rewriteRefs(d.Created, s)
			d.Archived = rewriteRefs(d.Archived, s)
			st.Diff = &d
		}
		r.Steps[i] = st
	}
	for i, a := range r.Assertions {
		a.Evidence = rewriteValue(a.Evidence, s)
		r.Assertions[i] = a
	}
	return r
}

func templateSimple(t string) string {
	t = strings.TrimSpace(t)
	if t == "" {
		return "Contract"
	}
	t = strings.ReplaceAll(t, "\\", "/")
	t = path.Base(t)
	if i := strings.LastIndexAny(t, ".:"); i >= 0 && i+1 < len(t) {
		t = t[i+1:]
	}
	if t == "" {
		return "Contract"
	}
	return t
}

func rewriteList(in []string, s *symbols) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = s.lookup(v)
	}
	return out
}

func rewriteRefs(in []ContractRef, s *symbols) []ContractRef {
	if in == nil {
		return nil
	}
	out := make([]ContractRef, len(in))
	for i, r := range in {
		out[i] = ContractRef{ContractID: s.lookup(r.ContractID), Template: r.Template}
	}
	return out
}

func rewriteSlice(in []any, s *symbols) []any {
	if in == nil {
		return nil
	}
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = rewriteValue(v, s)
	}
	return out
}

func rewriteValue(v any, s *symbols) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return s.lookup(x)
	case []any:
		return rewriteSlice(x, s)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[s.lookup(k)] = rewriteValue(val, s)
		}
		return out
	default:
		return v
	}
}

func walkCIDs(v any, remember func(cid, template string)) {
	switch x := v.(type) {
	case map[string]any:
		cid, _ := x["contractId"].(string)
		tmpl, _ := x["template"].(string)
		if cid != "" {
			remember(cid, tmpl)
		}
		for _, val := range x {
			walkCIDs(val, remember)
		}
	case []any:
		for _, val := range x {
			walkCIDs(val, remember)
		}
	}
}

func walkOffsets(v any, s *symbols, stepID string) {
	n := 0
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if off, ok := x["offset"].(string); ok && off != "" {
				if _, exists := s.offset[off]; !exists {
					n++
					s.offset[off] = fmt.Sprintf("$%s.offset.%d", stepID, n)
				}
			}
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				walk(x[k])
			}
		case []any:
			for _, val := range x {
				walk(val)
			}
		}
	}
	walk(v)
}
