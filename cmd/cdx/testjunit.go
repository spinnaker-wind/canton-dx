// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// This file implements "cdx test --junit PATH": write the run's JUnit XML
// (internal/junit, one test case per step, in step order) to PATH. PATH
// follows the same rules as --report (docs/output-paths.md): it comes only
// from the operator's command line, is written through safeio (mode 0600,
// fsync, rename), and is refused when it names a directory, a link, the
// scenario, a ".scenario.yaml" name or a ".." path. It is also refused when
// it is the --report or the --golden file. The flag changes no exit code
// and no report byte: it only adds a file.

const nextJUnitElsewhere = "Use different files for --junit, --report and --golden."

// checkJUnitPath is the --junit preflight runTest makes next to
// checkReportPath, before anything is built. It applies the --report path
// rules to path and words them for --junit, then refuses a path that is
// also the --report or --golden file. The result is 0 and nil when the path
// can be used, otherwise exit 4 or 2 and the line.
func checkJUnitPath(path, scenarioPath, reportPath, goldenPath string) (int, error) {
	if code, err := reportPathProblem(path, scenarioPath); err != nil {
		return code, junitWording(err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return env(fmt.Errorf("could not write the JUnit file to %q: %s", safeio.DisplayPath(path), strings.TrimRight(err.Error(), ".")))
	}
	for _, other := range []string{reportPath, goldenPath} {
		if other != "" && sameFile(abs, other) {
			return usage(fmt.Errorf("the --junit path %q is also the --report or --golden path. %s", safeio.DisplayPath(path), nextJUnitElsewhere))
		}
	}
	return 0, nil
}

// junitWording turns a --report path line into the same line for --junit.
func junitWording(err error) error {
	m := strings.Replace(err.Error(), "could not write the report to", "could not write the JUnit file to", 1)
	return errors.New(strings.Replace(m, "different path for --report.", "different path for --junit.", 1))
}

// writeJUnit writes suite to path with w, or junit.WriteFile when w is nil.
// It returns the exit code the failure carries (2, or 4 for a file over
// the size cap) and the line, or 0 and nil.
func writeJUnit(path string, suite junit.Suite, w func(string, junit.Suite) error) (exitcode.Code, error) {
	if w == nil {
		w = junit.WriteFile
	}
	if err := w(path, suite); err != nil {
		code := exitcode.Environment
		if errors.Is(err, safeio.ErrTooLarge) {
			code = exitcode.InvalidInput
		}
		return code, junitWriteErr(path, err)
	}
	return 0, nil
}

// junitWriteErr words a failed JUnit write as one sentence, like reportErr.
func junitWriteErr(path string, err error) error {
	return fmt.Errorf("could not write the JUnit file to %q: %s%s", safeio.DisplayPath(path), sanitize.String(err.Error()), nextEndPeriod)
}
