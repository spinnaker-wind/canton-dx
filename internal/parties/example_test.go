// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package parties_test

import (
	"context"
	"fmt"

	"github.com/spinnaker-wind/canton-dx/internal/parties"
)

// ExampleNewMap shows NewMap, Put, and Party recording a known
// scenario name and looking up the ledger party id a caller already
// holds, without talking to a ledger.
func ExampleNewMap() {
	// names is the in-memory table of scenario names to ledger party
	// ids for one suite. It starts empty. Put rejects a second bind
	// for the same name. It exists so later steps can resolve a short
	// name such as "Alice" to the id the ledger issued.
	names := parties.NewMap()

	// putErr records why the "Alice" binding could not be stored.
	// Format: a Go error; nil means the name is now bound. A non-nil
	// value is printed so a failed Put cannot pass this example's
	// Output check.
	putErr := names.Put("Alice", "Alice::example")
	if putErr != nil {
		fmt.Println(putErr)
		return
	}

	// partyID is the ledger party id stored for the scenario name
	// "Alice". Format: a Canton party identifier, written as a name,
	// two colons, and a participant suffix, for example
	// "Alice::example". Party treats a missing or only-reserved name
	// as an error. It exists to show that a later lookup returns the
	// same id Put stored.
	//
	// lookupErr records why the lookup failed. Format: a Go error;
	// nil means partyID is the bound id. A non-nil value is printed
	// so a failed lookup cannot pass this example silently.
	partyID, lookupErr := names.Party("Alice")
	if lookupErr != nil {
		fmt.Println(lookupErr)
		return
	}
	fmt.Println(partyID)
	// Output:
	// Alice::example
}

// fixedAllocator is a test stand-in for a ledger party allocator.
// It returns one fixed party id and never calls the network. The
// zero value is ready to use and is safe to copy: it has no fields.
// It exists so ExampleAllocate can show the Allocate flow without
// a live ledger or a random id in the Output block.
type fixedAllocator struct{}

// AllocateParty is the [parties.Allocator] implementation for
// fixedAllocator. It ignores the hint Allocate built and returns the
// fixed party id "Alice::example", so the example Output stays
// deterministic.
//
// a is the unused receiver. It has no fields, so any value, including
// the zero value, behaves the same. It exists only to satisfy the
// Allocator method set.
//
// ctx is the cancellation context Allocate passes through to the
// ledger client. This stub does not wait or read ctx. A canceled
// ctx still yields the same fixed id, so the example does not depend
// on timing.
//
// hint is the run-unique party hint Allocate reserved, in the form
// name + "-" + 32 lowercase hex characters. The stub must not print
// or return hint, because the run id comes from crypto/rand and would
// make Output non-deterministic.
//
// The first result is the party id this stub pretends the ledger
// issued. It is always "Alice::example" and is never empty, because
// Allocate rejects an empty id at bind time.
//
// The error result is always nil: this stub never fails, so the
// example shows the successful reserve-then-allocate path.
func (a fixedAllocator) AllocateParty(ctx context.Context, hint string) (string, error) {
	return "Alice::example", nil
}

// ExampleAllocate shows Allocate reserving a scenario name, asking
// a stub Allocator for a party id, and binding that id in a Map
// (the "Reserve then allocate" pattern). The stub returns a fixed
// id so the Output does not include the random run suffix NewRun
// puts in the hint.
func ExampleAllocate() {
	// run is the per-suite identifier Allocate mixes into every
	// party hint, so two suites sharing one sandbox do not collide.
	// Format: 32 lowercase hex characters from 16 crypto/rand bytes.
	// The id field is unexported; (*Run).ID() returns a copy. It must
	// not be reused across process retries, and it must not be
	// printed: the bytes are random. It exists because Allocate
	// requires a Run before it will reserve a name.
	//
	// runErr records why a Run could not be created. Format: a Go
	// error; nil means run is usable. It exists so a missing Run
	// cannot reach Allocate, and so a rare entropy failure fails this
	// example instead of panicking.
	run, runErr := parties.NewRun()
	if runErr != nil {
		fmt.Println(runErr)
		return
	}

	// names is the empty name-to-party table Allocate will bind
	// "Alice" into. A name may be reserved while the allocator call
	// is in flight. A reserved name is not yet visible to Party.
	// After a successful Allocate, Party returns the bound id. It
	// exists so the example can show that the id Allocate returns is
	// the same id a later lookup finds.
	names := parties.NewMap()

	// partyID is the ledger party id Allocate bound for "Alice".
	// Format: the id the stub returned, always "Alice::example" in
	// this example. An empty id is rejected and the reservation is
	// dropped. It exists to show the successful return value of
	// Allocate.
	//
	// allocErr records why allocation failed. Format: a Go error;
	// nil means partyID is bound in names. Errors mention names,
	// never party ids. A non-nil value is printed so a failed
	// allocate cannot pass this example's Output check.
	partyID, allocErr := parties.Allocate(context.Background(), fixedAllocator{}, run, names, "Alice")
	if allocErr != nil {
		fmt.Println(allocErr)
		return
	}

	// mappedID is the party id Party now returns for "Alice".
	// Format and valid values are the same as partyID. After a
	// successful Allocate it must equal partyID. It exists to show
	// that Allocate's bind is visible to a later lookup, not only
	// as the function result.
	//
	// lookupErr records why the lookup failed. Format: a Go error;
	// nil means mappedID is the bound id. Allocate releases a
	// reservation if bind fails, so a reserved-only name does not
	// remain after Allocate returns. This lookup still checks that
	// the bind is visible. A non-nil value is printed so a missing
	// bind cannot pass silently.
	mappedID, lookupErr := names.Party("Alice")
	if lookupErr != nil {
		fmt.Println(lookupErr)
		return
	}
	fmt.Println(partyID)
	fmt.Println(mappedID)
	// Output:
	// Alice::example
	// Alice::example
}
