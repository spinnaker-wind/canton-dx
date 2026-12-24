// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Runs the command blocks of the M5-S9 how-to guides that need no sandbox
// (criterion M5-X2 of ADR 0011: each sh fence is run or tagged
// illustrative; outputs printed next to run blocks match).
//
//   - docs/how-to/new-project.md: the "cdx new" block, run by bash from the
//     repository root. It works in a fresh temporary directory and removes
//     it again, so the checkout is not changed.
//   - docs/how-to/explain-an-error.md: the three "cdx explain" blocks, run
//     by bash from the repository root.
//
// Each block names the binary as ./cdx or "$repo/cdx" (repo is the
// repository root). To run exactly the printed text, the test puts the
// binary built by the snippet harness at <root>/cdx for the duration of
// the run, unless a file is already there; a file that is already there is
// left alone and must be a regular file. The combined standard output and
// standard error of the block, which includes the "echo" of each exit
// code, is compared with the text blocks printed after it on the page.
//
// TestHowToRunPlantedTwins plants a wrong printed output and requires the
// comparison to fail.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// howToRun is one command block and the outputs printed after it.
type howToRun struct {
	name    string
	file    string
	anchor  string   // snippetRuns anchor of the sh block
	body    string   // exact body of the sh block
	printed int      // how many text blocks follow the sh block and hold its output
	want    []string // anchors of the text blocks that follow, in order; their bodies are the expected output
	exits   []string // the exit codes the block prints with echo, in order
}

var howToRuns = []howToRun{
	{
		name:    "new project",
		file:    "docs/how-to/new-project.md",
		anchor:  "cdx new demo-notes",
		body:    "work=$(mktemp -d)\n(\n  cd \"$work\"\n  cdx new demo-notes\n  echo \"exit $?\"\n  cdx new demo-notes\n  echo \"exit $?\"\n)\nrm -rf \"$work\"\n",
		want:    []string{`Created demo-notes/ from template "basic":`, `already exists in this directory`},
		printed: 2,
		exits:   []string{"0", "4"},
	},
	{
		name:    "explain a code",
		file:    "docs/how-to/explain-an-error.md",
		anchor:  "cdx explain CONTRACT_NOT_FOUND\n",
		body:    "cdx explain CONTRACT_NOT_FOUND\necho \"exit $?\"\n",
		printed: 1,
		want:    []string{"corpus: c05-divulgence"},
		exits:   []string{"0"},
	},
	{
		name:    "explain a file and standard input",
		file:    "docs/how-to/explain-an-error.md",
		anchor:  "cdx explain - < cmd/cdx/testdata/explain/CONTRACT_NOT_FOUND.txt",
		body:    "cdx explain cmd/cdx/testdata/explain/CONTRACT_NOT_FOUND.txt\necho \"exit $?\"\ncdx explain - < cmd/cdx/testdata/explain/CONTRACT_NOT_FOUND.txt\necho \"exit $?\"\n",
		printed: 1,
		want:    []string{"matched by: code"},
		exits:   []string{"0", "0"},
	},
	{
		name:    "explain an unknown code",
		file:    "docs/how-to/explain-an-error.md",
		anchor:  "cdx explain NOT_A_REAL_CODE",
		body:    "cdx explain NOT_A_REAL_CODE\necho \"exit $?\"\n",
		printed: 1,
		want:    []string{`Unknown error code "NOT_A_REAL_CODE".`},
		exits:   []string{"0"},
	},
}

// withRootCdx makes the harness binary available as <root>/cdx while fn
// runs.
func withRootCdx(t *testing.T, fn func()) {
	t.Helper()
	bin := cdx(t)
	p := filepath.Join(root(t), "cdx")
	created := false
	if fi, err := os.Lstat(p); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := os.Symlink(bin, p); err != nil {
			t.Fatal(err)
		}
		created = true
	} else if fi.Mode()&os.ModeSymlink != 0 {
		t.Skip("SKIPPED: <root>/cdx is a symbolic link that this test did not create")
	} else if !fi.Mode().IsRegular() {
		t.Fatalf("%s exists and is not a regular file", p)
	}
	if created {
		defer func() { _ = os.Remove(p) }()
	}
	fn()
}

// exitLine matches one line "exit N" that a block prints with echo.
var exitLine = regexp.MustCompile(`^exit ([0-9]+)$`)

// splitHowToOutput splits the combined output of a block at its "exit N"
// lines. It returns the text printed before each exit line, in order, and
// the exit codes of those lines. Text after the last exit line is an error.
func splitHowToOutput(out string) (segments, exits []string, err error) {
	var cur strings.Builder
	for _, l := range strings.SplitAfter(out, "\n") {
		if l == "" {
			continue
		}
		if m := exitLine.FindStringSubmatch(strings.TrimSuffix(l, "\n")); m != nil {
			segments = append(segments, cur.String())
			exits = append(exits, m[1])
			cur.Reset()
			continue
		}
		cur.WriteString(l)
	}
	if cur.Len() != 0 {
		return nil, nil, fmt.Errorf("output after the last exit line: %q", cur.String())
	}
	return segments, exits, nil
}

// howToPrinted returns the bodies of the text blocks that follow tc's sh
// block on its page, in order, stopping at the next sh block. The page is
// read from dir.
func howToPrinted(t *testing.T, dir string, tc howToRun) []string {
	t.Helper()
	bs := blocksAt(t, dir, tc.file)
	at := -1
	for i, b := range bs {
		if strings.Fields(b.info + " x")[0] == "sh" && strings.Contains(b.body, tc.anchor) {
			if at >= 0 {
				t.Fatalf("%s: anchor %q matches more than one sh block", tc.file, tc.anchor)
			}
			at = i
		}
	}
	if at < 0 {
		t.Fatalf("%s: no sh block contains %q", tc.file, tc.anchor)
	}
	var out []string
	for _, b := range bs[at+1:] {
		lang := strings.Fields(b.info + " x")[0]
		if lang == "sh" {
			break
		}
		if lang == "text" {
			out = append(out, b.body)
		}
	}
	if len(out) != tc.printed {
		t.Fatalf("%s: %d text blocks follow the sh block %q, want %d", tc.file, len(out), tc.anchor, tc.printed)
	}
	return out
}

// howToCompare compares the combined output of tc's block with the text
// blocks printed on its page (read from dir) and with tc.exits. Each
// segment before an "exit N" line must equal the printed text block for
// that command: tc.want lists one anchor per command, or one anchor when
// every command prints the same text.
func howToCompare(t *testing.T, dir string, tc howToRun, out string) string {
	t.Helper()
	segments, exits, err := splitHowToOutput(out)
	if err != nil {
		return tc.name + ": " + err.Error()
	}
	if strings.Join(exits, ",") != strings.Join(tc.exits, ",") {
		return fmt.Sprintf("%s: exit codes %q, want %q", tc.name, exits, tc.exits)
	}
	if len(segments) != len(tc.exits) {
		return fmt.Sprintf("%s: %d output segments, want %d", tc.name, len(segments), len(tc.exits))
	}
	if len(tc.want) != 1 && len(tc.want) != len(segments) {
		return fmt.Sprintf("%s: %d printed text anchors for %d commands", tc.name, len(tc.want), len(segments))
	}
	printed := howToPrinted(t, dir, tc)
	for i, seg := range segments {
		want := printed[0]
		if len(printed) > 1 {
			want = printed[i]
		}
		if seg != want {
			return fmt.Sprintf("%s: output %d differs from the printed text\n got %q\nwant %q", tc.name, i+1, seg, want)
		}
	}
	return ""
}

// howToProblem runs tc's block and checks its output and exit codes.
func howToProblem(t *testing.T, dir string, tc howToRun) string {
	t.Helper()
	b := ranBlock(t, tc.file, tc.anchor)
	cmd := exec.Command("bash", "-c", b.body)
	cmd.Dir = root(t)
	cmd.Env = append(os.Environ(), "PATH="+root(t)+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Sprintf("%s: the block failed: %v\n%s", tc.name, err, out)
	}
	return howToCompare(t, dir, tc, string(out))
}

// TestHowToRunBlocks runs the how-to command blocks.
func TestHowToRunBlocks(t *testing.T) {
	withRootCdx(t, func() {
		for _, tc := range howToRuns {
			t.Run(tc.name, func(t *testing.T) {
				if p := howToProblem(t, root(t), tc); p != "" {
					t.Error(p)
				}
			})
		}
	})
}

// TestHowToRunPlantedTwins plants a wrong printed output, and a wrong
// printed exit code, one at a time, and requires howToCompare to report
// it (M5-X2: "a planted wrong expected output fails"). The blocks run
// once; only the page copy is changed.
func TestHowToRunPlantedTwins(t *testing.T) {
	withRootCdx(t, func() {
		for _, tc := range howToRuns {
			b := ranBlock(t, tc.file, tc.anchor)
			cmd := exec.Command("bash", "-c", b.body)
			cmd.Dir = root(t)
			cmd.Env = append(os.Environ(), "PATH="+root(t)+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s: %v\n%s", tc.name, err, out)
			}
			if p := howToCompare(t, root(t), tc, string(out)); p != "" {
				t.Fatalf("unplanted %s: %s", tc.name, p)
			}
			page, err := os.ReadFile(filepath.Join(root(t), filepath.FromSlash(tc.file)))
			if err != nil {
				t.Fatal(err)
			}
			block := howToPrinted(t, root(t), tc)[0]
			if strings.Count(string(page), block) != 1 {
				t.Fatalf("%s: the output block is not unique on its page", tc.name)
			}
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, tc.file)), 0o755); err != nil {
				t.Fatal(err)
			}
			planted := strings.Replace(block, "\n", " planted\n", 1)
			if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(strings.Replace(string(page), block, planted, 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			if p := howToCompare(t, dir, tc, string(out)); !strings.Contains(p, "differs from the printed text") {
				t.Errorf("%s: planted wrong output not reported: %q", tc.name, p)
			}
			wrong := tc
			wrong.exits = append([]string(nil), tc.exits...)
			wrong.exits[0] = "7"
			if p := howToCompare(t, root(t), wrong, string(out)); !strings.Contains(p, "exit codes") {
				t.Errorf("%s: planted wrong exit code not reported: %q", tc.name, p)
			}
		}
	})
}
