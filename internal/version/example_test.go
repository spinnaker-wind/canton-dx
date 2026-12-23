// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package version_test

import (
	"fmt"
	"os"

	"github.com/spinnaker-wind/canton-dx/internal/version"
)

// ExampleWrite shows version.Write in text form for a fixed Info
// literal, so the output does not depend on a link-time Version.
func ExampleWrite() {
	// info is the printed payload; literals keep Output stable if Version is overridden.
	info := version.Info{
		Cdx:       "0.0.0-dev",
		SDKPinned: "3.7.4",
		DPMPinned: "1.1.3",
	}
	// err is the failure from version.Write, or nil when os.Stdout
	// accepted the text line (Write returns the fmt.Fprintf error
	// for format "text", version.go:62-64). Format "text" is valid,
	// so a non-nil value is only an I/O failure. It is checked so a
	// short write cannot pass this example: a non-nil value is
	// printed as "error: ..." and the Output block fails, instead of
	// being discarded with `_ =`.
	if err := version.Write(os.Stdout, "text", info); err != nil {
		fmt.Println("error:", err)
	}
	// Output:
	// cdx 0.0.0-dev (sdk pin 3.7.4, dpm pin 1.1.3)
}
