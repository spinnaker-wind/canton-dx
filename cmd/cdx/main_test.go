// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/version"
)

func TestRunVersion(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"version"}, &out, &errb); code != int(exitcode.OK) {
		t.Fatalf("exit = %d, stderr = %q", code, errb.String())
	}
	if !strings.HasPrefix(out.String(), "cdx ") {
		t.Errorf("stdout = %q, want prefix %q", out.String(), "cdx ")
	}
}

func TestRunUnknownAndBadFormat(t *testing.T) {
	cases := [][]string{{}, {"nope"}, {"version", "--format", "xml"}}
	for _, args := range cases {
		if code := run(args, &bytes.Buffer{}, &bytes.Buffer{}); code != int(exitcode.InvalidInput) {
			t.Errorf("run(%q) = %d, want %d", args, code, exitcode.InvalidInput)
		}
	}
}

// TestRunHelp checks that `cdx help`, `cdx -h`, and `cdx --help`
// write the usage text to stdout, including the exit-code
// table, the precedence line, and claims.Scope, and
// return exitcode.OK with no stderr.
//
// internal/claims/doc.go requires that exact claims-scope wording
// in the CLI footer so a reader cannot treat a green run as a
// hosting or confidentiality guarantee. Pinning claims.Scope here
// keeps this test aligned with that requirement. All three help
// spellings print usageText() to stdout and must show the same footer.
//
// t is the standard testing harness for this case. A failure means
// a table line, the precedence rule, or claims.Scope is missing
// from stdout, the exit code is not OK, or help wrote to stderr.
// The test does not return a value.
func TestRunHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != int(exitcode.OK) {
			t.Errorf("run(%q) exit = %d, stderr = %q", args, code, errb.String())
		}
		got := out.String()
		if !strings.Contains(got, "exit codes:") {
			t.Errorf("run(%q) missing exit codes header:\n%s", args, got)
		}
		for _, e := range exitcode.Table {
			line := fmt.Sprintf("  %-3d %s", e.Code, e.Text)
			if !strings.Contains(got, line) {
				t.Errorf("run(%q) missing table line %q\n%s", args, line, got)
			}
		}
		if !strings.Contains(got, exitcode.Precedence) {
			t.Errorf("run(%q) missing precedence", args)
		}
		// Byte-exact: the whole text must match usageText, and the
		// scope sentence must be the last line with no trailing space.
		if got != usageText() || !strings.HasSuffix(got, claims.Scope+"\n") {
			t.Errorf("run(%q) stdout =\n%s\nwant\n%s", args, got, usageText())
		}
		if errb.Len() != 0 {
			t.Errorf("run(%q) wrote stderr %q", args, errb.String())
		}
	}
}

// TestRunUsageErrorPrintsClaimsScope checks that a usage error — an
// empty argv or an unknown command — writes claims.Scope to stderr.
// Those are the paths that print usageText() to stderr today.
//
// The same sentence must appear on a typo as on `cdx help`, so an
// operator who never runs help still sees the claims limitation
// required by internal/claims/doc.go. The test compares against the
// package constant, not a copied string, so a change to claims.Scope
// is picked up automatically. Command-line mistakes in `cdx version`
// (a bad --format, an extra argument) print a short usage error
// instead of the full usage text; TestVersionUsageErrors covers them.
//
// t is the standard testing harness for this case. A failure means
// stderr does not contain claims.Scope or the exit code is not
// InvalidInput. The test does not return a value.
func TestRunUsageErrorPrintsClaimsScope(t *testing.T) {
	// cases are the argv tails that currently print usageText() to stderr.
	// {} is a missing command; {"nope"} is an unknown command.
	// Both must show the footer; neither is a help request.
	cases := [][]string{{}, {"nope"}}
	// args is one failing argv tail after the program name: either
	// empty (the user typed only "cdx") or {"nope"} (an unknown
	// command). Each value is passed to run so the usage-error path
	// that prints usageText() to stderr is checked; a help spelling must not
	// appear here, because that path writes to stdout instead.
	for _, args := range cases {
		// out collects stdout as a bytes.Buffer of the raw bytes
		// written to the stdout io.Writer, for example "" when
		// usage goes to stderr. It must stay empty (Len() == 0);
		// a non-empty buffer would mean the footer landed on the
		// wrong stream.
		var out bytes.Buffer
		// errb collects stderr as a bytes.Buffer of the raw bytes
		// written to the stderr io.Writer, for example the synopsis
		// plus the exit-code table plus claims.Scope. run writes
		// the footer here on a typo, so this is the buffer the
		// claims.Scope assertion reads.
		var errb bytes.Buffer
		// code is the process exit status run would return to main,
		// an int in the exit-code table (0, 1, 2, 3, 4, 5, 6, or
		// 10). A typo is InvalidInput (4), never OK (0), so a
		// missing footer cannot be hidden behind a zero exit.
		code := run(args, &out, &errb)
		if code != int(exitcode.InvalidInput) {
			t.Errorf("run(%q) exit = %d, want %d; stderr = %q", args, code, int(exitcode.InvalidInput), errb.String())
		}
		// got is the full stderr text as a string, for example a
		// block that starts with "usage: cdx" and ends with
		// claims.Scope. It must contain claims.Scope verbatim so
		// the usage-error footer cannot drift from internal/claims.
		got := errb.String()
		if !strings.Contains(got, claims.Scope) {
			t.Errorf("run(%q) stderr missing claims.Scope:\n%s", args, got)
		}
		if out.Len() != 0 {
			t.Errorf("run(%q) wrote stdout %q", args, out.String())
		}
	}
}

// errWriter is an io.Writer whose every Write fails. It stands in for a
// stdout or stderr that cannot accept bytes (a full disk, a closed
// descriptor) without touching the real operating system, so the tests
// are fast and do not depend on /dev/full existing.
type errWriter struct {
	// err is the error every Write returns, for example an error whose
	// text is "no space left on device". It is never nil; a nil err would
	// make the writer succeed and the test meaningless.
	err error
}

// Write reports that no bytes were written and returns the configured
// error.
//
// p is the data the caller tried to write; it is ignored because nothing
// is stored. The first result is always 0 (no bytes accepted). The error
// result is always w.err. The method exists so errWriter satisfies
// io.Writer.
func (w errWriter) Write(p []byte) (int, error) { return 0, w.err }

// errNoSpace is the failure the write-failure tests inject. Its text is
// what an operating system reports for a full disk, so the goldens read
// like a real run.
var errNoSpace = errors.New("no space left on device")

// golden returns the text of one golden file, with its placeholders
// filled in.
//
// name is the file name inside testdata, for example
// "version-help.stdout.txt". subs lists placeholder and value pairs in
// order (placeholder first), for example "@ARG@", `"extra"`; the
// @SCOPE@ placeholder is always replaced by claims.Scope, so a golden
// never repeats that sentence. The result is the expected stream text.
// The test fails at once if the file cannot be read, because a missing
// golden must never read as "expected empty output".
func golden(t *testing.T, name string, subs ...string) string {
	t.Helper()
	// raw is the file content before any placeholder is replaced.
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read golden %s: %v", name, err)
	}
	return strings.NewReplacer(append([]string{"@SCOPE@", claims.Scope}, subs...)...).Replace(string(raw))
}

// TestVersionHelp checks that "cdx version -h" and "--help" are a
// request for help, not invalid input: they exit 0, print the help to
// stdout only, end with claims.Scope, and carry no exit-code table.
// Help wins over a stray argument or another valid flag, so a user who adds
// -h to a half-typed command still gets help.
//
// Why it matters: before this change "cdx version --help" exited 4 with
// the Go flag package's usage block, so scripts that probe "--help" saw
// a failure. The table belongs in top-level help only; the scope
// sentence belongs on every help output.
//
// t is the test handle.
func TestVersionHelp(t *testing.T) {
	// want is the exact help text every spelling below must produce.
	want := golden(t, "version-help.stdout.txt")
	// argvs are the argument tails (after "cdx") that all mean "help".
	argvs := [][]string{{"version", "-h"}, {"version", "--help"}, {"version", "extra", "--help"},
		{"version", "--help", "extra"}, {"version", "--format", "json", "--help"}}
	for _, args := range argvs {
		// out and errb collect stdout and stderr of this one run.
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != int(exitcode.OK) {
			t.Errorf("run(%q) = %d, want 0; stderr = %q", args, code, errb.String())
		}
		if out.String() != want {
			t.Errorf("run(%q) stdout =\n%s\nwant\n%s", args, out.String(), want)
		}
		if errb.Len() != 0 {
			t.Errorf("run(%q) wrote stderr %q", args, errb.String())
		}
	}
}

// TestVersionUsageErrors checks these ways a "cdx version" command line
// can be wrong: the exit code is 4, stdout stays empty, stderr is the
// golden text (a cause line, a hint, a blank line, then claims.Scope),
// and the text is the same wherever the flags sit.
//
// Why it matters: a stray argument used to be ignored (the command
// printed text and exited 0), an empty --format was accepted, and Go's
// own flag messages reached the user without a "cdx:" prefix. Each row
// is one of those cases or a neighbour of it. After "--" every token is
// an argument, even one that looks like a flag.
//
// t is the test handle.
func TestVersionUsageErrors(t *testing.T) {
	// rows are the cases. Each name reads as a sentence.
	rows := []struct {
		// name says what the case shows.
		name string
		// args is the argument tail after "cdx".
		args []string
		// file is the golden file holding the expected stderr.
		file string
		// subs are the placeholder pairs passed to golden.
		subs []string
	}{
		{"an extra word is rejected", []string{"version", "extra"}, "version-unexpected-arg.stderr.txt", []string{"@ARG@", `"extra"`}},
		{"an extra word is rejected even when --format follows", []string{"version", "extra", "--format", "json"}, "version-unexpected-arg.stderr.txt", []string{"@ARG@", `"extra"`}},
		{"an extra word is rejected even when --format precedes", []string{"version", "--format", "json", "extra"}, "version-unexpected-arg.stderr.txt", []string{"@ARG@", `"extra"`}},
		{"after -- a flag-shaped word is an extra word", []string{"version", "--", "--format", "json"}, "version-unexpected-arg.stderr.txt", []string{"@ARG@", `"--format"`}},
		{"after -- a plain word is an extra word", []string{"version", "--format", "json", "--", "extra"}, "version-unexpected-arg.stderr.txt", []string{"@ARG@", `"extra"`}},
		{"after -- the help flag is an extra word", []string{"version", "--", "--help"}, "version-unexpected-arg.stderr.txt", []string{"@ARG@", `"--help"`}},
		{"--json suggests --format json", []string{"version", "--json"}, "version-unknown-option-json.stderr.txt", nil},
		{"-json with one dash is reported the same way", []string{"version", "-json"}, "version-unknown-option-json.stderr.txt", nil},
		{"another unknown option is named and points to help", []string{"version", "--xml"}, "version-unknown-option.stderr.txt", []string{"@OPT@", `"--xml"`}},
		{"an unknown option is shown quoted, never raw", []string{"version", "--\x1b[31m"}, "version-unknown-option.stderr.txt", []string{"@OPT@", `"--\x1b[31m"`}},
		{"--format without a value says it needs one", []string{"version", "--format"}, "version-format-needs-value.stderr.txt", nil},
		{"an empty --format is an unsupported format like any other", []string{"version", "--format", ""}, "version-format-unsupported.stderr.txt", []string{"@ARG@", `""`, "@HINT@", ""}},
		{"an unsupported format is named, with no guess when none is close", []string{"version", "--format", "xml"}, "version-format-unsupported.stderr.txt", []string{"@ARG@", `"xml"`, "@HINT@", ""}},
		{"a wrong-case format suggests the right one", []string{"version", "--format=JSON"}, "version-format-unsupported.stderr.txt", []string{"@ARG@", `"JSON"`, "@HINT@", ` Did you mean "json"?`}},
		{"a one-letter slip in the format suggests the right one", []string{"version", "--format", "jsno"}, "version-format-unsupported.stderr.txt", []string{"@ARG@", `"jsno"`, "@HINT@", ` Did you mean "json"?`}},
		{"--help right after --format is its value, not a help request", []string{"version", "--format", "--help"}, "version-format-unsupported.stderr.txt", []string{"@ARG@", `"--help"`, "@HINT@", ""}},
		{"a control character in a --format value is shown escaped", []string{"version", "--format", "\x1b[31m"}, "version-format-unsupported.stderr.txt", []string{"@ARG@", `"\x1b[31m"`, "@HINT@", ""}},
		{"a bidirectional control character in an option is escaped", []string{"version", "--\u202e"}, "version-unknown-option.stderr.txt", []string{"@OPT@", `"--\u202e"`}},
		{"a long extra word is cut at 64 characters with the ellipsis after the quote", []string{"version", strings.Repeat("a", 100)}, "version-unexpected-arg.stderr.txt", []string{"@ARG@", `"` + strings.Repeat("a", 64) + `"…`}},
		{"a long unsupported format is cut the same way", []string{"version", "--format", strings.Repeat("ä", 100)}, "version-format-unsupported.stderr.txt", []string{"@ARG@", `"` + strings.Repeat("ä", 64) + `"…`, "@HINT@", ""}},
		{"an unknown option typed before --help is reported, not help", []string{"version", "--nope", "--help"}, "version-unknown-option.stderr.txt", []string{"@OPT@", `"--nope"`}},
	}
	for _, r := range rows {
		// out and errb collect stdout and stderr of this one run.
		var out, errb bytes.Buffer
		code := run(r.args, &out, &errb)
		if code != int(exitcode.InvalidInput) {
			t.Errorf("%s: run(%q) = %d, want 4", r.name, r.args, code)
		}
		if out.Len() != 0 {
			t.Errorf("%s: stdout = %q, want empty", r.name, out.String())
		}
		if want := golden(t, r.file, r.subs...); errb.String() != want {
			t.Errorf("%s: stderr =\n%s\nwant\n%s", r.name, errb.String(), want)
		}
		if !strings.HasSuffix(errb.String(), claims.Scope+"\n") {
			t.Errorf("%s: stderr must end with claims.Scope, byte for byte", r.name)
		}
	}
}

// TestVersionHappyPathUnchanged checks that the successful output of
// "cdx version" did not change: the same one-line text by default, the
// same JSON with --format json, and the same JSON when the flag is
// written as --format=json.
//
// Why it matters: scripts parse these bytes, so the usage work must not
// touch them. The expected bytes come from version.Write, the single
// place that formats them.
//
// t is the test handle.
func TestVersionHappyPathUnchanged(t *testing.T) {
	// cases map an argument tail to the format version.Write must use.
	cases := []struct {
		// args is the argument tail after "cdx".
		args []string
		// format is the version.Write format that yields the same bytes.
		format string
	}{
		{[]string{"version"}, "text"},
		{[]string{"version", "--format", "text"}, "text"},
		{[]string{"version", "--format", "json"}, "json"},
		{[]string{"version", "--format=json"}, "json"},
	}
	for _, c := range cases {
		// want is the exact stdout expected.
		var want bytes.Buffer
		if err := version.Write(&want, c.format, version.Current()); err != nil {
			t.Fatal(err)
		}
		var out, errb bytes.Buffer
		if code := run(c.args, &out, &errb); code != int(exitcode.OK) {
			t.Errorf("run(%q) = %d; stderr = %q", c.args, code, errb.String())
		}
		if out.String() != want.String() || errb.Len() != 0 {
			t.Errorf("run(%q): stdout = %q, stderr = %q, want stdout %q and no stderr", c.args, out.String(), errb.String(), want.String())
		}
	}
}

// TestStdoutWriteFailureExitsTwo checks that a stdout that cannot
// accept bytes is an environment problem (exit 2), reported as one
// "cdx:" line on stderr with no scope sentence, for the commands that
// write results or help to stdout. An *os.PathError (Op "write", Path
// "/dev/stdout") must have the "write /dev/stdout:" prefix stripped.
//
// Why it matters: a full disk used to make "cdx version" exit 4 (wrong
// input) and "cdx help" exit 0 (success), both false. Retrying after
// freeing the disk fixes it, which is what exit 2 means.
//
// t is the test handle.
func TestStdoutWriteFailureExitsTwo(t *testing.T) {
	// argvs are the commands that write to stdout on success.
	argvs := [][]string{{"version"}, {"version", "--format", "json"}, {"version", "--help"}, {"help"}, {"-h"}, {"--help"}, {"--version"}, {"help", "version"}, {"help", "test"}}
	// want is the one line every case must print on stderr.
	want := golden(t, "stdout-write-failure.stderr.txt")
	for _, args := range argvs {
		// errb collects stderr; stdout is the failing writer.
		var errb bytes.Buffer
		if code := run(args, errWriter{errNoSpace}, &errb); code != int(exitcode.Environment) {
			t.Errorf("run(%q) = %d, want 2", args, code)
		}
		if errb.String() != want {
			t.Errorf("run(%q) stderr = %q, want %q", args, errb.String(), want)
		}
		if strings.Contains(errb.String(), claims.Scope) {
			t.Errorf("run(%q): a write failure must not print the scope sentence", args)
		}
	}

	// pathErrb collects stderr when the write fails as a path error
	// (*os.PathError, Op "write", Path "/dev/stdout").
	var pathErrb bytes.Buffer
	if code := run([]string{"version"}, errWriter{&os.PathError{Op: "write", Path: "/dev/stdout", Err: errNoSpace}}, &pathErrb); code != int(exitcode.Environment) || pathErrb.String() != want || strings.Contains(pathErrb.String(), "write /dev/stdout:") {
		t.Errorf("PathError: exit=%d stderr=%q, want 2 and %q with the path prefix stripped", code, pathErrb.String(), want)
	}

	// When stderr fails as well, the exit code is still 2.
	if code := run([]string{"help"}, errWriter{errNoSpace}, errWriter{errNoSpace}); code != int(exitcode.Environment) {
		t.Errorf("both streams failing: exit = %d, want 2", code)
	}
}

// TestStdoutBrokenPipeIsQuiet checks that a broken pipe on stdout
// (EPIPE), bare or wrapped in an *os.PathError, prints nothing on
// stderr and still returns 2, for version, version help and help.
//
// Why it matters: a reader that closed its end, as "head -1" does, is
// not an error worth a message. cdx does not install a SIGPIPE handler,
// so on a real pipe the operating system usually ends the process
// first; this test covers the case where the write error does reach cdx.
//
// t is the test handle.
func TestStdoutBrokenPipeIsQuiet(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"version", "--help"}, {"help"}} {
		for _, werr := range []error{syscall.EPIPE, &os.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.EPIPE}} {
			// errb collects stderr, which must stay empty.
			var errb bytes.Buffer
			if code := run(args, errWriter{werr}, &errb); code != int(exitcode.Environment) {
				t.Errorf("run(%q) with %v: exit = %d, want 2", args, werr, code)
			}
			if errb.Len() != 0 {
				t.Errorf("run(%q) with %v: stderr = %q, want empty", args, werr, errb.String())
			}
		}
	}
}

// TestUsageErrorStderrFailureStaysFour checks that a stderr that cannot
// accept the message does not change the exit code: a usage error stays
// 4.
//
// Why it matters: the exit code is the contract; the message is best
// effort. A failed stderr write must never turn "wrong input" into
// "environment problem".
//
// t is the test handle.
func TestUsageErrorStderrFailureStaysFour(t *testing.T) {
	for _, args := range [][]string{{"version", "extra"}, {"version", "--json"}, {"nope"}, {}} {
		if code := run(args, &bytes.Buffer{}, errWriter{errNoSpace}); code != int(exitcode.InvalidInput) {
			t.Errorf("run(%q) = %d, want 4", args, code)
		}
	}
}

// TestHelpCommandEqualsCommandHelp checks that "cdx help <command>" is
// the command's own help for every registered command that has one: the
// same stdout, exit 0, empty stderr, and the help ends with claims.Scope.
// "cdx help version" must equal "cdx version --help" and "cdx help test"
// must equal "cdx test --help" (which is testHelp plus the scope
// sentence). The aliases "--version" and "--help" name the same
// commands. "cdx help" alone is still the top-level help.
//
// Why it matters: a user who asks for help on one command must get that
// command's page, not the top-level help. Help on a command has one
// source, the command itself.
//
// t is the test handle.
func TestHelpCommandEqualsCommandHelp(t *testing.T) {
	// cases map the command word to its own help text, taken from the
	// golden file or the help constant, not from the code under test.
	cases := []struct {
		// name is the command word.
		name string
		// alias is another spelling of it, or "".
		alias string
		// want is the exact help text.
		want string
	}{
		{"version", "--version", golden(t, "version-help.stdout.txt")},
		{"test", "", testHelp + "\n" + claims.Scope + "\n"},
	}
	for _, c := range cases {
		spellings := []string{c.name, c.alias}
		for _, word := range spellings {
			if word == "" {
				continue
			}
			for _, args := range [][]string{{"help", word}, {"--help", word}, {"-h", word}, {word, "--help"}} {
				var out, errb bytes.Buffer
				if code := run(args, &out, &errb); code != int(exitcode.OK) || errb.Len() != 0 {
					t.Errorf("run(%q) = %d, stderr = %q, want 0 and empty stderr", args, code, errb.String())
				}
				if out.String() != c.want || !strings.HasSuffix(out.String(), claims.Scope+"\n") {
					t.Errorf("run(%q) stdout =\n%s\nwant\n%s", args, out.String(), c.want)
				}
			}
		}
	}
	var top bytes.Buffer
	run([]string{"help"}, &top, &bytes.Buffer{})
	if top.String() != usageText() {
		t.Errorf("cdx help is no longer the top-level help:\n%s", top.String())
	}
}

// wantShortUsage pins, independently of the code under test, the
// synopsis and hint that follow the cause line of a top-level usage
// error, plus the blank line before claims.Scope. It is the whole stderr
// text when cdx is run with no arguments, apart from the scope sentence.
const wantShortUsage = "usage: cdx <command> [flags]\nRun \"cdx help\" for commands, examples and exit codes.\n\n"

// TestShortUsageErrors checks the short frame of a top-level mistake:
// exit 4, stdout empty, stderr is the cause line, the one-line synopsis,
// the hint, a blank line, and claims.Scope, with no exit-code table and
// no precedence line. A suggestion appears only when a close match
// exists among the commands and aliases the binary dispatches, and
// "test" is one of them, because "cdx test" is registered.
//
// t is the test handle.
func TestShortUsageErrors(t *testing.T) {
	// long is a token over the 64-character echo limit.
	long := strings.Repeat("a", 100)
	rows := []struct {
		// args is the argument tail after "cdx".
		args []string
		// first is the expected cause line; "" means there is none
		// (no arguments at all).
		first string
	}{
		{nil, ""},
		{[]string{"vresion"}, `cdx: unknown command "vresion". Did you mean "version"?`},
		{[]string{"Version"}, `cdx: unknown command "Version". Did you mean "version"?`},
		{[]string{"hlep"}, `cdx: unknown command "hlep". Did you mean "help"?`},
		{[]string{"tset"}, `cdx: unknown command "tset". Did you mean "test"?`},
		{[]string{"tezt"}, `cdx: unknown command "tezt". Did you mean "test"?`},
		{[]string{"-help"}, `cdx: unknown option "-help". Did you mean "help"?`},
		{[]string{"vexxxon"}, `cdx: unknown command "vexxxon".`},
		{[]string{"nope"}, `cdx: unknown command "nope".`},
		{[]string{"ver"}, `cdx: unknown command "ver".`},
		{[]string{"inspect"}, `cdx: unknown command "inspect".`},
		{[]string{"--nope"}, `cdx: unknown option "--nope".`},
		{[]string{"-V"}, `cdx: unknown option "-V".`},
		{[]string{"--vresion"}, `cdx: unknown option "--vresion". Did you mean "--version"?`},
		{[]string{"--hlep"}, `cdx: unknown option "--hlep". Did you mean "--help"?`},
		{[]string{"help", "nope"}, `cdx: unknown command "nope".`},
		{[]string{"help", "inspect"}, `cdx: unknown command "inspect".`},
		{[]string{"help", "vresion"}, `cdx: unknown command "vresion". Did you mean "version"?`},
		{[]string{"help", "tset"}, `cdx: unknown command "tset". Did you mean "test"?`},
		{[]string{"help", "version", "extra"}, `cdx: help: unexpected argument "extra".`},
		{[]string{"help", "test", "extra"}, `cdx: help: unexpected argument "extra".`},
		{[]string{"help", "help", "extra"}, `cdx: help: unexpected argument "extra".`},
		{[]string{long}, `cdx: unknown command "` + strings.Repeat("a", 64) + `"….`},
		{[]string{"--" + long}, `cdx: unknown option "--` + strings.Repeat("a", 62) + `"….`},
	}
	for _, r := range rows {
		var out, errb bytes.Buffer
		code := run(r.args, &out, &errb)
		want := wantShortUsage + claims.Scope + "\n"
		if r.first != "" {
			want = r.first + "\n" + want
		}
		if code != int(exitcode.InvalidInput) || out.Len() != 0 {
			t.Errorf("run(%q) = %d, stdout = %q, want 4 and empty stdout", r.args, code, out.String())
		}
		if errb.String() != want {
			t.Errorf("run(%q) stderr =\n%s\nwant\n%s", r.args, errb.String(), want)
		}
		if strings.Contains(errb.String(), "exit codes:") || strings.Contains(errb.String(), exitcode.Precedence) {
			t.Errorf("run(%q): a usage error must not print the exit-code table", r.args)
		}
	}
}

// TestQuoteClipsEllipsisOutside checks that a token longer than 64
// runes is quoted first and the ellipsis is appended after the closing
// quote, and that a cut never splits a UTF-8 character.
//
// Why it matters: an ellipsis inside the quotes would look like part of
// what the user typed, so the cut is marked outside them.
//
// t is the test handle.
func TestQuoteClipsEllipsisOutside(t *testing.T) {
	for _, c := range []struct {
		// in is the token; want is its quoted form.
		in, want string
	}{
		{strings.Repeat("a", 100), `"` + strings.Repeat("a", 64) + `"…`},
		{strings.Repeat("ä", 100), `"` + strings.Repeat("ä", 64) + `"…`},
		{strings.Repeat("a", 65), `"` + strings.Repeat("a", 64) + `"…`},
		{strings.Repeat("a", 64), `"` + strings.Repeat("a", 64) + `"`},
		{"short", `"short"`},
	} {
		if got := quote(c.in); got != c.want {
			t.Errorf("quote(%.10q...) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestVersionAlias checks that "cdx --version" is "cdx version": the same
// stdout, stderr and exit code with any flags, including help and every
// error, and that -V stays an unknown option (see TestShortUsageErrors).
//
// t is the test handle.
func TestVersionAlias(t *testing.T) {
	for _, tail := range [][]string{nil, {"--format", "json"}, {"--format=json"}, {"extra"}, {"--format", "xml"}, {"--format", ""}, {"--format"}, {"--json"}, {"--help"}, {"--nope", "--help"}} {
		var wantOut, wantErr, gotOut, gotErr bytes.Buffer
		wantCode := run(append([]string{"version"}, tail...), &wantOut, &wantErr)
		gotCode := run(append([]string{"--version"}, tail...), &gotOut, &gotErr)
		if gotCode != wantCode || gotOut.String() != wantOut.String() || gotErr.String() != wantErr.String() {
			t.Errorf("--version %q differs from version: code %d vs %d, stdout %q vs %q, stderr %q vs %q",
				tail, gotCode, wantCode, gotOut.String(), wantOut.String(), gotErr.String(), wantErr.String())
		}
	}
}

// TestDispatchTableDrivesSuggestionsAndHelp checks that typo suggestions
// and "cdx help <command>" come from the table of commands the binary
// dispatches, not from a second list. It builds a dispatch table of its
// own with a stand-in "inspect" command: a typo of it is then suggested,
// and "cdx help inspect" reaches it with --help. The package table must
// already hold version, test and help, and is not written, so the test
// can run in parallel.
//
// t is the test handle.
func TestDispatchTableDrivesSuggestionsAndHelp(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"version", "test", "help"} {
		if lookup(commands, name) == nil {
			t.Errorf("command %q is not in the dispatch table", name)
		}
	}
	// table is this test's own dispatch table: the built-in commands
	// plus a stand-in inspect. The package table is not written.
	table := newTable(command{name: "inspect", run: func(args []string, stdout, _ io.Writer) int {
		// stdout is a bytes.Buffer in this test, so the write cannot fail.
		_, _ = fmt.Fprintf(stdout, "ran inspect %q\n", args)
		return 0
	}})
	var out, errb bytes.Buffer
	if code := dispatch([]string{"inspcet"}, table, &out, &errb); code != int(exitcode.InvalidInput) || !strings.Contains(errb.String(), `Did you mean "inspect"?`) {
		t.Errorf("inspcet: code %d, stderr %q, want a suggestion of inspect", code, errb.String())
	}
	out.Reset()
	dispatch([]string{"help", "inspect"}, table, &out, &errb)
	if out.String() != "ran inspect [\"--help\"]\n" {
		t.Errorf("help inspect stdout = %q, want the inspect command to get --help", out.String())
	}
}

// TestPackageTableReadersReadTheTableInParallel runs in parallel with
// TestDispatchTableDrivesSuggestionsAndHelp and only reads the package
// table, the way dispatch, help and suggestions do. With the race
// detector, a test that writes the package table while this one reads it
// is reported as a data race.
//
// t is the test handle.
func TestPackageTableReadersReadTheTableInParallel(t *testing.T) {
	t.Parallel()
	for i := 0; i < 2000; i++ {
		var out, errb bytes.Buffer
		run([]string{"vresion"}, &out, &errb)
		_ = lookup(commands, "version")
	}
}

// TestOutputIsPlainText checks that nothing cdx prints depends on the
// terminal: with NO_COLOR set and TERM=dumb, the streams of the commands
// listed below are the same plain text, with no escape byte and no
// carriage return.
//
// Why it matters: cdx adds no colour, no cursor control, and no
// terminal detection today. This test fails the day someone adds an
// escape sequence without also honouring NO_COLOR and TERM=dumb. The
// writers are bytes.Buffer values, so the run is also what a pipe or a
// file sees (not a terminal).
//
// t is the test handle.
func TestOutputIsPlainText(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "dumb")
	// argvs cover success, both kinds of help, and each kind of error.
	argvs := [][]string{
		{"version"}, {"version", "--format", "json"}, {"version", "--help"}, {"help"},
		{"version", "extra"}, {"version", "--json"}, {"version", "--format"}, {"nope"}, {},
		{"--version"}, {"help", "version"}, {"help", "test"}, {"vresion"}, {"help", "version", "extra"}, {"version", "--format", "xml"},
	}
	for _, args := range argvs {
		var out, errb bytes.Buffer
		run(args, &out, &errb)
		for _, stream := range []string{out.String(), errb.String()} {
			if strings.ContainsAny(stream, "\x1b\r") {
				t.Errorf("run(%q) wrote an escape or carriage-return byte: %q", args, stream)
			}
		}
	}
}
