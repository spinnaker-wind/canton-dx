// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Flag and key linter (milestone M5, slice M5-S5, criterion M5-X5 of ADR
// 0011: "Every `--flag`, `cdx <command>` and scenario key named in prose
// exists in the command help or schema"; failing twin: "a planted
// `--no-such-flag` and a planted unknown YAML key each fail").
//
// GROUND TRUTH, read from the repository on every run, never from a list
// kept here:
//
//   - The commands and their flags come from the cdx binary itself, built
//     from ./cmd/cdx: "cdx help" for the command list and "cdx help <name>"
//     for each command's Flags section, parsed by buildCLIModel
//     (cli_ref_test.go), the same model that generates
//     docs/reference/cli.md. Both the long and the short spelling of a flag
//     count.
//   - The other spellings of a command, which also serve as the top-level
//     flags (`--version`, `-h`, `--help`), come from the aliases of the
//     dispatch table in cmd/cdx/main.go (newTable), read with go/parser.
//     The command names of that table must equal those of "cdx help" plus
//     "help"; if the two sources ever disagree, that is reported.
//   - The keys of a scenario, a report and a policy come from
//     schemas/scenario.v1.json, schemas/report.v1.json and
//     schemas/policy.v1.json (properties, additionalProperties, items and
//     $ref into $defs, walked recursively; see schemaKeyProblems). An
//     object schema with additionalProperties: false allows only its listed
//     properties; an object schema without listed properties (the args of
//     a create or an exercise) is free-form.
//
// WHICH PAGES. The pages of the snippet harness (snippetPages: every
// user-facing page) plus docs/quickstart.md, which the snippet harness
// leaves to quickstart-verify but which a reader follows first. Excluded,
// with the snippet harness: docs/adr/, docs/design/ and docs/spikes/, which
// discuss proposed or rejected commands and flags as such (for example
// `cdx doctor` in ADR 0010, `cdx docs` in ADR 0011, `cdx test --matrix` in
// the M2 matrix design, `cdx run` and `cdx sandbox` in the v0.2 inspect
// design); corpus/, internal/, cmd/ and tooling/, which hold maintainer
// notes and test data.
//
// WHAT IS CHECKED ON THOSE PAGES.
//
//  1. Commands. An invocation is a `cdx` word (`cdx`, `./cdx`, any path
//     ending in `/cdx`) that starts an inline code span or a command of an
//     `sh` fence (a line, or a part after `&&`, `||`, `|`, `;` or `$(`;
//     continuation lines are joined; a leading `$ `, environment
//     assignments and `sudo`, `env`, `time`, `exec` are skipped). Tagged
//     illustrative blocks are checked too: a reader copies them. The word
//     after `cdx` must be a command or one of its aliases. Not an
//     invocation, and not checked: a word that ends in ":" (the
//     `cdx mcp: ...` error prefixes quoted on docs/mcp.md), a word that
//     starts with a digit (the `cdx 0.0.0-dev ...` version output) or with
//     `$`, a `cdx` in the middle of a code span (a quoted message such as
//     "...; cdx needs dpm 1.1.x"), and `text` fences (they show output).
//     A `<placeholder>` command (`cdx <command> --help`) is allowed; its
//     flags must then be a flag of some command. `cdx help <word>` must
//     name a command.
//  2. Flags. Every word of an invocation that starts with "-" (and is not
//     "-" or "--"), also inside the brackets of a synopsis such as
//     `cdx matrix [--derived] SCENARIO`, must be a flag of that command,
//     compared up to any "=value". Scanning stops at "--" and at a
//     redirection. A code span that is only a flag (`--derived`,
//     `--format json`) must be a flag of some cdx command or one of its
//     alias spellings, unless lintOtherFlags lists it for that page: the
//     pages also name flags of go, dpm, daml, the JVM and ci.sh, and the
//     refused remote-lookup flags of cdx explain and cdx dry-run.
//  3. Keys. Every `yaml` fence document that is a scenario (a mapping with
//     one of the scenario-only top-level keys in scenarioMarkerKeys) is
//     checked against schemas/scenario.v1.json from the root; a sequence of
//     mappings with `actAs` (a list of steps, as the `disclose` examples
//     show) is checked item by item against the step definition. A `json`
//     fence object whose `schema` is the report schema's constant is
//     checked against schemas/report.v1.json; one with a policy-only key
//     (in policyMarkerKeys) against schemas/policy.v1.json. Other blocks
//     (a daml.yaml, the error catalog file, an MCP client config, a
//     comment-only block) are not files of a cdx schema and are counted
//     as skipped. The marker keys must themselves be properties of their
//     schema, so they cannot drift away from it.
//
// Key names in prose (a `not_visible` code span in a sentence) are not
// checked: a code span holds values, templates and party names as often
// as keys, so such a rule could not tell them apart. The generated
// docs/reference/schemas.md is tied to the schemas by
// TestSchemasReferenceNoDrift instead.
//
// ALLOWLIST. lintAllowed lists the few invocations that are wrong on
// purpose, each with its page and reason. An entry matches only on its own
// page, and an entry that matches nothing fails the real-tree test, so the
// list cannot hide a new mistake or outlive its use.
//
// PLANTED TWINS. TestFlagKeyLintPlantedTwins overlays planted pages on the
// real tree and requires each defect to be reported; positive controls
// show that correct invocations, excluded pages, non-invocations and
// non-schema blocks are not.
//
// No test here calls t.Parallel (independent security review #399 INFO-3). The commands run
// are `go build` (shared with the snippet harness) and `cdx help`.

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"
)

// lintExtraPages are pages outside the snippet harness scope that the
// linter reads too, with the reason.
var lintExtraPages = []struct{ page, why string }{
	{"docs/quickstart.md", "the first page a reader follows; its sh blocks are run by quickstart-verify, its flags are linted here"},
}

// lintAllowed are invocations that are wrong on purpose. page is the page,
// invocation the normalized invocation ("cdx" and the words after it,
// single spaces), why the reason.
// No entry today. The one earlier entry, "cdx inspect" in docs/README.md,
// described the index row of a proposed design note; that row now lives in
// docs/internal/README.md, and the rows that named the docker run and dpm
// script options --init and --static-time moved there too.
var lintAllowed = []struct{ page, invocation, why string }{}

// lintOtherFlags are flag-only code spans that are not cdx flags, per
// page, with the reason. Each listed flag must still appear on its page.
var lintOtherFlags = []struct {
	page  string
	flags []string
	why   string
}{
	{"CONTRIBUTING.md", []string{"--flag"}, "the generic word in the rule text of the flag linter itself"},
	{"docs/README.md", []string{"--command-id", "--endpoint"}, "index rows that say these remote-lookup flags are refused"},
	{"docs/README.md", []string{"--ledger-url", "--token-file"}, "the index row of the dpm trace page names these renamed dpm trace flags"},
	{"docs/how-to/release-workflow.md", []string{"--verify-dir"}, "an option of tooling/release-dry-run.sh, not a cdx flag"},
	{"docs/cdx-explain.md", []string{"--command-id", "--endpoint", "-endpoint"}, "the page documents that cdx explain refuses these spellings with exit 4"},
	{"docs/cdx-dry-run.md", []string{"--endpoint"}, "the page documents that cdx dry-run refuses --endpoint with exit 4"},
	{"docs/how-to/explain-an-error.md", []string{"--command-id", "--endpoint"}, "the how-to says cdx explain refuses these remote-lookup flags with exit 4"},
	{"docs/how-to/dry-run-a-step.md", []string{"--endpoint"}, "the how-to says cdx dry-run refuses --endpoint with exit 4"},
	{"docs/cdx-dry-run.md", []string{"-XX"}, "a JVM option of the sandbox (-XX:-UseBASE64Intrinsics)"},
	{"docs/ci-process-hardening.md", []string{"-XX"}, "a JVM option of the sandbox (-XX:-UseBASE64Intrinsics)"},
	{"docs/ci-process-hardening.md", []string{"--out", "-mod", "-skip"}, "options of the spike preparation tool and of go test"},
	{"docs/dpm-trace-interop.md", []string{"--access-token-file", "--ledger-url", "--participant-url", "--submitter", "--token-file"}, "dpm and Daml tool options that the page compares cdx with"},
	{"docs/distribution.md", []string{"-X", "-trimpath"}, "go build and linker options"},
	{"docs/cdx-new.md", []string{"--target"}, "the Daml compiler option set in daml.yaml"},
	{"docs/upstream-watch.md", []string{"--target"}, "the Daml compiler option set in daml.yaml"},
	{"docs/how-to/corpus-cases.md", []string{"--plant-any-party-reader"}, "a corpus-run option of ci.sh (CORPUS_RUNS), not a cdx flag"},
}

// flagSpan matches a code span that is only a flag, and captures the
// flag name.
var flagSpan = regexp.MustCompile(`^\[?(--?[A-Za-z][A-Za-z0-9-]*)`)

// flagName returns the flag name of an invocation word: brackets and
// parentheses of a synopsis removed, cut at "=", "]", "|" or ")".
func flagName(w string) string {
	w = strings.TrimLeft(w, "[(")
	if i := strings.IndexAny(w, "=]|)"); i >= 0 {
		w = w[:i]
	}
	return w
}

// scenarioMarkerKeys are top-level scenario keys that no other YAML file
// of the docs (daml.yaml, the error catalog) has; a YAML mapping with one
// of them is a scenario.
var scenarioMarkerKeys = []string{"dars", "parties", "steps", "invariants"}

// policyMarkerKeys are top-level policy keys that no scenario or report
// has; a JSON object with one of them is a policy file.
var policyMarkerKeys = []string{"tools", "limits", "roots"}

// lintTruth is the ground truth of the linter.
type lintTruth struct {
	commands map[string]string          // every spelling (name or alias) -> command name
	flags    map[string]map[string]bool // command name -> its flag spellings
	allFlags map[string]bool            // the union of every command's flags
	schemas  map[string]map[string]any  // schema file name -> parsed document
}

// tableCommands reads the dispatch table of cmd/cdx/main.go (the
// composite literals of newTable with a name field) and returns each
// command name with its aliases.
func tableCommands(src []byte) (map[string][]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", src, 0)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	var fn *ast.FuncDecl
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == "newTable" {
			fn = fd
		}
	}
	if fn == nil {
		return nil, errors.New("cmd/cdx/main.go: func newTable not found")
	}
	unquote := func(e ast.Expr) (string, bool) {
		bl, ok := e.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(bl.Value)
		return s, err == nil
	}
	ast.Inspect(fn, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		name, found := "", false
		var aliases []string
		for _, el := range cl.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, _ := kv.Key.(*ast.Ident)
			switch {
			case key != nil && key.Name == "name":
				name, found = unquote(kv.Value)
			case key != nil && key.Name == "aliases":
				if al, ok := kv.Value.(*ast.CompositeLit); ok {
					for _, a := range al.Elts {
						if s, ok := unquote(a); ok {
							aliases = append(aliases, s)
						}
					}
				}
			}
		}
		if found {
			out[name] = aliases
		}
		return true
	})
	if len(out) == 0 {
		return nil, errors.New("cmd/cdx/main.go: newTable lists no command")
	}
	return out, nil
}

// newLintTruth builds the ground truth from the CLI model m, the source
// of cmd/cdx/main.go and the schema files.
func newLintTruth(m *cliModel, mainSrc []byte, schemaFiles map[string][]byte) (*lintTruth, error) {
	tr := &lintTruth{commands: map[string]string{}, flags: map[string]map[string]bool{}, allFlags: map[string]bool{}, schemas: map[string]map[string]any{}}
	table, err := tableCommands(mainSrc)
	if err != nil {
		return nil, err
	}
	helpNames := []string{"help"}
	for _, c := range m.commands {
		helpNames = append(helpNames, c.name)
	}
	var tableNames []string
	for n := range table {
		tableNames = append(tableNames, n)
	}
	sort.Strings(helpNames)
	sort.Strings(tableNames)
	if strings.Join(helpNames, " ") != strings.Join(tableNames, " ") {
		return nil, fmt.Errorf("the commands of cdx help (%q) and of the dispatch table in cmd/cdx/main.go (%q) differ", helpNames, tableNames)
	}
	for name, aliases := range table {
		tr.commands[name] = name
		for _, a := range aliases {
			tr.commands[a] = name
		}
		h, ok := m.helps[name]
		if !ok {
			return nil, fmt.Errorf("no help parsed for %s", name)
		}
		fl := map[string]bool{}
		for _, f := range h.flags {
			fl[f.name] = true
			if f.short != "" {
				fl[f.short] = true
			}
		}
		tr.flags[name] = fl
		for f := range fl {
			tr.allFlags[f] = true
		}
	}
	for _, n := range []string{"scenario.v1.json", "report.v1.json", "policy.v1.json"} {
		var doc map[string]any
		if err := json.Unmarshal(schemaFiles[n], &doc); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", schemasDir, n, err)
		}
		tr.schemas[n] = doc
	}
	for _, mk := range []struct {
		schema string
		keys   []string
	}{{"scenario.v1.json", scenarioMarkerKeys}, {"policy.v1.json", policyMarkerKeys}} {
		props, _ := tr.schemas[mk.schema]["properties"].(map[string]any)
		for _, k := range mk.keys {
			if _, ok := props[k]; !ok {
				return nil, fmt.Errorf("marker key %q is not a top-level property of %s/%s", k, schemasDir, mk.schema)
			}
		}
	}
	return tr, nil
}

var (
	lintTruthOnce sync.Once
	lintTruthVal  *lintTruth
	lintTruthErr  error
)

// realLintTruth returns the ground truth of this checkout, built once per
// test process.
func realLintTruth(t *testing.T) *lintTruth {
	t.Helper()
	run := realCLIRunner(t)
	dir := root(t)
	lintTruthOnce.Do(func() {
		m, err := buildCLIModel(run)
		if err != nil {
			lintTruthErr = err
			return
		}
		src, err := os.ReadFile(filepath.Join(dir, "cmd", "cdx", "main.go"))
		if err != nil {
			lintTruthErr = err
			return
		}
		files, err := loadSchemaFiles(dir)
		if err != nil {
			lintTruthErr = err
			return
		}
		lintTruthVal, lintTruthErr = newLintTruth(m, src, files)
	})
	if lintTruthErr != nil {
		t.Fatal(lintTruthErr)
	}
	return lintTruthVal
}

// codeSpans returns the inline code spans of text, outside fenced code
// blocks and HTML comments, with line breaks inside a span turned into
// spaces and one space trimmed from each end, as CommonMark does. Like
// stripInline it pairs backtick runs of equal length within a paragraph.
func codeSpans(file, text string) []string {
	lines := strings.Split(text, "\n")
	hidden := make([]bool, len(lines)+2)
	blocks, problems := parseFences(file, text)
	for _, b := range blocks {
		for i := b.line - 1; i <= b.line+strings.Count(b.body, "\n") && i < len(hidden); i++ {
			hidden[i] = true
		}
	}
	if len(problems) > 0 {
		// An unclosed fence: parseFences found no end, so everything after
		// its opener is code. Find the opener as the last fence-like line
		// not covered by a closed block, and hide from there.
		for i := len(lines) - 1; i >= 0; i-- {
			_, rest := leadingColumns(stripQuoteMarkers(lines[i]))
			if !hidden[i] && (strings.HasPrefix(rest, "```") || strings.HasPrefix(rest, "~~~")) {
				for j := i; j < len(lines); j++ {
					hidden[j] = true
				}
				break
			}
		}
	}
	var paras []string
	var cur strings.Builder
	for i, l := range lines {
		if hidden[i] || strings.TrimSpace(l) == "" {
			if cur.Len() > 0 {
				paras = append(paras, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteString(l + "\n")
	}
	if cur.Len() > 0 {
		paras = append(paras, cur.String())
	}
	var out []string
	for _, p := range paras {
		p = htmlComment.ReplaceAllString(p, " ")
		for i := 0; i < len(p); {
			switch {
			case p[i] == '\\' && i+1 < len(p):
				i += 2
			case p[i] == '`':
				n := runLen(p[i:], '`')
				closeAt := -1
				for j := i + n; j < len(p); {
					if p[j] != '`' {
						j++
						continue
					}
					m := runLen(p[j:], '`')
					if m == n {
						closeAt = j
						break
					}
					j += m
				}
				if closeAt < 0 {
					i += n
					continue
				}
				s := strings.ReplaceAll(p[i+n:closeAt], "\n", " ")
				if len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.TrimSpace(s) != "" {
					s = s[1 : len(s)-1]
				}
				out = append(out, s)
				i = closeAt + n
			default:
				i++
			}
		}
	}
	return out
}

// htmlComment matches an HTML comment, across lines.
var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// shellWords splits a command into words, honouring single and double
// quotes (which are removed) and backslash escapes. It is not a shell: it
// is enough to find the words a reader would type.
func shellWords(s string) []string {
	var out []string
	var cur strings.Builder
	in := false
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			} else {
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			q, in = c, true
		case c == '\\' && i+1 < len(s):
			cur.WriteByte(s[i+1])
			i++
			in = true
		case c == ' ' || c == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteByte(c)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

// shellSeparators split an sh line into commands.
var shellSeparators = regexp.MustCompile(`&&|\|\||\$\(|[|;()` + "`" + `]`)

// envAssign matches an environment assignment before a command.
var envAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// commandWord matches a word that is spelt like a cdx command name.
var commandWord = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// isCdxWord reports whether w names the cdx binary.
func isCdxWord(w string) bool {
	w = strings.TrimSuffix(w, ".exe")
	return w == "cdx" || strings.HasSuffix(w, "/cdx")
}

// invocation returns the words of the cdx invocation that cmd starts
// with ("cdx" first), or nil when cmd does not start with one.
func invocation(cmd string) []string {
	w := shellWords(strings.TrimSpace(cmd))
	for len(w) > 0 && (w[0] == "$" || envAssign.MatchString(w[0]) || w[0] == "sudo" || w[0] == "env" || w[0] == "time" || w[0] == "exec") {
		w = w[1:]
	}
	if len(w) == 0 || !isCdxWord(w[0]) {
		return nil
	}
	w[0] = "cdx"
	return w
}

// invocationProblem checks one invocation against tr and returns "" or
// the problem.
func invocationProblem(tr *lintTruth, words []string) string {
	if len(words) < 2 {
		return ""
	}
	sub := words[1]
	var cmd string
	switch {
	case strings.HasPrefix(sub, "<"):
		cmd = "" // a placeholder: any command
	case strings.HasPrefix(sub, "-") && sub != "-":
		c, ok := tr.commands[sub]
		if !ok {
			return fmt.Sprintf("%s is not a top-level flag of cdx (from the dispatch table: %s)", sub, strings.Join(tr.aliasList(), ", "))
		}
		cmd = c
	case commandWord.MatchString(sub):
		c, ok := tr.commands[sub]
		if !ok {
			return fmt.Sprintf("cdx %s: %q is not a cdx command (cdx help lists: %s)", sub, sub, strings.Join(tr.commandList(), ", "))
		}
		cmd = c
	default:
		return "" // output text, a variable or a path: not an invocation
	}
	for i, w := range words[2:] {
		if w == "--" || strings.HasPrefix(w, "<") || strings.HasPrefix(w, ">") || strings.HasPrefix(w, "2>") || strings.HasPrefix(w, "&>") {
			break
		}
		if cmd == "help" && i == 0 && commandWord.MatchString(w) {
			if c, ok := tr.commands[w]; !ok || c != w {
				return fmt.Sprintf("cdx help %s: %q is not a cdx command", w, w)
			}
			continue
		}
		name := flagName(w)
		if len(name) < 2 || name[0] != '-' || name == "--" {
			continue
		}
		if cmd == "" {
			if !tr.allFlags[name] {
				return fmt.Sprintf("%s is not a flag of any cdx command", name)
			}
			continue
		}
		if !tr.flags[cmd][name] {
			return fmt.Sprintf("cdx %s: %s is not a flag of cdx %s (cdx help %s lists: %s)", cmd, name, cmd, cmd, strings.Join(tr.flagList(cmd), ", "))
		}
	}
	return ""
}

// commandList returns the command names, sorted.
func (tr *lintTruth) commandList() []string {
	var l []string
	for s, c := range tr.commands {
		if s == c {
			l = append(l, s)
		}
	}
	sort.Strings(l)
	return l
}

// aliasList returns the alias spellings, sorted.
func (tr *lintTruth) aliasList() []string {
	var l []string
	for s, c := range tr.commands {
		if s != c {
			l = append(l, s)
		}
	}
	sort.Strings(l)
	return l
}

// flagList returns the flags of cmd, sorted.
func (tr *lintTruth) flagList(cmd string) []string {
	var l []string
	for f := range tr.flags[cmd] {
		l = append(l, f)
	}
	sort.Strings(l)
	return l
}

// shCommands returns the commands of an sh block body: continuation lines
// joined, comment lines dropped, split at the shell separators.
func shCommands(body string) []string {
	joined := strings.ReplaceAll(body, "\\\n", " ")
	var out []string
	for _, l := range strings.Split(joined, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		out = append(out, shellSeparators.Split(l, -1)...)
	}
	return out
}

// lintStats counts what lintProblems checked.
type lintStats struct {
	pages, invocations, flags, bareFlags, yamlChecked, jsonChecked, skipped int
}

// lintProblems applies the linter to the pages in scope under dir, with
// overlay pages (repository-relative path -> text) replacing or adding
// pages for the planted twins. It returns the problems (sorted) and the
// allowlist entries that matched.
func lintProblems(tr *lintTruth, dir string, overlay map[string]string) ([]string, map[int]bool, lintStats, error) {
	problems, used, _, st, err := lintProblemsOther(tr, dir, overlay)
	return problems, used, st, err
}

// lintProblemsOther is lintProblems that also returns which lintOtherFlags
// entries matched, as "<index>\x00<flag>".
func lintProblemsOther(tr *lintTruth, dir string, overlay map[string]string) ([]string, map[int]bool, map[string]bool, lintStats, error) {
	usedOther := map[string]bool{}
	var st lintStats
	pages, err := snippetPages(dir)
	if err != nil {
		return nil, nil, nil, st, err
	}
	for _, e := range lintExtraPages {
		pages = append(pages, e.page)
	}
	for p := range overlay {
		if !contains(pages, p) && !snippetExcludedPath(p) {
			pages = append(pages, p)
		}
		for _, e := range lintExtraPages {
			if p == e.page && !contains(pages, p) {
				pages = append(pages, p)
			}
		}
	}
	sort.Strings(pages)
	used := map[int]bool{}
	var problems []string
	check := func(page string, words []string) {
		st.invocations++
		for _, w := range words {
			if strings.HasPrefix(flagName(w), "-") {
				st.flags++
			}
		}
		norm := strings.Join(words, " ")
		for i, a := range lintAllowed {
			if a.page == page && a.invocation == norm {
				used[i] = true
				return
			}
		}
		if p := invocationProblem(tr, words); p != "" {
			problems = append(problems, fmt.Sprintf("%s: %q: %s", page, norm, p))
		}
	}
	for _, page := range pages {
		st.pages++
		text, ok := overlay[page]
		if !ok {
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(page)))
			if err != nil {
				return nil, nil, nil, st, err
			}
			text = string(b)
		}
		for _, s := range codeSpans(page, text) {
			if w := invocation(s); w != nil {
				check(page, w)
				continue
			}
			m := flagSpan.FindStringSubmatch(s)
			if m == nil {
				continue
			}
			st.bareFlags++
			name := m[1]
			if _, alias := tr.commands[name]; tr.allFlags[name] || alias {
				continue
			}
			other := false
			for i, o := range lintOtherFlags {
				if o.page == page && contains(o.flags, name) {
					usedOther[fmt.Sprintf("%d\x00%s", i, name)] = true
					other = true
				}
			}
			if !other {
				problems = append(problems, fmt.Sprintf("%s: %q: %s is not a flag of any cdx command", page, s, name))
			}
		}
		blocks, _ := parseFences(page, text)
		for _, b := range blocks {
			switch lang(b) {
			case "sh":
				for _, c := range shCommands(b.body) {
					if w := invocation(c); w != nil {
						check(page, w)
					}
				}
			case "yaml":
				ps, checked := yamlKeyProblems(tr, b)
				problems = append(problems, ps...)
				st.yamlChecked += checked
				if checked == 0 {
					st.skipped++
				}
			case "json":
				ps, checked := jsonKeyProblems(tr, b)
				problems = append(problems, ps...)
				st.jsonChecked += checked
				if checked == 0 {
					st.skipped++
				}
			}
		}
	}
	sort.Strings(problems)
	return problems, used, usedOther, st, nil
}

// yamlKeyProblems checks the scenario documents of a yaml block and
// returns the problems and the number of documents checked.
func yamlKeyProblems(tr *lintTruth, b block) ([]string, int) {
	var problems []string
	checked := 0
	dec := yaml.NewDecoder(strings.NewReader(b.body))
	sc := tr.schemas["scenario.v1.json"]
	for {
		var v any
		err := dec.Decode(&v)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, checked // the snippet harness reports syntax errors
		}
		switch d := v.(type) {
		case map[string]any:
			isScenario := false
			for _, k := range scenarioMarkerKeys {
				if _, ok := d[k]; ok {
					isScenario = true
				}
			}
			if isScenario {
				checked++
				for _, p := range schemaKeyProblems(sc, sc, d, "") {
					problems = append(problems, fmt.Sprintf("%s:%d: scenario key %s (schemas/scenario.v1.json)", b.file, b.line, p))
				}
			}
		case []any:
			steps := len(d) > 0
			for _, it := range d {
				m, ok := it.(map[string]any)
				if _, has := m["actAs"]; !ok || !has {
					steps = false
				}
			}
			if steps {
				checked++
				step := map[string]any{"$ref": "#/$defs/step"}
				for i, it := range d {
					for _, p := range schemaKeyProblems(sc, step, it, "steps["+strconv.Itoa(i)+"]") {
						problems = append(problems, fmt.Sprintf("%s:%d: scenario key %s (schemas/scenario.v1.json)", b.file, b.line, p))
					}
				}
			}
		}
	}
	return problems, checked
}

// jsonKeyProblems checks a json block that is a report or a policy file
// and returns the problems and 1 when it was checked.
func jsonKeyProblems(tr *lintTruth, b block) ([]string, int) {
	var d map[string]any
	if json.Unmarshal([]byte(b.body), &d) != nil {
		return nil, 0 // not an object, or a syntax error the snippet harness reports
	}
	name := ""
	rep := tr.schemas["report.v1.json"]
	if c, _ := schemaAt(rep, rep, "schema")["const"].(string); c != "" && d["schema"] == c {
		name = "report.v1.json"
	}
	for _, k := range policyMarkerKeys {
		if _, ok := d[k]; ok && name == "" {
			name = "policy.v1.json"
		}
	}
	if name == "" {
		return nil, 0
	}
	sc := tr.schemas[name]
	var problems []string
	for _, p := range schemaKeyProblems(sc, sc, d, "") {
		problems = append(problems, fmt.Sprintf("%s:%d: key %s (schemas/%s)", b.file, b.line, p, name))
	}
	return problems, 1
}

// schemaAt returns the schema of property key of the object schema node
// (after $ref), or nil.
func schemaAt(rootDoc, node map[string]any, key string) map[string]any {
	node = resolveRef(rootDoc, node)
	props, _ := node["properties"].(map[string]any)
	s, _ := props[key].(map[string]any)
	return s
}

// resolveRef follows "$ref": "#/$defs/<name>" (repeatedly) in rootDoc.
func resolveRef(rootDoc, node map[string]any) map[string]any {
	for i := 0; i < 16 && node != nil; i++ {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node
		}
		name, ok := strings.CutPrefix(ref, "#/$defs/")
		if !ok {
			return nil
		}
		defs, _ := rootDoc["$defs"].(map[string]any)
		node, _ = defs[name].(map[string]any)
	}
	return node
}

// schemaKeyProblems walks value along schema node (in rootDoc) and
// returns one message per mapping key the schema does not allow, as
// "<path>: <key> is not ...".
func schemaKeyProblems(rootDoc, node map[string]any, value any, at string) []string {
	node = resolveRef(rootDoc, node)
	if node == nil {
		return nil
	}
	var out []string
	switch v := value.(type) {
	case map[string]any:
		props, _ := node["properties"].(map[string]any)
		addl := node["additionalProperties"]
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := k
			if at != "" {
				p = at + "." + k
			}
			if s, ok := props[k].(map[string]any); ok {
				out = append(out, schemaKeyProblems(rootDoc, s, v[k], p)...)
				continue
			}
			switch a := addl.(type) {
			case map[string]any:
				out = append(out, schemaKeyProblems(rootDoc, a, v[k], p)...)
			case bool:
				if !a {
					var allowed []string
					for n := range props {
						allowed = append(allowed, n)
					}
					sort.Strings(allowed)
					where := at
					if where == "" {
						where = "the top level"
					}
					out = append(out, fmt.Sprintf("%q is not allowed at %s (allowed: %s)", k, where, strings.Join(allowed, ", ")))
				}
			}
			// No additionalProperties rule (an object schema such as args):
			// free-form, any key.
		}
	case []any:
		if items, ok := node["items"].(map[string]any); ok {
			for i, it := range v {
				out = append(out, schemaKeyProblems(rootDoc, items, it, at+"["+strconv.Itoa(i)+"]")...)
			}
		}
	}
	return out
}

// TestFlagKeyLint applies the linter to this checkout.
func TestFlagKeyLint(t *testing.T) {
	tr := realLintTruth(t)
	problems, used, usedOther, st, err := lintProblemsOther(tr, root(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
	for i, o := range lintOtherFlags {
		for _, f := range o.flags {
			if !usedOther[fmt.Sprintf("%d\x00%s", i, f)] {
				t.Errorf("%s: lintOtherFlags lists %s, but the page no longer has it as a flag-only code span; remove it", o.page, f)
			}
		}
	}
	for i, a := range lintAllowed {
		if !used[i] {
			t.Errorf("%s: lintAllowed lists %q, but the page no longer has it; remove the entry", a.page, a.invocation)
		}
	}
	// Non-vacuous: sizes of the docs when this test was written (25 pages,
	// about 300 invocations, 4 scenario yaml blocks, 1 policy json block).
	if st.pages < 20 || st.invocations < 150 || st.flags < 20 || st.bareFlags < 100 || st.yamlChecked < 4 || st.jsonChecked < 1 || len(tr.commandList()) < 7 {
		t.Errorf("flag and key lint looks vacuous: %+v, commands %q", st, tr.commandList())
	}
	t.Logf("checked %d pages: %d cdx invocations with %d flag words, %d flag-only code spans, %d scenario yaml documents, %d report/policy json blocks; %d other blocks skipped", st.pages, st.invocations, st.flags, st.bareFlags, st.yamlChecked, st.jsonChecked, st.skipped)
}

// TestTableCommandsMatchHelp pins the dispatch-table reader on this
// checkout, so a refactor of newTable that the reader no longer sees is a
// failure and not an empty alias list.
func TestTableCommandsMatchHelp(t *testing.T) {
	tr := realLintTruth(t)
	for _, a := range []string{"--version", "-h", "--help"} {
		if _, ok := tr.commands[a]; !ok {
			t.Errorf("alias %s not read from cmd/cdx/main.go", a)
		}
	}
	m := &cliModel{commands: []cliCommand{{name: "version"}}, helps: map[string]cliCommandHelp{"version": {}, "help": {}}}
	if _, err := newLintTruth(m, []byte("package main\nfunc newTable() { _ = []command{{name: \"version\"}, {name: \"extra\"}, {name: \"help\"}} }\n"), nil); err == nil || !strings.Contains(err.Error(), "differ") {
		t.Errorf("twin: a dispatch table with a command that cdx help does not list was not reported: %v", err)
	}
}

// TestFlagKeyLintPlantedTwins plants one defect at a time on top of the
// real tree and requires lintProblems to report it; the controls must
// report nothing.
func TestFlagKeyLintPlantedTwins(t *testing.T) {
	tr := realLintTruth(t)
	dir := root(t)
	page := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	cookbook, scen, mcp, quick := page("docs/cookbook.md"), page("docs/scenario-format.md"), page("docs/mcp.md"), page("docs/quickstart.md")
	replace := func(t *testing.T, s, old, new string) string {
		t.Helper()
		if strings.Count(s, old) != 1 {
			t.Fatalf("want one %q to replace, found %d", old, strings.Count(s, old))
		}
		return strings.Replace(s, old, new, 1)
	}
	for _, tc := range []struct {
		name    string
		overlay func(t *testing.T) map[string]string
		want    string // substring of the one expected problem; "" means none
	}{
		{"no plant", func(t *testing.T) map[string]string { return nil }, ""},
		{"unknown flag in an sh block", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\n```sh illustrative\ncdx test scenario.yaml --no-such-flag\n```\n"}
		}, "--no-such-flag is not a flag of cdx test"},
		{"unknown flag with a value in a code span", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nRun `./cdx version --no-such-flag=json`.\n"}
		}, "--no-such-flag is not a flag of cdx version"},
		{"flag of another command", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nRun `cdx matrix s.yaml --report r.json`.\n"}
		}, "--report is not a flag of cdx matrix"},
		{"unknown command in a code span", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nRun `cdx no-such-cmd`.\n"}
		}, "\"no-such-cmd\" is not a cdx command"},
		{"unknown command after && in an sh block", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\n```sh illustrative\ncd x && CDX_X=1 ./cdx no-such-cmd \\\n  --report r.json\n```\n"}
		}, "\"no-such-cmd\" is not a cdx command"},
		{"unknown top-level flag", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nRun `cdx --no-such-flag`.\n"}
		}, "--no-such-flag is not a top-level flag of cdx"},
		{"help for an unknown command", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nRun `cdx help no-such-cmd`.\n"}
		}, "cdx help no-such-cmd"},
		{"placeholder command with an unknown flag", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nRun `cdx <command> --no-such-flag`.\n"}
		}, "--no-such-flag is not a flag of any cdx command"},
		{"allowlisted invocation on another page", func(t *testing.T) map[string]string {
			return map[string]string{"docs/mcp.md": mcp + "\nRun `cdx inspect`.\n"}
		}, "\"inspect\" is not a cdx command"},
		{"unknown flag on docs/quickstart.md", func(t *testing.T) map[string]string {
			return map[string]string{"docs/quickstart.md": quick + "\n```sh\n./cdx version --no-such-flag\n```\n"}
		}, "--no-such-flag is not a flag of cdx version"},
		{"unknown flag on a new page in a new directory", func(t *testing.T) map[string]string {
			return map[string]string{"docs/tutorials/planted.md": "# Planted\n\nRun `cdx new --no-such-flag`.\n"}
		}, "--no-such-flag is not a flag of cdx new"},
		{"misspelt flag in a synopsis bracket", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\n`cdx matrix [--derivd] SCENARIO`\n"}
		}, "--derivd is not a flag of cdx matrix"},
		{"flag-only code span that is no cdx flag", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nUse `--no-such-flag json` for that.\n"}
		}, "--no-such-flag is not a flag of any cdx command"},
		{"other-tool flag on a page that does not list it", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nUse `--ledger-url` for that.\n"}
		}, "--ledger-url is not a flag of any cdx command"},
		{"control: flag-only code spans that are cdx flags", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\nUse `--derived`, `--format json`, `-h` or `--version`.\n"}
		}, ""},
		{"unknown top-level scenario key", func(t *testing.T) map[string]string {
			return map[string]string{"docs/scenario-format.md": replace(t, scen, "steps:\n  - id: issue\n", "retries: 3\nsteps:\n  - id: issue\n")}
		}, "\"retries\" is not allowed at the top level"},
		{"unknown step key", func(t *testing.T) map[string]string {
			return map[string]string{"docs/scenario-format.md": replace(t, scen, "  - id: charlie-steals\n", "  - id: charlie-steals\n    timeout: 5\n")}
		}, "\"timeout\" is not allowed at steps[1]"},
		{"misspelt expect key", func(t *testing.T) map[string]string {
			return map[string]string{"docs/scenario-format.md": replace(t, scen, "      visible: { Alice: [Iou:Iou] }\n", "      visibl: { Alice: [Iou:Iou] }\n")}
		}, "\"visibl\" is not allowed at steps[0].expect"},
		{"unknown invariant key", func(t *testing.T) map[string]string {
			return map[string]string{"docs/scenario-format.md": replace(t, scen, "  - never: { party: Charlie, sees: \"Iou:Iou\" }\n", "  - never: { party: Charlie, sees: \"Iou:Iou\", ever: true }\n")}
		}, "\"ever\" is not allowed at invariants[0].never"},
		{"unknown key in a list of steps", func(t *testing.T) map[string]string {
			return map[string]string{"docs/scenario-format.md": scen + "\n```yaml\n- id: planted\n  actAs: [Alice]\n  discloze: []\n```\n"}
		}, "\"discloze\" is not allowed at steps[0]"},
		{"unknown report key", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\n```json\n{\"schema\": \"cdx.report.v1\", \"planted\": 1}\n```\n"}
		}, "\"planted\" is not allowed at the top level"},
		{"unknown policy limit", func(t *testing.T) map[string]string {
			return map[string]string{"docs/mcp.md": mcp + "\n```json\n{\"version\": 1, \"limits\": {\"noSuchLimit\": 1}}\n```\n"}
		}, "\"noSuchLimit\" is not allowed at limits"},
		// Positive controls.
		{"control: valid invocations", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\n```sh illustrative\n$ CDX_X=1 ./cdx dry-run --step s1 --expect-success --format=json\ncdx --version && cdx -h | head\ncdx help test\n```\n\n`cdx test s.yaml --report r.json --golden g.json` `cdx <command> --help` `cdx explain - < error.log`\n"}
		}, ""},
		{"control: not invocations", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\n`cdx mcp: invalid flag or argument` `cdx 0.0.0-dev (sdk pin)` `go build -o cdx ./cmd/cdx` `x; cdx nope`\n\n```text\n$ cdx nope --nope\n```\n"}
		}, ""},
		{"control: excluded design page", func(t *testing.T) map[string]string {
			return map[string]string{"docs/internal/design/planted.md": "# Planted\n\n`cdx no-such-cmd --no-such-flag`\n"}
		}, ""},
		{"control: non-schema yaml and json", func(t *testing.T) map[string]string {
			return map[string]string{"docs/cookbook.md": cookbook + "\n```yaml\nsdk-version: 3.7.4\nname: x\nplanted: 1\n```\n\n```json\n{\"mcpServers\": {\"planted\": {}}}\n```\n"}
		}, ""},
		{"control: free-form args", func(t *testing.T) map[string]string {
			return map[string]string{"docs/scenario-format.md": scen + "\n```yaml\nsteps:\n  - id: a\n    actAs: [A]\n    create: { template: \"M:T\", args: { anything: 1 } }\n```\n"}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems, _, _, err := lintProblems(tr, dir, tc.overlay(t))
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(problems) != 0 {
					t.Errorf("control reported %q", problems)
				}
				return
			}
			if len(problems) != 1 || !strings.Contains(problems[0], tc.want) {
				t.Errorf("planted defect not reported as exactly one problem with %q: %q", tc.want, problems)
			}
		})
	}
}
