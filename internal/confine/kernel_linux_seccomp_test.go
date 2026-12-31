// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package confine

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Proofs (b), (c) and (d) of design note section 14.10, run by the kernel
// itself: the helper program internal/confine/internal/confinehelper is built
// once, WITHOUT the race detector, and started once per attempt. In mode
// "confined" it installs exactly the production filter (confine.Apply); in
// mode "plain" it installs nothing, which is the failing twin.
//
// Architecture-specific literal tables (deniedProcess, plainTwinAttempts,
// writeClassDenied, writeClassAllowedFlags) live in kernel_linux_amd64_test.go
// and kernel_linux_arm64_test.go.

var (
	helperOnce sync.Once
	helperPath string
	helperErr  error
	helperSkip string
	// helperFail is set instead of helperSkip when the probe fails on CI
	// (independent security review S10 follow-up INFO): the kernel-run tests then fail.
	helperFail string
)

func helperEnv() []string {
	drop := map[string]bool{"GOOS": true, "GOARCH": true, "CGO_ENABLED": true, "GOFLAGS": true, "GOPROXY": true, "GOTOOLCHAIN": true, "GOWORK": true}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			env = append(env, kv)
		}
	}
	return append(env, "CGO_ENABLED=0", "GOFLAGS=-mod=readonly", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
}

// helper builds the helper once and checks that this environment can install
// a seccomp filter at all. Otherwise every kernel-run test skips with a
// message that starts with "SKIPPED:" (proof (g): never a silent pass).
func helper(t *testing.T) string {
	t.Helper()
	helperOnce.Do(func() {
		dir, err := os.MkdirTemp("", "cdx-confine-helper-")
		if err != nil {
			helperErr = err
			return
		}
		helperPath = filepath.Join(dir, "confinehelper")
		cmd := exec.Command("go", "build", "-o", helperPath, "./internal/confinehelper")
		cmd.Env = helperEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			helperErr = fmt.Errorf("go build helper: %v: %s", err, out)
			return
		}
		markInheritedCloexec()
		// The probe's exit status, standard output and standard error are
		// kept, so that a failure can say what happened.
		var probeOut, probeErr bytes.Buffer
		probe := exec.Command(helperPath, "plain", "probe")
		probe.Stdout, probe.Stderr = &probeOut, &probeErr
		if err := probe.Run(); err != nil {
			msg := probeFailureMessage(err, probeOut.String(), probeErr.String())
			helperSkip, helperFail = probeOutcome(os.Getenv("CI"), msg)
		}
	})
	if helperErr != nil {
		t.Fatal(helperErr)
	}
	if helperFail != "" {
		t.Fatal(helperFail)
	}
	if helperSkip != "" {
		t.Skip(helperSkip)
	}
	return helperPath
}

// outcome is what one helper run produced.
type outcome struct {
	stdout, stderr string
	code           int // exit code, or -1 when killed by a signal
	signal         syscall.Signal
	signaled       bool
	// coreDumped is the WCOREDUMP bit of the wait status: the kernel produced
	// a core (to a file or into a core_pattern pipe such as apport). The
	// helper makes itself non-dumpable, so this must never be set.
	coreDumped bool
}

func (o outcome) String() string {
	if o.signaled {
		core := ""
		if o.coreDumped {
			core = " (core dumped)"
		}
		return fmt.Sprintf("killed by %v%s; stdout %q stderr %q", o.signal, core, o.stdout, o.stderr)
	}
	return fmt.Sprintf("exit %d; stdout %q stderr %q", o.code, o.stdout, o.stderr)
}

// runHelper starts the helper with args and extra environment.
func runHelper(t *testing.T, extraEnv []string, args ...string) outcome {
	t.Helper()
	markInheritedCloexec()
	cmd := exec.Command(helper(t), args...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, extraEnv...)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	o := outcome{stdout: so.String(), stderr: se.String()}
	if cmd.ProcessState != nil {
		ws := cmd.ProcessState.Sys().(syscall.WaitStatus)
		if ws.Signaled() {
			o.signaled, o.signal, o.code = true, ws.Signal(), -1
			o.coreDumped = ws.CoreDump()
		} else {
			o.code = ws.ExitStatus()
		}
	} else if err != nil {
		t.Fatalf("start helper: %v", err)
	}
	if o.coreDumped {
		t.Errorf("helper %v dumped core: %s; the helper must be non-dumpable (confinehelper noCoreDumps)", args, o)
	}
	return o
}

// TestHelperNotDumpable: the helper is not dumpable and its RLIMIT_CORE is
// 0/0 before it does anything else, so its deliberate deaths by SIGSYS start
// no core_pattern pipe helper (apport). Plain mode, because under the
// production filter prctl(PR_GET_DUMPABLE) is denied.
func TestHelperNotDumpable(t *testing.T) {
	o := runHelper(t, nil, "plain", "dumpable")
	if o.signaled || o.code != 0 || strings.TrimSpace(o.stdout) != "DUMPABLE=0 errno=0 CORE=0/0" {
		t.Errorf("plain dumpable: %s; want DUMPABLE=0 errno=0 CORE=0/0", o)
	}
}

func (o outcome) killedBySIGSYS() bool { return o.signaled && o.signal == syscall.SIGSYS }

// readFile is a regular file the positive controls read.
func readFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "read.txt")
	if err := os.WriteFile(p, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// attempt is one row of the kernel-run table: the helper arguments after the
// mode, and a name.
type attempt struct {
	name string
	args []string
}

func raw(name string, nr int, a ...uint64) attempt {
	args := []string{"raw", strconv.Itoa(nr)}
	for _, x := range a {
		args = append(args, strconv.FormatUint(x, 10))
	}
	for len(args) < 8 {
		args = append(args, "0")
	}
	return attempt{name, args}
}

// TestKernelDeniedProcess: proof (b). One confined child per denied call dies
// by SIGSYS.
func TestKernelDeniedProcess(t *testing.T) {
	for _, a := range deniedProcess {
		o := runHelper(t, nil, append([]string{"confined"}, a.args...)...)
		if !o.killedBySIGSYS() {
			t.Errorf("%s: %s; want death by SIGSYS", a.name, o)
		}
	}
}

// TestKernelClone3: clone3 (435 on both amd64 and arm64) returns ENOSYS (38)
// and the child survives.
func TestKernelClone3(t *testing.T) {
	o := runHelper(t, nil, "confined", "raw", "435", "0", "0")
	if o.signaled || o.code != 0 || !strings.Contains(o.stdout, "SURVIVED") || !strings.Contains(o.stdout, "errno=38") {
		t.Errorf("clone3: %s; want SURVIVED errno=38", o)
	}
}

// TestKernelTgkillOwn: tgkill of the own pid with signal 0 (an existence
// check that delivers nothing) survives.
func TestKernelTgkillOwn(t *testing.T) {
	o := runHelper(t, nil, "confined", "tgkill", "own", "0")
	if o.signaled || o.code != 0 || !strings.Contains(o.stdout, "SURVIVED r1=0 errno=0") {
		t.Errorf("tgkill own: %s; want SURVIVED r1=0 errno=0", o)
	}
}

// TestKernelPlainTwin: proof (d), first twin. Without the install the same
// harmless attempts survive, so a death above comes from the filter.
func TestKernelPlainTwin(t *testing.T) {
	for _, a := range plainTwinAttempts {
		o := runHelper(t, nil, append([]string{"plain"}, a.args...)...)
		if o.signaled || o.code != 0 || !strings.Contains(o.stdout, "SURVIVED") {
			t.Errorf("plain %s: %s; want SURVIVED", a.name, o)
		}
	}
}

// TestKernelReadbackTwin: proof (d), second twin. The read-back passes after
// the production install and fails when a filter was installed on one thread
// only (without TSYNC).
func TestKernelReadbackTwin(t *testing.T) {
	if o := runHelper(t, nil, "confined", "verify"); strings.TrimSpace(o.stdout) != "VERIFY-OK" {
		t.Errorf("confined verify: %s; want VERIFY-OK", o)
	}
	if o := runHelper(t, nil, "plain", "notsync"); strings.TrimSpace(o.stdout) != "VERIFY-FAILED" {
		t.Errorf("plain notsync: %s; want VERIFY-FAILED", o)
	}
	if o := runHelper(t, nil, "plain", "verify"); strings.TrimSpace(o.stdout) != "VERIFY-FAILED" {
		t.Errorf("plain verify: %s; want VERIFY-FAILED", o)
	}
}

// TestKernelPositive: proof (c). The Go runtime under the filter, including
// the rare paths of leftover R3-4, and again with GOGC=1 and GOMAXPROCS=1.
func TestKernelPositive(t *testing.T) {
	f := readFile(t)
	for _, env := range [][]string{nil, {"GOGC=1"}, {"GOMAXPROCS=1"}} {
		o := runHelper(t, env, "confined", "positive", f)
		if o.signaled || o.code != 0 || !strings.HasSuffix(o.stdout, "OK\n") || strings.Contains(o.stdout, "FAILED") {
			t.Errorf("positive %v: %s; want OK", env, o)
		}
	}
}

// TestKernelSoak: the positive controls in a loop for
// CDX_CONFINE_SOAK_SECONDS seconds with GOGC=1. Skipped unless the variable
// is set.
func TestKernelSoak(t *testing.T) {
	s := os.Getenv("CDX_CONFINE_SOAK_SECONDS")
	if s == "" {
		t.Skip("SKIPPED: set CDX_CONFINE_SOAK_SECONDS to run the soak")
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		t.Fatalf("bad CDX_CONFINE_SOAK_SECONDS %q", s)
	}
	start := time.Now()
	f := readFile(t)
	markInheritedCloexec()
	cmd := exec.Command(helper(t), "confined", "soak", f, s)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GOGC=1"}
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	_ = cmd.Run()
	o := outcome{stdout: so.String(), stderr: se.String()}
	ws := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if ws.Signaled() {
		o.signaled, o.signal = true, ws.Signal()
	} else {
		o.code = ws.ExitStatus()
	}
	lines := strings.Count(o.stdout, "round done")
	t.Logf("soak %ds: %s; elapsed %s; rounds(lines) %d", n, o.String()[:min(200, len(o.String()))], time.Since(start).Round(time.Second), lines)
	if o.signaled || o.code != 0 || !strings.Contains(o.stdout, "OK rounds") {
		t.Errorf("soak: exit code %d signaled %v %v stderr %.300q", o.code, o.signaled, o.signal, o.stderr)
	}
	if time.Since(start) < time.Duration(n)*time.Second {
		t.Errorf("soak ended early")
	}
}

// wcDir creates a fresh temporary directory with a single file target.txt.
func wcDir(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "target.txt")
	if err := os.WriteFile(file, []byte("keep me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

// TestKernelWriteClassDenied: every write-class openat flag combination and
// every write-class filesystem syscall dies by SIGSYS and leaves the directory
// untouched.
func TestKernelWriteClassDenied(t *testing.T) {
	dir, file := wcDir(t)
	newp := filepath.Join(dir, "new.txt")
	rows := writeClassDeniedRows(dir, file, newp)
	for _, a := range rows {
		o := runHelper(t, nil, append([]string{"confined"}, a.args...)...)
		if !o.killedBySIGSYS() {
			t.Errorf("%s: %s; want death by SIGSYS", a.name, o)
		}
	}
	// Nothing was created or changed in the directory.
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 || ents[0].Name() != "target.txt" {
		t.Errorf("directory changed: %v", ents)
	}
	if b, _ := os.ReadFile(file); string(b) != "keep me\n" {
		t.Errorf("target changed: %q", b)
	}
}

// TestKernelWriteClassAllowed: read-only opens still work under the filter,
// and the plain twin shows that a write-class open succeeds without it.
func TestKernelWriteClassAllowed(t *testing.T) {
	_, file := wcDir(t)
	for _, flags := range writeClassAllowedFlags {
		o := runHelper(t, nil, "confined", "openat", flags, file)
		if o.signaled || o.code != 0 || !strings.Contains(o.stdout, "SURVIVED") || strings.Contains(o.stdout, "errno=") && !strings.Contains(o.stdout, "errno=0") {
			t.Errorf("confined openat %s read-only: %s; want success", flags, o)
		}
	}
	o := runHelper(t, nil, "plain", "openat", "1", file)
	if o.signaled || !strings.Contains(o.stdout, "SURVIVED") {
		t.Errorf("plain openat O_WRONLY: %s; want SURVIVED", o)
	}
}

// probeFailureMessage describes a failed probe: the error (which carries the
// exit status), and the probe's standard output and standard error.
func probeFailureMessage(err error, stdout, stderr string) string {
	return fmt.Sprintf("this environment does not let a process install a seccomp filter: %v; probe stdout %q; probe stderr %q", err, stdout, stderr)
}

// probeOutcome decides what a failed helper probe does to the kernel-run
// tests. ci is the value of the environment variable CI, which GitHub Actions
// sets to "true".
func probeOutcome(ci, msg string) (skip, fail string) {
	if ci == "true" {
		return "", "FAILED on CI: " + msg
	}
	return "SKIPPED: " + msg, ""
}
