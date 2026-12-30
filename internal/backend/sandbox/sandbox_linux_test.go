// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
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

// claimBlock gives each test its own port block across processes:
// it takes an exclusive flock on
// <tmp>/cdx-sandbox-test-ports-<uid>/<base>.lock and holds it until the
// test's cleanups have run (registered first, so it is released last,
// after Stop). Concurrent test binaries (-count, -race, two terminals,
// two CI jobs on one host) never share a block. Bases are 20000+12k,
// below the 32768+ ephemeral range used by the tests' own loopback
// dials; the scan starts at a pid-derived index and wraps. The ports
// dir itself is required to be a real directory we own, mode 0700.
// The lock file is unlinked on release while the lock is still held,
// so no empty .lock files pile up; lockBlockFile
// rejects a file that was unlinked or replaced after we opened it.
var (
	claimMu   sync.Mutex
	claimNext = os.Getpid() % 1000
)

func claimBlock(t *testing.T) Ports {
	t.Helper()
	dir := filepath.Join(os.TempDir(), "cdx-sandbox-test-ports-"+strconv.Itoa(os.Getuid()))
	if err := ensureTestPortsDir(dir); err != nil {
		t.Fatal(err)
	}
	claimMu.Lock()
	defer claimMu.Unlock()
	for tries := 0; tries < 1000; tries++ {
		base := 20000 + 12*(claimNext%1000)
		claimNext++
		p, err := BlockAt(base)
		if err != nil {
			continue
		}
		path := filepath.Join(dir, strconv.Itoa(base)+".lock")
		f := lockBlockFile(path)
		if f == nil {
			continue
		}
		if CheckFree(p.List()) != nil { // held outside the tests
			unlockBlockFile(f, path)
			continue
		}
		t.Cleanup(func() { unlockBlockFile(f, path) })
		return p
	}
	t.Fatal("no free port block")
	return Ports{}
}

// lockBlockFile opens path (0600, no symlink leaf) and takes a
// non-blocking exclusive flock, or returns nil.
func lockBlockFile(path string) *os.File {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil
	}
	if !lockedIsCurrent(f, path) {
		_ = f.Close()
		return nil
	}
	return f
}

// lockedIsCurrent flocks f and then requires that path still names
// f's inode. A holder unlinks the path before it unlocks, so a file
// opened before that unlink can be locked afterwards; the inode check
// rejects it (the caller then tries another base or retries later).
func lockedIsCurrent(f *os.File, path string) bool {
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false
	}
	var a, b syscall.Stat_t
	if syscall.Fstat(int(f.Fd()), &a) != nil || syscall.Lstat(path, &b) != nil ||
		a.Dev != b.Dev || a.Ino != b.Ino {
		return false
	}
	return true
}

// unlockBlockFile unlinks path while f still holds the lock, then
// closes f (dropping the lock).
func unlockBlockFile(f *os.File, path string) {
	_ = os.Remove(path)
	_ = f.Close()
}

// ensureTestPortsDir creates path (0700) if needed, then requires it
// to be a real directory (not a symlink) owned by this uid with mode
// exactly 0700. A planted symlink or looser directory is rejected.
func ensureTestPortsDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("test ports dir %s is not a real directory", path)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("test ports dir %s: no stat", path)
	}
	if st.Uid != uint32(os.Getuid()) {
		return fmt.Errorf("test ports dir %s is owned by uid %d, want %d", path, st.Uid, os.Getuid())
	}
	if fi.Mode().Perm() != 0o700 || fi.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return fmt.Errorf("test ports dir %s has mode %s, want 0700", path, fi.Mode())
	}
	return nil
}

func TestEnsureTestPortsDirRejectsPlanted(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	okDir := filepath.Join(root, "ok")
	if err := ensureTestPortsDir(okDir); err != nil {
		t.Fatalf("fresh 0700 dir: %v", err)
	}

	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := ensureTestPortsDir(link); err == nil {
		t.Fatal("planted symlink: expected error")
	}

	wide := filepath.Join(root, "wide")
	if err := os.Mkdir(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureTestPortsDir(wide); err == nil {
		t.Fatal("mode 0755 dir: expected error")
	}
}

// A released block leaves no lock file behind.
func TestClaimBlockRemovesLockFile(t *testing.T) {
	var p Ports
	t.Run("claim", func(t *testing.T) { p = claimBlock(t) })
	path := filepath.Join(os.TempDir(), "cdx-sandbox-test-ports-"+strconv.Itoa(os.Getuid()),
		strconv.Itoa(p.Ledger)+".lock")
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock file %s still present after release: %v", path, err)
	}
}

// A file opened before the holder unlinked it must not count as
// the lock, even though flock on its orphaned inode succeeds.
func TestLockBlockFileRejectsUnlinked(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "1.lock")
	holder := lockBlockFile(path)
	if holder == nil {
		t.Fatal("first lock failed")
	}
	late, err := os.OpenFile(path, os.O_RDWR, 0o600) // opened while held
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = late.Close() }()
	if lockBlockFile(path) != nil {
		t.Fatal("second lock on a held file succeeded")
	}
	unlockBlockFile(holder, path)
	if lockedIsCurrent(late, path) {
		t.Fatal("lock on an unlinked inode accepted")
	}
	next := lockBlockFile(path) // a fresh file at the path
	if next == nil {
		t.Fatal("relock after release failed")
	}
	if lockedIsCurrent(late, path) {
		t.Fatal("lock on a replaced inode accepted")
	}
	unlockBlockFile(next, path)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock file left behind: %v", err)
	}
}

type recorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *recorder) kill(pgid int, sig syscall.Signal) error {
	r.mu.Lock()
	r.calls = append(r.calls, strconv.Itoa(-pgid)+":"+sig.String())
	r.mu.Unlock()
	return syscall.Kill(-pgid, sig)
}

func (r *recorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func testConfig(t *testing.T, name, mode string, env ...string) Config {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Config{
		Name: name, DPM: self, Dir: t.TempDir(), Ports: claimBlock(t), TempDir: t.TempDir(),
		testEnv:      append([]string{"CDX_FAKE_DPM_MODE=" + mode}, env...),
		ReadyTimeout: 10 * time.Second * raceScale, StopTimeout: 2 * time.Second * raceScale,
		UnverifiedGrace: 300 * time.Millisecond, WaitBound: time.Second * raceScale,
		SettleBound: time.Second * raceScale, Poll: 20 * time.Millisecond,
	}
}

// alive reports whether pid exists and is not a zombie.
func alive(pid int) bool {
	st, _, ok := statOf(pid)
	return ok && st != "Z"
}

func assertGone(t *testing.T, cfg Config, pid int) {
	t.Helper()
	if alive(pid) {
		t.Errorf("pid %d still alive", pid)
	}
	if m, _ := groupMembers(pid); len(m) > 0 {
		t.Errorf("group %d still has %v", pid, m)
	}
	if err := CheckFree(cfg.Ports.List()); err != nil {
		t.Errorf("ports not released: %v", err)
	}
	ents, _ := os.ReadDir(cfg.TempDir)
	if len(ents) != 0 {
		t.Errorf("temp dir not removed: %v", ents)
	}
}

func startOK(t *testing.T, cfg Config) *Sandbox {
	t.Helper()
	s, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Stop() }) // no leak if the test fails early
	return s
}

func TestStartReadyStopVerifiedGroup(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	cfg := testConfig(t, "ok", "ok")
	cfg.killGroup = rec.kill
	s := startOK(t, cfg)
	if !s.verified {
		t.Fatal("group not verified")
	}
	if pg, _ := syscall.Getpgid(s.Pid()); pg != s.Pid() {
		t.Fatalf("pgid %d != pid %d", pg, s.Pid())
	}
	pf := s.PortFile()
	if pf.LedgerAPI != cfg.Ports.Ledger || len(pf.All) != 3 {
		t.Fatalf("port file = %+v", pf)
	}
	rep, err := CheckLoopback(s.Pid())
	if err != nil || rep.Listeners != BlockSize || rep.Established < 2 || rep.Datagram != 1 || len(rep.Bad) != 0 {
		t.Fatalf("CheckLoopback = %+v, %v", rep, err)
	}
	if err := s.CheckLoopback(); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	assertGone(t, cfg, s.Pid())
	if c := rec.list(); len(c) == 0 || c[0] != "-"+strconv.Itoa(s.Pid())+":interrupt" {
		t.Fatalf("group signals = %v, want SIGINT to -pgid first", c)
	}
}

func TestTwoSandboxesDisjoint(t *testing.T) {
	t.Parallel()
	ca, cb := testConfig(t, "s4-a", "ok"), testConfig(t, "s4-b", "ok")
	var wg sync.WaitGroup
	var sa, sb *Sandbox
	var ea, eb error
	wg.Add(2)
	go func() { defer wg.Done(); sa, ea = Start(context.Background(), ca) }()
	go func() { defer wg.Done(); sb, eb = Start(context.Background(), cb) }()
	wg.Wait()
	for _, s := range []*Sandbox{sa, sb} {
		if s != nil {
			t.Cleanup(func() { _ = s.Stop() })
		}
	}
	if ea != nil || eb != nil {
		t.Fatalf("start: %v / %v", ea, eb)
	}
	if ca.Ports.Overlaps(cb.Ports) {
		t.Fatal("allocator gave overlapping blocks")
	}
	seen := map[int]bool{}
	for _, p := range sa.PortFile().All {
		seen[p] = true
	}
	for _, p := range sb.PortFile().All {
		if seen[p] {
			t.Fatalf("port file sets overlap on %d", p)
		}
	}
	if err := errors.Join(sb.Stop(), sa.Stop()); err != nil {
		t.Fatal(err)
	}
	assertGone(t, ca, sa.Pid())
	assertGone(t, cb, sb.Pid())
}

func TestTeardownKillsLeftoverGroupMembers(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	cfg := testConfig(t, "gc", "grandchild")
	cfg.killGroup = rec.kill
	s := startOK(t, cfg)
	gc := grandchildPid(t, s)
	waitIgnoresInterrupt(t, gc)
	if pg, _ := syscall.Getpgid(gc); pg != s.Pid() {
		t.Fatalf("grandchild pgid %d, want %d", pg, s.Pid())
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if alive(gc) {
		t.Fatalf("grandchild %d survived teardown", gc)
	}
	// The leader exits on SIGINT; the grandchild ignores it, so the
	// group drain must have sent SIGKILL to the group.
	if c := rec.list(); len(c) < 2 || c[len(c)-1] != "-"+strconv.Itoa(s.Pid())+":killed" {
		t.Fatalf("group signals = %v, want SIGINT then SIGKILL", c)
	}
	assertGone(t, cfg, s.Pid())
}

// waitIgnoresInterrupt blocks until pid has installed its SIGINT ignore
// (bit 1 of the SigIgn mask in /proc/<pid>/status), bounded. The fake
// grandchild sets the ignore only after it has started; if teardown's
// SIGINT reaches it before that, it dies from SIGINT, drainGroup finds no
// member and sends no SIGKILL, and the recorded signal list holds only
// SIGINT. Waiting here removes that startup race from the test.
func waitIgnoresInterrupt(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second * raceScale)
	for {
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
		if err == nil {
			for _, l := range strings.Split(string(b), "\n") {
				if v, ok := strings.CutPrefix(l, "SigIgn:"); ok {
					var m uint64
					if _, err := fmt.Sscanf(strings.TrimSpace(v), "%x", &m); err == nil && m&(1<<(uint(syscall.SIGINT)-1)) != 0 {
						return
					}
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("grandchild %d never ignored SIGINT", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func grandchildPid(t *testing.T, s *Sandbox) int {
	t.Helper()
	b, err := os.ReadFile(s.logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "grandchild="); ok {
			n, err := strconv.Atoi(v)
			if err == nil {
				return n
			}
		}
	}
	t.Fatal("no grandchild pid in log")
	return 0
}

func TestTeardownSIGKILLAfterStopTimeout(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "stubborn", "ignore-int")
	cfg.StopTimeout = 300 * time.Millisecond
	s := startOK(t, cfg)
	t0 := time.Now()
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(t0); d > 3*time.Second*raceScale {
		t.Fatalf("teardown took %s", d)
	}
	assertGone(t, cfg, s.Pid())
}

// An unverified pgid gets exact-pid signals only, never a
// group signal, and cleanup is bounded.
func TestUnverifiedPgidExactPidBounded(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	cfg := testConfig(t, "unverified", "ignore-int") // also ignores SIGTERM: forces the KILL path
	cfg.noSetsid = true
	cfg.killGroup = rec.kill
	var pid int
	cfg.started = func(p int) { pid = p }
	t0 := time.Now()
	s, err := Start(context.Background(), cfg)
	d := time.Since(t0)
	if s != nil || !errors.Is(err, ErrPgidUnverified) {
		t.Fatalf("Start = %v, %v; want ErrPgidUnverified", s, err)
	}
	if d > 4*time.Second*raceScale {
		t.Fatalf("unverified cleanup took %s", d)
	}
	if c := rec.list(); len(c) != 0 {
		t.Fatalf("group signals sent for an unverified pgid: %v", c)
	}
	if pid == 0 || alive(pid) {
		t.Fatalf("child %d not stopped", pid)
	}
	assertTempEmpty(t, cfg)
}

func assertTempEmpty(t *testing.T, cfg Config) {
	t.Helper()
	if ents, _ := os.ReadDir(cfg.TempDir); len(ents) != 0 {
		t.Errorf("temp dir not removed: %v", ents)
	}
	if err := CheckFree(cfg.Ports.List()); err != nil {
		t.Errorf("ports not released: %v", err)
	}
}

func TestStartFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode string
		want error
		text string
	}{
		{"exit-early", ErrExitedEarly, "Unknown option"}, // loud: status plus log tail
		{"never-ready", ErrNotReady, "no ledgerApi"},
		{"wrong-port", ErrPortMismatch, "requested"},
		{"exit-ready", ErrExitedEarly, exitText(3)}, // either ready-wait branch; accept's is pinned below
		{"bind-any", ErrNotLoopback, "state 0A"},
		{"udp-any", ErrNotLoopback, "udp 0.0.0.0:"}, // UDP is checked, not only TCP
		{"no-j4s", ErrJVMFlag, ""},
		{"fifo-portfile", errNotRegular, "mode"}, // must not block the ready-wait
		{"symlink-portfile", errNotRegular, "symlink"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			cfg := testConfig(t, tc.mode, tc.mode)
			cfg.ReadyTimeout = 500 * time.Millisecond
			var pid int
			cfg.started = func(p int) { pid = p }
			s, err := Start(context.Background(), cfg)
			if s != nil || !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.text) {
				t.Fatalf("Start = %v, %v; want %v containing %q", s, err, tc.want, tc.text)
			}
			if tc.mode == "exit-early" && !strings.Contains(err.Error(), exitText(2)) {
				t.Fatalf("exit status missing: %v", err)
			}
			if alive(pid) {
				t.Fatalf("pid %d still alive", pid)
			}
			assertTempEmpty(t, cfg)
		})
	}
}

// exitText is the exit description Start reports; fallback arches
// cannot read the status without reaping, so the reported text is cosmetic.
func exitText(code int) string {
	if exitStatusKnown {
		return "exit status " + strconv.Itoa(code)
	}
	return "exited (status unknown)"
}

func TestPortInUseBeforeStart(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "busy", "ok")
	// claimBlock's probe listener can briefly live on in a parallel
	// test's fork-to-exec window, so retry the bind (bounded).
	var l net.Listener
	var err error
	for deadline := time.Now().Add(time.Second * raceScale); ; time.Sleep(20 * time.Millisecond) {
		if l, err = net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Ports.JSON))); err == nil || time.Now().After(deadline) {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if _, err := Start(context.Background(), cfg); !errors.Is(err, ErrPortInUse) {
		t.Fatalf("Start = %v, want ErrPortInUse", err)
	}
	if ents, _ := os.ReadDir(cfg.TempDir); len(ents) != 0 {
		t.Fatal("temp dir created before port check")
	}
}

func TestContextCancelDuringReadiness(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "cancel", "never-ready")
	var pid int
	cfg.started = func(p int) { pid = p }
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	t0 := time.Now()
	_, err := Start(ctx, cfg)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start = %v, want context.Canceled", err)
	}
	if d := time.Since(t0); d > 4*time.Second*raceScale {
		t.Fatalf("cancel took %s", d)
	}
	if alive(pid) {
		t.Fatalf("pid %d alive after cancel", pid)
	}
	assertTempEmpty(t, cfg)
}

func TestContextCancelAfterReadyStops(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "cancel2", "ok")
	ctx, cancel := context.WithCancel(context.Background())
	s, err := Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Stop() })
	cancel()
	select {
	case <-s.Stopped():
	case <-time.After(5 * time.Second * raceScale):
		t.Fatal("sandbox not stopped after ctx cancel")
	}
	if err := s.Stop(); err != nil { // returns the same result
		t.Fatal(err)
	}
	assertGone(t, cfg, s.Pid())
}

// Mid-run cancel of a ready sandbox whose leader ignores SIGINT/SIGTERM
// must still finish teardown within the 10 s budget (prior-art X1).
// Timeouts are the production defaults, not race-scaled: the cap is
// wall-clock and must hold under -race too.
func TestContextCancelIgnoreIntStopsWithinBudget(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, "cancel-budget", "ignore-int")
	cfg.StopTimeout = DefaultStopTimeout
	cfg.WaitBound = DefaultWaitBound
	cfg.SettleBound = DefaultSettleBound
	cfg.UnverifiedGrace = DefaultUnverifiedGrace
	ctx, cancel := context.WithCancel(context.Background())
	s, err := Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Stop() })
	t0 := time.Now()
	cancel()
	select {
	case <-s.Stopped():
	case <-time.After(10 * time.Second):
		t.Fatal("teardown exceeded 10s budget after ctx cancel")
	}
	if d := time.Since(t0); d > 10*time.Second {
		t.Fatalf("teardown took %s, want <= 10s", d)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	assertGone(t, cfg, s.Pid())
}

// canaries are dummy names and values; the checks below compare names
// only and never print a value.
// prefixCanaries are canary names that carry none of the denied
// substrings (TOKEN, SECRET, KEY, PASS) and are not denied exact names, so
// they are refused only because of a denied prefix (deniedPrefixes in
// sandbox_linux.go). They use the public loader-override prefix DYLD_ and
// the public test-hook prefix CDX_FAKE_DPM_, which exercise the same
// digest-prefix mechanism as every other denied prefix.
var prefixCanaries = []string{
	"DYLD_SYNTHETIC_CANARY",
	"CDX_FAKE_DPM_SYNTHETIC_CANARY",
}

var canaries = append([]string{"CDX_GH_TOKEN", "FOO_TOKEN", "BAR_SECRET", "AWS_ACCESS_KEY_ID", "DB_PASSWORD"},
	append(prefixCanaries, "LD_PRELOAD", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS", "DPM_AUTO_INSTALL",
		"CDX_FAKE_DPM_MODE")...)

const canaryValue = "cdx-canary-not-a-secret"

// Not parallel: t.Setenv mutates process environment.
func TestEnvSanitized(t *testing.T) {
	for _, k := range canaries {
		v := canaryValue
		if k == "LD_PRELOAD" {
			v = "/nonexistent/cdx-canary.so"
		}
		t.Setenv(k, v)
	}
	t.Setenv("JAVA_TOOL_OPTIONS", "-Xmx1g -XX:-UseBASE64Intrinsics -XX:+UseBASE64Intrinsics")
	// Every canary is refused as an extra, by name, without its value.
	for _, k := range append(canaries, "MY_KEY", "x_token", "PATH", "HOME", "SOMETHING") {
		cfg := testConfig(t, "envx", "ok")
		cfg.Env = []string{k + "=" + canaryValue}
		_, err := Start(context.Background(), cfg)
		if !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), canaryValue) {
			t.Errorf("extra %s: Start = %v", k, err)
		}
	}
	cfg := testConfig(t, "env", "env-names")
	cfg.Env = []string{"TZ=UTC", "LANG=C.UTF-8"}
	s := startOK(t, cfg)
	b, err := os.ReadFile(s.logPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log, canaryValue) {
		t.Error("a canary value reached the child")
	}
	var names string
	for _, l := range strings.Split(log, "\n") {
		if v, ok := strings.CutPrefix(l, "env-names: "); ok {
			names = "," + v + ","
		}
	}
	for _, bad := range canaries {
		if bad == "DPM_AUTO_INSTALL" || bad == "CDX_FAKE_DPM_MODE" {
			continue // set by us (forced false / the test hook)
		}
		if strings.Contains(names, ","+bad+",") {
			t.Errorf("env leaked %s", bad)
		}
	}
	for _, need := range []string{"DPM_AUTO_INSTALL", "CANTON_AUTOMATIC_PROTOCOL_VERSION", "JAVA_TOOL_OPTIONS", "TZ", "LANG"} {
		if !strings.Contains(names, ","+need+",") {
			t.Errorf("env missing %s (names %q)", need, names)
		}
	}
	if !strings.Contains(log, "-XX:+UseBASE64Intrinsics -XX:-UseBASE64Intrinsics") {
		t.Errorf("J4S flag not re-appended after a later +UseBASE64Intrinsics")
	}
}

func TestConfigRejected(t *testing.T) {
	t.Parallel()
	base := testConfig(t, "cfg", "ok")
	for name, mut := range map[string]func(*Config){
		"relative dpm": func(c *Config) { c.DPM = "dpm" },
		"bad name":     func(c *Config) { c.Name = "../x" },
		"empty name":   func(c *Config) { c.Name = "" },
		"bad env":      func(c *Config) { c.Env = []string{"NOEQUALS"} },
		"newline env":  func(c *Config) { c.Env = []string{"A=b\nC=d"} },
		"bad ports":    func(c *Config) { c.Ports.JSON = c.Ports.Ledger },
	} {
		c := base
		mut(&c)
		if _, err := Start(context.Background(), c); !errors.Is(err, ErrConfig) && !errors.Is(err, ErrPorts) {
			t.Errorf("%s: Start = %v", name, err)
		}
	}
}

func TestWithJ4S(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    J4SFlag,
		"   ":                                 J4SFlag,
		"-Xmx1g":                              "-Xmx1g " + J4SFlag,
		J4SFlag:                               J4SFlag,
		"-Xmx1g " + J4SFlag:                   "-Xmx1g " + J4SFlag,
		J4SFlag + " -XX:+UseBASE64Intrinsics": J4SFlag + " -XX:+UseBASE64Intrinsics " + J4SFlag,
	} {
		if got := withJ4S(in); got != want {
			t.Errorf("withJ4S(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildEnvForcedValues(t *testing.T) {
	env := buildEnv([]string{"PATH=/bin", "AWS_SECRET_ACCESS_KEY=x", "DPM_AUTO_INSTALL=true"},
		[]string{"DPM_AUTO_INSTALL=true", "EXTRA=1"})
	got := strings.Join(env, "\n")
	for _, want := range []string{"PATH=/bin", "EXTRA=1", "DPM_AUTO_INSTALL=false", "JAVA_TOOL_OPTIONS=" + J4SFlag} {
		if !strings.Contains(got, want) {
			t.Errorf("env missing %q: %q", want, got)
		}
	}
	if strings.Contains(got, "AWS_SECRET") || strings.Contains(got, "DPM_AUTO_INSTALL=true") {
		t.Errorf("env not sanitized: %q", got)
	}
}

// A port file left by a leader that already exited is not "ready",
// and the JVM must report the J4S flag as the last such option.
func TestAcceptChecks(t *testing.T) {
	p, _ := BlockAt(18701)
	logp := filepath.Join(t.TempDir(), "sandbox.log")
	s := &Sandbox{cfg: Config{Name: "acc", Ports: p}, exited: make(chan struct{}), logPath: logp}
	pf := PortFile{LedgerAPI: 18701, All: []int{18701, 18702, 18706}}
	for log, want := range map[string]error{
		"":                                      ErrJVMFlag,
		"Picked up JAVA_TOOL_OPTIONS: -Xmx1g\n": ErrJVMFlag,
		"Picked up JAVA_TOOL_OPTIONS: " + J4SFlag + " -XX:+UseBASE64Intrinsics\n": ErrJVMFlag,
		"noise\nPicked up JAVA_TOOL_OPTIONS: -Xmx1g " + J4SFlag + "\n":            nil,
	} {
		if err := os.WriteFile(logp, []byte(log), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.accept(pf); !errors.Is(err, want) {
			t.Errorf("log %q: accept = %v, want %v", log, err, want)
		}
	}
	if err := s.accept(PortFile{LedgerAPI: 18701, All: []int{18701, 18801}}); !errors.Is(err, ErrPortMismatch) {
		t.Fatalf("port outside block: %v", err)
	}
	close(s.exited)
	if err := s.accept(pf); !errors.Is(err, ErrExitedEarly) || !strings.Contains(err.Error(), "after writing the port file") {
		t.Fatalf("exited leader: %v", err)
	}
}

func TestParseHexAddr(t *testing.T) {
	for in, want := range map[string]string{
		"0100007F:1A0B":                         "127.0.0.1:6667",
		"00000000:1A0B":                         "0.0.0.0:6667",
		"00000000000000000000000001000000:0050": "[::1]:80",
		"0000000000000000FFFF00000100007F:1A0B": "127.0.0.1:6667", // ::ffff:127.0.0.1
	} {
		a, err := parseHexAddr(in)
		if err != nil || a.String() != want {
			t.Errorf("parseHexAddr(%q) = %v, %v; want %s", in, a, err, want)
		}
		if strings.HasPrefix(want, "127.") || strings.HasPrefix(want, "[::1]") {
			if !a.IP.IsLoopback() {
				t.Errorf("%s not loopback", want)
			}
		}
	}
	for _, bad := range []string{"", "0100007F", "zz00007F:0050", "0100007F:fffff"} {
		if _, err := parseHexAddr(bad); err == nil {
			t.Errorf("parseHexAddr(%q) accepted", bad)
		}
	}
}

func TestCheckLoopbackEmptyGroup(t *testing.T) {
	if _, err := CheckLoopback(1 << 30); !errors.Is(err, ErrNotLoopback) {
		t.Fatalf("CheckLoopback(no group) = %v", err)
	}
}

// The leader died on its own and the group is empty: Stop sends no
// group signal at all.
func TestStopAfterLeaderDiedNoGroupSignal(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	cfg := testConfig(t, "died", "ok")
	cfg.killGroup = rec.kill
	s := startOK(t, cfg)
	mustKillIfSame(t, s.Pid(), s.leaderStart) // exact pid, our own child, starttime-pinned
	<-s.Exited()
	if st, _, ok := statOf(s.Pid()); !ok || st != "Z" {
		t.Fatalf("leader state %q, want an unreaped zombie pinning the pgid", st)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if c := rec.list(); len(c) != 0 {
		t.Fatalf("group signals after the leader died with an empty group: %v", c)
	}
	if _, _, ok := statOf(s.Pid()); ok {
		t.Fatalf("leader %d not reaped by Stop", s.Pid())
	}
	assertGone(t, cfg, s.Pid())
}

// The leader died but a member survives. The unreaped leader pins
// the pgid, so the group SIGKILL still reaches only our member.
func TestStopAfterLeaderDiedKillsSurvivors(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	cfg := testConfig(t, "orphan", "grandchild")
	cfg.killGroup = rec.kill
	s := startOK(t, cfg)
	gc := grandchildPid(t, s)
	mustKillIfSame(t, s.Pid(), s.leaderStart)
	<-s.Exited()
	if !s.exitPinned {
		t.Fatal("own zombie leader not pinned (L-7)")
	}
	// Net tables come from the leader only, never from a member.
	if _, err := CheckLoopback(s.Pid()); !errors.Is(err, ErrNotLoopback) || !strings.Contains(err.Error(), "leader") {
		t.Fatalf("CheckLoopback with a dead leader = %v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if alive(gc) {
		t.Fatalf("grandchild %d survived", gc)
	}
	if c := rec.list(); len(c) == 0 {
		t.Fatal("no group signal although a member was alive")
	}
	assertGone(t, cfg, s.Pid())
}

// waitNoReap on our own exited child reports it pinned and leaves
// it unreaped, on both the waitid and the /proc fallback paths. A
// wrong starttime is never pinned.
func TestWaitNoReapPinsOwnZombie(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = []string{"CDX_FAKE_DPM_MODE=exit-early"} // exits 2 at once
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	st, ok := readStat(pid)
	if !ok || st.ppid != os.Getpid() || st.start == 0 {
		t.Fatalf("readStat(%d) = %+v, %v", pid, st, ok)
	}
	desc, pinned := waitNoReap(pid, st.start)
	if !pinned || !strings.Contains(desc, exitText(2)) {
		t.Fatalf("waitNoReap = %q, %v; want %q, pinned", desc, pinned, exitText(2))
	}
	if exited, pinned := exitedZombie(pid, st.start); !exited || !pinned {
		t.Fatalf("exitedZombie = %v, %v; want unreaped and pinned", exited, pinned)
	}
	if exited, pinned := exitedZombie(pid, st.start+1); !exited || pinned {
		t.Fatalf("exitedZombie(wrong start) = %v, %v; want not pinned", exited, pinned)
	}
	if exited, _ := exitedZombie(os.Getpid(), 0); exited {
		t.Fatal("live process reported as exited")
	}
	_ = cmd.Wait()
	if exited, pinned := exitedZombie(pid, st.start); exited || pinned {
		t.Fatal("reaped pid still reported")
	}
}

// UDP, raw and ICMP rows are checked like TCP ones (raw sockets
// need CAP_NET_RAW, so this uses synthetic tables).
func TestScanTableDatagram(t *testing.T) {
	t.Parallel()
	hdr := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n"
	row := func(sl int, local, remote, inode string) string {
		return fmt.Sprintf("%4d: %s %s 07 00000000:00000000 00:00000000 00000000  1000        0 %s 2 0000000000000000 0\n",
			sl, local, remote, inode)
	}
	dir := t.TempDir()
	files := map[string]string{
		"raw": hdr + row(1, "00000000:0011", "00000000:0000", "101") + // wildcard raw UDP: bad
			row(2, "0100007F:0001", "00000000:0000", "102") + // loopback raw ICMP: ok
			row(3, "00000000:0011", "00000000:0000", "999"), // not ours: ignored
		"udp6": hdr + row(1, "00000000000000000000000001000000:1F90", "00000000000000000000000000000000:0000", "103") + // [::1]: ok
			row(2, "00000000000000000000000001000000:1F91", "0000000000000000FFFF00000101A8C0:0035", "104"), // remote 192.168.1.1: bad
	}
	inodes := map[string]bool{"101": true, "102": true, "103": true, "104": true}
	var rep SocketReport
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := scanTable(filepath.Join(dir, name), name, inodes, &rep); err != nil {
			t.Fatal(err)
		}
	}
	if rep.Datagram != 4 || rep.Listeners != 0 || len(rep.Bad) != 2 {
		t.Fatalf("report = %+v", rep)
	}
	joined := strings.Join(rep.Bad, "; ")
	for _, want := range []string{"raw 0.0.0.0:17 ->", "udp6 [::1]:8081 -> 192.168.1.1:53"} {
		if !strings.Contains(joined, want) {
			t.Errorf("Bad = %q, missing %q", joined, want)
		}
	}
	if err := scanTable(filepath.Join(dir, "absent"), "udp", inodes, &rep); err != nil {
		t.Fatalf("absent optional table: %v", err)
	}
	if err := scanTable(filepath.Join(dir, "absent"), "tcp", inodes, &rep); err == nil {
		t.Fatal("absent tcp table accepted")
	}
}

// internalPrefixDigests pins the two denied-prefix entries that cover
// prefixes of internal service credentials. Production stores only the
// SHA-256 digest and the prefix length of each, so the test pins those
// digests and lengths and never spells the prefixes themselves.
var internalPrefixDigests = []deniedPrefix{
	{"646ae21589cd8a91d1e68a50f264ae2bb01249d4dbcf08cc4c92ffd19064c9b6", 8},
	{"f8af73bfb350e7fc2f34c7f5a5ab8090dfc467be315c432a6309762cf3b99e17", 7},
}

// TestDeniedPrefixDigestsMatchLiteralPrefixes proves that the digest form
// of the denied prefixes (sandbox_linux.go, deniedPrefixes) denies exactly
// the keys that the literal prefix list LD_, DYLD_ and CDX_FAKE_DPM_
// denies, ignoring case. The two further entries, which cover prefixes of
// internal service credentials, are pinned by digest and length
// (internalPrefixDigests), so a removed or altered entry fails this test.
func TestDeniedPrefixDigestsMatchLiteralPrefixes(t *testing.T) {
	literal := []string{"LD_", "DYLD_", "CDX_FAKE_DPM_"}
	if want := len(literal) + len(internalPrefixDigests); len(deniedPrefixes) != want {
		t.Fatalf("deniedPrefixes has %d entries, want %d", len(deniedPrefixes), want)
	}
	for i, want := range internalPrefixDigests {
		if got := deniedPrefixes[len(literal)+i]; got != want {
			t.Errorf("deniedPrefixes[%d] = {%s, %d}, want the pinned internal entry {%s, %d}",
				len(literal)+i, got.digest, got.n, want.digest, want.n)
		}
	}
	oldDenied := func(k string) bool {
		u := strings.ToUpper(k)
		for _, pre := range literal {
			if strings.HasPrefix(u, pre) {
				return true
			}
		}
		return false
	}
	keys := []string{"", "L", "LD", "LD_", "ld_preload", "DYLD_INSERT_LIBRARIES", "dyld_x",
		"CDX_FAKE_DPM_MODE", "cdx_fake_dpm_mode", "CDX_FAKE_DP", "PATH", "HOME", "LD", "XLD_"}
	for _, c := range prefixCanaries {
		keys = append(keys, c, strings.ToLower(c), c[:len(c)-1], "X"+c)
	}
	for _, pre := range literal {
		keys = append(keys, pre, pre+"ANY", strings.ToLower(pre)+"any")
	}
	// Failures name the key by its index in keys, never by value, so a
	// failing run does not print an internal prefix.
	for i, k := range keys {
		if got, want := hasDeniedPrefix(strings.ToUpper(k)), oldDenied(k); got != want {
			t.Errorf("keys[%d]: hasDeniedPrefix = %v, literal prefix list gives %v", i, got, want)
		}
	}
	// Every prefix canary must be denied by envDenied as a whole, and it
	// must be denied by its prefix alone: none of them contains a denied
	// substring or is a denied exact name.
	for i, c := range prefixCanaries {
		if !hasDeniedPrefix(strings.ToUpper(c)) {
			t.Errorf("prefixCanaries[%d]: hasDeniedPrefix = false, want true", i)
		}
		if !envDenied(c) {
			t.Errorf("prefixCanaries[%d]: envDenied = false, want true", i)
		}
		u := strings.ToUpper(c)
		for _, sub := range []string{"TOKEN", "SECRET", "KEY", "PASS"} {
			if strings.Contains(u, sub) {
				t.Errorf("prefixCanaries[%d] contains %s, so it does not test the prefix rule alone", i, sub)
			}
		}
	}
	// Negative control: the same synthetic suffixes without a denied
	// prefix are not denied, so the prefix is what causes the refusal.
	for _, c := range []string{"SYNTHETIC_CANARY", "SYNTHETIC_OTHER_CANARY"} {
		if envDenied(c) {
			t.Errorf("negative control %s: envDenied = true, want false", c)
		}
	}
}

// TestCantonLogFileIsolatedInTempDir verifies that Start passes
// --log-file-name pointing inside each sandbox's own per-sandbox temp
// directory (never inside Config.Dir), so consecutive or concurrent
// sandboxes in the same Daml project directory cannot collide on
// <Dir>/log/canton.log.YYYY-MM-DD.gz across UTC midnight rollovers.
func TestCantonLogFileIsolatedInTempDir(t *testing.T) {
	t.Parallel()
	// Create a sentinel rotated log file in the project directory to
	// simulate a prior day's logback rollover artifact.
	projectDir := t.TempDir()
	logDir := filepath.Join(projectDir, "log")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(logDir, "canton.log.2026-12-26.gz")
	if err := os.WriteFile(sentinel, []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	tempParent := t.TempDir()

	extractLogFlag := func(t *testing.T, logPath string) string {
		t.Helper()
		b, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(line, "log-file-name: "); ok {
				return v
			}
		}
		t.Fatalf("log-file-name not recorded in %s:\n%s", logPath, string(b))
		return ""
	}

	var seen []string
	for i := 0; i < 2; i++ {
		cfg := testConfig(t, "logiso", "log-file-inspect")
		cfg.Dir = projectDir
		cfg.TempDir = tempParent
		s := startOK(t, cfg)
		got := extractLogFlag(t, s.logPath)
		work := s.work
		if err := s.Stop(); err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(work, "canton.log")
		if got != want {
			t.Errorf("run %d: --log-file-name = %q, want %q", i, got, want)
		}
		if !strings.HasPrefix(got, tempParent+string(filepath.Separator)) {
			t.Errorf("run %d: --log-file-name %q is outside TempDir %q", i, got, tempParent)
		}
		if strings.HasPrefix(got, projectDir+string(filepath.Separator)) {
			t.Errorf("run %d: --log-file-name %q must not be inside project Dir %q", i, got, projectDir)
		}
		seen = append(seen, got)
	}
	if seen[0] == seen[1] {
		t.Errorf("consecutive sandboxes reused the same --log-file-name %q", seen[0])
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "sentinel" {
		t.Errorf("sentinel %s was altered: err=%v body=%q", sentinel, err, string(b))
	}
}
