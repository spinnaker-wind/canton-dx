// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package observe_test

import (
	"context"
	"fmt"

	"github.com/spinnaker-wind/canton-dx/internal/observe"
)

// ExampleObserver shows the whole flow: make an Observer, provision a
// read-only user for Alice, and read her view of offsets (4, 6]. The
// fake ledger, tx and pg helpers are the ones the tests use.
func ExampleObserver() {
	// f serves Alice's single page with one created event at offset 5.
	f := &fakeLedger{pages: map[string]*observe.UpdatesPage{"Alice|": pg(4, 6, "", tx(5, "Alice"))}}
	// o is the Observer. Errors are ignored because a failure here
	// panics on the print line and fails the example anyway.
	o, _ := observe.New(f.dial)
	_ = o.Provision(context.Background(), "admin", []string{"Alice"})
	// views holds Alice's projection of the window.
	views, _ := o.Observe(context.Background(), 4, 6)
	fmt.Println(views[0].Party, len(views[0].Events), views[0].Events[0].Kind, views[0].Events[0].Offset)
	// Output: Alice 1 CreatedEvent 5
}
