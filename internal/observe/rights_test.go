// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package observe_test

// Oracle for the C-12 observer rights guard (issue #292 slice 3, design
// note m2-test-runner-corpus.md D-5 and section 9). Every reader must
// hold exactly one right, CanReadAs for its own party; anything else is
// a *RightsError before any page is read.

import (
	"context"
	"errors"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/observe"
)

func TestRightsGuardOracle(t *testing.T) {
	ra := func(p string) observe.Right { return observe.Right{Kind: "CanReadAs", Party: p} }
	k := func(kind string) observe.Right { return observe.Right{Kind: kind} }
	rows := []struct {
		name   string
		rights []observe.Right
		refuse bool
	}{
		{"G01 exactly CanReadAs(own party)", []observe.Right{ra("Alice")}, false},
		{"G02 CanReadAsAnyParty", []observe.Right{k("CanReadAsAnyParty")}, true},
		{"G03 own CanReadAs plus CanReadAsAnyParty", []observe.Right{ra("Alice"), k("CanReadAsAnyParty")}, true},
		{"G04 ParticipantAdmin", []observe.Right{k("ParticipantAdmin")}, true},
		{"G05 CanActAs(own party)", []observe.Right{{Kind: "CanActAs", Party: "Alice"}}, true},
		{"G06 CanReadAs(another party)", []observe.Right{ra("Bob")}, true},
		{"G07 two CanReadAs rights", []observe.Right{ra("Alice"), ra("Bob")}, true},
		{"G08 no right", []observe.Right{}, true},
		{"G09 unknown kind", []observe.Right{k("Can Read")}, true},
	}
	for _, row := range rows {
		f := &fakeLedger{pages: map[string]*observe.UpdatesPage{}, rightsOverride: func(string) []observe.Right { return row.rights }}
		o, _ := observe.New(f.dial)
		if err := o.Provision(context.Background(), "participant_admin", []string{"Alice"}); err != nil {
			t.Fatalf("%s: Provision: %v", row.name, err)
		}
		_, err := o.Observe(context.Background(), 4, 6)
		var re *observe.RightsError
		refused := errors.As(err, &re) && errors.Is(err, observe.ErrObserverRights)
		if refused != row.refuse {
			t.Errorf("%s: refused = %v (err %v), want %v", row.name, refused, err, row.refuse)
		}
		if row.refuse && len(f.reqs) != 0 {
			t.Errorf("%s: %d page reads were made with a refused reader, want 0", row.name, len(f.reqs))
		}
		if row.refuse && re != nil && (re.Party != "Alice" || re.Detail == "") {
			t.Errorf("%s: RightsError = %+v", row.name, re)
		}
	}
}

// TestRightsGuardFailingTwin: the planted any-party reader is refused;
// the twin (the same Observer answering exactly what Provision granted)
// passes, so the planted right is what the guard refuses.
func TestRightsGuardFailingTwin(t *testing.T) {
	plant := func(string) []observe.Right { return []observe.Right{{Kind: "CanReadAsAnyParty"}} }
	f := &fakeLedger{pages: map[string]*observe.UpdatesPage{}, rightsOverride: plant}
	o, _ := observe.New(f.dial)
	_ = o.Provision(context.Background(), "participant_admin", []string{"Alice"})
	if err := o.CheckRights(context.Background()); !errors.Is(err, observe.ErrObserverRights) {
		t.Fatalf("planted any-party reader: CheckRights = %v, want ErrObserverRights", err)
	}
	f.rightsOverride = nil
	if err := o.CheckRights(context.Background()); err != nil {
		t.Fatalf("exact reader: CheckRights = %v, want nil", err)
	}
	if o.ReaderUserID("Alice") == "" || o.ReaderUserID("Bob") != "" {
		t.Fatal("ReaderUserID must name only provisioned parties")
	}
}

// TestRightsListingFailureIsInconclusive: a reader whose rights cannot
// be listed is an untrusted read (INCOMPLETE-READ), never a pass.
func TestRightsListingFailureIsInconclusive(t *testing.T) {
	f := &fakeLedger{fail: "rights", pages: map[string]*observe.UpdatesPage{}}
	o, _ := observe.New(f.dial)
	if err := o.Provision(context.Background(), "participant_admin", []string{"Alice"}); err != nil {
		t.Fatal(err)
	}
	var inc *observe.InconclusiveError
	if _, err := o.Observe(context.Background(), 4, 6); !errors.As(err, &inc) || len(f.reqs) != 0 {
		t.Fatalf("err = %v, reads %d; want an InconclusiveError and no read", err, len(f.reqs))
	}
}
