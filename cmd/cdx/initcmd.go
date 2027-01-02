// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/darinit"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

const initHelp = `usage: cdx init [--out PATH] [--name NAME] [--template NAME] DAR

Inspect a compiled Daml archive (.dar) and write a starter privacy
scenario YAML file without overwriting any existing file.

Examples:
  cdx init .daml/dist/demo-0.1.0.dar
  cdx init --out scenarios/starter.scenario.yaml .daml/dist/demo-0.1.0.dar

Flags:
  --out string    output scenario path (default <pkg>.scenario.yaml)
  --name string   override the generated scenario name
  --template string
                  template to scaffold, as Module:Template
  -h, --help      show this help

DAR must be an existing regular .dar file. If the
output file already exists, cdx init refuses to overwrite it (exit 4).

cdx init reads only the DAR's main package. It chooses one template
and writes a create step for it, filling Party, Text, Int, Bool,
Numeric, Date, Time, Unit, Optional, and List fields with starter
values (for example "1.0" and 2026-01-01). Record fields become
mappings, enum fields become the first constructor, and variant
fields become the first constructor with its payload. A ContractId
field refers to a contract of its target template created by an
earlier step, which cdx init adds before the chosen template's step.
A template is skipped, and named on stderr, when a field cannot be
filled: a directly recursive type, nesting deeper than 8 levels, a
type from an imported package, a type synonym, or a ContractId whose
target is not a scaffoldable template in the main package or forms a
cycle. If every template is skipped, cdx init writes nothing and
exits 4. It does not read ensure clauses, signatory expressions, or
interface choices, so the starter scenario can still fail cdx test;
review and edit it before relying on it. The file is created with
mode 0644, like the files cdx new writes.

With --template Module:Template, cdx init writes the starter
scenario for that template in the DAR's main package instead of
choosing one. The name is exact and case-sensitive. An unknown
template, a malformed name, or a template whose fields cannot be
filled exits 4 and writes nothing.
If --template is repeated, the last value wins.

cdx init also refuses (exit 4) an output path that contains a ..
segment, or a relative output path that passes through a
symbolic-link directory below the working directory. For an absolute
output path, cdx init does not check parent directories, so paths
under /tmp and /var on macOS work. Existing files and symbolic links
at the output path are never overwritten. cdx init rejects an
archive whose names, modules, or interfaces exceed its decoding
limits (exit 4), and omits a package version that is not a short
alphanumeric version string.
`

const initHint = `Run "cdx init --help" for options.`

// runInitCmd implements "cdx init [--out PATH] [--name NAME] DAR".
func runInitCmd(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	outFlag := flags.String("out", "", "output scenario path (default <pkg>.scenario.yaml)")
	nameFlag := flags.String("name", "", "override the generated scenario name")
	templateFlag := flags.String("template", "", "template to scaffold, as Module:Template")
	operands, err := parseFlags(flags, args)
	outSet, nameSet, templateSet := false, false, false
	flags.Visit(func(f *flag.Flag) {
		outSet = outSet || f.Name == "out"
		nameSet = nameSet || f.Name == "name"
		templateSet = templateSet || f.Name == "template"
	})
	var oe *optionError
	switch {
	case errors.Is(err, flag.ErrHelp):
		return emit(stdout, stderr, initHelp+"\n"+claims.Scope+"\n")
	case errors.As(err, &oe):
		return usageError(stderr, initFlagErrorMessage(oe))
	case err != nil:
		return usageError(stderr, "cdx: init: "+safeio.DisplayPath(err.Error()))
	case outSet && *outFlag == "":
		return usageError(stderr, "cdx: init: option \"--out\" needs a path, not \"\".\n"+initHint)
	case nameSet && *nameFlag == "":
		return usageError(stderr, "cdx: init: option \"--name\" needs a value, not \"\".\n"+initHint)
	case templateSet && *templateFlag == "":
		return usageError(stderr, "cdx: init: option \"--template\" needs a value, not \"\".\n"+initHint)
	case len(operands) == 0:
		return usageError(stderr, "cdx: init: no DAR file given.\n"+initHint)
	case len(operands) > 1:
		return usageError(stderr, fmt.Sprintf("cdx: init: unexpected argument %q; give one DAR file.\n%s", safeio.DisplayPath(operands[1]), initHint))
	}

	darArg := operands[0]
	sum, err := darinit.InspectDAR(darArg)
	if err != nil {
		return usageError(stderr, fmt.Sprintf("cdx: init: could not inspect %q: %s", safeio.DisplayPath(darArg), sanitize.String(err.Error())))
	}

	outPath := *outFlag
	if outPath == "" {
		outPath = sum.PackageName + ".scenario.yaml"
	}

	darRel := computeDARRelPath(darArg, outPath)
	opts := darinit.Options{Name: *nameFlag}
	if templateSet {
		opts.Template = *templateFlag
	}
	res, err := darinit.RenderScenarioDetailed(sum, darRel, opts)
	if err != nil {
		return usageError(stderr, fmt.Sprintf("cdx: init: %s", sanitize.String(err.Error())))
	}
	if err := darinit.WriteScenario(outPath, res.YAML); err != nil {
		if errors.Is(err, darinit.ErrExists) || errors.Is(err, darinit.ErrInvalidOutputPath) {
			return usageError(stderr, fmt.Sprintf("cdx: init: %s. Choose a different --out path.", sanitize.String(err.Error())))
		}
		return testFail(stderr, int(exitcode.Environment), fmt.Errorf("init: could not write %q: %s", safeio.DisplayPath(outPath), sanitize.String(err.Error())))
	}
	for _, t := range res.Skipped {
		_, _ = fmt.Fprintf(stderr, "cdx: init: note: skipped template %s because cdx init cannot fill its field(s) automatically\n", t.QualifiedName())
	}
	if len(res.Interfaces) > 0 {
		_, _ = fmt.Fprintf(stderr, "cdx: init: note: DAR defines interface(s) (%s); cdx init scaffolds template creates only\n", strings.Join(res.Interfaces, ", "))
	}
	return emit(stdout, stderr, fmt.Sprintf("wrote %s (%d templates discovered in %s; primary: %s)\n", safeio.DisplayPath(outPath), len(sum.Templates), sum.PackageName, res.Primary.QualifiedName()))
}

func initFlagErrorMessage(oe *optionError) string {
	if oe.MissingValue {
		return fmt.Sprintf("cdx: init: option %s needs a value.\n%s", quote(oe.Token), initHint)
	}
	return fmt.Sprintf("cdx: init: unknown option %s.\n%s", quote(oe.Token), initHint)
}

// computeDARRelPath computes the clean workspace-relative DAR path to
// embed in the generated scenario. When darArg is inside a Daml project
// (a directory tree containing daml.yaml), the path is relative to that
// project root; otherwise it is relative to the current working directory.
func computeDARRelPath(darArg, outPath string) string {
	absDAR, err := filepath.Abs(darArg)
	if err != nil {
		return filepath.ToSlash(filepath.Clean(darArg))
	}
	if proj, err := findProjectDir(filepath.Dir(absDAR)); err == nil && proj != "" {
		if rel, err := filepath.Rel(proj, absDAR); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(cwd, absDAR); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	if absOut, err := filepath.Abs(outPath); err == nil {
		if rel, err := filepath.Rel(filepath.Dir(absOut), absDAR); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(filepath.Base(absDAR))
}
