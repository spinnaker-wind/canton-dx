// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Index-completeness check of docs/README.md (milestone M5, slice M5-S2,
// criterion M5-X1: "docs/README.md indexes every file under docs/").
//
// The public index docs/README.md lists the pages written for users and
// maintainers of cdx, but not the maintainer records under docs/internal/
// (architecture decision records, design notes and spike reports), which
// are listed in their own index, docs/internal/README.md. TestDocsIndexComplete
// checks both indexes:
//
//  1. every Markdown file under docs/ that is not under docs/internal/,
//     except docs/README.md itself, is the target of at least one link in
//     docs/README.md, and every Markdown file under docs/internal/, except
//     docs/internal/README.md itself, is the target of at least one link
//     in docs/internal/README.md;
//  1a. docs/README.md links to no file under docs/internal/;
//  2. every relative link in docs/README.md (a link that is not an
//     absolute URL, not a mail link and not a bare "#anchor") points to a
//     file that exists. This includes the one link that leaves docs/,
//     ../examples/vault-starter-privacy/README.md.
//
// TestDocsIndexPlantedTwins is the planted failing twin: it copies docs/
// and examples/ into a temporary directory, plants one defect at a time,
// and requires the same check function to report it. If a twin is not
// reported, the check is blind and the twin test fails.
//
// Slice M5-S3 applies the non-blocking follow-ups of the independent security review of
// PR #393 (M5-S2):
//
//   - LOW-1: link-shaped text inside an HTML comment (<!-- ... -->) or
//     inside a fenced code block (``` or ~~~) is not an index entry. Both
//     are removed from the index text before links are collected.
//   - LOW-2: a Markdown file is one whose extension is .md or .markdown in
//     any letter case (.md, .MD, .Md, .markdown, .MARKDOWN, ...), not only
//     lower-case .md.
//   - INFO-2: only a proper inline link [text](target) is an index entry;
//     a bare ](target) with no opening "[" before it is not.
//
// Slice M5-S4 applies the non-blocking follow-ups of the independent security review of
// PR #395 (M5-S3):
//
//   - LOW-1: link-shaped text inside an indented code block, an inline code
//     span or a raw HTML block (<pre> and the other CommonMark HTML block
//     kinds) is not an index entry either (see stripHiddenMarkdown).
//   - INFO-2: a literal "<!--" inside an inline code span is code, so it
//     no longer starts comment stripping and hides later rows.
//
// Not changed (INFO-1, fails closed): reference-style links and inline
// links with a title are still not recognised as index entries.

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// mdLink matches an inline Markdown link [text](target) and captures its
// target, the text between "](" and the next ")". The link text may not
// contain "[" or "]", and the opening "[" may not be escaped with a
// backslash, so a bare "](target)" in prose is not a link (INFO-2).
// An image ![alt](target) is matched too, because its alt text in brackets
// is a link-shaped reference to the target file.
var mdLink = regexp.MustCompile(`(?:^|[^\\])\[[^\[\]]*\]\(([^)\s]+)\)`)

// stripHiddenMarkdown returns index with every part removed that a
// CommonMark/GFM renderer does not show as an ordinary inline link, so that
// link-shaped text a reader does not see as a link is never collected as an
// index entry. It replaces stripCommentsAndFences of M5-S3; the history is:
//
//   - PR #393 LOW-1 (fixed in M5-S3): HTML comments and fenced code blocks
//     (``` or ~~~) are removed.
//   - PR #395 LOW-1 (fixed in M5-S4): indented code blocks, inline code
//     spans and raw HTML blocks (<pre>, <script>, <style>, <textarea>,
//     the CommonMark "type 6" block tags such as <div>, <details> or
//     <table>, a tag alone on its own line, <?...?>, <!X...> and
//     <![CDATA[...]]>) are removed too.
//   - PR #395 INFO-2 (fixed in M5-S4): a literal "<!--" inside an inline
//     code span is code, not the start of a comment, so it no longer hides
//     the rows after it.
//
// DESIGN. The text is scanned once, line by line, by a small state machine
// (the md* constants below). Each state decides which markers count, so a
// marker that belongs to another construct is literal text: a comment
// marker inside a fence, a fence marker inside a comment, a backtick inside
// a <pre> block, and so on. Lines that are ordinary paragraph text are not
// written out at once: they are collected in para until the paragraph ends
// (a blank line, a block that interrupts it, or the end of the text), and
// then stripInline removes the inline constructs, code spans and inline
// comments, from the whole paragraph. Doing that per paragraph and not per
// line is what lets a code span or an inline comment run over a line break,
// as CommonMark allows, without letting it run past a blank line, as
// CommonMark forbids.
//
// The block rules, checked in this order on a line in the normal state:
//
//  1. A blank line ends the paragraph.
//  2. A fence opener: three or more backticks or tildes after any
//     indentation (a backtick fence may not have a backtick in its info
//     string). The block ends at a line of the same character, at least
//     as long as the opener and with nothing else on it, indented by at
//     most three columns more than the opener, or at the end of the text.
//     CommonMark allows at most three spaces before an opener outside a
//     list; accepting any indentation also catches fences inside indented
//     list items, and where CommonMark would show the line as text instead
//     the result only hides more (fails closed, see below).
//  3. A raw HTML block, at most three columns of indentation, as in the
//     CommonMark spec section 4.6: types 1-5 run to the line that holds
//     their end marker (or to the end of the text), types 6 and 7 run to
//     the next blank line. Type 7 (any other tag alone on its line) cannot
//     interrupt a paragraph; the others can. An HTML comment that starts a
//     line is type 2: the whole lines up to and including the one with
//     "-->" are dropped.
//  4. An indented code block: a line indented by four or more columns
//     (a tab counts to the next multiple of four) that does not continue a
//     paragraph. It runs over following lines indented by four or more and
//     over blank lines, and ends at the first non-blank line indented by
//     less, which is then read normally.
//  5. Anything else is paragraph text.
//
// Block quote markers (">" with at most three spaces before it, and one
// optional space after it) are removed before these rules are applied, so
// a fence or a <pre> block inside a block quote is recognised as well.
//
// FAIL-CLOSED DEVIATIONS. The scanner is simpler than a full CommonMark
// parser. Every place where it differs, it hides text that a renderer would
// show, never the other way round, so the index check can only report a
// page as unlisted when it is in fact listed (a false red), never accept a
// page that is listed only in hidden text (a false green):
//
//   - list items are not tracked, so content indented by four or more
//     columns after a blank line inside a list item is read as an indented
//     code block, and a fence opener with more than three spaces of
//     indentation is accepted;
//   - an inline "<!--" with no "-->" in its paragraph hides everything up
//     to the next "-->" anywhere in the text, or to the end of the text,
//     where CommonMark would show it as literal text;
//   - HTML block starts are recognised by the shape of the line only.
//
// Kept text keeps its line breaks; dropped lines and dropped spans are
// replaced by nothing or by spaces, never joined to their neighbours, so a
// link can never be formed out of two pieces of kept text.
func stripHiddenMarkdown(index string) string {
	var out strings.Builder
	var para strings.Builder // paragraph lines not yet passed to stripInline
	state := mdNormal
	var fenceChar byte // the fence character of the open fence
	fenceLen := 0      // the length of the opening fence run
	fenceIndent := 0   // the indentation, in columns, of the opening fence
	htmlEnd := ""      // the lower-case end marker of an open HTML block of types 1-5

	// flush passes the collected paragraph to stripInline. An inline
	// comment that is still open at the end of the paragraph switches the
	// scanner to the comment state (fail closed, see above).
	flush := func() {
		if para.Len() == 0 {
			return
		}
		kept, open := stripInline(para.String())
		out.WriteString(kept)
		para.Reset()
		if open {
			state = mdComment
		}
	}

	for _, raw := range strings.SplitAfter(index, "\n") {
		if raw == "" {
			continue
		}
		line := strings.TrimSuffix(raw, "\n")
		content := stripQuoteMarkers(line)
		indent, rest := leadingColumns(content)
		blank := strings.TrimSpace(content) == ""

		switch state {
		case mdFence:
			if indent <= fenceIndent+3 && len(rest) >= fenceLen && rest[0] == fenceChar {
				n := runLen(rest, fenceChar)
				if n >= fenceLen && strings.TrimSpace(rest[n:]) == "" {
					state = mdNormal
				}
			}
			continue
		case mdComment:
			if strings.Contains(line, "-->") {
				state = mdNormal
			}
			continue
		case mdHTMLToEnd:
			if strings.Contains(strings.ToLower(line), htmlEnd) {
				state = mdNormal
			}
			continue
		case mdHTMLToBlank:
			if blank {
				state = mdNormal
				out.WriteString("\n")
			}
			continue
		case mdIndented:
			if blank || indent >= 4 {
				continue
			}
			state = mdNormal // this line is read normally below
		}

		// The normal state.
		if blank {
			flush()
			out.WriteString("\n")
			continue
		}
		if c := rest[0]; (c == '`' || c == '~') && runLen(rest, c) >= 3 {
			n := runLen(rest, c)
			if c != '`' || !strings.Contains(rest[n:], "`") {
				flush()
				if state == mdComment {
					continue
				}
				state, fenceChar, fenceLen, fenceIndent = mdFence, c, n, indent
				continue
			}
		}
		if indent <= 3 {
			if kind, end := htmlBlockStart(rest); kind != 0 && (kind != 7 || para.Len() == 0) {
				flush()
				if state == mdComment {
					continue
				}
				switch {
				case kind >= 6:
					state = mdHTMLToBlank
				case strings.Contains(strings.ToLower(rest[1:]), end):
					// The end marker is on the opening line: a one-line block.
				default:
					state, htmlEnd = mdHTMLToEnd, end
				}
				continue
			}
		}
		if indent >= 4 && para.Len() == 0 {
			state = mdIndented
			continue
		}
		para.WriteString(raw)
	}
	flush()
	return out.String()
}

// The states of stripHiddenMarkdown.
const (
	mdNormal      = iota // paragraph text, or between blocks
	mdFence              // inside a fenced code block
	mdComment            // inside an HTML comment that is not closed yet
	mdHTMLToEnd          // inside a raw HTML block of types 1-5, until htmlEnd
	mdHTMLToBlank        // inside a raw HTML block of types 6 or 7, until a blank line
	mdIndented           // inside an indented code block
)

// htmlBlockTags are the tag names of CommonMark HTML blocks of type 6
// (spec 0.31.2, section 4.6), which start a block that ends at a blank line.
var htmlBlockTags = map[string]bool{}

func init() {
	for _, n := range strings.Fields("address article aside base basefont blockquote body caption center col colgroup dd details dialog dir div dl dt fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hr html iframe legend li link main menu menuitem nav noframes ol optgroup option p param search section summary table tbody td tfoot th thead title tr track ul") {
		htmlBlockTags[n] = true
	}
}

// htmlTagLine matches a complete open or close tag alone on its line
// (CommonMark HTML block type 7), with optional attributes.
var htmlTagLine = regexp.MustCompile(`^(?:<[A-Za-z][A-Za-z0-9-]*(?:\s+[A-Za-z_:][A-Za-z0-9_.:-]*(?:\s*=\s*(?:[^\s"'=<>` + "`" + `]+|'[^']*'|"[^"]*"))?)*\s*/?>|</[A-Za-z][A-Za-z0-9-]*\s*>)\s*$`)

// htmlBlockStart reports whether s, a line with its indentation removed,
// starts a raw HTML block, and which CommonMark type (1-7; 0 means none).
// For types 1-5 it also returns the lower-case end marker of the block.
func htmlBlockStart(s string) (kind int, end string) {
	if s == "" || s[0] != '<' {
		return 0, ""
	}
	low := strings.ToLower(s)
	for _, tag := range []string{"pre", "script", "style", "textarea"} {
		if strings.HasPrefix(low, "<"+tag) {
			r := low[len(tag)+1:]
			if r == "" || r[0] == ' ' || r[0] == '\t' || r[0] == '>' {
				return 1, "</" + tag + ">"
			}
		}
	}
	switch {
	case strings.HasPrefix(s, "<!--"):
		return 2, "-->"
	case strings.HasPrefix(s, "<?"):
		return 3, "?>"
	case strings.HasPrefix(s, "<![CDATA["):
		return 5, "]]>"
	case len(s) > 2 && s[1] == '!' && isASCIILetter(s[2]):
		return 4, ">"
	}
	name := strings.TrimPrefix(low[1:], "/")
	n := 0
	for n < len(name) && (isASCIILetter(name[n]) || (n > 0 && name[n] >= '0' && name[n] <= '9')) {
		n++
	}
	if n > 0 && htmlBlockTags[name[:n]] {
		r := name[n:]
		if r == "" || r[0] == ' ' || r[0] == '\t' || r[0] == '>' || strings.HasPrefix(r, "/>") {
			return 6, ""
		}
	}
	if htmlTagLine.MatchString(s) {
		return 7, ""
	}
	return 0, ""
}

// isASCIILetter reports whether c is an ASCII letter.
func isASCIILetter(c byte) bool { return (c|0x20) >= 'a' && (c|0x20) <= 'z' }

// runLen returns how many times c repeats at the start of s.
func runLen(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

// leadingColumns returns the indentation of line in columns, with a tab
// advancing to the next multiple of four as in CommonMark, and the line
// without that indentation.
func leadingColumns(line string) (int, string) {
	col, i := 0, 0
	for ; i < len(line); i++ {
		switch line[i] {
		case ' ':
			col++
		case '\t':
			col += 4 - col%4
		default:
			return col, line[i:]
		}
	}
	return col, ""
}

// stripQuoteMarkers removes the block quote markers at the start of line:
// any number of ">" each with at most three spaces before it and one
// optional space after it.
func stripQuoteMarkers(line string) string {
	for {
		trim := strings.TrimLeft(line, " ")
		if len(line)-len(trim) > 3 || !strings.HasPrefix(trim, ">") {
			return line
		}
		line = strings.TrimPrefix(trim[1:], " ")
	}
}

// stripInline removes the inline constructs that hide link-shaped text from
// one paragraph p: code spans and HTML comments, scanned left to right so
// that whichever starts first wins (a "<!--" inside a code span is code,
// a backtick inside a comment is comment text).
//
//   - A code span opens at a run of n backticks that is not escaped with a
//     backslash and closes at the next run of exactly n backticks. If there
//     is no such run in the paragraph, the opening run is literal text.
//   - An inline comment runs from "<!--" to the next "-->". If there is no
//     "-->" in the paragraph, the rest of the paragraph is dropped and open
//     is true, so the caller keeps hiding text until a "-->" (fail closed).
//
// A removed span is replaced by spaces with its line breaks kept, so the
// text on either side of it never joins into a link.
func stripInline(p string) (kept string, open bool) {
	var b strings.Builder
	for i := 0; i < len(p); {
		switch {
		case p[i] == '\\' && i+1 < len(p) && p[i+1] == '`':
			b.WriteString(p[i : i+2]) // an escaped backtick is literal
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
				b.WriteString(p[i : i+n])
				i += n
				continue
			}
			b.WriteString(blankOut(p[i : closeAt+n]))
			i = closeAt + n
		case strings.HasPrefix(p[i:], "<!--"):
			j := strings.Index(p[i+4:], "-->")
			if j < 0 {
				b.WriteString(blankOut(p[i:]))
				return b.String(), true
			}
			end := i + 4 + j + 3
			b.WriteString(blankOut(p[i:end]))
			i = end
		default:
			b.WriteByte(p[i])
			i++
		}
	}
	return b.String(), false
}

// blankOut returns s with every byte except a line break replaced by a
// space.
func blankOut(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c != '\n' {
			b[i] = ' '
		}
	}
	return string(b)
}

// indexLinks returns the targets of every inline link in the index text,
// after the text a reader does not see as links is removed (see
// stripHiddenMarkdown), in order of appearance, with duplicates kept.
func indexLinks(index string) []string {
	var out []string
	for _, m := range mdLink.FindAllStringSubmatch(stripHiddenMarkdown(index), -1) {
		out = append(out, m[1])
	}
	return out
}

// isMarkdown reports whether name is a Markdown file name: its extension
// is .md or .markdown, compared without regard to letter case (LOW-2).
func isMarkdown(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".md" || ext == ".markdown"
}

// isExternal reports whether a link target is not a path in this
// repository: an absolute URL with a scheme (https:, mailto:, ...), a
// protocol-relative URL ("//host/..."), or a bare anchor ("#section").
func isExternal(target string) bool {
	if strings.HasPrefix(target, "#") || strings.HasPrefix(target, "//") {
		return true
	}
	u, err := url.Parse(target)
	return err == nil && u.Scheme != ""
}

// publicIndexRel is the public documentation index, and internalDir is the
// directory of maintainer records (architecture decision records, design
// notes and spike reports) with its own index internalIndexRel.
const (
	publicIndexRel   = "docs/README.md"
	internalDir      = "docs/internal"
	internalIndexRel = "docs/internal/README.md"
)

// isInternalRecord reports whether rel, a repository-relative slash path,
// is docs/internal itself or lies under it.
func isInternalRecord(rel string) bool {
	return rel == internalDir || strings.HasPrefix(rel, internalDir+"/")
}

// indexLinksOf reads the index at indexRel under root and returns, for
// every relative link in it, the repository-relative slash path it points
// to (resolved against the index's own directory, with any "#anchor" or
// "?query" removed and percent escapes decoded), mapped to the link
// target as written, which the problem messages quote. External links are
// left out. problems receives one message per link that does not point to
// an existing file.
func indexLinksOf(root, indexRel string) (linked map[string]string, problems []string, err error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(indexRel)))
	if err != nil {
		return nil, nil, err
	}
	linked = map[string]string{}
	for _, target := range indexLinks(string(data)) {
		if isExternal(target) {
			continue
		}
		file := target
		if i := strings.IndexAny(file, "#?"); i >= 0 {
			file = file[:i]
		}
		if unescaped, err := url.PathUnescape(file); err == nil {
			file = unescaped
		}
		rel := path.Clean(path.Join(path.Dir(indexRel), file))
		if _, seen := linked[rel]; !seen {
			linked[rel] = target
		}
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("%s links to %s, which does not exist", indexRel, target))
		case info.IsDir():
			problems = append(problems, fmt.Sprintf("%s links to %s, which is a directory, not a file", indexRel, target))
		}
	}
	return linked, problems, nil
}

// indexProblems checks the documentation indexes under root, a directory
// laid out like the repository root (it holds docs/ and, for the link
// that leaves docs/, examples/). It returns one message per problem, in
// a stable order, and an error only when a directory cannot be read.
//
// The rules are:
//
//  1. every relative link in docs/README.md points to a file that exists;
//  2. docs/README.md links to no file under docs/internal/, not even to
//     docs/internal/README.md, so the public index does not list or lead
//     to the maintainer records;
//  3. every Markdown file under docs/ that is not under docs/internal/,
//     except docs/README.md itself, is linked from docs/README.md;
//  4. docs/internal/README.md exists, and every relative link in it
//     points to a file that exists;
//  5. every Markdown file under docs/internal/, except
//     docs/internal/README.md itself, is linked from
//     docs/internal/README.md.
//
// Rules 3 and 5 together keep the completeness guarantee: no Markdown
// file under docs/ is left unindexed.
func indexProblems(root string) ([]string, error) {
	linked, problems, err := indexLinksOf(root, publicIndexRel)
	if err != nil {
		return nil, err
	}

	// Rule 2: the public index must not link into docs/internal/.
	var publicTargets []string
	for rel := range linked {
		publicTargets = append(publicTargets, rel)
	}
	sort.Strings(publicTargets)
	for _, rel := range publicTargets {
		if isInternalRecord(rel) {
			problems = append(problems, fmt.Sprintf("%s links to %s, which is under %s/; list maintainer records in %s instead", publicIndexRel, linked[rel], internalDir, internalIndexRel))
		}
	}

	// Rules 4 and 5: the internal index.
	internalLinked := map[string]string{}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(internalIndexRel))); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		problems = append(problems, fmt.Sprintf("%s does not exist; it must list every Markdown file under %s/", internalIndexRel, internalDir))
	} else {
		var internalProblems []string
		internalLinked, internalProblems, err = indexLinksOf(root, internalIndexRel)
		if err != nil {
			return nil, err
		}
		problems = append(problems, internalProblems...)
	}

	// Rules 3 and 5: every Markdown file under docs/ is listed in its index.
	docsDir := filepath.Join(root, "docs")
	err = filepath.WalkDir(docsDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !isMarkdown(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case rel == publicIndexRel || rel == internalIndexRel:
			return nil
		case isInternalRecord(rel):
			if _, ok := internalLinked[rel]; !ok {
				problems = append(problems, fmt.Sprintf("%s is not listed in %s", rel, internalIndexRel))
			}
		default:
			if _, ok := linked[rel]; !ok {
				problems = append(problems, fmt.Sprintf("%s is not listed in %s", rel, publicIndexRel))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(problems)
	return problems, nil
}

// TestDocsIndexComplete checks the real docs/README.md of this checkout.
func TestDocsIndexComplete(t *testing.T) {
	problems, err := indexProblems(root(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

// copyTree copies the directory src to dst, regular files only.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestDocsIndexPlantedTwins plants one defect at a time in a temporary
// copy of docs/ (plus examples/, the target of the link that leaves
// docs/) and checks that indexProblems reports it. The unplanted copy
// must report nothing, so a twin failure is caused by the plant.
func TestDocsIndexPlantedTwins(t *testing.T) {
	src := root(t)
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, dir string) // changes the copy under dir
		want  string                         // substring of the expected problem; "" means no problem
	}{
		{"unplanted copy", func(t *testing.T, dir string) {}, ""},
		{"unindexed page in docs/", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "planted-unindexed.md"), "# planted\n")
		}, "docs/planted-unindexed.md is not listed in docs/README.md"},
		{"unindexed page in a subdirectory", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "internal", "spikes", "planted-unindexed.md"), "# planted\n")
		}, "docs/internal/spikes/planted-unindexed.md is not listed in docs/internal/README.md"},
		{"unindexed page in a new subdirectory", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, "docs", "planted-dir"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "docs", "planted-dir", "page.md"), "# planted\n")
		}, "docs/planted-dir/page.md is not listed in docs/README.md"},
		{"indexed page deleted, link left behind", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "docs", "cookbook.md")); err != nil {
				t.Fatal(err)
			}
		}, "docs/README.md links to cookbook.md, which does not exist"},
		{"broken link added to the index", func(t *testing.T, dir string) {
			appendIndex(t, dir, "| [planted-missing.md](planted-missing.md) | planted |\n")
		}, "docs/README.md links to planted-missing.md, which does not exist"},
		{"broken link into a subdirectory", func(t *testing.T, dir string) {
			appendIndex(t, dir, "| [internal/adr/9999-planted.md](internal/adr/9999-planted.md) | planted |\n")
		}, "docs/README.md links to internal/adr/9999-planted.md, which does not exist"},
		{"broken link that leaves docs/", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "examples", "vault-starter-privacy", "README.md")); err != nil {
				t.Fatal(err)
			}
		}, "docs/README.md links to ../examples/vault-starter-privacy/README.md, which does not exist"},
		{"link to a directory", func(t *testing.T, dir string) {
			appendIndex(t, dir, "| [internal/spikes/](internal/spikes/) | planted |\n")
		}, "docs/README.md links to internal/spikes/, which is a directory, not a file"},
		// LOW-1: a page whose only link is inside an HTML comment is not listed.
		{"unindexed page linked only inside an HTML comment", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "planted-comment.md"), "# planted\n")
			appendIndex(t, dir, "<!-- | [planted-comment.md](planted-comment.md) | planted | -->\n")
		}, "docs/planted-comment.md is not listed in docs/README.md"},
		{"unindexed page linked only inside a multi-line HTML comment", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "planted-comment2.md"), "# planted\n")
			appendIndex(t, dir, "<!--\n| [planted-comment2.md](planted-comment2.md) | planted |\n-->\n")
		}, "docs/planted-comment2.md is not listed in docs/README.md"},
		{"index row removed, same link only inside a backtick code fence", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\n```markdown\n| [upstream-watch.md](upstream-watch.md) | planted |\n```\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		{"index row removed, same link only inside a tilde code fence", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\n~~~markdown\n| [upstream-watch.md](upstream-watch.md) | planted |\n~~~\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		{"index row removed, same link only inside an unclosed code fence", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\n```markdown\n| [upstream-watch.md](upstream-watch.md) | planted |\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		// INFO-2: a bare ](target) without "[text]" is not an index entry.
		{"index row removed, same target only as a bare ](target) in prose", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\nSee ](upstream-watch.md) for details.\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		// LOW-2: Markdown extensions other than lower-case .md are checked too.
		{"unindexed .MD page (upper-case extension)", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "planted-upper.MD"), "# planted\n")
		}, "docs/planted-upper.MD is not listed in docs/README.md"},
		{"unindexed .markdown page", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "planted-long.markdown"), "# planted\n")
		}, "docs/planted-long.markdown is not listed in docs/README.md"},
		{"unindexed .Markdown page in a subdirectory", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "internal", "spikes", "planted-mixed.Markdown"), "# planted\n")
		}, "docs/internal/spikes/planted-mixed.Markdown is not listed in docs/internal/README.md"},
		// PR #395 LOW-1 (M5-S4): a row that exists only inside an indented
		// code block, an inline code span or a raw HTML block is not listed.
		{"index row removed, same link only inside a 4-space indented code block", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\n\n    | [upstream-watch.md](upstream-watch.md) | planted |\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		{"index row removed, same link only inside an inline code span", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\n`| [upstream-watch.md](upstream-watch.md) | planted |`\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		{"index row removed, same link only inside a <pre> block", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\n<pre>\n| [upstream-watch.md](upstream-watch.md) | planted |\n</pre>\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		{"index row removed, same link only inside a <div> block", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\n<div>\n| [upstream-watch.md](upstream-watch.md) | planted |\n</div>\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		{"index row removed, same link only inside a fence in a block quote", func(t *testing.T, dir string) {
			removeIndexRow(t, dir, "](upstream-watch.md)")
			appendIndex(t, dir, "\n> ~~~\n> | [upstream-watch.md](upstream-watch.md) | planted |\n> ~~~\n")
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
		// PR #395 INFO-2 (M5-S4): a "<!--" inside a code span at the top of
		// the index must not hide the rows below it.
		{"comment marker inside a code span above the table hides nothing", func(t *testing.T, dir string) {
			p := filepath.Join(dir, "docs", "README.md")
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, p, "A literal `<!--` in a code span.\n\n"+string(b))
		}, ""},
		{"broken link only inside an indented code block, a code span or a <pre> block is not checked", func(t *testing.T, dir string) {
			appendIndex(t, dir, "\n\n    [gone.md](gone.md)\n\n`[gone2.md](gone2.md)`\n\n<pre>\n[gone3.md](gone3.md)\n</pre>\n")
		}, ""},
		// Positive controls: text hidden in a comment or a fence must not be
		// reported as a broken link, and a non-Markdown file is out of scope.
		{"broken link only inside an HTML comment is not checked", func(t *testing.T, dir string) {
			appendIndex(t, dir, "<!-- [gone.md](gone.md) -->\n")
		}, ""},
		{"broken link only inside a code fence is not checked", func(t *testing.T, dir string) {
			appendIndex(t, dir, "\n```\n[gone.md](gone.md)\n```\n")
		}, ""},
		{"non-Markdown file added is out of scope", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "planted.txt"), "planted\n")
		}, ""},
		{"index row removed, page left in place", func(t *testing.T, dir string) {
			p := filepath.Join(dir, "docs", "README.md")
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			var keep []string
			removed := 0
			for _, l := range strings.Split(string(b), "\n") {
				if strings.Contains(l, "](upstream-watch.md)") {
					removed++
					continue
				}
				keep = append(keep, l)
			}
			if removed != 1 {
				t.Fatalf("want one index row linking upstream-watch.md, removed %d", removed)
			}
			writeFile(t, p, strings.Join(keep, "\n"))
		}, "docs/upstream-watch.md is not listed in docs/README.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			copyTree(t, filepath.Join(src, "docs"), filepath.Join(dir, "docs"))
			copyTree(t, filepath.Join(src, "examples"), filepath.Join(dir, "examples"))
			tc.plant(t, dir)
			problems, err := indexProblems(dir)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(problems) != 0 {
					t.Errorf("unplanted copy reports problems: %q", problems)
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

// writeFile writes a fixture file or fails the test.
func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// removeIndexRow removes the one row of the copied docs/README.md that
// contains marker, and fails the test unless exactly one row was removed.
func removeIndexRow(t *testing.T, dir, marker string) {
	t.Helper()
	p := filepath.Join(dir, "docs", "README.md")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var keep []string
	removed := 0
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, marker) {
			removed++
			continue
		}
		keep = append(keep, l)
	}
	if removed != 1 {
		t.Fatalf("want one index row containing %s, removed %d", marker, removed)
	}
	writeFile(t, p, strings.Join(keep, "\n"))
}

// appendIndex adds a line to the end of the copied docs/README.md.
func appendIndex(t *testing.T, dir, line string) {
	t.Helper()
	p := filepath.Join(dir, "docs", "README.md")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, string(b)+line)
}

// TestIndexLinksExternal pins which link targets are treated as outside
// the repository and therefore not checked for existence.
func TestIndexLinksExternal(t *testing.T) {
	for target, want := range map[string]bool{
		"https://example.com/a.md":   true,
		"mailto:someone@example.com": true,
		"#section":                   true,
		"//example.com/a.md":         true,
		"cookbook.md":                false,
		"../examples/x/README.md":    false,
		"internal/adr/0011-m5-docs-release-dry-run.md#x": false,
	} {
		if got := isExternal(target); got != want {
			t.Errorf("isExternal(%q) = %v, want %v", target, got, want)
		}
	}
	got := indexLinks("| [a](a.md) | [b](b/c.md#d) |\n")
	if strings.Join(got, ",") != "a.md,b/c.md#d" {
		t.Errorf("indexLinks = %q", got)
	}
}

// TestIndexLinksSkipCommentsFencesAndBareTargets pins the link collection
// after the PR #393 follow-ups: link-shaped text in HTML comments and in
// fenced code blocks is ignored (LOW-1), a bare ](target) is not a link
// (INFO-2), and ordinary links, including one after a closed fence, are
// still collected.
func TestIndexLinksSkipCommentsFencesAndBareTargets(t *testing.T) {
	for _, tc := range []struct {
		name  string
		index string
		want  string
	}{
		{"plain links", "| [a](a.md) | [b](b/c.md#d) |\n", "a.md,b/c.md#d"},
		{"image", "![alt](img.md)\n", "img.md"},
		{"one-line HTML comment", "[a](a.md) <!-- [b](b.md) -->\n", "a.md"},
		{"multi-line HTML comment", "<!--\n[b](b.md)\n-->\n[a](a.md)\n", "a.md"},
		{"unterminated HTML comment", "[a](a.md)\n<!--\n[b](b.md)\n", "a.md"},
		{"backtick fence", "[a](a.md)\n```\n[b](b.md)\n```\n[c](c.md)\n", "a.md,c.md"},
		{"tilde fence", "~~~md\n[b](b.md)\n~~~\n[a](a.md)\n", "a.md"},
		{"longer closing fence", "````\n```\n[b](b.md)\n`````\n[a](a.md)\n", "a.md"},
		{"shorter fence does not close", "````\n```\n[b](b.md)\n```\n", ""},
		{"comment markers inside a fence do not hide later links", "```\n<!--\n```\n[a](a.md)\n", "a.md"},
		{"fence markers inside a comment do not open a fence", "<!--\n```\n-->\n[a](a.md)\n", "a.md"},
		{"bare target", "](a.md) and [b](b.md)\n", "b.md"},
		{"escaped bracket", "\\[a](a.md) [b](b.md)\n", "b.md"},
		// PR #395 LOW-1 (M5-S4): indented code blocks, inline code spans and
		// raw HTML blocks hide link-shaped text too.
		{"4-space indented code block", "[a](a.md)\n\n    [b](b.md)\n\n[c](c.md)\n", "a.md,c.md"},
		{"tab-indented code block", "[a](a.md)\n\n\t[b](b.md)\n", "a.md"},
		{"indented code block at the start of the text", "    [b](b.md)\n[a](a.md)\n", "a.md"},
		{"indented code block runs over blank lines", "\n    [b](b.md)\n\n    [c](c.md)\n[a](a.md)\n", "a.md"},
		{"indented line that continues a paragraph is not code", "[a](a.md)\n    [b](b.md)\n", "a.md,b.md"},
		{"inline code span", "`[b](b.md)` [a](a.md)\n", "a.md"},
		{"double-backtick code span holding a backtick", "`` x ` [b](b.md) `` [a](a.md)\n", "a.md"},
		{"code span over a line break", "`x\n[b](b.md)` [a](a.md)\n", "a.md"},
		{"code span does not run past a blank line", "`x\n\n[b](b.md)\n", "b.md"},
		{"unmatched backtick is literal", "`[a](a.md)\n", "a.md"},
		{"runs of different length do not close a span", "``[a](a.md)`\n", "a.md"},
		{"escaped backtick does not open a span", "\\`[a](a.md)\\`\n", "a.md"},
		{"code span in the link text keeps the link", "[`a`](a.md)\n", "a.md"},
		{"pre block", "<pre>\n[b](b.md)\n</pre>\n[a](a.md)\n", "a.md"},
		{"pre block, upper case with an attribute", "<PRE class=\"x\">\n[b](b.md)\n</PRE>\n[a](a.md)\n", "a.md"},
		{"one-line pre block", "<pre>[b](b.md)</pre>\n[a](a.md)\n", "a.md"},
		{"unclosed pre block runs to the end", "[a](a.md)\n<pre>\n[b](b.md)\n", "a.md"},
		{"pre block interrupts a paragraph", "[a](a.md)\n<pre>\n[b](b.md)\n</pre>\n", "a.md"},
		{"script, style and textarea blocks", "<script>\n[b](b.md)\n</script>\n<style>\n[c](c.md)\n</style>\n<textarea>\n[d](d.md)\n</textarea>\n[a](a.md)\n", "a.md"},
		{"div block ends at a blank line", "<div>\n[b](b.md)\n\n[a](a.md)\n", "a.md"},
		{"details block ends at a blank line", "<details>\n<summary>x</summary>\n[b](b.md)\n\n[a](a.md)\n", "a.md"},
		{"tag alone on its line opens a block", "\n<span>\n[b](b.md)\n\n[a](a.md)\n", "a.md"},
		{"tag alone on its line does not interrupt a paragraph", "x\n<span>\n[a](a.md)\n", "a.md"},
		{"inline pre inside a paragraph is not a block", "text <pre>[a](a.md)</pre>\n", "a.md"},
		{"CDATA, processing instruction and declaration blocks", "<![CDATA[\n[b](b.md)\n]]>\n<?x\n[c](c.md)\n?>\n<!X\n[d](d.md)\n>\n[a](a.md)\n", "a.md"},
		{"comment that starts a line hides its whole end line", "<!-- x --> [b](b.md)\n[a](a.md)\n", "a.md"},
		{"tilde fence inside a block quote", "> ~~~\n> [b](b.md)\n> ~~~\n[a](a.md)\n", "a.md"},
		{"fence indented inside a list item", "- item\n    ```\n    [b](b.md)\n    ```\n[a](a.md)\n", "a.md"},
		{"deeply indented closing line does not close a fence", "```\n        ```\n[b](b.md)\n```\n[a](a.md)\n", "a.md"},
		// PR #395 INFO-2 (M5-S4): "<!--" inside a code span is code.
		{"comment marker inside a code span does not hide later links", "`<!--` [a](a.md)\n\n[b](b.md)\n", "a.md,b.md"},
		{"unterminated inline comment hides the rest (fails closed)", "x <!-- [b](b.md)\n\n[c](c.md)\n", ""},
		{"backtick inside a comment does not open a span", "x <!-- ` --> [a](a.md) `\n", "a.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(indexLinks(tc.index), ","); got != tc.want {
				t.Errorf("indexLinks(%q) = %q, want %q", tc.index, got, tc.want)
			}
		})
	}
}

// TestIsMarkdown pins which file names count as Markdown (LOW-2).
func TestIsMarkdown(t *testing.T) {
	for name, want := range map[string]bool{
		"a.md": true, "a.MD": true, "a.Md": true,
		"a.markdown": true, "a.MARKDOWN": true, "a.Markdown": true,
		"a.txt": false, "a.mdx": false, "md": false, "a.md.txt": false,
	} {
		if got := isMarkdown(name); got != want {
			t.Errorf("isMarkdown(%q) = %v, want %v", name, got, want)
		}
	}
}

// removeInternalIndexRow removes the one row of the copied
// docs/internal/README.md that contains marker, and fails the test unless
// exactly one row was removed.
func removeInternalIndexRow(t *testing.T, dir, marker string) {
	t.Helper()
	p := filepath.Join(dir, "docs", "internal", "README.md")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var keep []string
	removed := 0
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, marker) {
			removed++
			continue
		}
		keep = append(keep, l)
	}
	if removed != 1 {
		t.Fatalf("want one internal index row containing %s, removed %d", marker, removed)
	}
	writeFile(t, p, strings.Join(keep, "\n"))
}

// appendInternalIndex adds a line to the end of the copied
// docs/internal/README.md.
func appendInternalIndex(t *testing.T, dir, line string) {
	t.Helper()
	p := filepath.Join(dir, "docs", "internal", "README.md")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, string(b)+line)
}

// TestDocsInternalIndexPlantedTwins plants one defect at a time in the
// split between the public index docs/README.md and the internal index
// docs/internal/README.md, and checks that indexProblems reports it. The
// unplanted copy must report nothing.
func TestDocsInternalIndexPlantedTwins(t *testing.T) {
	src := root(t)
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, dir string)
		want  string // substring of the expected problem; "" means no problem
	}{
		{"unplanted copy", func(t *testing.T, dir string) {}, ""},
		{"planted unindexed file under docs/internal/adr", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "internal", "adr", "planted-unindexed.md"), "# planted\n")
		}, "docs/internal/adr/planted-unindexed.md is not listed in docs/internal/README.md"},
		{"planted unindexed file directly under docs/internal", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "docs", "internal", "planted-top.MD"), "# planted\n")
		}, "docs/internal/planted-top.MD is not listed in docs/internal/README.md"},
		{"internal index row removed, file left in place", func(t *testing.T, dir string) {
			removeInternalIndexRow(t, dir, "](adr/0007-sandbox-backend.md)")
		}, "docs/internal/adr/0007-sandbox-backend.md is not listed in docs/internal/README.md"},
		{"internal index row removed, same link only inside an HTML comment", func(t *testing.T, dir string) {
			removeInternalIndexRow(t, dir, "](adr/0007-sandbox-backend.md)")
			appendInternalIndex(t, dir, "<!-- [adr/0007-sandbox-backend.md](adr/0007-sandbox-backend.md) -->\n")
		}, "docs/internal/adr/0007-sandbox-backend.md is not listed in docs/internal/README.md"},
		{"internal file listed only in the public index is still unindexed", func(t *testing.T, dir string) {
			removeInternalIndexRow(t, dir, "](adr/0007-sandbox-backend.md)")
			appendIndex(t, dir, "| [internal/adr/0007-sandbox-backend.md](internal/adr/0007-sandbox-backend.md) | planted |\n")
		}, "docs/internal/adr/0007-sandbox-backend.md is not listed in docs/internal/README.md"},
		{"internal index deleted", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "docs", "internal", "README.md")); err != nil {
				t.Fatal(err)
			}
		}, "docs/internal/README.md does not exist"},
		{"broken link in the internal index", func(t *testing.T, dir string) {
			appendInternalIndex(t, dir, "| [adr/9999-planted.md](adr/9999-planted.md) | planted |\n")
		}, "docs/internal/README.md links to adr/9999-planted.md, which does not exist"},
		{"public index links to an internal record", func(t *testing.T, dir string) {
			appendIndex(t, dir, "| [internal/adr/0008-pricefeed-cds.md](internal/adr/0008-pricefeed-cds.md) | planted |\n")
		}, "docs/README.md links to internal/adr/0008-pricefeed-cds.md, which is under docs/internal/"},
		{"public index links to the internal index", func(t *testing.T, dir string) {
			appendIndex(t, dir, "| [internal/README.md](internal/README.md) | planted |\n")
		}, "docs/README.md links to internal/README.md, which is under docs/internal/"},
		{"public index links to an internal record through a dotted path", func(t *testing.T, dir string) {
			appendIndex(t, dir, "| [spike](./internal/../internal/spikes/S5-time-control.md) | planted |\n")
		}, "docs/README.md links to ./internal/../internal/spikes/S5-time-control.md, which is under docs/internal/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			copyTree(t, filepath.Join(src, "docs"), filepath.Join(dir, "docs"))
			copyTree(t, filepath.Join(src, "examples"), filepath.Join(dir, "examples"))
			tc.plant(t, dir)
			problems, err := indexProblems(dir)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(problems) != 0 {
					t.Errorf("unplanted copy reports problems: %q", problems)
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
