// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Closing sentences of the --report lines. Each line ends with one of
// them through %s, so no error string ends in a literal period.
const (
	nextReportElsewhere = "Choose a different path for --report."
	nextCreateDir       = "Create it, or choose a path in an existing directory."
	nextWritableDir     = "Choose a directory you can write to."
	nextFilePath        = "Choose a file path."
	nextRegularFile     = "Choose a regular file path."
	nextNoDotDot        = `Use a path without "..".`
	nextCheckPath       = "Check the path, or choose a different one."
	nextOtherReportName = "Choose a different file name."
)

// scenarioSuffix ends the name of a scenario file. A report path whose
// resolved last element ends in it, in any ASCII letter case, is
// refused, so a report can never be taken for a scenario.
const scenarioSuffix = ".scenario.yaml"

// hasScenarioSuffix reports whether the last element of path, after
// symbolic links are resolved (the whole path if it exists, else its
// parent with the last element joined back), ends in scenarioSuffix
// in any letter case. The suffix is ASCII, so comparing its byte
// length with strings.EqualFold matches only ASCII case variants.
func hasScenarioSuffix(path string) bool {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	} else if d, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(d, filepath.Base(path))
	}
	b := filepath.Base(path)
	return len(b) >= len(scenarioSuffix) && strings.EqualFold(b[len(b)-len(scenarioSuffix):], scenarioSuffix)
}

// checkReportPath is the --report preflight runTest makes before it
// probes dpm or builds anything, so a report path that cannot be used
// fails in a moment, not after the whole build and sandbox run. It is
// advisory: the write after the run (safeio) stays authoritative,
// because the directory can change while the run is in progress.
//
// path is the --report value; scenarioPath is the SCENARIO operand.
// The result is 0 and nil when the path can be used. Otherwise it is
// exit 4 (a usage error, with the scope footer) when the value, or
// what it resolves to, is the problem: a refusal from
// reportPathProblem; and exit 2 when the filesystem cannot satisfy a
// valid path (reportDirErr).
func checkReportPath(path, scenarioPath string) (int, error) {
	return reportPathProblem(path, scenarioPath)
}

// reportNotScenario refuses (exit 4) a report path that names the
// same existing file as the scenario, by file identity: os.Stat
// follows symbolic links and os.SameFile compares the files, so
// another spelling, a symbolically linked directory and a hard link
// all match. A report path that does not exist cannot be the
// scenario, and an unreadable scenario path skips the check. Then,
// so the scenario itself gets the line above, it refuses (exit 4) a
// path whose resolved last element ends in scenarioSuffix in any
// letter case (hasScenarioSuffix); the line quotes the path as typed. runTest calls it again
// just before the late write, because safeio does not know the
// scenario path; it only reads (two Stats).
func reportNotScenario(path, scenarioPath string) (int, error) {
	if r, err := os.Stat(path); err == nil {
		if s, err := os.Stat(scenarioPath); err == nil && os.SameFile(r, s) {
			return usage(fmt.Errorf("the report path %q is the scenario file. %s", safeio.DisplayPath(path), nextReportElsewhere))
		}
	}
	if hasScenarioSuffix(path) {
		return usage(reportFail(path, `its name ends in ".scenario.yaml", which is kept for scenario files`, nextOtherReportName))
	}
	return 0, nil
}

// reportPathProblem returns the exit code and line for a report path
// that cannot be used, or 0 and nil. It creates nothing. In this fixed
// order: an empty path (exit 4; runTestCmd refuses it first, so this
// only keeps the checks below from indexing an empty string), a path
// that names a directory (a trailing
// separator, or a last element "." or ".."), any other ".." element,
// the parent directory (os.Stat: missing, not a directory, or another
// error), a directory, symbolic link or other non-regular file at the
// path (Lstat, as safeio refuses them, so a symbolic link to the
// scenario is refused as a link), the scenario file itself and then a
// name ending in ".scenario.yaml" (reportNotScenario), and whether the parent is writable
// (reportDirWritable, Unix only). Exit 4 for the value and for what
// its last element resolves to; exit 2 for the parent directory, as
// the filesystem cannot satisfy the path. The atomic write after the
// run stays the real test.
func reportPathProblem(path, scenarioPath string) (int, error) {
	if path == "" {
		return usage(reportFail(path, "the path is empty", nextFilePath))
	}
	base := filepath.Base(path)
	if os.IsPathSeparator(path[len(path)-1]) || base == "." || base == ".." {
		return usage(reportFail(path, "it names a directory", nextFilePath))
	}
	if slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return usage(reportFail(path, `the path contains ".."`, nextNoDotDot))
	}
	dir := filepath.Dir(path)
	if fi, err := os.Stat(dir); err != nil {
		return env(reportDirErr(path, dir, err))
	} else if !fi.IsDir() {
		return env(reportDirErr(path, dir, syscall.ENOTDIR))
	}
	if fi, err := os.Lstat(path); err == nil {
		switch {
		case fi.IsDir():
			return usage(reportFail(path, "it is a directory", nextFilePath))
		case fi.Mode()&fs.ModeSymlink != 0:
			return usage(reportFail(path, "it is a symbolic link, and cdx does not write through links", nextRegularFile))
		case !fi.Mode().IsRegular():
			return usage(reportFail(path, "it is not a regular file", nextRegularFile))
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return env(reportDirErr(path, dir, err))
	}
	if code, err := reportNotScenario(path, scenarioPath); err != nil {
		return code, err
	}
	if err := reportDirWritable(dir); err != nil {
		return env(reportDirErr(path, dir, err))
	}
	return 0, nil
}

// usage and env pair a --report line with exit 4 or exit 2.
func usage(err error) (int, error) { return int(exitcode.InvalidInput), err }
func env(err error) (int, error)   { return int(exitcode.Environment), err }

// reportDirErr words an os error met in the report's directory: a
// missing directory and a permission error have their own lines; any
// other error is shown by its system error (without the path Go puts
// in front of it), sanitized and without a closing period of its own,
// so the line never ends a sentence twice.
func reportDirErr(path, dir string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return reportFail(path, fmt.Sprintf("the directory %q does not exist", safeio.DisplayPath(dir)), nextCreateDir)
	case errors.Is(err, fs.ErrPermission):
		return reportFail(path, fmt.Sprintf("permission denied in the directory %q", safeio.DisplayPath(dir)), nextWritableDir)
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return reportFail(path, strings.TrimRight(sanitize.String(err.Error()), "."), nextCheckPath)
}

// reportFail is one "could not write the report" line: what went
// wrong, then the closing sentence next.
func reportFail(path, what, next string) error {
	return fmt.Errorf("could not write the report to %q: %s. %s", safeio.DisplayPath(path), what, next)
}
