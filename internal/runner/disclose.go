// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/parties"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// Caps on disclosed blobs. Over a cap is a hard failure, never
// truncation (the maintainers, #151 7533397761).
const (
	maxDisclosePerStep = 16
	maxBlobBytes       = 256 << 10
	maxStepBlobBytes   = 512 << 10
	maxRunBlobBytes    = 4 << 20
)

// disclosure is the run's private store of created-event blobs. A
// blob is opaque: it is never decoded, printed, logged, or put in the
// selector store, the report, or an error.
type disclosure struct {
	// need is the set of create step ids a later Disclose names.
	need map[string]bool
	// blobs maps a contract id to its disclosed form.
	blobs map[string]ledger.DisclosedContract
	// total is the blob bytes kept so far in this run.
	total int
}

// newDisclosure scans the steps for Disclose selectors and returns the
// store, or nil when no step discloses anything.
func newDisclosure(steps []Step) *disclosure {
	var d *disclosure
	for _, st := range steps {
		for _, s := range st.Disclose {
			sel, err := selector.Parse(s)
			if err != nil || sel.Kind != selector.KindCreated {
				continue
			}
			if d == nil {
				d = &disclosure{need: map[string]bool{}, blobs: map[string]ledger.DisclosedContract{}}
			}
			d.need[sel.Step] = true
		}
	}
	return d
}

// capture records the blobs of a step's created events when a later
// step discloses them, and returns the events with every blob removed,
// so the blob reaches nothing but this store.
func (d *disclosure) capture(stepID string, events json.RawMessage) (json.RawMessage, error) {
	if d == nil || !d.need[stepID] || len(bytes.TrimSpace(events)) == 0 {
		return events, nil
	}
	var arr []map[string]json.RawMessage
	if err := json.Unmarshal(events, &arr); err != nil {
		return nil, fmt.Errorf("runner: events: %w", err)
	}
	for _, ev := range arr {
		body, ok := ev["CreatedEvent"]
		if !ok {
			continue
		}
		var ce map[string]json.RawMessage
		if json.Unmarshal(body, &ce) != nil {
			continue
		}
		var cid, tid, blob string
		_ = json.Unmarshal(ce["contractId"], &cid)
		_ = json.Unmarshal(ce["templateId"], &tid)
		_ = json.Unmarshal(ce["createdEventBlob"], &blob)
		delete(ce, "createdEventBlob")
		if blob == "" || cid == "" {
			continue
		}
		if len(blob) > maxBlobBytes || d.total+len(blob) > maxRunBlobBytes {
			return nil, fmt.Errorf("runner: step %q: a created-event blob is over the size cap", clip(stepID))
		}
		d.total += len(blob)
		d.blobs[cid] = ledger.DisclosedContract{TemplateID: tid, ContractID: cid, Blob: blob}
		nb, err := json.Marshal(ce)
		if err != nil {
			return nil, err
		}
		ev["CreatedEvent"] = nb
	}
	return json.Marshal(arr)
}

// forStep resolves st.Disclose to the disclosed contracts to send.
// A contract with no captured blob fails closed.
func (d *disclosure) forStep(st Step, pmap *parties.Map, store *selector.Store) ([]ledger.DisclosedContract, error) {
	if len(st.Disclose) == 0 {
		return nil, nil
	}
	if len(st.Disclose) > maxDisclosePerStep {
		return nil, fmt.Errorf("runner: step %q: more than %d disclosed contracts", clip(st.ID), maxDisclosePerStep)
	}
	var out []ledger.DisclosedContract
	seen := map[string]bool{}
	size := 0
	for _, s := range st.Disclose {
		cid, err := resolveContract(s, pmap, store)
		if err != nil {
			return nil, err
		}
		if seen[cid] {
			continue
		}
		seen[cid] = true
		var dc ledger.DisclosedContract
		ok := false
		if d != nil {
			dc, ok = d.blobs[cid]
		}
		if !ok {
			return nil, fmt.Errorf("runner: step %q: no created-event blob was captured for a disclosed contract", clip(st.ID))
		}
		if size += len(dc.Blob); size > maxStepBlobBytes {
			return nil, fmt.Errorf("runner: step %q: disclosed blobs are over the per-step size cap", clip(st.ID))
		}
		out = append(out, dc)
	}
	return out, nil
}
