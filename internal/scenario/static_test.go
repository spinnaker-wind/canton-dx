// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
)

// staticBase is a valid one-step document; the rows below mutate copies.
const staticBase = "version: \"1\"\nname: t\ndars:\n  - .daml/dist/none.dar\nparties:\n  - Alice\nsteps:\n  - id: make\n    actAs:\n      - Alice\n    create:\n      template: \"#p:M:T\"\n      args:\n        owner: $Alice\n"

// TestValidateStaticMatchesValidate pins ValidateStatic to Validate: same
// error (by errors.Is) as Validate on a copy without DARs, for valid and
// invalid documents, and the DAR count cap on top.
func TestValidateStaticMatchesValidate(t *testing.T) {
	rows := map[string]string{
		"valid":      staticBase,
		"no steps":   "version: \"1\"\nname: t\ndars:\n  - a.dar\nparties:\n  - Alice\nsteps: []\n",
		"dangling":   staticBase + "  - id: use\n    actAs:\n      - Alice\n    exercise:\n      contract: \"$nope.created[M:T]\"\n      choice: C\n",
		"unknown":    strings.Replace(staticBase, "actAs:\n      - Alice", "actAs:\n      - Mallory", 1),
		"duplicates": staticBase + "  - id: make\n    actAs:\n      - Alice\n    create:\n      template: \"#p:M:T\"\n      args:\n        owner: $Alice\n",
	}
	// failing counts the rows on which Validate fails, so the test cannot
	// pass by skipping every invalid row.
	failing := 0
	for name, body := range rows {
		doc, err := YAMLLoader{}.Parse([]byte(body))
		if err != nil {
			// A loader-level refusal never reaches Validate; skip the row
			// but say so (M4-S4: skips print SKIPPED).
			t.Logf("SKIPPED row %q: the loader refuses it first: %v", name, errors.Unwrap(err))
			continue
		}
		stripped := *doc
		stripped.DARs = nil
		want := Validate(stripped, "")
		if want != nil {
			failing++
		}
		got := ValidateStatic(*doc)
		if (want == nil) != (got == nil) || (want != nil && !errors.Is(got, errors.Unwrap(want)) && got.Error() != want.Error()) {
			t.Errorf("%s: ValidateStatic %v, Validate %v", name, got, want)
		}
	}
	if failing < 3 {
		t.Fatalf("only %d invalid rows reached Validate; the equivalence check is vacuous", failing)
	}
}

// TestValidateStaticDARs: the DAR list is never opened (a missing file, a
// directory and an unreadable name are all fine), and only the count cap
// applies.
func TestValidateStaticDARs(t *testing.T) {
	doc, err := YAMLLoader{}.Parse([]byte(staticBase))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateStatic(*doc); err != nil {
		t.Fatalf("missing DAR file must be fine: %v", err)
	}
	d := *doc
	d.DARs = make([]string, runmodel.MaxDARCount)
	for i := range d.DARs {
		d.DARs[i] = filepath.Join("sub", "a.dar")
	}
	if err := ValidateStatic(d); err != nil {
		t.Fatalf("at the cap: %v", err)
	}
	d.DARs = append(d.DARs, "one-more.dar")
	if err := ValidateStatic(d); !errors.Is(err, ErrTooManyDARs) {
		t.Fatalf("over the cap: %v", err)
	}
	if err := ValidateStatic(Document{}); !errors.Is(err, ErrNoSteps) {
		t.Fatalf("empty document: %v", err)
	}
	// Validate with an empty root and DARs present reports ErrNoWorkspace;
	// ValidateStatic must not.
	if err := Validate(*doc, ""); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("Validate precondition: %v", err)
	}
	// And it does not touch the disk: run it from an empty temp dir whose
	// DAR names would exist nowhere.
	t.Chdir(t.TempDir())
	if err := ValidateStatic(*doc); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir("."); len(entries) != 0 {
		t.Fatalf("ValidateStatic created files: %v", entries)
	}
}
