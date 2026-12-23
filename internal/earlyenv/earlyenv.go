// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package earlyenv refuses "cdx mcp" when the environment variable
// MCPGODEBUG is set, before the MCP SDK's package initialization can panic
// on a malformed value (independent security review S5b LOW-1; design note section 12 and
// 20.7.2).
//
// # The problem
//
// The official MCP Go SDK reads MCPGODEBUG in an init function of its
// internal package mcpgodebug and PANICS if the value is malformed (for
// example "1" or "x"; the format is "key=value,key=value"). The panic ends
// the process with exit 2 and a Go stack trace that shows module-cache
// paths. That is outside the stderr vocabulary of "cdx mcp" (design note
// section 10), although it fails closed. Because the SDK is linked into the
// whole cdx binary, the same panic used to hit every subcommand.
//
// # Why this package can run first
//
// Go initializes packages in a defined order (language specification,
// "Package initialization", since Go 1.21): sort all packages by import
// path, then repeatedly initialize the first package in that list whose
// imports are all initialized. The SDK's mcpgodebug imports "fmt", "os" and
// "strings". "strings" sorts after this package's path
// ("github.com/spinnaker-wind/..." < "strings"), so when this package (which
// imports only "os") is ready, "strings" is still waiting, and mcpgodebug
// cannot be ready yet: this package's init runs first. That reasoning holds
// only while two facts hold, and tests pin both:
//
//   - this package imports nothing but "os" (TestImportsOnlyOS), so it is
//     ready as early as possible and never waits for the SDK or for a later
//     package;
//   - the SDK's mcpgodebug imports a package whose path sorts after this
//     package's path and that is not one of this package's own dependencies
//     ("strings"; "os" also sorts later, but this package depends on it, so
//     it proves nothing) (TestSDKInitWaitsForALaterPackage), so mcpgodebug
//     cannot become ready before this package is picked.
//
// A real binary proves the outcome (TestInitRunsBeforeTheSDK): the same
// malformed value is refused cleanly for "mcp" and removed for every other
// command. Nothing here is "init order luck": the order is specified, and the
// two facts above are checked on every test run, so an SDK upgrade that
// changes mcpgodebug's imports fails a test instead of silently losing the
// refusal.
//
// # What it does
//
// If the program was started as "<program> mcp ..." (the first argument is
// exactly "mcp", which is exactly what the dispatch table of cmd/cdx
// matches) and MCPGODEBUG is set at all, even to an empty value, it writes
// the fixed vocabulary line V4 to standard error, nothing to standard output,
// and exits with code 4. "Set at all" is the same trigger as the refusal in
// internal/mcpserver (design note section 12), so no parsing of the value is
// needed and nothing can drift from the SDK's own format rules. "mcp"
// without the variable is untouched.
//
// For every command OTHER than "mcp", when MCPGODEBUG is set, init removes
// the variable from the environment (os.Unsetenv) before the SDK's
// initialization can read it, so "MCPGODEBUG=x cdx version" runs normally
// instead of panicking (independent security review S5c LOW-B). No other command uses the MCP
// library's debug settings, and the variable is not part of any command's
// documented behaviour. A child process that such a command starts inherits
// the environment without MCPGODEBUG; nothing in cdx reads it.
//
// # Why the constants are duplicated
//
// The line and the exit code are literals here because this package must not
// import anything but "os" (see above), so it cannot import
// internal/mcpserver (which imports the SDK) or internal/exitcode.
// TestLineAndExitMatchTheVocabulary fails if either literal differs from
// internal/mcpserver's vocabulary row V4 and internal/exitcode.InvalidInput.
//
// This package is not part of the guarded set ./internal/mcp...: it must
// write to standard error and exit, which guard G2 forbids there. It is
// small, imported only by cmd/cdx/mcpcmd.go (guard G4 allows exactly that
// blank import), and covered by the tests named above.
package earlyenv

import "os"

// Line is the complete standard-error line written on refusal, without the
// newline. It equals row V4 of internal/mcpserver's vocabulary.
const Line = "cdx mcp: MCPGODEBUG is set; refusing to start"

// ExitCode is the process exit code of the refusal: 4, "invalid input"
// (internal/exitcode.InvalidInput).
const ExitCode = 4

// Variable is the name of the environment variable that triggers the
// refusal.
const Variable = "MCPGODEBUG"

// shouldDrop reports whether a process started with the arguments args
// (os.Args: the program name first) must have MCPGODEBUG removed before the
// SDK initializes: the variable is set and the command is NOT "mcp". The
// "mcp" command keeps its refusal (shouldRefuse), so its behaviour does not
// change. The dispatch table of cmd/cdx matches the command name exactly, so
// "mcp" is recognised exactly as there.
func shouldDrop(args []string, lookup func(string) (string, bool)) bool {
	if len(args) >= 2 && args[1] == "mcp" {
		return false
	}
	_, set := lookup(Variable)
	return set
}

// shouldRefuse reports whether a process started with the arguments args
// (os.Args: the program name first) and the environment lookup lookup must be
// refused: the first argument after the program name is exactly "mcp" and
// the variable is set, even empty. It is a pure function so that tests can
// try every case without starting a process.
func shouldRefuse(args []string, lookup func(string) (string, bool)) bool {
	if len(args) < 2 || args[1] != "mcp" {
		return false
	}
	_, set := lookup(Variable)
	return set
}

// init runs before the SDK's own initialization (see the package comment).
// On refusal it writes Line and a newline to standard error and exits with
// [ExitCode]; the write error is ignored because there is nothing left to do
// about it.
func init() {
	if shouldRefuse(os.Args, os.LookupEnv) {
		_, _ = os.Stderr.WriteString(Line + "\n")
		os.Exit(ExitCode)
	}
	// Every other command: drop the variable before the SDK's initialization
	// reads it, so that a malformed value cannot panic a command that has
	// nothing to do with MCP (independent security review S5c LOW-B). os.Unsetenv changes only
	// this process's environment table; nothing is written anywhere.
	if shouldDrop(os.Args, os.LookupEnv) {
		_ = os.Unsetenv(Variable)
	}
}
