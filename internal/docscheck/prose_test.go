// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Prose-hygiene check of user-facing Markdown (documentation proofreading
// gate). It uses only the Go standard library, so it adds no dependency.
//
// SCOPE. Every user-facing Markdown file: the root README.md, every
// Markdown file under docs/ except docs/internal/ (architecture decision
// records, design notes and spike reports for maintainers), and every
// Markdown file under examples/. The scope is found by walking the tree,
// so a new page is checked as soon as it exists.
//
// RULES, each reported as "file:line: rule: detail":
//
//  1. doubled-word: two identical words in a row, compared without regard
//     to case and separated only by spaces or tabs on one line, for example
//     "the the" or "The the". Only outside fenced code blocks and inline
//     code spans.
//  2. common-typo: a whole word (letters only, any case) that is in the
//     curated proseTypos table, for example "teh" or "recieve". Only
//     outside fenced code blocks, inline code spans, URLs and Markdown link
//     destinations. The table holds only misspellings that are not also
//     ordinary words, so a correct page is never flagged for a real word.
//  3. unclosed-fence: a fenced code block (three or more backticks or
//     tildes, indented by at most three spaces, as in CommonMark) that is
//     still open at the end of the file. The rest of such a page renders as
//     code, which hides its prose from readers and from other checks.
//  4. empty-link: an inline link or image whose destination is empty,
//     "[text]()" or "[text]( )", outside fenced code blocks and inline code
//     spans.
//
// HIDDEN TEXT. Before rules 1, 2 and 4 run, fenced code blocks are removed
// line by line (their line numbers are kept as blank lines), and inline code
// spans (a run of n backticks closed by the next run of exactly n
// backticks) are replaced by spaces. Rule 3 uses the same fence scanner.
//
// TestProseHygiene runs the check on the repository. TestProseHygieneChecks
// holds positive controls (each rule catches a planted defect) and negative
// controls (the same text inside fenced or inline code, and correct prose,
// is not reported).

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// proseTypos maps a common misspelling (lower case) to its correction.
var proseTypos = map[string]string{
	"teh": "the", "recieve": "receive", "seperate": "separate", "occured": "occurred",
	"occurence": "occurrence", "untill": "until", "wierd": "weird", "acheive": "achieve",
	"accomodate": "accommodate", "definately": "definitely", "enviroment": "environment",
	"existance": "existence", "goverment": "government", "independant": "independent",
	"neccessary": "necessary", "persistant": "persistent", "priviledge": "privilege",
	"publically": "publicly", "recomend": "recommend", "refered": "referred",
	"sucess": "success", "sucessful": "successful", "thier": "their", "wether": "whether",
	"widht": "width", "heigth": "height", "scenerio": "scenario", "visiblity": "visibility",
	"divulgance": "divulgence", "authroizer": "authorizer", "signitory": "signatory",
}

// proseFenceOpen matches a fence opener: up to three spaces, then three or
// more backticks or tildes, then the info string.
var proseFenceOpen = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})(.*)$")

// proseDoubledWord matches one word: a run of letters, not joined to a
// neighbouring letter, digit, underscore, apostrophe or hyphen (so
// "well-well" and "it's it's" parts are compared as written words only when
// they stand alone).
var proseDoubledWord = regexp.MustCompile(`[\p{L}]+(?:['-][\p{L}]+)*`)

// proseSpacesOrTabs matches a separator made only of spaces and tabs.
var proseSpacesOrTabs = regexp.MustCompile(`^[ \t]+$`)

// proseDoubledWords returns each pair of identical consecutive words on
// line, compared without regard to case. Words are found one by one, so
// overlapping candidates such as "a the the" are all examined.
func proseDoubledWords(line string) []string {
	var pairs []string
	locs := proseDoubledWord.FindAllStringIndex(line, -1)
	for i := 0; i+1 < len(locs); i++ {
		a := line[locs[i][0]:locs[i][1]]
		b := line[locs[i+1][0]:locs[i+1][1]]
		gap := line[locs[i][1]:locs[i+1][0]]
		if proseSpacesOrTabs.MatchString(gap) && strings.EqualFold(a, b) {
			pairs = append(pairs, a+" "+b)
		}
	}
	return pairs
}

// proseWord matches a run of ASCII letters.
var proseWord = regexp.MustCompile(`[A-Za-z]+`)

// proseURL matches a bare URL or a Markdown link destination.
var proseURL = regexp.MustCompile(`(?:[A-Za-z][A-Za-z0-9+.-]*://|mailto:)[^\s)>]+`)

// proseEmptyLink matches an inline link or image with an empty destination.
var proseEmptyLink = regexp.MustCompile(`\!?\[[^\[\]\n]*\]\([ \t]*\)`)

// proseMaskFences returns the lines of text with every line that belongs to
// a fenced code block (the opener, the body and the closer) replaced by an
// empty string, and reports whether a fence was still open at the end, with
// the 1-based line of its opener.
func proseMaskFences(text string) (lines []string, openLine int) {
	lines = strings.Split(text, "\n")
	fenceChar := byte(0)
	fenceLen := 0
	for i, l := range lines {
		m := proseFenceOpen.FindStringSubmatch(l)
		if fenceChar == 0 {
			if m != nil {
				// A backtick fence may not have a backtick in its info string.
				if m[2][0] == '`' && strings.Contains(m[3], "`") {
					continue
				}
				fenceChar, fenceLen, openLine = m[2][0], len(m[2]), i+1
				lines[i] = ""
			}
			continue
		}
		// Inside a fence: a closer is the same character, at least as long,
		// with nothing but spaces after it.
		if m != nil && m[2][0] == fenceChar && len(m[2]) >= fenceLen && strings.TrimSpace(m[3]) == "" {
			fenceChar = 0
			openLine = 0
		}
		lines[i] = ""
	}
	if fenceChar == 0 {
		openLine = 0
	}
	return lines, openLine
}

// proseMaskIndented blanks indented code blocks in lines (already
// fence-masked) in place: a line indented by four or more columns (a tab
// counts to the next multiple of four) that follows a blank line, or the
// start of the text, and does not continue a paragraph, together with the
// indented and blank lines after it. Command synopses such as
// "[--party PARTY]" are often written this way.
func proseMaskIndented(lines []string) {
	prevBlank := true
	inBlock := false
	for i, l := range lines {
		blank := strings.TrimSpace(l) == ""
		indent := 0
		for _, c := range l {
			if c != ' ' && c != '\t' {
				break
			}
			switch c {
			case ' ':
				indent++
			case '\t':
				indent += 4 - indent%4
			}
		}
		switch {
		case inBlock && (blank || indent >= 4):
			if !blank {
				lines[i] = ""
			}
		case !inBlock && indent >= 4 && prevBlank && !blank:
			inBlock = true
			lines[i] = ""
		default:
			inBlock = false
		}
		prevBlank = blank || lines[i] == ""
	}
}

// proseMaskInline replaces every inline code span in line by marker bytes.
func proseMaskInline(line string) string {
	b := []byte(line)
	i := 0
	for i < len(b) {
		if b[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(b) && b[j] == '`' {
			j++
		}
		n := j - i
		// Find the next run of exactly n backticks.
		k := j
		closed := -1
		for k < len(b) {
			if b[k] != '`' {
				k++
				continue
			}
			e := k
			for e < len(b) && b[e] == '`' {
				e++
			}
			if e-k == n {
				closed = e
				break
			}
			k = e
		}
		if closed < 0 {
			i = j
			continue
		}
		// The span is replaced by a marker byte, not by spaces, so that the
		// words on either side of a code span are not read as adjacent
		// ("status is <code> is" is not a doubled word).
		for x := i; x < closed; x++ {
			b[x] = 0
		}
		i = closed
	}
	return string(b)
}

// proseFindings checks one Markdown text and returns findings without the
// file name, as "line: rule: detail".
func proseFindings(text string) []string {
	var out []string
	lines, openLine := proseMaskFences(text)
	proseMaskIndented(lines)
	if openLine > 0 {
		out = append(out, fmt.Sprintf("%d: unclosed-fence: fenced code block opened here is not closed before the end of the file", openLine))
	}
	for i, raw := range lines {
		if raw == "" {
			continue
		}
		line := proseMaskInline(raw)
		ln := i + 1
		for _, pair := range proseDoubledWords(line) {
			out = append(out, fmt.Sprintf("%d: doubled-word: %q", ln, pair))
		}
		noURL := proseURL.ReplaceAllStringFunc(line, func(s string) string { return strings.Repeat(" ", len(s)) })
		// Also blank Markdown link destinations, ](dest).
		noURL = regexp.MustCompile(`\]\([^)\n]*\)`).ReplaceAllStringFunc(noURL, func(s string) string { return strings.Repeat(" ", len(s)) })
		for _, w := range proseWord.FindAllString(noURL, -1) {
			if fix, ok := proseTypos[strings.ToLower(w)]; ok {
				out = append(out, fmt.Sprintf("%d: common-typo: %q (did you mean %q?)", ln, w, fix))
			}
		}
		for _, m := range proseEmptyLink.FindAllString(line, -1) {
			out = append(out, fmt.Sprintf("%d: empty-link: %q", ln, m))
		}
	}
	sort.Strings(out)
	return out
}

// proseInScope reports whether a repository-relative slash path is a
// user-facing Markdown file checked by the prose-hygiene scan.
func proseInScope(rel string) bool {
	if !strings.EqualFold(filepath.Ext(rel), ".md") {
		return false
	}
	if rel == "README.md" {
		return true
	}
	if strings.HasPrefix(rel, "docs/internal/") {
		return false
	}
	return strings.HasPrefix(rel, "docs/") || strings.HasPrefix(rel, "examples/")
}

// proseScan walks repoRoot and returns sorted "file:line: rule: detail"
// findings for every in-scope page.
func proseScan(repoRoot string) ([]string, error) {
	var findings []string
	err := filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != repoRoot && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() || !proseInScope(rel) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, f := range proseFindings(string(data)) {
			findings = append(findings, rel+":"+f)
		}
		return nil
	})
	sort.Strings(findings)
	return findings, err
}

// TestProseHygiene fails when a user-facing Markdown page has a doubled
// word, a common typo, an unclosed fence or an empty link target.
func TestProseHygiene(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	findings, err := proseScan(root)
	if err != nil {
		t.Fatalf("prose scan failed: %v", err)
	}
	if len(findings) > 0 {
		t.Fatalf("found %d prose-hygiene problem(s):\n%s", len(findings), strings.Join(findings, "\n"))
	}
}

// TestProseHygieneChecks verifies each of the four rules with positive
// controls (planted defects are reported) and negative controls (the same
// text inside fenced or inline code, URLs, and correct prose are not).
func TestProseHygieneChecks(t *testing.T) {
	has := func(fs []string, rule string) bool {
		for _, f := range fs {
			if strings.Contains(f, ": "+rule+":") {
				return true
			}
		}
		return false
	}
	cases := []struct {
		name string
		text string
		rule string // rule expected; "" means no finding at all
	}{
		{"doubled word", "Check the the report.\n", "doubled-word"},
		{"doubled word different case", "Open The the file.\n", "doubled-word"},
		{"doubled word in fence", "```text\nthe the\n```\n", ""},
		{"doubled word in tilde fence", "~~~\nto to\n~~~\n", ""},
		{"doubled word in inline code", "Write `is is` here.\n", ""},
		{"doubled word across lines", "the\nthe\n", ""},
		{"not doubled substring", "that thatch and a an\n", ""},
		{"typo", "Please recieve the file.\n", "common-typo"},
		{"typo upper case", "Teh end.\n", "common-typo"},
		{"typo in fence", "```sh\necho seperate\n```\n", ""},
		{"typo in inline code", "The key `occured` is literal.\n", ""},
		{"typo inside URL", "See https://example.com/teh/path for details.\n", ""},
		{"typo inside link destination", "See [page](docs/visiblity.md).\n", ""},
		{"typo as part of longer word", "The theorem and successes hold.\n", ""},
		{"correct words", "The scenario shows visibility and divulgence.\n", ""},
		{"unclosed backtick fence", "Text\n```sh\ncdx test\n", "unclosed-fence"},
		{"unclosed tilde fence", "Text\n~~~\ncode\n", "unclosed-fence"},
		{"closed fences", "```sh\na\n```\n\n~~~\nb\n~~~\n", ""},
		{"longer closer closes", "````\n```\n````\n", ""},
		{"shorter closer does not close", "````\n```\n", "unclosed-fence"},
		{"empty link", "See [the guide]() now.\n", "empty-link"},
		{"empty link with space", "See [the guide]( ) now.\n", "empty-link"},
		{"empty image", "![diagram]()\n", "empty-link"},
		{"empty link in fence", "```text\n[x]()\n```\n", ""},
		{"empty link in inline code", "Write `[x]()` literally.\n", ""},
		{"normal link", "See [the guide](tour.md).\n", ""},
		{"grammar in indented code", "Text\n\n    cdx dry-run [--party PARTY] --choice CHOICE\n", ""},
		{"doubled word after indented code", "Text\n\n    code code\n\nthe the end\n", "doubled-word"},
	}
	for _, c := range cases {
		got := proseFindings(c.text)
		if c.rule == "" && len(got) != 0 {
			t.Errorf("%s: expected no finding, got %v", c.name, got)
		}
		if c.rule != "" && !has(got, c.rule) {
			t.Errorf("%s: expected %s, got %v", c.name, c.rule, got)
		}
	}

	// Scope controls.
	for rel, want := range map[string]bool{
		"README.md": true, "docs/tour.md": true, "docs/tutorials/01-first-privacy-scenario.md": true,
		"examples/vault-starter-privacy/README.md": true, "docs/internal/adr/0007-sandbox-backend.md": false,
		"CONTRIBUTING.md": false, "corpus/c11-mutation/README.md": false, "docs/tour.txt": false,
	} {
		if got := proseInScope(rel); got != want {
			t.Errorf("proseInScope(%q) = %v, want %v", rel, got, want)
		}
	}
}
