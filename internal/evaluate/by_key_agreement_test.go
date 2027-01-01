// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

import (
	"reflect"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/derive"
)

// TestByKeyKeepsAgreementDiagnostics checks that marking a Fetch or an
// Exercise resolved by key as C-07 does not hide a mismatch diagnostic
// that the same node reported before it was marked. The assertion itself
// must still be inconclusive. query_by_key and other unverified cases
// keep their existing exclusion from the agreement comparison.
func TestByKeyKeepsAgreementDiagnostics(t *testing.T) {
	type mode struct {
		name string
		make func(byKey bool) *Derived
	}
	modes := []mode{
		{"fetch in comparison tree", func(k bool) *Derived { return byKeyFetch(t, k) }},
		{"fetch dropped from comparison tree", func(k bool) *Derived {
			d := byKeyFetch(t, k)
			var kept []derive.NodeResult
			for _, n := range d.Result.Nodes {
				if n.Kind != derive.KindFetch {
					kept = append(kept, n)
				}
			}
			d.Result.Nodes = kept
			if k {
				d.KeyFetches = []Template{d.Templates["f"]}
			}
			return d
		}},
		{"exercise", func(k bool) *Derived { return byKeyExercise(t, k) }},
	}
	// Charlie read an Iou event although the derived view says Charlie is
	// not a witness: a disagreement in the dangerous direction.
	leak := func(d *Derived) StepEvidence {
		return with(committed(d), func(e *StepEvidence) {
			e.Reads = reads(ReadComplete, abc, "Alice", "Bob", "Charlie")
		})
	}
	// Alice read nothing. Where the derived view says Alice is a witness,
	// this is a disagreement in the other direction.
	missing := func(d *Derived) StepEvidence {
		return with(committed(d), func(e *StepEvidence) {
			e.Reads = reads(ReadComplete, abc)
		})
	}
	for _, m := range modes {
		for _, party := range []string{"Charlie", "Alice"} {
			t.Run(m.name+"/"+party, func(t *testing.T) {
				makeInput := func(k bool) Input {
					var ev StepEvidence
					if party == "Charlie" {
						ev = leak(m.make(k))
					} else {
						ev = missing(m.make(k))
					}
					return Input{
						Steps:      one(vis(party, "Iou:Iou"), ev),
						Invariants: never(party),
					}
				}
				before, err := Evaluate(makeInput(false))
				if err != nil {
					t.Fatal(err)
				}
				keyedInput := makeInput(true)
				after, err := Evaluate(keyedInput)
				if err != nil {
					t.Fatal(err)
				}
				if len(before.Entries) != len(after.Entries) {
					t.Fatalf("entry count %d, before %d", len(after.Entries), len(before.Entries))
				}
				for i := range before.Entries {
					b, a := before.Entries[i], after.Entries[i]
					if !reflect.DeepEqual(a.Diagnostics, b.Diagnostics) {
						t.Errorf("%s diagnostics = %+v, want the previous %+v", a.ID, a.Diagnostics, b.Diagnostics)
					}
				}
				visible := after.Entries[0]
				if visible.Outcome != I || visible.Reason != "UNVERIFIED-SEMANTICS:C-07" {
					t.Errorf("visible = %s/%s, want inconclusive C-07", visible.Outcome, visible.Reason)
				}
				if party == "Charlie" {
					if len(visible.Diagnostics) != 1 || visible.Diagnostics[0].Observed != observedPresent || visible.Diagnostics[0].Derived != derivedNonWitness {
						t.Errorf("Charlie diagnostics = %+v, want present versus non-witness", visible.Diagnostics)
					}
					if inv := after.Entries[1]; inv.Outcome != F || inv.Reason != ReasonObservedPresent {
						t.Errorf("never = %s/%s, want fail OBSERVED-PRESENT", inv.Outcome, inv.Reason)
					}
				}
				g, err := BuildGrid(keyedInput, abc)
				if err != nil {
					t.Fatal(err)
				}
				gb, err := BuildGrid(makeInput(false), abc)
				if err != nil {
					t.Fatal(err)
				}
				diag := func(grid Grid, template string, who string) *Diagnostic {
					for _, st := range grid.Steps {
						for _, row := range st.Rows {
							if row.Template == template {
								for _, c := range row.Cells {
									if c.Party == who {
										return c.Diagnostic
									}
								}
							}
						}
					}
					return nil
				}
				a, b := diag(g, "Iou:Iou", party), diag(gb, "Iou:Iou", party)
				if !reflect.DeepEqual(a, b) {
					t.Errorf("matrix diagnostic = %+v, want previous %+v", a, b)
				}
			})
		}
	}
}

// TestOtherUnverifiedCasesStillExcludeAgreement checks that preserving
// fetch-by-key and exercise-by-key diagnostics does not change the
// exclusion for query_by_key, interfaces or divulgence on the same
// template.
func TestOtherUnverifiedCasesStillExcludeAgreement(t *testing.T) {
	cases := map[string]derive.Node{
		"query by key": {ID: "x", Kind: derive.KindLookupByKey, KeyMaintainers: L("Alice")},
		"interface":    {ID: "x", Kind: derive.KindExercise, Signatories: L("Alice"), Actors: L("Alice"), Interface: true, ByKey: true},
	}
	for name, root := range cases {
		t.Run(name, func(t *testing.T) {
			d := mustDerive(t, iou, root)
			d.KeyFetches = []Template{iou}
			ev := with(committed(d), func(e *StepEvidence) {
				e.Reads = reads(ReadComplete, abc, "Alice", "Bob", "Charlie")
			})
			res, err := Evaluate(Input{Steps: one(notVis("Charlie", "Iou:Iou"), ev)})
			if err != nil {
				t.Fatal(err)
			}
			got := res.Entries[0]
			if name == "interface" {
				// Interface exercises are decided, so the disagreement is recorded.
				if len(got.Diagnostics) != 1 {
					t.Errorf("diagnostics = %+v, want one", got.Diagnostics)
				}
				return
			}
			if len(got.Diagnostics) != 0 {
				t.Errorf("diagnostics = %+v, want none", got.Diagnostics)
			}
		})
	}

	// Bob witnesses the fetched contract only through the parent exercise,
	// so C-05 is open for Bob and the agreement comparison stays excluded.
	d := mustDerive(t, iou,
		derive.Node{ID: "parent", Kind: derive.KindExercise, Signatories: L("Bob"), Actors: L("Bob"),
			Children: []derive.Node{{ID: "f", Kind: derive.KindFetch, Signatories: L("Alice"), Actors: L("Alice"), ByKey: true}}})
	d.Templates["parent"] = Template{ID: pkgID + ":Gate:Gate"}
	ev := with(committed(d), func(e *StepEvidence) {
		e.Reads = reads(ReadComplete, abc, "Alice")
	})
	res, err := Evaluate(Input{Steps: one(vis("Bob", "Iou:Iou"), ev)})
	if err != nil {
		t.Fatal(err)
	}
	got := res.Entries[0]
	if len(got.Diagnostics) != 0 {
		t.Errorf("divulged diagnostics = %+v, want none", got.Diagnostics)
	}
	if got.Outcome != I || got.Reason != "UNVERIFIED-SEMANTICS:C-05" {
		t.Errorf("divulged = %s/%s, want inconclusive C-05", got.Outcome, got.Reason)
	}
}

// TestKeyFetchesCannotHideAnotherTemplateByBeingUnreadable checks that an
// unreadable template carried beside the comparison tree makes the
// assertion inconclusive instead of being ignored.
func TestKeyFetchesCannotHideAnotherTemplateByBeingUnreadable(t *testing.T) {
	d := plain(t)
	d.KeyFetches = []Template{{}}
	checkRollbackRow(t, oracleRow{id: "BK09", in: func(t testing.TB) Input {
		return Input{Steps: one(notVis("Charlie", "Iou:Iou"), committed(d))}
	}, outcome: I, reason: ReasonAmbiguousTemplate})
}
