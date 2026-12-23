// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// discloseYAML wraps one step body in a three-step scenario: Alice
// creates Target, Alice creates Gate, and step "read" is the step
// under test. body is the YAML text after "  - id: read".
func discloseYAML(body string) string {
	return `version: 1
name: disc
dars: [lib/app.dar]
parties: [Alice, Charlie]
steps:
  - {id: mk, actAs: [Alice], create: {template: "M:Target", args: {owner: $Alice}}}
  - {id: gate, actAs: [Alice], create: {template: "M:Gate", args: {owner: $Alice}}}
  - id: read
` + body
}

// TestYAMLDisclose pins the step-level disclose key: a missing key is
// accepted (nil), a list of created-contract selectors is kept in
// order and copied to runner.Step by ToRunner, and every malformed
// value is refused with ErrInvalidValue naming the step, never the
// value. It matters because C-04 needs the key, and a typo must stay
// an exit 4 load error, not a silent run without disclosure.
func TestYAMLDisclose(t *testing.T) {
	t.Parallel()
	const ex = "    actAs: [Charlie]\n    exercise: {contract: \"$gate.created[M:Gate]\", choice: Read, args: {}}\n"
	t.Run("valid", func(t *testing.T) {
		t.Parallel()
		doc, err := LoadReader(strings.NewReader(discloseYAML(ex+"    disclose:\n      - $mk.created[M:Target]\n      - $mk.created[M:Target]#2\n")), YAMLLoader{})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"$mk.created[M:Target]", "$mk.created[M:Target]#2"}
		if got := doc.Steps[2].Disclose; !reflect.DeepEqual(got, want) {
			t.Fatalf("Disclose = %q, want %q", got, want)
		}
		if doc.Steps[0].Disclose != nil || doc.Steps[1].Disclose != nil {
			t.Fatal("steps without the key must keep a nil Disclose")
		}
		if got := doc.ToRunner().Steps[2].Disclose; !reflect.DeepEqual(got, want) {
			t.Fatalf("ToRunner Disclose = %q, want %q", got, want)
		}
	})
	t.Run("missing is accepted", func(t *testing.T) {
		t.Parallel()
		doc, err := LoadReader(strings.NewReader(discloseYAML(ex)), YAMLLoader{})
		if err != nil || doc.Steps[2].Disclose != nil {
			t.Fatalf("got (%v, %v)", doc, err)
		}
	})
	rows := map[string]string{
		"empty list":          ex + "    disclose: []\n",
		"not a list":          ex + "    disclose: $mk.created[M:Target]\n",
		"a mapping":           ex + "    disclose: {a: b}\n",
		"null":                ex + "    disclose:\n",
		"non-string entry":    ex + "    disclose: [7]\n",
		"nested list entry":   ex + "    disclose: [[\"$mk.created[M:Target]\"]]\n",
		"bad selector":        ex + "    disclose: [\"$mk.creatd[M:Target]\"]\n",
		"party alias":         ex + "    disclose: [\"$Alice\"]\n",
		"result selector":     ex + "    disclose: [\"$mk.result\"]\n",
		"literal contract":    ex + "    disclose: [\"00abc\"]\n",
		"on a create step":    "    actAs: [Alice]\n    create: {template: \"M:T\", args: {}}\n    disclose: [\"$mk.created[M:Target]\"]\n",
		"unknown sibling key": ex + "    disclosee: [\"$mk.created[M:Target]\"]\n",
	}
	for name, body := range rows {
		t.Run("rejects "+name, func(t *testing.T) {
			t.Parallel()
			doc, err := LoadReader(strings.NewReader(discloseYAML(body)), YAMLLoader{})
			if doc != nil || err == nil || !errors.As(err, new(*Error)) {
				t.Fatalf("got (%v, %v), want a load error", doc, err)
			}
			if name != "unknown sibling key" && name != "null" && !errors.Is(err, ErrInvalidValue) {
				t.Errorf("err = %v, want ErrInvalidValue", err)
			}
		})
	}
	t.Run("error names the step and not the value", func(t *testing.T) {
		t.Parallel()
		_, err := LoadReader(strings.NewReader(discloseYAML(ex+"    disclose: [ZQXCANARY]\n")), YAMLLoader{})
		if err == nil || !strings.Contains(err.Error(), `step "read"`) || strings.Contains(err.Error(), "ZQXCANARY") {
			t.Fatalf("err = %v", err)
		}
	})
}

// TestValidateDisclose pins the pre-boot rules for a Disclose list:
// each selector must name an earlier step (the same ErrDanglingRef as
// exercise.contract, so exit 4), and a create step may not carry one.
func TestValidateDisclose(t *testing.T) {
	t.Parallel()
	mk := func(disclose ...string) Document {
		d := refsDoc("$issue.created[Mod:T]", nil)
		d.Steps[1].Disclose = disclose
		return d
	}
	if err := Validate(mk("$issue.created[Mod:T]"), t.TempDir()); errors.Is(err, ErrDanglingRef) || errors.Is(err, ErrStepAction) {
		t.Fatalf("earlier step refused: %v", err)
	}
	if err := Validate(mk("$use.created[Mod:T]"), t.TempDir()); !errors.Is(err, ErrDanglingRef) {
		t.Errorf("self reference: %v, want ErrDanglingRef", err)
	}
	if err := Validate(mk("$nope.created[Mod:T]"), t.TempDir()); !errors.Is(err, ErrDanglingRef) {
		t.Errorf("missing step: %v, want ErrDanglingRef", err)
	}
	d := mk()
	d.Steps[0].Disclose = []string{"$issue.created[Mod:T]"}
	if err := Validate(d, t.TempDir()); !errors.Is(err, ErrStepAction) {
		t.Errorf("disclose on create: %v, want ErrStepAction", err)
	}
}
