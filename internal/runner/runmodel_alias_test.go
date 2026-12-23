// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"reflect"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
)

// TestRunmodelAliasesAreIdentical pins the M4S3-D10 split: the data types
// and DAR caps moved to internal/runmodel (net-free) and are re-exported
// here, so every existing caller sees the same types and values as before.
// A type alias has the same reflect.Type as its target, so equality of the
// two types proves there is no conversion and no new type; a non-alias
// declaration (type Scenario runmodel.Scenario) would fail this test.
func TestRunmodelAliasesAreIdentical(t *testing.T) {
	pairs := []struct {
		name         string
		alias, model reflect.Type
	}{
		{"Scenario", reflect.TypeOf(Scenario{}), reflect.TypeOf(runmodel.Scenario{})},
		{"Step", reflect.TypeOf(Step{}), reflect.TypeOf(runmodel.Step{})},
		{"Create", reflect.TypeOf(Create{}), reflect.TypeOf(runmodel.Create{})},
		{"Exercise", reflect.TypeOf(Exercise{}), reflect.TypeOf(runmodel.Exercise{})},
	}
	for _, p := range pairs {
		if p.alias != p.model {
			t.Errorf("runner.%s is not the same type as runmodel.%s", p.name, p.name)
		}
		// The name must stay the one callers and error text already show.
		if p.alias.Name() != p.name {
			t.Errorf("type name %q, want %q", p.alias.Name(), p.name)
		}
	}
	if MaxDARBytes != 32<<20 || MaxDARCount != 16 || MaxDARAggregateBytes != 64<<20 {
		t.Errorf("DAR caps changed: %d %d %d", MaxDARBytes, MaxDARCount, MaxDARAggregateBytes)
	}
	if MaxDARBytes != runmodel.MaxDARBytes || MaxDARCount != runmodel.MaxDARCount || MaxDARAggregateBytes != runmodel.MaxDARAggregateBytes {
		t.Error("runner DAR caps differ from runmodel")
	}
}
