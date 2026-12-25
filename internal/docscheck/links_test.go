// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Internal link and anchor check (milestone M5, slice M5-S5, criterion
// M5-X4 of ADR 0011: "Every relative link and `#anchor` in tracked
// Markdown resolves to an existing file and heading").
//
// WHICH PAGES. Every Markdown file of the repository (any letter case of
// .md or .markdown, see isMarkdown), found by walking the tree from the
// repository root (see linkPages). Unlike the snippet harness, nothing is
// excluded: ADRs, design notes, spikes, corpus notes and package notes are
// read on GitHub too, and a dead link there is as broken as anywhere else.
// Directories whose name starts with "." are not entered (.git, and the
// ignored build output .daml of the corpus cases) and neither is
// node_modules; no tracked Markdown file lives in one, which
// TestLinkScopeCoversTrackedMarkdown checks against `git ls-files` when git
// is available. Walking the tree, and not asking git, keeps the check
// working in a source archive without .git, and makes the scope fail
// closed: a new page is checked the moment it exists.
//
// WHICH LINKS. The text a reader does not see as Markdown is removed first
// with stripHiddenMarkdown (index_test.go): fenced and indented code
// blocks, inline code spans, raw HTML blocks and HTML comments. In what is
// left, these are collected:
//
//   - inline links and images: [text](target), [text](<target>) and the
//     same with a title, [text](target "title");
//   - reference definitions: [label]: target, at most three spaces in;
//   - full and collapsed references, [text][label] and [label][], whose
//     label must have a definition on the same page (an undefined label
//     renders as literal brackets, a link that silently is not one).
//
// A shortcut reference, a lone [label], is not checked: it cannot be told
// apart from bracketed prose such as "steps[]". No page uses one today.
//
// HOW A TARGET IS CHECKED. A target with a URL scheme (https:, mailto:,
// ...) or that starts with "//" is external and skipped. Otherwise the
// part before the first "#" is a path (percent-decoded; a "?query" is
// dropped) and the part after it an anchor:
//
//  1. The path is resolved against the directory of the page, or against
//     the repository root when it starts with "/" (as GitHub does). A path
//     that leaves the repository root is a problem, whether or not
//     something exists there.
//  2. An empty path means the page itself. Otherwise the file or directory
//     must exist (a directory link shows the tree on GitHub).
//  3. An anchor on a Markdown file must be the GitHub slug of one of its
//     headings (see headingSlugs). An anchor on another file must be a
//     GitHub line anchor, L<n> or L<n>-L<m>, within the file's line count.
//     An anchor on a directory is a problem.
//
// GITHUB SLUGS. GitHub gives every heading of a rendered page an id made
// by the github-slugger algorithm: take the text of the rendered heading
// (code span contents kept, link and emphasis markup removed), lower-case
// it, delete every character that is not a letter, a digit, a combining
// mark, "_", "-" or a space, and turn each space into "-". When that slug
// was already given on the page, "-1", "-2", ... is appended (the first
// free one). githubSlug and headingSlugs implement exactly that, for ATX
// headings (# ...) and setext headings (a line underlined with === or
// ---) that are visible Markdown. An explicit HTML anchor (<a id=...>)
// that occupies a whole line outside fenced code and HTML comments is
// also an anchor (explicitHTMLAnchors); SITE-14 keeps one legacy fragment
// that way in docs/installation.md. Any other HTML anchor is not
// recognised, and a link to it is reported (fail closed).
//
// PLANTED TWINS. TestLinkPlantedTwins overlays planted pages on the real
// tree (linkProblems takes an overlay of page texts, so no copy of the
// repository is made) and requires each defect to be reported: a missing
// file, a bad anchor on the same page and on another page, a path that
// leaves the repository, a broken image, an undefined reference label, a
// broken reference definition, a line anchor past the end of a file, an
// anchor on a directory and a broken link on a new page in a new
// directory. Positive controls show that valid links, a valid "-1"
// duplicate-heading anchor, directory links, external links and links
// inside code spans, fences and HTML comments are not reported.
//
// No test here calls t.Parallel (independent security review #399 INFO-3). Nothing is run;
// the tests only read files.

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// mdInlineLink matches an inline link or image, [text](target) with an
// optional <...> around the target and an optional title, and captures
// the target (group 1 for <...>, group 2 otherwise). As in mdLink
// (index_test.go) the text may not contain brackets and the opening "["
// may not be escaped.
var mdInlineLink = regexp.MustCompile(`(?:^|[^\\])\[[^\[\]]*\]\(\s*(?:<([^<>\n]*)>|([^()\s<>]+))(?:\s+(?:"[^"\n]*"|'[^'\n]*'|\([^()\n]*\)))?\s*\)`)

// mdRefDef matches a reference definition line, [label]: target, and
// captures the label and the target (group 2 for <...>, group 3
// otherwise).
var mdRefDef = regexp.MustCompile(`(?m)^ {0,3}\[([^\[\]]+)\]:[ \t]*(?:<([^<>\n]*)>|(\S+))`)

// mdRefUse matches a full or collapsed reference, [text][label] or
// [label][], and captures the text and the label.
var mdRefUse = regexp.MustCompile(`(?:^|[^\\\]])\[([^\[\]]+)\]\[([^\[\]]*)\]`)

// lineAnchor matches a GitHub line anchor, L12 or L12-L20.
var lineAnchor = regexp.MustCompile(`^L([1-9][0-9]*)(?:-L([1-9][0-9]*))?$`)

// atxHeading matches an ATX heading line and captures its text, without
// the closing sequence of "#".
var atxHeading = regexp.MustCompile(`^ {0,3}#{1,6}(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)

// headingLinkMarkup matches a link or a reference at the start of heading
// text, [text](target) or [text][label], and captures the text.
var headingLinkMarkup = regexp.MustCompile(`^\[([^\[\]]*)\](?:\([^()]*\)|\[[^\[\]]*\])?`)

// headingTagOrAutolink matches an HTML tag or an autolink (<scheme:...>)
// at the start of heading text.
var headingTagOrAutolink = regexp.MustCompile(`^<(?:/?[A-Za-z][A-Za-z0-9-]*[^<>]*|[a-zA-Z][a-zA-Z0-9+.-]*:[^<>\s]*)>`)

// setextUnderline matches the underline of a setext heading.
var setextUnderline = regexp.MustCompile(`^ {0,3}(?:=+|-+)[ \t]*$`)

// linkPages returns every Markdown file under dir (see the file comment),
// as sorted slash paths relative to dir.
func linkPages(dir string) ([]string, error) {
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
		pages = append(pages, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(pages)
	return pages, err
}

// normLabel normalizes a reference label as CommonMark compares labels:
// case-folded, inner whitespace collapsed to one space, trimmed.
func normLabel(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// renderHeadingText returns the text GitHub renders for the inline
// Markdown of a heading: code span contents kept as written, link and
// image markup reduced to their text, HTML tags dropped, backslash
// escapes resolved, and emphasis delimiters ("*", "~~", and "_" that is
// not inside a word) removed.
func renderHeadingText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", s[i+1]) >= 0:
			b.WriteByte(s[i+1])
			i += 2
		case c == '`':
			n := runLen(s[i:], '`')
			end := strings.Index(s[i+n:], strings.Repeat("`", n))
			if end < 0 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
			code := s[i+n : i+n+end]
			if len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
				code = code[1 : len(code)-1]
			}
			b.WriteString(code)
			i += n + end + n
		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			i++ // an image: keep its alt text, as for a link
		case c == '[':
			if m := headingLinkMarkup.FindStringSubmatch(s[i:]); m != nil {
				b.WriteString(renderHeadingText(m[1]))
				i += len(m[0])
				continue
			}
			b.WriteByte(c)
			i++
		case c == '<':
			if m := headingTagOrAutolink.FindString(s[i:]); m != "" {
				if strings.Contains(m, ":") && !strings.ContainsAny(m[1:2], "/") && !strings.Contains(m, " ") {
					b.WriteString(m[1 : len(m)-1]) // an autolink shows its URL
				}
				i += len(m)
				continue
			}
			b.WriteByte(c)
			i++
		case c == '*':
			i++
		case c == '~' && i+1 < len(s) && s[i+1] == '~':
			i += 2
		case c == '_':
			prevWord := i > 0 && isWordByte(s[i-1])
			nextWord := i+1 < len(s) && isWordByte(s[i+1])
			if prevWord && nextWord {
				b.WriteByte(c) // intraword, as in snake_case: literal
			}
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// isWordByte reports whether c is an ASCII letter or digit, or a byte of
// a multi-byte UTF-8 character (treated as a letter).
func isWordByte(c byte) bool {
	return c >= 0x80 || (c|0x20) >= 'a' && (c|0x20) <= 'z' || c >= '0' && c <= '9'
}

// githubSlug returns the github-slugger slug of rendered heading text,
// before the duplicate suffix: lower-cased, every character that is not
// a letter, a digit, a mark, "_", "-" or a space removed, and each space
// turned into "-".
func githubSlug(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// headingSlugs returns the anchors GitHub gives the visible headings of a
// page, in order, with the duplicate suffixes of github-slugger.
//
// Which headings are visible is decided by stripHiddenMarkdown itself, so
// the two checks never disagree on what is code or a comment: every
// candidate heading line (an ATX heading, or the line above a setext
// underline) is replaced by a unique placeholder word, the page is
// stripped, and a heading counts when its placeholder survives. A
// placeholder line is ordinary paragraph text to the scanner, as the
// heading line was (a line that starts with "#" cannot open a fence, an
// HTML block or an indented code block).
func headingSlugs(text string) []string {
	lines := strings.Split(text, "\n")
	type cand struct{ text string }
	var cands []cand
	placed := make([]string, len(lines))
	copy(placed, lines)
	for i, l := range lines {
		h := ""
		switch {
		case atxHeading.MatchString(l):
			h = atxHeading.FindStringSubmatch(l)[1]
		case i+1 < len(lines) && setextUnderline.MatchString(lines[i+1]) && setextText(l):
			h = strings.TrimSpace(l)
		default:
			continue
		}
		indent := l[:len(l)-len(strings.TrimLeft(l, " "))]
		placed[i] = indent + fmt.Sprintf("cdxheadingplaceholder%dx", len(cands))
		if atxHeading.MatchString(l) {
			placed[i] = indent + "# " + strings.TrimSpace(placed[i])
		}
		cands = append(cands, cand{h})
	}
	visible := stripHiddenMarkdown(strings.Join(placed, "\n"))
	seen := map[string]int{}
	var out []string
	for k, c := range cands {
		if !strings.Contains(visible, "cdxheadingplaceholder"+strconv.Itoa(k)+"x") {
			continue
		}
		base := githubSlug(strings.TrimSpace(renderHeadingText(c.text)))
		slug := base
		for {
			if _, used := seen[slug]; !used {
				break
			}
			seen[base]++
			slug = base + "-" + strconv.Itoa(seen[base])
		}
		seen[slug] = 0
		out = append(out, slug)
	}
	return out
}

// setextText reports whether l can be the text line of a setext heading:
// not blank, indented by at most three spaces, and not a line that
// belongs to another block (a list item, a table row, a block quote, an
// ATX heading or a thematic break).
func setextText(l string) bool {
	t := strings.TrimSpace(l)
	if t == "" || len(l)-len(strings.TrimLeft(l, " ")) > 3 {
		return false
	}
	for _, p := range []string{"- ", "* ", "+ ", "|", ">", "#"} {
		if strings.HasPrefix(t, p) {
			return false
		}
	}
	if regexp.MustCompile(`^[0-9]{1,9}[.)]( |$)`).MatchString(t) || setextUnderline.MatchString(l) {
		return false
	}
	return true
}

// linkStats counts what linkProblems checked, so the real-tree test can
// prove it is not vacuous.
type linkStats struct {
	pages, relative, anchors, external int
}

// linkProblems checks every link of every Markdown page under dir (see
// the file comment). overlay maps repository-relative page paths to page
// texts that replace (or add) pages, for the planted twins; a target is
// found when it is an overlay page or exists under dir. It returns one
// message per problem, sorted.
func linkProblems(dir string, overlay map[string]string) ([]string, linkStats, error) {
	var st linkStats
	pages, err := linkPages(dir)
	if err != nil {
		return nil, st, err
	}
	for p := range overlay {
		if !contains(pages, p) {
			pages = append(pages, p)
		}
	}
	sort.Strings(pages)
	read := func(rel string) (string, error) {
		if t, ok := overlay[rel]; ok {
			return t, nil
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		return string(b), err
	}
	// stat reports whether rel exists, and whether it is a directory.
	stat := func(rel string) (exists, isDir bool) {
		if _, ok := overlay[rel]; ok {
			return true, false
		}
		prefix := rel + "/"
		for p := range overlay {
			if strings.HasPrefix(p, prefix) {
				return true, true
			}
		}
		fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return false, false
		}
		return true, fi.IsDir()
	}
	slugCache := map[string][]string{}
	var problems []string
	for _, page := range pages {
		st.pages++
		text, err := read(page)
		if err != nil {
			return nil, st, err
		}
		visible := stripHiddenMarkdown(text)
		var targets []string
		for _, m := range mdInlineLink.FindAllStringSubmatch(visible, -1) {
			targets = append(targets, m[1]+m[2])
		}
		defs := map[string]bool{}
		for _, m := range mdRefDef.FindAllStringSubmatch(visible, -1) {
			defs[normLabel(m[1])] = true
			targets = append(targets, m[2]+m[3])
		}
		for _, m := range mdRefUse.FindAllStringSubmatch(visible, -1) {
			label := m[2]
			if label == "" {
				label = m[1]
			}
			if !defs[normLabel(label)] {
				problems = append(problems, fmt.Sprintf("%s: reference [%s][%s] has no definition [%s]: on this page, so it renders as plain text, not a link", page, m[1], m[2], label))
			}
		}
		for _, target := range targets {
			p := linkTargetProblem(page, target, &st, stat, read, slugCache)
			if p != "" {
				problems = append(problems, fmt.Sprintf("%s: link %q: %s", page, target, p))
			}
		}
	}
	sort.Strings(problems)
	return problems, st, nil
}

// linkTargetProblem checks one link target of page and returns "" or the
// reason it is broken. stat and read see the overlay; slugs caches the
// heading slugs of each page.
func linkTargetProblem(page, target string, st *linkStats, stat func(string) (bool, bool), read func(string) (string, error), slugs map[string][]string) string {
	if strings.HasPrefix(target, "//") {
		st.external++
		return ""
	}
	if u, err := url.Parse(target); err == nil && u.Scheme != "" {
		st.external++
		return ""
	}
	rawPath, anchor, hasAnchor := strings.Cut(target, "#")
	rawPath, _, _ = strings.Cut(rawPath, "?")
	p, err := url.PathUnescape(rawPath)
	if err != nil {
		return "the path is not valid percent-encoding"
	}
	if a, err := url.PathUnescape(anchor); err == nil {
		anchor = a
	}
	st.relative++
	rel := page
	isDir := false
	if p != "" {
		joined := path.Join(path.Dir(page), p)
		if strings.HasPrefix(p, "/") {
			joined = path.Clean(strings.TrimPrefix(p, "/"))
		}
		if joined == ".." || strings.HasPrefix(joined, "../") {
			return "the path leaves the repository root"
		}
		var ok bool
		ok, isDir = stat(joined)
		if !ok {
			return fmt.Sprintf("%s does not exist", joined)
		}
		rel = joined
	}
	if !hasAnchor {
		return ""
	}
	st.anchors++
	switch {
	case isDir || rel == ".":
		return fmt.Sprintf("an anchor on the directory %s cannot be checked; link a file", rel)
	case !isMarkdown(rel):
		m := lineAnchor.FindStringSubmatch(anchor)
		if m == nil {
			return fmt.Sprintf("%s is not a Markdown page, so #%s must be a GitHub line anchor (L<n> or L<n>-L<m>)", rel, anchor)
		}
		text, err := read(rel)
		if err != nil {
			return err.Error()
		}
		n := strings.Count(text, "\n")
		if !strings.HasSuffix(text, "\n") && text != "" {
			n++
		}
		for _, g := range m[1:] {
			if g == "" {
				continue
			}
			if v, _ := strconv.Atoi(g); v > n {
				return fmt.Sprintf("line anchor #%s is past the end of %s (%d lines)", anchor, rel, n)
			}
		}
		return ""
	}
	s, ok := slugs[rel]
	if !ok {
		text, err := read(rel)
		if err != nil {
			return err.Error()
		}
		s = headingSlugs(text)
		// SITE-14 keeps a legacy fragment as an explicit HTML anchor
		// (<a id="...">) on its own line. GitHub and the built site both
		// honour that id, so a link to it resolves even though it is not a
		// heading. Anchors inside fenced code or HTML comments do not count.
		s = append(s, explicitHTMLAnchors(text)...)
		slugs[rel] = s
	}
	if !contains(s, anchor) {
		return fmt.Sprintf("%s has no heading with the GitHub anchor #%s", rel, anchor)
	}
	return ""
}

// explicitHTMLAnchors returns the ids of explicit HTML anchors that occupy
// a whole line, outside fenced code blocks, outside HTML comments and
// outside indented code blocks. A line indented by four or more columns
// (a tab counts as advancing to the next multiple of four, as in
// CommonMark) is rendered as code, so an anchor on such a line is not a
// real anchor and is not recognised. Only id values made of letters,
// digits, "_" and "-" are accepted, which is the character set GitHub
// heading anchors use. An anchor written any other way is not recognised,
// so a link to it is still reported.
func explicitHTMLAnchors(text string) []string {
	var out []string
	inFence := false
	var fenceChar byte
	fenceLen := 0
	inComment := false
	anchorLine := regexp.MustCompile(`^<a\s+(?:id|name)="([A-Za-z0-9_-]+)"\s*>\s*</a>\s*$`)
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if inComment {
			if strings.Contains(line, "-->") {
				inComment = false
			}
			continue
		}
		if inFence {
			if len(line) >= fenceLen && line[0] == fenceChar && strings.Trim(line, string(fenceChar)) == "" {
				inFence = false
			}
			continue
		}
		if len(line) >= 3 && (line[0] == '`' || line[0] == '~') {
			n := 0
			for n < len(line) && line[n] == line[0] {
				n++
			}
			if n >= 3 {
				inFence, fenceChar, fenceLen = true, line[0], n
				continue
			}
		}
		if strings.HasPrefix(line, "<!--") {
			if !strings.Contains(line, "-->") {
				inComment = true
			}
			continue
		}
		// Check the indentation of the raw line before trimming: trimming
		// would hide a four-space or tab indent that makes the line code.
		if indent, _ := leadingColumns(raw); indent >= 4 {
			continue
		}
		if m := anchorLine.FindStringSubmatch(line); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// TestInternalLinksResolve checks every link of every Markdown page of
// this checkout.
func TestInternalLinksResolve(t *testing.T) {
	problems, st, err := linkProblems(root(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
	// Non-vacuous: the scope and the number of checked links must be of
	// the size of the docs (75 pages, about 340 relative links and 40
	// anchors when this test was written).
	if st.pages < 60 || st.relative < 250 || st.anchors < 30 || st.external < 50 {
		t.Errorf("link check looks vacuous: %+v", st)
	}
	t.Logf("checked %d pages: %d relative links (%d with an anchor), %d external links skipped", st.pages, st.relative, st.anchors, st.external)
}

// TestLinkScopeCoversTrackedMarkdown checks that the tree walk of
// linkPages finds every Markdown file that git tracks, so no tracked page
// hides in a skipped directory. It is skipped (and says so) when git or
// the .git directory is not available, for example in a source archive.
func TestLinkScopeCoversTrackedMarkdown(t *testing.T) {
	dir := root(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("SKIPPED: git is not installed")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Skip("SKIPPED: not a git checkout")
	}
	out, err := exec.Command("git", "-C", dir, "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("SKIPPED: git ls-files failed: %v", err)
	}
	pages, err := linkPages(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range strings.Split(string(out), "\x00") {
		if f == "" || !isMarkdown(f) {
			continue
		}
		n++
		if !contains(pages, f) {
			t.Errorf("%s is tracked by git but not found by linkPages", f)
		}
	}
	if n < 60 {
		t.Errorf("git ls-files lists only %d Markdown files", n)
	}
}

// TestGitHubSlug pins githubSlug and renderHeadingText against anchors
// that GitHub gives these headings.
func TestGitHubSlug(t *testing.T) {
	for _, tc := range []struct{ heading, want string }{
		{"The `MCPGODEBUG` refusal", "the-mcpgodebug-refusal"},
		{"What `cdx test` does with assertions today", "what-cdx-test-does-with-assertions-today"},
		{"The derived view and `steps[].derived` (M3 S10)", "the-derived-view-and-stepsderived-m3-s10"},
		{"`not_visible` and snake_case stay", "not_visible-and-snake_case-stay"},
		{"*Bold*, _em_ and ~~gone~~", "bold-em-and-gone"},
		{"[A link](other.md) in a heading", "a-link-in-a-heading"},
		{"Timed quickstart ≤ 10 min", "timed-quickstart--10-min"},
		{"Café über naïve", "café-über-naïve"},
		{"A.B/C: d?", "abc-d"},
		{"M5-X4 -- links", "m5-x4----links"},
		{"Escaped \\*star\\*", "escaped-star"},
		{"Tag <code>x</code> gone", "tag-x-gone"},
	} {
		if got := githubSlug(strings.TrimSpace(renderHeadingText(tc.heading))); got != tc.want {
			t.Errorf("slug(%q) = %q, want %q", tc.heading, got, tc.want)
		}
	}
}

// TestHeadingSlugs pins the heading scan: duplicate suffixes, setext
// headings, closing hashes, and headings hidden in code or comments.
func TestHeadingSlugs(t *testing.T) {
	page := "# Notes\n\n## Setup\n\ntext\n\n## Setup ##\n\nSetup\n-----\n\nSetup-1\n=======\n\n" +
		"```sh\n# not a heading\n```\n\n<!--\n# hidden\n-->\n\n    # indented code\n\n- item\n---\n"
	got := headingSlugs(page)
	want := []string{"notes", "setup", "setup-1", "setup-2", "setup-1-1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("headingSlugs = %q, want %q", got, want)
	}
}

// TestLinkPlantedTwins plants one defect at a time on top of the real
// tree and requires linkProblems to report it; the controls must report
// nothing.
func TestLinkPlantedTwins(t *testing.T) {
	dir := root(t)
	page := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	cookbook := page("docs/cookbook.md")
	const dupPage = "# Planted\n\n## Setup\n\nfirst\n\n## Setup\n\nsecond\n"
	for _, tc := range []struct {
		name    string
		overlay map[string]string
		want    string // substring of the one expected problem; "" means none
	}{
		{"no plant", nil, ""},
		{"broken relative file link", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](no-such-page.md)\n"},
			"docs/no-such-page.md does not exist"},
		{"bad anchor on the same page", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](#no-such-heading)\n"},
			"docs/cookbook.md has no heading with the GitHub anchor #no-such-heading"},
		{"bad anchor on another page", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](scenario-format.md#no-such-heading)\n"},
			"docs/scenario-format.md has no heading with the GitHub anchor #no-such-heading"},
		{"path that leaves the repository", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](../../outside)\n"},
			"the path leaves the repository root"},
		{"root-relative path that leaves the repository", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](/../outside.md)\n"},
			"the path leaves the repository root"},
		{"broken image", map[string]string{"docs/cookbook.md": cookbook + "\n![planted](img/no-such.png)\n"},
			"docs/img/no-such.png does not exist"},
		{"broken link with a title", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](no-such-page.md \"title\")\n"},
			"docs/no-such-page.md does not exist"},
		{"broken link in angle brackets", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](<no such page.md>)\n"},
			"docs/no such page.md does not exist"},
		{"broken reference definition", map[string]string{"docs/cookbook.md": cookbook + "\n[planted][p]\n\n[p]: no-such-page.md\n"},
			"docs/no-such-page.md does not exist"},
		{"undefined reference label", map[string]string{"docs/cookbook.md": cookbook + "\n[planted][nowhere]\n"},
			"has no definition [nowhere]:"},
		{"line anchor past the end of a file", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](../go.mod#L99999)\n"},
			"line anchor #L99999 is past the end of go.mod"},
		{"word anchor on a non-Markdown file", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](../go.mod#module)\n"},
			"must be a GitHub line anchor"},
		{"anchor on a directory", map[string]string{"docs/cookbook.md": cookbook + "\n[planted](reference/#x)\n"},
			"an anchor on the directory docs/reference"},
		{"duplicate heading suffix that does not exist", map[string]string{"docs/planted.md": dupPage + "\n[x](#setup-2)\n"},
			"docs/planted.md has no heading with the GitHub anchor #setup-2"},
		{"broken link on a new page in a new directory", map[string]string{"docs/tutorials/planted.md": "# Planted\n\n[x](../no-such-page.md)\n"},
			"docs/no-such-page.md does not exist"},
		{"broken link in a block quote", map[string]string{"docs/cookbook.md": cookbook + "\n> see [planted](no-such-page.md)\n"},
			"docs/no-such-page.md does not exist"},
		// Positive controls.
		{"control: valid relative link and code-span heading anchor", map[string]string{"docs/cookbook.md": cookbook + "\n[ok](scenario-format.md#expect) and [ok](../README.md)\n"}, ""},
		{"control: valid duplicate-heading -1 anchor", map[string]string{"docs/planted.md": dupPage + "\n[x](#setup-1) [y](#setup) [z](planted.md#setup-1)\n"}, ""},
		{"control: directory link, root-relative link, line anchor", map[string]string{"docs/cookbook.md": cookbook + "\n[d](reference/) [r](/docs/README.md) [l](../go.mod#L1)\n"}, ""},
		{"control: valid reference link", map[string]string{"docs/cookbook.md": cookbook + "\n[ok][Ref Label] and [ref label][]\n\n[ref label]: scenario-format.md#invariants\n"}, ""},
		{"control: external links skipped", map[string]string{"docs/cookbook.md": cookbook + "\n[a](https://example.invalid/x.md#y) [b](mailto:x@example.invalid) [c](//example.invalid/z)\n"}, ""},
		{"control: links in code, fences and comments ignored", map[string]string{"docs/cookbook.md": cookbook +
			"\n`[x](missing.md)`\n\n```text\n[x](missing.md)\n```\n\n<!-- [x](missing.md) -->\n\n    [x](missing.md)\n"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems, _, err := linkProblems(dir, tc.overlay)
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

// TestExplicitHTMLAnchors covers the explicit HTML anchor parser: which
// whole-line anchors are recognised, and which are ignored because
// Markdown renders them as code, as a comment, or as quoted text.
func TestExplicitHTMLAnchors(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"column-0 id anchor with double quotes", `<a id="install-from-the-v013-release"></a>`, []string{"install-from-the-v013-release"}},
		{"column-0 name anchor", `<a name="legacy-name"></a>`, []string{"legacy-name"}},
		{"up to three leading spaces is still HTML", `   <a id="three-spaces"></a>`, []string{"three-spaces"}},
		{"single quotes are not recognised", `<a id='single'></a>`, nil},
		{"extra attributes are not recognised", `<a id="extra" class="x"></a>`, nil},
		{"four-space indented code block", "text\n\n    <a id=\"four-spaces\"></a>\n", nil},
		{"tab-indented code block", "text\n\n\t<a id=\"tab\"></a>\n", nil},
		{"space then tab reaches four columns", " \t<a id=\"space-tab\"></a>\n", nil},
		{"backtick fenced code block", "```html\n<a id=\"fenced\"></a>\n```\n", nil},
		{"tilde fenced code block", "~~~\n<a id=\"tilde\"></a>\n~~~\n", nil},
		{"HTML comment block", "<!--\n<a id=\"comment\"></a>\n-->\n", nil},
		{"same-line HTML comment", "<!-- <a id=\"inline-comment\"></a> -->\n", nil},
		{"inline code line", "`<a id=\"code-span\"></a>`\n", nil},
		{"block quote", "> <a id=\"quoted\"></a>\n", nil},
		{"real anchor after closed fence, comment and indented code", "```\n<a id=\"hidden\"></a>\n```\n<!--\n<a id=\"also-hidden\"></a>\n-->\n    <a id=\"indented\"></a>\n<a id=\"real\"></a>\n", []string{"real"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := explicitHTMLAnchors(c.text)
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Errorf("explicitHTMLAnchors(%q) = %q, want %q", c.text, got, c.want)
			}
		})
	}
}
