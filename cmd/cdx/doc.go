// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Command cdx is the canton-dx developer toolkit CLI (pre-alpha).
//
// # Role in the architecture
//
// cdx is the user-facing entry point. It implements the
// version, help, test, matrix, new, explain, dry-run and mcp
// commands. new (newcmd.go) scaffolds a project through internal/scaffold. The binary is deliberately thin: it parses
// flags, prints to the writers it is given, and returns a process
// exit code. It does not talk to a ledger, allocate parties, or
// walk a scenario. Those jobs live in internal/runner,
// internal/parties, internal/ledger, and internal/backend/sandbox.
//
// # Exit codes and writers
//
// main calls os.Exit with the integer returned by run so tests can
// drive the CLI without terminating the test process. run writes
// command output to stdout and diagnostics plus usage to stderr,
// except `cdx help` / `cdx -h` / `cdx --help`, which write usage
// to stdout and return exitcode.OK. Unknown commands and an empty
// argv return exitcode.InvalidInput after a short usage error on
// stderr (see "Usage errors"). Only help prints the documented
// exit-code table from internal/exitcode, the precedence line, and
// the claims-scope sentence from internal/claims (claims.Scope,
// printed verbatim).
//
// A write to stdout that fails (a full disk or another I/O error)
// returns exitcode.Environment after one `cdx: cannot write to
// standard output: <reason>` line on stderr, with no scope
// sentence. The quiet path (print nothing, still return
// exitcode.Environment) runs only when the write error is
// syscall.EPIPE, matched with errors.Is. EPIPE and SIGPIPE are
// Unix. cdx installs no SIGPIPE handler, so on a real Unix pipe
// the operating system usually ends the process with SIGPIPE
// before this code runs. On Windows, a broken pipe typically
// reaches cdx as ERROR_BROKEN_PIPE or ERROR_NO_DATA, not EPIPE,
// so cdx prints the one-line error and exits
// exitcode.Environment. A failed write to stderr is ignored, so
// a usage error stays exitcode.InvalidInput.
//
// # Command-line grammar
//
// `cdx version` and `cdx test` parse their arguments with parseFlags
// (parse.go); `cdx help` takes at most one word, a command name (see
// "Dispatch"). Commands added later are meant to use parseFlags too.
// Flags may come before, between, or after operands. The first bare
// "--" ends the flags: every later argument is an operand, even one
// that looks like a flag. A command decides how many operands it
// accepts. `cdx version` accepts none, so any operand is
// exitcode.InvalidInput.
//
// # Dispatch
//
// run looks the first word up in the commands table (main.go). The
// table is the only list of commands: dispatch, `cdx help <command>`
// and the typo suggestions all read it. `--version` is an alias of
// `version`, and `-h` and `--help` are aliases of `help`, so an alias
// takes the same arguments, grammar, help and errors as its command.
// `cdx help <command>` runs that command with --help, so `cdx help
// version` is `cdx version --help` and `cdx help test` is `cdx test
// --help`. A word after the command name is an extra operand and
// exits 4 (`cdx help version extra` exits 4). That is deliberate and
// different from `cdx version --help extra`, which exits 0 because
// the help flag wins over a later operand.
//
// # Usage errors
//
// A top-level mistake (no command, an unknown command or option, an
// extra word after `cdx help <command>`) exits with
// exitcode.InvalidInput, writes nothing to stdout, and writes to
// stderr a cause line that starts with `cdx:` (there is none when no
// command was given), the one-line synopsis, a pointer to `cdx help`,
// a blank line, and claims.Scope printed byte for byte on one line.
// There is no exit-code table. When
// a command or alias in the table is close to what was typed, the
// cause line ends with `Did you mean "<name>"?`. A token echoed in
// a `cdx` or `cdx version` message is quoted and cut to 64 runes, with
// the ellipsis after the closing quote.
//
// A mistake in a command's own arguments (an extra operand, an
// unknown or value-less option, an unsupported format) exits with
// exitcode.InvalidInput, writes nothing to stdout, and writes to
// stderr a cause line that starts with `cdx: <command>:`, an optional
// hint line, a blank line, and claims.Scope. An unsupported --format
// value, the empty value included, is `cdx: version: unsupported
// --format "<value>" (want text or json).`, with `Did you mean
// "json"?` added when the value is close to a valid one.
//
// A failed write to stdout is not a usage error. For a full disk or
// another I/O error it prints one line and no scope sentence. The
// Unix EPIPE case prints nothing (see Exit codes and writers).
// Commands added later that fail on a path or on input are meant to
// follow the same rule.
//
// # Version
//
// `cdx version` prints internal/version.Current, which carries the
// cdx version string (overridable at link time) and the pinned Daml
// SDK and DPM versions from tooling/versions.env. `--format text`
// is the default; `--format json` writes the same fields as
// indented JSON. An empty or unsupported format is
// exitcode.InvalidInput. `cdx version` takes no operands, and
// `cdx --version` is the same command.
//
// `cdx version -h` and `cdx version --help` write the command's help
// to stdout and return exitcode.OK. That help ends with claims.Scope
// and has no exit-code table: the table is part of top-level help
// only. `cdx help version` prints the same text.
//
// # Test
//
// `cdx test [--report PATH] SCENARIO` runs the pipeline in runTest
// (testrun.go) on a scenario YAML file loaded with
// scenario.YAMLLoader: resolve dpm, find the Daml project, load the
// scenario, dpm build, validate, boot one sandbox, run, and map the
// assertion outcomes to an exit code. With --report the normalized
// report (artifact.WriteNormalizedFile) is written to PATH after the
// run, also when an assertion failed. PATH must name a file in an
// existing directory, and a file already there is replaced. It is
// checked first, before dpm is probed (checkReportPath in
// testreport.go): "." or "..", a ".." element, a trailing separator,
// a name that ends in ".scenario.yaml" in any letter case (after
// symbolic links are resolved), and an existing directory, symbolic
// link, other non-regular file or the scenario file itself are
// exitcode.InvalidInput with the claims-scope footer. If the directory
// that holds PATH is missing, cannot be opened or (on Unix) cannot be
// written, that is exit 2, and so is a failed write
// after the run, except a report over
// the size cap (safeio.ErrTooLarge), which is exitcode.InvalidInput
// like any other cap.
// The path comes only from the command line, never from the
// scenario file (docs/output-paths.md). A usage mistake (no scenario,
// more than one, an unknown or value-less option, an empty --report)
// is exitcode.InvalidInput with the claims-scope footer.
//
// This package has no network and adds no dependencies.
//
// # Untrusted text in test messages
//
// Command-line, environment, file-system and scenario text can carry
// terminal control or bidirectional characters, so a "cdx test"
// message cleans it before printing. safeio.DisplayPath is applied,
// and the result printed with %q, to: the second operand and an
// unknown or value-less option in a usage error; the dpm path (the
// "using dpm" line and the dpm lookup, file-type and version-run
// errors); each path in a project-search or project-check error and
// in the "found the Daml project" line; the dpm path and project
// directory in a build error; the report path in a failed-write
// error; the two directories in the symlink hint; a scenario step ID
// or user in the refused-user error; and the DAR path in the
// missing-DAR error, where internal/scenario has already applied
// DisplayPath.
//
// DisplayPath is not the only cleaning. A flag-parse error is passed
// through DisplayPath whole and is not quoted. A *scenario.Error that
// carries a Detail ends in that Detail, which internal/scenario passed
// through DisplayPath, except the too-many-DARs Detail, which is a
// decimal count; the Detail is not quoted. The Detail holds a step
// id, a party name, a user id, a secret key, a DAR path or a line
// number, depending on the error. The missing-DAR error is rewritten
// by scenarioErr, which prints the DAR path with %q. Other scenario
// errors can quote a cleaned path too: the workspace-open error and
// the errors from safeio.ReadFile do.
// sanitize.String, not DisplayPath, cleans the cause of a failed
// report write, the reason a dpm version run failed, and the
// operating-system error of a failed ownership check. The daml.yaml
// stat error of a project-directory check is printed as the operating
// system returned it.
// internal/lifecycle sanitizes the tail of dpm build output.
// cmd/cdx applies neither function to the cause or start-failure
// reason in a dpm build error, or to the sandbox-failure reason;
// those are printed as internal/lifecycle and internal/runner
// return them.
package main
