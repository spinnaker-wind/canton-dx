// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// This file implements "cdx mcp --workspace DIR" (M4 slice S5c; design note
// docs/design/m4-mcp-readonly.md sections 8, 10, 12 and 20.7; reference
// docs/mcp.md). It starts the read-only Model Context Protocol server of
// internal/mcpserver on the process's standard input and output and returns
// the process exit code.
//
// # What this file is, and what it must stay
//
// This file is the HOST of the server. It is the one place that chooses the
// directory the file tools may read (it calls mcpfs.Open, which takes any
// directory), so the server's own packages never can. Because of that it is
// deliberately small and fenced in by guard G4 (internal/mcpserver/
// guard_g4_test.go): this file may import and call only the packages listed
// in testdata/calls-cmd.txt (the server, the workspace, the exit codes, the
// scope sentence, and a handful of standard-library functions) and a named
// list of helpers of the other files of package main (parseFlags, emit). It
// may not import internal/lifecycle, internal/backend, internal/runner,
// internal/ledger, os, os/exec, net or net/http, and no other file of this
// package may name mcpfs.Open or mcpfs.SafeReader. A change to any of that is
// a visible test diff that a reviewer reads in full.
//
// # Command line
//
//	cdx mcp --workspace DIR [--policy FILE]
//	cdx mcp --help
//
// --workspace is mandatory, absolute and not "/" (design note section 8).
// There is no default, no home-directory lookup and no "." shortcut. There is
// --policy FILE is optional (slice S6), and no operand is accepted. Every other flag, a repeated
// --workspace, and any operand are invalid input.
//
// # What it writes
//
// Standard output belongs to the JSON-RPC stream of the SDK and nothing else
// is ever written to it by this command, except the help text of
// "cdx mcp --help" (which is not a session). The stdout parameter of the
// function below is therefore used only for that help text; the SDK reads
// os.Stdin and writes os.Stdout itself.
//
// Standard error gets only lines of the fixed vocabulary of design note
// section 10 (internal/mcpserver/testdata/stderr-vocabulary.txt): V1, V2 and
// V5 from this file, the others from the server. No line contains a path, an
// input string, an operating-system error text or the workspace. Flag parse
// errors are NOT worded like the other commands' usage errors (which quote the
// offending token): they are the one fixed line V2.
//
// # Exit codes (design note section 10)
//
//   - 0: the client closed standard input (clean end of the session), or help
//     was printed;
//   - 2: the workspace is not an existing directory (V5), the help could not
//     be written to standard output, or the kernel confinement could not be
//     installed or verified (V7), or this Linux architecture has no filter
//     (V8) (slice S10);
//   - 4: invalid input: V1 (missing, relative or root workspace), V2 (any other
//     flag problem), the server's own refusals (V4, V6, V12);
//   - 10: internal error (V11).
//
// # Signals and MCPGODEBUG
//
// There is no signal handler: SIGINT and SIGTERM end the process the way the
// operating system does for any program, which is safe because the server
// keeps no state. "cdx mcp" with the environment variable MCPGODEBUG set is
// refused BEFORE the SDK's package initialization can panic on it, by the
// blank import below (design note section 20.7.2); the same check also runs
// inside the server for in-process callers.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	// The blank import runs internal/earlyenv's init function, which must
	// run before the SDK's; see that package's comment. Nothing is used
	// from it by name.
	"github.com/spinnaker-wind/canton-dx/internal/confine"
	_ "github.com/spinnaker-wind/canton-dx/internal/earlyenv"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/mcppolicy"
	"github.com/spinnaker-wind/canton-dx/internal/mcpserver"
)

// mcpHelp is the help text of "cdx mcp", without the closing scope sentence.
// The help appends a blank line and claims.Scope. Changing this text changes
// what users see, so the golden file testdata/mcp-help.stdout.txt must change
// with it.
const mcpHelp = `usage: cdx mcp --workspace DIR [--policy FILE]

Start a read-only Model Context Protocol (MCP) server on standard input and
output, so that an AI agent (an MCP client) can ask cdx for help. You
do not run this command in a terminal: an MCP client starts it and talks to it.

The server offers five tools and nothing else:
  cdx_explain_error       explain a Canton error code from the built-in catalog
  cdx_scaffold_plan       list the files "cdx new" would create (creates none)
  cdx_validate_scenario   check a scenario file in the workspace
  cdx_inspect_step        summarize one step of a "cdx test --report" file
  cdx_get_schema          print a JSON schema that ships with cdx
It has no tool that writes a file, runs a program or connects to a network.
The agent never gets a path outside the workspace. Run "cdx test" yourself,
then let the agent inspect the report it wrote.

Flags:
  --workspace DIR   the directory the tools may read. Required. It must be an
                    absolute path to an existing directory and must not be
                    "/". There is no default.
  --policy FILE     a policy file that narrows the server: it can remove
                    tools, lower limits or restrict reads to sub-directories
                    of the workspace, and can never widen anything. Optional.
                    FILE must be an absolute path to a regular file. A
                    missing or rejected file stops the server (exit 4).
  -h, --help        show this help

The environment variable MCPGODEBUG must not be set: cdx mcp refuses to start
with it (exit 4), because it can change the behavior of the MCP library.

Standard error carries only fixed lines that start with "cdx mcp: " and never
a path or your input. Standard output carries only the protocol.

Exit codes: 0 the client closed standard input; 2 the workspace is not an
existing directory, or the process could not be confined (see below);
4 invalid input (missing, relative or "/" workspace, another flag or an
operand, a missing or rejected policy file, MCPGODEBUG set, an oversized
message, a protocol error); 10 internal error.

Confinement: on Linux x86-64 the server limits itself with an operating-system
filter (seccomp) before it reads any input, and refuses to start (exit 2) if
it cannot. On other Linux architectures it refuses to start (exit 2). On
macOS and Windows there is no such filter: it says so on standard error
("cdx mcp: confinement: unavailable") and continues.

Example client configuration (the JSON format most MCP clients use):
  {"mcpServers": {"cdx": {"command": "cdx",
    "args": ["mcp", "--workspace", "/absolute/path/to/your/project"]}}}
`

// loadPolicy reads and checks the --policy file, once, before the kernel
// confinement is installed (design note section 7). It returns the narrowing,
// or an error wrapping mcppolicy.ErrRejected. The directory of the file is
// opened with mcpfs.Open and mcpfs.SafeReader, the confined reader, so the
// file must be a regular file and may not be a symbolic link, a FIFO or a
// hard link.
func loadPolicy(path string) (*mcppolicy.Narrowing, error) {
	dir, base, err := mcppolicy.SplitPath(path)
	if err != nil {
		return nil, err
	}
	pw, err := mcpfs.Open(dir, mcpfs.SafeReader)
	if err != nil {
		return nil, mcppolicy.ErrRejected
	}
	return mcppolicy.Load(pw, base)
}

// runMcpCmd implements "cdx mcp". args is the argument list after "mcp";
// stdout is used only for the help text; stderr receives the fixed vocabulary
// lines. The result is the process exit code (see the file comment).
func runMcpCmd(args []string, stdout, stderr io.Writer) int {
	// flags is the flag set of this command; it has one flag.
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	// dir is the value of --workspace and given reports whether the flag was
	// present at all (an empty value counts as present, and is refused later
	// as missing). A repeated flag is an error: the first value must not be
	// silently replaced.
	var dir string
	var given bool
	flags.Func("workspace", "the directory the tools may read", func(v string) error {
		if given {
			return errors.New("repeated")
		}
		dir, given = v, true
		return nil
	})
	// policyPath is the value of --policy and policyGiven reports whether
	// the flag was present. A repeated --policy is an error.
	var policyPath string
	var policyGiven bool
	flags.Func("policy", "the policy file that narrows the server", func(v string) error {
		if policyGiven {
			return errors.New("repeated")
		}
		policyPath, policyGiven = v, true
		return nil
	})
	operands, err := parseFlags(flags, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return emit(stdout, stderr, mcpHelp+"\n"+claims.Scope+"\n")
	case err != nil || len(operands) > 0:
		// Whatever the flag problem was, the line does not repeat it.
		return mcpUsageFail(stderr, mcpserver.LineV2)
	}
	if !given {
		return mcpUsageFail(stderr, mcpserver.LineV1)
	}
	// The policy file is read once, here, before the workspace is opened and
	// BEFORE the confinement is installed (design note section 7). A
	// rejected file stops the server with the one fixed line V3 and exit 4;
	// there is no fallback to the default policy.
	var narrowing *mcppolicy.Narrowing
	if policyGiven {
		n, err := loadPolicy(policyPath)
		if err != nil {
			return mcpFail(stderr, mcpserver.LineV3, exitcode.InvalidInput)
		}
		narrowing = n
	}
	// reader is the workspace reader: the production reader, or the same
	// reader wrapped with the roots and file-size limits of the policy.
	reader := mcpfs.SafeReader
	if narrowing.NeedsReader() {
		reader = narrowing.Reader(reader)
	}
	// Open applies the lexical rules (absolute, not "/"), checks that the
	// directory exists and pins it. mcpfs.SafeReader is the production
	// reader: every confinement rule of internal/safeio plus the refusal of a
	// hard-linked file.
	ws, err := mcpfs.Open(dir, reader)
	switch {
	case errors.Is(err, mcpfs.ErrWorkspaceNotDir):
		return mcpFail(stderr, mcpserver.LineV5, exitcode.Environment)
	case errors.Is(err, mcpfs.ErrWorkspaceMissing), errors.Is(err, mcpfs.ErrWorkspaceRelative), errors.Is(err, mcpfs.ErrWorkspaceRoot):
		return mcpUsageFail(stderr, mcpserver.LineV1)
	case err != nil:
		// Not reachable with a non-nil reader; fail closed with the internal
		// error line rather than printing the error text.
		return mcpFail(stderr, mcpserver.LineV11, exitcode.Internal)
	}
	// Kernel confinement (slice S10; design note section 14). It runs after
	// every refusal above, so a bad command line or workspace is reported as
	// before, and before the server reads its first byte of standard input.
	switch confine.Apply() {
	case confine.Confined:
		// linux/amd64 and linux/arm64: the filter is installed on every thread and verified.
	case confine.Unavailable:
		// darwin, windows: no kernel confinement there, by design; say so and
		// continue.
		_, _ = fmt.Fprintln(stderr, mcpserver.LineV9)
	case confine.Unsupported:
		// Linux on another architecture: refuse to start.
		return mcpFail(stderr, mcpserver.LineV8, exitcode.Environment)
	default:
		// Failed (the filter could not be installed or verified), or an
		// outcome this switch does not know: refuse to start, nothing on
		// standard output.
		return mcpFail(stderr, mcpserver.LineV7, exitcode.Environment)
	}
	return mcpserver.Run(context.Background(), mcpserver.Host{
		Workspace: ws,
		Narrowing: narrowing,
		// The server calls Notice only with a line of the vocabulary; this
		// adds the newline. A write error is ignored: there is nowhere left
		// to report it.
		Notice: func(line string) { _, _ = fmt.Fprintln(stderr, line) },
	})
}

// mcpFail writes one vocabulary line and returns its exit code.
func mcpFail(stderr io.Writer, line string, code exitcode.Code) int {
	_, _ = fmt.Fprintln(stderr, line)
	return int(code)
}

// mcpUsageFail writes a fixed usage-error vocabulary line followed by the
// fixed help-hint line (two-line CLI usage-error shape) and returns exit 4.
func mcpUsageFail(stderr io.Writer, line string) int {
	_, _ = fmt.Fprintln(stderr, line)
	_, _ = fmt.Fprintln(stderr, mcpserver.LineHint)
	return int(exitcode.InvalidInput)
}
