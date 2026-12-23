// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact_test

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// ExampleNormalize shows Normalize dropping a volatile tool version
// and replacing a per-run party hint with the stable party name, so
// two runs of the same scenario can be compared as golden files.
func ExampleNormalize() {
	raw := artifact.Report{ // raw is an un-normalized report: Cdx must disappear, and Parties maps "Alice" to a per-run hint.
		Meta:    artifact.Meta{Cdx: "0.0.0-dev", Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"},
		Parties: map[string]string{"Alice": "Alice::run-1"},
	}
	got, err := artifact.Normalize(raw) // got is the golden view of raw (a copy). err must be nil for this fixture.
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("cdx empty: %t\n", got.Meta.Cdx == "")
	fmt.Printf("party Alice: %s\n", got.Parties["Alice"])
	// Output:
	// cdx empty: true
	// party Alice: Alice
}

// ExampleWrite shows Write encoding the raw view as deterministic
// two-space JSON with a trailing newline, keeping the tool version
// so a human-readable report still records it. Only the schema and
// cdx lines are printed, so Output stays short and does not include
// the claimsScope string that prepare inserts.
func ExampleWrite() {
	report := artifact.Report{ // report is a minimal raw document whose Cdx version must appear in the encoding.
		Meta: artifact.Meta{Cdx: "0.0.0-dev", Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"},
	}
	var buf bytes.Buffer                                 // buf receives the JSON bytes so the example can inspect them without a file.
	if err := artifact.Write(&buf, report); err != nil { // err must be nil for this fixture
		fmt.Println(err)
		return
	}
	out := buf.String() // out is the encoded report, including the encoder's trailing newline.
	printSchemaAndCdx(out)
	// Output:
	// "schema": "cdx.report.v1",
	// "cdx": "0.0.0-dev",
}

// ExampleWriteNormalized shows WriteNormalized omitting the volatile
// Cdx tool version that Write keeps, so a golden file does not churn
// when the version pin changes. The Output is only the schema line:
// there is no cdx field, and `"schema": "cdx.report.v1"` is not a cdx key.
func ExampleWriteNormalized() {
	report := artifact.Report{ // report is the same raw fixture as ExampleWrite, so the Output contrast is the missing cdx field.
		Meta: artifact.Meta{Cdx: "0.0.0-dev", Backend: "sandbox", Tier: "T2", EvidenceClass: "observed"},
	}
	var buf bytes.Buffer                                           // buf receives the normalized JSON bytes.
	if err := artifact.WriteNormalized(&buf, report); err != nil { // err must be nil
		fmt.Println(err)
		return
	}
	out := buf.String() // out is the golden encoding. `"cdx"` does not match schema "cdx.report.v1".
	printSchemaAndCdx(out)
	// Output:
	// "schema": "cdx.report.v1",
}

// printSchemaAndCdx writes the trimmed JSON lines that start with the
// "schema" or "cdx" keys from encoded. It exists so the Write examples
// can show those fields without dumping claimsScope or the rest of the
// document.
//
// encoded is the UTF-8 JSON produced by Write or WriteNormalized,
// including a trailing newline and two-space indent.
func printSchemaAndCdx(encoded string) {
	// line is one raw line of the encoded document, including indent.
	for _, line := range strings.Split(encoded, "\n") {
		// trim is line with leading and trailing whitespace removed so
		// a key match does not depend on indent. Format: a JSON line
		// such as `"cdx": "0.0.0-dev",`.
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, `"schema"`) || strings.HasPrefix(trim, `"cdx"`) {
			fmt.Println(trim)
		}
	}
}
