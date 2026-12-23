// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Release docs and metadata checks (milestone M6, slice M6-S9, criterion
// M6-X8 of ADR 0012: "CHANGELOG.md has the v0.1.0 entry; SECURITY.md uses
// GitHub Security Advisories wording; distribution and verification
// instructions (SHA256SUMS, SBOM) are present and checked").
//
// WHAT IS CHECKED, on the real files of the checkout:
//
//  1. CHANGELOG.md has a level-2 heading for version 0.1.0
//     ("## [0.1.0] ..."), keeps the "## [Unreleased]" heading, and the
//     0.1.0 section names the module path
//     github.com/spinnaker-wind/canton-dx.
//  2. SECURITY.md names GitHub Security Advisories and links the private
//     vulnerability reporting form
//     https://github.com/spinnaker-wind/canton-dx/security/advisories/new,
//     contains no e-mail address, and no longer says that the switch to
//     GitHub Security Advisories is still planned.
//  3. docs/distribution.md has the "## Verifying release archives"
//     section, and that section shows the checksum check
//     (sha256sum ... SHA256SUMS), the SBOM files (*.cdx.json) and the
//     note that keyless cosign signing is deferred.
//  4. None of the three files links to .github/workflows/release.yml,
//     which is not part of this tree when this check is written; a link
//     to a missing file would also fail the internal link check.
//
// The internal link check (links_test.go), the snippet harness
// (snippets_test.go), the flag linter (lint_flags_keys_test.go) and the
// public-safety grep (public_safety_test.go) already cover these pages
// as well; this file adds the content rules above.
//
// PLANTED TWINS. TestReleaseDocsPlantedTwins copies the three files to a
// temporary directory, plants one defect at a time and requires
// releaseDocsProblems to report it, so each rule is shown to be able to
// fail. A positive control checks that the unplanted copy is clean.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// releaseDocsFiles are the files this check reads, relative to the
// repository root.
const (
	releaseChangelog    = "CHANGELOG.md"
	releaseSecurity     = "SECURITY.md"
	releaseDistribution = "docs/distribution.md"
)

// releaseAdvisoryURL is the private vulnerability reporting form of the
// repository on GitHub.
const releaseAdvisoryURL = "https://github.com/spinnaker-wind/canton-dx/security/advisories/new"

// releaseChangelogV010 matches a level-2 changelog heading for 0.1.0,
// for example "## [0.1.0] - not released yet".
var releaseChangelogV010 = regexp.MustCompile(`(?m)^## \[?0\.1\.0\]?( |$)`)

// releaseEmail matches an e-mail address: a local part, "@", and a
// domain with a dot. It is deliberately broad; SECURITY.md must name no
// address at all.
var releaseEmail = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

// releaseSection returns the text of the level-2 section of md whose
// heading line starts with prefix, up to the next level-2 heading, and
// whether such a heading exists.
func releaseSection(md, prefix string) (string, bool) {
	lines := strings.Split(md, "\n")
	start := -1
	for i, l := range lines {
		if start < 0 {
			if strings.HasPrefix(l, prefix) {
				start = i
			}
			continue
		}
		if strings.HasPrefix(l, "## ") {
			return strings.Join(lines[start:i], "\n"), true
		}
	}
	if start < 0 {
		return "", false
	}
	return strings.Join(lines[start:], "\n"), true
}

// releaseDocsProblems returns one message per violated rule. root is a
// directory laid out like the repository root.
func releaseDocsProblems(root string) []string {
	var probs []string
	read := func(rel string) (string, bool) {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			probs = append(probs, rel+": cannot read: "+err.Error())
			return "", false
		}
		return string(b), true
	}

	if cl, ok := read(releaseChangelog); ok {
		if !releaseChangelogV010.MatchString(cl) {
			probs = append(probs, releaseChangelog+": no level-2 heading for version 0.1.0")
		}
		if !strings.Contains(cl, "\n## [Unreleased]\n") {
			probs = append(probs, releaseChangelog+": no Unreleased heading")
		}
		if sec, found := releaseSection(cl, "## [0.1.0]"); found {
			if !strings.Contains(sec, "github.com/spinnaker-wind/canton-dx") {
				probs = append(probs, releaseChangelog+": the 0.1.0 section does not name the module path github.com/spinnaker-wind/canton-dx")
			}
		}
	}

	if sec, ok := read(releaseSecurity); ok {
		if !strings.Contains(sec, "GitHub Security Advisories") {
			probs = append(probs, releaseSecurity+": does not name GitHub Security Advisories")
		}
		if !strings.Contains(sec, releaseAdvisoryURL) {
			probs = append(probs, releaseSecurity+": does not link "+releaseAdvisoryURL)
		}
		if m := releaseEmail.FindString(sec); m != "" {
			probs = append(probs, releaseSecurity+": contains an e-mail address")
		}
		if strings.Contains(sec, "will be enabled") {
			probs = append(probs, releaseSecurity+": still says GitHub Security Advisories reporting will be enabled")
		}
	}

	if dist, ok := read(releaseDistribution); ok {
		sec, found := releaseSection(dist, "## Verifying release archives")
		if !found {
			probs = append(probs, releaseDistribution+": no Verifying release archives section")
		} else {
			if !strings.Contains(sec, "sha256sum") || !strings.Contains(sec, "SHA256SUMS") {
				probs = append(probs, releaseDistribution+": the verification section does not show the SHA256SUMS checksum check")
			}
			if !strings.Contains(sec, ".cdx.json") {
				probs = append(probs, releaseDistribution+": the verification section does not mention the CycloneDX SBOM files (*.cdx.json)")
			}
			if !strings.Contains(sec, "cosign") || !strings.Contains(sec, "deferred") {
				probs = append(probs, releaseDistribution+": the verification section does not say that keyless cosign signing is deferred")
			}
		}
	}

	for _, rel := range []string{releaseChangelog, releaseSecurity, releaseDistribution} {
		if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			if strings.Contains(string(b), "workflows/release.yml") {
				probs = append(probs, rel+": links to .github/workflows/release.yml")
			}
		}
	}
	return probs
}

// TestReleaseDocs checks the M6-S9 release docs and metadata rules on the
// checkout.
func TestReleaseDocs(t *testing.T) {
	for _, p := range releaseDocsProblems(root(t)) {
		t.Error(p)
	}
}

// releaseDocsCopy copies the three files into a temporary directory laid
// out like the repository root and returns that directory.
func releaseDocsCopy(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, rel := range []string{releaseChangelog, releaseSecurity, releaseDistribution} {
		b, err := os.ReadFile(filepath.Join(root(t), filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// releaseDocsEdit replaces every occurrence of old with new in rel under
// dir. When old is empty, new is appended. It fails the test when old is
// not found, so a twin cannot silently plant nothing.
func releaseDocsEdit(t *testing.T, dir, rel, old, new string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if old == "" {
		s += new
	} else {
		if !strings.Contains(s, old) {
			t.Fatalf("%s: cannot plant: %q not found", rel, old)
		}
		s = strings.ReplaceAll(s, old, new)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestReleaseDocsPlantedTwins plants one defect per rule and requires it
// to be reported.
func TestReleaseDocsPlantedTwins(t *testing.T) {
	if probs := releaseDocsProblems(releaseDocsCopy(t)); len(probs) != 0 {
		t.Fatalf("control: unplanted copy reported %q", probs)
	}
	twins := []struct {
		name string
		rel  string
		old  string
		new  string
		want string
	}{
		{"changelog without 0.1.0 heading", releaseChangelog, "## [0.1.0]", "## [0.2.0]", "no level-2 heading for version 0.1.0"},
		{"changelog without Unreleased heading", releaseChangelog, "\n## [Unreleased]\n", "\n## [Next]\n", "no Unreleased heading"},
		{"security without advisories wording", releaseSecurity, "GitHub Security Advisories", "the maintainer", "does not name GitHub Security Advisories"},
		{"security without advisory form link", releaseSecurity, "security/advisories/new", "security", "does not link"},
		{"security with an e-mail address", releaseSecurity, "", "\nWrite to security" + "@" + "example.invalid.\n", "contains an e-mail address"},
		{"security with the old planned wording", releaseSecurity, "", "\nPrivate reporting will be enabled later.\n", "will be enabled"},
		{"distribution without verification section", releaseDistribution, "\n## Verifying release archives\n", "\n## Checking files\n", "no Verifying release archives section"},
		{"distribution verification without SBOM files", releaseDistribution, ".cdx.json", ".sbom", "does not mention the CycloneDX SBOM files"},
		{"distribution verification without cosign note", releaseDistribution, "cosign", "a signing tool", "does not say that keyless cosign signing is deferred"},
		{"changelog links release workflow", releaseChangelog, "", "\nSee .github/workflows/release.yml.\n", "links to .github/workflows/release.yml"},
	}
	for _, tw := range twins {
		t.Run(tw.name, func(t *testing.T) {
			dir := releaseDocsCopy(t)
			releaseDocsEdit(t, dir, tw.rel, tw.old, tw.new)
			probs := releaseDocsProblems(dir)
			for _, p := range probs {
				if strings.Contains(p, tw.want) {
					return
				}
			}
			t.Errorf("twin: planted defect not reported with %q: %q", tw.want, probs)
		})
	}
	t.Run("changelog 0.1.0 section without module path", func(t *testing.T) {
		dir := releaseDocsCopy(t)
		p := filepath.Join(dir, releaseChangelog)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.ReplaceAll(string(b), "github.com/spinnaker-wind/canton-dx", "example.invalid/other")
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		probs := releaseDocsProblems(dir)
		for _, pr := range probs {
			if strings.Contains(pr, "does not name the module path") {
				return
			}
		}
		t.Errorf("twin: missing module path not reported: %q", probs)
	})
}
