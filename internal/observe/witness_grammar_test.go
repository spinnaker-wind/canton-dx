// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package observe_test

import (
	"context"
	"errors"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/observe"
)

// TestObserveRejectsMalformedWitness checks that a single witness party
// which equals the party read but is not a valid Daml-LF party identifier
// makes the read inconclusive (wrong-party read), and that a valid
// witness still reads.
func TestObserveRejectsMalformedWitness(t *testing.T) {
	for _, bad := range []string{"\u200b", "   ", "a.b", "alíce"} {
		f := &fakeLedger{pages: map[string]*observe.UpdatesPage{bad + "|": pg(4, 6, "", tx(5, bad))}}
		o, err := observe.New(f.dial)
		if err == nil {
			err = o.Provision(context.Background(), "participant_admin", []string{bad})
		}
		if err == nil {
			_, err = o.Observe(context.Background(), 4, 6)
		}
		// The read must fail closed. A spaces-only party is refused even
		// earlier, by the reader-rights check; the others reach the
		// witness check and end as a wrong-party read.
		var ie *observe.InconclusiveError
		var re *observe.RightsError
		if !errors.As(err, &ie) && !errors.As(err, &re) {
			t.Errorf("witness %q: err = %v, want an inconclusive or rights failure", bad, err)
		}
		if bad != "   " && (!errors.As(err, &ie) || ie.Reason != observe.WrongPartyRead) {
			t.Errorf("witness %q: err = %v, want inconclusive wrong-party read", bad, err)
		}
	}
	f := &fakeLedger{pages: map[string]*observe.UpdatesPage{"Alice::1220ab|": pg(4, 6, "", tx(5, "Alice::1220ab"))}}
	o, err := observe.New(f.dial)
	if err == nil {
		err = o.Provision(context.Background(), "participant_admin", []string{"Alice::1220ab"})
	}
	if err == nil {
		_, err = o.Observe(context.Background(), 4, 6)
	}
	if err != nil {
		t.Errorf("valid ledger party id: %v", err)
	}
}
