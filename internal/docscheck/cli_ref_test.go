// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Generated CLI reference and its drift check (milestone M5, slice M5-S3,
// criterion M5-X3 of ADR 0011: "CLI reference, exit codes, ... are
// regenerated in memory and equal the committed pages; every command and
// flag in cdx help appears in the reference").
//
// docs/reference/cli.md is generated, never written by hand. The generator
// lives in this test file, so it is test-only and changes no CLI runtime
// behaviour. It builds ./cmd/cdx once (the same build the snippet harness
// uses), runs the binary, and renders the page from what the binary prints:
//
//   - "cdx help": the top-level synopsis, the command list with the
//     one-line summary of each command, and the exit-code table with the
//     precedence line;
//   - "cdx help <command>" for every command in that list (the same text
//     as "cdx <command> --help"): the usage lines, the description, the
//     examples and the Flags section.
//
// TestCLIReferenceNoDrift regenerates the page in memory and requires the
// committed docs/reference/cli.md to be byte-for-byte equal. It also
// requires every command of the command list and every flag of every
// command's Flags section to appear in the committed page, and checks that
// two generations give the same bytes.
//
// The planted failing twins (TestCLIReferencePlantedTwins) change the
// generated model or the committed page in memory, one defect at a time,
// and require cliRefProblems to report it:
//
//   - (a) a missing or extra command, a missing or extra flag;
//   - (b) stale help text (a changed description, usage line or flag
//     description) and exit-code drift (a changed or removed exit-code
//     row, a changed precedence line);
//   - (c) any difference between the committed bytes and the generated
//     bytes.
//
// Regeneration: when the CLI help changes on purpose, rewrite the page with
//
//	CDX_UPDATE_CLI_REF=1 go test ./internal/docscheck -run TestCLIReferenceNoDrift
//
// and commit the result. The variable is read only by this test.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// cliRefRel is the generated page, relative to the repository root.
const cliRefRel = "docs/reference/cli.md"

// cliRunner runs the built cdx binary with args and returns its standard
// output. Tests pass a runner over the real binary; the planted twins
// wrap it to change one output.
type cliRunner func(args ...string) (string, error)

// cliCommand is one entry of the "commands:" list of "cdx help".
type cliCommand struct {
	name    string // the word the user types, for example "dry-run"
	summary string // the one-line summary printed next to it
}

// cliFlag is one flag of a command's "Flags:" section.
type cliFlag struct {
	short    string // the short spelling, for example "-h"; "" when none
	name     string // the long spelling, for example "--help"
	arg      string // the value placeholder or type, for example "string", "DIR"; "" for a boolean flag
	defaultV string // the default, from (default "...") or "default: ..."; "" when the help names none
	desc     string // the description, continuation lines joined with single spaces
}

// cliCommandHelp is the parsed help of one command.
type cliCommandHelp struct {
	name  string   // the command name
	usage []string // the usage lines, without the leading "usage: "
	body  []string // the lines between the usage block and "Flags:", trailing blank lines removed
	flags []cliFlag
	after []string // the lines after the Flags section, trailing blank lines and the scope footer removed
	raw   string   // the whole help text as printed
}

// cliModel is everything the page is rendered from.
type cliModel struct {
	synopsis   string       // the top-level usage line, for example "usage: cdx <command> [flags]"
	commands   []cliCommand // the command list, in printed order
	exitCodes  [][2]string  // exit-code rows: code and meaning, in printed order
	precedence string       // the precedence line
	scope      string       // the claims-scope footer
	helps      map[string]cliCommandHelp
}

// realCLIRunner returns a runner that executes the cdx binary built by
// the snippet harness, from the repository root.
func realCLIRunner(t *testing.T) cliRunner {
	t.Helper()
	bin := cdx(t)
	dir := root(t)
	return func(args ...string) (string, error) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		var so, se bytes.Buffer
		cmd.Stdout, cmd.Stderr = &so, &se
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("cdx %s: %v\n%s", strings.Join(args, " "), err, se.String())
		}
		if se.Len() != 0 {
			return "", fmt.Errorf("cdx %s wrote to standard error: %q", strings.Join(args, " "), se.String())
		}
		return so.String(), nil
	}
}

// topCommandLine matches one line of the "commands:" list: two spaces,
// the name, spaces, the summary.
var topCommandLine = regexp.MustCompile(`^  ([a-z][a-z0-9-]*)\s+(\S.*)$`)

// exitCodeLine matches one row of the "exit codes:" table.
var exitCodeLine = regexp.MustCompile(`^  (\d+)\s+(\S.*)$`)

// flagLine matches the first line of one flag in a "Flags:" section:
// two spaces, an optional short spelling "-h, ", the long spelling, an
// optional placeholder or type word, two or more spaces, the description.
var flagLine = regexp.MustCompile(`^  (?:(-[A-Za-z0-9]), )?(--[A-Za-z0-9][A-Za-z0-9-]*)(?: ([A-Za-z][A-Za-z0-9-]*))?(?:\s{2,}(\S.*))?\s*$`)

// defaultParen matches a default written as (default "text").
var defaultParen = regexp.MustCompile(`\(default "([^"]*)"\)`)

// defaultColon matches a default written as "default: ..." up to the next
// ")" or ";", or the end of the description.
var defaultColon = regexp.MustCompile(`\bdefault: ([^);]+)`)

// splitScope removes the trailing claims-scope footer ("Scope: ...") and
// the blank line before it from lines, and returns the remaining lines and
// the footer. It fails when the footer is missing.
func splitScope(lines []string) ([]string, string, error) {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 || !strings.HasPrefix(lines[len(lines)-1], "Scope: ") {
		return nil, "", errors.New("help text does not end with the Scope footer")
	}
	scope := lines[len(lines)-1]
	lines = lines[:len(lines)-1]
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, scope, nil
}

// leadingSpaces returns the number of spaces at the start of l. A flag
// line in a Flags section is indented by exactly two spaces; a
// continuation line of a flag description is indented further.
func leadingSpaces(l string) int {
	return len(l) - len(strings.TrimLeft(l, " "))
}

// trimBlank removes blank lines from both ends of lines.
func trimBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// parseTopHelp parses the output of "cdx help".
func parseTopHelp(text string, m *cliModel) error {
	lines, scope, err := splitScope(strings.Split(strings.TrimSuffix(text, "\n"), "\n"))
	if err != nil {
		return fmt.Errorf("cdx help: %w", err)
	}
	m.scope = scope
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "usage: ") {
		return errors.New("cdx help: first line is not a usage line")
	}
	m.synopsis = lines[0]
	section := ""
	for _, l := range lines[1:] {
		switch {
		case l == "commands:":
			section = "commands"
			continue
		case l == "exit codes:":
			section = "exit"
			continue
		case strings.HasPrefix(l, "precedence"):
			m.precedence = l
			section = ""
			continue
		case strings.TrimSpace(l) == "":
			continue
		}
		switch section {
		case "commands":
			mm := topCommandLine.FindStringSubmatch(l)
			if mm == nil {
				return fmt.Errorf("cdx help: cannot parse command line %q", l)
			}
			m.commands = append(m.commands, cliCommand{mm[1], strings.TrimSpace(mm[2])})
		case "exit":
			mm := exitCodeLine.FindStringSubmatch(l)
			if mm == nil {
				return fmt.Errorf("cdx help: cannot parse exit-code line %q", l)
			}
			m.exitCodes = append(m.exitCodes, [2]string{mm[1], strings.TrimSpace(mm[2])})
		}
	}
	if len(m.commands) == 0 || len(m.exitCodes) == 0 || m.precedence == "" {
		return errors.New("cdx help: command list, exit-code table or precedence line missing")
	}
	return nil
}

// parseCommandHelp parses the output of "cdx help <name>".
func parseCommandHelp(name, text string) (cliCommandHelp, error) {
	h := cliCommandHelp{name: name, raw: text}
	lines, scope, err := splitScope(strings.Split(strings.TrimSuffix(text, "\n"), "\n"))
	if err != nil {
		return h, fmt.Errorf("cdx help %s: %w", name, err)
	}
	_ = scope
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "usage: ") {
		return h, fmt.Errorf("cdx help %s: first line is not a usage line", name)
	}
	i := 0
	h.usage = append(h.usage, strings.TrimPrefix(lines[0], "usage: "))
	for i = 1; i < len(lines) && strings.HasPrefix(lines[i], "       ") && strings.TrimSpace(lines[i]) != ""; i++ {
		h.usage = append(h.usage, strings.TrimSpace(lines[i]))
	}
	// Find the "Flags:" line.
	flagAt := -1
	for j := i; j < len(lines); j++ {
		if lines[j] == "Flags:" {
			flagAt = j
			break
		}
	}
	if flagAt < 0 {
		// "cdx help" itself has no Flags section: its whole text after the
		// usage line is the description, and it lists no flag.
		h.body = trimBlank(append([]string(nil), lines[i:]...))
		return h, nil
	}
	h.body = trimBlank(append([]string(nil), lines[i:flagAt]...))
	// The Flags section runs until the first blank line.
	j := flagAt + 1
	var cur *cliFlag
	for ; j < len(lines) && strings.TrimSpace(lines[j]) != ""; j++ {
		l := lines[j]
		if mm := flagLine.FindStringSubmatch(l); mm != nil && leadingSpaces(l) == 2 {
			h.flags = append(h.flags, cliFlag{short: mm[1], name: mm[2], arg: mm[3], desc: strings.TrimSpace(mm[4])})
			cur = &h.flags[len(h.flags)-1]
			continue
		}
		if cur == nil {
			return h, fmt.Errorf("cdx help %s: cannot parse flag line %q", name, l)
		}
		cur.desc = strings.TrimSpace(cur.desc + " " + strings.TrimSpace(l))
	}
	if len(h.flags) == 0 {
		return h, fmt.Errorf("cdx help %s: Flags: section lists no flag", name)
	}
	for k := range h.flags {
		d := h.flags[k].desc
		if mm := defaultParen.FindStringSubmatch(d); mm != nil {
			h.flags[k].defaultV = "`\"" + mm[1] + "\"`"
		} else if mm := defaultColon.FindStringSubmatch(d); mm != nil {
			h.flags[k].defaultV = strings.TrimSpace(mm[1])
		}
	}
	h.after = trimBlank(append([]string(nil), lines[j:]...))
	return h, nil
}

// buildCLIModel runs the CLI through run and parses every output.
func buildCLIModel(run cliRunner) (*cliModel, error) {
	top, err := run("help")
	if err != nil {
		return nil, err
	}
	m := &cliModel{helps: map[string]cliCommandHelp{}}
	if err := parseTopHelp(top, m); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(m.commands)+1)
	for _, c := range m.commands {
		names = append(names, c.name)
	}
	names = append(names, "help")
	for _, n := range names {
		text, err := run("help", n)
		if err != nil {
			return nil, err
		}
		h, err := parseCommandHelp(n, text)
		if err != nil {
			return nil, err
		}
		m.helps[n] = h
	}
	return m, nil
}

// mdCell escapes text for one Markdown table cell.
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "<", "&lt;")
	return strings.ReplaceAll(s, ">", "&gt;")
}

// writeVerbatim writes lines as a fenced text block.
func writeVerbatim(b *strings.Builder, lines []string) {
	b.WriteString("```text\n")
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	b.WriteString("```\n")
}

// renderCLI renders the reference page from m. The output is
// deterministic: it depends only on the parsed help texts, and it uses
// "\n" line ends and a single trailing newline.
func renderCLI(m *cliModel) string {
	var b strings.Builder
	b.WriteString("# cdx command-line reference\n\n")
	b.WriteString("<!-- Generated file. Do not edit by hand. See the note below. -->\n\n")
	b.WriteString("**Who this is for / You will need.** Anyone who runs `cdx` and wants one\n")
	b.WriteString("page that lists every command, its usage, its flags and the exit codes.\n")
	b.WriteString("You need a `cdx` build. Reading this page does not contact a ledger or a\n")
	b.WriteString("network.\n\n")
	b.WriteString("This page is **generated** from the `cdx` binary built from this tree:\n")
	b.WriteString("from the output of `cdx help` (the command list and the exit-code table)\n")
	b.WriteString("and of `cdx help <command>` for every command (the same text as\n")
	b.WriteString("`cdx <command> --help`). It is generated, so edits made here are overwritten. The test\n")
	b.WriteString("`TestCLIReferenceNoDrift` in `internal/docscheck/cli_ref_test.go`\n")
	b.WriteString("regenerates it in memory and fails when the committed page differs. After\n")
	b.WriteString("a deliberate change to the CLI help, regenerate it with\n")
	b.WriteString("`CDX_UPDATE_CLI_REF=1 go test ./internal/docscheck -run TestCLIReferenceNoDrift`\n")
	b.WriteString("and commit the result.\n\n")

	b.WriteString("## Synopsis\n\n")
	writeVerbatim(&b, []string{m.synopsis})
	b.WriteString("\n")

	b.WriteString("## Commands\n\n")
	b.WriteString("| Command | Summary |\n|---|---|\n")
	for _, c := range m.commands {
		fmt.Fprintf(&b, "| [`%s`](#cdx-%s) | %s |\n", c.name, c.name, mdCell(c.summary))
	}
	fmt.Fprintf(&b, "| [`help`](#cdx-help) | print this command list and the exit codes, or the help of one command (`cdx help <command>`) |\n")
	b.WriteString("\n")

	b.WriteString("## Exit codes\n\n")
	b.WriteString("`cdx help` prints this table.\n\n")
	b.WriteString("| Code | Meaning |\n|---|---|\n")
	for _, e := range m.exitCodes {
		fmt.Fprintf(&b, "| %s | %s |\n", e[0], mdCell(e[1]))
	}
	b.WriteString("\n" + m.precedence + "\n\n")

	names := make([]string, 0, len(m.commands)+1)
	for _, c := range m.commands {
		names = append(names, c.name)
	}
	names = append(names, "help")
	for _, n := range names {
		h := m.helps[n]
		fmt.Fprintf(&b, "## cdx %s\n\n", n)
		b.WriteString("### Usage\n\n")
		usage := make([]string, len(h.usage))
		for i, u := range h.usage {
			if i == 0 {
				usage[i] = "usage: " + u
			} else {
				usage[i] = "       " + u
			}
		}
		writeVerbatim(&b, usage)
		b.WriteString("\n")
		if len(h.body) > 0 {
			b.WriteString("### Description\n\n")
			writeVerbatim(&b, h.body)
			b.WriteString("\n")
		}
		if len(h.flags) == 0 {
			b.WriteString("### Flags\n\nThis command has no flags of its own.\n\n")
		} else {
			b.WriteString("### Flags\n\n")
			b.WriteString("| Flag | Shorthand | Type or value | Default | Description |\n|---|---|---|---|---|\n")
			for _, f := range h.flags {
				dash := func(s string) string {
					if s == "" {
						return "-"
					}
					return "`" + s + "`"
				}
				def := "-"
				if f.defaultV != "" {
					def = f.defaultV
					if !strings.HasPrefix(def, "`") {
						def = mdCell(def)
					}
				}
				fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s |\n", f.name, dash(f.short), dash(f.arg), def, mdCell(f.desc))
			}
		}
		b.WriteString("\n")
		if len(h.after) > 0 {
			b.WriteString("### Notes\n\n")
			writeVerbatim(&b, h.after)
			b.WriteString("\n")
		}
		b.WriteString("### Help text\n\n")
		b.WriteString("The output of `cdx help " + n + "`, verbatim:\n\n")
		raw := strings.Split(strings.TrimSuffix(h.raw, "\n"), "\n")
		writeVerbatim(&b, raw)
		b.WriteString("\n")
	}

	b.WriteString("## Scope\n\n" + m.scope + "\n")
	return b.String()
}

// generateCLIReference builds the model through run and renders the page.
func generateCLIReference(run cliRunner) (string, *cliModel, error) {
	m, err := buildCLIModel(run)
	if err != nil {
		return "", nil, err
	}
	return renderCLI(m), m, nil
}

// cliRefProblems compares committed, the text of the committed page, with
// the page generated from m, and checks that every command and flag of m
// appears in committed. It returns one message per problem, sorted.
func cliRefProblems(committed string, m *cliModel) []string {
	var problems []string
	gen := renderCLI(m)
	if committed != gen {
		problems = append(problems, "docs/reference/cli.md differs from the generated reference: "+firstDiff(committed, gen))
	}
	for _, c := range m.commands {
		if !strings.Contains(committed, "\n## cdx "+c.name+"\n") {
			problems = append(problems, "command "+c.name+" has no section in docs/reference/cli.md")
		}
	}
	names := make([]string, 0, len(m.helps))
	for n := range m.helps {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		sec := commandSection(committed, n)
		for _, f := range m.helps[n].flags {
			if !strings.Contains(sec, "| `"+f.name+"` |") {
				problems = append(problems, "flag "+f.name+" of cdx "+n+" is missing from docs/reference/cli.md")
			}
		}
	}
	sort.Strings(problems)
	return problems
}

// commandSection returns the text of the "## cdx <name>" section of page,
// or "" when the section is missing.
func commandSection(page, name string) string {
	start := strings.Index(page, "\n## cdx "+name+"\n")
	if start < 0 {
		return ""
	}
	rest := page[start+1:]
	if end := strings.Index(rest[3:], "\n## "); end >= 0 {
		return rest[:end+3]
	}
	return rest
}

// firstDiff describes the first line where a and b differ.
func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	n := len(al)
	if len(bl) < n {
		n = len(bl)
	}
	for i := 0; i < n; i++ {
		if al[i] != bl[i] {
			return fmt.Sprintf("first difference at line %d: committed %q, generated %q", i+1, al[i], bl[i])
		}
	}
	return fmt.Sprintf("the pages have different lengths: committed %d lines, generated %d lines", len(al), len(bl))
}

// TestCLIReferenceNoDrift is the drift check of M5-X3 for the CLI
// reference.
func TestCLIReferenceNoDrift(t *testing.T) {
	run := realCLIRunner(t)
	gen, m, err := generateCLIReference(run)
	if err != nil {
		t.Fatal(err)
	}
	gen2, _, err := generateCLIReference(run)
	if err != nil {
		t.Fatal(err)
	}
	if gen != gen2 {
		t.Fatal("two generations of the CLI reference differ; the generator is not deterministic")
	}
	p := filepath.Join(root(t), filepath.FromSlash(cliRefRel))
	if os.Getenv("CDX_UPDATE_CLI_REF") == "1" {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(gen), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", cliRefRel)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range cliRefProblems(string(b), m) {
		t.Error(pr)
	}
}

// mapRunner returns a runner that passes every call to run and then
// rewrites the output with edit. The planted twins use it to change one
// piece of the live help text, which stands for a CLI change that was not
// followed by regenerating docs/reference/cli.md.
func mapRunner(run cliRunner, edit func(args []string, out string) string) cliRunner {
	return func(args ...string) (string, error) {
		out, err := run(args...)
		if err != nil {
			return "", err
		}
		return edit(args, out), nil
	}
}

// replaceOnce replaces the first occurrence of old in s and reports
// whether old was found, so a twin whose plant no longer matches the
// help text fails loudly instead of planting nothing.
func replaceOnce(s, old, new string) (string, bool) {
	if !strings.Contains(s, old) {
		return s, false
	}
	return strings.Replace(s, old, new, 1), true
}

// TestCLIReferencePlantedTwins is the negative proof of the drift check.
// The committed page is compared with the reference generated from the
// live CLI, and with references generated from a CLI whose help output
// was changed in one way, and with edited copies of the committed page.
// Every planted defect must be reported; the unplanted case must report
// nothing.
func TestCLIReferencePlantedTwins(t *testing.T) {
	run := realCLIRunner(t)
	b, err := os.ReadFile(filepath.Join(root(t), filepath.FromSlash(cliRefRel)))
	if err != nil {
		t.Fatal(err)
	}
	committed := string(b)

	// helpEdit changes the output of one help invocation.
	type helpEdit struct {
		cmd      string // "help" or the command whose help is edited
		old, new string // text replaced once in that output
	}
	apply := func(base cliRunner, e helpEdit) cliRunner {
		return mapRunner(base, func(args []string, out string) string {
			want := []string{"help"}
			if e.cmd != "help" {
				want = []string{"help", e.cmd}
			}
			if strings.Join(args, " ") != strings.Join(want, " ") {
				return out
			}
			got, ok := replaceOnce(out, e.old, e.new)
			if !ok {
				t.Errorf("plant %q not found in output of cdx %s", e.old, strings.Join(args, " "))
			}
			return got
		})
	}

	for _, tc := range []struct {
		name string
		edit *helpEdit           // change to the live CLI help, or nil
		page func(string) string // change to the committed page, or nil
		want []string            // substrings that must each appear in some problem
	}{
		{name: "unplanted: committed page equals the generated reference"},
		// (a) missing or extra command or flag.
		{
			name: "extra command in cdx help, page not regenerated",
			edit: &helpEdit{"help", "\n\nexit codes:", "\n  planted   a planted command\n\nexit codes:"},
			want: []string{"differs from the generated reference", "command planted has no section"},
		},
		{
			name: "command removed from cdx help, page still lists it",
			edit: &helpEdit{"help", "  matrix    print a scenario's visibility matrix, party x step x template (--derived)\n", ""},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "extra flag in cdx test help, page not regenerated",
			edit: &helpEdit{"test", "  -h, --help", "  --planted string   a planted flag\n  -h, --help"},
			want: []string{"differs from the generated reference", "flag --planted of cdx test is missing"},
		},
		{
			name: "flag removed from cdx test help, page still lists it",
			edit: &helpEdit{"test", "  --junit string    write the JUnit XML to this path\n", ""},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "command section deleted from the committed page",
			page: func(p string) string {
				start := strings.Index(p, "\n## cdx matrix\n")
				end := strings.Index(p, "\n## cdx new\n")
				if start < 0 || end < start {
					t.Fatal("cannot locate the cdx matrix section")
				}
				return p[:start] + p[end:]
			},
			want: []string{"differs from the generated reference", "command matrix has no section"},
		},
		{
			name: "flag row deleted from the committed page",
			page: func(p string) string {
				got, ok := replaceOnce(p, "| `--golden` |", "| `--gone` |")
				if !ok {
					t.Fatal("cannot locate the --golden row")
				}
				return got
			},
			want: []string{"differs from the generated reference", "flag --golden of cdx test is missing"},
		},
		// (b) stale help text and exit-code drift.
		{
			name: "stale help text: command summary changed in cdx help",
			edit: &helpEdit{"help", "print cdx version and toolchain pins", "print the cdx version"},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "stale help text: description changed in cdx new help",
			edit: &helpEdit{"new", "cdx new runs no other program and never runs git.", "cdx new runs no other program."},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "stale help text: flag description changed in cdx version help",
			edit: &helpEdit{"version", "output format: text or json", "output format"},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "stale help text: usage line changed in cdx matrix help",
			edit: &helpEdit{"matrix", "usage: cdx matrix [--derived] SCENARIO", "usage: cdx matrix [--derived] [--json] SCENARIO"},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "exit-code drift: meaning of exit 6 changed",
			edit: &helpEdit{"help", "  6   inconclusive", "  6   undecided"},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "exit-code drift: exit-code row removed",
			edit: &helpEdit{"help", "  5   policy denied\n", ""},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "exit-code drift: precedence line changed",
			edit: &helpEdit{"help", "10 > 2 > 4 > 5 > 1 > 3 > 6 > 0", "10 > 2 > 4 > 5 > 3 > 1 > 6 > 0"},
			want: []string{"differs from the generated reference"},
		},
		// (c) committed bytes differ from the generated bytes.
		{
			name: "one word edited by hand in the committed page",
			page: func(p string) string {
				got, ok := replaceOnce(p, "## Synopsis", "## Synopsys")
				if !ok {
					t.Fatal("cannot locate the synopsis heading")
				}
				return got
			},
			want: []string{"differs from the generated reference", "first difference at line"},
		},
		{
			name: "trailing newline removed from the committed page",
			page: func(p string) string { return strings.TrimSuffix(p, "\n") },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "trailing space added to one line of the committed page",
			page: func(p string) string { return strings.Replace(p, "## Commands\n", "## Commands \n", 1) },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "committed page empty",
			page: func(p string) string { return "" },
			want: []string{"differs from the generated reference"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := cliRunner(func(args ...string) (string, error) {
				// A planted new command has no binary behind it; answer its
				// help with a minimal well-formed help text.
				if len(args) == 2 && args[0] == "help" && args[1] == "planted" {
					top, err := run("help")
					if err != nil {
						return "", err
					}
					_, scope, err := splitScope(strings.Split(strings.TrimSuffix(top, "\n"), "\n"))
					if err != nil {
						return "", err
					}
					return "usage: cdx planted\n\nA planted command.\n\nFlags:\n  -h, --help   show this help\n\n" + scope + "\n", nil
				}
				return run(args...)
			})
			if tc.edit != nil {
				r = apply(r, *tc.edit)
			}
			m, err := buildCLIModel(r)
			if err != nil {
				t.Fatal(err)
			}
			page := committed
			if tc.page != nil {
				page = tc.page(committed)
				if page == committed {
					t.Fatal("page plant changed nothing")
				}
			}
			problems := cliRefProblems(page, m)
			if len(tc.want) == 0 {
				if len(problems) != 0 {
					// Until docs/README.md and the page are committed
					// together this still checks the committed page.
					t.Errorf("unplanted case reports problems: %q", problems)
				}
				return
			}
			for _, w := range tc.want {
				found := false
				for _, p := range problems {
					if strings.Contains(p, w) {
						found = true
					}
				}
				if !found {
					t.Errorf("planted defect not reported: want a problem containing %q, got %q", w, problems)
				}
			}
		})
	}
}
