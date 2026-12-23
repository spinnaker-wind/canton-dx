// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Public-safety grep (milestone M5, slice M5-S5b, criterion M5-X6 of ADR 0011).
//
// Scope: every tracked file returned by "git ls-files -z" from the repository
// root (with a tree-walk fallback skipping .git when git metadata is absent,
// such as in a source archive). Before reading any file, os.Lstat is called so
// symlinks are skipped and never followed; binary files (NUL byte in the first
// 8 KiB or invalid UTF-8) and missing files are skipped and counted. This test
// file is always included in the scan so it must pass its own rules.
//
// Active rules on every line of every scanned text file:
//
//  1. secret-shape (always active): known provider secret prefixes (GitHub,
//     AWS, Google API, Slack, Stripe live, OpenAI/xAI) and PEM private key
//     headers. Prefix literals are assembled at run time so this file does not
//     trigger its own scan. Obvious token placeholders (runs of 8 consecutive
//     letters/digits or words like EXAMPLE/TEST/FAKE/DUMMY/REDACTED/SECRET)
//     are suppressed for token shapes, never for PEM headers.
//  2. high-entropy-secret (always active): generic assignments to variables
//     ending in _KEY, _SECRET, _TOKEN, _PASSWORD, _PASSWD, or _PASSPHRASE
//     whose value is at least 20 characters long, mixes character classes, has
//     Shannon entropy >= 3.6 bits/char, and is not an obvious placeholder or
//     labeled digest.
//  3. private-path (always active): generic local filesystem paths
//     (Unix user/home/mount/work roots and Windows user roots). Patterns are
//     generic only; no specific usernames, hostnames, or private names appear
//     in this repository.
//  4. external-denylist (supplied outside the repository): optional newline-
//     separated terms read from CDX_PUBLIC_SAFETY_DENYLIST_FILE and/or
//     CDX_PUBLIC_SAFETY_DENYLIST. When neither is configured, the rule logs
//     SKIPPED locally unless CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST=1 is set, in
//     which case the test fails closed. Matched terms are never printed; only
//     file, line number, rule name, and trimmed-line SHA-256 prefix are shown.
//
// Pre-existing fixture lines that intentionally contain a generic path or bare
// PEM detector string are pinned in safetyPins by (file, trimmed-line SHA-256,
// rule). Any edited or vanished pin fails the test.
//
// No test here calls t.Parallel.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	envDenylistFile    = "CDX_PUBLIC_SAFETY_DENYLIST_FILE"
	envDenylistInline  = "CDX_PUBLIC_SAFETY_DENYLIST"
	envRequireDenylist = "CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST"

	ruleSecretShape       = "secret-shape"
	ruleHighEntropySecret = "high-entropy-secret"
	rulePrivatePath       = "private-path"
	ruleExternalDenylist  = "external-denylist"

	minRepoFilesScanned = 500
	minHighEntropyBits  = 3.6
)

type safetyPin struct {
	file   string
	sha256 string
	rule   string
	reason string
}

// safetyPins holds pre-existing test/selftest/doc-example lines that match a
// generic rule. Every pin must still match on the live tree; editing or
// removing a pinned line causes the test to fail so pins cannot silently rot.
var safetyPins = []safetyPin{
	{
		file:   "cmd/cdx/mcpsec_inject_test.go",
		sha256: "22f4e683c2c6804e62f0da72fd29b142de9a3c191a21a4cdbb36c77c1a54d3d1",
		rule:   ruleSecretShape,
		reason: "pre-existing secret-redaction test fixture",
	},
	{
		file:   "examples/vault-starter-privacy/example_test.go",
		sha256: "8cdf81b353d06d0f314b29007526f752494c8333b730b2041476484cd84f70ec",
		rule:   ruleSecretShape,
		reason: "pre-existing hygiene-twin test fixture",
	},
	{
		file:   "ci.sh",
		sha256: "e56119886f07fa34f51da6006dae577cf8d637b55fd51f60c94fe6f52799fac9",
		rule:   rulePrivatePath,
		reason: "pre-existing CI path-redaction selftest fixture",
	},
	{
		file:   "ci.sh",
		sha256: "59cc1aa8bf0e3648f4a8cec17b19f2509cea174bc1d7645d1eefc2298bab82a4",
		rule:   rulePrivatePath,
		reason: "pre-existing CI path-redaction selftest fixture",
	},
	{
		file:   "internal/safeio/read.go",
		sha256: "cad4158117579c4403e5326a6cb6a0de528b65faf5d9d9b20941e962e7678237",
		rule:   rulePrivatePath,
		reason: "pre-existing doc comment example path",
	},
	{
		file:   "tooling/spike/prepare_spike_test.py",
		sha256: "59608e7961eaec008f8fe1d8748271a57bef07a239222feac0a9d62aa3f4aa41",
		rule:   rulePrivatePath,
		reason: "pre-existing test fixture path",
	},
}

type safetyStats struct {
	scanned            int
	skippedSymlinks    int
	skippedBinary      int
	skippedMissing     int
	pinsMatched        int
	externalTermsCount int
	externalConfigured bool
}

type compiledSafetyRules struct {
	tokenShape  *regexp.Regexp
	pemHeader   *regexp.Regexp
	highEntropy *regexp.Regexp
	privatePath *regexp.Regexp
	external    []*regexp.Regexp
}

func buildSafetyRules(externalTerms []string) compiledSafetyRules {
	// Assemble secret-shape and private-path regexes from short segments so
	// this file itself passes its own scan with zero self-exemptions.
	ghClassic := "(?:\\b" + "gh" + "[pousr]" + "_[A-Za-z0-9]{20,}\\b)"
	ghFine := "(?:\\b" + "github_" + "pat_[A-Za-z0-9_]{20,}\\b)"
	awsKey := "(?:\\b(?:" + "AK" + "IA|" + "AS" + "IA)[0-9A-Z]{16}\\b)"
	googleKey := "(?:\\b" + "AI" + "za[0-9A-Za-z_-]{35}\\b)"
	slackTok := "(?:\\b" + "xox" + "[bpa]-[0-9A-Za-z-]{10,}\\b)"
	stripeKey := "(?:\\b(?:" + "sk" + "|" + "rk" + ")_live_[0-9A-Za-z]{20,}\\b)"
	aiKey := "(?:\\b(?:" + "sk-" + "proj-|" + "xa" + "i-)[0-9A-Za-z_-]{20,}\\b)"

	pemPat := "-----" + "BEGIN " + "[A-Z0-9 ]*" + "PRIVATE KEY" + "-----"

	highEntPat := "(?i)\\b[A-Z0-9_]*_(?:KEY|SECRET|TOKEN|PASSWORD|PASSWD|PASSPHRASE)\\b\\s*[:=]\\s*[\"']?([A-Za-z0-9+/=_-]{20,})[\"']?"

	// Generic local machine path regexes (assembled to avoid self-matching).
	unixHome := "(?:^|[^A-Za-z0-9_./-])" + "/" + "(?:Us" + "ers|ho" + "me|mn" + "t)/[A-Za-z0-9._-]+/"
	unixWork := "(?:^|[^A-Za-z0-9_./-])" + "/" + "work" + "space/"
	winUsers := "(?i:\\b[A-Z]:\\\\" + "Us" + "ers\\\\[A-Za-z0-9._-]+\\\\)"

	ext := make([]*regexp.Regexp, 0, len(externalTerms))
	for _, term := range externalTerms {
		q := regexp.QuoteMeta(term)
		if strings.ContainsAny(term, "/\\:.") {
			ext = append(ext, regexp.MustCompile("(?i)"+q))
		} else {
			ext = append(ext, regexp.MustCompile("(?i)(?:^|[^A-Za-z0-9])"+q+"(?:$|[^A-Za-z0-9])"))
		}
	}

	combinedTokens := strings.Join([]string{
		ghClassic, ghFine, awsKey, googleKey, slackTok, stripeKey, aiKey,
	}, "|")
	return compiledSafetyRules{
		tokenShape:  regexp.MustCompile(combinedTokens),
		pemHeader:   regexp.MustCompile(pemPat),
		highEntropy: regexp.MustCompile(highEntPat),
		privatePath: regexp.MustCompile(unixHome + "|" + unixWork + "|" + winUsers),
		external:    ext,
	}
}

func loadExternalDenylist(lookupEnv func(string) (string, bool)) ([]string, bool, error) {
	seen := make(map[string]struct{})
	var terms []string
	addLines := func(raw string) {
		for _, line := range strings.Split(raw, "\n") {
			s := strings.TrimSpace(line)
			if s == "" || strings.HasPrefix(s, "#") {
				continue
			}
			key := strings.ToLower(s)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			terms = append(terms, s)
		}
	}

	configured := false
	if path, ok := lookupEnv(envDenylistFile); ok && strings.TrimSpace(path) != "" {
		configured = true
		data, err := os.ReadFile(strings.TrimSpace(path))
		if err != nil {
			return nil, true, fmt.Errorf("read %s: %w", envDenylistFile, err)
		}
		addLines(string(data))
	}
	if inline, ok := lookupEnv(envDenylistInline); ok && strings.TrimSpace(inline) != "" {
		configured = true
		addLines(inline)
	}

	if len(terms) == 0 {
		if req, ok := lookupEnv(envRequireDenylist); ok && strings.TrimSpace(req) == "1" {
			return nil, configured, fmt.Errorf("%s=1 but no external denylist terms were loaded from %s or %s",
				envRequireDenylist, envDenylistFile, envDenylistInline)
		}
		return nil, false, nil
	}
	sort.Strings(terms)
	return terms, true, nil
}

func trimmedLineSHA256(line string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(line)))
	return hex.EncodeToString(sum[:])
}

func shannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	n := float64(len(s))
	var ent float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		ent -= p * math.Log2(p)
	}
	return ent
}

func hasMixedClasses(s string) bool {
	var hasLower, hasUpper, hasDigit bool
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	classes := 0
	if hasLower {
		classes++
	}
	if hasUpper {
		classes++
	}
	if hasDigit {
		classes++
	}
	return classes >= 2
}

var placeholderWords = []string{
	"EXAMPLE", "TEST", "FAKE", "DUMMY", "PLACEHOLDER",
	"MARKER", "REDACTED", "SECRET", "HOSTILE", "SAMPLE",
	"CHANGEME", "REPLACE", "XXXX",
}

func hasSequentialRun(s string, minLen int) bool {
	if len(s) < minLen {
		return false
	}
	lower := strings.ToLower(s)
	asc, desc := 1, 1
	for i := 1; i < len(lower); i++ {
		prev, cur := lower[i-1], lower[i]
		isAlnum := (cur >= 'a' && cur <= 'z') || (cur >= '0' && cur <= '9')
		prevAlnum := (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9')
		if isAlnum && prevAlnum && cur == prev+1 {
			asc++
			desc = 1
		} else if isAlnum && prevAlnum && cur+1 == prev {
			desc++
			asc = 1
		} else {
			asc, desc = 1, 1
		}
		if asc >= minLen || desc >= minLen {
			return true
		}
	}
	return false
}

func isPlaceholder(val string) bool {
	if strings.HasPrefix(val, "$") || (strings.HasPrefix(val, "<") && strings.HasSuffix(val, ">")) {
		return true
	}
	upper := strings.ToUpper(val)
	for _, w := range placeholderWords {
		if strings.Contains(upper, w) {
			return true
		}
	}
	if hasSequentialRun(val, 8) {
		return true
	}
	return shannonEntropy(val) < 2.5
}

func isPureHexDigest(val, line string) bool {
	switch len(val) {
	case 32, 40, 64:
	default:
		return false
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	lower := strings.ToLower(line)
	for _, hint := range []string{"sha256", "sha1", "md5", "digest", "hash"} {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

// listSafetyFiles returns repo-relative slash paths via "git ls-files -z".
// When git metadata is absent (for example in a temp fixture directory or
// exported archive), it falls back to walking dir while skipping .git.
func listSafetyFiles(dir string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		cmd := exec.Command("git", "ls-files", "-z")
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git ls-files -z: %w", err)
		}
		var files []string
		for _, part := range bytes.Split(out, []byte{0}) {
			if len(part) == 0 {
				continue
			}
			files = append(files, filepath.ToSlash(string(part)))
		}
		sort.Strings(files)
		return files, nil
	}

	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func isBinaryContent(data []byte) bool {
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	return !utf8.Valid(data)
}

func scanPublicSafety(dir string, lookupEnv func(string) (string, bool), pins []safetyPin, includeSelf bool) ([]string, safetyStats, error) {
	var stats safetyStats

	externalTerms, configured, err := loadExternalDenylist(lookupEnv)
	if err != nil {
		return nil, stats, err
	}
	stats.externalConfigured = configured
	stats.externalTermsCount = len(externalTerms)

	rules := buildSafetyRules(externalTerms)

	files, err := listSafetyFiles(dir)
	if err != nil {
		return nil, stats, err
	}
	if includeSelf {
		const selfPath = "internal/docscheck/public_safety_test.go"
		found := false
		for _, f := range files {
			if f == selfPath {
				found = true
				break
			}
		}
		if !found {
			files = append(files, selfPath)
			sort.Strings(files)
		}
	}

	type pinKey struct {
		file   string
		sha256 string
		rule   string
	}
	pinIndex := make(map[pinKey]int, len(pins))
	pinHits := make([]int, len(pins))
	for i, p := range pins {
		pinIndex[pinKey{file: p.file, sha256: p.sha256, rule: p.rule}] = i
	}

	var problems []string
	record := func(file string, lineNo int, rule, lineHash string) {
		if idx, ok := pinIndex[pinKey{file: file, sha256: lineHash, rule: rule}]; ok {
			pinHits[idx]++
			return
		}
		problems = append(problems, fmt.Sprintf("%s:%d: %s (line sha256:%s)", file, lineNo, rule, lineHash[:12]))
	}

	for _, rel := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		fi, err := os.Lstat(full)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				stats.skippedMissing++
				continue
			}
			return nil, stats, fmt.Errorf("lstat %s: %w", rel, err)
		}
		// Independent security review LOW-1: never follow tracked symlinks.
		if fi.Mode()&os.ModeSymlink != 0 {
			stats.skippedSymlinks++
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}

		data, err := os.ReadFile(full)
		if err != nil {
			return nil, stats, fmt.Errorf("read %s: %w", rel, err)
		}
		if isBinaryContent(data) {
			stats.skippedBinary++
			continue
		}
		stats.scanned++

		lines := strings.Split(string(data), "\n")
		for idx, line := range lines {
			lineNo := idx + 1
			var h string
			getHash := func() string {
				if h == "" {
					h = trimmedLineSHA256(line)
				}
				return h
			}

			// Rule 1: known secret shapes + PEM headers.
			secretHit := strings.Contains(line, "-----") && rules.pemHeader.MatchString(line)
			if !secretHit {
				for _, m := range rules.tokenShape.FindAllString(line, -1) {
					if !isPlaceholder(m) {
						secretHit = true
						break
					}
				}
			}
			if secretHit {
				record(rel, lineNo, ruleSecretShape, getHash())
			}

			// Rule 2: generic high-entropy secret assignments (independent security review LOW-2).
			if strings.ContainsAny(line, ":=") {
				highEntHit := false
				for _, sub := range rules.highEntropy.FindAllStringSubmatch(line, -1) {
					if len(sub) < 2 {
						continue
					}
					val := sub[1]
					if isPlaceholder(val) || isPureHexDigest(val, line) {
						continue
					}
					if hasMixedClasses(val) && shannonEntropy(val) >= minHighEntropyBits {
						highEntHit = true
						break
					}
				}
				if highEntHit {
					record(rel, lineNo, ruleHighEntropySecret, getHash())
				}
			}

			// Rule 3: generic private machine paths.
			if strings.ContainsAny(line, "/\\") && rules.privatePath.MatchString(line) {
				record(rel, lineNo, rulePrivatePath, getHash())
			}

			// Rule 4: external private denylist (never print matched term).
			for _, re := range rules.external {
				if re.MatchString(line) {
					record(rel, lineNo, ruleExternalDenylist, getHash())
					break
				}
			}
		}
	}

	for i, p := range pins {
		if pinHits[i] == 0 {
			problems = append(problems, fmt.Sprintf("%s: stale safetyPin for %s (sha256:%s, %s) matched 0 lines",
				p.file, p.rule, p.sha256[:12], p.reason))
		} else {
			stats.pinsMatched++
		}
	}

	return problems, stats, nil
}

func TestPublicSafetyGrep(t *testing.T) {
	problems, stats, err := scanPublicSafety(root(t), os.LookupEnv, safetyPins, true)
	if err != nil {
		t.Fatalf("public-safety scan error: %v", err)
	}
	if !stats.externalConfigured {
		// Printed on stderr as well as via t.Log, because "go test" without -v hides
		// t.Log output: the CI log must show that the external denylist was SKIPPED
		// (fork pull requests and local runs without a denylist), never a denylist PASS.
		skipMsg := fmt.Sprintf("SKIPPED external denylist: %s and %s are unset or empty (set %s=1 to fail closed); Rules 1-3 active; this is not a denylist PASS",
			envDenylistFile, envDenylistInline, envRequireDenylist)
		t.Log(skipMsg)
		fmt.Fprintln(os.Stderr, "public-safety: "+skipMsg)
	} else {
		t.Logf("external denylist active (%d terms loaded)", stats.externalTermsCount)
	}
	t.Logf("public-safety scan: scanned=%d skipped_symlinks=%d skipped_binary=%d skipped_missing=%d pins_matched=%d/%d",
		stats.scanned, stats.skippedSymlinks, stats.skippedBinary, stats.skippedMissing, stats.pinsMatched, len(safetyPins))

	if stats.scanned < minRepoFilesScanned {
		t.Fatalf("vacuous scan: scanned %d files, want at least %d", stats.scanned, minRepoFilesScanned)
	}
	if len(problems) > 0 {
		t.Fatalf("public-safety grep found %d problem(s):\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

func TestPublicSafetyPlantedTwins(t *testing.T) {
	emptyEnv := func(string) (string, bool) { return "", false }

	writeFixture := func(t *testing.T, dir, rel, body string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Build synthetic payloads at run time so this test file never triggers its
	// own secret-shape or private-path rules.
	fakeGHToken := "gh" + "p_" + "Q7mZ2xK9pL4vR8nT1wY6bH3jF5dS0gCq91AB"
	fakeAWSKey := "AK" + "IA" + "Q7MZ2XK9PL4VR8NT"
	fakePEM := "-----" + "BEGIN " + "EC PRIVATE KEY" + "-----"
	fakeHighEntropyVal := "k9M2pQ7xR4vL8nT1wY6bH3jF5dS0gCqZ"
	fakeUsersPath := "/" + "Us" + "ers/alice/secret/config.yaml"
	fakeWorkspacePath := "/" + "work" + "space/foo/bar.txt"
	fakeWinPath := "C:\\" + "Us" + "ers\\bob\\notes.txt"

	t.Run("planted_github_token_caught", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "docs/leak.md", "token: "+fakeGHToken+"\n")
		problems, _, err := scanPublicSafety(dir, emptyEnv, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) != 1 || !strings.Contains(problems[0], ruleSecretShape) {
			t.Fatalf("want 1 %s hit, got %v", ruleSecretShape, problems)
		}
	})

	t.Run("planted_aws_key_caught", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "docs/aws.md", "key: "+fakeAWSKey+"\n")
		problems, _, err := scanPublicSafety(dir, emptyEnv, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) != 1 || !strings.Contains(problems[0], ruleSecretShape) {
			t.Fatalf("want 1 %s hit, got %v", ruleSecretShape, problems)
		}
	})

	t.Run("planted_pem_header_caught", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "keys/key.pem", fakePEM+"\n")
		problems, _, err := scanPublicSafety(dir, emptyEnv, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) != 1 || !strings.Contains(problems[0], ruleSecretShape) {
			t.Fatalf("want 1 %s hit, got %v", ruleSecretShape, problems)
		}
	})

	t.Run("planted_high_entropy_secret_caught_and_placeholder_passes", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "cfg/bad.env", "MY_API_SECRET="+fakeHighEntropyVal+"\n")
		writeFixture(t, dir, "cfg/good.env", "MY_API_SECRET=replace-me-before-running\n")
		problems, _, err := scanPublicSafety(dir, emptyEnv, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) != 1 || !strings.Contains(problems[0], "cfg/bad.env:1: "+ruleHighEntropySecret) {
			t.Fatalf("want exactly 1 %s hit in cfg/bad.env, got %v", ruleHighEntropySecret, problems)
		}
	})

	t.Run("planted_private_paths_caught", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "docs/paths.md",
			"mac: "+fakeUsersPath+"\n"+
				"box: "+fakeWorkspacePath+"\n"+
				"win: "+fakeWinPath+"\n"+
				"ok: /tmp/demo/file.txt\n")
		problems, _, err := scanPublicSafety(dir, emptyEnv, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) != 3 {
			t.Fatalf("want 3 %s hits, got %d: %v", rulePrivatePath, len(problems), problems)
		}
		for _, p := range problems {
			if !strings.Contains(p, rulePrivatePath) {
				t.Errorf("unexpected rule in %q", p)
			}
		}
	})

	t.Run("planted_symlink_skipped_not_followed", func(t *testing.T) {
		outside := t.TempDir()
		secretTarget := filepath.Join(outside, "outside-secret.txt")
		if err := os.WriteFile(secretTarget, []byte("token="+fakeGHToken+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		writeFixture(t, dir, "clean.txt", "nothing sensitive here\n")
		if err := os.Symlink(secretTarget, filepath.Join(dir, "leak-link.txt")); err != nil {
			t.Fatal(err)
		}
		problems, stats, err := scanPublicSafety(dir, emptyEnv, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if stats.skippedSymlinks != 1 {
			t.Fatalf("want skippedSymlinks=1, got %d", stats.skippedSymlinks)
		}
		if len(problems) != 0 {
			t.Fatalf("symlink target must not be followed; got problems: %v", problems)
		}
	})

	t.Run("planted_external_denylist_file_caught_and_clean_passes", func(t *testing.T) {
		// Assembled at run time so the synthetic term never appears contiguously in tracked source.
		syntheticTerm := strings.Join([]string{"synthetic", "private", "codename", "7491"}, "-")
		denyDir := t.TempDir()
		denyPath := filepath.Join(denyDir, "denylist.txt")
		if err := os.WriteFile(denyPath, []byte("# comment line\n\n"+syntheticTerm+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		env := func(k string) (string, bool) {
			if k == envDenylistFile {
				return denyPath, true
			}
			return "", false
		}

		badDir := t.TempDir()
		writeFixture(t, badDir, "notes.md", "referring to "+strings.ToUpper(syntheticTerm)+" in docs\n")
		problems, stats, err := scanPublicSafety(badDir, env, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if !stats.externalConfigured || stats.externalTermsCount != 1 {
			t.Fatalf("unexpected external stats: %+v", stats)
		}
		if len(problems) != 1 || !strings.Contains(problems[0], ruleExternalDenylist) {
			t.Fatalf("want 1 %s hit, got %v", ruleExternalDenylist, problems)
		}
		if strings.Contains(strings.ToLower(problems[0]), syntheticTerm) {
			t.Fatalf("external-denylist diagnostic leaked the matched term: %q", problems[0])
		}

		cleanDir := t.TempDir()
		writeFixture(t, cleanDir, "notes.md", "completely public documentation text\n")
		problems, _, err = scanPublicSafety(cleanDir, env, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) != 0 {
			t.Fatalf("clean text should pass external denylist; got %v", problems)
		}
	})

	t.Run("planted_external_denylist_inline_env_caught", func(t *testing.T) {
		// Assembled at run time so the synthetic term never appears contiguously in tracked source.
		syntheticTerm := strings.Join([]string{"synthetic", "inline", "codename", "8823"}, "-")
		env := func(k string) (string, bool) {
			if k == envDenylistInline {
				return "# inline\n" + syntheticTerm + "\n", true
			}
			return "", false
		}
		dir := t.TempDir()
		writeFixture(t, dir, "readme.md", "value: "+syntheticTerm+"\n")
		problems, _, err := scanPublicSafety(dir, env, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) != 1 || !strings.Contains(problems[0], ruleExternalDenylist) {
			t.Fatalf("want 1 %s hit, got %v", ruleExternalDenylist, problems)
		}
	})

	t.Run("require_denylist_fails_closed_when_unset", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "clean.md", "clean text\n")
		env := func(k string) (string, bool) {
			if k == envRequireDenylist {
				return "1", true
			}
			return "", false
		}
		_, _, err := scanPublicSafety(dir, env, nil, false)
		if err == nil {
			t.Fatalf("want fail-closed error when %s=1 and no denylist is configured", envRequireDenylist)
		}
	})

	t.Run("stale_pin_fails", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "doc.md", "clean line\n")
		pins := []safetyPin{{
			file:   "doc.md",
			sha256: trimmedLineSHA256("other line"),
			rule:   rulePrivatePath,
			reason: "synthetic stale pin",
		}}
		problems, _, err := scanPublicSafety(dir, emptyEnv, pins, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) != 1 || !strings.Contains(problems[0], "stale safetyPin") {
			t.Fatalf("want 1 stale pin problem, got %v", problems)
		}
	})
}

func TestPublicSafetyHelpers(t *testing.T) {
	if shannonEntropy("aaaa") != 0 {
		t.Errorf("shannonEntropy(aaaa) = %v, want 0", shannonEntropy("aaaa"))
	}
	if math.Abs(shannonEntropy("abcd")-2.0) > 1e-9 {
		t.Errorf("shannonEntropy(abcd) = %v, want 2.0", shannonEntropy("abcd"))
	}
	if hasMixedClasses("alllowercaseonly") {
		t.Errorf("hasMixedClasses should be false for single-class lowercase")
	}
	if !hasMixedClasses("Mixed123") {
		t.Errorf("hasMixedClasses should be true for mixed classes")
	}
	for val, want := range map[string]bool{
		"abcdefghijkl":                   true,
		"0123456789abcdef":               true,
		"IOSFODNN7EXAMPLE":               true,
		"replace-me-before-running":      true,
		"Q7mZ2xK9pL4vR8nT1wY6bH3jF5dS0g": false,
	} {
		if got := isPlaceholder(val); got != want {
			t.Errorf("isPlaceholder(%q) = %v, want %v", val, got, want)
		}
	}
}
