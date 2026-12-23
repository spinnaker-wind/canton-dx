// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepublish

// Content, secret and denylist line rules.
//
// These rules deliberately mirror the public-safety grep in
// internal/docscheck/public_safety_test.go (milestone M5, slice M5-S5b):
// the same regular expressions, the same placeholder suppression, the same
// entropy thresholds and the same pinned-fixture mechanism. They are copied
// rather than imported because the docscheck rules live in a _test.go file,
// which no other package can import. TestRulesMatchDocscheckPublicSafety
// fails if the two copies drift apart, so the audit complements the CI check
// and cannot silently become weaker than it.
//
// Rule IDs used in findings:
//
//	secret-shape         known provider token prefixes and PEM private-key headers
//	high-entropy-secret   generic high-entropy secret assignments
//	private-path         generic private machine paths
//	external-denylist    a term from the external private denylist

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
)

// Environment variables shared with the docscheck public-safety test, so one
// denylist configuration drives both checks.
const (
	envDenylistFile    = "CDX_PUBLIC_SAFETY_DENYLIST_FILE"
	envDenylistInline  = "CDX_PUBLIC_SAFETY_DENYLIST"
	envRequireDenylist = "CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST"
)

// Rule IDs. They are identical to the rule names printed by docscheck.
const (
	ruleSecretShape       = "secret-shape"
	ruleHighEntropySecret = "high-entropy-secret"
	rulePrivatePath       = "private-path"
	ruleExternalDenylist  = "external-denylist"
)

// minHighEntropyBits is the minimum Shannon entropy (bits per character) for
// a generic secret assignment to be reported.
const minHighEntropyBits = 3.6

// safetyPin names a pre-existing fixture line that intentionally matches a
// generic rule. A pin is identified by file, the SHA-256 of the trimmed line
// and the rule, exactly as in docscheck safetyPins.
//
// The audit treats pinned lines differently from docscheck: docscheck drops
// them silently, while the audit lists them as REVIEW findings in the content
// or secrets dimension, so a reviewer sees every pinned fixture before
// publication. A pin that matches no line is reported as a stale pin.
type safetyPin struct {
	file   string // repository-relative slash path
	sha256 string // hex SHA-256 of the trimmed line
	rule   string // rule ID the line matches
	reason string // why the line is an accepted fixture
}

// safetyPins mirrors docscheck safetyPins (same six entries at the time this
// package was written). TestRulesMatchDocscheckPublicSafety checks that the
// two lists stay identical.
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

// compiledRules holds the compiled regular expressions for one audit run.
type compiledRules struct {
	tokenShape  *regexp.Regexp   // provider token prefixes
	pemHeader   *regexp.Regexp   // PEM private-key header
	highEntropy *regexp.Regexp   // generic secret assignment; group 1 is the value
	privatePath *regexp.Regexp   // generic private machine paths
	external    []*regexp.Regexp // one expression per denylist term, same order as denylist terms
}

// buildRules compiles the rules for the given denylist terms. Secret-shape
// and private-path expressions are assembled from short segments so that this
// source file does not match its own rules.
func buildRules(externalTerms []string) compiledRules {
	ghClassic := "(?:\\b" + "gh" + "[pousr]" + "_[A-Za-z0-9]{20,}\\b)"
	ghFine := "(?:\\b" + "github_" + "pat_[A-Za-z0-9_]{20,}\\b)"
	awsKey := "(?:\\b(?:" + "AK" + "IA|" + "AS" + "IA)[0-9A-Z]{16}\\b)"
	googleKey := "(?:\\b" + "AI" + "za[0-9A-Za-z_-]{35}\\b)"
	slackTok := "(?:\\b" + "xox" + "[bpa]-[0-9A-Za-z-]{10,}\\b)"
	stripeKey := "(?:\\b(?:" + "sk" + "|" + "rk" + ")_live_[0-9A-Za-z]{20,}\\b)"
	aiKey := "(?:\\b(?:" + "sk-" + "proj-|" + "xa" + "i-)[0-9A-Za-z_-]{20,}\\b)"

	pemPat := "-----" + "BEGIN " + "[A-Z0-9 ]*" + "PRIVATE KEY" + "-----"

	highEntPat := "(?i)\\b[A-Z0-9_]*_(?:KEY|SECRET|TOKEN|PASSWORD|PASSWD|PASSPHRASE)\\b\\s*[:=]\\s*[\"']?([A-Za-z0-9+/=_-]{20,})[\"']?"

	unixHome := "(?:^|[^A-Za-z0-9_./-])" + "/" + "(?:Us" + "ers|ho" + "me|mn" + "t)/[A-Za-z0-9._-]+/"
	unixWork := "(?:^|[^A-Za-z0-9_./-])" + "/" + "work" + "space/"
	winUsers := "(?i:\\b[A-Z]:\\\\" + "Us" + "ers\\\\[A-Za-z0-9._-]+\\\\)"

	// Denylist matching follows docscheck: terms containing a path or
	// separator character match as substrings; other terms match only as
	// whole words. Both are case-insensitive.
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
	return compiledRules{
		tokenShape:  regexp.MustCompile(combinedTokens),
		pemHeader:   regexp.MustCompile(pemPat),
		highEntropy: regexp.MustCompile(highEntPat),
		privatePath: regexp.MustCompile(unixHome + "|" + unixWork + "|" + winUsers),
		external:    ext,
	}
}

// denylist is the loaded external private denylist.
type denylist struct {
	terms      []string // sorted, de-duplicated terms (never written to output)
	configured bool     // true if a denylist source was named, even if empty
}

// loadDenylist reads denylist terms from an explicit file (flagFile, may be
// empty) and from the docscheck environment variables. Blank lines and lines
// starting with '#' are ignored; duplicates are removed case-insensitively.
//
// A named source that cannot be read is an error. A source that is named but
// yields no terms is an error too, because an empty denylist would silently
// check nothing. When no source is named at all, the result is
// configured=false and the denylist rule is SKIPPED, unless
// CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST=1, in which case it is an error.
func loadDenylist(flagFile string, lookupEnv func(string) (string, bool)) (denylist, error) {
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
	readFile := func(label, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			// The error text of os.ReadFile names the path, which is not
			// secret, but never the file content.
			return fmt.Errorf("read denylist file from %s: %w", label, err)
		}
		addLines(string(data))
		return nil
	}
	if p := strings.TrimSpace(flagFile); p != "" {
		configured = true
		if err := readFile("--denylist-file", p); err != nil {
			return denylist{}, err
		}
	}
	if path, ok := lookupEnv(envDenylistFile); ok && strings.TrimSpace(path) != "" {
		configured = true
		if err := readFile(envDenylistFile, strings.TrimSpace(path)); err != nil {
			return denylist{}, err
		}
	}
	if inline, ok := lookupEnv(envDenylistInline); ok && strings.TrimSpace(inline) != "" {
		configured = true
		addLines(inline)
	}

	if len(terms) == 0 {
		if configured {
			return denylist{configured: true}, fmt.Errorf("a denylist source was configured but no denylist terms were loaded")
		}
		if req, ok := lookupEnv(envRequireDenylist); ok && strings.TrimSpace(req) == "1" {
			return denylist{}, fmt.Errorf("%s=1 but no external denylist terms were loaded", envRequireDenylist)
		}
		return denylist{}, nil
	}
	sort.Strings(terms)
	return denylist{terms: terms, configured: true}, nil
}

// lineHit is one rule match on one line. termIdx is the 0-based denylist
// term index for external-denylist hits, otherwise -1.
type lineHit struct {
	rule    string
	termIdx int
}

// scanLine applies every rule to one line and returns the hits, at most one
// per rule (for the denylist, at most one per matching term).
func (r compiledRules) scanLine(line string) []lineHit {
	var hits []lineHit

	// Rule secret-shape: PEM private-key header, or a provider token prefix
	// whose token is not an obvious placeholder.
	secretHit := strings.Contains(line, "-----") && r.pemHeader.MatchString(line)
	if !secretHit {
		for _, m := range r.tokenShape.FindAllString(line, -1) {
			if !isPlaceholder(m) {
				secretHit = true
				break
			}
		}
	}
	if secretHit {
		hits = append(hits, lineHit{rule: ruleSecretShape, termIdx: -1})
	}

	// Rule high-entropy-secret: generic assignment with a mixed-class,
	// high-entropy value that is not a placeholder or a labelled digest.
	if strings.ContainsAny(line, ":=") {
		for _, sub := range r.highEntropy.FindAllStringSubmatch(line, -1) {
			if len(sub) < 2 {
				continue
			}
			val := sub[1]
			if isPlaceholder(val) || isPureHexDigest(val, line) {
				continue
			}
			if hasMixedClasses(val) && shannonEntropy(val) >= minHighEntropyBits {
				hits = append(hits, lineHit{rule: ruleHighEntropySecret, termIdx: -1})
				break
			}
		}
	}

	// Rule private-path.
	if strings.ContainsAny(line, "/\\") && r.privatePath.MatchString(line) {
		hits = append(hits, lineHit{rule: rulePrivatePath, termIdx: -1})
	}

	// Rule external-denylist.
	for i, re := range r.external {
		if re.MatchString(line) {
			hits = append(hits, lineHit{rule: ruleExternalDenylist, termIdx: i})
		}
	}
	return hits
}

// isSecretRule reports whether a rule ID belongs to the secrets dimension.
func isSecretRule(rule string) bool {
	return rule == ruleSecretShape || rule == ruleHighEntropySecret
}

// trimmedLineSHA256 returns the hex SHA-256 of the line with surrounding
// whitespace removed.
func trimmedLineSHA256(line string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(line)))
	return hex.EncodeToString(sum[:])
}

// shannonEntropy returns the Shannon entropy of s in bits per byte.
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

// hasMixedClasses reports whether s uses at least two of lower-case letters,
// upper-case letters and digits.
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
	for _, b := range []bool{hasLower, hasUpper, hasDigit} {
		if b {
			classes++
		}
	}
	return classes >= 2
}

// placeholderWords are words that mark an obvious non-secret placeholder.
var placeholderWords = []string{
	"EXAMPLE", "TEST", "FAKE", "DUMMY", "PLACEHOLDER",
	"MARKER", "REDACTED", "SECRET", "HOSTILE", "SAMPLE",
	"CHANGEME", "REPLACE", "XXXX",
}

// hasSequentialRun reports whether s contains an ascending or descending run
// of at least minLen consecutive letters or digits (for example "abcdefgh").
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

// isPlaceholder reports whether val is an obvious placeholder rather than a
// real secret: a variable reference, an angle-bracket placeholder, a
// placeholder word, a long sequential run, or very low entropy.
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

// isPureHexDigest reports whether val is a 32-, 40- or 64-character hex
// string on a line that labels it as a digest or hash.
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
