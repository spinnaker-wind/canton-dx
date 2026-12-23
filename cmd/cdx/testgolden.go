// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// This file implements "cdx test --golden PATH": compare the run's
// normalized report, byte for byte, with a committed golden file, and
// fail the run (exit 1) when they differ.
//
// Why it exists. A corpus scenario has no expectation block: its
// expected per-party visibility lives in the sibling
// <case>.normalized.golden.json (see the corpus golden.md files). The
// M1 criteria E1 and E2 count a case only when its observed views
// match that golden. Before this flag the compare existed only inside
// ./ci.sh, so "cdx test" itself exited 0 on a scenario whose Daml
// model had lost an observer. With --golden the check is part of the
// command an outside developer runs, and CI can call the same thing.
//
// What is compared. The golden is read once, before anything else
// runs, and kept in memory. After the run, the report is normalized
// and encoded exactly as --report writes it (artifact.WriteNormalized),
// and the two byte strings are compared with bytes.Equal. There is no
// tolerance, re-formatting or JSON-level compare: E2 asks for byte
// identity, and a looser compare could pass two reports that a later
// byte compare in CI would fail.
//
// What is not done. The compare never writes or updates the golden:
// goldens are authored by hand (corpus golden.md, "Do not produce this
// file from a test run"), so there is no update flag. The result is
// not added to the report either: the report must stay the pure
// normalized run, or a report written with --golden could never equal
// its own golden.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Next-step sentences for --golden errors, in the style of
// testreport.go: each ends a message and tells the user what to do.
const (
	nextGoldenPath  = "Check the --golden path; it must name the committed normalized golden file."
	nextGoldenOther = "Use different files for --golden and --report; --report would overwrite the golden."
)

// maxGoldenDiffLines is how many changed lines the stderr summary of a
// golden mismatch shows at most. Eight is enough to see the first
// change in context and short enough not to bury the rest of the run's
// output; the full difference is one "diff" of the --report file away.
const maxGoldenDiffLines = 8

// maxGoldenLineBytes is how many bytes of one changed line the summary
// shows before cutting it with "...". Report lines are short indented
// JSON; this bound only matters for a hostile or broken golden.
const maxGoldenLineBytes = 160

// maxGoldenLCSCells bounds the work of the line diff: the
// longest-common-subsequence table has (golden lines + 1) x (report
// lines + 1) cells. Four million cells is 16 MiB of int32 and well
// under a second; the corpus goldens are under 200 lines. Above the
// bound the summary falls back to the first differing line only.
const maxGoldenLCSCells = 4_000_000

// readGolden reads the --golden file before anything else runs, so a
// wrong path fails in milliseconds instead of after a build and a
// sandbox run (the same reason checkReportPath runs first).
//
// path is the --golden value as typed; empty means no compare and
// returns nil, 0, nil. reportPath is the --report value (may be
// empty), checked so the run cannot overwrite the golden it is
// compared with.
//
// The read goes through safeio.ReadFile with the file's directory as
// the root, so a symbolic link, a FIFO, a directory or anything that is
// not a regular file is refused without blocking, and the size is
// capped at artifact.MaxWriteBytes, the largest report cdx can write
// (a larger file can never match).
//
// The first result is the golden bytes. The second is the exit code
// for an error: 4 (invalid input) when the path or the file is the
// problem (missing, refused, too large, empty, or the same file as
// --report), 2 (environment) when the file system fails a valid path
// (for example permission denied or an I/O error). The error names the
// path through safeio.DisplayPath and ends with what to do.
func readGolden(path, reportPath string) ([]byte, int, error) {
	if path == "" {
		return nil, 0, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, 2, goldenFail(path, strings.TrimRight(sanitize.String(err.Error()), "."), nextGoldenPath)
	}
	if reportPath != "" && sameFile(abs, reportPath) {
		return nil, 4, fmt.Errorf("the golden file %q is also the --report path. %s", safeio.DisplayPath(path), nextGoldenOther)
	}
	data, err := safeio.ReadFile(filepath.Dir(abs), filepath.Base(abs), artifact.MaxWriteBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, 4, goldenFail(path, "the file does not exist", nextGoldenPath)
	case errors.Is(err, safeio.ErrTooLarge):
		return nil, 4, goldenFail(path, fmt.Sprintf("the file is larger than %d bytes, the largest report cdx writes", artifact.MaxWriteBytes), nextGoldenPath)
	case errors.Is(err, safeio.ErrRefused):
		return nil, 4, goldenFail(path, "it is not a regular file that cdx can read (a symbolic link, a directory, or a special file)", nextGoldenPath)
	case err != nil:
		return nil, 2, goldenFail(path, strings.TrimRight(sanitize.String(safeio.CleanFSErr(err).Error()), "."), nextGoldenPath)
	case len(data) == 0:
		return nil, 4, goldenFail(path, "the file is empty", nextGoldenPath)
	}
	return data, 0, nil
}

// sameFile reports whether golden (absolute) and report name the same
// file: the same path after filepath.Abs and Clean, or, when both
// exist, the same file by os.SameFile (which also catches hard links).
func sameFile(golden, report string) bool {
	if r, err := filepath.Abs(report); err == nil && filepath.Clean(r) == filepath.Clean(golden) {
		return true
	}
	g, gerr := os.Stat(golden)
	r, rerr := os.Stat(report)
	return gerr == nil && rerr == nil && os.SameFile(g, r)
}

// goldenFail words a --golden read error as one sentence plus what to
// do next.
func goldenFail(path, what, next string) error {
	return fmt.Errorf("could not read the golden file %q: %s. %s", safeio.DisplayPath(path), what, next)
}

// normalizedBytes encodes r exactly as --report writes it: Normalize,
// then the deterministic JSON writer. The error is Normalize's or the
// writer's (for example safeio.ErrTooLarge).
func normalizedBytes(r artifact.Report) ([]byte, error) {
	var buf bytes.Buffer
	if err := artifact.WriteNormalized(&buf, r); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// sayGoldenResult prints the outcome of the compare on stderr and
// reports whether the report matched.
//
// golden is the file content from readGolden; got is the run's
// normalized report from normalizedBytes; path is the --golden value
// for the messages.
//
// On a match it prints one line. On a mismatch it prints a header line
// with the number of golden lines removed and report lines added, then
// at most maxGoldenDiffLines changed lines, each as
// "line N: - <golden text>" or "line N: + <report text>", where N is
// the 1-based line number in the file the text comes from. Every line
// shown is cleaned with safeio.DisplayPath (no control or
// bidirectional characters) and cut at maxGoldenLineBytes, because a
// golden file is input cdx does not trust.
func sayGoldenResult(stderr io.Writer, path string, golden, got []byte) bool {
	if bytes.Equal(golden, got) {
		testSay(stderr, fmt.Sprintf("the normalized report matches the golden file %q", safeio.DisplayPath(path)))
		return true
	}
	removed, added, lines := goldenDiff(golden, got)
	testSay(stderr, fmt.Sprintf("the normalized report does not match the golden file %q: %d golden line(s) removed, %d report line(s) added "+
		"(- is the golden, + is this run). Write the report with --report and diff it against the golden to see every change.",
		safeio.DisplayPath(path), removed, added))
	for _, l := range lines {
		testSay(stderr, l)
	}
	return false
}

// goldenDiff computes a line-level difference between golden and got.
//
// The first two results count the golden lines that are not in the
// longest common subsequence (removed) and the report lines that are
// not (added). The third result is the summary lines, at most
// maxGoldenDiffLines plus one closing "... N more changed line(s)"
// line, in file order.
//
// The diff is the classic longest-common-subsequence edit script,
// which is exact and simple; the corpus reports are small, so its
// quadratic cost does not matter. When the table would exceed
// maxGoldenLCSCells, it reports only the first line that differs by
// position, and counts every golden and report line from there on as
// removed and added: still correct, only less precise.
func goldenDiff(golden, got []byte) (removed, added int, lines []string) {
	// a and b are the golden and report split into lines, without the
	// newline; a trailing newline does not add an empty last line.
	a, b := splitLines(golden), splitLines(got)
	// edits is the edit script: each entry is one changed line.
	type edit struct {
		// del is true for a golden line removed, false for a report
		// line added.
		del bool
		// line is the 1-based line number in its own file.
		line int
		// text is the line's text.
		text string
	}
	var edits []edit
	if (len(a)+1)*(len(b)+1) > maxGoldenLCSCells {
		// i is the first line index at which the two files differ.
		i := 0
		for i < len(a) && i < len(b) && a[i] == b[i] {
			i++
		}
		for j := i; j < len(a); j++ {
			edits = append(edits, edit{true, j + 1, a[j]})
		}
		for j := i; j < len(b); j++ {
			edits = append(edits, edit{false, j + 1, b[j]})
		}
	} else {
		// lcs[i][j] is the length of the longest common subsequence
		// of a[i:] and b[j:].
		lcs := make([][]int32, len(a)+1)
		for i := range lcs {
			lcs[i] = make([]int32, len(b)+1)
		}
		for i := len(a) - 1; i >= 0; i-- {
			for j := len(b) - 1; j >= 0; j-- {
				if a[i] == b[j] {
					lcs[i][j] = lcs[i+1][j+1] + 1
				} else {
					lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
				}
			}
		}
		// i and j walk a and b along one longest common subsequence.
		i, j := 0, 0
		for i < len(a) || j < len(b) {
			switch {
			case i < len(a) && j < len(b) && a[i] == b[j]:
				i, j = i+1, j+1
			case j == len(b) || (i < len(a) && lcs[i+1][j] >= lcs[i][j+1]):
				edits = append(edits, edit{true, i + 1, a[i]})
				i++
			default:
				edits = append(edits, edit{false, j + 1, b[j]})
				j++
			}
		}
	}
	for _, e := range edits {
		if e.del {
			removed++
		} else {
			added++
		}
		if len(lines) < maxGoldenDiffLines {
			// sign marks the side: - golden, + this run.
			sign := "+"
			if e.del {
				sign = "-"
			}
			lines = append(lines, fmt.Sprintf("line %d: %s %s", e.line, sign, clipLine(safeio.DisplayPath(e.text))))
		}
	}
	if n := len(edits) - len(lines); n > 0 {
		lines = append(lines, fmt.Sprintf("... %d more changed line(s)", n))
	}
	return removed, added, lines
}

// splitLines splits b at "\n". A final newline ends the last line
// rather than starting an empty one; an empty input has no lines.
func splitLines(b []byte) []string {
	s := strings.TrimSuffix(string(b), "\n")
	if s == "" && len(b) <= 1 {
		return nil
	}
	return strings.Split(s, "\n")
}

// clipLine cuts s to at most maxGoldenLineBytes bytes, on a rune
// boundary, and marks a cut with "...".
func clipLine(s string) string {
	if len(s) <= maxGoldenLineBytes {
		return s
	}
	// n is the cut point, moved back to the start of a rune.
	n := maxGoldenLineBytes
	for n > 0 && !isRuneStart(s[n]) {
		n--
	}
	return s[:n] + "..."
}

// isRuneStart reports whether c can begin a UTF-8 encoding (it is not
// a continuation byte 10xxxxxx).
func isRuneStart(c byte) bool { return c&0xC0 != 0x80 }
