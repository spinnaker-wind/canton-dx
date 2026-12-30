// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sarif

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

const (
	// SchemaURI is the OASIS SARIF 2.1.0 JSON schema URI.
	SchemaURI = "https://json.schemastore.org/sarif-2.1.0.json"
	// Version is the SARIF format version emitted by this package.
	Version = "2.1.0"
	// ToolName is the SARIF tool driver name.
	ToolName = "cdx"
	// ToolInformationURI is the public documentation URL for cdx.
	ToolInformationURI = "https://spinnaker-wind.github.io/canton-dx/"
	// MaxBytes is the maximum encoded SARIF file size accepted by Marshal
	// and WriteFile (10 MiB, matching internal/safeio and internal/junit).
	MaxBytes = 10 << 20
	// maxMessageChars bounds each SARIF message text so an oversized
	// reason string cannot bloat a SARIF document.
	maxMessageChars = 1024
)

// reasonCodePattern matches canonical cdx uppercase reason codes such as
// OBSERVED-PRESENT, OBSERVED-MISSING, STEP-REJECTED, CATEGORY-UNKNOWN,
// or TEARDOWN-LOOPBACK-VIOLATION. Only matching values are promoted to
// per-reason SARIF rule IDs ("cdx/<REASON>"); free-form reasons fall back
// to the generic failure/inconclusive rule ID.
var reasonCodePattern = regexp.MustCompile("^[A-Z][A-Z0-9-]{1,63}$")

// lineNumberPattern extracts a positive trailing line number from an
// assertion Location field (such as "scenario.yaml:42" or "line 42").
var lineNumberPattern = regexp.MustCompile(`(?::|line\s+)([1-9][0-9]*)$`)

// Log is the top-level SARIF 2.1.0 log object.
type Log struct {
	Schema  string `json:"$schema"`
	Version string `json:"version"`
	Runs    []Run  `json:"runs"`
}

// Run is a single SARIF 2.1.0 analysis run produced by cdx test.
type Run struct {
	Tool       Tool           `json:"tool"`
	Results    []Result       `json:"results"`
	Properties map[string]any `json:"properties,omitempty"`
}

// Tool wraps the SARIF tool driver descriptor.
type Tool struct {
	Driver Driver `json:"driver"`
}

// Driver identifies cdx and lists every rule referenced by Results.
type Driver struct {
	Name            string `json:"name"`
	SemanticVersion string `json:"semanticVersion,omitempty"`
	InformationURI  string `json:"informationUri"`
	Rules           []Rule `json:"rules"`
}

// Rule is a SARIF reportingDescriptor for one cdx assertion rule.
type Rule struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	ShortDescription Message `json:"shortDescription"`
}

// Result is a single SARIF finding for a failed or inconclusive
// assertion or a run-level teardown violation.
type Result struct {
	RuleID              string            `json:"ruleId"`
	Level               string            `json:"level"`
	Message             Message           `json:"message"`
	Locations           []Location        `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints,omitempty"`
}

// Message is a SARIF message object carrying plain sanitized text.
type Message struct {
	Text string `json:"text"`
}

// Location locates a finding in the scenario file.
type Location struct {
	PhysicalLocation PhysicalLocation `json:"physicalLocation"`
}

// PhysicalLocation identifies the artifact URI and 1-based line region.
type PhysicalLocation struct {
	ArtifactLocation ArtifactLocation `json:"artifactLocation"`
	Region           *Region          `json:"region,omitempty"`
}

// ArtifactLocation names the scenario file as a normalized relative URI.
type ArtifactLocation struct {
	URI string `json:"uri"`
}

// Region identifies the 1-based startLine in the scenario file.
type Region struct {
	StartLine int `json:"startLine"`
}

// Build constructs a deterministic SARIF 2.1.0 Log from rep and
// scenarioPath.
//
// Only non-passing assertions ("fail" -> level "error", "inconclusive"
// -> level "warning") and run-level teardown failures ("error") produce
// SARIF results, so a passing run yields an empty results array and
// zero code-scanning alerts.
func Build(rep artifact.Report, scenarioPath string) Log {
	return BuildWithFindings(rep, scenarioPath, nil)
}

// Finding is one extra SARIF result that is not an assertion in the
// report. cdx test uses it for a --golden mismatch, which is decided
// after the report is written and is therefore not in
// rep.Assertions. Outcome uses the report outcome words: "fail"
// becomes a SARIF error and "inconclusive" a SARIF warning.
type Finding struct {
	ID       string
	Outcome  string
	Reason   string
	Location string
}

// BuildWithFindings is Build plus extra findings, appended after the
// assertion and teardown results in the order given.
func BuildWithFindings(rep artifact.Report, scenarioPath string, extra []Finding) Log {
	// plain is the normalized relative path. Fingerprints are computed
	// from it so percent-encoding the URI does not change them.
	plain := normalizeURI(scenarioPath)
	// uri is the SARIF artifactLocation.uri: each path segment is
	// percent-encoded, so spaces, '#', '?', and '%' in a file name
	// cannot make the URI ambiguous. '/' separators stay literal.
	uri := encodeURIPath(plain)
	rulesByID := map[string]Rule{}
	results := []Result{}

	addResult := func(id, outcome, reason, location string) {
		level := levelForOutcome(outcome)
		if level == "" {
			return
		}
		rule := ruleFor(outcome, reason)
		rulesByID[rule.ID] = rule
		line := parseLine(location)
		results = append(results, Result{
			RuleID:  rule.ID,
			Level:   level,
			Message: Message{Text: formatMessage(id, outcome, reason)},
			Locations: []Location{{
				PhysicalLocation: PhysicalLocation{
					ArtifactLocation: ArtifactLocation{URI: uri},
					Region:           &Region{StartLine: line},
				},
			}},
			PartialFingerprints: map[string]string{
				"cdxAssertionId/v1": fingerprint(plain, id),
			},
		})
	}

	for _, a := range rep.Assertions {
		addResult(a.ID, a.Outcome, a.Reason, a.Location)
	}
	if td := sanitize.String(strings.TrimSpace(rep.Teardown)); td != "" {
		addResult("teardown", "fail", td, "")
	}
	for _, f := range extra {
		addResult(f.ID, f.Outcome, f.Reason, f.Location)
	}

	ruleIDs := make([]string, 0, len(rulesByID))
	for id := range rulesByID {
		ruleIDs = append(ruleIDs, id)
	}
	sort.Strings(ruleIDs)
	rules := make([]Rule, 0, len(ruleIDs))
	for _, id := range ruleIDs {
		rules = append(rules, rulesByID[id])
	}

	props := map[string]any{}
	if v := sanitize.String(strings.TrimSpace(rep.Meta.ClaimsScope)); v != "" {
		props["claimsScope"] = v
	}
	if v := sanitize.String(strings.TrimSpace(rep.Meta.Backend)); v != "" {
		props["backend"] = v
	}
	if v := sanitize.String(strings.TrimSpace(rep.Meta.Tier)); v != "" {
		props["tier"] = v
	}
	if v := sanitize.String(strings.TrimSpace(rep.Meta.EvidenceClass)); v != "" {
		props["evidenceClass"] = v
	}
	if len(props) == 0 {
		props = nil
	}

	return Log{
		Schema:  SchemaURI,
		Version: Version,
		Runs: []Run{{
			Tool: Tool{
				Driver: Driver{
					Name:            ToolName,
					SemanticVersion: sanitize.String(strings.TrimSpace(rep.Meta.Cdx)),
					InformationURI:  ToolInformationURI,
					Rules:           rules,
				},
			},
			Results:    results,
			Properties: props,
		}},
	}
}

// Marshal encodes rep as indented, deterministic SARIF 2.1.0 JSON with
// a trailing newline, enforcing MaxBytes.
func Marshal(rep artifact.Report, scenarioPath string) ([]byte, error) {
	return MarshalWithFindings(rep, scenarioPath, nil)
}

// MarshalWithFindings encodes BuildWithFindings as SARIF 2.1.0 JSON,
// with the same format and size cap as Marshal.
func MarshalWithFindings(rep artifact.Report, scenarioPath string, extra []Finding) ([]byte, error) {
	doc := BuildWithFindings(rep, scenarioPath, extra)
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("sarif: marshal: %w", err)
	}
	b = append(b, '\n')
	if len(b) > MaxBytes {
		return nil, fmt.Errorf("sarif: %w: %d bytes (max %d)", safeio.ErrTooLarge, len(b), MaxBytes)
	}
	return b, nil
}

// WriteFile marshals rep to SARIF 2.1.0 JSON and writes it atomically
// to path through safeio.WriteFile (mode 0600, fsync, rename).
func WriteFile(path string, rep artifact.Report, scenarioPath string) error {
	b, err := Marshal(rep, scenarioPath)
	if err != nil {
		return err
	}
	return safeio.WriteFile(path, b)
}

// levelForOutcome maps a cdx assertion outcome to a SARIF result level.
// Passing and unknown outcomes return "" and are not emitted as alerts.
func levelForOutcome(outcome string) string {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "fail":
		return "error"
	case "inconclusive":
		return "warning"
	default:
		return ""
	}
}

// ruleFor builds the SARIF Rule descriptor for an assertion outcome and
// optional reason code.
func ruleFor(outcome, reason string) Rule {
	cleanReason := sanitize.String(strings.TrimSpace(reason))
	if reasonCodePattern.MatchString(cleanReason) {
		return Rule{
			ID:               "cdx/" + cleanReason,
			Name:             ruleName(cleanReason),
			ShortDescription: Message{Text: "cdx privacy assertion result: " + cleanReason},
		}
	}
	if strings.EqualFold(strings.TrimSpace(outcome), "inconclusive") {
		return Rule{
			ID:               "cdx/assertion-inconclusive",
			Name:             "CdxAssertionInconclusive",
			ShortDescription: Message{Text: "cdx privacy assertion was inconclusive"},
		}
	}
	return Rule{
		ID:               "cdx/assertion-failed",
		Name:             "CdxAssertionFailed",
		ShortDescription: Message{Text: "cdx privacy assertion failed"},
	}
}

// ruleName converts a hyphenated reason code into a PascalCase SARIF
// rule name (for example OBSERVED-PRESENT -> CdxObservedPresent).
func ruleName(code string) string {
	var b strings.Builder
	b.WriteString("Cdx")
	for _, part := range strings.Split(code, "-") {
		if part == "" {
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]))
		if len(part) > 1 {
			b.WriteString(strings.ToLower(part[1:]))
		}
	}
	return b.String()
}

// formatMessage returns a single-line, sanitized, length-bounded human
// message describing one failed or inconclusive assertion.
func formatMessage(id, outcome, reason string) string {
	cleanID := sanitize.String(strings.TrimSpace(id))
	if cleanID == "" {
		cleanID = "assertion"
	}
	cleanOutcome := sanitize.String(strings.TrimSpace(outcome))
	cleanReason := sanitize.String(strings.TrimSpace(reason))
	var msg string
	if cleanReason != "" {
		msg = fmt.Sprintf("%s: %s (%s)", cleanID, cleanOutcome, cleanReason)
	} else {
		msg = fmt.Sprintf("%s: %s", cleanID, cleanOutcome)
	}
	if len(msg) > maxMessageChars {
		msg = msg[:maxMessageChars-3] + "..."
	}
	return msg
}

// normalizeURI turns scenarioPath into a clean, forward-slash relative
// artifact URI suitable for SARIF artifactLocation.uri and GitHub
// workflow command file= parameters.
func normalizeURI(scenarioPath string) string {
	clean := sanitize.String(strings.TrimSpace(scenarioPath))
	if clean == "" {
		return "scenario.yaml"
	}
	clean = strings.ReplaceAll(clean, "\\", "/")
	clean = filepath.ToSlash(filepath.Clean(clean))
	for strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "./") || strings.HasPrefix(clean, "../") {
		clean = strings.TrimPrefix(clean, "/")
		clean = strings.TrimPrefix(clean, "./")
		clean = strings.TrimPrefix(clean, "../")
	}
	if clean == "" || clean == "." || clean == ".." {
		return "scenario.yaml"
	}
	return clean
}

// encodeURIPath percent-encodes each '/'-separated segment of a
// relative path for use as a SARIF artifact URI. url.PathEscape leaves
// the RFC 3986 unreserved characters and the sub-delimiters other than
// '&', '+', and '=' as they are, and encodes everything else, including
// space, '#', '?', '%', and non-ASCII bytes. A literal '%' is encoded
// as %25, so an encoded URI can be decoded back to the original path.
func encodeURIPath(p string) string {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

// parseLine extracts a positive 1-based line number from location, or
// returns 1 when location carries no line number.
func parseLine(location string) int {
	m := lineNumberPattern.FindStringSubmatch(strings.TrimSpace(location))
	if len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 {
			return n
		}
	}
	return 1
}

// fingerprint computes a deterministic 32-hex-char partial fingerprint
// for (uri, assertionID) so GitHub code scanning can track an assertion
// across commits.
func fingerprint(uri, id string) string {
	sum := sha256.Sum256([]byte(uri + "\x00" + id))
	return hex.EncodeToString(sum[:16])
}
