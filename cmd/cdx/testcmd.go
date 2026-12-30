// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// testHelp is the help text of "cdx test", without the closing scope
// sentence; runTestCmd appends a blank line and claims.Scope, as
// runVersion does for its own help. It names both flags the command
// has. Changing this text changes what users see, so the help test
// in testcmd_test.go must change with it.
const testHelp = `usage: cdx test [FLAGS] SCENARIO

Build the Daml project that holds SCENARIO, start one local sandbox, run
the scenario against it, and exit with the result (0 ok, 1 an assertion
failed, 2 environment, 4 invalid input, 5 policy denied, 6 inconclusive,
10 internal).
Progress goes to standard error. SCENARIO is a scenario YAML file inside
a Daml project (a directory tree with a daml.yaml).

Examples:
  cdx test corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --report out.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --junit out.xml corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --sarif out.sarif --github-annotations corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json corpus/c01-create-observers/c01-create-observers.scenario.yaml

Flags:
  --report string   write the normalized report (JSON) to this path
  --junit string    write the JUnit XML to this path
  --sarif string    write the SARIF 2.1.0 log (JSON) to this path
  --github-annotations  emit GitHub Actions annotations on stderr
  --golden string   compare the normalized report with this golden file
  -h, --help        show this help

--report PATH must name a file in an existing directory; a file already
at PATH is replaced. PATH cannot be "." or ".."; contain a ".." element;
end in a separator or in ".scenario.yaml" in any letter case; or name a
directory, a symbolic link, another non-regular file, or SCENARIO itself
(exit 4). If the directory that holds PATH is missing or cannot be
opened, that is exit 2.

--junit PATH follows the same rules as --report and cannot be the
--report, --sarif, or --golden file. The XML has one test case per step,
named by its step id, followed by one test case per assertion, named by
its assertion id. The flag adds a file only: exit codes and the report
are the same.

--sarif PATH follows the same rules as --report and cannot be the
--report, --junit, or --golden file. It writes a SARIF 2.1.0 log with
one result per failed (level error) or inconclusive (level warning)
assertion and any teardown failure; a passing run writes an empty
results list. The flag adds a file only: exit codes and the report are
the same.

--github-annotations prints one escaped GitHub Actions workflow command
(::error or ::warning) to standard error for each failed or inconclusive
assertion and any teardown failure. It changes no exit code and no
report byte.

--golden PATH names a committed normalized golden. After the run, the
normalized report (the bytes --report writes) is compared with it byte
for byte; any difference is a failed assertion (exit 1), and the first
changed lines are printed. A golden that is missing, empty, not a
regular file, too large, or the same file as --report is exit 4,
before anything runs. The golden file is never written.
`

// runTestCmd implements "cdx test [--report PATH] [--junit PATH] [--golden PATH] SCENARIO".
//
// args is the argument list after "test". stdout and stderr are the
// result and diagnostic streams, as in run. The result is the process
// exit code: 4 when the command line is wrong (no scenario, more than
// one, an unknown or value-less option, an empty --report or
// --golden), 0 on a
// help request, and otherwise whatever runTest returns for the
// production pipeline (osTestPipeline).
//
// The command line is parsed by parseFlags, so the flags may come in
// any position and "--" ends the flags. Command-line text shown in a
// message is untrusted, so it is cleaned with safeio.DisplayPath,
// which removes control and bidirectional characters, and printed
// with %q. The one exception is a flag-parse error, which is cleaned
// but not quoted.
//
// The report and golden paths are taken only from the operator's own
// command line, never from the scenario file (docs/output-paths.md).
func runTestCmd(args []string, stdout, stderr io.Writer) int {
	// flags is the flag set of this command: --report and --golden.
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	// report is the value of --report: the path the normalized report
	// is written to. Empty means no report file is written.
	report := flags.String("report", "", "write the normalized report (JSON) to this path")
	// junit is the value of --junit: the path the JUnit XML is written to.
	// Empty means no JUnit file is written.
	junit := flags.String("junit", "", "write the JUnit XML to this path")
	// sarifPath is the value of --sarif: the path the SARIF 2.1.0 log is
	// written to. Empty means no SARIF file is written.
	sarifPath := flags.String("sarif", "", "write the SARIF 2.1.0 log (JSON) to this path")
	// githubAnnotations emits escaped GitHub Actions workflow commands
	// (::error / ::warning) to stderr for non-passing assertions.
	githubAnnotations := flags.Bool("github-annotations", false, "emit GitHub Actions workflow-command annotations on stderr")
	// golden is the value of --golden: the committed normalized golden
	// the run's report is compared with. Empty means no compare.
	golden := flags.String("golden", "", "compare the normalized report with this golden file")
	// plant is the value of --plant-any-party-reader: a scenario party
	// whose reader user is granted CanReadAsAnyParty after provisioning.
	// It is fault injection for corpus case C-12 only (the rights guard
	// must then refuse the run, exit 5); it can never widen a read,
	// because the guard runs after the grant and before every read.
	plant := flags.String("plant-any-party-reader", "", "corpus C-12 fault injection: grant this party's reader CanReadAsAnyParty (the run must be refused)")
	operands, err := parseFlags(flags, args)
	// reportSet and goldenSet are true when --report or --golden was
	// given at all, so that an explicit empty value can be refused
	// instead of silently meaning "not given".
	reportSet, junitSet, sarifSet, goldenSet := false, false, false, false
	flags.Visit(func(f *flag.Flag) {
		reportSet = reportSet || f.Name == "report"
		junitSet = junitSet || f.Name == "junit"
		sarifSet = sarifSet || f.Name == "sarif"
		goldenSet = goldenSet || f.Name == "golden"
	})
	// oe is the option error, set only when err is an *optionError.
	var oe *optionError
	switch {
	case errors.Is(err, flag.ErrHelp):
		return emit(stdout, stderr, testHelp+"\n"+claims.Scope+"\n")
	case errors.As(err, &oe):
		return usageError(stderr, testFlagErrorMessage(oe))
	case err != nil:
		return usageError(stderr, "cdx: test: "+safeio.DisplayPath(err.Error()))
	case reportSet && *report == "":
		return usageError(stderr, "cdx: test: option \"--report\" needs a path, not \"\".\n"+testHint)
	case junitSet && *junit == "":
		return usageError(stderr, "cdx: test: option \"--junit\" needs a path, not \"\".\n"+testHint)
	case sarifSet && *sarifPath == "":
		return usageError(stderr, "cdx: test: option \"--sarif\" needs a path, not \"\".\n"+testHint)
	case goldenSet && *golden == "":
		return usageError(stderr, "cdx: test: option \"--golden\" needs a path, not \"\".\n"+testHint)
	case len(operands) == 0:
		return usageError(stderr, "cdx: test: no scenario file given.\n"+testHint)
	case len(operands) > 1:
		return usageError(stderr, fmt.Sprintf("cdx: test: unexpected argument %q; give one scenario file.\n%s", safeio.DisplayPath(operands[1]), testHint))
	}
	// p is the production pipeline with the report and golden paths
	// from the command line.
	p := osTestPipeline
	p.reportPath, p.junitPath, p.sarifPath, p.githubAnnotations, p.goldenPath = *report, *junit, *sarifPath, *githubAnnotations, *golden
	if *plant != "" {
		p.observe = plantingObserver(*plant)
	}
	return runTest(context.Background(), p, operands[0], stderr)
}

// testHint is the closing line of a "cdx test" usage error.
const testHint = `Run "cdx test --help" for options.`

// testFlagErrorMessage words the message for a bad "cdx test" option.
//
// oe is the *optionError parseFlags returned. The option text is
// untrusted, so it is always printed with %q after DisplayPath. The
// result is the message without the scope sentence (usageError adds it).
func testFlagErrorMessage(oe *optionError) string {
	token := safeio.DisplayPath(oe.Token)
	if oe.MissingValue {
		return fmt.Sprintf("cdx: test: option %q needs a value (a file path).\n%s", token, testHint)
	}
	return fmt.Sprintf("cdx: test: unknown option %q.\n%s", token, testHint)
}
