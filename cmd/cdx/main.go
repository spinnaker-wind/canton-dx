// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/version"
)

// versionHelp is the help text of "cdx version", without the closing
// scope sentence. runVersion appends a blank line and claims.Scope, so
// the sentence is printed byte for byte from internal/claims and cannot
// drift. The text lists the one flag the command has. It carries no
// exit-code table: the table is part of top-level help only. Changing
// this text changes what users see, so the golden file
// testdata/version-help.stdout.txt must change with it.
const versionHelp = `usage: cdx version [--format text|json]

Print the cdx version and the Daml SDK and dpm versions it targets.

Examples:
  cdx version
  cdx version --format json

Flags:
  --format string   output format: text or json (default "text")
  -h, --help        show this help
`

// shortUsage is the body of a top-level usage error after the cause
// line: a one-line synopsis and a pointer to full help. It has no
// exit-code table; that table is part of `cdx help` only. usageError
// adds the blank line and claims.Scope after it. Changing this text
// changes what users see, so the tests that pin it change with it.
const shortUsage = "usage: cdx <command> [flags]\nRun \"cdx help\" for commands, examples and exit codes."

// maxEchoRunes is how many characters of an unknown token a message
// repeats. A longer token is cut and marked with an ellipsis, so one
// pasted line cannot flood the terminal.
const maxEchoRunes = 64

// command is one entry of the dispatch table: a command the binary
// really runs.
type command struct {
	// name is the word the user types, for example "version".
	name string
	// aliases are other spellings that run the same command, for
	// example "--version". Typo suggestions include them.
	aliases []string
	// run executes the command. args is the argument list after the
	// word that picked it. It returns the process exit code. It must
	// treat --help as a request for its own help, because
	// `cdx help <name>` calls run with exactly {"--help"}.
	run func(args []string, stdout, stderr io.Writer) int
}

// commands is the dispatch table. Dispatch, `cdx help <command>` and
// typo suggestions all read it, so a command added here is dispatched,
// helped and suggested without another list. It is filled in init.
// After init it is only read:
// tests that need another command build their own table with newTable.
var commands []command

// init fills the dispatch table with newTable and no extra command.
func init() {
	commands = newTable()
}

// newTable returns a dispatch table with the built-in commands and then
// extra, in that order. Order matters only for ties between equally
// close suggestions: the first entry wins. The help entry of the
// returned table looks commands up in that same table, so a command in
// extra is dispatched, helped and suggested there and nowhere else.
func newTable(extra ...command) []command {
	var table []command
	table = []command{
		{name: "version", aliases: []string{"--version"}, run: runVersion},
		{name: "test", run: runTestCmd},
		{name: "matrix", run: runMatrixCmd},
		{name: "new", run: runNewCmd},
		{name: "init", run: runInitCmd},
		{name: "explain", run: runExplainCmd},
		{name: "dry-run", run: runDryRunCmd},
		{name: "mcp", run: runMcpCmd},
		{name: "help", aliases: []string{"-h", "--help"}, run: func(args []string, stdout, stderr io.Writer) int {
			return runHelp(table, args, stdout, stderr)
		}},
	}
	table = append(table, extra...)
	return table
}

// main is the process entry point. It forwards argv[1:], stdout, and
// stderr to run and terminates with the exit code run returns. Tests
// call run directly so they can inspect the code and the buffers
// without os.Exit.
func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches a single cdx command. args is the argv after the
// program name. The first word is looked up in the commands table and
// the command gets the rest. On success it returns int(exitcode.OK).
// An empty argv, or a first word that is not in the table, writes a
// short usage error to stderr and returns int(exitcode.InvalidInput);
// nothing goes to stdout. Help requests write the help text to stdout
// and return OK; if stdout cannot accept the text, run returns
// int(exitcode.Environment). Unknown future commands are not stubbed:
// they are invalid input until a later slice implements them.
//
// stdout and stderr are where results and diagnostics go. They are
// io.Writer values, not *os.File, so tests can pass buffers or writers
// that fail.
func run(args []string, stdout, stderr io.Writer) int {
	return dispatch(args, commands, stdout, stderr)
}

// dispatch does what run does, using the dispatch table given as cmds.
func dispatch(args []string, cmds []command, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return usageError(stderr, shortUsage)
	}
	if c := lookup(cmds, args[0]); c != nil {
		return c.run(args[1:], stdout, stderr)
	}
	return unknownToken(cmds, stderr, args[0])
}

// lookup finds the command a word names, by name or alias, in cmds.
//
// word is the first argument as typed (matched exactly, case
// included). The result is the table entry, or nil when no command has
// that name or alias.
func lookup(cmds []command, word string) *command {
	for i := range cmds {
		if cmds[i].name == word || slices.Contains(cmds[i].aliases, word) {
			return &cmds[i]
		}
	}
	return nil
}

// runHelp implements `cdx help [command]` and its spellings `-h` and
// `--help`.
//
// args is the argument list after the word. With none, it prints the
// top-level usage (synopsis, commands, exit-code table, scope) to
// stdout and returns OK. With a command name it runs that command with
// --help, so `cdx help version` is `cdx version --help` and `cdx help
// test` is `cdx test --help`. A name that is not a command gets the
// same short usage error as an unknown first word. A word after the
// name is an extra operand and exits 4 with the short usage frame, as
// an extra operand does everywhere else. A failed write of the help to
// stdout is exit 2, through emit, like every other help output.
func runHelp(cmds []command, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		c := lookup(cmds, args[0])
		if c == nil {
			return unknownToken(cmds, stderr, args[0])
		}
		if len(args) > 1 {
			return usageError(stderr, "cdx: help: unexpected argument "+quote(args[1])+".\n"+shortUsage)
		}
		if c.name != "help" {
			return c.run([]string{"--help"}, stdout, stderr)
		}
	}
	return emit(stdout, stderr, usageText())
}

// unknownToken writes the short usage error for a word that is not a
// command and returns the invalid-input exit code.
//
// token is the word as typed. It is untrusted, so it is echoed quoted
// and clipped. A word that starts with "-" is called an option, any
// other word a command. A suggestion is added only when a command or
// alias in the table is close to it.
func unknownToken(cmds []command, stderr io.Writer, token string) int {
	// kind is the noun in the message.
	kind := "command"
	if strings.HasPrefix(token, "-") {
		kind = "option"
	}
	// names are every spelling the binary dispatches.
	var names []string
	for _, c := range cmds {
		names = append(names, c.name)
		names = append(names, c.aliases...)
	}
	return usageError(stderr, "cdx: unknown "+kind+" "+quote(token)+"."+didYouMean(token, names)+"\n"+shortUsage)
}

// didYouMean returns the suggestion sentence for a mistyped word, with
// its leading space, or "" when no candidate is close enough.
//
// word is what the user typed and candidates are the valid spellings.
func didYouMean(word string, candidates []string) string {
	if s := suggest(word, candidates); s != "" {
		return fmt.Sprintf(" Did you mean %q?", s)
	}
	return ""
}

// suggest returns the candidate closest to word, or "" when none is
// close enough.
//
// Case is ignored. A word shorter than 3 runes is never matched. "Close"
// is an edit distance of at most a third of the word's length (at least
// 1), so a transposition like "vresion" matches but "nope" does not
// match "help". Ties go to the earlier candidate. Candidates whose
// length differs by more than the limit are skipped without computing a
// distance, which keeps a very long argument cheap.
func suggest(word string, candidates []string) string {
	// w is the word as lower-case runes; tokens shorter than 3 runes
	// are never suggested. limit is the largest distance that still
	// counts as a typo of a candidate.
	w := []rune(strings.ToLower(word))
	if len(w) < 3 {
		return ""
	}
	limit := max(1, len(w)/3)
	best, bestDist := "", limit+1
	for _, c := range candidates {
		cr := []rune(strings.ToLower(c))
		if len(cr)-len(w) > limit || len(w)-len(cr) > limit {
			continue
		}
		if d := editDistance(w, cr); d < bestDist {
			best, bestDist = c, d
		}
	}
	return best
}

// editDistance is the optimal-string-alignment distance between two
// rune slices: the fewest insertions, deletions, substitutions and
// swaps of two neighbouring characters that turn a into b.
func editDistance(a, b []rune) int {
	// d[i][j] is the distance between a[:i] and b[:j].
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// quote returns s as a Go-quoted string for a message. When s is longer
// than maxEchoRunes runes it is cut at that many runes (never
// mid-character) and an ellipsis is appended after the closing quote,
// so the cut cannot be read as part of what the user typed. Quoting
// escapes control and bidirectional characters, so an untrusted token
// cannot move the cursor, recolour the terminal or reorder the line.
func quote(s string) string {
	if utf8.RuneCountInString(s) > maxEchoRunes {
		return fmt.Sprintf("%q", string([]rune(s)[:maxEchoRunes])) + "…"
	}
	return fmt.Sprintf("%q", s)
}

// runVersion implements "cdx version [--format text|json]".
//
// args is the argument list after "version". stdout and stderr are the
// result and diagnostic streams, as in run. The result is the process
// exit code: 0 on success (or on a help request), 4 when the command
// line is wrong (an extra argument, an unknown or value-less option, an
// empty or unsupported format), and 2 when stdout cannot be written.
//
// Why it works this way: the command line is parsed by parseFlags, so
// flags may come in any position and "--" ends them. Any operand is an
// error, because "version" takes none; before this check a stray word
// was ignored. The output is built in a buffer first so that a bad
// format (a usage error, exit 4, nothing on stdout) is told apart from
// a failed write (an environment problem, exit 2): the version library
// reports only the first kind, and a bytes.Buffer never fails to write.
func runVersion(args []string, stdout, stderr io.Writer) int {
	// flags is the flag set of this command; its only flag is --format.
	flags := flag.NewFlagSet("version", flag.ContinueOnError)
	// format is the value of --format. Valid values are "text" (the
	// default) and "json"; "" is rejected below because the library
	// would silently treat it as text.
	format := flags.String("format", "text", "output format: text or json")
	operands, err := parseFlags(flags, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return emit(stdout, stderr, versionHelp+"\n"+claims.Scope+"\n")
	case err != nil:
		// oe is the option error. parseFlags returns only *optionError for
		// this flag set; any other error is printed as it is, not asserted
		// away, so an unexpected kind cannot panic.
		oe, ok := err.(*optionError)
		if !ok {
			return usageError(stderr, "cdx: "+err.Error())
		}
		return usageError(stderr, flagErrorMessage(oe))
	case len(operands) > 0:
		return usageError(stderr, "cdx: version: unexpected argument "+quote(operands[0])+".\n"+versionHint)
	case *format != "text" && *format != "json":
		// Every invalid value, the empty one included, is a usage error
		// with the standard two-line shape, so the user sees what was
		// wrong, what is valid, and how to read help.
		return usageError(stderr, "cdx: version: unsupported --format "+quote(*format)+" (want text or json)."+didYouMean(*format, []string{"text", "json"})+"\n"+versionHint)
	}
	// body holds the formatted version text until it is known to be good.
	var body bytes.Buffer
	if err := version.Write(&body, *format, version.Current()); err != nil {
		// The format was checked above and a bytes.Buffer never fails to
		// write, so this is not expected; the library message is kept
		// rather than hidden.
		return usageError(stderr, "cdx: "+err.Error())
	}
	return emit(stdout, stderr, body.String())
}

// flagErrorMessage words the message for a bad "cdx version" option.
//
// oe is the *optionError parseFlags returned. The result is the message
// without the scope sentence (usageError adds that).
//
// The option text is untrusted, so it is always printed quoted and
// clipped (quote). The only suggestion is "--json" to "--format json":
// the command has one flag and that mistake is the common one, so there
// is no general suggestion table here. A value-less option that is not
// --format uses the general "needs a value" sentence, kept for flags
// added later.
// versionHint is the closing line of every "cdx version" usage error.
const versionHint = `Run "cdx version --help" for options.`

func flagErrorMessage(oe *optionError) string {
	switch {
	case oe.MissingValue && oe.Token == "--format":
		return "cdx: version: option \"--format\" needs a value (text or json).\n" + versionHint
	case oe.MissingValue:
		return fmt.Sprintf("cdx: version: option %s needs a value.\n%s", quote(oe.Token), versionHint)
	case oe.Token == "--json":
		return `cdx: version: unknown option "--json". Did you mean "--format json"?` + "\n" + versionHint
	default:
		return fmt.Sprintf("cdx: version: unknown option %s.\n%s", quote(oe.Token), versionHint)
	}
}

// usageError writes a usage error to stderr and returns the exit code
// for invalid input.
//
// stderr is the diagnostic stream. message is the cause line, plus any
// hint lines, without a trailing newline. The function prints the
// message, a blank line, and claims.Scope byte for byte on one line, so
// every usage error carries the scope sentence even when the user never
// ran help. The write is best effort: a failure is ignored on purpose,
// because the exit code, not the text, is the contract. The result is
// always int(exitcode.InvalidInput).
//
// A failed write to stdout is not a usage error and does not use this
// function. For a full disk or another I/O error it prints one line
// and no scope sentence. The Unix EPIPE case prints nothing (see
// [emit]). Commands added later that fail on a path or on input are
// meant to follow the same rule.
func usageError(stderr io.Writer, message string) int {
	_, _ = fmt.Fprintf(stderr, "%s\n", message)
	return int(exitcode.InvalidInput)
}

// emit writes a result or help text to stdout and returns the exit code.
//
// stdout is the result stream and stderr the diagnostic stream. text is
// the whole output, written in one call so a failure cannot leave half a
// message behind a "success". The result is 0 when the write works. When
// it fails, the result is 2 (environment): a full disk or another
// I/O error is fixed by fixing the machine, not by changing the
// command. The reason goes to stderr as one "cdx:" line with no scope
// sentence, except in the quiet case below.
//
// The quiet path (print nothing, still return 2) runs only when the
// write error is syscall.EPIPE, matched with errors.Is. EPIPE and
// SIGPIPE are Unix. The reader chose to stop; cdx installs no SIGPIPE
// handler, so on a real Unix pipe the operating system normally ends
// the process before this code runs. On Windows, a broken pipe
// typically reaches cdx as ERROR_BROKEN_PIPE or ERROR_NO_DATA, not
// EPIPE, so cdx prints the one-line error and exits 2.
func emit(stdout, stderr io.Writer, text string) int {
	_, err := io.WriteString(stdout, text)
	if err == nil {
		return int(exitcode.OK)
	}
	if !errors.Is(err, syscall.EPIPE) {
		// pathErr is set when the error is an *fs.PathError, which wraps
		// the operating system reason in a "write /dev/stdout: " prefix
		// the user does not need.
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		_, _ = fmt.Fprintf(stderr, "cdx: cannot write to standard output: %v\n", err)
	}
	return int(exitcode.Environment)
}

// usageText returns the top-level usage text: the synopsis, the
// implemented commands, the documented exit-code table (via
// exitcode.WriteTable), and the claims-scope footer. The footer is
// claims.Scope, imported from internal/claims and printed verbatim, so
// the wording cannot drift from the same sentence reports already use
// (internal/claims/doc.go).
//
// The result is the whole text, printed to stdout through emit by
// `cdx help`, `cdx -h`, and `cdx --help`. Usage errors print the short
// frame (shortUsage) instead, with no table. Building one string keeps
// the claims limitation required by internal/claims/doc.go on screen on
// every help output. Subcommand help (for example `cdx version
// --help`) is separate: it has no exit-code table.
func usageText() string {
	// text accumulates the usage text. A bytes.Buffer never returns a
	// write error, so the WriteTable result below is safe to ignore.
	var text bytes.Buffer
	text.WriteString("usage: cdx <command> [flags]\n\ncommands:\n  version   print cdx version and toolchain pins (--format text|json)\n  test      run a scenario file against a fresh local sandbox (--report PATH)\n  matrix    print a scenario's visibility matrix, party x step x template (--derived)\n  new       create a new Daml project from a template (--template basic|multi-party)\n  init      scaffold a starter privacy scenario from a compiled .dar (--out PATH)\n  explain   explain a Canton or Daml ledger error from the built-in catalog\n  dry-run   prepare one command on a fresh local sandbox, without committing it (--step ID)\n  mcp       start a read-only MCP server for AI agents on standard input and output (--workspace DIR)\n\n")
	_ = exitcode.WriteTable(&text)
	text.WriteString("\nRun \"cdx help <command>\" or \"cdx <command> --help\" for help on one command.\n")
	text.WriteString("\n" + claims.Scope + "\n")
	return text.String()
}
