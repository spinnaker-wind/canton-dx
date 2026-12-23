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

// ExampleWriteFile shows WriteFile writing a regular file inside a
// temporary trusted directory. The directory path is never printed,
// so the Output does not depend on the host temp location.
func ExampleWriteFile() {
	// dir is a new empty directory used as the only trusted
	// destination for this example. Format: an absolute path in the
	// process temp area, created with the "cdx-safeio-example-"
	// prefix. It is non-empty and must be removed before the example
	// returns, including on write failure. It exists because
	// WriteFile will not create parent directories and must not be
	// pointed at an untrusted path (see docs/output-paths.md).
	//
	// mkdirErr records why the temporary directory could not be
	// created. Format: a Go error; nil means dir exists and is
	// writable. The error text can include a host path, so it is
	// not printed: a failure uses a fixed message instead, which
	// still breaks the Output check.
	dir, mkdirErr := os.MkdirTemp("", "cdx-safeio-example-")
	if mkdirErr != nil {
		fmt.Println("mkdir temp failed")
		return
	}
	// RemoveAll deletes dir after the example prints the file
	// contents, or after a failed write. The returned error is
	// ignored because a leftover file in the process temp area is
	// not part of the package API and must not appear in Output.
	defer func() { _ = os.RemoveAll(dir) }()

	// dest is the file WriteFile should create inside dir. Format:
	// dir joined with the leaf name "report.txt". The leaf must have
	// no ".." and no extra separator, and it must not be a symlink.
	// The parent must already exist. It is never printed, so Output
	// does not leak a host path. It exists as the destination the
	// later read uses to confirm the write.
	dest := filepath.Join(dir, "report.txt")

	// payload is the exact byte content the example expects to read
	// back. Unit: bytes. Value: the five letters of "hello", always
	// the same, and well under MaxWriteBytes (8 MiB). It exists so
	// the Output can show the written contents without listing a
	// path.
	payload := []byte("hello")

	// writeErr records why WriteFile failed. Format: a Go error;
	// nil means dest now holds payload at mode 0600 (owner read and
	// write only). The error text can include dir, so a failure
	// prints a fixed message rather than writeErr.
	writeErr := safeio.WriteFile(dest, payload)
	if writeErr != nil {
		fmt.Println("write failed")
		return
	}

	// got is the bytes read back from dest after WriteFile returned.
	// Unit: bytes. On success it must equal payload. It exists so
	// the example can print the file contents as proof the write
	// landed, without printing dest.
	//
	// readErr records why the confirmation read failed. Format: a
	// Go error; nil means got is the file's contents. The error
	// text can include dest, so a failure prints a fixed message.
	got, readErr := os.ReadFile(dest)
	if readErr != nil {
		fmt.Println("read failed")
		return
	}
	fmt.Println(string(got))
	// Output:
	// hello
}

// ExampleWriteFile_refused shows WriteFile returning ErrRefused,
// the sentinel error for a refused path, when the destination path
// contains a ".." segment, before any file is created. The path is
// a fixed relative string, and only the errors.Is result is printed,
// so Output has no host path.
func ExampleWriteFile_refused() {
	// dest is a deliberately unsafe relative path whose middle
	// segment is "..". Format: a slash-separated relative path,
	// here "subdir/../report.txt". It is not cleaned before
	// WriteFile sees it. The package refuses any ".." segment
	// rather than walking out of the parent. It is not printed.
	// It exists to exercise the path-refusal check, not to name a
	// real file.
	dest := "subdir/../report.txt"

	// writeErr is the refusal, or unexpected failure, from
	// WriteFile. Format: a Go error wrapping ErrRefused when the
	// path contains ".."; nil would mean the write was accepted,
	// which must not happen for this dest. It exists so the
	// example can test the sentinel with errors.Is without
	// printing writeErr, whose text quotes dest.
	writeErr := safeio.WriteFile(dest, []byte("hello"))

	// refused is whether writeErr is ErrRefused or wraps it.
	// Valid values: true when the path was rejected as required;
	// false if the write succeeded or failed for another reason.
	// It exists so Output is the single word "true", with no path.
	refused := errors.Is(writeErr, safeio.ErrRefused)
	fmt.Println(refused)
	// Output:
	// true
}
