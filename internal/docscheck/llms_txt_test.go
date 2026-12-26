// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Generated llms.txt and its drift check (milestone M5, slice M5-S9,
// ADR 0011 section 1: "an `llms.txt` generated into the repository root";
// criterion M5-X3: generated pages are regenerated in memory and equal the
// committed ones).
//
// llms.txt (repository root) is a short Markdown index for language models
// and readers: a title, a one-paragraph summary, and sections of links to
// the user-facing pages. Like docs/reference/cli.md it is generated, never
// written by hand. The generator lives in this test file, so it is
// test-only and changes no runtime behaviour. It reads the repository tree:
//
//   - the pages come from the tree itself (llmsPages), so a new user-facing
//     page appears in llms.txt and the committed file must be regenerated;
//   - each link text is the page's first level-1 heading, and each
//     description is the description cell of that page's row in the
//     docs/README.md index (root pages use llmsRootNotes). A page under
//     docs/ with no index row is an error, which the index-completeness
//     check (M5-X1) also reports.
//
// Pages that are not user-facing are left out with a reason (llmsSkip).
//
// TestLLMSTxtNoDrift regenerates the file in memory and requires the
// committed llms.txt to be byte-for-byte equal, and checks that two
// generations give the same bytes. TestLLMSTxtPlantedTwins plants one
// defect at a time in a copy of the tree and requires llmsProblems to
// report it.
//
// Regeneration: after adding, removing or retitling a page, or changing an
// index row, rewrite the file with
//
//	CDX_UPDATE_LLMS_TXT=1 go test ./internal/docscheck -run TestLLMSTxtNoDrift
//
// and commit the result. The variable is read only by this test.

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// llmsRel is the generated file, relative to the repository root.
const llmsRel = "llms.txt"

// llmsSiteBase is the root URL of the published documentation site.
const llmsSiteBase = "https://spinnaker-wind.github.io/canton-dx/"

// llmsSiteURL maps a repository Markdown path to its page on the
// documentation site, using the same routes as website/scripts/sync-content.mjs:
// README.md is the site root, CONTRIBUTING.md, SECURITY.md and CHANGELOG.md
// become contributing/, security/ and changelog/, a README.md inside a
// directory becomes that directory, and any other page drops ".md".
func llmsSiteURL(rel string) string {
	switch rel {
	case "README.md":
		return llmsSiteBase
	case "CONTRIBUTING.md":
		return llmsSiteBase + "contributing/"
	case "SECURITY.md":
		return llmsSiteBase + "security/"
	case "CHANGELOG.md":
		return llmsSiteBase + "changelog/"
	}
	r := strings.TrimSuffix(rel, ".md")
	r = strings.TrimSuffix(r, "/README")
	if r == "README" {
		return llmsSiteBase
	}
	return llmsSiteBase + strings.ToLower(r) + "/"
}

// llmsSkip are path prefixes of Markdown files that llms.txt does not
// list, with the reason.
var llmsSkip = []struct{ prefix, why string }{
	{"docs/internal/", "internal architecture decision records, design notes and spike reports"},
	{"internal/", "package notes"},
	{"cmd/", "test data notes"},
	{"tooling/", "CI tooling notes"},
	{"website/", "generated site copy"},
}

// llmsRootNotes are the descriptions of the root Markdown pages that
// llms.txt lists, because docs/README.md does not index root files.
var llmsRootNotes = map[string]string{
	"README.md":                             "Homepage: overview of canton-dx, Quickstart and Install entry points, the two-minute tour, a before-and-after leak-catch example, and links to tutorials, how-to guides, reference pages, and the glossary.",
	"CONTRIBUTING.md":                       "How to contribute, including the Developer Certificate of Origin sign-off.",
	"SECURITY.md":                           "How to report a security vulnerability privately.",
	"CHANGELOG.md":                          "Notable changes in each release.",
	"corpus/README.md":                      "Conformance corpus: nine Daml privacy scenarios covering observers, nested creates, fetches, divulgence, multi-actAs, propose-accept, mutation leaks, and observer rights.",
	"corpus/c01-create-observers/README.md": "Signatory and contract observer see a created contract; an outsider does not.",
	"corpus/c02-choice-observers/README.md": "A contract observer is not informed of a non-consuming exercise, only of a consuming archival.",
	"corpus/c03-nested-create/README.md":    "Witness closure: a choice observer on the outer exercise also witnesses the nested child create.",
	"corpus/c04-fetch-visibility/README.md": "A non-stakeholder actor fetches a disclosed contract while the target's observer is not informed.",
	"corpus/c05-divulgence/README.md":       "Divulgence lets a party see a fetched contract, but acting on it later requires explicit disclosure.",
	"corpus/c09-multi-actas/README.md":      "Joint authority when a single step submits with more than one actAs party.",
	"corpus/c10-propose-accept/README.md":   "Propose-accept archival and bilateral agreement stay invisible to an outsider.",
	"corpus/c11-mutation/README.md":         "One-line observer mutation that leaks a contract to Carol and fails cdx test.",
	"corpus/c12-any-party-reader/README.md": "Observer-rights guard: a reader with CanReadAsAnyParty is refused with OBSERVER-RIGHTS (exit 5).",
}

// llmsSection is one section of llms.txt: its heading and the pages in it,
// in order.
type llmsSection struct {
	title string
	pages []string
}

// llmsSkipped reports whether rel is left out of llms.txt.
func llmsSkipped(rel string) bool {
	if strings.HasPrefix(rel, "corpus/") && path.Base(rel) != "README.md" {
		return true
	}
	for _, s := range llmsSkip {
		if strings.HasSuffix(s.prefix, "/") && strings.HasPrefix(rel, s.prefix) || rel == s.prefix {
			return true
		}
	}
	return false
}

// llmsIsMarkdown reports whether name is a Markdown file name.
func llmsIsMarkdown(name string) bool {
	return strings.EqualFold(path.Ext(name), ".md")
}

// llmsPages walks root and returns the pages llms.txt lists, grouped into
// sections in a fixed order.
func llmsPages(root string) ([]llmsSection, error) {
	var all []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !llmsIsMarkdown(d.Name()) || llmsSkipped(rel) {
			return nil
		}
		all = append(all, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(all)
	secs := []llmsSection{
		{title: "Start here"},
		{title: "Tutorials"},
		{title: "How-to guides"},
		{title: "Concepts"},
		{title: "Reference"},
		{title: "Examples and corpus"},
		{title: "Project and contributing"},
	}
	startHere := map[string]int{
		"README.md":            0,
		"docs/tour.md":         1,
		"docs/about.md":        2,
		"docs/installation.md": 3,
		"docs/quickstart.md":   4,
	}
	concepts := map[string]bool{
		"docs/what-cdx-does-not-claim.md": true,
		"docs/dpm-trace-interop.md":       true,
	}
	projectDocs := map[string]bool{
		"docs/README.md":                  true,
		"docs/distribution.md":            true,
		"docs/roadmap.md":                 true,
		"docs/how-to/corpus-cases.md":     true,
		"docs/how-to/release-workflow.md": true,
		"docs/ci-process-hardening.md":    true,
		"docs/error-catalog.md":           true,
		"docs/upstream-watch.md":          true,
	}
	var other []string
	for _, rel := range all {
		switch {
		case func() bool { _, ok := startHere[rel]; return ok }():
			secs[0].pages = append(secs[0].pages, rel)
		case strings.HasPrefix(rel, "docs/tutorials/"):
			secs[1].pages = append(secs[1].pages, rel)
		case projectDocs[rel]:
			secs[6].pages = append(secs[6].pages, rel)
		case strings.HasPrefix(rel, "docs/how-to/") || rel == "docs/cookbook.md":
			secs[2].pages = append(secs[2].pages, rel)
		case strings.HasPrefix(rel, "docs/concepts/") || concepts[rel]:
			secs[3].pages = append(secs[3].pages, rel)
		case strings.HasPrefix(rel, "examples/") || strings.HasPrefix(rel, "corpus/"):
			secs[5].pages = append(secs[5].pages, rel)
		case !strings.Contains(rel, "/"):
			if _, ok := llmsRootNotes[rel]; ok {
				secs[6].pages = append(secs[6].pages, rel)
			} else {
				other = append(other, rel)
			}
		case strings.HasPrefix(rel, "docs/"):
			secs[4].pages = append(secs[4].pages, rel)
		default:
			other = append(other, rel)
		}
	}
	if len(other) > 0 {
		return nil, fmt.Errorf("llms.txt generator: no section for %q; add a section or a llmsSkip entry", other)
	}
	// Start here keeps its reading order, not alphabetical order.
	sort.SliceStable(secs[0].pages, func(i, j int) bool { return startHere[secs[0].pages[i]] < startHere[secs[0].pages[j]] })
	return secs, nil
}

// llmsIndexRows reads the docs/README.md index and returns, for each
// relative link target in its table, the description cell.
func llmsIndexRows(root string) (map[string]string, error) {
	b, err := os.ReadFile(filepath.Join(root, "docs", "README.md"))
	if err != nil {
		return nil, err
	}
	rows := map[string]string{}
	re := regexp.MustCompile(`^\| \[[^\]]*\]\(([^)]+)\) \| (.*) \|\s*$`)
	for _, l := range strings.Split(string(b), "\n") {
		m := re.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		target := path.Clean(path.Join("docs", m[1]))
		// A pipe inside a table cell is written \| in Markdown; undo that escape.
		rows[target] = strings.ReplaceAll(strings.TrimSpace(m[2]), `\|`, "|")
	}
	return rows, nil
}

// llmsTitle returns the text of the first level-1 heading of a page, with
// backticks removed.
func llmsTitle(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "# ") {
			return strings.ReplaceAll(strings.TrimSpace(l[2:]), "`", "")
		}
	}
	return ""
}

// generateLLMSTxt renders llms.txt from the tree under root.
func generateLLMSTxt(root string) (string, error) {
	secs, err := llmsPages(root)
	if err != nil {
		return "", err
	}
	rows, err := llmsIndexRows(root)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# canton-dx\n\n")
	b.WriteString("<!-- Generated file. Do not edit by hand. -->\n\n")
	b.WriteString("> cdx is a local privacy test runner for Daml and Canton.\n")
	b.WriteString("> It is alpha: the CLI, scenario format, and report schema may still change before v1.0.0. The current release is v0.2.0.\n\n")
	b.WriteString("Links are absolute URLs of the documentation site, " + llmsSiteBase + ",\n")
	b.WriteString("so they work from this file in the repository and from the copy published at\n")
	b.WriteString(llmsSiteBase + "llms.txt. To install cdx, see " + llmsSiteURL("docs/installation.md") + ".\n")
	b.WriteString("See " + llmsSiteURL("docs/what-cdx-does-not-claim.md") + " for what a cdx result does not prove.\n")
	for _, s := range secs {
		if len(s.pages) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\n", s.title)
		for _, rel := range s.pages {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				return "", err
			}
			title := llmsTitle(string(data))
			if title == "" {
				return "", fmt.Errorf("llms.txt generator: %s has no level-1 heading", rel)
			}
			desc, ok := rows[rel]
			if !ok {
				desc, ok = llmsRootNotes[rel]
			}
			if !ok && rel == "docs/README.md" {
				desc, ok = "Documentation index: entry points for users, operators, and contributors.", true
			}
			if !ok {
				return "", fmt.Errorf("llms.txt generator: %s has no row in the docs/README.md index", rel)
			}
			fmt.Fprintf(&b, "- [%s](%s): %s\n", title, llmsSiteURL(rel), desc)
		}
	}
	return b.String(), nil
}

// llmsProblems compares committed with the generated file.
func llmsProblems(root, committed string) []string {
	gen, err := generateLLMSTxt(root)
	if err != nil {
		return []string{err.Error()}
	}
	if committed != gen {
		return []string{"llms.txt differs from the generated file: " + firstDiff(committed, gen)}
	}
	return nil
}

// TestLLMSTxtNoDrift is the drift check of llms.txt.
func TestLLMSTxtNoDrift(t *testing.T) {
	r := root(t)
	gen, err := generateLLMSTxt(r)
	if err != nil {
		t.Fatal(err)
	}
	gen2, err := generateLLMSTxt(r)
	if err != nil {
		t.Fatal(err)
	}
	if gen != gen2 {
		t.Fatal("two generations of llms.txt differ; the generator is not deterministic")
	}
	p := filepath.Join(r, llmsRel)
	if os.Getenv("CDX_UPDATE_LLMS_TXT") == "1" {
		if err := os.WriteFile(p, []byte(gen), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", llmsRel)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range llmsProblems(r, string(b)) {
		t.Error(pr)
	}
}

// llmsCopyTree copies every file the generator reads (Markdown files and
// the committed llms.txt) from the repository into a temporary directory.
func llmsCopyTree(t *testing.T) string {
	t.Helper()
	src := root(t)
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || (!llmsIsMarkdown(d.Name()) && rel != llmsRel) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// llmsEditFile rewrites one file of dir with edit and fails if nothing changed.
func llmsEditFile(t *testing.T, dir, rel string, edit func(string) string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	n := edit(string(b))
	if n == string(b) {
		t.Fatalf("edit of %s changed nothing", rel)
	}
	if err := os.WriteFile(p, []byte(n), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLLMSTxtPlantedTwins is the planted failing twin of the llms.txt
// drift check: each case plants one defect in a copy of the tree and
// requires the drift check to fail; the positive controls must pass.
func TestLLMSTxtPlantedTwins(t *testing.T) {
	base := llmsCopyTree(t)
	committed, err := os.ReadFile(filepath.Join(base, llmsRel))
	if err != nil {
		t.Fatal(err)
	}
	if p := llmsProblems(base, string(committed)); len(p) != 0 {
		t.Fatalf("unplanted copy reports problems: %q", p)
	}
	replace := func(old, new string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, new, 1) }
	}
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, dir string)
		want  string // "" means the case is a positive control and must pass
	}{
		{"committed llms.txt edited by hand", func(t *testing.T, dir string) {
			llmsEditFile(t, dir, llmsRel, replace("## Tutorials", "## Tutorial"))
		}, "differs from the generated file"},
		{"trailing space added to one line of llms.txt", func(t *testing.T, dir string) {
			llmsEditFile(t, dir, llmsRel, replace("## Start here\n", "## Start here \n"))
		}, "differs from the generated file"},
		{"one link removed from llms.txt", func(t *testing.T, dir string) {
			llmsEditFile(t, dir, llmsRel, func(s string) string {
				var keep []string
				for _, l := range strings.Split(s, "\n") {
					if !strings.Contains(l, "]("+llmsSiteURL("docs/what-cdx-does-not-claim.md")+")") {
						keep = append(keep, l)
					}
				}
				return strings.Join(keep, "\n")
			})
		}, "differs from the generated file"},
		{"committed llms.txt emptied", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, llmsRel), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "differs from the generated file"},
		{"page retitled", func(t *testing.T, dir string) {
			llmsEditFile(t, dir, "docs/what-cdx-does-not-claim.md", replace("# What cdx does not claim", "# What cdx does not claim, renamed"))
		}, "differs from the generated file"},
		{"index description changed", func(t *testing.T, dir string) {
			llmsEditFile(t, dir, "docs/README.md", replace("| [cdx matrix reference](cdx-matrix.md) | ", "| [cdx matrix reference](cdx-matrix.md) | Planted. "))
		}, "differs from the generated file"},
		{"new how-to page added and indexed", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "docs", "how-to", "planted.md"), []byte("# Planted how-to\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			llmsEditFile(t, dir, "docs/README.md", replace("| [How to add a corpus case](how-to/corpus-cases.md) |", "| [how-to/planted.md](how-to/planted.md) | A planted page. |\n| [How to add a corpus case](how-to/corpus-cases.md) |"))
		}, "differs from the generated file"},
		{"listed page removed", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "docs", "how-to", "mcp-client.md")); err != nil {
				t.Fatal(err)
			}
		}, "differs from the generated file"},
		{"new page with no index row", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "docs", "planted-unindexed.md"), []byte("# Planted\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "has no row in the docs/README.md index"},
		{"new page in a directory with no section", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, "guides"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "guides", "planted.md"), []byte("# Planted\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "no section for"},
		{"positive control: a design note added (not listed)", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "docs", "internal", "design", "planted.md"), []byte("# Planted design note\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, ""},
		{"positive control: a spike retitled (not listed)", func(t *testing.T, dir string) {
			p := filepath.Join(dir, "docs", "internal", "spikes", "S4-sandbox-backend.md")
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, append([]byte("# Planted spike title\n"), b...), 0o644); err != nil {
				t.Fatal(err)
			}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := llmsCopyTree(t)
			tc.plant(t, dir)
			b, err := os.ReadFile(filepath.Join(dir, llmsRel))
			if err != nil {
				t.Fatal(err)
			}
			problems := llmsProblems(dir, string(b))
			if tc.want == "" {
				if len(problems) != 0 {
					t.Errorf("positive control reports problems: %q", problems)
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
