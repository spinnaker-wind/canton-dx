// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// ToolValidateScenario is the MCP name of the scenario-validation tool.
const ToolValidateScenario = "cdx_validate_scenario"

// MaxScenarioReadBytes is the confined-read cap of cdx_validate_scenario
// (design note section 3.5: 262,144 bytes). It equals
// scenario.MaxScenarioBytes; a test pins the two together.
const MaxScenarioReadBytes int64 = 262144

// MaxDiagnostics is the longest diagnostics list (design note section 3.5).
const MaxDiagnostics = 50

// DARCheckSkipped is the fixed darCheck value: the server never reads a
// DAR file.
const DARCheckSkipped = "skipped"

// scenarioPathPattern is the tool's path pattern (design note section 3.5),
// applied after the general mcpfs grammar.
var scenarioPathPattern = regexp.MustCompile(ScenarioPathPattern)

// ScenarioPathPattern is the cdx_validate_scenario "path" pattern as source
// text, exported so that the MCP input schema is built from the same string
// the handler compiles (decision M4S5b-D1).
const ScenarioPathPattern = `^[A-Za-z0-9_./-]+\.scenario\.ya?ml$`

// diagRule is one row of the closed diagnostic mapping of design note
// section 4.4: the sentinels, the stable code and the fixed message. A
// message with the marker {id} gets one screened identifier (a step id
// or a party name); everything else is fixed text.
type diagRule struct {
	sentinels []error
	code      string
	message   string
}

// idMarker is replaced by a screened identifier in a message template.
const idMarker = "{id}"

// diagRules is the closed mapping, in the order of design note section 4.4.
var diagRules = []diagRule{
	{[]error{scenario.ErrEmptyScenario}, "CDX-S-EMPTY", "The scenario file is empty."},
	{[]error{scenario.ErrEncoding}, "CDX-S-ENCODING", "The scenario file is not NUL-free UTF-8 text."},
	{[]error{scenario.ErrUnparsable}, "CDX-S-UNPARSABLE", "The scenario file is not valid YAML."},
	{[]error{scenario.ErrUnknownField}, "CDX-S-UNKNOWN-FIELD", "The scenario has a key that is not allowed at that place."},
	{[]error{scenario.ErrDuplicateKey}, "CDX-S-DUPLICATE-KEY", "The scenario repeats a key in one mapping."},
	{[]error{scenario.ErrMultipleDocuments}, "CDX-S-MULTI-DOC", "The scenario file holds more than one YAML document."},
	{[]error{scenario.ErrAnchor, scenario.ErrAlias, scenario.ErrMergeKey, scenario.ErrExplicitTag}, "CDX-S-YAML-FEATURE", "The scenario uses a YAML anchor, alias, merge key or explicit tag, which are not allowed."},
	{[]error{scenario.ErrTooDeep, scenario.ErrTooManyNodes}, "CDX-S-YAML-LIMIT", "The scenario is nested too deeply or has too many YAML nodes."},
	{[]error{scenario.ErrUnsupported}, "CDX-S-UNSUPPORTED", "The scenario uses a feature this cdx version does not support."},
	{[]error{scenario.ErrInvalidValue}, "CDX-S-INVALID-VALUE", "The scenario has a value of the wrong type or form."},
	{[]error{scenario.ErrDanglingRef}, "CDX-S-DANGLING-REF", "A step refers to a step that is not an earlier step."},
	{[]error{scenario.ErrDuplicateStep, scenario.ErrInvalidStep}, "CDX-S-STEP-ID", "Step id {id} is invalid or used twice."},
	{[]error{scenario.ErrUnknownParty, scenario.ErrEmptyParty, scenario.ErrDuplicateParty}, "CDX-S-PARTY", "Party {id} is undeclared, empty or declared twice."},
	{[]error{scenario.ErrUnknownUser, scenario.ErrInvalidUser}, "CDX-S-USER", "A step names a user that is invalid or not declared."},
	{[]error{scenario.ErrNoSteps}, "CDX-S-NO-STEPS", "The scenario has no steps."},
	{[]error{scenario.ErrEmptyActAs, scenario.ErrStepAction}, "CDX-S-STEP-SHAPE", "A step has no actAs party, or not exactly one of create and exercise."},
	{[]error{scenario.ErrInvalidAssertion}, "CDX-S-ASSERTION", "An expect block or invariant breaks an assertion rule."},
	{[]error{scenario.ErrUnsafeDARPath, scenario.ErrTooManyDARs}, "CDX-S-DAR-REF", "A DAR reference is not a safe relative path, or there are too many."},
	{[]error{scenario.ErrSecretHash}, "CDX-S-SECRET", "A secret value contains the character '#'."},
}

// otherRule is the fallback of every error no row matches.
var otherRule = diagRule{code: "CDX-S-OTHER", message: "The scenario is not valid."}

// lineSuffix matches the "line N" the scenario loader appends to the
// Detail of a YAML-level error ("line 3", or "...; line 3"). It is
// applied only to errors from the loader, and only as a suffix, so text
// earlier in the detail cannot forge a line number.
var lineSuffix = regexp.MustCompile(`(?:^|; )line ([1-9][0-9]{0,6})$`)

// ValidateScenarioInput is the argument object of cdx_validate_scenario.
type ValidateScenarioInput struct {
	// Path is the scenario file, relative to the workspace.
	Path string `json:"path"`
}

// ValidateSummary holds counts only (design note section 3.5).
type ValidateSummary struct {
	// Steps is the number of steps.
	Steps int `json:"steps" src:"file"`
	// Parties is the number of declared parties.
	Parties int `json:"parties" src:"file"`
	// Assertions is the number of expect blocks plus invariants.
	Assertions int `json:"assertions" src:"file"`
	// DARs is the number of DAR references (never read).
	DARs int `json:"dars" src:"file"`
	// SecretsCount is the number of secret entries; values are never read
	// out.
	SecretsCount int `json:"secretsCount" src:"file"`
}

// Diagnostic is one validation finding.
type Diagnostic struct {
	// Code is a closed CDX-S-* code (design note section 4.4).
	Code string `json:"code" src:"fixed"`
	// Line is the 1-based source line, or 0 when unknown.
	Line int `json:"line" src:"file"`
	// Col is the 1-based column, or 0 when unknown (the scenario loader
	// records lines only, so it is 0 today; decision M4S3-D4).
	Col int `json:"col" src:"file"`
	// Message is the fixed text of the code; the STEP-ID and PARTY texts
	// carry one screened identifier.
	Message string `json:"message" src:"file"`
}

// ValidateScenarioResult is the result of cdx_validate_scenario.
type ValidateScenarioResult struct {
	// Path is the caller's grammar-checked argument.
	Path string `json:"path" src:"caller"`
	// Valid is true when the scenario loads and validates.
	Valid bool `json:"valid" src:"file"`
	// Summary holds the counts (all zero when the file does not load).
	Summary ValidateSummary `json:"summary" src:"file"`
	// Diagnostics lists findings, at most [MaxDiagnostics].
	Diagnostics []Diagnostic `json:"diagnostics" src:"file"`
	// DARCheck is always [DARCheckSkipped].
	DARCheck string `json:"darCheck" src:"fixed"`
	// ClaimsScope is claims.Scope verbatim.
	ClaimsScope string `json:"claimsScope" src:"fixed"`
	// Truncated is present and true only if [Fit] shortened Diagnostics.
	Truncated bool `json:"truncated,omitempty" src:"fixed"`
	// Untrusted is ["/path", "/valid", "/summary", "/diagnostics"].
	Untrusted []string `json:"untrusted" src:"fixed"`

	// origDiagnostics is Diagnostics before Fit started.
	origDiagnostics []Diagnostic
}

// TruncatableLists implements [Truncatable]: Diagnostics is the list.
func (r *ValidateScenarioResult) TruncatableLists() []ListField {
	r.origDiagnostics = r.Diagnostics
	return []ListField{{Name: "diagnostics", Len: len(r.Diagnostics), Keep: func(n int) { r.Diagnostics = r.origDiagnostics[:n] }}}
}

// SetTruncated implements [Truncatable].
func (r *ValidateScenarioResult) SetTruncated() { r.Truncated = true }

// ValidateScenario is the pure logic of cdx_validate_scenario over a
// pinned workspace: path grammar, confined capped read through ws, the
// strict YAML loader, then scenario.ValidateStatic (every check that needs
// no file system; DAR files are never opened).
//
// Errors: [CodePath] for a path outside the grammar or refused by mcpfs;
// [CodeNotFound]; [CodeTooLarge] over 262,144 bytes; [CodeWorkspace] when
// the pin changed; [CodeInternal] otherwise. A scenario that is not
// valid is not an error: the result has valid false and diagnostics.
func ValidateScenario(ws *mcpfs.Workspace, in ValidateScenarioInput) (*ValidateScenarioResult, *ToolError) {
	r, _, terr := validateScenario(ws, in)
	return r, terr
}

// validateScenario also returns the identifier counter (for tests of
// oracle row V04).
func validateScenario(ws *mcpfs.Workspace, in ValidateScenarioInput) (*ValidateScenarioResult, int, *ToolError) {
	if ws == nil {
		return nil, 0, NewError(CodeInternal)
	}
	if overCap(in.Path, MaxPathInput) || mcpfs.CheckPath(in.Path) != nil || !scenarioPathPattern.MatchString(in.Path) {
		return nil, 0, NewError(CodePath)
	}
	data, err := ws.ReadFile(in.Path, MaxScenarioReadBytes)
	if err != nil {
		return nil, 0, NewError(fsCode(err))
	}
	res := &ValidateScenarioResult{
		Path:        in.Path,
		Diagnostics: []Diagnostic{},
		DARCheck:    DARCheckSkipped,
		ClaimsScope: claims.Scope,
		Untrusted:   []string{"/path", "/valid", "/summary", "/diagnostics"},
	}
	var echo Echo
	doc, err := scenario.YAMLLoader{}.Parse(data)
	if err != nil {
		res.Diagnostics = append(res.Diagnostics, diagnose(err, true, &echo))
		return res, echo.Rejected, nil
	}
	res.Summary = summarize(*doc)
	// ValidateStatic never opens a DAR and takes no workspace root; guard
	// G2 refuses scenario.Validate, LoadFile and ReadDARs in this package
	// (M4-S4 commit 2, #348 MEDIUM-1), so no root can be smuggled in. It
	// also applies the DAR count cap.
	verr := scenario.ValidateStatic(*doc)
	if verr != nil {
		res.Diagnostics = append(res.Diagnostics, diagnose(verr, false, &echo))
	}
	res.Valid = len(res.Diagnostics) == 0
	return res, echo.Rejected, nil
}

// summarize counts the parts of a loaded document.
func summarize(doc scenario.Document) ValidateSummary {
	assertions := len(doc.Invariants)
	for i := range doc.Steps {
		if doc.Steps[i].Expect != nil {
			assertions++
		}
	}
	return ValidateSummary{
		Steps:        len(doc.Steps),
		Parties:      len(doc.Parties),
		Assertions:   assertions,
		DARs:         len(doc.DARs),
		SecretsCount: doc.Secrets.Len(),
	}
}

// diagnose maps one scenario error to a diagnostic: the closed rule by
// errors.Is, the line number for loader errors, and the screened
// identifier for the STEP-ID and PARTY templates. No error text is kept.
func diagnose(err error, fromLoader bool, echo *Echo) Diagnostic {
	rule := ruleFor(err)
	d := Diagnostic{Code: rule.code, Message: rule.message}
	var se *scenario.Error
	hasDetail := errors.As(err, &se)
	if fromLoader && hasDetail {
		if m := lineSuffix.FindStringSubmatch(se.Detail); m != nil {
			if n, convErr := strconv.Atoi(m[1]); convErr == nil {
				d.Line = n
			}
		}
	}
	if before, after, ok := strings.Cut(rule.message, idMarker); ok {
		id := InvalidIdentifier
		if hasDetail {
			id = echo.Identifier(GrammarID, se.Detail)
		} else {
			echo.Rejected++
		}
		d.Message = before + id + after
	}
	return d
}

// ruleFor returns the first row of [diagRules] with a sentinel err
// matches by errors.Is, or [otherRule].
func ruleFor(err error) diagRule {
	for _, dr := range diagRules {
		for _, s := range dr.sentinels {
			if errors.Is(err, s) {
				return dr
			}
		}
	}
	return otherRule
}

// fsCode maps an mcpfs error kind to a tool-error code.
func fsCode(err error) ErrorCode {
	switch {
	case errors.Is(err, mcpfs.ErrPath):
		return CodePath
	case errors.Is(err, mcpfs.ErrNotFound):
		return CodeNotFound
	case errors.Is(err, mcpfs.ErrTooLarge):
		return CodeTooLarge
	case errors.Is(err, mcpfs.ErrWorkspaceChanged):
		return CodeWorkspace
	}
	return CodeInternal
}
