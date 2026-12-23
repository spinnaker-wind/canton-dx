// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package fromprepared

import "os"

// readSource returns the text of a source file of this package (tests
// run with the package directory as the working directory).
func readSource(name string) (string, error) {
	b, err := os.ReadFile(name)
	return string(b), err
}
