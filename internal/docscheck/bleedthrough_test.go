// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Spinnaker Wind

package docscheck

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

// bleedRule is one forbidden internal-process pattern on user-facing Markdown.
type bleedRule struct {
	name       string
	re         *regexp.Regexp
	allowMatch func(line, match string) bool
}

var (
	// Build path tokens at runtime so repository-wide hygiene greps do not
	// flag this test file itself.
	bleedWorkspacePath = "/" + "workspace" + "/"
	bleedTmpPath       = "/" + "tmp" + "/"
	bleedAllowedTmp    = []string{
		"/" + "tmp" + "/cdx-tools",
		"/" + "tmp" + "/cdx-release-out",
	}

	// markdownLinkTargetRE strips Markdown link destinations ](...) before
	// checking for bare slice or milestone tokens so spike filenames in link
	// targets (such as internal/spikes/S4-sandbox-backend.md) are not flagged.
	markdownLinkTargetRE = regexp.MustCompile(`\]\([^)]*\)`)

	bleedRules = []bleedRule{
		{
			name: "issue or PR reference",
			re:   regexp.MustCompile(`(?i)(?:\b(?:issue|pr)\s+#[0-9]+\b|\(#[0-9]+\))`),
		},
		{
			name: "Recorded run heading or phrase",
			re:   regexp.MustCompile("Recorded run"),
		},
		{
			name: "How this page is checked section",
			re:   regexp.MustCompile("How this page is checked"),
		},
		{
			name: "stale command count",
			re:   regexp.MustCompile(`(?i)\bthree commands\b`),
		},
		{
			name: "internal workspace path",
			re:   regexp.MustCompile(regexp.QuoteMeta(bleedWorkspacePath)),
		},
		{
			name: "raw temp path",
			re:   regexp.MustCompile(regexp.QuoteMeta(bleedTmpPath) + "[A-Za-z0-9._/-]*"),
			allowMatch: func(_, match string) bool {
				trimmed := strings.TrimRight(match, ".,;:)")
				for _, ok := range bleedAllowedTmp {
					if trimmed == ok || strings.HasPrefix(trimmed, ok+"/") {
						return true
					}
				}
				return false
			},
		},
		{
			name: "milestone token",
			re:   regexp.MustCompile(`\bM[0-9]+(?:-S[0-9]+[a-z]?)?\b`),
		},
		{
			name: "slice token",
			// Match bare slice tokens such as S8, S6a, S11-ci, but never tokens
			// preceded by a hyphen (like CDX-S0-FILE) or followed by ".md".
			re: regexp.MustCompile("(?:^|[^A-Za-z0-9_-])(S[0-9]+(?:[a-z]|-[a-z0-9-]+)?)(?:$|[^A-Za-z0-9_.-])"),
			allowMatch: func(line, match string) bool {
				trimmed := strings.TrimSpace(match)
				return strings.Contains(line, "internal/spikes/"+trimmed)
			},
		},
	}
)

// isBleedExcluded reports whether a repo-relative path lies outside
// user-facing documentation.
func isBleedExcluded(rel string) bool {
	for _, prefix := range []string{
		"docs/internal/",
		"internal/",
		"cmd/",
		"tooling/",
	} {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

// bleedthroughFindings scans all user-facing Markdown files under repoRoot and
// returns sorted "file:line: rule: match" findings.
func bleedthroughFindings(repoRoot string) ([]string, error) {
	var findings []string
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if isBleedExcluded(rel) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(data), "\n")
		for idx, line := range lines {
			// Skip docs/README.md index rows that link to docs/internal/.
			if rel == "docs/README.md" && strings.Contains(line, "(internal/") {
				continue
			}
			lineNoLinks := markdownLinkTargetRE.ReplaceAllString(line, "]()")
			for _, rule := range bleedRules {
				target := line
				if rule.name == "slice token" || rule.name == "milestone token" {
					target = lineNoLinks
				}
				matches := rule.re.FindAllString(target, -1)
				for _, m := range matches {
					if rule.allowMatch != nil && rule.allowMatch(line, m) {
						continue
					}
					findings = append(findings, fmt.Sprintf("%s:%d: %s: %q", rel, idx+1, rule.name, strings.TrimSpace(m)))
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(findings)
	return findings, nil
}

// TestUserFacingNoBleedthrough verifies that user-facing Markdown pages do not
// leak internal tracker references, milestone/slice tokens, raw local paths,
// or internal review headings.
func TestUserFacingNoBleedthrough(t *testing.T) {
	findings, err := bleedthroughFindings(root(t))
	if err != nil {
		t.Fatalf("bleedthrough scan failed: %v", err)
	}
	if len(findings) > 0 {
		t.Fatalf("found %d bleed-through hit(s):\n%s", len(findings), strings.Join(findings, "\n"))
	}
}

// TestBleedthroughControls verifies positive and negative controls for the
// bleed-through scanner.
func TestBleedthroughControls(t *testing.T) {
	tmp := t.TempDir()
	mustWrite := func(rel, body string) {
		t.Helper()
		full := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Clean user-facing page with allowed paths and error codes.
	mustWrite("docs/clean.md", "# Clean\n\nCode CDX-S0-FILE. Default "+bleedAllowedTmp[0]+" and "+bleedAllowedTmp[1]+".\nLink to [design](internal/design/m4-mcp-readonly.md).\n")
	// Internal page with historical tokens must be ignored.
	mustWrite("docs/internal/adr/0001.md", "# ADR\n\nSee issue #99, M5, S8, Recorded run.\n")
	// docs/README.md row linking to docs/internal/ must be ignored.
	mustWrite("docs/README.md", "| [internal/spikes/M2-A.md](internal/spikes/M2-A.md) | M2 Spike A (issue #284) |\n")

	got, err := bleedthroughFindings(tmp)
	if err != nil {
		t.Fatalf("control scan failed: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("clean controls produced unexpected findings:\n%s", strings.Join(got, "\n"))
	}

	// Planted violations on a user-facing page must all be caught.
	mustWrite("docs/bad.md", strings.Join([]string{
		"See issue #42 and PR #7 and (#19).",
		"## Recorded run",
		"## How this page is checked",
		"Path " + bleedWorkspacePath + "foo and " + bleedTmpPath + "secret",
		"Milestone M5 and slice S8 and S11-ci.",
	}, "\n")+"\n")

	got, err = bleedthroughFindings(tmp)
	if err != nil {
		t.Fatalf("bad control scan failed: %v", err)
	}
	if len(got) < 9 {
		t.Fatalf("expected at least 9 findings on planted page, got %d:\n%s", len(got), strings.Join(got, "\n"))
	}
}
