// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ifaceScenario wraps one exercise body in a minimal valid scenario.
func ifaceScenario(exercise string) string {
	return "version: \"1\"\nname: iface\ndars: [a.dar]\nparties: [Alice]\nsteps:\n" +
		"  - id: create-asset\n    actAs: [Alice]\n    create: {template: \"#iface-demo:Asset:Asset\", args: {owner: $Alice}}\n" +
		"  - id: use-asset\n    actAs: [Alice]\n    exercise:\n" + exercise
}

// TestInterfaceExerciseLoadsOptionalInterface pins that an exercise step
// may name the interface whose choice it exercises directly, and that a
// step without the key keeps an empty interface.
func TestInterfaceExerciseLoadsOptionalInterface(t *testing.T) {
	t.Parallel()
	doc, err := (YAMLLoader{}).Parse([]byte(ifaceScenario(
		"      contract: \"$create-asset.created[Asset:Asset]\"\n      choice: Transfer\n      interface: \"#iface-demo:Asset:Holding\"\n      args: {}\n")))
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Steps[1].Exercise.Interface; got != "#iface-demo:Asset:Holding" {
		t.Fatalf("Interface = %q", got)
	}
	plain, err := (YAMLLoader{}).Parse([]byte(ifaceScenario(
		"      contract: \"$create-asset.created[Asset:Asset]\"\n      choice: Transfer\n      args: {}\n")))
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.Steps[1].Exercise.Interface; got != "" {
		t.Fatalf("Interface without the key = %q", got)
	}
}

// TestInterfaceExerciseRefusesMalformedIdentifier pins that the optional
// interface identifier is checked with the template reference grammar
// (templateRefPattern, at most maxTemplateRefBytes) and that a malformed
// value is refused with a clear error before any sandbox starts.
func TestInterfaceExerciseRefusesMalformedIdentifier(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"Holding", "Asset:", ":Holding", "a b:Holding", "Asset:Holding:Extra", "#:Asset:Holding", strings.Repeat("A", 250) + ":Holding"} {
		doc, err := (YAMLLoader{}).Parse([]byte(ifaceScenario(
			"      contract: \"$create-asset.created[Asset:Asset]\"\n      choice: Transfer\n      interface: \"" + bad + "\"\n      args: {}\n")))
		if err == nil {
			err = ValidateStatic(*doc)
		}
		if !errors.Is(err, ErrInvalidInterface) {
			t.Errorf("interface %q: err = %v, want ErrInvalidInterface", bad, err)
		}
	}
	for _, good := range []string{"Asset:Holding", "Assets.V1:Holding", "#iface-demo:Asset:Holding"} {
		doc, err := (YAMLLoader{}).Parse([]byte(ifaceScenario(
			"      contract: \"$create-asset.created[Asset:Asset]\"\n      choice: Transfer\n      interface: \"" + good + "\"\n      args: {}\n")))
		if err != nil {
			t.Errorf("interface %q: %v", good, err)
			continue
		}
		if doc.Steps[1].Exercise.Interface != good {
			t.Errorf("interface %q not kept", good)
		}
	}
}

// TestInterfaceExerciseSchemaDeclaresInterface checks both copies of the
// scenario schema declare the optional interface property on exercise
// with the template reference constraints.
func TestInterfaceExerciseSchemaDeclaresInterface(t *testing.T) {
	t.Parallel()
	a, err := os.ReadFile(filepath.Join("..", "..", "schemas", "scenario.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join("..", "mcptools", "schemas", "scenario.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Fatal("the two scenario schema copies differ")
	}
	s := string(a)
	i := strings.Index(s, "\"$defs\"")
	j := strings.Index(s[i:], "\n    \"exercise\": {\n")
	if j < 0 || !strings.Contains(s[i+j:i+j+900], "\"interface\"") {
		t.Fatal("schemas/scenario.v1.json exercise does not declare \"interface\"")
	}
}
