// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// This file finds the Daml project directory "cdx test" builds in
// (findProjectDir), per the project-directory answer on issue
// #130: the nearest directory at or above the scenario that holds
// daml.yaml, never a guessed path. The exit codes noted on each error
// are provisional, for the maintainers to confirm.

// Next steps that end a findProjectDir or checkProject error (the CLI wording).
const (
	nextCheckAccess     = "Check that you have access to that directory."
	nextFixOrRemoveLink = "Fix or remove the link."
	nextRunInProject    = "Run cdx test on a scenario inside a Daml project."
	nextCopyOwned       = "Copy the project to a directory you own."
	nextChmodOrCopy     = "Remove write access for other users (chmod go-w), or copy the project to a directory only you can write to."
)

var (
	// errNoProject: no daml.yaml was found in the scenario's directory
	// or any directory above it. Exit 4 (invalid input).
	errNoProject = errors.New("no daml.yaml found")
	// errProjectLoop: a daml.yaml on the walk is a symbolic link loop.
	// Exit 4 (invalid input).
	errProjectLoop = errors.New("cannot use daml.yaml")
	// errProjectCheck: a path on the walk could not be checked for a
	// reason other than "does not exist" (for example permission
	// denied), so the walk stopped. Exit 2 (environment).
	errProjectCheck = errors.New("cannot look for daml.yaml")
	// errUnsafeProject: the project directory or its daml.yaml is not
	// owned by the current user or is writable by others (Unix only).
	// Exit 4 (invalid input).
	errUnsafeProject = errors.New("the Daml project is not safe to use")
	// errNotOwner and errOthersWrite are checkOwner's two refusals.
	errNotOwner    = errors.New("not owned by the current user")
	errOthersWrite = errors.New("writable by group or others")
)

// findProjectDir returns the nearest directory at or above start that
// holds a regular file named daml.yaml (see #130).
//
// start is the scenario file's directory; a relative or empty value is
// made absolute against the working directory first. The walk is then
// lexical: it goes to each parent by name up to the filesystem root, so
// a start reached through a symlinked directory walks the link's
// parents, not the target's. Only "does not exist", or a daml.yaml
// that is not a regular file (for example a directory), is skipped
// and the walk continues: a daml.yaml symbolic link loop stops it
// with errProjectLoop, and any other stat error (for example
// permission denied) stops it with errProjectCheck, so a higher,
// unrelated daml.yaml is never picked silently.
//
// The project directory found is then checked by checkOwner: on Unix
// the directory and its daml.yaml must be owned by the current user and
// not group- or world-writable; on Windows the check is a no-op, so
// nothing is refused there. The check is not atomic with the later
// dpm build, and the project directory's parents are not checked: a
// process that can write a parent can swap the project after the check.
//
// The result is the project directory. On errUnsafeProject the
// directory is still returned, so the caller can print it next to the
// error; on every other error it is "".
func findProjectDir(start string) (string, error) {
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", fmt.Errorf("%w: %v. %s", errProjectCheck, err, nextCheckAccess)
	}
	for dir := abs; ; {
		// yaml is the candidate file in dir.
		yaml := filepath.Join(dir, "daml.yaml")
		fi, err := os.Stat(yaml)
		if err == nil && fi.Mode().IsRegular() {
			return dir, checkProject(dir, yaml)
		}
		// pe is the stat failure; its Err is a system error whose text
		// holds no path or control characters, so it is printed as is.
		var pe *fs.PathError
		switch {
		case errors.Is(err, syscall.ELOOP):
			return "", fmt.Errorf("%w: %q is a symbolic link that loops. %s", errProjectLoop, safeio.DisplayPath(yaml), nextFixOrRemoveLink)
		case err != nil && !errors.Is(err, fs.ErrNotExist) && errors.As(err, &pe):
			return "", fmt.Errorf("%w: %q: %v. %s", errProjectCheck, safeio.DisplayPath(yaml), pe.Err, nextCheckAccess)
		}
		// up is the parent; it equals dir only at the root.
		up := filepath.Dir(dir)
		if up == dir {
			return "", fmt.Errorf("%w in %q or any directory above it. %s", errNoProject, safeio.DisplayPath(abs), nextRunInProject)
		}
		dir = up
	}
}

// checkProject applies checkOwner to the project directory and then to
// its daml.yaml, and returns the first refusal wrapped in
// errUnsafeProject with the next step for that reason, or nil.
func checkProject(dir, yaml string) error {
	for _, p := range []string{dir, yaml} {
		switch err := checkOwner(p); {
		case errors.Is(err, errNotOwner):
			return fmt.Errorf("%w: %q is not owned by you. %s", errUnsafeProject, safeio.DisplayPath(p), nextCopyOwned)
		case errors.Is(err, errOthersWrite):
			return fmt.Errorf("%w: %q is writable by other users. %s", errUnsafeProject, safeio.DisplayPath(p), nextChmodOrCopy)
		case err != nil:
			return fmt.Errorf("%w: %q: %s. %s", errProjectCheck, safeio.DisplayPath(p), sanitize.String(err.Error()), nextCheckAccess)
		}
	}
	return nil
}

// projectNote returns the stderr line naming the project directory
// found. It is printed before the ownership refusal, if any, so it says
// "found", not "using".
func projectNote(dir string) string {
	return fmt.Sprintf("found the Daml project in %q", safeio.DisplayPath(dir))
}
