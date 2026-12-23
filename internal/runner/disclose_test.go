// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
)

// blobSentinel is a marker that must reach the ledger request and
// nothing else.
const blobSentinel = "BLOBSENTINEL-0123456789"

// blobLedger is a Fake that adds a createdEventBlob to a created
// event when the request asks for blobs (or always, when forced), the
// way a ledger answers a filter with includeCreatedEventBlob.
type blobLedger struct {
	Fake
	force bool
}

func (b *blobLedger) SubmitAndWait(ctx context.Context, req ledger.SubmitRequest) (*ledger.Update, error) {
	u, err := b.Fake.SubmitAndWait(ctx, req)
	if err != nil || (!req.IncludeBlobs && !b.force) {
		return u, err
	}
	var arr []map[string]map[string]any
	if json.Unmarshal(u.Events, &arr) == nil {
		for _, ev := range arr {
			if ce, ok := ev["CreatedEvent"]; ok {
				ce["createdEventBlob"] = blobSentinel
			}
		}
		u.Events, _ = json.Marshal(arr)
	}
	return u, nil
}

// discloseScenario is a C-04 shape: Alice creates a target and a gate,
// and Charlie exercises on the gate with the target disclosed.
func discloseScenario(disclose ...string) Scenario {
	return Scenario{
		Name:    "disc",
		Parties: []string{"Alice", "Charlie"},
		Steps: []Step{
			{ID: "target", ActAs: []string{"Alice"}, Create: &Create{Template: "M:Target", Args: map[string]any{"owner": "$Alice"}}},
			{ID: "gate", ActAs: []string{"Alice"}, Create: &Create{Template: "M:Gate", Args: map[string]any{"owner": "$Alice"}}},
			{ID: "read", ActAs: []string{"Charlie"}, Disclose: disclose,
				Exercise: &Exercise{Contract: "$gate.created[M:Gate]", Choice: "Read", Args: map[string]any{"t": "$target.created[M:Target]"}}},
		},
	}
}

// TestRunDisclosesCreatedEventBlob pins the disclosure path: only the
// create step a later step discloses asks for blobs; the exercise
// step sends the blob with the contract id and template; and the blob
// is in no step events, selector value, reason or formatted value.
func TestRunDisclosesCreatedEventBlob(t *testing.T) {
	l := &blobLedger{}
	rep, err := Run(context.Background(), l, discloseScenario("$target.created[M:Target]"), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Submits) != 3 {
		t.Fatalf("submits = %d, want 3", len(l.Submits))
	}
	if !l.Submits[0].IncludeBlobs || l.Submits[1].IncludeBlobs || l.Submits[2].IncludeBlobs {
		t.Errorf("IncludeBlobs = %v %v %v, want only the target create",
			l.Submits[0].IncludeBlobs, l.Submits[1].IncludeBlobs, l.Submits[2].IncludeBlobs)
	}
	d := l.Submits[2].Disclosed
	if len(d) != 1 || d[0].ContractID != "cid-1" || d[0].TemplateID != "M:Target" || d[0].Blob != blobSentinel {
		t.Fatalf("Disclosed = %d entries, first %v", len(d), d)
	}
	for _, s := range rep.Steps {
		if strings.Contains(string(s.events), blobSentinel) || strings.Contains(s.Reason, blobSentinel) {
			t.Errorf("step %q holds the blob", s.ID)
		}
	}
	if got := fmt.Sprintf("%v %+v %#v %s", d[0], d[0], d[0], d[0]); strings.Contains(got, blobSentinel) {
		t.Errorf("formatted DisclosedContract leaks the blob: %q", got)
	}
}

// TestRunWithoutDiscloseSendsNothing pins that a scenario with no
// disclose key asks for no blobs and sends no disclosedContracts.
func TestRunWithoutDiscloseSendsNothing(t *testing.T) {
	l := &blobLedger{}
	if _, err := Run(context.Background(), l, discloseScenario(), "admin"); err != nil {
		t.Fatal(err)
	}
	for i, s := range l.Submits {
		if s.IncludeBlobs || len(s.Disclosed) != 0 {
			t.Errorf("submit %d: IncludeBlobs=%v Disclosed=%d", i, s.IncludeBlobs, len(s.Disclosed))
		}
	}
}

// TestRunDiscloseFailsClosed pins that a ledger which returns no blob
// stops the step before the exercise is submitted, with fixed text.
func TestRunDiscloseFailsClosed(t *testing.T) {
	l := &Fake{}
	rep, err := Run(context.Background(), l, discloseScenario("$target.created[M:Target]"), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Submits) != 2 {
		t.Fatalf("submits = %d, want 2 (no exercise)", len(l.Submits))
	}
	last := rep.Steps[len(rep.Steps)-1]
	if last.Committed || !strings.Contains(last.Reason, "no created-event blob was captured") {
		t.Fatalf("last step = %+v", last)
	}
}

// TestRunDiscloseCaps pins the caps: a blob over the per-blob cap and
// more than 16 disclosed contracts are hard failures.
func TestRunDiscloseCaps(t *testing.T) {
	d := newDisclosure(discloseScenario("$target.created[M:Target]").Steps)
	big := json.RawMessage(fmt.Sprintf(`[{"CreatedEvent":{"contractId":"c","templateId":"M:Target","createdEventBlob":%q}}]`, strings.Repeat("a", maxBlobBytes+1)))
	if _, err := d.capture("target", big); err == nil || !strings.Contains(err.Error(), "size cap") {
		t.Errorf("oversized blob: %v", err)
	}
	st := Step{ID: "read", Disclose: make([]string, maxDisclosePerStep+1)}
	if _, err := d.forStep(st, nil, nil); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("too many contracts: %v", err)
	}
}
