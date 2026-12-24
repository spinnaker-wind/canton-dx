// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// This file implements "cdx new <name>" (M3 slice S1, SPEC section 7 row
// "cdx new"; reference docs/cdx-new.md). The command scaffolds a new Daml
// project directory in the working directory from an embedded template
// (internal/scaffold) through the create-only writer
// safeio.CreateTree. It spawns no process and never runs git.
//
// Exit codes:
//
//   - 0: the project was created (or help was printed);
//   - 4: invalid input: no name or an extra operand, a name the policy
//     refuses, an unknown --template, an unknown option, or a name that
//     already exists in the working directory as anything (file,
//     directory, symbolic link). Nothing is written;
//   - 2: environment: the working directory cannot be opened or written,
//     or standard output cannot be written. Whatever this run created is
//     removed again;
//   - 10: internal error: an embedded template is broken.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/scaffold"
)

// newHelp is the help text of "cdx new", without the closing scope
// sentence (runNewCmd appends it). Changing it changes what users see:
// testdata/new-help.stdout.txt must change with it.
const newHelp = `usage: cdx new [--template basic|multi-party] [--no-git] NAME

Create the directory NAME in the current directory and write a new Daml
project into it from a template built into cdx: daml.yaml (pinned to the
Daml SDK this cdx targets), a Daml model, a Daml Script test, a scenario
with visibility and authorizer assertions, a README and a .gitignore.

NAME is 1 to 64 characters: lowercase letters, digits and single
hyphens, starting with a letter, and every part after a hyphen starting
with a letter (for example "my-project"). It is also the Daml package
name. cdx new never writes into anything that already exists: if NAME
exists as a file, a directory (even an empty one) or a symbolic link, it
exits 4 and changes nothing. If writing fails part way, everything this
run created is removed again.

cdx new runs no other program and never runs git.

Exit codes: 0 created; 4 invalid input (bad or taken name, unknown
template or option); 2 environment (the directory cannot be written); 10
internal error.

Examples:
  cdx new my-project
  cdx new --template multi-party my-workflow

Flags:
  --template string   project template: basic or multi-party (default "basic")
  --no-git            accepted and ignored: cdx new never runs git init
  -h, --help          show this help
`

// newHint is the closing line of a "cdx new" usage error.
const newHint = `Run "cdx new --help" for options.`

// runNewCmd implements "cdx new" in the process working directory.
func runNewCmd(args []string, stdout, stderr io.Writer) int {
	return runNew(".", args, stdout, stderr)
}

// runNew implements "cdx new" with parentDir as the directory that
// receives the project. args is the argument list after "new". The
// result is the process exit code (see the file comment).
func runNew(parentDir string, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("new", flag.ContinueOnError)
	// tmpl is the value of --template.
	tmpl := flags.String("template", scaffold.DefaultTemplate, "project template")
	// noGit is the value of --no-git. It is read only to be ignored:
	// cdx new never runs git, so there is nothing to turn off. It exists
	// because SPEC section 7 lists the flag.
	noGit := flags.Bool("no-git", false, "accepted and ignored")
	operands, err := parseFlags(flags, args)
	var oe *optionError
	switch {
	case errors.Is(err, flag.ErrHelp):
		return emit(stdout, stderr, newHelp+"\n"+claims.Scope+"\n")
	case errors.As(err, &oe):
		if oe.MissingValue {
			return newUsageError(stderr, fmt.Sprintf("cdx: new: option %s needs a value (basic or multi-party).\n%s", quote(oe.Token), newHint))
		}
		return newUsageError(stderr, fmt.Sprintf("cdx: new: unknown option %s.\n%s", quote(oe.Token), newHint))
	case err != nil:
		return newUsageError(stderr, "cdx: new: "+safeio.DisplayPath(err.Error()))
	case len(operands) == 0:
		return newUsageError(stderr, "cdx: new: no project name given.\n"+newHint)
	case len(operands) > 1:
		return newUsageError(stderr, fmt.Sprintf("cdx: new: unexpected argument %s; give one project name.\n%s", quote(operands[1]), newHint))
	}
	_ = *noGit
	name := operands[0]
	paths, err := scaffold.Create(parentDir, *tmpl, name)
	switch {
	case errors.Is(err, scaffold.ErrUnknownTemplate):
		return newUsageError(stderr, fmt.Sprintf("cdx: new: unknown --template %s (want %s).%s\n%s", quote(*tmpl), strings.Join(scaffold.Templates, " or "), didYouMean(*tmpl, scaffold.Templates), newHint))
	case errors.Is(err, scaffold.ErrInvalidName):
		// The error text states the rule and never repeats the name.
		_, rule, _ := strings.Cut(err.Error(), ": invalid project name: ")
		return newUsageError(stderr, fmt.Sprintf("cdx: new: invalid project name %s: %s.\n%s", quote(name), rule, newHint))
	case errors.Is(err, safeio.ErrExists):
		return newUsageError(stderr, fmt.Sprintf("cdx: new: %s already exists in this directory; cdx new never writes into an existing file, directory or symbolic link. Choose another name or remove it first.", quote(name)))
	case errors.Is(err, scaffold.ErrRender):
		_, _ = fmt.Fprintf(stderr, "cdx: new: internal error: %s\n", safeio.DisplayPath(err.Error()))
		return int(exitcode.Internal)
	case err != nil:
		_, _ = fmt.Fprintf(stderr, "cdx: new: cannot create %s: %s. Nothing was left behind.\n", quote(name), safeio.DisplayPath(err.Error()))
		return int(exitcode.Environment)
	}
	// out is the success report. name passed ValidateName, so it is plain
	// ASCII and safe to print unquoted.
	var out strings.Builder
	fmt.Fprintf(&out, "Created %s/ from template %q:\n", name, *tmpl)
	for _, p := range paths {
		fmt.Fprintf(&out, "  %s/%s\n", name, p)
	}
	fmt.Fprintf(&out, "\nNext steps:\n  cd %s\n  dpm build\n  dpm test\n  cdx test scenarios/main.scenario.yaml\n", name)
	return emit(stdout, stderr, out.String())
}

// newUsageError writes a "cdx new" usage error without the Scope banner and returns exit 4.
func newUsageError(stderr io.Writer, message string) int {
	_, _ = fmt.Fprintf(stderr, "%s\n", message)
	return int(exitcode.InvalidInput)
}
