// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"io"
	"slices"
	"strings"
)

// optionError is the error parseFlags returns when a command line has a
// bad option. It lets each command word its own message, because the
// useful hint differs by command ("needs a value (text or json)" for
// --format; a future command might say "(a file path)" for a report
// path, as an example).
//
// The zero value is not meaningful; parseFlags always sets Token.
type optionError struct {
	// Token is the option as the user should see it, for example
	// "--json". For an unknown or value-less option it is the option
	// name with two leading dashes, even if the user typed one dash,
	// because "-json" and "--json" mean the same thing to Go's flag
	// package. For a malformed option such as "---x" it is the token as
	// typed. It is untrusted text: callers must print it quoted
	// (strconv.Quote or %q), never raw, so a control character cannot
	// reach the terminal.
	Token string
	// MissingValue is true when the option is known but the command
	// line ended (or "--" came) before its value. It is false when the
	// option is unknown or malformed. Callers use it to pick between a
	// "needs a value" message and an "unknown option" message.
	MissingValue bool
}

// Error returns a short description for logs and for tests that print a
// failure. User-facing wording is built by the caller, not from this
// text.
//
// The result is the description, for example `unknown option "--json"`.
func (e *optionError) Error() string {
	if e.MissingValue {
		return "option " + e.Token + " needs a value"
	}
	return "unknown option " + e.Token
}

// parseFlags is the command-line parser for cdx commands. Only
// `cdx version` uses it today. It accepts flags in any position,
// treats the first bare "--" as the end of the flags, and returns the
// remaining operands in the order typed.
//
// fs is the command's flag set, with its flags already defined. The
// function silences it (output to io.Discard and an empty Usage) so the
// parser never prints Go's own messages; the caller words every error.
// fs should be created with flag.ContinueOnError so Parse returns
// errors instead of exiting.
//
// args is the argument list after the command name, for example
// {"a.yaml", "--report", "r.json"}. It is not modified.
//
// The first result is the operands: every argument that is not a flag
// or a flag's value, plus everything after "--". It is nil when there
// are none. The error result is nil on success; flag.ErrHelp when -h or
// --help appears before "--" (help wins over any problem that comes
// later on the line; an unknown option typed before the help flag is
// reported instead); or an *optionError for an unknown, malformed
// or value-less option. A "--" is never taken as an option's value:
// "--report --" reports the missing value.
//
// Why it exists: Go's flag package stops at the first operand, so
// "cdx version extra --format json" silently ignored the flag and
// printed text. Parsing again after every operand fixes that, and one
// shared function means the commands that adopt it accept the same
// grammar (version now; test and inspect are planned, not built).
// Splitting at "--" first, rather than asking the flag package to
// notice it, is what makes "--" work when it follows an operand. The
// extra-operand rule belongs to each command: "version" has no
// operands, so any operand is a usage error there.
func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	// flagArgs is the part of args that may hold flags; tail is
	// everything after the first "--", which is always operands.
	flagArgs, tail := args, []string(nil)
	if i := slices.Index(args, "--"); i >= 0 {
		flagArgs, tail = args[:i], args[i+1:]
	}
	// operands collects the operands found between flags, in order.
	var operands []string
	for len(flagArgs) > 0 {
		if err := fs.Parse(flagArgs); err != nil {
			return nil, classifyFlagError(err)
		}
		// flagArgs becomes whatever Parse stopped at: Parse stops at the
		// first operand, so its first element is an operand to keep.
		flagArgs = fs.Args()
		if len(flagArgs) > 0 {
			operands = append(operands, flagArgs[0])
			flagArgs = flagArgs[1:]
		}
	}
	return append(operands, tail...), nil
}

// classifyFlagError turns an error from the flag package into
// flag.ErrHelp or an *optionError.
//
// err is the error returned by FlagSet.Parse. The result is err itself
// when it is flag.ErrHelp or an unrecognized kind, otherwise an
// *optionError. The flag package reports these errors only as text, so
// the function matches the stable prefixes it documents in its source;
// the parser tests pin each prefix, so a Go release that changes one
// fails the build instead of changing the message.
func classifyFlagError(err error) error {
	// msg is the flag package's text for the failure.
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return &optionError{Token: "--" + name}
	}
	if name, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		return &optionError{Token: "--" + name, MissingValue: true}
	}
	if token, ok := strings.CutPrefix(msg, "bad flag syntax: "); ok {
		return &optionError{Token: token}
	}
	return err
}
