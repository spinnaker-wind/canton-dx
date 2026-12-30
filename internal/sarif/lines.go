// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sarif

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
)

// Line numbers for SARIF results and GitHub annotations.
//
// The runner does not record source positions, so report assertions
// have an empty Location and every result used to point at line 1.
// LocateLines fills Location with "line N" by scanning the scenario
// text for the step, expect key, party, template, or invariant that
// the assertion id names. The scan is textual, not a YAML parse: it
// looks for keys written in the usual block style. When it cannot find
// a confident match, Location stays empty and the result points at
// line 1, as documented in docs/how-to/run-in-ci.md.

var (
	// stepIDLine matches a step list item that starts with its id,
	// for example "  - id: create-note" or "  - id: \"create-note\"".
	stepIDLine = regexp.MustCompile("^\\s*-\\s+id:\\s*[\"']?([^\"'\\s#]+)")
	// topLevelKey matches a key at column 0, which ends the steps or
	// invariants block.
	topLevelKey = regexp.MustCompile("^[A-Za-z_]")
	// visibleID splits "<step>.expect.visible[Party][Template]" and
	// the not_visible form.
	visibleID = regexp.MustCompile(`^(.+)\.expect\.(not_visible|visible)\[([^\]]*)\]\[(.*)\]$`)
	// invariantID splits "invariants[N].never".
	invariantID = regexp.MustCompile(`^invariants\[([0-9]+)\]\.never$`)
)

// LocateLines returns a copy of rep whose assertions carry a Location
// line when src, the scenario file bytes, lets the line be found.
// Assertions that already have a Location are left unchanged.
func LocateLines(rep artifact.Report, src []byte) artifact.Report {
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	out := rep
	out.Assertions = make([]artifact.Assertion, len(rep.Assertions))
	copy(out.Assertions, rep.Assertions)
	for i := range out.Assertions {
		a := &out.Assertions[i]
		if strings.TrimSpace(a.Location) != "" {
			continue
		}
		if n := locateAssertion(lines, a.ID); n > 0 {
			a.Location = "line " + strconv.Itoa(n)
		}
	}
	return out
}

// locateAssertion returns the 1-based line for an assertion id, or 0.
func locateAssertion(lines []string, id string) int {
	if m := invariantID.FindStringSubmatch(id); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0
		}
		return nthInvariant(lines, n)
	}
	if m := visibleID.FindStringSubmatch(id); m != nil {
		start, end, ok := stepRange(lines, m[1])
		if !ok {
			return 0
		}
		return visibleLine(lines, start, end, m[2], m[3], m[4])
	}
	for _, suffix := range []string{".expect.fails", ".expect.authorizers", ".fails", ".observe", ".derived"} {
		if strings.HasSuffix(id, suffix) {
			step := strings.TrimSuffix(id, suffix)
			start, end, ok := stepRange(lines, step)
			if !ok {
				return 0
			}
			key := ""
			switch suffix {
			case ".expect.fails":
				key = "fails:"
			case ".expect.authorizers":
				key = "authorizers:"
			}
			if key != "" {
				if n := keyLine(lines, start, end, key); n > 0 {
					return n
				}
			}
			return start + 1
		}
	}
	return 0
}

// stepRange finds the step whose id is step and returns the index of
// its "- id:" line and the index one past its last line.
func stepRange(lines []string, step string) (int, int, bool) {
	for i, l := range lines {
		m := stepIDLine.FindStringSubmatch(l)
		if m == nil || m[1] != step {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if stepIDLine.MatchString(lines[j]) || topLevelKey.MatchString(lines[j]) {
				end = j
				break
			}
		}
		return i, end, true
	}
	return 0, 0, false
}

func indentOf(l string) int {
	return len(l) - len(strings.TrimLeft(l, " "))
}

func isCommentOrBlank(l string) bool {
	t := strings.TrimSpace(l)
	return t == "" || strings.HasPrefix(t, "#")
}

// keyLine returns the 1-based line of the first mapping key named key
// ("fails:", "visible:", ...) in lines[start:end], or 0.
func keyLine(lines []string, start, end int, key string) int {
	for j := start; j < end; j++ {
		t := strings.TrimSpace(lines[j])
		if t == key || strings.HasPrefix(t, key+" ") {
			return j + 1
		}
	}
	return 0
}

// visibleLine finds the line of template under party inside the
// visible or not_visible block of one step. It falls back to the
// party line, then to the visible/not_visible key line, then to the
// step line.
func visibleLine(lines []string, start, end int, kind, party, template string) int {
	key := kind + ":"
	k := -1
	for j := start; j < end; j++ {
		t := strings.TrimSpace(lines[j])
		if t == key || strings.HasPrefix(t, key+" ") {
			k = j
			break
		}
	}
	if k < 0 {
		return start + 1
	}
	keyIndent := indentOf(lines[k])
	blockEnd := end
	for j := k + 1; j < end; j++ {
		if isCommentOrBlank(lines[j]) {
			continue
		}
		if indentOf(lines[j]) <= keyIndent {
			blockEnd = j
			break
		}
	}
	partyKey := party + ":"
	quoted := "\"" + party + "\":"
	for j := k + 1; j < blockEnd; j++ {
		t := strings.TrimSpace(lines[j])
		if t != partyKey && !strings.HasPrefix(t, partyKey+" ") && !strings.HasPrefix(t, quoted) {
			continue
		}
		// The template may be on the party line (flow style) or on
		// following list lines indented deeper than the party.
		if containsTemplate(t, template) {
			return j + 1
		}
		pIndent := indentOf(lines[j])
		for m := j + 1; m < blockEnd; m++ {
			if isCommentOrBlank(lines[m]) {
				continue
			}
			if indentOf(lines[m]) <= pIndent {
				break
			}
			if containsTemplate(lines[m], template) {
				return m + 1
			}
		}
		return j + 1
	}
	return k + 1
}

// containsTemplate reports whether line contains template as a complete
// reference. The characters immediately before and after the match must
// not continue an identifier, so "M:T" does not match "M:TT", "XM:T",
// "M:T.Sub", or the package-qualified "pkg:M:T". An empty template never
// matches. Single quotes delimit YAML strings; a single quote following
// an unquoted template is a Daml identifier prime and therefore continues
// the identifier.
func containsTemplate(line, template string) bool {
	if template == "" {
		return false
	}
	// offset is where the next search starts; it advances past each
	// occurrence that is only part of a longer identifier.
	for offset := 0; offset <= len(line)-len(template); {
		// i is the position of the next textual occurrence within the
		// remaining part of the line.
		i := strings.Index(line[offset:], template)
		if i < 0 {
			return false
		}
		start := offset + i
		end := start + len(template)
		offset = start + 1

		// left and right are true when the corresponding side of the
		// occurrence is the edge of the line or a delimiter.
		left, right := true, true
		quoted := false
		if start > 0 {
			before, _ := utf8.DecodeLastRuneInString(line[:start])
			left = !isTemplateIdentRune(before)
			quoted = before == '\''
		}
		if end < len(line) {
			after, _ := utf8.DecodeRuneInString(line[end:])
			right = !isTemplateIdentRune(after)
			if after == '\'' && !quoted {
				right = false
			}
		}
		if left && right {
			return true
		}
	}
	return false
}

// isTemplateIdentRune reports whether r can be part of a template
// reference: letters, digits, combining marks, underscore, dot, colon
// (separating package, module, and template), hyphen, and the package
// name marker '#'.
func isTemplateIdentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) ||
		r == '_' || r == '.' || r == ':' || r == '-' || r == '#'
}

// nthInvariant returns the 1-based line of the n-th "- never:" item
// under the top-level invariants key (0-based n), or 0.
func nthInvariant(lines []string, n int) int {
	in := false
	seen := 0
	for i, l := range lines {
		if strings.HasPrefix(l, "invariants:") {
			in = true
			continue
		}
		if in && topLevelKey.MatchString(l) {
			return 0
		}
		if !in {
			continue
		}
		t := strings.TrimSpace(l)
		if t == "- never:" || strings.HasPrefix(t, "- never: ") {
			if seen == n {
				return i + 1
			}
			seen++
		}
	}
	return 0
}
