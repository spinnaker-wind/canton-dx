// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// SchemaV1 is the report schema identifier written as Report.Schema.
const SchemaV1 = "cdx.report.v1"

// SensitivityCrossParty is the default Report.Sensitivity: the document
// combines per-party ledger projections into one cross-party view.
const SensitivityCrossParty = "cross-party"

// Teardown reason codes: the fixed strings Report.Teardown may hold.
// Each code names one way the sandbox failed to stop cleanly after a
// run. The set is closed on purpose: a report never carries free text
// in this field, so a golden stays byte-stable and nothing a sandbox
// printed can leak into it. A new code needs agreement on issue #151
// first (see TeardownCodes).
const (
	// TeardownLoopbackViolation: the loopback-only check that runs
	// immediately before the sandbox is stopped (ADR 0007) found a
	// socket that was not bound to loopback.
	TeardownLoopbackViolation = "LOOPBACK-VIOLATION"
)

// TeardownCodes lists every value Report.Teardown may hold besides the
// empty string, in the order the schema lists them
// (schemas/report.v1.json, property "teardown"). Write and Normalize
// reject any other value with ErrTeardownCode.
var TeardownCodes = []string{TeardownLoopbackViolation}

// ErrTeardownCode: Report.Teardown holds a value that is not in
// TeardownCodes. The CLI never builds such a report; the check is a
// guard against free text reaching the file.
var ErrTeardownCode = errors.New("artifact: unknown teardown reason code")

// ErrBackendRequired: Report.Meta.Backend is empty (or only white space
// or characters that sanitizing deletes). Write and WriteNormalized
// return it and write nothing: a report that does not say which backend
// produced it cannot be read as a claim (issue #139). The runner fills
// "sandbox" when the caller leaves Backend empty, so a production report
// never hits this.
var ErrBackendRequired = errors.New("artifact: meta.backend is required")

// ErrTierRequired: Report.Meta.Tier is empty or is not exactly one of
// "T1", "T2" or "T3" (the enum in schemas/report.v1.json). There is no
// trimming and no case folding: " T2" and "t2" are rejected. The text
// never echoes the rejected value, which is untrusted.
var ErrTierRequired = errors.New("artifact: meta.tier is required (T1, T2 or T3)")

// ErrEvidenceClassRequired: Report.Meta.EvidenceClass is empty (or only
// white space or characters that sanitizing deletes). The schema gives
// evidenceClass no fixed vocabulary, so only "present" is checked.
var ErrEvidenceClassRequired = errors.New("artifact: meta.evidenceClass is required")

// validTiers lists the only values Meta.Tier may hold, in the order the
// schema lists them. A fixed list, not a prefix or a pattern, so a typo
// can never be accepted.
var validTiers = []string{"T1", "T2", "T3"}

// Size caps applied before encoding. Exceeding a cap returns
// safeio.ErrTooLarge (the CLI maps this to exit 4). The bounds exist
// so a huge or attacker-shaped report cannot blow the writer or a CI log.
const (
	// MaxSteps is the maximum number of Step values in one report.
	MaxSteps = 10000
	// MaxAssertions is the maximum number of Assertion values in one report.
	MaxAssertions = 10000
	// MaxParties is the maximum number of entries in Report.Parties.
	MaxParties = 10000
	// MaxFieldBytes is the maximum length of selected string fields
	// (meta, party names and hints, step id/status/updateId/duration,
	// assertion id/outcome/reason/location), in bytes.
	MaxFieldBytes = 8 << 10
	// MaxWriteBytes is the maximum size of the encoded JSON, shared
	// with safeio so a file write and an io.Writer write use the same cap.
	MaxWriteBytes = safeio.MaxWriteBytes
	// MaxTreeNodes is the maximum number of values walked in
	// NormalizedTree, CostEstimation, observed events, and assertion
	// Evidence. Nested maps and slices count as one node each, plus
	// each child.
	MaxTreeNodes = 100000
)

// Report is a cdx report v1 document: schema and sensitivity, an
// optional run-level teardown code, a Meta header, the party map, the
// executed steps, and the assertion results.
type Report struct {
	Schema      string `json:"schema"`
	Sensitivity string `json:"sensitivity"`
	// Teardown is the reason code for a sandbox that did not stop
	// cleanly after the run: empty (and left out of the JSON) when
	// teardown succeeded, otherwise one of TeardownCodes. It is a
	// run-level field, placed before Meta, and it is not volatile, so
	// the normalized view keeps it. A report that leaves it empty has
	// exactly the bytes it had before the field existed.
	Teardown   string            `json:"teardown,omitempty"`
	Meta       Meta              `json:"meta"`
	Parties    map[string]string `json:"parties"`
	Steps      []Step            `json:"steps"`
	Assertions []Assertion       `json:"assertions"`
}

// Meta is the report header. Backend, tier, evidence class, and claims
// scope are always present; tool versions, timestamps, and the ledger
// read window are optional.
type Meta struct {
	Cdx           string        `json:"cdx,omitempty"`
	SDK           string        `json:"sdk,omitempty"`
	DPM           string        `json:"dpm,omitempty"`
	Backend       string        `json:"backend"`
	Tier          string        `json:"tier"`
	EvidenceClass string        `json:"evidenceClass"`
	ReadInterval  *ReadInterval `json:"readInterval,omitempty"`
	ClaimsScope   string        `json:"claimsScope"`
	Timestamps    *Timestamps   `json:"timestamps,omitempty"`
}

// Timestamps are UTC instants. They are volatile and omitted from the
// normalized view.
type Timestamps struct {
	Started string `json:"started,omitempty"`
	Ended   string `json:"ended,omitempty"`
}

// ReadInterval is the ledger read window (before, after].
type ReadInterval struct {
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// Step is one executed scenario step.
type Step struct {
	ID             string    `json:"id"`
	Status         string    `json:"status"`
	UpdateID       string    `json:"updateId,omitempty"`
	NormalizedTree any       `json:"normalizedTree,omitempty"`
	Derived        *Derived  `json:"derived,omitempty"`
	Observed       *Observed `json:"observed,omitempty"`
	Diff           *Diff     `json:"diff,omitempty"`
	CostEstimation any       `json:"costEstimation,omitempty"`
	Duration       string    `json:"duration,omitempty"`
}

// Derived is the ledger-model projection for a step.
type Derived struct {
	Informees []string `json:"informees,omitempty"`
	Witnesses []string `json:"witnesses,omitempty"`
}

// Observed is the per-party ledger stream for a step.
type Observed struct {
	ByParty map[string]PartyObservation `json:"byParty,omitempty"`
}

// PartyObservation is one party's observed events and ending offset.
type PartyObservation struct {
	Events []any  `json:"events,omitempty"`
	Offset string `json:"offset,omitempty"`
}

// Diff lists contracts created or archived in a step.
type Diff struct {
	Created  []ContractRef `json:"created,omitempty"`
	Archived []ContractRef `json:"archived,omitempty"`
}

// ContractRef names a contract by id and template.
type ContractRef struct {
	ContractID string `json:"contractId,omitempty"`
	Template   string `json:"template,omitempty"`
}

// Assertion is one scenario assertion result.
type Assertion struct {
	ID       string `json:"id"`
	Outcome  string `json:"outcome"`
	Evidence any    `json:"evidence,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Location string `json:"location,omitempty"`
}

func checkCaps(r Report) error {
	if len(r.Parties) > MaxParties {
		return fmt.Errorf("%w: %d parties (max %d)", safeio.ErrTooLarge, len(r.Parties), MaxParties)
	}
	if len(r.Steps) > MaxSteps {
		return fmt.Errorf("%w: %d steps (max %d)", safeio.ErrTooLarge, len(r.Steps), MaxSteps)
	}
	if len(r.Assertions) > MaxAssertions {
		return fmt.Errorf("%w: %d assertions (max %d)", safeio.ErrTooLarge, len(r.Assertions), MaxAssertions)
	}
	if overField(r.Meta.Backend, r.Meta.Tier, r.Meta.EvidenceClass, r.Meta.ClaimsScope, r.Meta.Cdx, r.Meta.SDK, r.Meta.DPM) {
		return fmt.Errorf("%w: meta field", safeio.ErrTooLarge)
	}
	for name, hint := range r.Parties {
		if overField(name, hint) {
			return fmt.Errorf("%w: party field", safeio.ErrTooLarge)
		}
	}
	for _, s := range r.Steps {
		if overField(s.ID, s.Status, s.UpdateID, s.Duration) {
			return fmt.Errorf("%w: step field", safeio.ErrTooLarge)
		}
	}
	for _, a := range r.Assertions {
		if overField(a.ID, a.Outcome, a.Reason, a.Location) {
			return fmt.Errorf("%w: assertion field", safeio.ErrTooLarge)
		}
	}
	var nodes int
	var walk func(any)
	walk = func(v any) {
		nodes++
		if nodes > MaxTreeNodes {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	for _, s := range r.Steps {
		walk(s.NormalizedTree)
		walk(s.CostEstimation)
		if s.Observed != nil {
			for _, obs := range s.Observed.ByParty {
				walk(obs.Events)
			}
		}
	}
	for _, a := range r.Assertions {
		walk(a.Evidence)
	}
	if nodes > MaxTreeNodes {
		return fmt.Errorf("%w: tree nodes", safeio.ErrTooLarge)
	}
	return nil
}

// checkTeardown returns ErrTeardownCode unless r.Teardown is empty or
// one of TeardownCodes. It runs before sanitizing, so a rejected value
// is never rewritten into a different, accepted one.
func checkTeardown(r Report) error {
	if r.Teardown != "" && !slices.Contains(TeardownCodes, r.Teardown) {
		return fmt.Errorf("%w: %q", ErrTeardownCode, sanitize.String(r.Teardown))
	}
	return nil
}

// checkMeta returns the first of ErrBackendRequired, ErrTierRequired and
// ErrEvidenceClassRequired that applies to r.Meta, or nil when the three
// required header fields are usable (issue #139). It is a pure function
// of r and reads nothing else.
//
// The order is fixed (backend, tier, evidence class) so a report with
// several bad fields always reports the same single cause.
//
// Backend and evidence class count as missing when they are empty or
// hold only white space. Tier must be exactly one of validTiers.
// Write calls checkMeta twice: once on the caller's report and once on
// the sanitized copy, because sanitizing deletes characters such as the
// zero-width space; a value made only of those would pass the first
// check and then be written as an empty string.
func checkMeta(r Report) error {
	if strings.TrimSpace(r.Meta.Backend) == "" {
		return ErrBackendRequired
	}
	if !slices.Contains(validTiers, r.Meta.Tier) {
		return ErrTierRequired
	}
	if strings.TrimSpace(r.Meta.EvidenceClass) == "" {
		return ErrEvidenceClassRequired
	}
	return nil
}

func overField(ss ...string) bool {
	for _, s := range ss {
		if len(s) > MaxFieldBytes {
			return true
		}
	}
	return false
}

func prepare(r Report) Report {
	if r.Schema == "" {
		r.Schema = SchemaV1
	}
	if r.Sensitivity == "" {
		r.Sensitivity = SensitivityCrossParty
	}
	if r.Meta.ClaimsScope == "" {
		r.Meta.ClaimsScope = claims.Scope
	}
	if r.Parties == nil {
		r.Parties = map[string]string{}
	}
	if r.Steps == nil {
		r.Steps = []Step{}
	}
	if r.Assertions == nil {
		r.Assertions = []Assertion{}
	}
	return r
}

func sanitizeReport(r Report) (Report, error) {
	r.Schema = sanitize.String(r.Schema)
	r.Sensitivity = sanitize.String(r.Sensitivity)
	r.Meta.Cdx = sanitize.String(r.Meta.Cdx)
	r.Meta.SDK = sanitize.String(r.Meta.SDK)
	r.Meta.DPM = sanitize.String(r.Meta.DPM)
	r.Meta.Backend = sanitize.String(r.Meta.Backend)
	r.Meta.Tier = sanitize.String(r.Meta.Tier)
	r.Meta.EvidenceClass = sanitize.String(r.Meta.EvidenceClass)
	r.Meta.ClaimsScope = sanitize.String(r.Meta.ClaimsScope)
	if r.Meta.ReadInterval != nil {
		ri := *r.Meta.ReadInterval
		ri.Before = sanitize.String(ri.Before)
		ri.After = sanitize.String(ri.After)
		r.Meta.ReadInterval = &ri
	}
	if r.Meta.Timestamps != nil {
		ts := *r.Meta.Timestamps
		ts.Started = sanitize.String(ts.Started)
		ts.Ended = sanitize.String(ts.Ended)
		r.Meta.Timestamps = &ts
	}
	parties := make(map[string]string, len(r.Parties))
	seenParties := make(map[string]struct{}, len(r.Parties))
	for name, hint := range r.Parties {
		nk, err := sanitize.MapKey(seenParties, name)
		if err != nil {
			return Report{}, err
		}
		parties[nk] = sanitize.String(hint)
	}
	r.Parties = parties
	steps := make([]Step, len(r.Steps))
	for i, s := range r.Steps {
		s.ID = sanitize.String(s.ID)
		s.Status = sanitize.String(s.Status)
		s.UpdateID = sanitize.String(s.UpdateID)
		s.Duration = sanitize.String(s.Duration)
		tree, err := sanitize.Value(s.NormalizedTree)
		if err != nil {
			return Report{}, err
		}
		s.NormalizedTree = tree
		cost, err := sanitize.Value(s.CostEstimation)
		if err != nil {
			return Report{}, err
		}
		s.CostEstimation = cost
		if s.Derived != nil {
			d := *s.Derived
			d.Informees = sanitizeStrings(d.Informees)
			d.Witnesses = sanitizeStrings(d.Witnesses)
			s.Derived = &d
		}
		if s.Observed != nil {
			o := Observed{ByParty: make(map[string]PartyObservation, len(s.Observed.ByParty))}
			seenParty := make(map[string]struct{}, len(s.Observed.ByParty))
			for k, v := range s.Observed.ByParty {
				nk, err := sanitize.MapKey(seenParty, k)
				if err != nil {
					return Report{}, err
				}
				v.Offset = sanitize.String(v.Offset)
				ev, err := sanitize.Value(v.Events)
				if err != nil {
					return Report{}, err
				}
				v.Events, err = asSlice(ev)
				if err != nil {
					return Report{}, err
				}
				o.ByParty[nk] = v
			}
			s.Observed = &o
		}
		if s.Diff != nil {
			d := *s.Diff
			d.Created = sanitizeRefs(d.Created)
			d.Archived = sanitizeRefs(d.Archived)
			s.Diff = &d
		}
		steps[i] = s
	}
	r.Steps = steps
	as := make([]Assertion, len(r.Assertions))
	for i, a := range r.Assertions {
		a.ID = sanitize.String(a.ID)
		a.Outcome = sanitize.String(a.Outcome)
		a.Reason = sanitize.String(a.Reason)
		a.Location = sanitize.String(a.Location)
		ev, err := sanitize.Value(a.Evidence)
		if err != nil {
			return Report{}, err
		}
		a.Evidence = ev
		as[i] = a
	}
	r.Assertions = as
	return r, nil
}

func asSlice(v any) ([]any, error) {
	if v == nil {
		return nil, nil
	}
	s, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: events is not a JSON array", sanitize.ErrValue)
	}
	return s, nil
}

func sanitizeStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = sanitize.String(s)
	}
	return out
}

func sanitizeRefs(in []ContractRef) []ContractRef {
	if in == nil {
		return nil
	}
	out := make([]ContractRef, len(in))
	for i, r := range in {
		out[i] = ContractRef{ContractID: sanitize.String(r.ContractID), Template: sanitize.String(r.Template)}
	}
	return out
}
