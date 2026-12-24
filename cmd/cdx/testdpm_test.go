// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeDPMEnv returns a dpmEnv whose lookups and version run are
// scripted, so resolveDPM can be tested without a real dpm.
//
// cdxDPM is what CDX_DPM holds ("" means unset). onPath is the path
// LookPath returns ("" means not found). out is what the version run
// prints, and runErr is its error. The second result points at the
// path the version run was asked to run.
func fakeDPMEnv(cdxDPM, onPath, out string, runErr error) (dpmEnv, *string) {
	// ran records the path given to version; "" means it never ran.
	ran := new(string)
	return dpmEnv{
		getenv: func(k string) string {
			if k == "CDX_DPM" {
				return cdxDPM
			}
			return ""
		},
		lookPath: func(string) (string, error) {
			if onPath == "" {
				return "", errors.New("not found")
			}
			return onPath, nil
		},
		version: func(_ context.Context, p string) (string, error) {
			*ran = p
			return out, runErr
		},
		goos: "linux",
	}, ran
}

// fakeEnv is fakeDPMEnv without the second result.
func fakeEnv(cdxDPM, onPath, out string, runErr error) dpmEnv {
	e, _ := fakeDPMEnv(cdxDPM, onPath, out, runErr)
	return e
}

// exeFile writes an empty file named name with mode perm in a fresh
// temp directory and returns its absolute path. Its content is never
// run: the fake version func stands in for running it.
func exeFile(t *testing.T, name string, perm os.FileMode) string {
	t.Helper()
	// p is the file's absolute path in the test's temp directory.
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, nil, perm); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestResolveDPMVersions checks the version rule: the pinned 1.1.3 is
// accepted silently, another 1.1.x patch is accepted with a warning,
// and anything outside 1.1.x is refused with errDPMVersion.
func TestResolveDPMVersions(t *testing.T) {
	p := exeFile(t, "dpm", 0o700)
	for _, tc := range []struct {
		out, warn string
		bad       bool
	}{
		{out: "version: 1.1.3\nbuild: x\n"},
		{out: "version: \"1.1.3\"\n"},
		{out: "x: y\nversion: 1.1.3\n"},
		{out: "version: 1.1.7\n", warn: `dpm 1.1.7 is not the tested 1.1.3`},
		{out: "version: 1.1.0\n", warn: `dpm 1.1.0 is not`},
		{out: "version: 1.1.10\n", warn: `dpm 1.1.10 is not`},
		{out: "version: 1.2.0\nversion: 1.1.3\n", bad: true},
		{out: "version: 1.0.9\n", bad: true},
		{out: "version: 2.1.3\n", bad: true},
		{out: "version: 1.10.3\n", bad: true},
		{out: "version: v1.1.3\n", bad: true},
		{out: "version: 1.1.3-rc1\n", bad: true},
		{out: "version: 1.1.3+b\n", bad: true},
		{out: "version: 1.1.\n", bad: true},
		{out: "build: 1.1.3\n", bad: true},
		{out: "", bad: true},
	} {
		got, err := resolveDPM(context.Background(), fakeEnv(p, "", tc.out, nil))
		if tc.bad {
			if !errors.Is(err, errDPMVersion) || got.path != "" {
				t.Errorf("%q: got %+v, %v; want errDPMVersion", tc.out, got, err)
			}
			continue
		}
		if err != nil || got.path != p {
			t.Errorf("%q: got %+v, %v; want %q", tc.out, got, err, p)
		}
		if (tc.warn == "") != (got.warning == "") || !strings.Contains(got.warning, tc.warn) {
			t.Errorf("%q: warning %q, want %q", tc.out, got.warning, tc.warn)
		}
	}
}

// TestResolveDPMSource checks where the binary comes from: CDX_DPM
// wins over PATH, PATH is used when CDX_DPM is unset, a relative path
// is made absolute, a symlink is resolved, and on Windows a CDX_DPM
// without an extension is looked up the way LookPath does.
func TestResolveDPMSource(t *testing.T) {
	ok := "version: 1.1.3\n"
	env, ran := fakeDPMEnv(exeFile(t, "a", 0o700), exeFile(t, "b", 0o700), ok, nil)
	if got, err := resolveDPM(context.Background(), env); err != nil || filepath.Base(got.path) != "a" || *ran != got.path || got.version != "1.1.3" {
		t.Errorf("CDX_DPM: got %+v, ran %q, %v", got, *ran, err)
	}
	onPath := exeFile(t, "dpm", 0o700)
	link := filepath.Join(t.TempDir(), "dpm-link")
	if err := os.Symlink(onPath, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if got, err := resolveDPM(context.Background(), fakeEnv("", link, ok, nil)); err != nil || got.path != onPath {
		t.Errorf("PATH via symlink: got %+v, %v; want %q", got, err, onPath)
	}
	win := fakeEnv(strings.TrimSuffix(exeFile(t, "dpm.exe", 0o600), ".exe"), onPath+".nope", ok, nil)
	win.goos, win.lookPath = "windows", func(f string) (string, error) { return f + ".exe", nil }
	if got, err := resolveDPM(context.Background(), win); err != nil || filepath.Base(got.path) != "dpm.exe" {
		t.Errorf("windows CDX_DPM without .exe: got %+v, %v", got, err)
	}
	t.Chdir(filepath.Dir(onPath))
	if got, err := resolveDPM(context.Background(), fakeEnv("dpm", "", ok, nil)); err != nil || !filepath.IsAbs(got.path) {
		t.Errorf("relative CDX_DPM: got %+v, %v; want an absolute path", got, err)
	}
	if got, _ := resolveDPM(context.Background(), fakeEnv(onPath, "", ok, nil)); got.note() != `using dpm "`+onPath+`" (version 1.1.3)` {
		t.Errorf("note: %q", got.note())
	}
}

// sdkMissingOut is what dpm 1.1.3 prints on "dpm --version" inside a Daml
// project whose SDK is not installed.
const sdkMissingOut = " SDK_NOT_INSTALLED: target dpm-sdk version not installed.\n"

// TestDPMMessages pins the exact text of every resolveDPM error, the
// CLI wording: each keeps its sentinel prefix, says what
// happened, and ends with one next step.
func TestDPMMessages(t *testing.T) {
	ok := "version: 1.1.3\n"
	gone := filepath.Join(t.TempDir(), "nope")
	bin := exeFile(t, "dpm", 0o700)
	noExec := exeFile(t, "dpm", 0o600)
	dir := t.TempDir()
	timeout := fmt.Errorf("wrapped: %w", errProbeTimeout)
	for _, tc := range []struct {
		env  dpmEnv
		want string
	}{
		{fakeEnv("", "", ok, nil), "dpm not found: it is not on PATH and CDX_DPM is not set. Install dpm 1.1.3, or set CDX_DPM to its path."},
		{fakeEnv(gone, "", ok, nil), `dpm not found: "` + gone + `" (from CDX_DPM) does not exist. Set CDX_DPM to the dpm program, or unset it to use PATH.`},
		{fakeEnv("", gone, ok, nil), `dpm not found: "` + gone + `" (from PATH) does not exist. Reinstall dpm 1.1.3, or set CDX_DPM to its path.`},
		{fakeEnv(dir, "", ok, nil), `dpm not found: "` + dir + `" (from CDX_DPM) is not a regular file. Set CDX_DPM to the dpm program, or unset it to use PATH.`},
		{fakeEnv("", noExec, ok, nil), `dpm not found: "` + noExec + `" (from PATH) is not executable. Reinstall dpm 1.1.3, or set CDX_DPM to its path.`},
		{fakeEnv(bin, "", "", errors.New("exit status 3")), `dpm version is not usable: running "` + bin + `" --version failed: exit status 3. Check that it is dpm 1.1.3, or set CDX_DPM to one that is.`},
		{fakeEnv(bin, "", "", timeout), `dpm version is not usable: running "` + bin + `" --version failed: it did not finish within 10 seconds. Check that it is dpm 1.1.3, or set CDX_DPM to one that is.`},
		{fakeEnv(bin, "", "version: 1.2.0\n", nil), `dpm version is not usable: "` + bin + `" reports version "1.2.0"; cdx needs dpm 1.1.x. Install dpm 1.1.3, or set CDX_DPM to a 1.1.x dpm.`},
		// The version run failed because the SDK is missing: the message
		// names the missing SDK, not the dpm version.
		{fakeEnv(bin, "", sdkMissingOut, errors.New("exit status 1")), `the Daml SDK is not installed: running "` + bin + `" --version failed with SDK_NOT_INSTALLED: exit status 1. Install Daml SDK 3.7.4 using the digest-checked steps at https://spinnaker-wind.github.io/canton-dx/docs/installation/#4-install-dpm-and-the-daml-sdk (./ci.sh dpm-cli, ./ci.sh sdk-precheck, ./ci.sh sdk-install, ./ci.sh sdk-precheck, ./ci.sh sdk-postcheck), or set DPM_HOME to the dpm directory that holds it. Note: dpm's own "dpm install 3.7.4" suggestion skips digest checks.`},
		// A timeout is never reported as a missing SDK, even if the
		// partial output happens to mention SDK_NOT_INSTALLED.
		{fakeEnv(bin, "", sdkMissingOut, timeout), `dpm version is not usable: running "` + bin + `" --version failed: it did not finish within 10 seconds. Check that it is dpm 1.1.3, or set CDX_DPM to one that is.`},
	} {
		if _, err := resolveDPM(context.Background(), tc.env); err == nil || err.Error() != tc.want {
			t.Errorf("got  %v\nwant %s", err, tc.want)
		}
	}
	if _, err := resolveDPM(context.Background(), fakeEnv(bin, "", "", errors.New("exit \x1b[31mstatus\x07 3"))); err == nil || strings.ContainsAny(err.Error(), "\x1b\x07") {
		t.Errorf("exec error not cleaned: %q", err)
	}
}

// TestOSDPMEnv checks the production dpmEnv: it reads the real
// environment, looks up a missing program as exec.LookPath does and
// reports the real operating system.
func TestOSDPMEnv(t *testing.T) {
	t.Setenv("CDX_DPM", "/x/dpm")
	if got := osDPMEnv.getenv("CDX_DPM"); got != "/x/dpm" {
		t.Errorf("getenv = %q, want /x/dpm", got)
	}
	if _, err := osDPMEnv.lookPath("cdx-no-such-program"); err == nil {
		t.Error("lookPath found a program that does not exist")
	}
	if osDPMEnv.goos != runtime.GOOS || osDPMEnv.version == nil {
		t.Errorf("goos %q (want %q) or a nil version func", osDPMEnv.goos, runtime.GOOS)
	}
}

// TestResolveDPMErrorMessagesEndWithPeriod checks that every resolveDPM
// error a user can see ends with a period: S1, S2a, S2b, S3 (a failed
// version run and a timeout), S4, and the does-not-exist,
// not-regular-file and not-executable cases from either source.
func TestResolveDPMErrorMessagesEndWithPeriod(t *testing.T) {
	ok := "version: 1.1.3\n"
	gone := filepath.Join(t.TempDir(), "nope")
	bin := exeFile(t, "dpm", 0o700)
	noExec := exeFile(t, "dpm", 0o600)
	dir := t.TempDir()
	timeout := fmt.Errorf("wrapped: %w", errProbeTimeout)
	for _, env := range []dpmEnv{
		fakeEnv("", "", ok, nil),                                     // S1: not on PATH
		fakeEnv(gone, "", ok, nil),                                   // S2a: CDX_DPM does not exist
		fakeEnv("", gone, ok, nil),                                   // S2b: PATH does not exist
		fakeEnv(dir, "", ok, nil),                                    // not a regular file (CDX_DPM)
		fakeEnv("", dir, ok, nil),                                    // not a regular file (PATH)
		fakeEnv(noExec, "", ok, nil),                                 // not executable (CDX_DPM)
		fakeEnv("", noExec, ok, nil),                                 // not executable (PATH)
		fakeEnv(bin, "", "", errors.New("exit status 3")),            // S3: version run failed
		fakeEnv(bin, "", "", timeout),                                // S3: timeout
		fakeEnv(bin, "", "version: 1.2.0\n", nil),                    // S4
		fakeEnv(bin, "", sdkMissingOut, errors.New("exit status 1")), // missing SDK
	} {
		_, err := resolveDPM(context.Background(), env)
		if err == nil {
			t.Errorf("env %+v: unexpected success", env)
			continue
		}
		got := err.Error()
		if !strings.HasSuffix(got, ".") {
			t.Errorf("error does not end with a period: %q", got)
		}
	}
}

// TestDPMVersionCommand runs runDPMVersion against a shell script, so
// the real exec path is covered. Under a hostile parent environment the
// child must see exactly one JAVA_TOOL_OPTIONS entry with the exact
// flag, DPM_AUTO_INSTALL=false, and no token or _JAVA_OPTIONS (the
// lifecycle.ToolEnv allowlist). A failing binary is an error and a
// chatty one is capped.
func TestDPMVersionCommand(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	t.Setenv("JAVA_TOOL_OPTIONS", "-Xevil")
	t.Setenv("_JAVA_OPTIONS", "-Xevil")
	t.Setenv("CDX_TEST_TOKEN", "hunter2")
	t.Setenv("DPM_AUTO_INSTALL", "true")
	dir := t.TempDir()
	script := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ctx := context.Background()
	out, err := runDPMVersion(ctx, script("ok", `echo "args=$*"; echo "jto=$(env | grep -c '^JAVA_TOOL_OPTIONS=') $JAVA_TOOL_OPTIONS"
echo "auto=$DPM_AUTO_INSTALL ${_JAVA_OPTIONS-unset} ${CDX_TEST_TOKEN-unset}"; echo "version: 1.1.3"`))
	if want := "args=--version\njto=1 -XX:-UseBASE64Intrinsics\nauto=false unset unset\nversion: 1.1.3\n"; err != nil || out != want {
		t.Errorf("ok: %q, %v\nwant %q", out, err, want)
	}
	if _, err := runDPMVersion(ctx, script("fail", "exit 3")); err == nil {
		t.Error("fail: want an error")
	}
	if out, _ := runDPMVersion(ctx, script("big", "head -c 100000 /dev/zero")); len(out) > maxDPMVersionOutput {
		t.Errorf("big: %d bytes, want at most %d", len(out), maxDPMVersionOutput)
	}
}

// TestDPMVersionTimeout checks that a probe still running at its own
// deadline is stopped and reported as errProbeTimeout, not as a raw
// signal or context error.
func TestDPMVersionTimeout(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	p := filepath.Join(t.TempDir(), "slow")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { dpmVersionTimeout = d }(dpmVersionTimeout)
	dpmVersionTimeout = 200 * time.Millisecond
	start := time.Now()
	if _, err := runDPMVersion(context.Background(), p); !errors.Is(err, errProbeTimeout) {
		t.Errorf("err %v, want errProbeTimeout", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v; the probe was not stopped at its deadline", d)
	}
}
