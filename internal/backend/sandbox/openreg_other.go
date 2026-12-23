// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package sandbox

import (
	"fmt"
	"os"
)

// openRegular refuses anything but a regular file (Lstat, then open).
// Start is Linux-only; this keeps the portable parser building.
func openRegular(path string) (*os.File, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", errNotRegular, fi.Mode().Type())
	}
	return os.Open(path)
}
