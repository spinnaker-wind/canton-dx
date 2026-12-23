// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Command prepublish-audit runs the pre-publish audit package (milestone M6,
// slice M6-S10; see internal/prepublish for the rules and report format).
//
// Usage:
//
//	go run ./cmd/prepublish-audit --out <dir outside the repository> [--repo <dir>] [--denylist-file <file>] [--remote <name>]
//
// --out is required and must resolve outside the repository root; a path
// inside the repository, including one reached through a symlink, is refused
// with exit code 2 and nothing is written. The external private denylist is
// read from --denylist-file and/or the environment variables
// CDX_PUBLIC_SAFETY_DENYLIST_FILE and CDX_PUBLIC_SAFETY_DENYLIST, the same
// variables the docscheck public-safety test uses.
//
// Exit codes: 0 overall PASS, 1 overall FAIL, 2 usage error, refused output
// directory or audit error, 3 overall REVIEW, 4 overall SKIPPED.
//
// Standard output prints only the overall status, the status of each
// dimension, and the report file names. It never prints findings.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/spinnaker-wind/canton-dx/internal/prepublish"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.LookupEnv))
}

// run parses args and executes the audit. It is separated from main so tests
// can call it.
func run(args []string, stdout, stderr io.Writer, lookupEnv func(string) (string, bool)) int {
	fs := flag.NewFlagSet("prepublish-audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", ".", "directory inside the repository under audit")
	out := fs.String("out", "", "output directory outside the repository (required)")
	deny := fs.String("denylist-file", "", "optional external private denylist file (one term per line)")
	remote := fs.String("remote", "", "optional configured remote name whose advertised refs are inventoried")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "prepublish-audit: unexpected positional arguments")
		return 2
	}
	if *out == "" {
		_, _ = fmt.Fprintln(stderr, "prepublish-audit: --out is required and must be outside the repository")
		return 2
	}
	rep, err := prepublish.Run(prepublish.Options{Repo: *repo, Out: *out, DenylistFile: *deny, Remote: *remote, LookupEnv: lookupEnv})
	if err != nil {
		if prepublish.IsRefusal(err) {
			_, _ = fmt.Fprintln(stderr, "prepublish-audit: refused: --out resolves inside the repository; nothing written")
		} else {
			_, _ = fmt.Fprintf(stderr, "prepublish-audit: error: %v\n", err)
		}
		return 2
	}
	_, _ = fmt.Fprintf(stdout, "PREPUBLISH-AUDIT OVERALL: %s\n", rep.Overall)
	for _, d := range rep.Dimensions {
		_, _ = fmt.Fprintf(stdout, "  %-12s %s\n", d.Name, d.Status)
	}
	_, _ = fmt.Fprintln(stdout, "reports: audit-report.md, audit-summary.json (in the --out directory)")
	return prepublish.ExitCode(rep.Overall)
}
