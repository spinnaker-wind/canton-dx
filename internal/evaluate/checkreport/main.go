// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Command checkreport is the CI gate of issue #292 slice 3: it runs
// evaluate.CheckReport, with the committed divergence allowlist, on
// every normalized report named on the command line. ci.sh
// (corpus-golden) runs it on every corpus report, so a report holding
// an unexplained CDX-W-DERIVED-MISMATCH, or one that is not a valid
// report (ErrInvalidReport), fails CI. It is internal tooling, not part
// of the cdx command line, and has no dependency outside the standard
// library and this module.
//
// Usage: go run ./internal/evaluate/checkreport <report.json>...
//
// Exit codes: 0 every report is clean; 1 at least one report failed the
// check (one "checkreport: FAIL <path>: <reason>" line each); 2 usage
// error, an unreadable file, or an invalid committed allowlist.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/spinnaker-wind/canton-dx/internal/evaluate"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run checks each path in paths and returns the exit code.
func run(paths []string, stdout, stderr io.Writer) int {
	if len(paths) == 0 {
		_, _ = fmt.Fprintln(stderr, "checkreport: usage: checkreport <report.json>...")
		return 2
	}
	allow, err := evaluate.Committed()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "checkreport: the committed allowlist is invalid: %v\n", err)
		return 2
	}
	code := 0
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "checkreport: cannot read %q: %v\n", p, err)
			return 2
		}
		if _, err := evaluate.CheckReport(data, allow); err != nil {
			_, _ = fmt.Fprintf(stderr, "checkreport: FAIL %q: %v\n", p, err)
			code = 1
			continue
		}
		_, _ = fmt.Fprintf(stdout, "checkreport: PASS %q\n", p)
	}
	return code
}
