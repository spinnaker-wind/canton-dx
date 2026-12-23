// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"errors"
	"strings"
	"testing"
)

// TestReadRejectsEmptyRequiredMeta is the regression test for independent security review S7
// LOW-2 (M4-S11): artifact.Read must refuse a report whose required meta
// strings are present but empty. The first row is the fuzz crasher that
// the independent security reviewer saved (also committed as the FuzzRead seed
// testdata/fuzz/FuzzRead/d0679f794809600a). Each later row empties exactly
// one field of the valid base report, so a failure names one cause. The
// last row is the failing twin in the other direction: the unchanged base
// report must still be accepted, so a check that rejects too much fails.
func TestReadRejectsEmptyRequiredMeta(t *testing.T) {
	crasher := `{"schema":"cdx.report.v1","sensitivity":"cross-party","meta":{"backend":"","tier":"T1","evidenceClass":"","claimsScope":""},"parties":{},"steps":[],"assertions":[]}`
	with := func(field, value string) string {
		// Replace the base report's value of one meta field.
		switch field {
		case "backend":
			return strings.Replace(baseReport, `"backend":"sandbox"`, `"backend":"`+value+`"`, 1)
		case "evidenceClass":
			return strings.Replace(baseReport, `"evidenceClass":"observed"`, `"evidenceClass":"`+value+`"`, 1)
		}
		t.Fatalf("unknown field %s", field)
		return ""
	}
	if _, err := Read([]byte(baseReport)); err != nil {
		t.Fatalf("base report must be accepted: %v", err)
	}
	for _, c := range []struct{ name, in string }{
		{"crasher: backend, evidenceClass and claimsScope empty", crasher},
		{"backend empty", with("backend", "")},
		{"evidenceClass empty", with("evidenceClass", "")},
		{"claimsScope empty", strings.Replace(baseReport, `"claimsScope":"scope text"`, `"claimsScope":""`, 1)},
	} {
		v, err := Read([]byte(c.in))
		if err == nil || v != nil || !errors.Is(err, ErrReadSchema) {
			t.Errorf("%s: got view %v, err %v; want ErrReadSchema", c.name, v != nil, err)
		}
	}
}
