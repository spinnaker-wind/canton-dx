// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
	"github.com/spinnaker-wind/canton-dx/internal/version"
)

// This file picks the dpm that "cdx test" runs (resolveDPM), before it
// builds or boots anything. It follows the dpm-version answer on
// issue #130: a dpm outside 1.1.x is refused (the command maps every
// error here to exit 2, environment/prerequisite) and another 1.1.x
// patch warns and continues.

// maxDPMVersionOutput is the most bytes of "dpm --version" output
// kept: 4096. The answer is a few short YAML lines, so this only stops
// a broken binary from filling memory.
const maxDPMVersionOutput = 4096

// dpmVersionTimeout bounds one "dpm --version" run: 10 seconds, a
// guard against a hung binary, not a measured value. It is a variable
// only so tests can shorten it; errProbeTimeout's text names 10
// seconds.
var dpmVersionTimeout = 10 * time.Second

// Next steps that end a resolveDPM error (the CLI wording).
const (
	nextFromCDXDPM   = "Set CDX_DPM to the dpm program, or unset it to use PATH."
	nextFromPATH     = "Reinstall dpm " + version.PinnedDPM + ", or set CDX_DPM to its path."
	nextInstallOrSet = "Install dpm " + version.PinnedDPM + ", or set CDX_DPM to its path."
	nextCheckOrSet   = "Check that it is dpm " + version.PinnedDPM + ", or set CDX_DPM to one that is."
	nextInstall11x   = "Install dpm " + version.PinnedDPM + ", or set CDX_DPM to a 1.1.x dpm."
	// nextInstallSDK ends the missing-SDK error: install the pinned SDK,
	// or point DPM_HOME at the dpm directory that holds it.
	nextInstallSDK = "Install Daml SDK " + version.PinnedSDK + " using the digest-checked steps at https://spinnaker-wind.github.io/canton-dx/docs/installation/#4-install-dpm-and-the-daml-sdk (./ci.sh dpm-cli, ./ci.sh sdk-precheck, ./ci.sh sdk-install, ./ci.sh sdk-precheck, ./ci.sh sdk-postcheck), or set DPM_HOME to the dpm directory that holds it. Note: dpm's own \"dpm install " + version.PinnedSDK + "\" suggestion skips digest checks."
)

// sdkNotInstalledMarker is the error code dpm prints when "dpm --version"
// runs inside a Daml project (a directory with a daml.yaml) and the SDK
// that daml.yaml names is not installed in the dpm home. dpm then exits
// non-zero, although dpm itself may be exactly the pinned version.
const sdkNotInstalledMarker = "SDK_NOT_INSTALLED"

var (
	// errDPMNotFound: no usable dpm file was found: CDX_DPM or the PATH
	// hit does not exist, is not a regular file or is not executable,
	// or CDX_DPM is unset and dpm is not on PATH.
	errDPMNotFound = errors.New("dpm not found")
	// errDPMVersion: dpm was found but "dpm --version" failed or
	// reported a version outside 1.1.x.
	errDPMVersion = errors.New("dpm version is not usable")
	// errProbeTimeout: "dpm --version" was still running at its
	// deadline and was stopped.
	errProbeTimeout = errors.New("it did not finish within 10 seconds")
	// errDPMSDKMissing: dpm was found but "dpm --version" failed because
	// the Daml SDK named by the project's daml.yaml is not installed.
	errDPMSDKMissing = errors.New("the Daml SDK is not installed")
)

// dpm11 matches a 1.1.x version with a plain numeric patch and no
// pre-release suffix, for example "1.1.3".
var dpm11 = regexp.MustCompile(`^1\.1\.(0|[1-9][0-9]*)$`)

// dpmEnv is what resolveDPM needs from the process. Production uses
// osDPMEnv; tests substitute each field.
type dpmEnv struct {
	// getenv reads an environment variable; "" means unset.
	getenv func(key string) string
	// lookPath finds an executable as exec.LookPath does.
	lookPath func(file string) (string, error)
	// version runs "<dpm> --version" and returns its output.
	version func(ctx context.Context, dpm string) (string, error)
	// goos is the operating system, as runtime.GOOS.
	goos string
}

// osDPMEnv is the production dpmEnv.
var osDPMEnv = dpmEnv{getenv: os.Getenv, lookPath: exec.LookPath, version: runDPMVersion, goos: runtime.GOOS}

// dpmChoice is a resolved dpm.
type dpmChoice struct {
	// path is the absolute, symlink-free path that was checked.
	path string
	// version is the 1.1.x version it reported.
	version string
	// warning is a one-line warning when version is not the tested
	// version.PinnedDPM, else "".
	warning string
}

// note returns the stderr line naming the dpm in use, so a user with
// several dpm installs can see which one ran.
func (c dpmChoice) note() string {
	return fmt.Sprintf("using dpm %q (version %s)", safeio.DisplayPath(c.path), c.version)
}

// resolveDPM picks the dpm binary and checks its version.
//
// ctx bounds the version run. e supplies the environment, lookup and
// version run.
//
// The binary is CDX_DPM when that is set, else the first dpm on PATH.
// On Windows a CDX_DPM with no extension is looked up as LookPath does
// (PATHEXT). The path is made absolute and symlinks are resolved, so
// the caller runs exactly the file that was checked; it must be a
// regular file and, except on Windows, have an execute bit. The
// version run's output must have a "version:" line with a 1.1.x value.
// The binary's owner and its other mode bits are not checked, so a
// world-writable dpm is accepted (possible hardening).
//
// The result is the choice, or the zero value with an error wrapping
// errDPMNotFound or errDPMVersion.
func resolveDPM(ctx context.Context, e dpmEnv) (dpmChoice, error) {
	// p is the candidate path; src and next say where it came from and
	// what the user should do if it is unusable.
	p, src, next := e.getenv("CDX_DPM"), "CDX_DPM", nextFromCDXDPM
	if p == "" {
		// err is why dpm is not on PATH.
		var err error
		if p, err = e.lookPath("dpm"); err != nil {
			return dpmChoice{}, fmt.Errorf("%w: it is not on PATH and CDX_DPM is not set. %s", errDPMNotFound, nextInstallOrSet)
		}
		src, next = "PATH", nextFromPATH
	} else if e.goos == "windows" && filepath.Ext(p) == "" {
		if lp, err := e.lookPath(p); err == nil {
			p = lp
		}
	}
	abs, err := filepath.Abs(p)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return dpmChoice{}, fmt.Errorf("%w: %q (from %s) does not exist. %s", errDPMNotFound, safeio.DisplayPath(p), src, next)
	}
	// shown is abs cleaned for one-line display.
	shown := safeio.DisplayPath(abs)
	if fi, err := os.Stat(abs); err != nil || !fi.Mode().IsRegular() {
		return dpmChoice{}, fmt.Errorf("%w: %q (from %s) is not a regular file. %s", errDPMNotFound, shown, src, next)
	} else if e.goos != "windows" && fi.Mode().Perm()&0o111 == 0 {
		return dpmChoice{}, fmt.Errorf("%w: %q (from %s) is not executable. %s", errDPMNotFound, shown, src, next)
	}
	// out is the version run's output; err is its failure.
	out, err := e.version(ctx, abs)
	if err != nil {
		// why is the fixed timeout sentence, or the exec error with
		// control characters removed.
		why := sanitize.String(err.Error())
		if errors.Is(err, errProbeTimeout) {
			why = errProbeTimeout.Error()
		} else if strings.Contains(out, sdkNotInstalledMarker) {
			// The version run failed and its output names the missing
			// SDK, so say that instead of blaming the dpm version. The
			// caller still maps this error to exit 2, as for every
			// other resolveDPM error.
			return dpmChoice{}, fmt.Errorf("%w: running %q --version failed with %s: %s. %s", errDPMSDKMissing, shown, sdkNotInstalledMarker, why, nextInstallSDK)
		}
		return dpmChoice{}, fmt.Errorf("%w: running %q --version failed: %s. %s", errDPMVersion, shown, why, nextCheckOrSet)
	}
	got := dpmVersionLine(out)
	if !dpm11.MatchString(got) {
		return dpmChoice{}, fmt.Errorf("%w: %q reports version %q; cdx needs dpm 1.1.x. %s", errDPMVersion, shown, got, nextInstall11x)
	}
	c := dpmChoice{path: abs, version: got}
	if got != version.PinnedDPM {
		c.warning = fmt.Sprintf("warning: dpm %s is not the tested %s; continuing", got, version.PinnedDPM)
	}
	return c, nil
}

// dpmVersionLine returns the value of the first "version:" line of
// out with surrounding quotes removed, or "" when there is none.
// "dpm --version" prints YAML with version, build and buildDate keys;
// ci.sh reads the same line the same way.
func dpmVersionLine(out string) string {
	for line := range strings.Lines(out) {
		// f is the line split on spaces; f[0] is the key.
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "version:" {
			return strings.Trim(f[1], `"`)
		}
	}
	return ""
}

// runDPMVersion runs "<dpm> --version" in lifecycle.ToolEnv of the
// process environment, the same allowlist dpm build gets (which
// already sets DPM_AUTO_INSTALL=false and the JAVA_TOOL_OPTIONS flag),
// bounded by dpmVersionTimeout. stdout and stderr are combined and
// capped at maxDPMVersionOutput bytes. On Unix the probe runs in its
// own process group and the whole group is killed at the deadline, so
// a grandchild cannot outlive it or hold the output pipe open; elsewhere
// only dpm is killed, and WaitDelay bounds the wait for the pipes.
//
// ctx bounds the run together with the timeout. dpm is the absolute
// path to run.
//
// The result is the captured output, and an error when the binary
// cannot start or exits non-zero. A run still going at the deadline
// (its own, or an earlier one on ctx) returns an error wrapping
// errProbeTimeout.
func runDPMVersion(ctx context.Context, dpm string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, dpmVersionTimeout)
	defer cancel()
	// out keeps the head of the output, up to the cap.
	out := &headBuf{max: maxDPMVersionOutput}
	cmd := exec.CommandContext(ctx, dpm, "--version")
	if probeDir, err := os.MkdirTemp("", "cdx-dpm-probe-*"); err == nil {
		defer func() { _ = os.RemoveAll(probeDir) }()
		cmd.Dir = probeDir
	}
	cmd.Env = lifecycle.ToolEnv(os.Environ())
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = out, out, time.Second
	configureProbe(cmd)
	err := cmd.Run()
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("%w (%v)", errProbeTimeout, err)
	}
	return string(out.b), err
}

// headBuf is an io.Writer that keeps the first max bytes written and
// drops the rest, while reporting every write as complete so the
// child is never blocked or failed by the cap.
type headBuf struct {
	// max is the most bytes kept.
	max int
	// b holds the kept bytes.
	b []byte
}

// Write keeps what fits under max and reports len(p) written.
func (h *headBuf) Write(p []byte) (int, error) {
	if room := h.max - len(h.b); room > 0 {
		h.b = append(h.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}
