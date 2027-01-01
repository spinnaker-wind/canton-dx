// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// substVar returns a synthetic type variable named name.
func substVar(name string) lfType { return lfType{builtin: -1, param: name, intern: -1} }

// genericFanoutPkg builds a DAR package in which a generic record and a
// generic variant hold a shared interned type graph. interned[0] is the type
// variable a, and each later entry is a List with fan references to the
// previous entry. The template instantiates the same generic types with
// different arguments, so substitution must keep those instantiations apart.
func genericFanoutPkg(fan, levels int) lfPkg {
	interned := []lfType{substVar("a")}
	for l := 1; l <= levels; l++ {
		args := make([]lfType, fan)
		for i := range args {
			args[i] = tIntern(l - 1)
		}
		interned = append(interned, tB(10, args...))
	}
	return lfPkg{
		name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Inner", form: "record", params: []string{"b", "c"},
				fields: []lfField{{"value", substVar("b")}, {"items", substVar("c")}}},
			{module: "M", name: "Generic", form: "record", params: []string{"a"},
				fields: []lfField{
					{"first", substVar("a")},
					{"nested", tCon("M", "Inner", substVar("a"), tIntern(levels))},
					{"again", tCon("M", "Inner", substVar("a"), tIntern(levels))},
				}},
			{module: "M", name: "Choice", form: "variant", params: []string{"a"},
				fields: []lfField{{"Selected", tCon("M", "Inner", substVar("a"), tIntern(levels))}}},
			{module: "M", name: "Top", form: "record", fields: []lfField{
				{"owner", tParty()},
				{"text", tCon("M", "Generic", tText())},
				{"number", tCon("M", "Generic", tInt())},
				{"party", tCon("M", "Generic", tParty())},
				{"choice", tCon("M", "Choice", tText())},
			}},
		},
		tpls:     []lfTemplate{{"M", "Top"}},
		interned: interned,
	}
}

// genericFanoutWant is the args section rendered for genericFanoutPkg.
const genericFanoutWant = `      args:
        owner: $Owner
        text:
          first: "example"
          nested:
            value: "example"
            items: []
          again:
            value: "example"
            items: []
        number:
          first: 1
          nested:
            value: 1
            items: []
          again:
            value: 1
            items: []
        party:
          first: $First
          nested:
            value: $Value
            items: []
          again:
            value: $Value
            items: []
        choice:
          tag: "Selected"
          value:
            value: "example"
            items: []
`

// TestGenericSubstitutionFanoutDARIsBounded inspects a real DAR and renders
// it. Expanding every reference of the shared graph during generic
// substitution previously allocated hundreds of megabytes; the rendered
// scenario must stay the same while allocations stay small.
func TestGenericSubstitutionFanoutDARIsBounded(t *testing.T) {
	dar := genericFanoutPkg(16, 6).build(t)
	var start, end runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&start)
	t0 := time.Now()
	sum, err := InspectDARBytes(dar, "syn-0.1.0.dar")
	if err != nil {
		t.Fatalf("InspectDARBytes: %v", err)
	}
	res, rerr := RenderScenarioDetailed(sum, ".daml/dist/syn.dar", Options{})
	elapsed := time.Since(t0)
	runtime.ReadMemStats(&end)
	if rerr != nil {
		t.Fatalf("render: %v", rerr)
	}
	alloc := end.TotalAlloc - start.TotalAlloc
	t.Logf("dar %d bytes, inspect+render %v, allocated %d bytes", len(dar), elapsed, alloc)
	const capBytes = 16 << 20
	if alloc > capBytes {
		t.Errorf("allocated %d bytes, want under %d", alloc, capBytes)
	}
	if res == nil {
		t.Fatal("render returned no scenario")
	}
	if !strings.Contains(string(res.YAML), genericFanoutWant) {
		t.Errorf("unexpected scenario:\n%s", res.YAML)
	}
	mustLoad(t, dar, "syn.dar", string(res.YAML))

	// A small graph of the same shape must render identically every time.
	small := genericFanoutPkg(2, 2).build(t)
	var first []byte
	for i := 0; i < 3; i++ {
		sm, err := InspectDARBytes(small, "syn-0.1.0.dar")
		if err != nil {
			t.Fatalf("InspectDARBytes: %v", err)
		}
		again, err := RenderScenarioDetailed(sm, ".daml/dist/syn.dar", Options{})
		if err != nil {
			t.Fatalf("render: %v", err)
		}
		if !strings.Contains(string(again.YAML), genericFanoutWant) {
			t.Errorf("unexpected small scenario:\n%s", again.YAML)
		}
		if i == 0 {
			first = again.YAML
		} else if !bytes.Equal(first, again.YAML) {
			t.Error("repeated rendering differs")
		}
	}
}

// budgetDAR builds a DAR whose template refers to several interned List
// types, and those lists together contain refs references to one interned
// Party. The references are split across several lists because one protobuf
// message may hold at most 1<<20 fields.
func budgetDAR(t *testing.T, refs int) []byte {
	t.Helper()
	const perList = 300000
	p := lfPkg{name: "syn", version: "0.1.0",
		datas: []lfData{{module: "M", name: "Inner", form: "record", params: []string{"a"},
			fields: []lfField{{"value", substVar("a")}}}},
		tpls:     []lfTemplate{{"M", "Top"}},
		interned: []lfType{tParty()},
	}
	fields := []lfField{{"owner", tParty()}, {"inner", tCon("M", "Inner", tInt())}}
	// Encoded Type: interned type index 0 (field 8, varint).
	ref := []byte{0x40, 0x00}
	remaining := refs
	for remaining > 0 {
		count := perList
		if remaining < count {
			count = remaining
		}
		var builtin []byte
		builtin = protowire.AppendTag(builtin, 1, protowire.VarintType)
		builtin = protowire.AppendVarint(builtin, 10) // LF 2.x List
		for i := 0; i < count; i++ {
			builtin = pbBytes(builtin, 2, ref)
		}
		raw := pbBytes(nil, 3, builtin)
		p.interned = append(p.interned, lfType{builtin: -1, intern: -1, raw: raw})
		fields = append(fields, lfField{name: "items" + strconv.Itoa(len(p.interned)), typ: tIntern(len(p.interned) - 1)})
		remaining -= count
	}
	p.datas = append(p.datas, lfData{module: "M", name: "Top", form: "record", fields: fields})
	return p.build(t)
}

// TestStructuredDARExhaustsTypeNodeBudget builds a real DAR that exhausts
// the per-package node budget. The structured decoder must return an error
// wrapping ErrInvalidDAR, and cdx init must fall back to skipping the
// template with complex fields. A smaller DAR of the same shape succeeds.
func TestStructuredDARExhaustsTypeNodeBudget(t *testing.T) {
	t.Run("under budget", func(t *testing.T) {
		dar := budgetDAR(t, 1000)
		info, err := decodeStructuredDAR(dar)
		if err != nil || info == nil {
			t.Fatalf("decodeStructuredDAR: info nil=%v, err=%v", info == nil, err)
		}
		sum, err := InspectDARBytes(dar, "syn-0.1.0.dar")
		if err != nil {
			t.Fatalf("InspectDARBytes: %v", err)
		}
		if sum.structured == nil {
			t.Fatal("structured information missing under budget")
		}
		res, err := RenderScenarioDetailed(sum, ".daml/dist/syn.dar", Options{})
		if err != nil {
			t.Fatalf("render: %v", err)
		}
		wantContains(t, string(res.YAML), "inner:", "value: 1", "items2: []")
	})
	t.Run("over budget", func(t *testing.T) {
		dar := budgetDAR(t, MaxStructuredTypeNodes+1)
		t.Logf("dar %d bytes", len(dar))
		info, err := decodeStructuredDAR(dar)
		if !errors.Is(err, ErrInvalidDAR) {
			t.Fatalf("decodeStructuredDAR err = %v, want ErrInvalidDAR", err)
		}
		want := fmt.Sprintf("structured type graph exceeds %d visited nodes", MaxStructuredTypeNodes)
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("decodeStructuredDAR err = %v, want %q", err, want)
		}
		if info != nil {
			t.Error("decodeStructuredDAR returned partial information")
		}
		sum, err := InspectDARBytes(dar, "syn-0.1.0.dar")
		if err != nil {
			t.Fatalf("InspectDARBytes: %v", err)
		}
		if sum.structured != nil {
			t.Fatal("structured information attached after budget exhaustion")
		}
		res, err := RenderScenarioDetailed(sum, ".daml/dist/syn.dar", Options{})
		if !errors.Is(err, ErrNoScaffoldableTemplate) {
			t.Fatalf("render err = %v, want ErrNoScaffoldableTemplate", err)
		}
		if res != nil {
			t.Error("render returned a scenario for a refused template")
		}
		if !strings.Contains(err.Error(), "M:Top (inner)") {
			t.Errorf("render err = %v, want fallback refusal for M:Top (inner)", err)
		}
	})
}
