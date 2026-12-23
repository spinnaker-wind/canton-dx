// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package safeio_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// ExampleReadFile shows ReadFile returning the bytes of a regular file
// inside a trusted directory, and refusing a relPath that starts with
// "-". The temporary directory path is never printed, so the checked
// output does not depend on the host.
func ExampleReadFile() {
	// rootDir is a disposable trusted workspace used only for this
	// example. Format: a directory under the process temp folder. It
	// is removed before the example exits so the host is left unchanged.
	// err records why that directory could not be created; a non-nil
	// value is printed so a setup failure cannot pass the Output check.
	rootDir, err := os.MkdirTemp("", "safeio-example-")
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	// RemoveAll errors are ignored on purpose: the example has already
	// printed its checked output, and leftover temp files are not part
	// of the ReadFile contract being shown.
	defer func() { _ = os.RemoveAll(rootDir) }()

	// payload is the exact UTF-8 content of the include file. Example:
	// `{"ok":true}`. It exists so the Output block can show a successful
	// read of a known short document.
	payload := []byte(`{"ok":true}`)
	if err := os.WriteFile(filepath.Join(rootDir, "args.json"), payload, 0o600); err != nil {
		fmt.Println("error:", err)
		return
	}

	// got is the byte slice returned by ReadFile for "args.json".
	// readErr must be nil for this regular file under the 64-byte cap.
	got, readErr := safeio.ReadFile(rootDir, "args.json", 64)
	fmt.Printf("%s %v\n", got, readErr == nil)

	// refused is the error from a relPath that starts with "-", which
	// ReadFile rejects as a flag-like name. The example prints
	// whether that error wraps ErrRefused, not the path or error text.
	_, refused := safeio.ReadFile(rootDir, "-flag.json", 64)
	fmt.Println(errors.Is(refused, safeio.ErrRefused))
	// Output:
	// {"ok":true} true
	// true
}
