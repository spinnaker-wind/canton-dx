// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package confine

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// Kernel-run proofs of M6 slice S3 (ADR 0012 section 7, decision A3): after
// confine.Apply on linux/amd64 the process has RLIMIT_CORE 0/0 and is not
// dumpable, a death by SIGSYS leaves no core, and the file access of
// "cdx mcp" (internal/mcpfs, internal/safeio) and the /proc/self listings
// still work in that state.
//
// The helper is started in mode "asis", which skips the helper's own
// noCoreDumps step, so whatever is observed comes from confine.Apply alone.
// Without "asis" the helper makes itself non-dumpable before anything else,
// and a planted removal of the production calls could not be seen.
//
// Why the parent observes from outside. After the install the filter allows
// prctl only for PR_SET_VMA with PR_SET_VMA_ANON_NAME, so the confined
// process cannot call prctl(PR_GET_DUMPABLE) to report its own flag. The
// kernel shows the flag in another way: the files below /proc/<pid> (for
// example /proc/<pid>/stat) are owned by the process user while it is
// dumpable and by root (uid 0) while it is not. The parent reads that owner,
// and the "Max core file size" line of /proc/<pid>/limits, while the helper
// waits in the "hold" operation.

// heldHelper is a helper stopped in the "hold" operation.
type heldHelper struct {
	cmd    *exec.Cmd
	stdin  *os.File
	stdout *bufio.Reader
	pid    int
}

// startHeld starts the helper with args and waits until it prints READY.
func startHeld(t *testing.T, args ...string) *heldHelper {
	t.Helper()
	markInheritedCloexec()
	cmd := exec.Command(helper(t), args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = inR
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = inR.Close()
	h := &heldHelper{cmd: cmd, stdin: inW, stdout: bufio.NewReader(out)}
	line, err := h.stdout.ReadString('\n')
	if err != nil {
		_ = cmd.Wait()
		t.Fatalf("helper %v did not become ready: %v; stdout %q stderr %q", args, err, line, stderr.String())
	}
	f := strings.Fields(line)
	if len(f) != 3 || f[0] != "PID" || f[2] != "READY" {
		_ = inW.Close()
		_ = cmd.Wait()
		t.Fatalf("helper %v: unexpected first line %q stderr %q", args, line, stderr.String())
	}
	h.pid, _ = strconv.Atoi(f[1])
	return h
}

// release lets the held helper exit and checks that it exits 0.
func (h *heldHelper) release(t *testing.T) {
	t.Helper()
	_, _ = fmt.Fprintln(h.stdin, "go")
	_ = h.stdin.Close()
	rest, _ := bufio.NewReader(h.stdout).ReadString(0)
	if err := h.cmd.Wait(); err != nil || strings.TrimSpace(rest) != "RELEASED" {
		t.Errorf("held helper: release: err %v, output %q", err, rest)
	}
}

// procStatOwner is the owner uid of /proc/<pid>/stat: 0 when the process is
// not dumpable, the process user otherwise.
func procStatOwner(t *testing.T, pid int) uint32 {
	t.Helper()
	fi, err := os.Stat("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Uid
}

// procCoreLimit is the soft and hard "Max core file size" of /proc/<pid>/limits.
func procCoreLimit(t *testing.T, pid int) (string, string) {
	t.Helper()
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/limits")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "Max core file size") {
			f := strings.Fields(strings.TrimPrefix(line, "Max core file size"))
			if len(f) >= 2 {
				return f[0], f[1]
			}
		}
	}
	t.Fatalf("/proc/%d/limits has no Max core file size line", pid)
	return "", ""
}

// requireObservableOwner skips nothing silently: when the tests run as root,
// a dumpable process also owns its /proc files as root, so the owner cannot
// tell the two states apart. As root the test therefore uses the ptrace read
// access check below (checkRootNonDumpable) instead of failing.
func requireObservableOwner(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Fatal("running as root: the owner of /proc/<pid>/stat cannot show the dumpable flag")
	}
}

// rootObserverEnv names the environment variable that turns a re-executed
// copy of this test binary into the root observer. "stage1" means: drop
// CAP_SYS_PTRACE from the capability bounding set and exec again as
// "stage2". "stage2" means: start the helpers and observe them.
const rootObserverEnv = "CDX_CONFINE_ROOT_OBSERVER"

// hasSysPtrace reports whether CAP_SYS_PTRACE (bit 19) is in CapEff of
// /proc/self/status.
func hasSysPtrace() (bool, error) {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "CapEff:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			if err != nil {
				return false, err
			}
			return n&(1<<unix.CAP_SYS_PTRACE) != 0, nil
		}
	}
	return false, errors.New("/proc/self/status has no CapEff line")
}

// fdTargetsReadable reports whether the calling process can read the
// targets of the descriptors of pid through /proc/<pid>/fd. It returns
// false, nil when listing the directory or every readlink fails with
// permission denied, true when at least one readlink succeeds, and an
// error for any other outcome (no entries, process ended, other errno).
func fdTargetsReadable(pid int) (bool, error) {
	dir := "/proc/" + strconv.Itoa(pid) + "/fd"
	es, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrPermission) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	denied := 0
	for _, e := range es {
		_, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err == nil {
			return true, nil
		}
		if errors.Is(err, fs.ErrPermission) {
			denied++
		}
	}
	if len(es) > 0 && denied == len(es) {
		return false, nil
	}
	return false, fmt.Errorf("%s: %d entries, %d permission denied, none readable", dir, len(es), denied)
}

// observerEnv returns the environment of a re-executed observer with
// rootObserverEnv set to stage.
func observerEnv(stage string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, rootObserverEnv+"=") {
			env = append(env, kv)
		}
	}
	return append(env, rootObserverEnv+"="+stage)
}

// runRootObserverStage1 drops CAP_SYS_PTRACE from the capability bounding
// set of this thread and execs the test binary again as stage2. The
// bounding set survives exec and is inherited by every child, so in stage2
// neither the observer nor the helpers it starts have CAP_SYS_PTRACE, even
// when the test itself runs as privileged root. This matters because the
// kernel refuses ptrace read access when the target process has a
// capability that the reader lacks: an observer without CAP_SYS_PTRACE
// cannot read /proc/<pid>/fd of a dumpable child that has it, which would
// break the positive control. Dropping the capability only from the
// observer's effective set is not enough for the same reason, because the
// helpers would still hold it.
// Removing it from the bounding set before exec gives every process below
// the same capability set, which is the state of root in the
// quickstart-verify container (Docker default capability set, no
// CAP_SYS_PTRACE).
func runRootObserverStage1(t *testing.T) {
	t.Helper()
	if err := unix.Prctl(unix.PR_CAPBSET_DROP, unix.CAP_SYS_PTRACE, 0, 0, 0); err != nil {
		t.Fatalf("observer stage1: drop CAP_SYS_PTRACE from the bounding set: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	err = unix.Exec(exe, []string{exe, "-test.run=^TestApplyMakesProcessNonDumpable$", "-test.v=true", "-test.count=1"}, observerEnv("stage2"))
	t.Fatalf("observer stage1: exec: %v", err)
}

// runRootObserverStage2 is root without CAP_SYS_PTRACE. It starts the
// dumpable control (asis plain) and the confined helper (asis confined),
// both held, and requires:
//   - positive control: the descriptor targets of the dumpable control are
//     readable, so nothing ambient hides /proc/<pid>/fd;
//   - the descriptor targets of the confined helper are refused with
//     permission denied, which together with the control shows that
//     confine.Apply set PR_SET_DUMPABLE 0;
//   - the confined helper has "Max core file size" 0/0.
func runRootObserverStage2(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Fatalf("observer stage2: euid %d, want 0", os.Geteuid())
	}
	has, err := hasSysPtrace()
	if err != nil {
		t.Fatal(err)
	}
	if has {
		t.Fatal("observer stage2: CAP_SYS_PTRACE is still effective")
	}
	plain := startHeld(t, "asis", "plain", "hold")
	ok, err := fdTargetsReadable(plain.pid)
	if err != nil || !ok {
		t.Errorf("observer (root without CAP_SYS_PTRACE): positive control: /proc/%d/fd of the dumpable helper is not readable (readable=%v, err=%v)", plain.pid, ok, err)
	}
	plain.release(t)

	conf := startHeld(t, "asis", "confined", "hold")
	ok, err = fdTargetsReadable(conf.pid)
	switch {
	case err != nil:
		t.Errorf("observer (root without CAP_SYS_PTRACE): /proc/%d/fd of the confined helper: %v", conf.pid, err)
	case ok:
		t.Errorf("observer (root without CAP_SYS_PTRACE): /proc/%d/fd of the confined helper is readable; the helper is dumpable", conf.pid)
	}
	soft, hard := procCoreLimit(t, conf.pid)
	if soft != "0" || hard != "0" {
		t.Errorf("observer: after Apply: RLIMIT_CORE is %s/%s, want 0/0", soft, hard)
	}
	conf.release(t)
	t.Logf("observer (root without CAP_SYS_PTRACE): checked the dumpable control and the confined helper (RLIMIT_CORE %s/%s)", soft, hard)
}

// checkRootNonDumpable runs the root observer as a child copy of this test
// binary and fails if the child fails. Nothing is skipped.
func checkRootNonDumpable(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestApplyMakesProcessNonDumpable$", "-test.v=true", "-test.count=1")
	cmd.Env = observerEnv("stage1")
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("--- PASS: TestApplyMakesProcessNonDumpable")) {
		t.Errorf("root observer: err %v\n%s", err, out)
		return
	}
	t.Logf("root observer passed:\n%s", strings.TrimSpace(string(out)))
}

// TestApplyMakesProcessNonDumpable: after confine.Apply the helper is not
// dumpable (/proc/<pid>/stat owned by root) and its RLIMIT_CORE is 0/0. The
// "asis plain" run is the control: without Apply the same helper, started the
// same way, is dumpable.
//
// As root the owner of /proc/<pid>/stat is 0 in both states, so the test
// runs a child observer that is root without CAP_SYS_PTRACE instead. That
// observer can read the descriptor targets of the dumpable control but not
// those of the confined helper, and it checks RLIMIT_CORE 0/0. This holds
// whether the test runs as privileged root or as root without
// CAP_SYS_PTRACE, and nothing is skipped.
func TestApplyMakesProcessNonDumpable(t *testing.T) {
	switch os.Getenv(rootObserverEnv) {
	case "stage1":
		runRootObserverStage1(t)
		return
	case "stage2":
		runRootObserverStage2(t)
		return
	}
	root := os.Geteuid() == 0
	if !root {
		requireObservableOwner(t)
	}
	me := uint32(os.Geteuid())

	plain := startHeld(t, "asis", "plain", "hold")
	if !root {
		if got := procStatOwner(t, plain.pid); got != me {
			t.Errorf("control (asis plain hold): owner of /proc/%d/stat is %d, want %d (dumpable)", plain.pid, got, me)
		}
	}
	plainCore := [2]string{}
	plainCore[0], plainCore[1] = procCoreLimit(t, plain.pid)
	plain.release(t)

	conf := startHeld(t, "asis", "confined", "hold")
	owner := procStatOwner(t, conf.pid)
	soft, hard := procCoreLimit(t, conf.pid)
	conf.release(t)
	if root {
		checkRootNonDumpable(t)
	}
	t.Logf("control asis plain: RLIMIT_CORE %s/%s (inherited); asis confined after Apply: /proc/<pid>/stat owner %d, RLIMIT_CORE %s/%s", plainCore[0], plainCore[1], owner, soft, hard)
	if !root && owner != 0 {
		t.Errorf("after Apply: owner of /proc/<pid>/stat is %d, want 0 (not dumpable)", owner)
	}
	if soft != "0" || hard != "0" {
		t.Errorf("after Apply: RLIMIT_CORE is %s/%s, want 0/0", soft, hard)
	}
}

// TestApplySIGSYSDeathWithoutCore: a confined helper that makes a denied
// system call (socket AF_INET) dies by SIGSYS, and the wait status has no
// WCOREDUMP bit.
func TestApplySIGSYSDeathWithoutCore(t *testing.T) {
	o := runHelper(t, nil, "asis", "confined", "raw", "41", "2", "1", "0", "0", "0", "0")
	if !o.killedBySIGSYS() {
		t.Errorf("asis confined socket: %s; want death by SIGSYS", o)
	}
	if o.coreDumped {
		t.Errorf("asis confined socket: %s; want no core dump", o)
	}
}

// TestProcSelfUnderApply: after confine.Apply (non-dumpable, RLIMIT_CORE
// 0/0) the workspace reader of internal/mcpfs, the readers of
// internal/safeio and the /proc/self listings and reads that internal/confine
// uses all succeed.
func TestProcSelfUnderApply(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "probe.txt"), []byte("probe\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(helper(t), "asis", "confined", "fsprobe", dir)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	want := []string{
		"FSPROBE mcpfs-open OK",
		"FSPROBE mcpfs-read OK",
		"FSPROBE safeio-read OK",
		"FSPROBE safeio-read-no-hard-link OK",
		"FSPROBE list /proc/self/fd OK",
		"FSPROBE list /proc/self/fdinfo OK",
		"FSPROBE list /proc/self/task OK",
		"FSPROBE read /proc/self/fdinfo/1 OK",
		"FSPROBE openroot /proc/self OK",
	}
	got := strings.Split(strings.TrimSpace(se.String()), "\n")
	if err != nil || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("fsprobe after Apply: err %v\nstdout %q\nstderr:\n%s\nwant:\n%s", err, so.String(), se.String(), strings.Join(want, "\n"))
	}
}
