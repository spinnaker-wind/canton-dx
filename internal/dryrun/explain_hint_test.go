// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
)

// explainSuggestion is the text that marks the "cdx explain <code>" hint.
const explainSuggestion = `Run "cdx explain `

// uncatalogedHint is the sentence printed for a rejection code that the
// built-in error catalog does not hold.
const uncatalogedHint = `Look the code up in the error catalog reference; "cdx explain" knows only the cataloged codes.`

// rejectionText renders the text report for a rejected dry-run with code.
func rejectionText(t *testing.T, code string) string {
	t.Helper()
	var b bytes.Buffer
	r := NewReport(Input{Mode: "exercise"}, &Answer{Outcome: OutcomeRejected, RejectCode: code, RejectStatus: 400})
	if err := WriteText(&b, r); err != nil {
		t.Fatalf("WriteText(%s): %v", code, err)
	}
	return b.String()
}

// TestRejectionHintCatalogedCodes checks that every code in the built-in
// error catalog, which is the catalog "cdx explain" reads, still gets the
// "cdx explain <code>" suggestion, and that the catalog holds exactly the
// ten documented entries.
func TestRejectionHintCatalogedCodes(t *testing.T) {
	cat, err := errcatalog.Embedded()
	if err != nil {
		t.Fatalf("errcatalog.Embedded: %v", err)
	}
	codes := cat.Codes()
	if len(codes) != 10 {
		t.Fatalf("catalog holds %d codes, want the 10 documented entries", len(codes))
	}
	for _, code := range codes {
		out := rejectionText(t, code)
		want := fmt.Sprintf(`rejected by the participant: %s (HTTP 400). Run "cdx explain %s" for the likely cause.`, code, code)
		if !strings.Contains(out, want) {
			t.Errorf("cataloged code %s: text report lacks %q:\n%s", code, want, out)
		}
		if strings.Contains(out, uncatalogedHint) {
			t.Errorf("cataloged code %s: text report prints the uncataloged hint:\n%s", code, out)
		}
	}
}

// TestRejectionHintUncatalogedCodes checks that a rejection code outside
// the built-in error catalog never gets the "cdx explain <code>"
// suggestion. COMMAND_PREPROCESSING_FAILED is a real dry-run rejection code
// (see rejectionCode in prepare.go) that the catalog does not hold.
func TestRejectionHintUncatalogedCodes(t *testing.T) {
	cat, err := errcatalog.Embedded()
	if err != nil {
		t.Fatalf("errcatalog.Embedded: %v", err)
	}
	for _, code := range []string{
		"COMMAND_PREPROCESSING_FAILED",
		"DAML_INTERPRETATION_ERROR",
		"INTERPRETATION_USER_ERROR",
		"DUPLICATE_CONTRACT_KEY",
		"INCONSISTENT_CONTRACT_KEY",
		"CDX001",
		"CDX999",
		"",
	} {
		if _, ok := cat.Lookup(code); ok {
			t.Fatalf("test assumption broken: %q is in the catalog", code)
		}
		out := rejectionText(t, code)
		if strings.Contains(out, explainSuggestion) {
			t.Errorf("uncataloged code %q: text report suggests cdx explain:\n%s", code, out)
		}
		want := fmt.Sprintf("rejected by the participant: %s (HTTP 400). %s", code, uncatalogedHint)
		if !strings.Contains(out, want) {
			t.Errorf("uncataloged code %q: text report lacks %q:\n%s", code, want, out)
		}
	}
}
