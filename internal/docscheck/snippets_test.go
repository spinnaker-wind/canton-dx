// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Widened documentation snippet harness (milestone M5, slice M5-S4,
// criterion M5-X2 of ADR 0011: "The snippet harness covers every
// user-facing page; each `sh` fence is run or tagged `illustrative`;
// outputs printed next to run blocks match").
//
// WHAT IS A USER-FACING PAGE. Every Markdown file of the repository (any
// letter case of .md or .markdown, see isMarkdown) is in scope unless its
// path starts with one of the prefixes in snippetExcluded, each of which
// carries its reason. The scope is computed by walking the tree, not from
// a list of pages, so a new page (a SECURITY.md at the root, a new
// docs/tutorials/ directory, a new examples/<name>/README.md) is checked
// the moment it is added: the scope fails closed.
//
// THE RULES, for every fenced code block (``` or ~~~, at any indentation,
// in a block quote too; see parseFences) on an in-scope page:
//
//  1. The fence is closed. An unclosed fence would hide the rest of the
//     page from every other rule.
//  2. The fence has a language, the first word of its info string, and the
//     language is one of snippetLanguages. An unlabelled fence could hide a
//     command, and a new language must get an explicit rule here first.
//     Shell spellings other than `sh` (bash, console, shell, zsh, ...) are
//     refused with a hint to write `sh`, so one rule covers every command.
//  3. `sh`: the block is run by a harness test of this package (it holds
//     an anchor listed in snippetRuns for its page) or it is tagged
//     illustrative, never both. The tag is the word `illustrative` in the
//     info string after the language (`sh illustrative`), or a first
//     non-blank body line that starts with "# illustrative". The word
//     anywhere else in the body is not a tag.
//  4. `json`: the body is exactly one valid JSON value.
//  5. `yaml`: every document of the body decodes with the YAML library cdx
//     itself uses (go.yaml.in/yaml/v3), including its duplicate-key check.
//  6. `go`: the body parses as a Go file and is gofmt-formatted.
//  7. `text`: no syntax rule. Text blocks that show the output of a command
//     are compared with the real output by TestCdxCommandBlocks.
//
// Rules 4-6 apply whether or not the block is tagged illustrative: the tag
// says "not executed", not "not checked".
//
// THE RUN REGISTRY. snippetRuns lists, per page, an anchor (a substring of
// the block) for every `sh` block that a test runs, and the exact body of
// that block. Each anchor must match exactly one `sh` block of its page, so
// a renamed command or a copied block is reported instead of silently
// changing which block counts as run. The block found by the anchor must
// then hold exactly the registered body (compared after normBody), so a
// command line added to, removed from or changed in a run block is
// reported too, and ranBlock refuses to hand such a block to the test that
// would run it (independent security review #402 LOW-1: with an anchor alone, an extra line
// in a block that a test runs through bash was executed unchecked). The tests that run blocks fetch them with ranBlock, which refuses an
// anchor that is not in the registry and records the anchor as used;
// TestMain then fails the package if a full run (no -run or -skip filter)
// left a registered anchor unused, so the registry cannot claim that a
// block is run when no test runs it. A run that a test has to skip (for
// example, not a git checkout) is printed as SKIPPED, never counted as run.
//
// docs/quickstart.md is excluded because tooling/quickstart-run.sh, called
// by .github/workflows/quickstart-verify.yml, runs its `sh` blocks as
// written in a clean ubuntu:24.04 container (M5 slice plan: "Quickstart
// fences stay under quickstart-verify"). TestQuickstartOwnedByQuickstartVerify
// checks that this ownership still holds, so the exclusion cannot outlive
// the workflow that justifies it.
//
// PLANTED TWINS. TestSnippetPlantedTwins copies the in-scope pages to a
// temporary directory, plants one defect at a time and requires
// snippetProblems to report it; positive controls show that excluded
// pages and correct blocks are not reported. TestCdxOutputPlantedTwins (in
// docscheck_test.go) plants a wrong expected output next to a run block and
// requires the output comparison to fail. TestDistributionVersionStampPlantedTwin
// plants a misspelt link-time variable and requires the stamp check to
// catch it.
//
// No test in this package calls t.Parallel: the MCP reference test swaps
// os.Stdin and os.Stdout while it runs (independent security review #399 INFO-3). Nothing
// here needs a sandbox, a ledger, a network or kernel confinement: the
// commands run are `go build`, `cdx version`, `cdx help`, `cdx explain`,
// an unknown command, and `bash` with `sed` and `git check-ignore`.

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"
)

// snippetExcluded are the path prefixes (repository-relative, slash
// separated) whose Markdown files are not user-facing pages, with the
// reason. A prefix that ends in "/" is a directory; one that does not is a
// single file.
var snippetExcluded = []struct{ prefix, why string }{
	{"docs/internal/", "internal architecture decision records, design notes and spike reports"},
	{"docs/installation.md", "run as written by quickstart-verify (tooling/quickstart-run.sh)"},
	{"docs/quickstart.md", "run as written by quickstart-verify (tooling/quickstart-run.sh)"},
	{"corpus/", "notes and golden descriptions of the test corpus cases"},
	{"internal/", "package notes and test data for maintainers"},
	{"cmd/", "test data notes for maintainers"},
	{"tooling/", "notes on CI tooling for maintainers"},
}

// snippetExcludedPath reports whether rel is outside the harness.
func snippetExcludedPath(rel string) bool {
	for _, e := range snippetExcluded {
		if rel == e.prefix || (strings.HasSuffix(e.prefix, "/") && strings.HasPrefix(rel, e.prefix)) {
			return true
		}
	}
	return false
}

// snippetLanguages are the fence languages allowed on a user-facing page,
// each with the rule that applies to it (see the file comment).
var snippetLanguages = map[string]string{
	"sh":   "run by a harness test or tagged illustrative",
	"text": "no syntax rule; outputs are compared by TestCdxCommandBlocks",
	"json": "must be exactly one valid JSON value",
	"yaml": "must decode with go.yaml.in/yaml/v3",
	"go":   "must parse as a Go file and be gofmt-formatted",
}

// shellAliases are other names of a shell language. They are refused, with
// a hint to write sh, so that one rule covers every command block.
var shellAliases = map[string]bool{
	"bash": true, "shell": true, "console": true, "zsh": true, "fish": true, "ksh": true,
	"shell-session": true, "sh-session": true, "shellsession": true, "terminal": true,
	"ps1": true, "powershell": true, "pwsh": true, "bat": true, "batch": true, "cmd": true,
}

// snippetRun is one entry of the run registry: a page, an anchor (a
// substring of exactly one sh block of that page) and the exact body of
// that block, which a test runs.
type snippetRun struct {
	file   string // repository-relative page
	anchor string // substring of the sh block; the key that tests pass to ranBlock
	test   string // the test that runs it, named in failure messages
	body   string // the whole body of the block, compared with normBody; see runBodyProblem
}

// The registered bodies of the run blocks that more than one registry
// entry names (one block, several anchors), or that are long. Every other
// entry writes its one-line body in place. A body is the text between the
// fences, with the opener's indentation removed (as parseFences returns
// it).
const (
	// buildVersionBody is the build-and-version block of docs/distribution.md.
	// (The root README.md no longer prints it; docs/installation.md does, and
	// quickstart-verify runs that page.)
	buildVersionBody = "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx\nexport PATH=\"$PWD:$PATH\"\ncdx version\n"
	// stampBody is the version-stamp build of docs/distribution.md.
	stampBody = "CGO_ENABLED=0 go build -trimpath \\\n" +
		"  -ldflags \"-s -w -X github.com/spinnaker-wind/canton-dx/internal/version.Version=0.0.0-test\" \\\n" +
		"  -o cdx ./cmd/cdx\n"
	// corpusNameBody is the name-check loop of docs/how-to/corpus-cases.md.
	corpusNameBody = "for d in corpus/*/; do n=$(basename \"$d\"); w=$(sed -n 's/^name: *//p' \"$d/daml.yaml\"); " +
		"[ \"$n\" = \"$w\" ] && echo \"ok $n\" || echo \"MISMATCH $n $w\"; done\n"
	// corpusIgnoreBody is the git check-ignore step of
	// docs/how-to/corpus-cases.md.
	corpusIgnoreBody = "git check-ignore -v corpus/$CASE/.daml/dist/$CASE-0.0.1.dar\n"
)

// snippetRuns is the run registry. Keep it in step with the tests: an
// entry that no test uses fails TestMain, and ranBlock refuses an anchor
// that is not listed here.
var snippetRuns = []snippetRun{
	{"docs/distribution.md", "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx", "TestBuildBlocks", buildVersionBody},
	{"docs/distribution.md", "internal/version.Version=0.0.0-test", "TestDistributionVersionStamp", stampBody},
	{"docs/how-to/corpus-cases.md", "sed -n 's/^name: *//p'", "TestCorpusCaseHowTo", corpusNameBody},
	{"docs/how-to/corpus-cases.md", "git check-ignore -v", "TestCorpusCaseHowTo", corpusIgnoreBody},
	{"docs/how-to/new-project.md", "cdx new demo-notes", "TestHowToRunBlocks", howToRuns[0].body},
	{"docs/how-to/explain-an-error.md", "cdx explain CONTRACT_NOT_FOUND\n", "TestHowToRunBlocks", howToRuns[1].body},
	{"docs/how-to/explain-an-error.md", "cdx explain - < cmd/cdx/testdata/explain/CONTRACT_NOT_FOUND.txt", "TestHowToRunBlocks", howToRuns[2].body},
	{"docs/how-to/explain-an-error.md", "cdx explain NOT_A_REAL_CODE", "TestHowToRunBlocks", howToRuns[3].body},
}

// registeredRun returns the entry of snippetRuns for file and anchor.
func registeredRun(file, anchor string) (snippetRun, bool) {
	for _, r := range snippetRuns {
		if r.file == file && r.anchor == anchor {
			return r, true
		}
	}
	return snippetRun{}, false
}

// registered reports whether file and anchor are an entry of snippetRuns.
func registered(file, anchor string) bool {
	_, ok := registeredRun(file, anchor)
	return ok
}

// normBody returns body in the form that run-block bodies are compared
// in: trailing spaces and tabs removed from every line, blank lines at the
// start and at the end dropped, and every remaining line ended by "\n".
// Nothing else is normalized: indentation inside the block, inner blank
// lines and every character of every command stay significant.
func normBody(body string) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// runBodyProblem returns "" when the body of b, the block that the anchor
// of r found, is exactly r.body (after normBody), and otherwise a message
// that names the first line that differs. It closes independent security review #402 LOW-1:
// matching by anchor alone let an extra or changed command line inside a
// run block go unreported, and for the blocks that a test runs through
// bash, the extra line was executed.
func runBodyProblem(b block, r snippetRun) string {
	got, want := normBody(b.body), normBody(r.body)
	if got == want {
		return ""
	}
	gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
	i := 0
	for i < len(gl) && i < len(wl) && gl[i] == wl[i] {
		i++
	}
	at := func(l []string) string {
		if i < len(l) && (i != len(l)-1 || l[i] != "") {
			return fmt.Sprintf("%q", l[i])
		}
		return "nothing (the block ends)"
	}
	return fmt.Sprintf("the sh block with %q (run by %s) is not exactly its registered body: body line %d is %s, snippetRuns registers %s; a run block may hold only the registered lines, so update the block or the registry (and the test that runs it) together",
		r.anchor, r.test, i+1, at(gl), at(wl))
}

// runUse records, for each registry entry (see runKey), whether a test ran
// it ("ran") or skipped it (the skip reason). It is written by ranBlock and
// skipRun and read by TestMain after all tests have run.
var (
	runUseMu sync.Mutex
	runUse   = map[string]string{}
)

// runKey is the runUse key of a registry entry.
func runKey(file, anchor string) string { return file + "\x00" + anchor }

// ranBlock returns the one sh block of file that holds anchor, for a test
// that runs it. It fails the test if the anchor is not registered in
// snippetRuns, the block is not exactly its registered body (see
// runBodyProblem; checked before the caller can run it) or the block is
// tagged illustrative, and records the entry as run.
func ranBlock(t *testing.T, file, anchor string) block {
	t.Helper()
	r, ok := registeredRun(file, anchor)
	if !ok {
		t.Fatalf("%s: the sh block with %q is run by a test but is not listed in snippetRuns", file, anchor)
	}
	b := find(t, file, "sh", anchor)
	// Refuse a block that is not exactly its registered body before the
	// caller runs it, so an added line is never executed (#402 LOW-1).
	if p := runBodyProblem(b, r); p != "" {
		t.Fatalf("%s:%d: %s", file, b.line, p)
	}
	verified(t, b)
	runUseMu.Lock()
	runUse[runKey(file, anchor)] = "ran"
	runUseMu.Unlock()
	return b
}

// skipRun records that the test for the registered block of file with
// anchor cannot run it here, and skips the test. TestMain prints a skipped
// run as SKIPPED; it is never counted as run.
func skipRun(t *testing.T, file, anchor, reason string) {
	t.Helper()
	if !registered(file, anchor) {
		t.Fatalf("%s: %q is not listed in snippetRuns", file, anchor)
	}
	runUseMu.Lock()
	if runUse[runKey(file, anchor)] != "ran" {
		runUse[runKey(file, anchor)] = reason
	}
	runUseMu.Unlock()
	t.Skip(reason)
}

// unusedRuns sorts the entries of runs that use does not mark as run into
// unused (no test touched it: a failure) and skipped (a test skipped it:
// printed, not a failure).
func unusedRuns(runs []snippetRun, use map[string]string) (unused, skipped []string) {
	for _, r := range runs {
		switch u := use[runKey(r.file, r.anchor)]; u {
		case "ran":
		case "":
			unused = append(unused, fmt.Sprintf("%s: snippetRuns lists the sh block with %q (run by %s), but no test ran it", r.file, r.anchor, r.test))
		default:
			skipped = append(skipped, fmt.Sprintf("%s: the sh block with %q was SKIPPED by %s: %s", r.file, r.anchor, r.test, u))
		}
	}
	return unused, skipped
}

// TestMain runs the tests and then, on a full run (no -run or -skip
// filter), fails the package if a registered run was never used.
func TestMain(m *testing.M) {
	code := m.Run()
	filtered := false
	for _, name := range []string{"test.run", "test.skip"} {
		if f := flag.Lookup(name); f != nil && f.Value.String() != "" {
			filtered = true
		}
	}
	if code == 0 && !filtered {
		runUseMu.Lock()
		unused, skipped := unusedRuns(snippetRuns, runUse)
		runUseMu.Unlock()
		for _, s := range skipped {
			fmt.Println("docscheck:", s)
		}
		for _, u := range unused {
			fmt.Println("docscheck: FAIL:", u)
		}
		if len(unused) > 0 {
			code = 1
		}
	}
	os.Exit(code)
}

// parseFences returns the fenced code blocks of text, the contents of the
// page file, and one problem per fence that is never closed. blocks (in
// docscheck_test.go) uses it too, so the tests that run blocks and the
// rules that check them see the same blocks.
//
// A fence opens at a line that starts, after any indentation (and after
// block quote markers, see stripQuoteMarkers), with three or more
// backticks or tildes; a backtick fence may not have a backtick in its
// info string. It closes at a line of the same character, at least as
// long, with nothing else on it, indented by at most three columns more
// than the opener. The body keeps the lines in between with the opener's
// own indentation (and, for a fence in a block quote, the quote markers)
// removed, so a fence inside a list item has the same body as one at the
// margin.
func parseFences(file, text string) ([]block, []string) {
	var out []block
	var problems []string
	var cur *block
	var fch byte    // fence character of the open block
	flen := 0       // length of the opening run
	fcol := 0       // indentation of the opener, in columns
	prefix := ""    // indentation text of the opener, removed from body lines
	quoted := false // the opener was inside a block quote
	for i, l := range strings.Split(text, "\n") {
		if cur == nil {
			src, q := l, false
			if s := stripQuoteMarkers(l); s != l {
				src, q = s, true
			}
			col, rest := leadingColumns(src)
			if len(rest) >= 3 && (rest[0] == '`' || rest[0] == '~') {
				n := runLen(rest, rest[0])
				if n >= 3 && (rest[0] != '`' || !strings.Contains(rest[n:], "`")) {
					cur = &block{file: file, line: i + 1, info: strings.TrimSpace(rest[n:])}
					fch, flen, fcol, quoted = rest[0], n, col, q
					prefix = src[:len(src)-len(rest)]
				}
			}
			continue
		}
		src := l
		if quoted {
			src = stripQuoteMarkers(l)
		}
		col, rest := leadingColumns(src)
		if col <= fcol+3 && len(rest) >= flen && rest[0] == fch {
			if n := runLen(rest, fch); n >= flen && strings.TrimSpace(rest[n:]) == "" {
				out = append(out, *cur)
				cur = nil
				continue
			}
		}
		cur.body += strings.TrimPrefix(src, prefix) + "\n"
	}
	if cur != nil {
		problems = append(problems, fmt.Sprintf("%s:%d: this fence is never closed, so it hides the rest of the page", file, cur.line))
	}
	return out, problems
}

// lang returns the language of b: the first word of its info string.
func lang(b block) string {
	if f := strings.Fields(b.info); len(f) > 0 {
		return f[0]
	}
	return ""
}

// taggedIllustrative reports whether b carries the illustrative tag: the
// word "illustrative" in its info string after the language, or a first
// non-blank body line that starts with "# illustrative".
func taggedIllustrative(b block) bool {
	f := strings.Fields(b.info)
	for i, w := range f {
		if i > 0 && w == "illustrative" {
			return true
		}
	}
	for _, l := range strings.Split(b.body, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		return strings.HasPrefix(strings.TrimSpace(l), "# illustrative")
	}
	return false
}

// snippetPages returns the in-scope Markdown pages under dir, a directory
// laid out like the repository root, as sorted slash paths relative to
// dir. Directories whose name starts with "." and node_modules are not
// entered.
func snippetPages(dir string) ([]string, error) {
	var pages []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !isMarkdown(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !snippetExcludedPath(rel) {
			pages = append(pages, rel)
		}
		return nil
	})
	sort.Strings(pages)
	return pages, err
}

// snippetProblems applies the rules of this file to every in-scope page
// under dir and to the registry runs, and returns one message per problem,
// sorted.
func snippetProblems(dir string, runs []snippetRun) ([]string, error) {
	pages, err := snippetPages(dir)
	if err != nil {
		return nil, err
	}
	inScope := map[string]bool{}
	var problems []string
	shBlocks := map[string][]block{}
	for _, page := range pages {
		inScope[page] = true
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(page)))
		if err != nil {
			return nil, err
		}
		bs, ps := parseFences(page, string(data))
		problems = append(problems, ps...)
		for _, b := range bs {
			l := lang(b)
			switch {
			case l == "":
				problems = append(problems, fmt.Sprintf("%s:%d: fence has no language; label it (one of %s)", b.file, b.line, languageList()))
				continue
			case shellAliases[strings.ToLower(l)]:
				problems = append(problems, fmt.Sprintf("%s:%d: fence language %q: write sh, so the run-or-tag rule applies", b.file, b.line, l))
				continue
			case snippetLanguages[l] == "":
				problems = append(problems, fmt.Sprintf("%s:%d: fence language %q has no rule in this harness (allowed: %s)", b.file, b.line, l, languageList()))
				continue
			}
			if msg := syntaxProblem(b); msg != "" {
				problems = append(problems, fmt.Sprintf("%s:%d: %s", b.file, b.line, msg))
			}
			if l == "sh" {
				shBlocks[page] = append(shBlocks[page], b)
			}
		}
	}

	// The registry: every anchor names exactly one sh block of an in-scope
	// page.
	for _, r := range runs {
		if !inScope[r.file] {
			problems = append(problems, fmt.Sprintf("%s: snippetRuns names a page that is not in the harness scope", r.file))
			continue
		}
		n := 0
		for _, b := range shBlocks[r.file] {
			if strings.Contains(b.body, r.anchor) {
				n++
			}
		}
		if n != 1 {
			problems = append(problems, fmt.Sprintf("%s: the snippetRuns anchor %q matches %d sh blocks, want exactly 1", r.file, r.anchor, n))
			continue
		}
		for _, b := range shBlocks[r.file] {
			if strings.Contains(b.body, r.anchor) {
				if p := runBodyProblem(b, r); p != "" {
					problems = append(problems, fmt.Sprintf("%s:%d: %s", b.file, b.line, p))
				}
			}
		}
	}

	// Run or tagged, never both.
	for _, page := range pages {
		for _, b := range shBlocks[page] {
			isRun := false
			for _, r := range runs {
				isRun = isRun || (r.file == page && strings.Contains(b.body, r.anchor))
			}
			tagged := taggedIllustrative(b)
			switch {
			case isRun && tagged:
				problems = append(problems, fmt.Sprintf("%s:%d: sh block is run by a harness test but is tagged illustrative", b.file, b.line))
			case !isRun && !tagged:
				problems = append(problems, fmt.Sprintf("%s:%d: sh block is neither run by a harness test (snippetRuns) nor tagged illustrative:\n%s", b.file, b.line, b.body))
			}
		}
	}
	sort.Strings(problems)
	return problems, nil
}

// languageList returns the allowed languages, sorted, for messages.
func languageList() string {
	var l []string
	for k := range snippetLanguages {
		l = append(l, k)
	}
	sort.Strings(l)
	return strings.Join(l, ", ")
}

// syntaxProblem applies the syntax rule of b's language and returns "" or
// a message.
func syntaxProblem(b block) string {
	switch lang(b) {
	case "json":
		var v any
		dec := json.NewDecoder(strings.NewReader(b.body))
		if err := dec.Decode(&v); err != nil {
			return "json block does not parse: " + err.Error()
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return "json block holds more than one JSON value"
		}
	case "yaml":
		dec := yaml.NewDecoder(strings.NewReader(b.body))
		for {
			var v any
			err := dec.Decode(&v)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return "yaml block does not parse: " + err.Error()
			}
		}
	case "go":
		if _, err := parser.ParseFile(token.NewFileSet(), b.file, b.body, parser.ParseComments|parser.AllErrors); err != nil {
			return "go block does not parse: " + err.Error()
		}
		formatted, err := format.Source([]byte(b.body))
		if err != nil {
			return "go block does not format: " + err.Error()
		}
		if !bytes.Equal(formatted, []byte(b.body)) {
			return "go block is not gofmt-formatted"
		}
	}
	return ""
}

// TestSnippetsRunOrTagged applies the harness rules to this checkout.
func TestSnippetsRunOrTagged(t *testing.T) {
	problems, err := snippetProblems(root(t), snippetRuns)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
	// Non-vacuous: the scope must hold the pages this harness was widened
	// to, and enough of them.
	pages, err := snippetPages(root(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"README.md", "CONTRIBUTING.md", "docs/cookbook.md", "docs/distribution.md", "docs/mcp.md", "docs/reference/cli.md", "examples/vault-starter-privacy/README.md"} {
		if !contains(pages, want) {
			t.Errorf("%s is not in the snippet harness scope", want)
		}
	}
	if len(pages) < 20 {
		t.Errorf("the snippet harness scope has %d pages, want at least 20: %q", len(pages), pages)
	}
}

// contains reports whether list holds s.
func contains(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

// TestUnusedRuns pins unusedRuns: an entry no test touched fails, a
// skipped entry is reported as SKIPPED and does not fail, a run entry is
// silent.
func TestUnusedRuns(t *testing.T) {
	runs := []snippetRun{{"a.md", "x", "T1", "x\n"}, {"a.md", "y", "T2", "y\n"}, {"b.md", "z", "T3", "z\n"}}
	use := map[string]string{runKey("a.md", "x"): "ran", runKey("b.md", "z"): "git not found"}
	unused, skipped := unusedRuns(runs, use)
	if len(unused) != 1 || !strings.Contains(unused[0], `"y"`) {
		t.Errorf("unused = %q, want the one entry for y", unused)
	}
	if len(skipped) != 1 || !strings.Contains(skipped[0], "SKIPPED") || !strings.Contains(skipped[0], "git not found") {
		t.Errorf("skipped = %q, want the one SKIPPED entry for z", skipped)
	}
}

// TestParseFences pins the fence parser that the rules and the run tests
// share.
func TestParseFences(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       []string // "info|body" per block
		problem    bool
	}{
		{"backtick", "```sh\necho a\n```\n", []string{"sh|echo a\n"}, false},
		{"tilde", "~~~text\nx\n~~~\n", []string{"text|x\n"}, false},
		{"indented in a list item", "1. step\n\n   ```sh\n   echo a\n   ```\n", []string{"sh|echo a\n"}, false},
		{"deeper indentation", "      ```sh\n      echo a\n      ```\n", []string{"sh|echo a\n"}, false},
		{"block quote", "> ```sh\n> echo a\n> ```\n", []string{"sh|echo a\n"}, false},
		{"longer closer", "```sh\necho a\n`````\n", []string{"sh|echo a\n"}, false},
		{"shorter run does not close", "````sh\n```\n````\n", []string{"sh|```\n"}, false},
		{"closer with text does not close", "```sh\n``` x\n```\n", []string{"sh|``` x\n"}, false},
		{"other character does not close", "```sh\n~~~\n```\n", []string{"sh|~~~\n"}, false},
		{"backtick in a backtick info string is not a fence", "```a`b\n", nil, false},
		{"unclosed", "```sh\necho a\n", nil, true},
		{"empty info", "```\nx\n```\n", []string{"|x\n"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bs, ps := parseFences("f.md", tc.text)
			var got []string
			for _, b := range bs {
				got = append(got, b.info+"|"+b.body)
			}
			if strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") || (len(ps) > 0) != tc.problem {
				t.Errorf("parseFences = %q, problems %q; want %q, problem %v", got, ps, tc.want, tc.problem)
			}
		})
	}
}

// TestTaggedIllustrative pins what counts as the illustrative tag.
func TestTaggedIllustrative(t *testing.T) {
	for _, tc := range []struct {
		info, body string
		want       bool
	}{
		{"sh illustrative", "echo a\n", true},
		{"sh", "# illustrative: needs a sandbox\necho a\n", true},
		{"sh", "\n  # illustrative\necho a\n", true},
		{"sh", "echo a\n# illustrative\n", false},
		{"sh", "echo illustrative\n", false},
		{"sh", "#illustrative\necho a\n", false},
		{"illustrative", "echo a\n", false},
		{"sh notillustrative", "echo a\n", false},
		{"sh", "", false},
	} {
		if got := taggedIllustrative(block{info: tc.info, body: tc.body}); got != tc.want {
			t.Errorf("taggedIllustrative(info %q, body %q) = %v, want %v", tc.info, tc.body, got, tc.want)
		}
	}
}

// snippetCopy copies the in-scope pages to a temporary directory laid out
// like the repository root (README.md, CONTRIBUTING.md, docs/ and
// examples/) and returns it.
func snippetCopy(t *testing.T) string {
	t.Helper()
	src := root(t)
	dir := t.TempDir()
	for _, d := range []string{"docs", "examples"} {
		copyTree(t, filepath.Join(src, d), filepath.Join(dir, d))
	}
	for _, f := range []string{"README.md", "CONTRIBUTING.md"} {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, f), string(b))
	}
	return dir
}

// plantFile writes content to rel under dir, creating its directory.
func plantFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, content)
}

// plantAppend appends content to rel under dir.
func plantAppend(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, string(b)+content)
}

// plantReplace replaces the one occurrence of old in rel under dir, and
// fails the test unless there is exactly one.
func plantReplace(t *testing.T, dir, rel, old, new string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), old); n != 1 {
		t.Fatalf("%s: want one %q to replace, found %d", rel, old, n)
	}
	writeFile(t, p, strings.Replace(string(b), old, new, 1))
}

// TestSnippetPlantedTwins plants one defect at a time in a copy of the
// in-scope pages and requires snippetProblems to report it. The unplanted
// copy and the positive controls must report nothing.
func TestSnippetPlantedTwins(t *testing.T) {
	const untagged = "\n```sh\necho planted\n```\n"
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, dir string)
		want  string // substring of the expected problem; "" means no problem
	}{
		{"unplanted copy", func(t *testing.T, dir string) {}, ""},
		// Rule 3: run or tagged.
		{"untagged unrun sh block on an existing page", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/cookbook.md", untagged)
		}, "docs/cookbook.md:"},
		{"untagged sh block on a page the old harness did not cover", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/cdx-explain.md", untagged)
		}, "docs/cdx-explain.md:"},
		{"untagged sh block on a new page in a new docs directory", func(t *testing.T, dir string) {
			plantFile(t, dir, "docs/tutorials/planted.md", "# planted\n"+untagged)
		}, "docs/tutorials/planted.md:"},
		{"untagged sh block on a new root page", func(t *testing.T, dir string) {
			plantFile(t, dir, "SECURITY.md", "# planted\n"+untagged)
		}, "SECURITY.md:"},
		{"untagged sh block on a new example page", func(t *testing.T, dir string) {
			plantFile(t, dir, "examples/planted/README.md", "# planted\n"+untagged)
		}, "examples/planted/README.md:"},
		{"untagged sh block on a .Markdown page", func(t *testing.T, dir string) {
			plantFile(t, dir, "docs/planted.Markdown", "# planted\n"+untagged)
		}, "docs/planted.Markdown:"},
		{"untagged sh block in a tilde fence", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n~~~sh\necho planted\n~~~\n")
		}, "neither run by a harness test"},
		{"untagged sh block indented in a list item", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n1. step\n\n       ```sh\n       echo planted\n       ```\n")
		}, "neither run by a harness test"},
		{"untagged sh block in a block quote", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n> ```sh\n> echo planted\n> ```\n")
		}, "neither run by a harness test"},
		{"illustrative only in a later body line is not a tag", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```sh\necho planted\n# illustrative\n```\n")
		}, "neither run by a harness test"},
		{"illustrative as an argument is not a tag", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```sh\necho illustrative\n```\n")
		}, "neither run by a harness test"},
		{"run block tagged illustrative", func(t *testing.T, dir string) {
			plantReplace(t, dir, "docs/distribution.md", "```sh\nGOTOOLCHAIN=local go build", "```sh illustrative\nGOTOOLCHAIN=local go build")
		}, "is run by a harness test but is tagged illustrative"},
		// Rule 3, the registered body (#402 LOW-1): an anchor still matches,
		// but the block holds a line the registry does not list.
		{"extra command line in a registered run block", func(t *testing.T, dir string) {
			plantReplace(t, dir, "docs/distribution.md", "```sh\n"+buildVersionBody+"```", "```sh\n"+buildVersionBody+"touch planted\n```")
		}, "is not exactly its registered body"},
		{"extra command line in a run block that a test executes through bash", func(t *testing.T, dir string) {
			plantReplace(t, dir, "docs/how-to/corpus-cases.md", "   "+corpusIgnoreBody, "   "+corpusIgnoreBody+"   touch planted\n")
		}, "is not exactly its registered body"},
		{"changed command line in a registered run block", func(t *testing.T, dir string) {
			plantReplace(t, dir, "docs/distribution.md", "```sh\n"+buildVersionBody, "```sh\n"+strings.Replace(buildVersionBody, "\ncdx version\n", "\ncdx version --format json\n", 1))
		}, "is not exactly its registered body"},
		{"removed command line in a registered run block", func(t *testing.T, dir string) {
			plantReplace(t, dir, "docs/distribution.md", "```sh\n"+buildVersionBody, "```sh\nGOTOOLCHAIN=local go build -o cdx ./cmd/cdx\n")
		}, "is not exactly its registered body"},
		{"control: trailing spaces on a run block line are not a change", func(t *testing.T, dir string) {
			plantReplace(t, dir, "docs/distribution.md", "```sh\n"+buildVersionBody, "```sh\nGOTOOLCHAIN=local go build -o cdx ./cmd/cdx   \nexport PATH=\"$PWD:$PATH\"\ncdx version\n")
		}, ""},
		// Rules 1 and 2: closed, labelled, a known language.
		{"unclosed fence", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```sh illustrative\necho planted\n")
		}, "never closed"},
		{"unlabelled fence", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```\n./cdx test planted.yaml\n```\n")
		}, "fence has no language"},
		{"bash instead of sh", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```bash\necho planted\n```\n")
		}, `fence language "bash": write sh`},
		{"console instead of sh", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```console\n$ echo planted\n```\n")
		}, `fence language "console": write sh`},
		{"upper-case SH", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```SH\necho planted\n```\n")
		}, `fence language "SH"`},
		{"unknown language", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```toml\na = 1\n```\n")
		}, `fence language "toml" has no rule`},
		// Rules 4-6: syntax, tagged or not.
		{"invalid json", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```json\n{\"tools\": [\"a\",]}\n```\n")
		}, "json block does not parse"},
		{"two json values", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```json\n{} {}\n```\n")
		}, "more than one JSON value"},
		{"invalid json in an illustrative block", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```json illustrative\n{\"a\": }\n```\n")
		}, "json block does not parse"},
		{"invalid yaml", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/scenario-format.md", "\n```yaml\nsteps:\n  - id: a\n   actAs: [Alice]\n```\n")
		}, "yaml block does not parse"},
		{"duplicate yaml key", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/scenario-format.md", "\n```yaml\nname: a\nname: b\n```\n")
		}, "yaml block does not parse"},
		{"tab-indented yaml", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/scenario-format.md", "\n```yaml\nsteps:\n\t- id: a\n```\n")
		}, "yaml block does not parse"},
		{"go that does not parse", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/cookbook.md", "\n```go illustrative\npackage x\n\nfunc f( {\n}\n```\n")
		}, "go block does not parse"},
		{"go that is not gofmt-formatted", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/cookbook.md", "\n```go illustrative\npackage x\n\nfunc f() {  return }\n```\n")
		}, "go block is not gofmt-formatted"},
		// The registry.
		{"registered block renamed", func(t *testing.T, dir string) {
			plantReplace(t, dir, "docs/distribution.md", "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx", "GOTOOLCHAIN=local go build -o cdx planted-rename ./cmd/cdx")
		}, `anchor "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx" matches 0 sh blocks`},
		{"registered block copied", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/distribution.md", "\n```sh\nGOTOOLCHAIN=local go build -o cdx ./cmd/cdx\n```\n")
		}, `anchor "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx" matches 2 sh blocks`},
		// Positive controls: excluded pages and well-formed blocks.
		{"untagged sh block on an excluded design page is out of scope", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/internal/design/m4-mcp-readonly.md", untagged)
		}, ""},
		{"untagged sh block on docs/quickstart.md is left to quickstart-verify", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/quickstart.md", untagged)
		}, ""},
		{"tagged sh and valid json, yaml and go blocks are accepted", func(t *testing.T, dir string) {
			plantAppend(t, dir, "docs/mcp.md", "\n```sh illustrative\necho a\n```\n\n```sh\n# illustrative: why\necho b\n```\n\n```json\n{\"a\": [1, 2]}\n```\n\n```yaml\na: [1, 2]\n---\nb: c\n```\n\n```go\npackage x\n\nfunc f() {}\n```\n")
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := snippetCopy(t)
			tc.plant(t, dir)
			problems, err := snippetProblems(dir, snippetRuns)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(problems) != 0 {
					t.Errorf("want no problem, got %q", problems)
				}
				return
			}
			for _, p := range problems {
				if strings.Contains(p, tc.want) {
					return
				}
			}
			t.Errorf("planted defect not reported: want a problem containing %q, got %q", tc.want, problems)
		})
	}
}

// quickstartOwnershipProblems checks that workflow (the text of
// .github/workflows/quickstart-verify.yml) runs tooling/quickstart-run.sh
// on a line that is not a comment, and that script (the text of
// tooling/quickstart-run.sh) reads docs/quickstart.md. Together they are
// the reason this harness leaves docs/quickstart.md alone.
func quickstartOwnershipProblems(workflow, script string) []string {
	var p []string
	runs := false
	for _, l := range strings.Split(workflow, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "#") && strings.Contains(l, "bash tooling/quickstart-run.sh") {
			runs = true
		}
	}
	if !runs {
		p = append(p, ".github/workflows/quickstart-verify.yml no longer runs tooling/quickstart-run.sh; docs/quickstart.md must then come back into the snippet harness")
	}
	if !strings.Contains(script, "\n"+`DOC="$REPO/docs/quickstart.md"`+"\n") {
		p = append(p, "tooling/quickstart-run.sh no longer reads docs/quickstart.md; docs/quickstart.md must then come back into the snippet harness")
	}
	if !strings.Contains(script, "\n"+`INSTALL_DOC="$REPO/docs/installation.md"`+"\n") {
		p = append(p, "tooling/quickstart-run.sh no longer reads docs/installation.md; docs/installation.md must then come back into the snippet harness")
	}
	return p
}

// TestQuickstartOwnedByQuickstartVerify checks the reason for the
// docs/quickstart.md exclusion on this checkout (read only; nothing under
// .github/ or tooling/ is changed), and its two planted twins.
func TestQuickstartOwnedByQuickstartVerify(t *testing.T) {
	wf, err := os.ReadFile(filepath.Join(root(t), ".github", "workflows", "quickstart-verify.yml"))
	if err != nil {
		t.Fatal(err)
	}
	sc, err := os.ReadFile(filepath.Join(root(t), "tooling", "quickstart-run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range quickstartOwnershipProblems(string(wf), string(sc)) {
		t.Error(p)
	}
	noRun := strings.ReplaceAll(string(wf), "bash tooling/quickstart-run.sh", "# bash tooling/quickstart-run.sh")
	if len(quickstartOwnershipProblems(noRun, string(sc))) != 1 {
		t.Error("twin: a workflow that no longer runs tooling/quickstart-run.sh is not reported")
	}
	otherDoc := strings.ReplaceAll(string(sc), `DOC="$REPO/docs/quickstart.md"`, `DOC="$REPO/docs/other.md"`)
	if len(quickstartOwnershipProblems(string(wf), otherDoc)) != 1 {
		t.Error("twin: a script that no longer reads docs/quickstart.md is not reported")
	}
	otherInstallDoc := strings.ReplaceAll(string(sc), `INSTALL_DOC="$REPO/docs/installation.md"`, `INSTALL_DOC="$REPO/docs/other.md"`)
	if len(quickstartOwnershipProblems(string(wf), otherInstallDoc)) != 1 {
		t.Error("twin: a script that no longer reads docs/installation.md is not reported")
	}
}

// The stamped binary of TestDistributionVersionStamp, built once per test
// process (go test -count=N reruns the test in the same process).
var (
	stampOnce sync.Once
	stampBin  string
	stampErr  error
)

// stampBuild runs body, the version-stamp build block of
// docs/distribution.md, with bash from the repository root, with its one
// "-o cdx " output path pointed into dir, a temporary directory, so that
// the build does not write into the checkout, and returns the built binary.
// Nothing else in the block is changed.
func stampBuild(t *testing.T, body, dir string) (string, error) {
	t.Helper()
	if n := strings.Count(body, "-o cdx "); n != 1 {
		return "", fmt.Errorf("want one \"-o cdx \" in the build block, found %d", n)
	}
	bin := filepath.Join(dir, "cdx")
	script := strings.Replace(body, "-o cdx ", "-o '"+bin+"' ", 1)
	cmd := exec.Command("bash", "-e", "-c", script)
	cmd.Dir = root(t)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%v\n%s", err, out)
	}
	return bin, nil
}

// stampProblem runs "bin version" and requires the version line of the
// unstamped build with its "0.0.0-dev" replaced by want.
func stampProblem(t *testing.T, bin, want string) string {
	t.Helper()
	devOut, _, devCode := run(t, "version")
	if devCode != 0 || !strings.Contains(devOut, "0.0.0-dev") {
		return fmt.Sprintf("the unstamped build does not print 0.0.0-dev (exit %d): %q", devCode, devOut)
	}
	out, err := exec.Command(bin, "version").Output()
	if err != nil {
		return fmt.Sprintf("stamped cdx version failed: %v", err)
	}
	if exp := strings.Replace(devOut, "0.0.0-dev", want, 1); string(out) != exp {
		return fmt.Sprintf("stamped cdx version printed %q, want %q", out, exp)
	}
	return ""
}

// TestDistributionVersionStamp runs the link-time version-stamp build of
// docs/distribution.md as written (only its output path is moved to a
// temporary directory) and checks that the binary prints the stamped
// version, so the hook the page documents really sets the version.
func TestDistributionVersionStamp(t *testing.T) {
	const file, anchor = "docs/distribution.md", "internal/version.Version=0.0.0-test"
	b := ranBlock(t, file, anchor)
	stampOnce.Do(func() {
		// Kept for the life of the test process, like the cdx build of
		// docscheck_test.go, so -count=N builds once.
		dir, err := os.MkdirTemp("", "cdx-docscheck-stamp-")
		if err != nil {
			stampErr = err
			return
		}
		stampBin, stampErr = stampBuild(t, b.body, dir)
	})
	if stampErr != nil {
		t.Fatal(stampErr)
	}
	if p := stampProblem(t, stampBin, "0.0.0-test"); p != "" {
		t.Errorf("%s:%d: %s", file, b.line, p)
	}
}

// TestDistributionVersionStampPlantedTwin plants a misspelt variable name
// in the -X flag. The Go linker ignores -X for a symbol that does not
// exist, so that binary still prints 0.0.0-dev, and stampProblem must say
// so.
func TestDistributionVersionStampPlantedTwin(t *testing.T) {
	b := find(t, "docs/distribution.md", "sh", "internal/version.Version=0.0.0-test")
	planted := strings.Replace(b.body, "internal/version.Version=", "internal/version.Versoin=", 1)
	if planted == b.body {
		t.Fatal("could not plant the misspelt variable")
	}
	bin, err := stampBuild(t, planted, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if stampProblem(t, bin, "0.0.0-test") == "" {
		t.Error("twin: a misspelt -X variable was not caught; the stamp check is blind")
	}
}

// TestRunBodyProblem pins the exact-body rule of the run registry (#402
// LOW-1): only trailing spaces and blank lines at the ends are normalized
// away; an added, removed or changed line is a problem.
func TestRunBodyProblem(t *testing.T) {
	r := snippetRun{file: "a.md", anchor: "./cdx version", test: "T", body: "go build -o cdx ./cmd/cdx\n./cdx version\n"}
	for _, tc := range []struct {
		name, body string
		bad        bool
	}{
		{"exact", "go build -o cdx ./cmd/cdx\n./cdx version\n", false},
		{"trailing spaces and tabs", "go build -o cdx ./cmd/cdx  \n./cdx version\t\n\n", false},
		{"blank lines at the ends", "\n\ngo build -o cdx ./cmd/cdx\n./cdx version\n\n", false},
		{"extra line after", "go build -o cdx ./cmd/cdx\n./cdx version\nrm -rf planted\n", true},
		{"extra line before", "touch planted\ngo build -o cdx ./cmd/cdx\n./cdx version\n", true},
		{"extra line on the same line", "go build -o cdx ./cmd/cdx\n./cdx version; touch planted\n", true},
		{"removed line", "./cdx version\n", true},
		{"changed indentation", "  go build -o cdx ./cmd/cdx\n./cdx version\n", true},
		{"inner blank line", "go build -o cdx ./cmd/cdx\n\n./cdx version\n", true},
	} {
		p := runBodyProblem(block{file: "a.md", line: 1, info: "sh", body: tc.body}, r)
		if (p != "") != tc.bad {
			t.Errorf("%s: runBodyProblem = %q, want a problem: %v", tc.name, p, tc.bad)
		}
	}
	if normBody("") != "" || normBody("\n \n") != "" {
		t.Error("normBody of a blank body is not empty")
	}
}
