// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
	"github.com/spinnaker-wind/canton-dx/internal/sarif"
)

// This file implements "cdx test --sarif PATH": write the run's SARIF
// 2.1.0 log (internal/sarif) to PATH. PATH follows the same rules as
// --report and --junit (docs/output-paths.md): it comes only from the
// operator's command line, is written through safeio (mode 0600, fsync,
// rename), and is refused when it names a directory, a link, the
// scenario, a ".scenario.yaml" name, or a ".." path. It is also refused
// when it collides with --report, --junit, or --golden. The flag
// changes no exit code and no report byte: it only adds a file.

const nextSarifElsewhere = "Use different files for --sarif, --junit, --report and --golden."

// checkSarifPath is the --sarif preflight runTest makes alongside
// checkReportPath and checkJUnitPath, before anything is built. It
// applies the --report path rules to path and words them for --sarif,
// then refuses a path that is also the --report, --junit, or --golden
// file. The result is 0 and nil when the path can be used, otherwise
// exit 4 or 2 and the error line.
func checkSarifPath(path, scenarioPath, reportPath, junitPath, goldenPath string) (int, error) {
	if code, err := reportPathProblem(path, scenarioPath); err != nil {
		return code, sarifWording(err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return env(fmt.Errorf("could not write the SARIF file to %q: %s", safeio.DisplayPath(path), strings.TrimRight(err.Error(), ".")))
	}
	for _, other := range []string{reportPath, junitPath, goldenPath} {
		if other != "" && sameFile(abs, other) {
			return usage(fmt.Errorf("the --sarif path %q is also the --report, --junit or --golden path. %s", safeio.DisplayPath(path), nextSarifElsewhere))
		}
	}
	return 0, nil
}

// sarifWording turns a --report path error line into the same line for --sarif.
func sarifWording(err error) error {
	m := strings.Replace(err.Error(), "could not write the report to", "could not write the SARIF file to", 1)
	return errors.New(strings.Replace(m, "different path for --report.", "different path for --sarif.", 1))
}

// writeSarifFindings writes rep as SARIF 2.1.0 to path, plus extra findings (a --golden
// mismatch or a failed golden compare). A caller-supplied writer w
// (tests) receives the report unchanged; extra findings are then not
// rendered, so tests that inject a writer check paths, not content.
func writeSarifFindings(path string, rep artifact.Report, scenarioPath string, extra []sarif.Finding, w func(string, artifact.Report, string) error) (exitcode.Code, error) {
	if w == nil {
		w = func(path string, rep artifact.Report, scenarioPath string) error {
			b, err := sarif.MarshalWithFindings(rep, scenarioPath, extra)
			if err != nil {
				return err
			}
			return safeio.WriteFile(path, b)
		}
	}
	if err := w(path, rep, scenarioPath); err != nil {
		code := exitcode.Environment
		if errors.Is(err, safeio.ErrTooLarge) {
			code = exitcode.InvalidInput
		}
		return code, sarifWriteErr(path, err)
	}
	return 0, nil
}

// sarifWriteErr words a failed SARIF write as one sentence, like reportErr.
func sarifWriteErr(path string, err error) error {
	return fmt.Errorf("could not write the SARIF file to %q: %s%s", safeio.DisplayPath(path), sanitize.String(err.Error()), nextEndPeriod)
}

// sarifScenarioURI returns a repository-relative (or cwd-relative)
// forward-slash URI for scenarioPath so GitHub code scanning and
// workflow-command annotations resolve to the file in the repository
// root even when the Daml project lives in a subdirectory.
func sarifScenarioURI(scenarioPath, fallbackRel string) string {
	abs, err := filepath.Abs(scenarioPath)
	if err != nil {
		return fallbackRel
	}
	if root := findGitRoot(filepath.Dir(abs)); root != "" {
		if r, err := filepath.Rel(root, abs); err == nil && r != "" && !strings.HasPrefix(r, "..") {
			return filepath.ToSlash(r)
		}
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		if r, err := filepath.Rel(cwd, abs); err == nil && r != "" && !strings.HasPrefix(r, "..") {
			return filepath.ToSlash(r)
		}
	}
	return fallbackRel
}

// findGitRoot walks up from dir looking for a ".git" directory or file
// (supporting git worktrees) and returns the repository root, or "".
func findGitRoot(dir string) string {
	cur := filepath.Clean(dir)
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}
