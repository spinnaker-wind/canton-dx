// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// After a first exited-zombie observation, a 20 ms re-check still
// pins our own unreaped child, and a reap during the pause is not pinned.
func TestConfirmExitedZombie(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	st, ok := readStat(pid)
	if !ok || st.ppid != os.Getpid() || st.start == 0 {
		t.Fatalf("readStat(%d) = %+v, %v", pid, st, ok)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if exited, _ := exitedZombie(pid, st.start); exited {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d did not become a zombie", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
	exited, pinned := confirmExitedZombie(pid, st.start)
	if !exited || !pinned {
		t.Fatalf("confirmExitedZombie = %v, %v; want pinned", exited, pinned)
	}
	// Reaping during the pause must fail closed (not pinned).
	exited, pinned = confirmExitedZombieAfter(pid, st.start, func() { _ = cmd.Wait() })
	if exited || pinned {
		t.Fatalf("after reap during pause: exited=%v pinned=%v", exited, pinned)
	}
}

func TestRetryableStart(t *testing.T) {
	t.Parallel()
	bg := context.Background()
	if retryableStart(bg, nil) {
		t.Fatal("nil")
	}
	inuse := errors.New("sandbox: exited before it became ready: bind: address already in use")
	if !retryableStart(bg, inuse) {
		t.Fatal("address already in use should retry")
	}
	if retryableStart(bg, errors.Join(inuse, ErrPortMismatch)) {
		t.Fatal("joined port mismatch must not retry")
	}
	if retryableStart(bg, errors.Join(inuse, ErrPgidUnverified)) {
		t.Fatal("joined unverified pgid must not retry")
	}
	if retryableStart(bg, errors.Join(inuse, ErrTeardown)) {
		t.Fatal("joined teardown must not retry")
	}
	if retryableStart(bg, errors.Join(inuse, ErrJVMFlag)) {
		t.Fatal("joined JVM flag must not retry")
	}
	if retryableStart(bg, errors.Join(inuse, ErrNotLoopback)) {
		t.Fatal("joined not-loopback must not retry")
	}
	if retryableStart(bg, errors.Join(inuse, context.Canceled)) {
		t.Fatal("canceled must not retry")
	}
	if retryableStart(bg, errors.Join(inuse, context.DeadlineExceeded)) {
		t.Fatal("deadline must not retry")
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(inuse)
	if retryableStart(ctx, inuse) {
		t.Fatal("custom-cause canceled ctx must not retry")
	}
	if retryableStart(bg, errors.New("exit status 2\n---- log ----\nUnknown option")) {
		t.Fatal("other pre-ready failure must not retry")
	}
}

func switchMode(cfg *Config, mode string) {
	for i, kv := range cfg.testEnv {
		if strings.HasPrefix(kv, "CDX_FAKE_DPM_MODE=") {
			cfg.testEnv[i] = "CDX_FAKE_DPM_MODE=" + mode
		}
	}
}

func TestRetryOnceAddressInUse(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "retry-ok", "addr-in-use")
	first := cfg.Ports
	second := claimBlock(t)
	var n int
	cfg.NextPorts = func() (Ports, error) {
		n++
		return second, nil
	}
	cfg.onRetry = func(c *Config) { switchMode(c, "ok") }
	s, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Stop() })
	if n != 1 {
		t.Fatalf("NextPorts called %d times, want 1", n)
	}
	if s.Ports() != second {
		t.Fatalf("Ports() = %+v, want second %+v", s.Ports(), second)
	}
	if err := CheckFree(first.List()); err != nil {
		t.Fatalf("first block not released: %v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	assertGone(t, cfg, s.Pid())
}

func TestRetryOnceNotOnPortMismatch(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "retry-mm", "wrong-port")
	var n int
	cfg.NextPorts = func() (Ports, error) {
		n++
		return claimBlock(t), nil
	}
	s, err := Start(context.Background(), cfg)
	if s != nil || !errors.Is(err, ErrPortMismatch) || n != 0 {
		t.Fatalf("Start = %v, %v; NextPorts=%d (want ErrPortMismatch, 0)", s, err, n)
	}
	assertTempEmpty(t, cfg)
}

func TestRetryOnceNotOnUnverifiedPgid(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "retry-uv", "ok")
	cfg.noSetsid = true
	var n int
	cfg.NextPorts = func() (Ports, error) {
		n++
		return claimBlock(t), nil
	}
	s, err := Start(context.Background(), cfg)
	if s != nil || !errors.Is(err, ErrPgidUnverified) || n != 0 {
		t.Fatalf("Start = %v, %v; NextPorts=%d (want ErrPgidUnverified, 0)", s, err, n)
	}
	assertTempEmpty(t, cfg)
}

func TestRetryOnceNotWithoutPhrase(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "retry-ee", "exit-early")
	var n int
	cfg.NextPorts = func() (Ports, error) {
		n++
		return claimBlock(t), nil
	}
	s, err := Start(context.Background(), cfg)
	if s != nil || !errors.Is(err, ErrExitedEarly) || n != 0 {
		t.Fatalf("Start = %v, %v; NextPorts=%d (want ErrExitedEarly, 0)", s, err, n)
	}
	assertTempEmpty(t, cfg)
}

func TestRetryOnceOnlyOnce(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "retry-2", "addr-in-use")
	var n int
	cfg.NextPorts = func() (Ports, error) {
		n++
		return claimBlock(t), nil
	}
	s, err := Start(context.Background(), cfg)
	if s != nil || !errors.Is(err, ErrExitedEarly) || n != 1 {
		t.Fatalf("Start = %v, %v; NextPorts=%d (want one retry, still in use)", s, err, n)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "address already in use") {
		t.Fatalf("error missing phrase: %v", err)
	}
	assertTempEmpty(t, cfg)
}

// Pdeathsig is a per-thread attribute (Linux). The fake dpm prints it
// before it uses os/signal, which can migrate the goroutine onto a
// newly created OS thread whose PR_GET_PDEATHSIG is 0 even though the
// initial thread still has SIGKILL armed (Go issue 27505).
func TestRetryOnceNotOnCustomCause(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("bind: address already in use"))
	cfg := testConfig(t, "retry-cause", "addr-in-use")
	var n int
	cfg.NextPorts = func() (Ports, error) {
		n++
		return claimBlock(t), nil
	}
	s, err := Start(ctx, cfg)
	if s != nil || n != 0 {
		t.Fatalf("Start = %v, %v; NextPorts=%d (want no retry)", s, err, n)
	}
	assertTempEmpty(t, cfg)
}

func TestPdeathsigSetOnLeader(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "pdeath", "ok")
	s := startOK(t, cfg)
	b, err := os.ReadFile(s.logPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "pdeathsig=" + strconv.Itoa(int(syscall.SIGKILL))
	if !strings.Contains(string(b), want) {
		t.Fatalf("log %q, want %s", b, want)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestScanMemberUnreadable(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	inodes := map[string]bool{}

	// Unreadable fd: a regular file where the fd dir should be
	// yields a non-gone ReadDir error (ENOTDIR), which is Bad.
	// chmod 000 is not reliable when the process has CAP_DAC_OVERRIDE
	// (for example inside unshare).
	fdDir := filepath.Join(root, "2")
	if err := os.MkdirAll(filepath.Join(fdDir, "ns"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("net:[111]", filepath.Join(fdDir, "ns", "net")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fdDir, "fd"), []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	var rep SocketReport
	scanMember(2, fdDir, "net:[111]", inodes, &rep)
	if len(rep.Bad) != 1 || !strings.Contains(rep.Bad[0], "cannot read fd") {
		t.Fatalf("unreadable fd: %v", rep.Bad)
	}

	// Missing fd dir (member exited): not Bad.
	gone := filepath.Join(root, "3")
	if err := os.MkdirAll(filepath.Join(gone, "ns"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("net:[111]", filepath.Join(gone, "ns", "net")); err != nil {
		t.Fatal(err)
	}
	rep = SocketReport{}
	scanMember(3, gone, "net:[111]", inodes, &rep)
	if len(rep.Bad) != 0 {
		t.Fatalf("ENOENT fd reported as Bad: %v", rep.Bad)
	}

	// Unreadable ns/net: a regular file in place of the symlink is
	// a non-gone Readlink error, reported as Bad.
	nsDir := filepath.Join(root, "4")
	if err := os.MkdirAll(filepath.Join(nsDir, "ns"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(nsDir, "fd"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nsDir, "ns", "net"), []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	rep = SocketReport{}
	scanMember(4, nsDir, "net:[111]", inodes, &rep)
	if len(rep.Bad) != 1 || !strings.Contains(rep.Bad[0], "ns/net") {
		t.Fatalf("unreadable ns: %v", rep.Bad)
	}
}

func TestReadOwnerRecordRejects(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "owner")
	if _, err := readOwnerRecord(path); err == nil {
		t.Fatal("missing file accepted")
	}
	if err := os.WriteFile(path+".real", []byte("owner_pid=1\nowner_start=1\nleader_pgid=2\nleader_start=3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".real", path); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnerRecord(path); err == nil {
		t.Fatal("symlink accepted")
	}
	_ = os.Remove(path)
	if err := os.WriteFile(path, []byte("owner_pid=1\nowner_start=0\nleader_pgid=2\nleader_start=3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnerRecord(path); err == nil {
		t.Fatal("legacy four-key / zero starttime accepted")
	}
	nine := "owner_pid=1\nowner_start=0\nowner_pgrp=1\nowner_sid=1\nleader_pgid=2\nleader_start=3\nleader_pgrp=2\nleader_sid=2\nboot_id=" + mustBootID(t) + "\n"
	if err := os.WriteFile(path, []byte(nine), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnerRecord(path); err == nil {
		t.Fatal("zero starttime accepted")
	}
	nine = "owner_pid=1\nowner_start=1\nowner_pgrp=1\nowner_sid=1\nleader_pgid=2\nleader_start=3\nleader_pgrp=2\nleader_sid=2\nboot_id=not-a-uuid\n"
	if err := os.WriteFile(path, []byte(nine), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnerRecord(path); err == nil {
		t.Fatal("malformed boot_id accepted")
	}
	boot := mustBootID(t)
	// A duplicate key is rejected even when the first value is empty.
	dup := "owner_pid=\nowner_pid=1\nowner_start=1\nowner_pgrp=1\nowner_sid=1\nleader_pgid=2\nleader_start=3\nleader_pgrp=2\nleader_sid=2\nboot_id=" + boot + "\n"
	if err := os.WriteFile(path, []byte(dup), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnerRecord(path); err == nil {
		t.Fatal("duplicate key with empty first value accepted")
	}
	// leader_pgrp, leader_sid and leader_pgid must be equal.
	uneq := "owner_pid=1\nowner_start=1\nowner_pgrp=1\nowner_sid=1\nleader_pgid=2\nleader_start=3\nleader_pgrp=3\nleader_sid=2\nboot_id=" + boot + "\n"
	if err := os.WriteFile(path, []byte(uneq), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnerRecord(path); err == nil {
		t.Fatal("leader_pgrp != leader_pgid accepted")
	}
	uneq = "owner_pid=1\nowner_start=1\nowner_pgrp=1\nowner_sid=1\nleader_pgid=2\nleader_start=3\nleader_pgrp=2\nleader_sid=3\nboot_id=" + boot + "\n"
	if err := os.WriteFile(path, []byte(uneq), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnerRecord(path); err == nil {
		t.Fatal("leader_sid != leader_pgid accepted")
	}
}

func writeOwnerFile(t *testing.T, dir string, rec ownerRecord) {
	t.Helper()
	if rec.BootID == "" {
		rec.BootID = mustBootID(t)
	}
	body := "owner_pid=" + strconv.Itoa(rec.OwnerPID) +
		"\nowner_start=" + strconv.FormatUint(rec.OwnerStart, 10) +
		"\nowner_pgrp=" + strconv.Itoa(rec.OwnerPgrp) +
		"\nowner_sid=" + strconv.Itoa(rec.OwnerSid) +
		"\nleader_pgid=" + strconv.Itoa(rec.LeaderPGID) +
		"\nleader_start=" + strconv.FormatUint(rec.LeaderStart, 10) +
		"\nleader_pgrp=" + strconv.Itoa(rec.LeaderPgrp) +
		"\nleader_sid=" + strconv.Itoa(rec.LeaderSid) +
		"\nboot_id=" + rec.BootID + "\n"
	if err := os.WriteFile(filepath.Join(dir, ownerFileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustBootID(t *testing.T) string {
	t.Helper()
	id, ok := readBootID()
	if !ok {
		t.Fatal("readBootID")
	}
	return id
}

func otherBootID(t *testing.T) string {
	t.Helper()
	id := mustBootID(t)
	if id[0] == '0' {
		return "1" + id[1:]
	}
	return "0" + id[1:]
}

func mustStat(t *testing.T, pid int) procStat {
	t.Helper()
	st, ok := readStat(pid)
	if !ok || st.start == 0 {
		t.Fatalf("readStat(%d) = %+v, %v", pid, st, ok)
	}
	return st
}

func deadOwnerRec(ownerPID int, ost procStat, leaderPID int, lst procStat) ownerRecord {
	return ownerRecord{
		OwnerPID: ownerPID, OwnerStart: ost.start, OwnerPgrp: ost.pgrp, OwnerSid: ost.sid,
		LeaderPGID: leaderPID, LeaderStart: lst.start, LeaderPgrp: lst.pgrp, LeaderSid: lst.sid,
	}
}

func mkdirSandbox(t *testing.T, parent, name string, mode os.FileMode) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.Mkdir(dir, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSweepSkipsSymlinkModeAndLiveOwner(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// Live owner: us, with a dummy record pointing at our own pid.
	live := mkdirSandbox(t, root, "cdx-sandbox-live-XXXX", 0o700)
	ost := mustStat(t, os.Getpid())
	writeOwnerFile(t, live, ownerRecord{OwnerPID: os.Getpid(), OwnerStart: ost.start, OwnerPgrp: ost.pgrp, OwnerSid: ost.sid, LeaderPGID: 1 << 30, LeaderStart: 1, LeaderPgrp: 1 << 30, LeaderSid: 1 << 30})

	wide := mkdirSandbox(t, root, "cdx-sandbox-wide-XXXX", 0o755)
	writeOwnerFile(t, wide, ownerRecord{OwnerPID: 1, OwnerStart: 1, OwnerPgrp: 1, OwnerSid: 1, LeaderPGID: 2, LeaderStart: 3, LeaderPgrp: 2, LeaderSid: 2})

	target := mkdirSandbox(t, root, "target", 0o700)
	link := filepath.Join(root, "cdx-sandbox-link-XXXX")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	// Lock-dir shape: prefix match but no owner record.
	ports := mkdirSandbox(t, root, "cdx-sandbox-test-ports-1", 0o700)

	acts := Sweep(root)
	for _, a := range acts {
		if strings.Contains(a.Dir, "live") && (a.Killed || a.Removed) {
			t.Fatalf("live owner swept: %+v", a)
		}
		if filepath.Base(a.Dir) == "cdx-sandbox-link-XXXX" {
			t.Fatalf("symlink followed: %+v", a)
		}
	}
	var sawWide, sawPorts bool
	for _, a := range acts {
		if strings.Contains(a.Dir, "wide") {
			sawWide = true
			if a.Killed || a.Removed || !strings.Contains(a.Detail, "0700") {
				t.Fatalf("wide dir: %+v", a)
			}
		}
		if strings.Contains(a.Dir, "test-ports") {
			sawPorts = true
			if a.Killed || a.Removed {
				t.Fatalf("ports dir swept: %+v", a)
			}
		}
	}
	if !sawWide || !sawPorts {
		t.Fatalf("missing skip actions: %+v", acts)
	}
	if _, err := os.Lstat(live); err != nil {
		t.Fatalf("live dir removed: %v", err)
	}
	if _, err := os.Lstat(ports); err != nil {
		t.Fatalf("ports dir removed: %v", err)
	}
}

func TestSweepKillsDeadOwnerMatchingLeader(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// Leader: a setsid child that ignores SIGINT/SIGTERM so only SIGKILL stops it.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	leader := exec.Command(self)
	leader.Env = []string{"CDX_FAKE_DPM_MODE=grandchild-proc", "CDX_FAKE_DPM_ROOT=" + strconv.Itoa(os.Getpid())}
	leader.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	pid := leader.Process.Pid
	st, ok := readStat(pid)
	if !ok || st.start == 0 || st.pgrp != pid {
		t.Fatalf("leader stat %+v ok=%v, want setsid leader", st, ok)
	}
	cleanupProcess(t, leader.Process, st.start)

	// Owner: a short-lived child, reaped, so its pid is gone.
	dead := exec.Command(self)
	dead.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"}
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	ost, ok := readStat(dead.Process.Pid)
	if !ok {
		t.Fatal("dead owner stat")
	}
	ownerPID := dead.Process.Pid
	_ = dead.Wait()

	dir := mkdirSandbox(t, root, "cdx-sandbox-stale-XXXX", 0o700)
	writeOwnerFile(t, dir, deadOwnerRec(ownerPID, ost, pid, st))

	acts := Sweep(root)
	var found bool
	for _, a := range acts {
		if a.Dir == dir {
			found = true
			if !a.Killed || !a.Removed || a.Pgid != pid {
				t.Fatalf("sweep action: %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("stale dir not reported: %+v", acts)
	}
	if alive(pid) {
		t.Fatalf("leader %d still alive after sweep", pid)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dir not removed: %v", err)
	}
}

func TestSweepLeaderStarttimeMismatch(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A live process occupies the "leader" pid, but the record has a
	// different starttime (pid reuse). Must not be killed.
	live := exec.Command(self)
	live.Env = []string{"CDX_FAKE_DPM_MODE=grandchild-proc", "CDX_FAKE_DPM_ROOT=" + strconv.Itoa(os.Getpid())}
	live.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := live.Start(); err != nil {
		t.Fatal(err)
	}
	pid := live.Process.Pid
	st, ok := readStat(pid)
	if !ok {
		t.Fatal("stat")
	}
	cleanupProcess(t, live.Process, st.start)

	dead := exec.Command(self)
	dead.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"}
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	ost, ok := readStat(dead.Process.Pid)
	if !ok || ost.start == 0 {
		t.Fatal("dead owner stat")
	}
	ownerPID := dead.Process.Pid
	_ = dead.Wait()

	dir := mkdirSandbox(t, root, "cdx-sandbox-reuse-XXXX", 0o700)
	rec := deadOwnerRec(ownerPID, ost, pid, st)
	rec.LeaderStart = st.start + 1
	writeOwnerFile(t, dir, rec)

	acts := Sweep(root)
	var found bool
	for _, a := range acts {
		if a.Dir == dir {
			found = true
			if a.Killed || a.Removed {
				t.Fatalf("killed or removed on starttime mismatch: %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("mismatch not reported: %+v", acts)
	}
	if !alive(pid) {
		t.Fatalf("live process at reused pid %d was killed", pid)
	}
	if _, err := os.Lstat(dir); err != nil {
		t.Fatalf("dir removed: %v", err)
	}
}

func TestSweepRemovesDirWhenLeaderGone(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := mkdirSandbox(t, root, "cdx-sandbox-gone-XXXX", 0o700)
	writeOwnerFile(t, dir, ownerRecord{OwnerPID: 1 << 30, OwnerStart: 1, OwnerPgrp: 1, OwnerSid: 1, LeaderPGID: (1 << 30) - 1, LeaderStart: 2, LeaderPgrp: (1 << 30) - 1, LeaderSid: (1 << 30) - 1})
	acts := Sweep(root)
	var found bool
	for _, a := range acts {
		if a.Dir == dir {
			found = true
			if a.Killed || !a.Removed {
				t.Fatalf("leader gone: %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("not reported: %+v", acts)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dir not removed: %v", err)
	}
}

func TestOwnerRecordRoundTrip(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "owner", "ok")
	s := startOK(t, cfg)
	rec, err := readOwnerRecord(filepath.Join(s.work, ownerFileName))
	if err != nil {
		t.Fatal(err)
	}
	self := mustStat(t, os.Getpid())
	lst := mustStat(t, s.Pid())
	if rec.OwnerPID != os.Getpid() || rec.LeaderPGID != s.Pid() || rec.LeaderStart != s.leaderStart || rec.OwnerStart == 0 ||
		rec.OwnerPgrp != self.pgrp || rec.OwnerSid != self.sid || rec.LeaderPgrp != lst.pgrp || rec.LeaderSid != lst.sid ||
		rec.BootID != mustBootID(t) {
		t.Fatalf("record %+v, pid %d, leaderStart %d, self %+v, leader %+v", rec, s.Pid(), s.leaderStart, self, lst)
	}
	if !ownerAlive(rec) {
		t.Fatal("owner should be alive")
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestStartSweepsStaleDir(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "sweep-start", "ok")
	// Plant a stale dir in the same TempDir Start will use, owner dead, leader gone.
	stale := mkdirSandbox(t, cfg.TempDir, "cdx-sandbox-planted-XXXX", 0o700)
	writeOwnerFile(t, stale, ownerRecord{OwnerPID: 1 << 30, OwnerStart: 1, OwnerPgrp: 1, OwnerSid: 1, LeaderPGID: (1 << 30) - 2, LeaderStart: 3, LeaderPgrp: (1 << 30) - 2, LeaderSid: (1 << 30) - 2})
	s := startOK(t, cfg)
	if _, err := os.Lstat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Start did not sweep planted dir: %v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestProcGone(t *testing.T) {
	t.Parallel()
	if !procGone(os.ErrNotExist) || !procGone(&os.PathError{Err: os.ErrNotExist}) || !procGone(syscall.ESRCH) {
		t.Fatal("procGone missed a gone error")
	}
	if procGone(syscall.EACCES) || procGone(nil) {
		t.Fatal("procGone accepted a live error")
	}
}

func TestValidBootID(t *testing.T) {
	t.Parallel()
	id, ok := readBootID()
	if !ok || !validBootID(id) {
		t.Fatalf("readBootID = %q, %v", id, ok)
	}
	if validBootID("") || validBootID("not-a-uuid") || validBootID(id[:35]) || validBootID("xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx") {
		t.Fatal("validBootID accepted a malformed id")
	}
	if otherBootID(t) == id || !validBootID(otherBootID(t)) {
		t.Fatal("otherBootID")
	}
}

func TestCanRekill(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	leader := exec.Command(self)
	leader.Env = []string{"CDX_FAKE_DPM_MODE=grandchild-proc", "CDX_FAKE_DPM_ROOT=" + strconv.Itoa(os.Getpid())}
	leader.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	pid := leader.Process.Pid
	st := mustStat(t, pid)
	if st.pgrp != pid {
		t.Fatalf("leader stat %+v, want setsid", st)
	}
	cleanupProcess(t, leader.Process, st.start)
	dead := exec.Command(self)
	dead.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"}
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	ost := mustStat(t, dead.Process.Pid)
	ownerPID := dead.Process.Pid
	_ = dead.Wait()
	rec := deadOwnerRec(ownerPID, ost, pid, st)
	rec.BootID = mustBootID(t)
	uid := uint32(os.Getuid())
	if !canRekill(rec, uid) {
		t.Fatal("matching leader should be rekillable")
	}
	badStart := rec
	badStart.LeaderStart = st.start + 1
	if canRekill(badStart, uid) {
		t.Fatal("starttime mismatch should not rekill")
	}
	badSid := rec
	badSid.LeaderSid = st.sid + 1
	if canRekill(badSid, uid) {
		t.Fatal("sid mismatch should not rekill")
	}
	badBoot := rec
	badBoot.BootID = otherBootID(t)
	if canRekill(badBoot, uid) {
		t.Fatal("boot_id mismatch should not rekill")
	}
}

func TestSweepBootIDMismatchDoesNotKill(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	leader := exec.Command(self)
	leader.Env = []string{"CDX_FAKE_DPM_MODE=grandchild-proc", "CDX_FAKE_DPM_ROOT=" + strconv.Itoa(os.Getpid())}
	leader.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	pid := leader.Process.Pid
	st := mustStat(t, pid)
	cleanupProcess(t, leader.Process, st.start)
	dead := exec.Command(self)
	dead.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"}
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	ost := mustStat(t, dead.Process.Pid)
	ownerPID := dead.Process.Pid
	_ = dead.Wait()
	dir := mkdirSandbox(t, root, "cdx-sandbox-boot-XXXX", 0o700)
	rec := deadOwnerRec(ownerPID, ost, pid, st)
	rec.BootID = otherBootID(t)
	writeOwnerFile(t, dir, rec)
	acts := Sweep(root)
	var found bool
	for _, a := range acts {
		if a.Dir == dir {
			found = true
			if a.Killed {
				t.Fatalf("killed on boot_id mismatch: %+v", a)
			}
			if !a.Removed || !strings.Contains(a.Detail, "boot_id mismatch") {
				t.Fatalf("boot_id mismatch action: %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("mismatch not reported: %+v", acts)
	}
	if !alive(pid) {
		t.Fatalf("live process at pid %d was killed", pid)
	}
}

func TestSweepLeaderPgrpSidMismatch(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Not setsid: actual pgrp/sid differ from pid. The record claims a
	// consistent setsid identity that does not match /proc, so
	// Sweep must not kill.
	leader := exec.Command(self)
	leader.Env = []string{"CDX_FAKE_DPM_MODE=grandchild-proc", "CDX_FAKE_DPM_ROOT=" + strconv.Itoa(os.Getpid())}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	pid := leader.Process.Pid
	st := mustStat(t, pid)
	cleanupProcess(t, leader.Process, st.start)
	if st.pgrp == pid && st.sid == pid {
		t.Fatalf("leader %+v unexpectedly looks like a setsid leader", st)
	}
	dead := exec.Command(self)
	dead.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"}
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	ost := mustStat(t, dead.Process.Pid)
	ownerPID := dead.Process.Pid
	_ = dead.Wait()
	dir := mkdirSandbox(t, root, "cdx-sandbox-sid-XXXX", 0o700)
	rec := deadOwnerRec(ownerPID, ost, pid, st)
	rec.LeaderPGID = pid
	rec.LeaderPgrp = pid
	rec.LeaderSid = pid
	writeOwnerFile(t, dir, rec)
	acts := Sweep(root)
	var found bool
	for _, a := range acts {
		if a.Dir == dir {
			found = true
			if a.Killed || a.Removed {
				t.Fatalf("killed or removed on sid mismatch: %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("sid mismatch not reported: %+v", acts)
	}
	if !alive(pid) {
		t.Fatalf("live process at pid %d was killed", pid)
	}
}

func TestSweepKillsLeftoversWhenLeaderGone(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	leader := exec.Command(self)
	leader.Env = []string{"CDX_FAKE_DPM_MODE=fork-then-exit"}
	leader.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	leader.Stderr = &stderr
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	pid := leader.Process.Pid
	st := mustStat(t, pid)
	if st.pgrp != pid || st.sid != pid {
		t.Fatalf("leader stat %+v, want setsid", st)
	}
	_ = leader.Wait()
	var gcpid int
	for _, line := range strings.Split(stderr.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "grandchild="); ok {
			n, err := strconv.Atoi(strings.TrimSpace(rest))
			if err == nil {
				gcpid = n
				break
			}
		}
	}
	if gcpid <= 1 {
		t.Fatalf("no grandchild in %q", stderr.String())
	}
	if !alive(gcpid) {
		t.Fatalf("grandchild %d died with the leader", gcpid)
	}
	gc := mustStat(t, gcpid)
	cleanupPid(t, gcpid, gc.start)
	if gc.pgrp != pid || gc.sid != st.sid {
		t.Fatalf("grandchild stat %+v, want pgrp/sid of leader %d/%d", gc, pid, st.sid)
	}

	dead := exec.Command(self)
	dead.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"}
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	ost := mustStat(t, dead.Process.Pid)
	ownerPID := dead.Process.Pid
	_ = dead.Wait()

	dir := mkdirSandbox(t, root, "cdx-sandbox-leftover-XXXX", 0o700)
	writeOwnerFile(t, dir, deadOwnerRec(ownerPID, ost, pid, st))
	acts := Sweep(root)
	var found bool
	for _, a := range acts {
		if a.Dir == dir {
			found = true
			if !a.Killed || !a.Removed || a.Pgid != pid {
				t.Fatalf("leftover sweep: %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("leftover dir not reported: %+v", acts)
	}
	if alive(gcpid) {
		t.Fatalf("grandchild %d still alive after sweep", gcpid)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dir not removed: %v", err)
	}
}

func TestSweepUnverifiedLeftoverSidDoesNotKill(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	leader := exec.Command(self)
	leader.Env = []string{"CDX_FAKE_DPM_MODE=fork-then-exit"}
	leader.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	leader.Stderr = &stderr
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	pid := leader.Process.Pid
	st := mustStat(t, pid)
	_ = leader.Wait()
	var gcpid int
	for _, line := range strings.Split(stderr.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "grandchild="); ok {
			n, err := strconv.Atoi(strings.TrimSpace(rest))
			if err == nil {
				gcpid = n
				break
			}
		}
	}
	if gcpid <= 1 {
		t.Fatalf("no grandchild in %q", stderr.String())
	}
	gc := mustStat(t, gcpid)
	cleanupPid(t, gcpid, gc.start)
	dead := exec.Command(self)
	dead.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"}
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	ost := mustStat(t, dead.Process.Pid)
	ownerPID := dead.Process.Pid
	_ = dead.Wait()
	dir := mkdirSandbox(t, root, "cdx-sandbox-badleftover-XXXX", 0o700)
	// Sweep rejects a record with leader_sid != leader_pgid, so it must not
	// use this record to kill (same outcome as an unverified member).
	rec := deadOwnerRec(ownerPID, ost, pid, st)
	rec.LeaderSid = st.sid + 1
	writeOwnerFile(t, dir, rec)
	acts := Sweep(root)
	var found bool
	for _, a := range acts {
		if a.Dir == dir {
			found = true
			if a.Killed || a.Removed {
				t.Fatalf("killed unverified leftover: %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("unverified leftover not reported: %+v", acts)
	}
	if !alive(gcpid) {
		t.Fatalf("grandchild %d was killed despite sid mismatch", gcpid)
	}
}

func TestSweepLiveOwnerChangedPgrpSid(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	owner := exec.Command(self)
	owner.Env = []string{"CDX_FAKE_DPM_MODE=regrp-stay", "CDX_FAKE_DPM_ROOT=" + strconv.Itoa(os.Getpid())}
	stdin, err := owner.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	pid := owner.Process.Pid
	ost := mustStat(t, pid)
	cleanupProcess(t, owner.Process, ost.start)
	if _, err := stdin.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Second * raceScale); ; time.Sleep(20 * time.Millisecond) {
		nst := mustStat(t, pid)
		if nst.start != ost.start {
			t.Fatalf("owner starttime changed: was %d now %d", ost.start, nst.start)
		}
		if nst.pgrp != ost.pgrp || nst.sid != ost.sid {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("owner %d pgrp/sid did not change from %d/%d", pid, ost.pgrp, ost.sid)
		}
	}

	dir := mkdirSandbox(t, root, "cdx-sandbox-regrp-XXXX", 0o700)
	// Record the original pgrp/sid. Owner liveness still treats the owner as live.
	writeOwnerFile(t, dir, ownerRecord{
		OwnerPID: pid, OwnerStart: ost.start, OwnerPgrp: ost.pgrp, OwnerSid: ost.sid,
		LeaderPGID: 1 << 30, LeaderStart: 1, LeaderPgrp: 1 << 30, LeaderSid: 1 << 30,
	})
	if !ownerAlive(ownerRecord{
		OwnerPID: pid, OwnerStart: ost.start, OwnerPgrp: ost.pgrp, OwnerSid: ost.sid,
		BootID: mustBootID(t),
	}) {
		t.Fatal("ownerAlive false after pgrp/sid change")
	}
	acts := Sweep(root)
	for _, a := range acts {
		if a.Dir == dir {
			t.Fatalf("live owner with changed pgrp/sid was swept: %+v", a)
		}
	}
	if _, err := os.Lstat(dir); err != nil {
		t.Fatalf("live owner dir removed: %v", err)
	}
	if !alive(pid) {
		t.Fatalf("owner %d was killed", pid)
	}
}
