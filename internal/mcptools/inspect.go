// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
)

// This file is the pure logic of cdx_inspect_step (design note section
// 3.6, field table section 5, oracle rows I01-I13 in section 4.5). It reads
// one report file that a human wrote with "cdx test --report PATH",
// through mcpfs (the only package that opens files), parses it with the
// strict reader artifact.Read, and projects it at one of three levels:
//
//   - summary (report only): outcome, counts, the failing and inconclusive
//     assertions, meta, teardown;
//   - step (report + stepId): that step's status, its assertions, the
//     derived informee and witness names, and per-party event counts;
//   - party (report + stepId + party): that party's events at that step and
//     the step's assertions that name that party.
//
// Every value taken from the file is either a closed-vocabulary word, a
// number, or an identifier that passed the echo rule of design note
// section 6 (grammar, 32 characters, secret-shape screen); anything else
// becomes "invalid-identifier". Free text (assertion reasons, locations,
// evidence values, party hints) never reaches the result. The report is
// cross-party; the party level shows one party only.

// ToolInspectStep is the MCP name of the report-inspection tool.
const ToolInspectStep = "cdx_inspect_step"

// MaxReportReadBytes is the confined-read cap of cdx_inspect_step (8 MiB,
// the default policy limit maxReportBytes). It equals
// artifact.MaxReportBytes; a test pins the two together.
const MaxReportReadBytes int64 = 8388608

// MaxListedAssertions is the longest failures list and the longest
// inconclusive list of the summary (design note section 3.6). Longer lists
// are cut and the result is marked truncated.
const MaxListedAssertions = 20

// SensitivityNote is the fixed text that replaces the report's
// "sensitivity" field (design note R02).
const SensitivityNote = "This report is cross-party: it records what several parties saw. Results show one view at a time."

// Outcomes of the summary. OutcomeInconclusive is also the outcome of a
// report with no assertion at all (decision M4S4-D-zeroassert): a report
// records no overall outcome of its own, and nothing checked is not a pass.
const (
	OutcomePass         = "pass"
	OutcomeFail         = "fail"
	OutcomeInconclusive = "inconclusive"
)

// OtherWord is the closed-vocabulary fallback for a backend, evidence class
// or step status outside its list.
const OtherWord = "other"

// ReportPathPattern is the cdx_inspect_step "report" path pattern (design
// note section 3.6), applied after the general mcpfs grammar. Exported,
// like the other input patterns of this package, so that the MCP input
// schema is built from the same text (decision M4S5b-D1).
const ReportPathPattern = `^[A-Za-z0-9_./-]+\.json$`

// StepIDPattern is the grammar of the cdx_inspect_step stepId and party
// arguments (exported for the MCP input schema, decision M4S5b-D1).
const StepIDPattern = `^[A-Za-z][A-Za-z0-9_-]{0,63}$`

// reportPathPattern and idInputPattern are the compiled forms the handler
// uses.
var (
	reportPathPattern = regexp.MustCompile(ReportPathPattern)
	idInputPattern    = regexp.MustCompile(StepIDPattern)
)

// Assertion id shapes (design note R26 and R31), all anchored. Group 1 is
// the step id; the visibility form adds the kind, the party and the
// template.
var (
	aidVisible     = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_-]*)\.expect\.(?:visible|not_visible)\[([^\[\]]+)\]\[([^\[\]]+)\]$`)
	aidStepSuffix  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_-]*)\.(?:expect\.authorizers|expect\.fails|fails)$`)
	aidInvariant   = regexp.MustCompile(`^invariants\[[0-9]{1,5}\]\.never$`)
	locationSuffix = regexp.MustCompile(`:([1-9][0-9]{0,6})$`)
)

// ruleHints is the closed rule list of design note R29 with the fixed hint
// of each rule. A reason is matched on its text before the first ":".
var ruleHints = map[string]string{
	"STEP-NOT-RUN":         "The step did not run, so this assertion could not be checked; look at the first failing step.",
	"STEP-REJECTED":        "The ledger rejected the step; check its authorization and preconditions.",
	"STEP-COMMITTED":       "The step committed although the scenario expected it to fail.",
	"DERIVED-UNAVAILABLE":  "Derived visibility was not available for this step, so the derived check could not be made.",
	"DERIVED-MISMATCH":     "The derived witness set differs from the expectation.",
	"AMBIGUOUS-TEMPLATE":   "More than one template matches the reference; use a fully qualified template name.",
	"INCOMPLETE-READ":      "The read of the party's view did not complete, so absence cannot be proven.",
	"UNCONFIRMED-COMMIT":   "The commit of the step was not confirmed, so the result is not conclusive.",
	"UNVERIFIED-SEMANTICS": "The check relies on behavior this backend does not verify.",
	"OBSERVED-ABSENT":      "The party did not observe a contract the scenario expected it to see.",
	"OBSERVED-PRESENT":     "The party observed a contract the scenario expected it not to see.",
	"OUTCOME-UNREAD":       "The outcome of the step could not be read.",
	"AUTHORIZERS-MISMATCH": "The required authorizers differ from the expectation.",
	"CATEGORY-UNKNOWN":     "The failure category of the step could not be determined.",
	"CATEGORY-MISMATCH":    "The step failed with a different error category than expected.",
	"NO-EVIDENCE":          "The report holds no evidence for this assertion.",
	"ledger":               "The ledger returned an error; explain its code with cdx_explain_error if you have it.",
	"other":                "The reason is not in the closed list; open the report locally to read it.",
}

// InspectStepInput is the argument object of cdx_inspect_step.
type InspectStepInput struct {
	// Report is the report file, relative to the workspace.
	Report string `json:"report"`
	// StepID selects the step level; empty for the summary.
	StepID string `json:"stepId,omitempty"`
	// Party selects the party level; it requires StepID.
	Party string `json:"party,omitempty"`
}

// InspectCounts are the assertion outcome counts of the summary.
type InspectCounts struct {
	Pass         int `json:"pass" src:"file"`
	Fail         int `json:"fail" src:"file"`
	Inconclusive int `json:"inconclusive" src:"file"`
}

// InspectMeta is the projected report meta (design note R04-R09).
type InspectMeta struct {
	// Cdx, SDK and DPM are VER-screened version strings, omitted when the
	// report has none.
	Cdx string `json:"cdx,omitempty" src:"file"`
	SDK string `json:"sdk,omitempty" src:"file"`
	DPM string `json:"dpm,omitempty" src:"file"`
	// Backend is sandbox, localnet or other.
	Backend string `json:"backend" src:"file"`
	// Tier is T1, T2 or T3 (the reader refuses anything else).
	Tier string `json:"tier" src:"file"`
	// EvidenceClass is observed, derived, observed+derived or other.
	EvidenceClass string `json:"evidenceClass" src:"file"`
}

// InspectStepCounts are the step counts of the summary, by closed status
// word (design note R16): every step of the report is counted exactly once,
// so the four numbers add up to the number of steps. A status outside the
// list of the report writer is counted under Other and never echoed.
type InspectStepCounts struct {
	OK      int `json:"ok" src:"file"`
	Failed  int `json:"failed" src:"file"`
	Skipped int `json:"skipped" src:"file"`
	Other   int `json:"other" src:"file"`
}

// AssertionRow is one projected assertion.
type AssertionRow struct {
	// ID is the AID-screened assertion id.
	ID string `json:"id" src:"file"`
	// Outcome is pass, fail or inconclusive.
	Outcome string `json:"outcome" src:"file"`
	// Step is the ID-screened step the id names, omitted for invariants.
	Step string `json:"step,omitempty" src:"file"`
	// Party and Template are the screened names of a visibility id.
	Party    string `json:"party,omitempty" src:"file"`
	Template string `json:"template,omitempty" src:"file"`
	// Rule is the closed rule of the reason, omitted when there is none.
	Rule string `json:"rule,omitempty" src:"file"`
	// Hint is the fixed text of Rule.
	Hint string `json:"hint,omitempty" src:"fixed"`
	// Line is the line number of the location; the path is dropped.
	Line int `json:"line,omitempty" src:"file"`
	// Evidence is the reduced evidence (step and party levels only).
	Evidence *EvidenceRow `json:"evidence,omitempty" src:"file"`
}

// EvidenceRow is the evidence of an assertion reduced to a type tag and
// the projectable keys of design note R28.
type EvidenceRow struct {
	// Type is absent, null, object, array, string, number or boolean.
	Type string `json:"type" src:"file"`
	// Party (ID) and Template (TPL) are screened.
	Party    string `json:"party,omitempty" src:"file"`
	Template string `json:"template,omitempty" src:"file"`
	// Derived is witness, non-witness or unknown; other values are omitted.
	Derived string `json:"derived,omitempty" src:"file"`
	// Observed is present, absent or unknown; other values are omitted.
	Observed string `json:"observed,omitempty" src:"file"`
	// Visible is the boolean evidence key "visible".
	Visible *bool `json:"visible,omitempty" src:"file"`
}

// InspectSummaryResult is the summary level.
type InspectSummaryResult struct {
	Report  string        `json:"report" src:"caller"`
	Outcome string        `json:"outcome" src:"file"`
	Counts  InspectCounts `json:"counts" src:"file"`
	// StepCounts counts the steps by status (design note R16, deferred from
	// S4 to S5b): ok, failed, skipped, other.
	StepCounts InspectStepCounts `json:"stepCounts" src:"file"`
	// PartyCount is the number of declared parties (design note R13: the
	// summary carries a count only; names appear at step level, screened).
	PartyCount      int            `json:"partyCount" src:"file"`
	Inconclusive    []AssertionRow `json:"inconclusive" src:"file"`
	Failures        []AssertionRow `json:"failures" src:"file"`
	Meta            InspectMeta    `json:"meta" src:"file"`
	Teardown        string         `json:"teardown,omitempty" src:"file"`
	ClaimsScope     string         `json:"claimsScope" src:"fixed"`
	SensitivityNote string         `json:"sensitivityNote" src:"fixed"`
	Truncated       bool           `json:"truncated,omitempty" src:"fixed"`
	Untrusted       []string       `json:"untrusted" src:"fixed"`

	origInconclusive, origFailures []AssertionRow
}

// TruncatableLists implements [Truncatable].
func (r *InspectSummaryResult) TruncatableLists() []ListField {
	r.origInconclusive, r.origFailures = r.Inconclusive, r.Failures
	return []ListField{
		{Name: "failures", Len: len(r.Failures), Keep: func(n int) { r.Failures = r.origFailures[:n] }},
		{Name: "inconclusive", Len: len(r.Inconclusive), Keep: func(n int) { r.Inconclusive = r.origInconclusive[:n] }},
	}
}

// SetTruncated implements [Truncatable].
func (r *InspectSummaryResult) SetTruncated() { r.Truncated = true }

// TemplateCount is one template and how many events of it a party saw.
type TemplateCount struct {
	Template string `json:"template" src:"file"`
	Count    int    `json:"count" src:"file"`
}

// StepPartyRow is one observing party at the step level: counts only.
type StepPartyRow struct {
	Party     string `json:"party" src:"file"`
	Events    int    `json:"events" src:"file"`
	Created   int    `json:"created" src:"file"`
	Exercised int    `json:"exercised" src:"file"`
	// Unknown counts events whose kind the report does not record: the
	// normalized {contractId, template} shape (decision M4S4-D-normkind).
	Unknown   int             `json:"unknown" src:"file"`
	Templates []TemplateCount `json:"templates" src:"file"`
}

// InspectStepResult is the step level.
type InspectStepResult struct {
	Report          string         `json:"report" src:"caller"`
	StepID          string         `json:"stepId" src:"caller"`
	Status          string         `json:"status" src:"file"`
	Assertions      []AssertionRow `json:"assertions" src:"file"`
	Informees       []string       `json:"informees" src:"file"`
	Witnesses       []string       `json:"witnesses" src:"file"`
	Parties         []StepPartyRow `json:"parties" src:"file"`
	ClaimsScope     string         `json:"claimsScope" src:"fixed"`
	SensitivityNote string         `json:"sensitivityNote" src:"fixed"`
	Truncated       bool           `json:"truncated,omitempty" src:"fixed"`
	Untrusted       []string       `json:"untrusted" src:"fixed"`

	origAssertions []AssertionRow
	origParties    []StepPartyRow
}

// TruncatableLists implements [Truncatable]; the per-party rows are the
// "events" list.
func (r *InspectStepResult) TruncatableLists() []ListField {
	r.origAssertions, r.origParties = r.Assertions, r.Parties
	return []ListField{
		{Name: "assertions", Len: len(r.Assertions), Keep: func(n int) { r.Assertions = r.origAssertions[:n] }},
		{Name: "events", Len: len(r.Parties), Keep: func(n int) { r.Parties = r.origParties[:n] }},
	}
}

// SetTruncated implements [Truncatable].
func (r *InspectStepResult) SetTruncated() { r.Truncated = true }

// EventRow is one event of one party: kind, template and a step-local
// contract number, never a ledger contract id.
type EventRow struct {
	Kind     string `json:"kind" src:"file"`
	Template string `json:"template" src:"file"`
	CID      string `json:"cid" src:"file"`
}

// InspectPartyResult is the party level.
type InspectPartyResult struct {
	Report          string         `json:"report" src:"caller"`
	StepID          string         `json:"stepId" src:"caller"`
	Party           string         `json:"party" src:"caller"`
	Status          string         `json:"status" src:"file"`
	Events          []EventRow     `json:"events" src:"file"`
	Assertions      []AssertionRow `json:"assertions" src:"file"`
	ClaimsScope     string         `json:"claimsScope" src:"fixed"`
	SensitivityNote string         `json:"sensitivityNote" src:"fixed"`
	Truncated       bool           `json:"truncated,omitempty" src:"fixed"`
	Untrusted       []string       `json:"untrusted" src:"fixed"`

	origEvents     []EventRow
	origAssertions []AssertionRow
}

// TruncatableLists implements [Truncatable].
func (r *InspectPartyResult) TruncatableLists() []ListField {
	r.origEvents, r.origAssertions = r.Events, r.Assertions
	return []ListField{
		{Name: "assertions", Len: len(r.Assertions), Keep: func(n int) { r.Assertions = r.origAssertions[:n] }},
		{Name: "events", Len: len(r.Events), Keep: func(n int) { r.Events = r.origEvents[:n] }},
	}
}

// SetTruncated implements [Truncatable].
func (r *InspectPartyResult) SetTruncated() { r.Truncated = true }

// InspectStep is cdx_inspect_step over a pinned workspace. The result is
// a *InspectSummaryResult, *InspectStepResult or *InspectPartyResult.
//
// Errors: [CodeInput] for a stepId or party outside the grammar or a party
// without a stepId; [CodePath] for a path outside the grammar or refused
// by mcpfs; [CodeNotFound] for a missing file, step or party;
// [CodeTooLarge] over 8 MiB; [CodeParse], [CodeSchema] and [CodeLimit]
// from the strict reader; [CodeWorkspace]; [CodeInternal] otherwise.
func InspectStep(ws *mcpfs.Workspace, in InspectStepInput) (Truncatable, *ToolError) {
	if ws == nil {
		return nil, NewError(CodeInternal)
	}
	// Lengths first, for all three arguments (input caps, inputcaps.go): an
	// over-long report path is a path error, an over-long id is an input error.
	if overCap(in.StepID, MaxStepIDInput) || overCap(in.Party, MaxStepIDInput) {
		return nil, NewError(CodeInput)
	}
	if overCap(in.Report, MaxPathInput) {
		return nil, NewError(CodePath)
	}
	if (in.StepID != "" && !idInputPattern.MatchString(in.StepID)) || (in.Party != "" && !idInputPattern.MatchString(in.Party)) {
		return nil, NewError(CodeInput)
	}
	if in.Party != "" && in.StepID == "" {
		return nil, NewError(CodeInput)
	}
	if len(in.Report) > mcpfs.MaxPathLen || mcpfs.CheckPath(in.Report) != nil || !reportPathPattern.MatchString(in.Report) {
		return nil, NewError(CodePath)
	}
	data, err := ws.ReadFile(in.Report, MaxReportReadBytes)
	if err != nil {
		return nil, NewError(fsCode(err))
	}
	v, err := artifact.Read(data)
	if err != nil {
		return nil, NewError(readCode(err))
	}
	var echo Echo
	if in.StepID == "" {
		return summarizeReport(in.Report, v, &echo), nil
	}
	idx := -1
	for i := range v.Steps {
		if v.Steps[i].ID == in.StepID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, NewError(CodeNotFound)
	}
	if in.Party == "" {
		return stepLevel(in, v, idx, &echo), nil
	}
	declared := false
	for _, p := range v.Parties {
		declared = declared || p == in.Party
	}
	if !declared {
		return nil, NewError(CodeNotFound)
	}
	return partyLevel(in, v, idx, &echo), nil
}

// readCode maps a reader error to a tool-error code.
func readCode(err error) ErrorCode {
	switch {
	case errors.Is(err, artifact.ErrReadParse):
		return CodeParse
	case errors.Is(err, artifact.ErrReadSchema):
		return CodeSchema
	case errors.Is(err, artifact.ErrReadLimit):
		return CodeLimit
	case errors.Is(err, artifact.ErrReadTooLarge):
		return CodeTooLarge
	}
	return CodeInternal
}

// summarizeReport builds the summary level.
func summarizeReport(report string, v *artifact.View, echo *Echo) *InspectSummaryResult {
	r := &InspectSummaryResult{
		Report:          report,
		Inconclusive:    []AssertionRow{},
		Failures:        []AssertionRow{},
		Meta:            projectMeta(v.Meta, echo),
		ClaimsScope:     claims.Scope,
		SensitivityNote: SensitivityNote,
		PartyCount:      len(v.Parties),
		Untrusted:       []string{"/report", "/outcome", "/counts", "/stepCounts", "/partyCount", "/inconclusive", "/failures", "/meta", "/teardown"},
	}
	if v.Teardown == artifact.TeardownLoopbackViolation {
		r.Teardown = artifact.TeardownLoopbackViolation
	}
	// R16: one count per step, by the same closed word statusWord gives the
	// step level.
	for _, st := range v.Steps {
		switch statusWord(st.Status) {
		case "ok":
			r.StepCounts.OK++
		case "failed":
			r.StepCounts.Failed++
		case "skipped":
			r.StepCounts.Skipped++
		default:
			r.StepCounts.Other++
		}
	}
	for _, a := range v.Assertions {
		switch a.Outcome {
		case OutcomePass:
			r.Counts.Pass++
		case OutcomeFail:
			r.Counts.Fail++
			if len(r.Failures) < MaxListedAssertions {
				r.Failures = append(r.Failures, projectAssertion(a, false, echo))
			} else {
				r.Truncated = true
			}
		case OutcomeInconclusive:
			r.Counts.Inconclusive++
			if len(r.Inconclusive) < MaxListedAssertions {
				r.Inconclusive = append(r.Inconclusive, projectAssertion(a, false, echo))
			} else {
				r.Truncated = true
			}
		}
	}
	switch {
	case r.Counts.Fail > 0:
		r.Outcome = OutcomeFail
	case r.Counts.Inconclusive > 0, r.Counts.Pass == 0:
		// Decision M4S4-D-zeroassert: no assertion is not a pass.
		r.Outcome = OutcomeInconclusive
	default:
		r.Outcome = OutcomePass
	}
	return r
}

// stepLevel builds the step level for v.Steps[idx].
func stepLevel(in InspectStepInput, v *artifact.View, idx int, echo *Echo) *InspectStepResult {
	st := v.Steps[idx]
	r := &InspectStepResult{
		Report:          in.Report,
		StepID:          echo.Identifier(GrammarID, in.StepID),
		Status:          statusWord(st.Status),
		Assertions:      []AssertionRow{},
		Informees:       screenAll(st.Informees, echo),
		Witnesses:       screenAll(st.Witnesses, echo),
		Parties:         []StepPartyRow{},
		ClaimsScope:     claims.Scope,
		SensitivityNote: SensitivityNote,
		Untrusted:       []string{"/report", "/stepId", "/status", "/assertions", "/informees", "/witnesses", "/parties"},
	}
	for _, a := range v.Assertions {
		if assertionStep(a.ID) == st.ID {
			r.Assertions = append(r.Assertions, projectAssertion(a, true, echo))
		}
	}
	for _, pe := range st.Parties {
		row := StepPartyRow{Party: echo.Identifier(GrammarID, pe.Party), Events: len(pe.Events), Templates: []TemplateCount{}}
		// at maps a screened template to its index in row.Templates.
		at := map[string]int{}
		for _, e := range pe.Events {
			switch e.Kind {
			case artifact.EventCreated:
				row.Created++
			case artifact.EventExercised:
				row.Exercised++
			default:
				row.Unknown++
			}
			tpl := echo.Identifier(GrammarTPL, e.Template)
			if i, ok := at[tpl]; ok {
				row.Templates[i].Count++
				continue
			}
			at[tpl] = len(row.Templates)
			row.Templates = append(row.Templates, TemplateCount{Template: tpl, Count: 1})
		}
		r.Parties = append(r.Parties, row)
	}
	return r
}

// partyLevel builds the party level for in.Party at v.Steps[idx].
func partyLevel(in InspectStepInput, v *artifact.View, idx int, echo *Echo) *InspectPartyResult {
	st := v.Steps[idx]
	r := &InspectPartyResult{
		Report:          in.Report,
		StepID:          echo.Identifier(GrammarID, in.StepID),
		Party:           echo.Identifier(GrammarID, in.Party),
		Status:          statusWord(st.Status),
		Events:          []EventRow{},
		Assertions:      []AssertionRow{},
		ClaimsScope:     claims.Scope,
		SensitivityNote: SensitivityNote,
		Untrusted:       []string{"/report", "/stepId", "/party", "/status", "/events", "/assertions"},
	}
	for _, pe := range st.Parties {
		if pe.Party != in.Party {
			continue
		}
		for _, e := range pe.Events {
			r.Events = append(r.Events, EventRow{Kind: e.Kind, Template: echo.Identifier(GrammarTPL, e.Template), CID: "cid-" + strconv.Itoa(e.CID)})
		}
	}
	for _, a := range v.Assertions {
		if assertionStep(a.ID) != st.ID {
			continue
		}
		party := ""
		if m := aidVisible.FindStringSubmatch(a.ID); m != nil {
			party = m[2]
		}
		if party == in.Party || a.Evidence.Party == in.Party {
			r.Assertions = append(r.Assertions, projectAssertion(a, true, echo))
		}
	}
	return r
}

// assertionStep returns the raw step part of an assertion id: the text
// before the first "." (design note R26), or "" for an invariant or an id
// without a ".".
func assertionStep(id string) string {
	if aidInvariant.MatchString(id) {
		return ""
	}
	step, _, ok := strings.Cut(id, ".")
	if !ok {
		return ""
	}
	return step
}

// projectAssertion reduces one assertion; withEvidence adds the evidence
// row (step and party levels).
func projectAssertion(a artifact.AssertionView, withEvidence bool, echo *Echo) AssertionRow {
	row := AssertionRow{ID: screenAID(a.ID, echo), Outcome: a.Outcome}
	if m := aidVisible.FindStringSubmatch(a.ID); m != nil {
		row.Step = echo.Identifier(GrammarID, m[1])
		row.Party = echo.Identifier(GrammarID, m[2])
		row.Template = echo.Identifier(GrammarTPL, m[3])
	} else if m := aidStepSuffix.FindStringSubmatch(a.ID); m != nil {
		row.Step = echo.Identifier(GrammarID, m[1])
	} else if s := assertionStep(a.ID); s != "" {
		row.Step = echo.Identifier(GrammarID, s)
	}
	row.Rule = ruleOf(a.Reason)
	row.Hint = ruleHints[row.Rule]
	if m := locationSuffix.FindStringSubmatch(a.Location); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			row.Line = n
		}
	}
	if withEvidence {
		e := a.Evidence
		ev := &EvidenceRow{Type: e.Tag, Visible: e.Visible}
		if e.Party != "" {
			ev.Party = echo.Identifier(GrammarID, e.Party)
		}
		if e.Template != "" {
			ev.Template = echo.Identifier(GrammarTPL, e.Template)
		}
		if e.Derived == "witness" || e.Derived == "non-witness" || e.Derived == "unknown" {
			ev.Derived = e.Derived
		}
		if e.Observed == "present" || e.Observed == "absent" || e.Observed == "unknown" {
			ev.Observed = e.Observed
		}
		row.Evidence = ev
	}
	return row
}

// screenAID applies the AID echo rule, which includes the secret-shape
// screen of every segment of the id (decisions M4S4-D-aidsegments and
// M4G2H-D-seps). The section 6 prefix rules look only at the start of a
// value, so without the segment screen a token embedded as the party of
// "step.expect.visible[ghp_...][M:T]" would be echoed inside the id even
// though the party field itself is withheld. The suffix screen lives in
// [Screen] (suffixLooksLikeSecret, since M4-S5a: it looks at every suffix
// after a byte that is not a letter or digit, for every grammar, and at
// the glued credential shapes anywhere), so this function only keeps the
// count of withheld values.
func screenAID(id string, echo *Echo) string {
	return echo.Identifier(GrammarAID, id)
}

// ruleOf maps a reason to its closed rule (design note R29): "" for no
// reason, the rule before the first ":" when it is listed, "ledger" for a
// reason starting with "ledger:", and "other" otherwise.
func ruleOf(reason string) string {
	if reason == "" {
		return ""
	}
	if strings.HasPrefix(reason, "ledger:") {
		return "ledger"
	}
	head, _, _ := strings.Cut(reason, ":")
	if _, ok := ruleHints[head]; ok && head != "ledger" && head != "other" {
		return head
	}
	return "other"
}

// projectMeta applies R04-R09.
func projectMeta(m artifact.MetaView, echo *Echo) InspectMeta {
	out := InspectMeta{Backend: OtherWord, Tier: m.Tier, EvidenceClass: OtherWord}
	if m.Backend == "sandbox" || m.Backend == "localnet" {
		out.Backend = m.Backend
	}
	if m.EvidenceClass == "observed" || m.EvidenceClass == "derived" || m.EvidenceClass == "observed+derived" {
		out.EvidenceClass = m.EvidenceClass
	}
	if m.Tier != "T1" && m.Tier != "T2" && m.Tier != "T3" {
		out.Tier = OtherWord
	}
	if m.Cdx != "" {
		out.Cdx = echo.Identifier(GrammarVER, m.Cdx)
	}
	if m.SDK != "" {
		out.SDK = echo.Identifier(GrammarVER, m.SDK)
	}
	if m.DPM != "" {
		out.DPM = echo.Identifier(GrammarVER, m.DPM)
	}
	return out
}

// statusWord applies R16: ok, failed, skipped, or other.
func statusWord(s string) string {
	if s == "ok" || s == "failed" || s == "skipped" {
		return s
	}
	return OtherWord
}

// screenAll applies the ID echo rule to each name.
func screenAll(names []string, echo *Echo) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, echo.Identifier(GrammarID, n))
	}
	return out
}
