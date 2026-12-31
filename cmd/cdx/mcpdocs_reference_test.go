// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// The documentation reference test of slice M4-S9 (criterion M4-X10).
// It reads docs/mcp.md and fails when the page does not document every
// tool that the server ships, every flag of "cdx mcp", every fixed line
// of the standard-error vocabulary, or the claims-scope sentence
// verbatim, when the confinement scope statement is missing or does not
// say "not a sandbox", and when the page (or another MCP document)
// contains an internal path or the owner's first name. It also keeps
// docs/mcp.md out of the documentation snippet harness unless every
// "cdx mcp" block there is tagged illustrative, so that the harness can
// never start a server.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
)

const mcpDocPath = "../../docs/mcp.md"

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// shippedTools returns the tool names of the committed contract fixture,
// which pins what tools/list reports.
func shippedTools(t *testing.T) []string {
	t.Helper()
	var tools []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "../../internal/mcpserver/testdata/tools-contract.json")), &tools); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if len(names) != 5 {
		t.Fatalf("contract fixture lists %d tools, want 5", len(names))
	}
	return names
}

// mcpFlags returns every flag that "cdx mcp" defines, read from the flag
// registrations in mcpcmd.go (flags.Func, flags.String, flags.Bool and
// the other FlagSet methods), plus the two help spellings that the flag
// package adds.
func mcpFlags(t *testing.T) []string {
	t.Helper()
	src := readRepoFile(t, "mcpcmd.go")
	re := regexp.MustCompile(`flags\.(?:Func|Bool|String|Int|Int64|Uint|Duration|Float64|Text|Var)\("([a-z][a-z0-9-]*)"`)
	seen := map[string]bool{}
	var names []string
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			names = append(names, "--"+m[1])
		}
	}
	if !seen["workspace"] || !seen["policy"] {
		t.Fatalf("found cdx mcp flags %v, want at least --workspace and --policy", names)
	}
	return append(names, "--help", "-h")
}

// vocabulary returns the fixed standard-error lines of the committed
// vocabulary file.
func vocabulary(t *testing.T) []string {
	t.Helper()
	var lines []string
	for _, l := range strings.Split(readRepoFile(t, "../../internal/mcpserver/testdata/stderr-vocabulary.txt"), "\n") {
		if strings.HasPrefix(l, "cdx mcp: ") {
			lines = append(lines, l)
		}
	}
	if len(lines) < 12 {
		t.Fatalf("vocabulary has %d lines, want at least 12", len(lines))
	}
	return lines
}

// confinementScope are phrases that the confinement scope statement of
// docs/mcp.md must contain (plan section 4.7, criterion M4-X10).
var confinementScope = []string{
	"process creation, network",
	"write-class",
	"not a sandbox",
	// Since the v0.2.1 prose pass the page writes "Linux x86-64
	// (linux/amd64)" and states the last two claims in the platform
	// table (the "In short" summary paragraph was cut as a repetition),
	// so the phrases below match that wording. They still pin the same
	// three claims: the filter is installed on Linux x86-64 and Linux ARM64, a
	// kernel that cannot install seccomp cannot run cdx mcp, and macOS
	// and Windows continue without kernel confinement by design.
	"Linux x86-64",
	"on a kernel without seccomp",
	"arm64",
	"continues **without** kernel confinement, by design",
}

// docProblems lists everything that is missing from or wrong in doc,
// the text of docs/mcp.md. An empty result means the page is complete
// for the reference checks.
func docProblems(doc string, tools, flags, vocab []string) []string {
	var out []string
	flat := strings.Join(strings.Fields(doc), " ")
	for _, name := range tools {
		if !strings.Contains(doc, name) {
			out = append(out, "tool "+name+" is not documented")
		}
		if !strings.Contains(doc, "\n### `"+name+"`") {
			out = append(out, "tool "+name+" has no reference section")
		}
	}
	for _, f := range flags {
		if !strings.Contains(doc, f) {
			out = append(out, "flag "+f+" is not documented")
		}
	}
	for _, l := range vocab {
		if !strings.Contains(doc, l) {
			out = append(out, "standard-error line "+l+" is not documented")
		}
	}
	if !strings.Contains(flat, claims.Scope) {
		out = append(out, "the claims-scope sentence is not present verbatim")
	}
	start := strings.Index(doc, "\n## Confinement\n")
	if start < 0 {
		out = append(out, "the Confinement section is missing")
	} else {
		sec := doc[start+1:]
		if end := strings.Index(sec[3:], "\n## "); end >= 0 {
			sec = sec[:end+3]
		}
		secFlat := strings.Join(strings.Fields(sec), " ")
		for _, p := range confinementScope {
			if !strings.Contains(secFlat, p) {
				out = append(out, "the confinement scope statement lacks "+p)
			}
		}
	}
	return out
}

// TestMcpDocsReference: docs/mcp.md documents every shipped tool, every
// cdx mcp flag and every fixed standard-error line, quotes the
// claims-scope sentence verbatim, and states the confinement scope.
func TestMcpDocsReference(t *testing.T) {
	doc := readRepoFile(t, mcpDocPath)
	for _, p := range docProblems(doc, shippedTools(t), mcpFlags(t), vocabulary(t)) {
		t.Error("docs/mcp.md: " + p)
	}
}

// TestMcpDocsReferencePlantedTwins is the negative proof: a planted
// undocumented tool, flag or standard-error line, a changed claims-scope
// sentence, a removed "not a sandbox" and a removed confinement scope
// claim (Linux x86-64, unsupported kernel, unconfined by design) must
// each be reported.
func TestMcpDocsReferencePlantedTwins(t *testing.T) {
	doc := readRepoFile(t, mcpDocPath)
	tools, flags, vocab := shippedTools(t), mcpFlags(t), vocabulary(t)
	if p := docProblems(doc, tools, flags, vocab); len(p) != 0 {
		t.Fatalf("the committed page already has problems: %v", p)
	}
	cases := []struct {
		name  string
		doc   string
		tools []string
		flags []string
		vocab []string
		want  string
	}{
		{"planted undocumented tool", doc, append(append([]string{}, tools...), "cdx_planted_tool"), flags, vocab, "tool cdx_planted_tool is not documented"},
		{"documented tool removed", strings.ReplaceAll(doc, "cdx_get_schema", "cdx_removed"), tools, flags, vocab, "tool cdx_get_schema is not documented"},
		{"planted undocumented flag", doc, tools, append(append([]string{}, flags...), "--planted"), vocab, "flag --planted is not documented"},
		{"documented flag removed", strings.ReplaceAll(doc, "--policy", "--zz-removed"), tools, flags, vocab, "flag --policy is not documented"},
		{"planted standard-error line", doc, tools, flags, append(append([]string{}, vocab...), "cdx mcp: planted line"), "standard-error line cdx mcp: planted line is not documented"},
		{"claims scope reworded", strings.Replace(doc, "not an audit.", "not a review.", 1), tools, flags, vocab, "claims-scope sentence is not present verbatim"},
		{"not a sandbox removed", strings.ReplaceAll(doc, "not a sandbox", "a sandbox"), tools, flags, vocab, "lacks not a sandbox"},
		{"Linux x86-64 scope removed", strings.ReplaceAll(doc, "Linux x86-64", "Linux"), tools, flags, vocab, "lacks Linux x86-64"},
		{"unsupported kernel row removed", strings.ReplaceAll(doc, "on a kernel without seccomp", "on a kernel"), tools, flags, vocab, "lacks on a kernel without seccomp"},
		{"unconfined-by-design claim removed", strings.ReplaceAll(doc, "continues **without** kernel confinement, by design", "continues"), tools, flags, vocab, "lacks continues **without** kernel confinement, by design"},
		{"confinement section removed", strings.Replace(doc, "\n## Confinement\n", "\n## Limits of the kernel\n", 1), tools, flags, vocab, "Confinement section is missing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := docProblems(c.doc, c.tools, c.flags, c.vocab)
			for _, g := range got {
				if strings.Contains(g, c.want) {
					return
				}
			}
			t.Errorf("twin not caught: want a problem containing %q, got %v", c.want, got)
		})
	}
}

// internalPathHints are substrings that name a machine path or an
// internal work area.
var internalPathHints = []string{"/workspace", "/tmp/cdx", "/home/", "/Users/", "/root/", "grok-build", `C:\\`}

// ownerNameDigest is the SHA-256 of the lower-case owner first name that
// must never appear in the checked documents. Only the digest is stored, so
// neither this file nor its comments spell the name, not even in pieces
// (independent security review S9 INFO-2, fixed in M4-S11). The check is not weakened: a word
// matches exactly when its lower-case form has this digest, which is the
// same set of matches as the earlier case-insensitive whole-word pattern.
const ownerNameDigest = "2d1d92b1f4cc7fd3ef215da88c2826ab3ec2ced95b388b395b658c41b349c90e"

// containsOwnerName reports whether text contains the owner first name as a
// whole word, ignoring case. A word is a maximal run of ASCII letters,
// digits and underscore, which is how the earlier pattern's \b boundary
// split the text.
func containsOwnerName(text string) bool {
	isWord := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
	}
	for i := 0; i < len(text); {
		if !isWord(text[i]) {
			i++
			continue
		}
		j := i
		for j < len(text) && isWord(text[j]) {
			j++
		}
		sum := sha256.Sum256([]byte(strings.ToLower(text[i:j])))
		if hex.EncodeToString(sum[:]) == ownerNameDigest {
			return true
		}
		i = j
	}
	return false
}

// secretPatterns match text that looks like a credential.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`xox[baprs]-[A-Za-z0-9-]{10,}`),
}

// placeholderSecret reports whether a match is an obvious documentation
// placeholder (a run of the alphabet, or the word EXAMPLE) and not a
// credential. The design note uses such placeholders as injection
// examples.
func placeholderSecret(m string) bool {
	return strings.Contains(m, "ABCDEFGHIJ") || strings.Contains(m, "EXAMPLE")
}

// TestMcpDocsNoInternalPathsNamesOrSecrets: the MCP documents contain no
// internal path, no owner first name and nothing that looks like a
// secret.
func TestMcpDocsNoInternalPathsNamesOrSecrets(t *testing.T) {
	for _, f := range []string{"docs/mcp.md", "docs/README.md", "docs/internal/adr/0010-read-only-mcp.md", "docs/internal/design/m4-mcp-readonly.md"} {
		text := readRepoFile(t, "../../"+f)
		for _, h := range internalPathHints {
			if strings.Contains(text, h) {
				t.Errorf("%s contains the internal path hint %q", f, h)
			}
		}
		if containsOwnerName(text) {
			t.Errorf("%s contains the owner's first name", f)
		}
		for _, p := range secretPatterns {
			for _, m := range p.FindAllString(text, -1) {
				if placeholderSecret(m) {
					continue
				}
				t.Errorf("%s matches the secret pattern %s", f, p)
			}
		}
	}
}

// docscheckFiles returns the markdown files that the documentation
// snippet harness internal/docscheck names, read from its test source.
func docscheckFiles(t *testing.T) []string {
	t.Helper()
	src := readRepoFile(t, "../../internal/docscheck/docscheck_test.go")
	seen := map[string]bool{}
	var files []string
	for _, m := range regexp.MustCompile(`"([A-Za-z0-9_./-]+\.md)"`).FindAllStringSubmatch(src, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			files = append(files, m[1])
		}
	}
	if len(files) == 0 {
		t.Fatal("no markdown file found in internal/docscheck")
	}
	return files
}

// untaggedMcpBlocks lists the fenced blocks of doc that start a
// "cdx mcp" server and are not tagged illustrative.
func untaggedMcpBlocks(doc string) []string {
	var out []string
	var cur []string
	info := ""
	in := false
	starts := regexp.MustCompile(`(^|[\s/])cdx mcp\b`)
	for _, l := range strings.Split(doc, "\n") {
		trim := strings.TrimLeft(l, " ")
		switch {
		case !in && strings.HasPrefix(trim, "```"):
			in, info, cur = true, strings.TrimSpace(strings.TrimPrefix(trim, "```")), nil
		case in && strings.TrimSpace(trim) == "```":
			in = false
			body := strings.Join(cur, "\n")
			if starts.MatchString(body) &&
				!strings.Contains(info, "illustrative") && !strings.Contains(body, "illustrative") {
				out = append(out, body)
			}
		case in:
			cur = append(cur, l)
		}
	}
	return out
}

// TestMcpDocsNotRunByDocscheck: if docs/mcp.md is ever added to
// internal/docscheck, every block that starts "cdx mcp" must be tagged
// illustrative, so the harness never starts a server.
func TestMcpDocsNotRunByDocscheck(t *testing.T) {
	for _, f := range docscheckFiles(t) {
		if f == "docs/mcp.md" {
			for _, b := range untaggedMcpBlocks(readRepoFile(t, mcpDocPath)) {
				t.Errorf("docs/mcp.md is run by internal/docscheck but has a cdx mcp block that is not tagged illustrative:\n%s", b)
			}
		}
	}
	// Negative proof: a planted untagged block is reported, a tagged one is not.
	planted := "```sh\n./cdx mcp --workspace /x\n```\n"
	if len(untaggedMcpBlocks(planted)) != 1 {
		t.Error("planted untagged cdx mcp block not reported")
	}
	if len(untaggedMcpBlocks("```sh\n# illustrative\n./cdx mcp --workspace /x\n```\n")) != 0 {
		t.Error("tagged cdx mcp block reported")
	}
}

// TestContainsOwnerName pins that the digest check matches the owner first
// name as a whole word in any case, and nothing else (independent security review S9 INFO-2
// fix, M4-S11). The planted name is assembled from pieces so this file does
// not spell it. The negative rows are the failing twins: a check that
// matched substrings, or matched nothing, would fail one of them.
func TestContainsOwnerName(t *testing.T) {
	name := "se" + "an"
	for _, s := range []string{name, "Hello " + strings.ToUpper(name) + ".", "(" + strings.ToUpper(name[:1]) + name[1:] + ")", name + "\n"} {
		if !containsOwnerName(s) {
			t.Errorf("missed the owner name in %q", s)
		}
	}
	for _, s := range []string{"", "owner", "x" + name, name + "x", name + "_1", "sea n", "clean"} {
		if containsOwnerName(s) {
			t.Errorf("false match in %q", s)
		}
	}
}
