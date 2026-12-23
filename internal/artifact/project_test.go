// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// hexPkg is a 64-character lowercase hexadecimal package id, the form a
// live ledger puts in front of Module:Entity in a created event's
// templateId.
const hexPkg = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// rawCreated is a created event as a participant sends it once decoded
// as generic JSON: the contract id, a template id with the template
// placeholder %s, and the fields a live event adds that a golden file
// leaves out (offset, node id, witnesses, creation time, blob).
const rawCreated = `{"offset":5,"nodeId":0,"contractId":"00ab","templateId":"%s",
"witnessParties":["Alice","Bob"],"signatories":["Alice"],"observers":["Bob"],
"createdAt":"2026-12-01T10:00:00Z","createdEventBlob":"Zm9v","packageName":"c01",
"createArgument":{"owner":"Alice"}}`

// decode turns JSON text into the generic value the runner stores in a
// report's observed events (objects are map[string]any, numbers float64).
//
// t is the running test; a malformed text fails it at once.
//
// text is the JSON document to decode.
//
// The result is the decoded value.
func decode(t *testing.T, text string) any {
	t.Helper()
	// v receives the decoded document.
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("bad test JSON %q: %v", text, err)
	}
	return v
}

// created decodes rawCreated with templateID filled in.
//
// t is the running test.
//
// templateID is the text placed in the event's templateId field.
//
// The result is the decoded raw created event.
func created(t *testing.T, templateID string) any {
	return decode(t, strings.Replace(rawCreated, "%s", templateID, 1))
}

// want is the golden-subset event ProjectEvent must return for a
// recognized created event with contract id "00ab".
//
// template is the short Module:Entity text expected in the result.
//
// The result is the expected projected event.
func want(template string) any {
	return map[string]any{"contractId": "00ab", "template": template}
}

// TestProjectEventCreated checks that a raw created event is reduced to
// its contract id and short template, with true, for both accepted
// package forms, and that $ and _ in identifiers and dotted modules are
// kept. The reduced shape is what a committed golden keeps, so a live
// event can only match one if this reduction is right.
func TestProjectEventCreated(t *testing.T) {
	// cases lists each template id and the short template expected.
	cases := []struct {
		// name states the case as a sentence.
		name string
		// templateID is the event's templateId text.
		templateID string
		// short is the expected template in the projected event.
		short string
	}{
		{"a 64-hex package id gives Module:Entity", hexPkg + ":C01:ObservedNote", "C01:ObservedNote"},
		{"a #name package gives Module:Entity", "#c01-notes:C01:ObservedNote", "C01:ObservedNote"},
		{"a #name package with digits and underscores", "#c01_2:C01:ObservedNote", "C01:ObservedNote"},
		{"a dotted module is kept whole", hexPkg + ":Main.Sub.Iou:Iou_2", "Main.Sub.Iou:Iou_2"},
		{"a three-segment dotted module", "#p:A.B.C.D:Note", "A.B.C.D:Note"},
		{"$ and _ in a module segment and the entity", hexPkg + ":$Main_1:No$te_", "$Main_1:No$te_"},
		{"$ starting a dotted segment", "#p:A.$B:Note$u0027", "A.$B:Note$u0027"},
		{"an underscore starting a module", hexPkg + ":_M:E", "_M:E"},
		{"a dotted entity is kept whole", hexPkg + ":Mod:Outer.Inner", "Mod:Outer.Inner"},
		{"a dotted module and a three-segment dotted entity", "#p:A.B:C.D.E", "A.B:C.D.E"},
		{"$ and _ inside entity segments", hexPkg + ":Mod:O$1.I_2", "Mod:O$1.I_2"},
	}
	// tc is one case.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got is the projected event; ok says whether it was reduced.
			got, ok := artifact.ProjectEvent(created(t, tc.templateID))
			if !ok || !reflect.DeepEqual(got, want(tc.short)) {
				t.Fatalf("ProjectEvent = %#v, %v; want %#v, true", got, ok, want(tc.short))
			}
		})
	}
}

// TestProjectEventFieldKinds checks that each created-only field alone is
// enough to recognize a created event, and that each exercised field
// alone keeps an event from being projected. Both lists are matched by
// name, so a name missing from either list would misclassify a live event.
func TestProjectEventFieldKinds(t *testing.T) {
	// field is each field name tried.
	for _, field := range []string{"createdAt", "createArgument", "createdEventBlob"} {
		// ev is an event holding only the ids and that one field.
		ev := decode(t, `{"contractId":"00ab","templateId":"`+hexPkg+`:C01:N","`+field+`":1}`)
		// got is the projected event; ok says whether it was reduced.
		got, ok := artifact.ProjectEvent(ev)
		if !ok || !reflect.DeepEqual(got, want("C01:N")) {
			t.Errorf("created-only field %q: ProjectEvent = %#v, %v; want true", field, got, ok)
		}
	}
	// field is each exercised field name tried.
	for _, field := range []string{"choice", "choiceArgument", "consuming", "actingParties", "exerciseResult"} {
		// ev is a created-shaped event that also holds that one field.
		ev := decode(t, `{"contractId":"00ab","templateId":"`+hexPkg+`:C01:N","createdAt":1,"`+field+`":1}`)
		// got is what ProjectEvent returned; ok says whether it was reduced.
		got, ok := artifact.ProjectEvent(ev)
		if ok || !reflect.DeepEqual(got, ev) {
			t.Errorf("exercised field %q: ProjectEvent = %#v, %v; want unchanged, false", field, got, ok)
		}
	}
}

// TestProjectEventJSONShape checks that a projected event encodes as
// exactly the two golden keys, sorted, so the golden bytes match.
func TestProjectEventJSONShape(t *testing.T) {
	// got is the projected event; ok says whether it was reduced.
	got, ok := artifact.ProjectEvent(created(t, hexPkg+":C01:ObservedNote"))
	// b is the projected event encoded as JSON; err is any encoding
	// failure, which would be a test bug because the value is plain maps.
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || string(b) != `{"contractId":"00ab","template":"C01:ObservedNote"}` {
		t.Fatalf("encoded event = %s, ok = %v", b, ok)
	}
}

// TestProjectEventUnchanged checks that an event ProjectEvent does not
// recognize comes back as the same value with false, so a golden compare
// against it fails visibly instead of passing on a guess. The table has
// one row per reason: an already projected event (idempotence), an
// exercised event (its shape is not projected yet), the bare created
// event the fake ledger emits, missing or malformed ids, and template
// ids that do not parse.
func TestProjectEventUnchanged(t *testing.T) {
	// cases lists each input that must come back unchanged with false.
	cases := []struct {
		// name states the case as a sentence.
		name string
		// in is the input event.
		in any
	}{
		{"an already projected event", want("C01:ObservedNote")},
		{"an exercised event", decode(t, `{"contractId":"00ab","templateId":"`+hexPkg+`:C01:N","choice":"Archive","consuming":true,"actingParties":["Alice"],"createdAt":"x"}`)},
		{"the fake ledger's bare created event", decode(t, `{"contractId":"cid-1","templateId":"C01:ObservedNote"}`)},
		{"the fake ledger's bare created event with a hex package", decode(t, `{"contractId":"cid-1","templateId":"`+hexPkg+`:C01:ObservedNote"}`)},
		{"an event with an empty contract id", decode(t, `{"contractId":"","templateId":"`+hexPkg+`:C01:N","createdAt":"x"}`)},
		{"an event with a numeric contract id", decode(t, `{"contractId":7,"templateId":"`+hexPkg+`:C01:N","createdAt":"x"}`)},
		{"an event with no contract id", decode(t, `{"templateId":"`+hexPkg+`:C01:N","createdAt":"x"}`)},
		{"an event with a numeric template id", decode(t, `{"contractId":"00ab","templateId":7,"createdAt":"x"}`)},
		{"an event with no template id", decode(t, `{"contractId":"00ab","createdAt":"x"}`)},
		{"an empty template id", created(t, "")},
		{"a bare Module:Entity template id", created(t, "C01:ObservedNote")},
		{"a package name without '#'", created(t, "c01-notes:C01:ObservedNote")},
		{"a template with four parts", created(t, hexPkg+":b:C01:N")},
		{"a '#' on a short template", created(t, "#C01:ObservedNote")},
		{"a second '#' on the package", created(t, "##p:C01:N")},
		{"an empty package name after '#'", created(t, "#:C01:N")},
		{"an empty package", created(t, ":C01:N")},
		{"a package with a space", created(t, "a b:C01:N")},
		{"a '#' inside the package", created(t, "p#x:C01:N")},
		{"a colon-free package name with a dot", created(t, "#a.b:C01:N")},
		{"a hex package id of 63 characters", created(t, hexPkg[:63]+":C01:N")},
		{"a hex package id of 65 characters", created(t, hexPkg+"0:C01:N")},
		{"a short hex package id", created(t, "abcd:C01:N")},
		{"an uppercase hex package id", created(t, strings.ToUpper(hexPkg)+":C01:N")},
		{"a hex package id with a non-hex letter", created(t, hexPkg[:63]+"g:C01:N")},
		{"a '-' in the module", created(t, hexPkg+":C-01:N")},
		{"a '-' in the entity", created(t, hexPkg+":C01:N-1")},
		{"an empty entity", created(t, hexPkg+":C01:")},
		{"an entity starting with a digit", created(t, hexPkg+":C01:1N")},
		{"a module segment starting with a digit", created(t, hexPkg+":1C01:N")},
		{"an empty module part", created(t, hexPkg+":C01.:N")},
		{"a doubled dot in the module", created(t, hexPkg+":C..01:N")},
		{"a leading dot in the module", created(t, hexPkg+":.C01:N")},
		{"a module with a space", created(t, hexPkg+":C 01:N")},
		{"an entity with a trailing dot", created(t, hexPkg+":Mod:Outer.")},
		{"an entity with a leading dot", created(t, hexPkg+":Mod:.Inner")},
		{"a doubled dot in the entity", created(t, hexPkg+":Mod:A..B")},
		{"an entity segment starting with a digit", created(t, hexPkg+":Mod:A.1B")},
		{"a '-' in a later entity segment", created(t, hexPkg+":Mod:A.B-C")},
		{"a '#'-name package with a ':' in it", created(t, "#p:q:M:E")},
		{"a text that is not an object", "C01:ObservedNote"},
		{"a nil event", nil},
		{"a list", []any{"x"}},
	}
	// tc is one case.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got is what ProjectEvent returned; ok says whether it was reduced.
			got, ok := artifact.ProjectEvent(tc.in)
			if ok || !reflect.DeepEqual(got, tc.in) {
				t.Fatalf("ProjectEvent = %#v, %v; want the input %#v, false", got, ok, tc.in)
			}
		})
	}
}

// TestProjectEventIdempotent checks that projecting twice gives the same
// result as projecting once, and that the second projection reports
// false because the event is already reduced. A normalizer that runs on
// every writer needs this so a report that was already projected (a
// golden) is not changed again.
func TestProjectEventIdempotent(t *testing.T) {
	// in is a recognized created event.
	in := created(t, hexPkg+":C01:ObservedNote")
	// once is the first projection; okOnce says it was reduced.
	once, okOnce := artifact.ProjectEvent(in)
	// twice is the second projection; okTwice says whether it was reduced again.
	twice, okTwice := artifact.ProjectEvent(once)
	if !okOnce || okTwice || !reflect.DeepEqual(once, twice) || !reflect.DeepEqual(once, want("C01:ObservedNote")) {
		t.Fatalf("not idempotent: once %#v (%v), twice %#v (%v)", once, okOnce, twice, okTwice)
	}
}

// TestProjectEventDoesNotMutate checks that ProjectEvent leaves its input
// untouched, because the raw report it comes from is still written
// as-is by Write.
func TestProjectEventDoesNotMutate(t *testing.T) {
	// ev is the input; before is an independent decode of the same text.
	ev, before := created(t, hexPkg+":C01:ObservedNote"), created(t, hexPkg+":C01:ObservedNote")
	artifact.ProjectEvent(ev)
	if !reflect.DeepEqual(ev, before) {
		t.Fatalf("input changed: %#v", ev)
	}
}
