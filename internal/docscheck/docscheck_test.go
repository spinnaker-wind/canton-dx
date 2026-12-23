// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// block is one fenced code block of a markdown file.
type block struct {
	file string // path relative to the repository root
	line int    // line of the opening fence
	info string // the text after the opening fence, e.g. "sh illustrative"
	body string // the lines between the fences, each ending in "\n"
}

// root returns the repository root, two directories above this file.
func root(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// blocksAt returns the fenced blocks of file, a page under dir, a
// directory laid out like the repository root (the run tests pass the
// checkout root, the planted twins a temporary copy), as parseFences
// (snippets_test.go) finds them: fences of backticks or tildes at any
// indentation, the opener's indentation removed from the body (as in the
// list items of docs/how-to/corpus-cases.md). An unclosed fence fails the
// test.
func blocksAt(t *testing.T, dir, file string) []block {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
	if err != nil {
		t.Fatal(err)
	}
	out, problems := parseFences(file, string(data))
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
	return out
}

// find returns the one block of file whose body contains anchor and whose
// language (the first word of the info string) is lang.
func find(t *testing.T, file, lang, anchor string) block {
	t.Helper()
	return findAt(t, root(t), file, lang, anchor)
}

// findAt is find for a page under dir.
func findAt(t *testing.T, dir, file, lang, anchor string) block {
	t.Helper()
	var hit []block
	for _, b := range blocksAt(t, dir, file) {
		if strings.Fields(b.info + " x")[0] == lang && strings.Contains(b.body, anchor) {
			hit = append(hit, b)
		}
	}
	if len(hit) != 1 {
		t.Fatalf("%s: want exactly one %s block containing %q, found %d", file, lang, anchor, len(hit))
	}
	return hit[0]
}

// verified fails when b still says it is illustrative: the harness runs
// it, so the tag would be false.
func verified(t *testing.T, b block) {
	t.Helper()
	if strings.Contains(b.info, "illustrative") || strings.Contains(b.body, "illustrative") {
		t.Errorf("%s:%d is checked by this harness but is still tagged illustrative", b.file, b.line)
	}
}

var (
	buildOnce sync.Once
	cdxBin    string
	buildErr  error
)

// cdx builds ./cmd/cdx once, with the same command the docs print.
func cdx(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "cdx-docscheck-")
		if err != nil {
			buildErr = err
			return
		}
		cdxBin = filepath.Join(dir, "cdx")
		cmd := exec.Command("go", "build", "-o", cdxBin, "./cmd/cdx")
		cmd.Dir = root(t)
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = errors.New("go build ./cmd/cdx: " + err.Error() + "\n" + string(out))
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return cdxBin
}

// run runs cdx with args from the repository root and returns stdout,
// stderr and the exit code.
func run(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(cdx(t), args...)
	cmd.Dir = root(t)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return so.String(), se.String(), code
}

// cdxCase is one cdx command of the docs whose output is printed in a
// text block of the same page.
type cdxCase struct {
	name         string
	file         string
	cmdAnchor    string // the snippetRuns anchor of the sh block that holds the command; "" for none
	outAnchor    string // a substring of the text block that holds the output
	args         []string
	stream       string // "stdout" or "stderr": where the text block's content goes
	wantExit     int
	dropFirstCmd bool // the text block starts with a "$ cdx ..." line
	prefix       bool // the text block ends in a line "  ..." and shows only the start of the output
}

// cdxCases are the commands of TestCdxCommandBlocks. M5-S4 added the
// cookbook's "--format text" line and the three outputs printed by
// docs/cdx-explain.md.
var cdxCases = []cdxCase{
	// The root README.md no longer prints command output. The version output
	// is now printed by docs/installation.md, which quickstart-verify also
	// runs. The full help output is printed by docs/cookbook.md ("cookbook
	// help"), and the unknown-command message is compared with
	// unknownCommandWant by TestUnknownCommandMessage below.
	{"installation cdx version", "docs/installation.md", "", "cdx 0.0.0-dev (sdk pin", []string{"version"}, "stdout", 0, false, false},
	// docs/cookbook.md was rewritten as a set of recipes. It still prints the
	// build command, "./cdx version" and "./cdx version --format json" with
	// their outputs, but no longer prints "./cdx version --format text",
	// "--format xml", "--nope", "./cdx help" or "./cdx inspect", and none of
	// its sh blocks is run any more (they are tagged illustrative). The seven
	// commands those blocks covered are still run, and their output is
	// compared with the fixed expected text below (fixedOutputCases), as
	// TestUnknownCommandMessage does for the unknown-command message.
	{"explain known code", "docs/cdx-explain.md", "", "canton category: InvalidGivenCurrentSystemStateResourceMissing", []string{"explain", "CONTRACT_NOT_FOUND"}, "stdout", 0, false, true},
	{"explain unknown code", "docs/cdx-explain.md", "", `Unknown error code "NOT_A_REAL_CODE".`, []string{"explain", "NOT_A_REAL_CODE"}, "stdout", 0, false, false},
	{"explain remote lookup", "docs/cdx-explain.md", "", "remote lookup is not supported", []string{"explain", "--endpoint", "https://ledger.invalid"}, "stderr", 4, false, false},
}

// cdxCaseProblem runs tc's command (from the repository root) and compares
// its output with the text block of tc.file under dir. It returns "" or a
// message.
func cdxCaseProblem(t *testing.T, dir string, tc cdxCase) string {
	t.Helper()
	out := findAt(t, dir, tc.file, "text", tc.outAnchor)
	if strings.Contains(out.info, "illustrative") || strings.Contains(out.body, "illustrative") {
		return fmt.Sprintf("%s:%d is checked by this harness but is still tagged illustrative", out.file, out.line)
	}
	want := out.body
	if tc.dropFirstCmd {
		_, want, _ = strings.Cut(want, "\n")
	}
	so, se, code := run(t, tc.args...)
	got, other := so, se
	if tc.stream == "stderr" {
		got, other = se, so
	}
	match := got == want
	if tc.prefix {
		// The block shows the start of the output and then a line whose
		// only text is "...". Everything before that line must be the
		// exact start of the output, and the "..." line must be the last.
		head, ok := strings.CutSuffix(want, "...\n")
		head = strings.TrimRight(head, " ")
		match = ok && strings.HasSuffix(head, "\n") && strings.HasPrefix(got, head) && len(got) > len(head)
	}
	if code != tc.wantExit || other != "" || !match {
		return fmt.Sprintf("%s:%d: exit %d (want %d), other stream %q\n got %q\nwant %q", out.file, out.line, code, tc.wantExit, other, got, want)
	}
	return ""
}

// fixedOutput is one cdx command whose expected output used to be printed
// in docs/cookbook.md and is now kept in this file.
type fixedOutput struct {
	name     string
	args     []string
	stream   string // "stdout" or "stderr": where the output goes
	wantExit int
	want     string
}

// fixedOutputCases are the commands that the old docs/cookbook.md printed
// and compared. want is the output that page printed next to each command.
var fixedOutputCases = []fixedOutput{
	{"cookbook cdx version", []string{"version"}, "stdout", 0, "cdx 0.0.0-dev (sdk pin 3.7.4, dpm pin 1.1.3)\n"},
	{"cookbook version text format", []string{"version", "--format", "text"}, "stdout", 0, "cdx 0.0.0-dev (sdk pin 3.7.4, dpm pin 1.1.3)\n"},
	{"cookbook version json", []string{"version", "--format", "json"}, "stdout", 0, "{\n  \"cdx\": \"0.0.0-dev\",\n  \"sdkPinned\": \"3.7.4\",\n  \"dpmPinned\": \"1.1.3\"\n}\n"},
	{"cookbook version xml", []string{"version", "--format", "xml"}, "stderr", 4, "cdx: version: unsupported --format \"xml\" (want text or json).\n\nScope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.\n"},
	{"cookbook version bad flag", []string{"version", "--nope"}, "stderr", 4, "cdx: version: unknown option \"--nope\". Run \"cdx version --help\".\n\nScope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.\n"},
	{"cookbook help", []string{"help"}, "stdout", 0, `usage: cdx <command> [flags]

commands:
  version   print cdx version and toolchain pins (--format text|json)
  test      run a scenario file against a fresh local sandbox (--report PATH)
  matrix    print a scenario's visibility matrix, party x step x template (--derived)
  new       create a new Daml project from a template (--template basic|multi-party)
  explain   explain a Canton or Daml ledger error from the built-in catalog
  dry-run   prepare one command on a fresh local sandbox, without committing it (--step ID)
  mcp       serve a read-only MCP server for AI agents on stdin and stdout (--workspace DIR)

exit codes:
  0   ok
  1   assertion failed
  2   environment/prerequisite
  3   ledger rejected when success was expected
  4   invalid input
  5   policy denied
  6   inconclusive
  10  internal error

precedence (highest wins): 10 > 2 > 4 > 5 > 1 > 3 > 6 > 0

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
`},
	{"cookbook unknown command", []string{"inspect"}, "stderr", 4, `cdx: unknown command "inspect".
usage: cdx <command> [flags]
Run "cdx help" for commands, examples and exit codes.

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
`},
}

// fixedOutputProblem runs fc's command and compares its output with want.
// It returns "" or a message.
func fixedOutputProblem(t *testing.T, fc fixedOutput, want string) string {
	t.Helper()
	so, se, code := run(t, fc.args...)
	got, other := so, se
	if fc.stream == "stderr" {
		got, other = se, so
	}
	if code != fc.wantExit || other != "" || got != want {
		return fmt.Sprintf("%s: exit %d (want %d), other stream %q\n got %q\nwant %q", fc.name, code, fc.wantExit, other, got, want)
	}
	return ""
}

// TestFixedOutputCommands runs each command of fixedOutputCases and
// compares its output with the expected text kept in this file.
func TestFixedOutputCommands(t *testing.T) {
	for _, fc := range fixedOutputCases {
		t.Run(fc.name, func(t *testing.T) {
			if p := fixedOutputProblem(t, fc, fc.want); p != "" {
				t.Error(p)
			}
		})
	}
}

// TestFixedOutputPlantedTwins is the negative control: for every case, a
// changed expected output must be reported. The last three entries repeat
// the planted changes that TestCdxOutputPlantedTwins used to make in the
// printed output of docs/cookbook.md.
func TestFixedOutputPlantedTwins(t *testing.T) {
	for _, fc := range fixedOutputCases {
		t.Run(fc.name, func(t *testing.T) {
			planted := fc.want + "planted\n"
			if p := fixedOutputProblem(t, fc, planted); p == "" {
				t.Errorf("planted extra line in the expected output of %q was not reported", fc.name)
			}
		})
	}
	for _, tw := range []struct{ caseName, old, new string }{
		{"cookbook version json", `"sdkPinned": "3.7.4"`, `"sdkPinned": "3.7.5"`},
		{"cookbook version bad flag", `unknown option "--nope"`, `unknown option "--nope" (planted)`},
		{"cookbook help", "precedence (highest wins)", "precedence (highest wins) planted"},
	} {
		t.Run(tw.caseName+" printed twin", func(t *testing.T) {
			for _, fc := range fixedOutputCases {
				if fc.name != tw.caseName {
					continue
				}
				if !strings.Contains(fc.want, tw.old) {
					t.Fatalf("the expected output of %q does not hold %q", fc.name, tw.old)
				}
				if p := fixedOutputProblem(t, fc, strings.Replace(fc.want, tw.old, tw.new, 1)); p == "" {
					t.Errorf("planted wrong output %q -> %q for %q was not reported", tw.old, tw.new, fc.name)
				}
				return
			}
			t.Fatalf("no fixedOutputCase %q", tw.caseName)
		})
	}
}

// TestCdxCommandBlocks runs each cdx command that needs no sandbox and
// compares its output with the text block printed next to it in the docs.
// A case with a cmdAnchor also marks that sh block as run (ranBlock).
func TestCdxCommandBlocks(t *testing.T) {
	for _, tc := range cdxCases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.cmdAnchor != "" {
				ranBlock(t, tc.file, tc.cmdAnchor)
			}
			if p := cdxCaseProblem(t, root(t), tc); p != "" {
				t.Error(p)
			}
		})
	}
}

// TestCdxOutputPlantedTwins plants a wrong expected output in a copy of
// the page, one case at a time, and requires cdxCaseProblem to report it
// (M5-X2: "a planted wrong expected output fails"). Each plant changes one
// line of the output block and keeps its anchor, so the same block is
// compared.
func TestCdxOutputPlantedTwins(t *testing.T) {
	for _, tw := range []struct {
		caseName, old, new string
	}{
		{"installation cdx version", "(sdk pin ", "(sdk pinned "},
		{"explain known code", "category: not_found\n", "category: planted\n"},
		{"explain unknown code", "No catalog entry.", "No catalog entry, planted."},
		{"explain remote lookup", "remote lookup is not supported", "remote lookup is not supported planted"},
	} {
		t.Run(tw.caseName, func(t *testing.T) {
			var tc *cdxCase
			for i := range cdxCases {
				if cdxCases[i].name == tw.caseName {
					tc = &cdxCases[i]
				}
			}
			if tc == nil {
				t.Fatalf("no cdxCase %q", tw.caseName)
			}
			dir := t.TempDir()
			b, err := os.ReadFile(filepath.Join(root(t), filepath.FromSlash(tc.file)))
			if err != nil {
				t.Fatal(err)
			}
			out := find(t, tc.file, "text", tc.outAnchor)
			if !strings.Contains(out.body, tw.old) {
				t.Fatalf("the output block of %q does not hold %q", tc.name, tw.old)
			}
			// Replace inside the output block only: the block body is
			// unique on the page (find found exactly one).
			body := strings.Replace(out.body, tw.old, tw.new, 1)
			if strings.Count(string(b), out.body) != 1 {
				t.Fatalf("the output block of %q is not unique on its page", tc.name)
			}
			plantFile(t, dir, tc.file, strings.Replace(string(b), out.body, body, 1))
			if p := cdxCaseProblem(t, dir, *tc); p == "" {
				t.Errorf("planted wrong output %q -> %q in %s was not reported", tw.old, tw.new, tc.file)
			}
		})
	}
}

// TestBuildBlocks checks that the build command printed in the docs is the
// one this harness ran: go build -o cdx ./cmd/cdx with GOTOOLCHAIN=local.
func TestBuildBlocks(t *testing.T) {
	const want = "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx\n"
	// docs/installation.md is outside the snippet harness scope (it is run by
	// quickstart-verify), so its build block is found directly instead of
	// through the run registry.
	inst := find(t, "docs/installation.md", "sh", "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx")
	if !strings.Contains(inst.body, want) {
		t.Errorf("%s:%d: build block is not %q:\n%s", inst.file, inst.line, want, inst.body)
	}
	// docs/cookbook.md still prints the build command, but its sh blocks are
	// tagged illustrative now, so its block is found directly, like the one
	// of docs/installation.md.
	cb := find(t, "docs/cookbook.md", "sh", "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx")
	if !strings.Contains(cb.body, want) {
		t.Errorf("%s:%d: build block is not %q:\n%s", cb.file, cb.line, want, cb.body)
	}
	for _, file := range []string{"docs/distribution.md"} {
		b := ranBlock(t, file, "GOTOOLCHAIN=local go build -o cdx ./cmd/cdx")
		if !strings.Contains(b.body, want) {
			t.Errorf("%s:%d: build block is not %q:\n%s", b.file, b.line, want, b.body)
		}
	}
	cdx(t) // the build itself ran the same command
}

// shell runs script with bash from the repository root, with env added.
func shell(t *testing.T, script string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = root(t)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestCorpusCaseHowTo runs the two shell blocks of
// docs/how-to/corpus-cases.md that need only git and bash: the name check
// over every case and the .gitignore check for the DAR path.
func TestCorpusCaseHowTo(t *testing.T) {
	const file = "docs/how-to/corpus-cases.md"
	t.Run("name check", func(t *testing.T) {
		b := ranBlock(t, file, "sed -n 's/^name: *//p'")
		out, err := shell(t, b.body)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		cases, _ := filepath.Glob(filepath.Join(root(t), "corpus", "*", "daml.yaml"))
		if strings.Contains(out, "MISMATCH") || strings.Count(out, "ok ") != len(cases) || len(cases) == 0 {
			t.Errorf("want one \"ok <case>\" line for each of %d cases and no MISMATCH:\n%s", len(cases), out)
		}
	})
	t.Run("check-ignore", func(t *testing.T) {
		const anchor = "git check-ignore -v"
		if _, err := os.Stat(filepath.Join(root(t), ".git")); err != nil {
			skipRun(t, file, anchor, "not a git checkout")
		}
		if _, err := exec.LookPath("git"); err != nil {
			skipRun(t, file, anchor, "git not found")
		}
		b := ranBlock(t, file, anchor)
		out, err := shell(t, b.body, "CASE=c01-create-observers")
		if err != nil || !strings.Contains(out, ".gitignore") || !strings.Contains(out, ".daml/") {
			t.Errorf("want one line naming the .daml/ rule in .gitignore (%v):\n%s", err, out)
		}
	})
}

// The rule that every sh block is run or tagged illustrative, which
// TestUnverifiedBlocksStayTagged checked for README.md, docs/cookbook.md
// and docs/how-to/corpus-cases.md only, is now TestSnippetsRunOrTagged in
// snippets_test.go, for every user-facing page (M5-S4).

// unknownCommandWant is the standard error of "cdx vresion", an unknown
// command close to "version". The root README.md used to print it in a text
// block that TestCdxCommandBlocks compared with the real output; the
// rewritten README no longer does, and no other page prints this exact
// message, so the expected text is kept here instead.
const unknownCommandWant = `cdx: unknown command "vresion". Did you mean "version"?
usage: cdx <command> [flags]
Run "cdx help" for commands, examples and exit codes.

` + "Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.\n"

// unknownCommandProblem runs "cdx vresion" and compares its standard error
// with want. It returns "" or a message.
func unknownCommandProblem(t *testing.T, want string) string {
	t.Helper()
	so, se, code := run(t, "vresion")
	if code != 4 || so != "" || se != want {
		return fmt.Sprintf("cdx vresion: exit %d (want 4), stdout %q\n got stderr %q\nwant stderr %q", code, so, se, want)
	}
	return ""
}

// TestUnknownCommandMessage checks the unknown-command message, including
// the "Did you mean" suggestion, which the README block used to pin.
func TestUnknownCommandMessage(t *testing.T) {
	if p := unknownCommandProblem(t, unknownCommandWant); p != "" {
		t.Error(p)
	}
}

// TestUnknownCommandMessagePlantedTwin is the negative control: a changed
// expected message must be reported.
func TestUnknownCommandMessagePlantedTwin(t *testing.T) {
	planted := strings.Replace(unknownCommandWant, `Did you mean "version"?`, `Did you mean "vresion"?`, 1)
	if planted == unknownCommandWant {
		t.Fatal("plant did not change the expected message")
	}
	if unknownCommandProblem(t, planted) == "" {
		t.Error("planted wrong unknown-command message was not reported")
	}
}
