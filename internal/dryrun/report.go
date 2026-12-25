// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

// report.go: what "cdx dry-run" prints. Two forms share one data model:
// text for humans and JSON (--format json) for scripts. Both are built
// only from sanitized strings. The JSON document carries a "normalized"
// section that is byte-stable across runs of the same command on fresh
// sandboxes (M3 plan Q-M3-4, acceptance "two-run normalized equality").

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Schema names the dry-run JSON document. It is NOT report.v1
// (schemas/ is a protected path and stays untouched in S8); the "v0"
// says the shape may still change before it gets a schema file.
const Schema = "cdx-dry-run/v0"

// Rejection is a ledger rejection in the report.
type Rejection struct {
	// Code is the participant's allowlisted error code.
	Code string `json:"code"`
	// HTTPStatus is the HTTP status of the answer.
	HTTPStatus int `json:"httpStatus"`
}

// NodeOut is one tree node in the report. Party lists hold display
// names (see Names); contract ids are raw in the full view and
// placeholders in the normalized view.
type NodeOut struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind"`
	TemplateID      string    `json:"templateId,omitempty"`
	InterfaceID     string    `json:"interfaceId,omitempty"`
	Choice          string    `json:"choice,omitempty"`
	Consuming       bool      `json:"consuming,omitempty"`
	ContractID      string    `json:"contractId,omitempty"`
	Signatories     []string  `json:"signatories,omitempty"`
	Stakeholders    []string  `json:"stakeholders,omitempty"`
	ActingParties   []string  `json:"actingParties,omitempty"`
	ChoiceObservers []string  `json:"choiceObservers,omitempty"`
	RolledBack      bool      `json:"rolledBack,omitempty"`
	Children        []NodeOut `json:"children,omitempty"`
}

// Normalized is the run-independent part of a dry-run: no ledger party
// ids (symbolic names), no contract ids (placeholders "cid-1", "cid-2"
// in first-seen order), no command id, no hash, no ledger offsets, no
// cost estimation (it holds a timestamp; SPEC section 5 rule 4).
type Normalized struct {
	Mode                string     `json:"mode"`
	Step                string     `json:"step,omitempty"`
	Outcome             Outcome    `json:"outcome"`
	Rejection           *Rejection `json:"rejection,omitempty"`
	ActAs               []string   `json:"actAs"`
	RequiredAuthorizers []string   `json:"requiredAuthorizers"`
	TransactionVersion  string     `json:"transactionVersion,omitempty"`
	Tree                []NodeOut  `json:"tree,omitempty"`
}

// Report is the whole JSON document.
type Report struct {
	// Schema is always Schema.
	Schema string `json:"schema"`
	// Status is prepared.Status ("decoded, hash not verified").
	Status string `json:"status"`
	// Mode is "scenario", "create" or "exercise"; Step is the scenario
	// step id in scenario mode.
	Mode string `json:"mode"`
	Step string `json:"step,omitempty"`
	// Outcome and Rejection are the participant's decision.
	Outcome   Outcome    `json:"outcome"`
	Rejection *Rejection `json:"rejection,omitempty"`
	// ActAs are the acting parties (display names).
	ActAs []string `json:"actAs"`
	// RequiredAuthorizers is RequiredAuthorizers(tree), display names.
	RequiredAuthorizers []string `json:"requiredAuthorizers"`
	// Tree is the interpreted tree with raw contract ids.
	Tree []NodeOut `json:"tree,omitempty"`
	// PreparedTransactionHash is the participant's hash, hex. Not verified.
	PreparedTransactionHash string `json:"preparedTransactionHash,omitempty"`
	// CostEstimation is the sanitized costEstimation object. Volatile;
	// asserted present, never compared by value.
	CostEstimation any `json:"costEstimation,omitempty"`
	// LedgerEnd is the offset read before and after the prepare.
	LedgerEnd struct {
		Before int64 `json:"before"`
		After  int64 `json:"after"`
	} `json:"ledgerEnd"`
	// Normalized is the run-independent view (see Normalized).
	Normalized Normalized `json:"normalized"`
	// ClaimsScope is claims.Scope, as in every cdx report.
	ClaimsScope string `json:"claimsScope"`
}

// Names maps ledger party ids to display names (the symbolic scenario
// or --act-as names). An id not in the map is shown as "party-N" in
// first-seen order, never raw in the normalized view.
type Names map[string]string

// RequiredAuthorizers returns the sorted, de-duplicated ledger party ids
// whose authority the ROOT action(s) need, as the prepared transaction
// states it (SPEC section 6 "authorizers"): a create needs its
// signatories, an exercise or fetch its acting parties (the
// controllers). A rolled-back root contributes nothing. Child nodes are
// shown in the tree, not here. This is not minimalActAs, which stays
// refused in M3 (Q-M3-6).
func RequiredAuthorizers(t *prepared.Tree) []string {
	set := map[string]bool{}
	if t != nil {
		for _, n := range t.Roots {
			if n.InRollback {
				continue
			}
			var ps []string
			switch n.Kind {
			case "create":
				ps = n.Signatories
			case "exercise", "fetch":
				ps = n.ActingParties
			}
			for _, p := range ps {
				set[p] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// namer turns raw values into printable ones for one view.
type namer struct {
	names     Names
	normalize bool
	parties   map[string]string
	cids      map[string]string
}

func newNamer(names Names, normalize bool) *namer {
	return &namer{names: names, normalize: normalize, parties: map[string]string{}, cids: map[string]string{}}
}

// party returns the display name for a ledger party id.
func (n *namer) party(id string) string {
	if name, ok := n.names[id]; ok {
		return sanitize.String(name)
	}
	if !n.normalize {
		return sanitize.String(id)
	}
	if p, ok := n.parties[id]; ok {
		return p
	}
	p := "party-" + strconv.Itoa(len(n.parties)+1)
	n.parties[id] = p
	return p
}

// list maps a party list and sorts the result (names sort differently
// from ids, and the order must not depend on the per-run id).
func (n *namer) list(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = n.party(id)
	}
	sort.Strings(out)
	return out
}

// cid returns the contract id or its placeholder.
func (n *namer) cid(id string) string {
	if id == "" || !n.normalize {
		return sanitize.String(id)
	}
	if c, ok := n.cids[id]; ok {
		return c
	}
	c := "cid-" + strconv.Itoa(len(n.cids)+1)
	n.cids[id] = c
	return c
}

// nodes converts the tree in transaction order.
func (n *namer) nodes(in []*prepared.Node) []NodeOut {
	if len(in) == 0 {
		return nil
	}
	out := make([]NodeOut, 0, len(in))
	for _, x := range in {
		out = append(out, NodeOut{
			ID: sanitize.String(x.ID), Kind: sanitize.String(x.Kind), TemplateID: sanitize.String(x.TemplateID),
			InterfaceID: sanitize.String(x.InterfaceID), Choice: sanitize.String(x.Choice), Consuming: x.Consuming,
			ContractID: n.cid(x.ContractID), Signatories: n.list(x.Signatories), Stakeholders: n.list(x.Stakeholders),
			ActingParties: n.list(x.ActingParties), ChoiceObservers: n.list(x.ChoiceObservers), RolledBack: x.InRollback,
			Children: n.nodes(x.Children),
		})
	}
	return out
}

// Input describes the dry-run that produced an Answer.
type Input struct {
	// Mode is "scenario", "create" or "exercise".
	Mode string
	// Step is the scenario step id (scenario mode only).
	Step string
	// ActAs are the acting ledger party ids.
	ActAs []string
	// Names maps ledger party ids to symbolic names.
	Names Names
}

// NewReport builds the report for one answer. It never fails on
// participant data: unparseable cost JSON is reported as absent.
func NewReport(in Input, a *Answer) Report {
	r := Report{Schema: Schema, Status: prepared.Status, Mode: in.Mode, Step: sanitize.String(in.Step), Outcome: a.Outcome, ClaimsScope: claims.Scope}
	if a.Outcome == OutcomeRejected {
		r.Rejection = &Rejection{Code: sanitize.String(a.RejectCode), HTTPStatus: a.RejectStatus}
	}
	full := newNamer(in.Names, false)
	r.ActAs = full.list(in.ActAs)
	r.RequiredAuthorizers = full.list(RequiredAuthorizers(a.Tree))
	if r.RequiredAuthorizers == nil {
		r.RequiredAuthorizers = []string{}
	}
	if a.Tree != nil {
		r.Tree = full.nodes(a.Tree.Roots)
		r.PreparedTransactionHash = hex.EncodeToString(a.Hash[:])
	}
	if len(a.CostEstimation) > 0 {
		var v any
		dec := json.NewDecoder(bytes.NewReader(a.CostEstimation))
		dec.UseNumber()
		if dec.Decode(&v) == nil {
			if s, err := sanitize.Value(v); err == nil {
				r.CostEstimation = s
			}
		}
	}
	r.LedgerEnd.Before, r.LedgerEnd.After = a.LedgerEndBefore, a.LedgerEndAfter
	r.Normalized = Normalize(in, a)
	return r
}

// Normalize returns the run-independent view of an answer. Two dry-runs
// of the same command on fresh sandboxes must give byte-identical JSON
// for it; TestNormalizedTwoRunEquality pins that with two answers that
// differ only in party ids, contract ids, hash, offsets and cost.
func Normalize(in Input, a *Answer) Normalized {
	nn := newNamer(in.Names, true)
	out := Normalized{Mode: in.Mode, Step: sanitize.String(in.Step), Outcome: a.Outcome}
	if a.Outcome == OutcomeRejected {
		out.Rejection = &Rejection{Code: sanitize.String(a.RejectCode), HTTPStatus: a.RejectStatus}
	}
	out.ActAs = nn.list(in.ActAs)
	out.RequiredAuthorizers = nn.list(RequiredAuthorizers(a.Tree))
	if out.RequiredAuthorizers == nil {
		out.RequiredAuthorizers = []string{}
	}
	if a.Tree != nil {
		out.TransactionVersion = sanitize.String(a.Tree.TransactionVersion)
		out.Tree = nn.nodes(a.Tree.Roots)
	}
	return out
}

// NormalizedJSON encodes the normalized view deterministically (struct
// field order, sorted party lists, two-space indent, trailing newline).
func NormalizedJSON(n Normalized) ([]byte, error) {
	b, err := json.MarshalIndent(n, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// WriteJSON writes the report as indented JSON with a trailing newline.
// HTML escaping is off so "<" and ">" in values print as themselves;
// every string in r is already sanitized.
func WriteJSON(w io.Writer, r Report) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// rejectionHint returns the sentence that follows a rejection code in the
// text report. "cdx explain" knows only the codes in the built-in error
// catalog (internal/errcatalog, the same catalog "cdx explain" reads), so
// the hint suggests "cdx explain <code>" only when that catalog holds the
// code. For any other code, such as COMMAND_PREPROCESSING_FAILED, it points
// to the error catalog reference instead of suggesting a lookup that would
// answer "Unknown error code". If the embedded catalog cannot be loaded,
// the hint also avoids suggesting "cdx explain" (fail closed).
func rejectionHint(code string) string {
	if cat, err := errcatalog.Embedded(); err == nil {
		if _, ok := cat.Lookup(code); ok {
			return fmt.Sprintf("Run \"cdx explain %s\" for the likely cause.", code)
		}
	}
	return "Look the code up in the error catalog reference; \"cdx explain\" knows only the cataloged codes."
}

// WriteText writes the human form of the report.
func WriteText(w io.Writer, r Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "dry-run (%s", r.Mode)
	if r.Step != "" {
		fmt.Fprintf(&b, " step %s", r.Step)
	}
	fmt.Fprintf(&b, "): %s\n", r.Outcome)
	if r.Rejection != nil {
		fmt.Fprintf(&b, "rejected by the participant: %s (HTTP %d). %s\n", r.Rejection.Code, r.Rejection.HTTPStatus, rejectionHint(r.Rejection.Code))
	}
	fmt.Fprintf(&b, "act as: [%s]\n", strings.Join(r.ActAs, ", "))
	if r.Outcome == OutcomeInterpretable {
		fmt.Fprintf(&b, "prepared transaction: %s\n", r.Status)
		fmt.Fprintf(&b, "required authorizers (root actions): [%s]\n", strings.Join(r.RequiredAuthorizers, ", "))
		fmt.Fprintf(&b, "prepared transaction hash: %s (not verified)\n", r.PreparedTransactionHash)
		b.WriteString("tree:\n")
		var walk func(ns []NodeOut, indent string)
		walk = func(ns []NodeOut, indent string) {
			for _, n := range ns {
				fmt.Fprintf(&b, "%s- %s %s", indent, n.Kind, n.ID)
				if n.TemplateID != "" {
					fmt.Fprintf(&b, " template=%s", n.TemplateID)
				}
				if n.InterfaceID != "" {
					fmt.Fprintf(&b, " interface=%s", n.InterfaceID)
				}
				if n.Choice != "" {
					fmt.Fprintf(&b, " choice=%s consuming=%t", n.Choice, n.Consuming)
				}
				if n.ContractID != "" {
					fmt.Fprintf(&b, " contract=%s", n.ContractID)
				}
				if n.RolledBack {
					b.WriteString(" rolled-back")
				}
				b.WriteString("\n")
				for _, f := range []struct {
					k string
					v []string
				}{{"signatories", n.Signatories}, {"stakeholders", n.Stakeholders}, {"acting parties", n.ActingParties}, {"choice observers", n.ChoiceObservers}} {
					if len(f.v) > 0 {
						fmt.Fprintf(&b, "%s    %s: [%s]\n", indent, f.k, strings.Join(f.v, ", "))
					}
				}
				walk(n.Children, indent+"  ")
			}
		}
		walk(r.Tree, "  ")
		if r.CostEstimation != nil {
			c, _ := json.Marshal(r.CostEstimation)
			fmt.Fprintf(&b, "cost estimation (volatile, not compared): %s\n", c)
		} else {
			b.WriteString("cost estimation: absent\n")
		}
	}
	fmt.Fprintf(&b, "ledger end: %d before, %d after (unchanged)\n", r.LedgerEnd.Before, r.LedgerEnd.After)
	fmt.Fprintf(&b, "\n%s\n", r.ClaimsScope)
	_, err := io.WriteString(w, b.String())
	return err
}
