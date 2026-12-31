// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fanoutPkg builds a synthetic package whose interned type table is a shared
// DAG: interned[0] is Party, and each later entry is a List with fan
// references to the previous entry. The template field refers to the last
// entry. Expanding every reference separately would produce fan^levels
// nodes, which exhausted memory before interned types were memoized.
func fanoutPkg(fan, levels int, field lfType) lfPkg {
	interned := []lfType{tParty()}
	for l := 1; l <= levels; l++ {
		args := make([]lfType, fan)
		for i := range args {
			args[i] = tIntern(l - 1)
		}
		interned = append(interned, tB(10, args...))
	}
	if field.intern < 0 && field.builtin == 0 && field.con == "" {
		field = tIntern(levels)
	}
	return lfPkg{
		name: "syn", version: "0.1.0",
		datas: []lfData{
			{module: "M", name: "Top", form: "record", fields: []lfField{{"owner", tParty()}, {"items", field}}},
		},
		tpls:     []lfTemplate{{"M", "Top"}},
		interned: interned,
	}
}

// TestStructuredInternedFanoutDAGIsBounded is the regression test for the
// review finding that the structured decoder re-decoded a shared interned
// type on every reference. A fan-out of 16 across 6 and 8 levels must be
// inspected and rendered quickly with bounded allocation.
func TestStructuredInternedFanoutDAGIsBounded(t *testing.T) {
	for _, levels := range []int{6, 8} {
		t.Run(fmt.Sprintf("fan16-levels%d", levels), func(t *testing.T) {
			dar := fanoutPkg(16, levels, lfType{intern: -1}).build(t)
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
			if elapsed > 5*time.Second {
				t.Errorf("took %v, want well under 5s", elapsed)
			}
			const capBytes = 64 << 20
			if alloc > capBytes {
				t.Errorf("allocated %d bytes, want under %d", alloc, capBytes)
			}
			if res == nil || !strings.Contains(string(res.YAML), "items: []") {
				t.Errorf("want a List starter value items: []:\n%s", res.YAML)
			}
		})
	}
}

// TestStructuredInternedFanoutInsideRecordIsBounded puts the shared List DAG
// inside a record field, so starter-value generation substitutes the field
// type. Substitution must not copy the shared graph into a tree.
func TestStructuredInternedFanoutInsideRecordIsBounded(t *testing.T) {
	p := fanoutPkg(16, 8, lfType{intern: -1})
	p.datas = append(p.datas, lfData{module: "M", name: "Wrap", form: "record", fields: []lfField{{"inner", tIntern(8)}}})
	p.datas[0].fields[1] = lfField{"items", tCon("M", "Wrap")}
	dar := p.build(t)
	var start, end runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&start)
	t0 := time.Now()
	sum, err := InspectDARBytes(dar, "syn-0.1.0.dar")
	if err != nil {
		t.Fatalf("InspectDARBytes: %v", err)
	}
	_, rerr := RenderScenarioDetailed(sum, ".daml/dist/syn.dar", Options{})
	elapsed := time.Since(t0)
	runtime.ReadMemStats(&end)
	alloc := end.TotalAlloc - start.TotalAlloc
	t.Logf("dar %d bytes, inspect+render %v, allocated %d bytes, render err %v", len(dar), elapsed, alloc, rerr)
	if elapsed > 5*time.Second {
		t.Errorf("took %v, want well under 5s", elapsed)
	}
	if alloc > 64<<20 {
		t.Errorf("allocated %d bytes, want under %d", alloc, 64<<20)
	}
}

// TestStructuredTypeNodeBudgetRefusesCleanly checks the backstop: once the
// visited-node budget is exhausted, resolution returns a bad node and marks
// the resolver as over budget instead of continuing.
func TestStructuredTypeNodeBudgetRefusesCleanly(t *testing.T) {
	r := &typeResolver{tables: &pkgTables{}, nodes: MaxStructuredTypeNodes}
	got := r.resolve(&typeNode{form: formPrim, prim: KindParty}, 0, 0)
	if !r.over || got == nil || !got.bad {
		t.Fatalf("over=%v node=%+v, want budget refusal", r.over, got)
	}
}
