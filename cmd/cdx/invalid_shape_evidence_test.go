// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// These tests start from serialized prepared-transaction bytes and run the
// production prepare step, decoder, mapping and evaluator. The existing
// decoder tests and pipeline tests each cover only part of that path.
// The bytes are synthetic: they show what cdx does if a participant returns
// one of these shapes. They do not show which shapes Canton itself produces.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

const (
	shapeC07         = "inconclusive/UNVERIFIED-SEMANTICS:C-07"
	shapeUnavailable = "inconclusive/DERIVED-UNAVAILABLE"
)

// shapeBytes encodes one length-delimited protobuf field.
func shapeBytes(field int, value []byte) []byte {
	b := binary.AppendUvarint(nil, uint64(field)<<3|2)
	b = binary.AppendUvarint(b, uint64(len(value)))
	return append(b, value...)
}

// shapeString encodes one string protobuf field.
func shapeString(field int, value string) []byte { return shapeBytes(field, []byte(value)) }

// shapeInt encodes one varint protobuf field.
func shapeInt(field int, value uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, uint64(field)<<3), value)
}

// shapeJoin concatenates encoded protobuf fields.
func shapeJoin(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// shapeCase is one synthetic contract-key shape and the result cdx must give.
type shapeCase struct {
	name   string
	kind   string // fetch, exercise, query_by_key, or create
	byKey  bool
	hasKey bool // distinguishes an absent key from a present key with no maintainers
	// maintainers is the key's maintainer list.
	maintainers []string
	exhaustive  bool
	found       bool
	// reject is a fragment of the decode error when the decoder must
	// refuse the payload; empty means the decoder accepts it.
	reject string
	want   string
}

// shapePayload encodes c as a child on C02:Other of Alice's non-consuming
// Ping exercise on C02:Watchable. Field numbers come from internal/prepared/proto.
func shapePayload(c shapeCase) []byte {
	// ident encodes com.daml.ledger.api.v2.Identifier.
	ident := func(entity string) []byte {
		return shapeJoin(shapeString(1, c02Pkg), shapeString(2, "C02"), shapeString(3, entity))
	}
	// wrap encodes a DamlTransaction.Node with its v1 node arm.
	wrap := func(id string, arm int, body []byte) []byte {
		return shapeBytes(3, shapeJoin(shapeString(1, id), shapeBytes(1000, shapeBytes(arm, body))))
	}
	root := shapeJoin(
		shapeString(1, "2.1"), shapeString(2, "c1"), shapeString(3, "c02"), shapeBytes(4, ident("Watchable")),
		shapeString(5, "Alice::1"), shapeString(6, "Alice::1"), shapeString(6, "Bob::1"),
		shapeString(7, "Alice::1"), shapeString(9, "Ping"), shapeString(12, "1"), shapeString(14, "Charlie::1"))
	var child []byte
	var arm, keyField int
	common := shapeJoin(shapeString(1, "2.1"), shapeString(2, "c2"), shapeString(3, "c02"), shapeBytes(4, ident("Other")))
	switch c.kind {
	case "fetch":
		arm, keyField = 2, 9
		child = shapeJoin(common, shapeString(5, "Alice::1"), shapeString(6, "Alice::1"), shapeString(7, "Alice::1"))
		if c.byKey {
			child = append(child, shapeInt(10, 1)...)
		}
	case "exercise":
		arm, keyField = 3, 15
		child = shapeJoin(common, shapeString(5, "Alice::1"), shapeString(6, "Alice::1"), shapeString(7, "Alice::1"), shapeString(9, "Touch"))
		if c.byKey {
			child = append(child, shapeInt(16, 1)...)
		}
	case "query_by_key":
		arm, keyField = 5, 5
		child = shapeJoin(shapeString(1, "2.1"), shapeString(2, "c02"), shapeBytes(3, ident("Other")))
		if c.exhaustive {
			child = append(child, shapeInt(4, 1)...)
		}
		if c.found {
			child = append(child, shapeString(6, "c2")...)
		}
	case "create":
		arm, keyField = 1, 8
		child = shapeJoin(common, shapeString(6, "Alice::1"), shapeString(7, "Alice::1"))
	default:
		panic("unknown test shape " + c.kind)
	}
	if c.hasKey {
		key := shapeBytes(1, nil)
		for _, m := range c.maintainers {
			key = append(key, shapeString(2, m)...)
		}
		child = append(child, shapeBytes(keyField, key)...)
	}
	tx := shapeJoin(shapeString(1, "2.1"), shapeString(2, "0"), wrap("0", 3, root), wrap("1", arm, child))
	metadata := shapeJoin(shapeBytes(2, shapeJoin(shapeString(1, "Alice::1"), shapeString(2, "cmd-1"))), shapeString(3, "sync::1"))
	return shapeJoin(shapeBytes(1, tx), shapeBytes(2, metadata))
}

// shapeCases lists every remaining invalid keyed or QueryByKey shape,
// every decoder rejection, and decided controls that prove the decoded
// transaction is otherwise readable by the evaluator.
func shapeCases() []shapeCase {
	alice := []string{"Alice::1"}
	var out []shapeCase
	for _, kind := range []string{"fetch", "exercise"} {
		for _, byKey := range []bool{true, false} {
			access := "by id"
			if byKey {
				access = "by key"
			}
			add := func(name string, hasKey bool, maint []string, reject, want string) {
				out = append(out, shapeCase{name: kind + " " + access + ": " + name, kind: kind, byKey: byKey,
					hasKey: hasKey, maintainers: maint, reject: reject, want: want})
			}
			if byKey {
				add("no key", false, nil, "", shapeC07)
			} else {
				add("no key control", false, nil, "", "pass/")
			}
			add("non-signatory maintainer", true, []string{"Bob::1"}, "", shapeC07)
			add("mixed maintainers", true, []string{"Alice::1", "Bob::1"}, "", shapeC07)
			add("claiming party is non-signatory maintainer", true, []string{"Dave::1"}, "", shapeC07)
			add("empty maintainer party", true, []string{""}, "has an empty key maintainer", shapeUnavailable)
			add("signatory and empty maintainer party", true, []string{"Alice::1", ""}, "has an empty key maintainer", shapeUnavailable)
			add("key without maintainers", true, nil, "missing required key maintainers", shapeUnavailable)
			add("signatory maintainer control", true, alice, "", "pass/")
		}
	}
	query := func(name string, hasKey bool, maint []string, exhaustive, found bool, reject, want string) {
		out = append(out, shapeCase{name: "query_by_key: " + name, kind: "query_by_key", hasKey: hasKey,
			maintainers: maint, exhaustive: exhaustive, found: found, reject: reject, want: want})
	}
	query("non-exhaustive empty result", true, alice, false, false, "", shapeC07)
	query("non-exhaustive empty result for claiming party", true, []string{"Dave::1"}, false, false, "", shapeC07)
	query("no key", false, nil, true, false, "missing required key", shapeUnavailable)
	query("key without maintainers", true, nil, true, false, "missing required key maintainers", shapeUnavailable)
	query("empty maintainer party", true, []string{""}, true, false, "has an empty key maintainer", shapeUnavailable)
	query("signatory and empty maintainer party", true, []string{"Alice::1", ""}, true, false, "has an empty key maintainer", shapeUnavailable)
	out = append(out,
		shapeCase{name: "create: empty maintainer party", kind: "create", hasKey: true, maintainers: []string{""},
			reject: "has an empty key maintainer", want: shapeUnavailable},
		shapeCase{name: "create: signatory and empty maintainer party", kind: "create", hasKey: true, maintainers: []string{"Alice::1", ""},
			reject: "has an empty key maintainer", want: shapeUnavailable},
	)
	query("exhaustive empty result control", true, alice, true, false, "", "pass/")
	query("non-exhaustive positive result control", true, alice, false, true, "", "pass/")
	// Grammar-invalid maintainers that strings.TrimSpace does not treat
	// as blank (a zero-width space, a name with a zero-width space, and
	// disallowed ASCII) are refused by the party grammar on every node
	// kind, so an exhaustive QueryByKey cannot pass on them.
	grammarBad := []struct {
		name  string
		value string
	}{
		{name: "zero-width space", value: "\u200b"},
		{name: "name with zero-width space", value: "Alice::1\u200b"},
		{name: "dot", value: "Alice.1"},
		{name: "over 255 characters", value: strings.Repeat("p", 256)},
	}
	for _, gb := range grammarBad {
		for _, mixed := range []bool{false, true} {
			maint := []string{gb.value}
			label := gb.name + " maintainer"
			if mixed {
				maint = []string{"Alice::1", gb.value}
				label = "signatory and " + label
			}
			for _, kind := range []string{"create", "fetch", "exercise", "query_by_key"} {
				out = append(out, shapeCase{name: kind + ": " + label, kind: kind, hasKey: true,
					maintainers: maint, exhaustive: kind == "query_by_key",
					reject: "has an invalid key maintainer", want: shapeUnavailable})
			}
		}
	}
	out = append(out, shapeCase{name: "create: key without maintainers", kind: "create", hasKey: true,
		reject: "missing required key maintainers", want: shapeUnavailable})

	// Whitespace-only maintainers are rejected like empty ones on every
	// node kind, alone and beside a valid maintainer. In particular, an
	// exhaustive QueryByKey with no result must not pass not_visible or
	// never merely because the claiming party is not one of the maintainers.
	whitespace := []struct {
		name  string
		value string
	}{
		{name: "space", value: " "},
		{name: "non-breaking space", value: string(rune(0x00a0))},
		{name: "tab", value: string(rune(9))},
		{name: "newline", value: string(rune(10))},
	}
	for _, ws := range whitespace {
		for _, mixed := range []bool{false, true} {
			maint := []string{ws.value}
			label := ws.name + " maintainer"
			if mixed {
				maint = []string{"Alice::1", ws.value}
				label = "signatory and " + label
			}
			for _, kind := range []string{"create", "fetch", "exercise", "query_by_key"} {
				access := []bool{false}
				if kind == "fetch" || kind == "exercise" {
					access = []bool{false, true}
				}
				for _, byKey := range access {
					name := kind
					if kind == "fetch" || kind == "exercise" {
						if byKey {
							name += " by key"
						} else {
							name += " by id"
						}
					}
					out = append(out, shapeCase{name: name + ": " + label, kind: kind, byKey: byKey, hasKey: true,
						maintainers: maint, exhaustive: kind == "query_by_key",
						reject: "has an empty key maintainer", want: shapeUnavailable})
				}
			}
		}
	}
	return out
}

// shapeFixture returns the committed c02 run. An exercised child is a
// committed ledger event, so the exercise cases record that child in the
// committed events and in Alice's read. Fetches and key queries produce no
// committed ledger event.
func shapeFixture(kind string) (scenario.Document, *runner.Report) {
	doc, rep := c02Fixture(truthfulCobs)
	if kind != "exercise" {
		return doc, rep
	}
	root := strings.Replace(pingBody, `"lastDescendantNodeId":0`, `"lastDescendantNodeId":1`, 1)
	child := `{"nodeId":1,"lastDescendantNodeId":1,"contractId":"c2","templateId":"` + c02Pkg + `:C02:Other","packageName":"c02","choice":"Touch","actingParties":["Alice::1"],"consuming":false}`
	recEvents := json.RawMessage(`[{"ExercisedEvent":` + root + `},{"ExercisedEvent":` + child + `}]`)
	rec := &rep.Records[1]
	rec.Events = recEvents
	for i := range rec.Projections {
		p := &rec.Projections[i]
		switch p.Party {
		case "Alice::1":
			p.Events = []runner.Event{obsEvent("u2", 0, "ExercisedEvent", root), obsEvent("u2", 1, "ExercisedEvent", child)}
		case "Charlie::1":
			p.Events = []runner.Event{obsEvent("u2", 0, "ExercisedEvent", root)}
		}
	}
	return doc, rep
}

// TestInvalidKeyShapesFromWireStayFailClosed checks both supported hashing
// schemes. For every case it checks Dave's not_visible assertion, Dave's
// never invariant, and Dave's matrix cell.
func TestInvalidKeyShapesFromWireStayFailClosed(t *testing.T) {
	for _, scheme := range []string{"HASHING_SCHEME_VERSION_V2", "HASHING_SCHEME_VERSION_V3"} {
		for _, c := range shapeCases() {
			t.Run(scheme+"/"+c.name, func(t *testing.T) {
				led := &fakeSettleLedger{prep: &ledger.PreparedSubmission{Transaction: shapePayload(c), HashingSchemeVersion: scheme}}
				cmd := json.RawMessage("{\"CreateCommand\":{\"templateId\":\"#pkg:Mod:T\",\"createArguments\":{\"owner\":\"Alice::1\"}}}")
				pr, err := (sandboxPreparer{led: led}).Prepare(context.Background(), ledger.SubmitRequest{
					CommandID: "cmd-1", ActAs: []string{"Alice::1"}, Commands: []json.RawMessage{cmd},
				})
				if err != nil {
					t.Fatalf("Prepare: %v", err)
				}
				if led.prepN != 1 {
					t.Fatalf("participant prepare calls = %d, want 1", led.prepN)
				}
				if c.reject != "" {
					if pr.Tree != nil || !strings.Contains(pr.Unavailable, c.reject) {
						t.Fatalf("prepare = %+v, want no tree and error containing %q", pr, c.reject)
					}
				} else {
					if pr.Tree == nil || len(pr.Tree.Roots) != 1 || len(pr.Tree.Roots[0].Children) != 1 {
						t.Fatalf("prepare did not decode the child: %+v", pr)
					}
					n := pr.Tree.Roots[0].Children[0]
					wantMaint := slices.Clone(c.maintainers)
					slices.Sort(wantMaint)
					if n.Kind != c.kind || n.ByKey != c.byKey || !slices.Equal(n.KeyMaintainers, wantMaint) {
						t.Fatalf("decoded kind=%s byKey=%t maintainers=%q, want kind=%s byKey=%t maintainers=%q",
							n.Kind, n.ByKey, n.KeyMaintainers, c.kind, c.byKey, wantMaint)
					}
					if c.kind == "query_by_key" && (n.QueryExhaustive != c.exhaustive || n.QueryFound != c.found) {
						t.Fatalf("decoded query exhaustive=%t found=%t, want %t and %t", n.QueryExhaustive, n.QueryFound, c.exhaustive, c.found)
					}
				}

				doc, rep := shapeFixture(c.kind)
				rep.Records[1].Prepare = &pr
				ref := "C02:Other"
				doc.Steps[1].Expect = &scenario.Expect{NotVisible: []scenario.PartyTemplates{{Party: "Dave", Templates: []string{ref}}}}
				doc.Invariants = []scenario.Invariant{{Never: &scenario.Never{Party: "Dave", Sees: ref}}}
				got := outcomes(evalFixture(t, doc, rep, evidenceFull))
				id := "ping.expect.not_visible[Dave][" + ref + "]"
				if got[id] != c.want {
					t.Errorf("%s = %q, want %q; all outcomes %v", id, got[id], c.want, got)
				}
				neverFound := false
				for k, v := range got {
					if strings.Contains(strings.ToLower(k), "never") {
						neverFound = true
						if v != c.want {
							t.Errorf("%s = %q, want %q", k, v, c.want)
						}
					}
				}
				if !neverFound {
					t.Errorf("no never invariant result in %v", got)
				}

				in, err := buildInput(doc, rep, evidenceFull)
				if err != nil {
					t.Fatal(err)
				}
				g, err := evaluate.BuildGrid(in, doc.Parties)
				if err != nil {
					t.Fatal(err)
				}
				wantState, wantReason := "not visible", ""
				if c.want != "pass/" {
					wantState = "inconclusive"
					wantReason = strings.TrimPrefix(c.want, "inconclusive/")
				}
				// VisibilityCell decides an explicitly requested template even
				// when the grid generates no row for that template.
				if len(in.Steps) != 2 || in.Steps[1].ID != "ping" {
					t.Fatalf("unexpected evaluator steps: %d", len(in.Steps))
				}
				vc, err := evaluate.VisibilityCell(in.Steps[1].Evidence, "Dave", ref, in.VerifiedCases)
				if err != nil {
					t.Fatal(err)
				}
				if string(vc.State) != wantState || vc.Reason != wantReason {
					t.Errorf("visibility cell Dave %s = %+v, want %s %s", ref, vc, wantState, wantReason)
				}

				// C-07 shapes must also appear in the generated grid itself.
				// Other fetches and queries, and steps without a derived view,
				// need not generate a C02:Other row; check any row that exists.
				seen := false
				for _, st := range g.Steps {
					if st.ID != "ping" {
						continue
					}
					for _, row := range st.Rows {
						if row.Template != ref {
							continue
						}
						for _, cell := range row.Cells {
							if cell.Party != "Dave" {
								continue
							}
							seen = true
							if string(cell.Observed.State) != wantState || cell.Observed.Reason != wantReason {
								t.Errorf("matrix Dave %s = %+v derived %+v, want %s %s", ref, cell.Observed, cell.Derived, wantState, wantReason)
							}
						}
					}
				}
				if c.want == shapeC07 && !seen {
					t.Errorf("matrix has no Dave cell for %s", ref)
				}
			})
		}
	}
}
