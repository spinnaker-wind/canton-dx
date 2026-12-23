// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package exitcode_test

import (
	"fmt"
	"os"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
)

// ExampleWriteTable shows the exit-code table and precedence line
// WriteTable prints for `cdx help`.
func ExampleWriteTable() {
	// err is the first I/O failure from WriteTable, or nil when
	// os.Stdout accepted the full table and precedence line
	// (WriteTable returns the first fmt.Fprintln or fmt.Fprintf error).
	// It is checked so a short write cannot pass this example: a
	// non-nil value is printed as "error: ..." and the Output block
	// fails, instead of being discarded with `_ =`.
	if err := exitcode.WriteTable(os.Stdout); err != nil {
		fmt.Println("error:", err)
	}
	// Output:
	// exit codes:
	//   0   ok
	//   1   assertion failed
	//   2   environment/prerequisite
	//   3   ledger rejected when success was expected
	//   4   invalid input
	//   5   policy denied
	//   6   inconclusive
	//   10  internal error
	//
	// precedence (highest wins): 10 > 2 > 4 > 5 > 1 > 3 > 6 > 0
}
