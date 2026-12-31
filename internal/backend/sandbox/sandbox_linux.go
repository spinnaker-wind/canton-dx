// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Errors from Start and Stop; wrapped errors carry the details.
var (
	ErrConfig         = errors.New("sandbox: invalid config")
	ErrExitedEarly    = errors.New("sandbox: exited before it became ready")
	ErrNotReady       = errors.New("sandbox: not ready in time")
	ErrPortMismatch   = errors.New("sandbox: port file does not match requested ports")
	ErrPgidUnverified = errors.New("sandbox: process group not verified")
	ErrJVMFlag        = errors.New("sandbox: JVM did not pick up " + J4SFlag)
	ErrTeardown       = errors.New("sandbox: teardown incomplete")
)

// J4SFlag is the Canton advisory flag every sandbox JVM must get.
const J4SFlag = "-XX:-UseBASE64Intrinsics"

// Defaults match ci.sh: SANDBOX_READY_TIMEOUT, SANDBOX_STOP_TIMEOUT,
// S4_UNVERIFIED_GRACE and S4_WAIT_BOUND. DefaultReadyTimeout is the
// start budget and is unchanged. The stop values satisfy the
// verified-teardown cap of 10 s: pinned dpm is 1.1.3, and from
// 1.1.2 dpm force-kills about 10 s after SIGTERM (PR #339,
// prior-art X1). Our backend sends SIGINT to a verified group,
// then SIGKILL after DefaultStopTimeout:
//
//	SIGINT grace        DefaultStopTimeout   4 s
//	SIGKILL wait        DefaultWaitBound     2 s
//	drainGroup          DefaultSettleBound   1 s
//	post-keepAlive reap DefaultSettleBound   1 s
//	waitPortsFree       DefaultSettleBound   1 s
//	worst case          4+2+1+1+1          = 9 s  (1 s margin)
//
// CheckLoopback before stop is a /proc walk, expected milliseconds,
// with no Duration cap. Unverified teardown is 2+2+1+1 = 6 s
// (TERM grace, SIGKILL wait, post-keepAlive, ports).
const (
	DefaultReadyTimeout    = 240 * time.Second
	DefaultStopTimeout     = 4 * time.Second
	DefaultUnverifiedGrace = 2 * time.Second
	DefaultWaitBound       = 2 * time.Second
	DefaultSettleBound     = 1 * time.Second
)

// envAllow is the only parent environment dpm sees. The security model
// requires sandboxes to run with a sanitized environment, so no token
// or other credential in the parent environment is inherited.
var envAllow = map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "LANG": true,
	"LC_ALL": true, "TZ": true, "TMPDIR": true, "JAVA_HOME": true, "DPM_HOME": true, "JAVA_TOOL_OPTIONS": true}

// extraAllow is the only set of keys Config.Env may carry.
// envDenied is checked first, so a key that is ever added to
// extraAllow still cannot be a credential or a loader/JVM override.
var extraAllow = map[string]bool{"JAVA_HOME": true, "JAVA_TOOL_OPTIONS": true, "DPM_HOME": true,
	"TMPDIR": true, "TZ": true, "LANG": true, "LC_ALL": true}

// deniedPrefix is one denied environment-variable prefix, stored as the
// SHA-256 digest of the prefix and the prefix length in bytes instead of
// the prefix text. Two of the denied prefixes name internal service
// credentials, and the digest keeps those names out of the source while
// the check stays exact: a key has a prefix exactly when the digest of
// its leading bytes of that length equals the stored digest.
type deniedPrefix struct {
	digest string // lower-case hex SHA-256 of the upper-case prefix
	n      int    // length of the prefix in bytes
}

// deniedPrefixes lists the loader overrides (LD_, DYLD_), the test hook
// (CDX_FAKE_DPM_) and the prefixes of internal service credentials that
// must never reach a sandbox child.
var deniedPrefixes = []deniedPrefix{
	{"46f0c71387e2239fa452a5d5fb4e4c8247a44c28ce731b3222c89e7b94ba301b", 3},  // LD_
	{"d784b6bd0c93f7ae6473752eac019ede2db4fa3b3b95a272c0fcaebbbd310a4a", 5},  // DYLD_
	{"c4be0e31fb2c086d22875c3ac5083eebccf5c15e095e09a02586ee4cd86c6efb", 13}, // CDX_FAKE_DPM_
	{"646ae21589cd8a91d1e68a50f264ae2bb01249d4dbcf08cc4c92ffd19064c9b6", 8},  // internal service credential prefix
	{"f8af73bfb350e7fc2f34c7f5a5ab8090dfc467be315c432a6309762cf3b99e17", 7},  // internal service credential prefix
}

// hasDeniedPrefix reports whether the upper-case key u starts with one of
// the prefixes in deniedPrefixes.
func hasDeniedPrefix(u string) bool {
	for _, p := range deniedPrefixes {
		if len(u) >= p.n {
			sum := sha256.Sum256([]byte(u[:p.n]))
			if hex.EncodeToString(sum[:]) == p.digest {
				return true
			}
		}
	}
	return false
}

func envDenied(k string) bool {
	u := strings.ToUpper(k)
	if hasDeniedPrefix(u) {
		return true
	}
	for _, sub := range []string{"TOKEN", "SECRET", "KEY", "PASS"} {
		if strings.Contains(u, sub) {
			return true
		}
	}
	switch u {
	case "DPM_AUTO_INSTALL", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS", "CANTON_AUTOMATIC_PROTOCOL_VERSION":
		return true
	}
	return false
}

// Config describes one sandbox. Zero durations take the defaults.
type Config struct {
	Name    string   // [A-Za-z0-9_-]{1,32}; used in errors and the temp dir name
	DPM     string   // absolute path to the verified dpm binary
	Dir     string   // working directory (the Daml project)
	Ports   Ports    // explicit block, e.g. from an Allocator
	// ExtraParticipants, when non-empty, adds 1..MaxExtraParticipants
	// additional local Canton participant nodes (sandbox_p1..sandbox_p3)
	// inside the same sandbox JVM, each bound to its own explicit
	// loopback 3-port block and connected to the local synchronizer.
	ExtraParticipants []ParticipantPorts
	TempDir string   // parent of the per-sandbox dir; "" means os.TempDir()
	Env     []string // extra KEY=VALUE; keys from extraAllow only (see envDenied)

	// Auth, when set, causes Start to write a mode-0600 Human-Optimized
	// Config Object Notation (HOCON) auth config, pass it to dpm with
	// "-c", and inject one generated secret environment variable. Whether
	// Canton then enforces JSON Web Token (JWT) authentication is
	// unverified until live sdk CI. Nil skips that plumbing (unauthenticated
	// sandbox, the current default).
	Auth *AuthConfig

	ReadyTimeout    time.Duration
	StopTimeout     time.Duration // SIGINT grace for a verified group
	UnverifiedGrace time.Duration // SIGTERM grace for an unverified pid
	WaitBound       time.Duration // SIGKILL wait after the INT/TERM grace
	SettleBound     time.Duration // drainGroup, post-keepAlive reap, waitPortsFree
	Poll            time.Duration // ready-wait interval (200 ms)

	// NextPorts, if set, is called at most once after a retryable
	// Start failure to obtain a fresh port block (never the same
	// one). The first attempt has already been torn down.
	NextPorts func() (Ports, error)

	noSetsid  bool                                     // test hook: child stays in our group
	killGroup func(pgid int, sig syscall.Signal) error // test hook: records group signals
	started   func(pid int)                            // test hook
	testEnv   []string                                 // test hook: fake-dpm mode, bypasses the Env filter
	onRetry   func(*Config)                            // test hook: runs after a fresh block is taken
}

// Sandbox is a started, ready `dpm sandbox` whose pgid equals its pid.
type Sandbox struct {
	cfg         Config
	cmd         *exec.Cmd
	pid         int
	leaderStart uint64 // /proc starttime recorded at launch, used by sweep and the wait fallback
	verified    bool   // only then is any group signal sent
	// work is the per-sandbox 0700 temp dir; portFile, logPath (process
	// stdout/stderr), and cantonLogPath (Canton's own --log-file-name)
	// all live inside work so concurrent or back-to-back sandboxes
	// never collide on <Dir>/log/canton.log across UTC midnight rollovers.
	work, portFile, logPath, cantonLogPath string
	authPath, authEnvKey                   string // generated HOCON file path and child secret env name
	participantsConfPath                   string // generated multi-participant HOCON file path
	participantsBootstrapPath              string // generated multi-participant bootstrap script path
	// authSecret returns the ephemeral HMAC key for tail redaction and for
	// the child environment built at exec time. The bytes live in the
	// closure, not in a struct field, so fmt cannot print them while
	// walking Sandbox. Nil when Config.Auth was unset.
	authSecret func() []byte
	logFile    *os.File
	ports      PortFile

	// exited is closed when the leader has exited. It is NOT reaped
	// then (waitid WNOWAIT on verified 64-bit Linux): its zombie pins
	// the pid, so the pgid number cannot be reused while teardown may
	// still signal the group. teardown reaps it after
	// the last signal. exitPinned is true only when waitid confirmed
	// this pid's zombie, or (fallback arches) /proc showed our own
	// fully exited child as Z with the recorded starttime; otherwise
	// signalGroup will not fire after the leader has exited.
	exited     chan struct{}
	exitDesc   string // "exit status N" or "signal: X", set before exited closes
	exitPinned bool
	reaped     bool
	ready      bool
	// keepAlive is closed after the leader is reaped (or teardown
	// gives up). The launch OS thread blocks on it so Pdeathsig
	// cannot fire just because Start's caller returned.
	keepAlive chan struct{}

	stopOnce sync.Once
	stopped  chan struct{}
	stopErr  error
	unhook   func() bool
}

// Start launches the sandbox and blocks until it is ready, ctx is
// done, ReadyTimeout passes or the child exits. Every failure tears the
// sandbox down before returning. After a successful Start, cancelling
// ctx also stops it (see Stopped).
//
// Before the first attempt it sweeps stale cdx-sandbox-* dirs in
// TempDir (see Sweep). If Start fails before ready, the sanitized
// log tail shows "address already in use", ctx.Err() is nil, the
// failure is not a port mismatch, an unverified pgid, a teardown
// failure, a missing JVM flag or a non-loopback socket, and
// NextPorts is set, Start retries once with that fresh block after
// the first teardown has finished.
func Start(ctx context.Context, cfg Config) (*Sandbox, error) {
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	for _, a := range Sweep(cfg.tempDir()) {
		if a.Killed || a.Removed {
			log.Printf("sandbox: swept %s", a)
		}
	}
	s, err := startOnce(ctx, cfg)
	if err == nil || !retryableStart(ctx, err) || cfg.NextPorts == nil {
		return s, err
	}
	ports, nerr := cfg.NextPorts()
	if nerr != nil {
		return nil, errors.Join(err, nerr)
	}
	if verr := ports.Validate(); verr != nil {
		return nil, errors.Join(err, verr)
	}
	if ports.Overlaps(cfg.Ports) {
		return nil, errors.Join(err, fmt.Errorf("%w: retry block overlaps the first attempt", ErrPorts))
	}
	cfg.Ports = ports
	if cfg.onRetry != nil {
		cfg.onRetry(&cfg)
	}
	if nerr = cfg.normalize(); nerr != nil {
		return nil, errors.Join(err, nerr)
	}
	return startOnce(ctx, cfg)
}

// retryableStart is true only for a pre-ready failure whose sanitized
// error text (the log tail is already in it) contains "address already
// in use". A cancelled context (including one cancelled with a custom
// cause: skip whenever ctx.Err() != nil), a deadline, a port
// mismatch, an unverified pgid, a teardown failure, a missing JVM
// flag and a non-loopback socket are never retried.
func retryableStart(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if errors.Is(err, ErrPortMismatch) || errors.Is(err, ErrPgidUnverified) ||
		errors.Is(err, ErrTeardown) || errors.Is(err, ErrJVMFlag) || errors.Is(err, ErrNotLoopback) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "address already in use")
}

func (c Config) tempDir() string {
	if c.TempDir != "" {
		return c.TempDir
	}
	return os.TempDir()
}

func startOnce(ctx context.Context, cfg Config) (*Sandbox, error) {
	// Hold probe listeners on the block until just before exec, so the
	// window in which another process can take a port is minimal.
	release, err := reserve(cfg.allPorts())
	if err != nil {
		return nil, fmt.Errorf("%s: before start: %w", cfg.Name, err)
	}
	work, err := os.MkdirTemp(cfg.TempDir, "cdx-sandbox-"+cfg.Name+"-") // 0700
	if err != nil {
		release()
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	// authPath and authEnvKey stay empty when Config.Auth is nil.
	var authPath, authEnvKey string
	if cfg.Auth != nil {
		// aerr is a failure generating the env var name or writing auth.conf.
		var aerr error
		authEnvKey, aerr = generateAuthEnvVar()
		if aerr != nil {
			release()
			_ = os.RemoveAll(work)
			return nil, aerr
		}
		// authBody is the rendered HOCON text referencing only authEnvKey.
		authBody := renderAuthHOCON(authEnvKey, cfg.Auth.TargetAudience, cfg.Auth.MaxTokenLife)
		authPath, aerr = writeAuthConfigFile(work, authBody)
		if aerr != nil {
			release()
			_ = os.RemoveAll(work)
			return nil, aerr
		}
	}
	var participantsConfPath, participantsBootstrapPath string
	if len(cfg.ExtraParticipants) > 0 {
		participantsConfPath = filepath.Join(work, "participants.conf")
		participantsBootstrapPath = filepath.Join(work, "participants-bootstrap.sc")
		if perr := writePrivateFile(participantsConfPath, RenderParticipantsHOCON(cfg.ExtraParticipants)); perr != nil {
			release()
			_ = os.RemoveAll(work)
			return nil, perr
		}
		if berr := writePrivateFile(participantsBootstrapPath, RenderParticipantsBootstrap(cfg.ExtraParticipants, cfg.Ports.SequencerPublic)); berr != nil {
			release()
			_ = os.RemoveAll(work)
			return nil, berr
		}
	}
	s := &Sandbox{cfg: cfg, work: work, portFile: filepath.Join(work, "canton-ports.json"),
		logPath: filepath.Join(work, "sandbox.log"), cantonLogPath: filepath.Join(work, "canton.log"),
		authPath: authPath, authEnvKey: authEnvKey,
		participantsConfPath: participantsConfPath, participantsBootstrapPath: participantsBootstrapPath,
		exited: make(chan struct{}), stopped: make(chan struct{})}
	if cfg.Auth != nil {
		// held is a private copy of the HMAC key. It is not stored on s.cfg,
		// whose AuthConfig fmt can walk, including through unexported fields.
		held := append([]byte(nil), cfg.Auth.Secret...)
		s.authSecret = func() []byte { return held }
		// cleared keeps audience and lifetime for logs and errors, with the
		// key removed. cfg.Auth itself is left intact so a port retry can
		// launch again with the same signing key.
		cleared := *cfg.Auth
		cleared.Secret = nil
		s.cfg.Auth = &cleared
	}
	if err := s.launch(release); err != nil {
		_ = os.RemoveAll(work)
		return nil, err
	}
	err = s.verifyGroup()
	if err == nil {
		err = s.writeOwnerRecord()
	}
	if err == nil {
		err = s.awaitReady(ctx)
	}
	if err == nil {
		if err = s.CheckLoopback(); err != nil {
			if s.waitExit(s.cfg.Poll) { // the leader died between accept and the check
				err = fmt.Errorf("%w: %s: %s (during the loopback check)%s", ErrExitedEarly, s.cfg.Name, s.exitDesc, s.tail())
			} else {
				err = fmt.Errorf("after start: %w", err)
			}
		}
	}
	if err != nil {
		return nil, errors.Join(err, s.Stop())
	}
	s.ready = true
	s.unhook = context.AfterFunc(ctx, func() { _ = s.Stop() })
	return s, nil
}

func (c *Config) normalize() error {
	if c.Name == "" || len(c.Name) > 32 || strings.Trim(c.Name,
		"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		return fmt.Errorf("%w: name %q", ErrConfig, c.Name)
	}
	if !filepath.IsAbs(c.DPM) {
		return fmt.Errorf("%w: dpm path must be absolute", ErrConfig)
	}
	for _, kv := range c.Env {
		k, _, ok := strings.Cut(kv, "=")
		switch {
		case !ok || k == "" || strings.ContainsAny(kv, "\x00\n"):
			return fmt.Errorf("%w: malformed env entry", ErrConfig) // never echo a value
		case envDenied(k):
			return fmt.Errorf("%w: env key %q is denied", ErrConfig, sanitize.String(k))
		case !extraAllow[k]:
			return fmt.Errorf("%w: env key %q is not allowed", ErrConfig, sanitize.String(k))
		}
	}
	for _, d := range []struct {
		p *time.Duration
		v time.Duration
	}{{&c.ReadyTimeout, DefaultReadyTimeout}, {&c.StopTimeout, DefaultStopTimeout},
		{&c.UnverifiedGrace, DefaultUnverifiedGrace}, {&c.WaitBound, DefaultWaitBound},
		{&c.SettleBound, DefaultSettleBound}, {&c.Poll, 200 * time.Millisecond}} {
		if *d.p <= 0 {
			*d.p = d.v
		}
	}
	if c.Auth != nil {
		// normAuth is the validated copy; err is a fail-closed AuthConfig error.
		normAuth, err := c.Auth.normalizeCopy()
		if err != nil {
			return err
		}
		c.Auth = normAuth
	}
	if c.killGroup == nil {
		c.killGroup = func(pgid int, sig syscall.Signal) error { return syscall.Kill(-pgid, sig) }
	}
	return c.validatePorts()
}

// allPorts returns every explicit loopback port this sandbox will bind:
// the 6 primary ports followed by 3 ports per extra participant.
func (c Config) allPorts() []int {
	out := make([]int, 0, BlockSize+3*len(c.ExtraParticipants))
	out = append(out, c.Ports.List()...)
	for _, ep := range c.ExtraParticipants {
		out = append(out, ep.List()...)
	}
	return out
}

// validatePorts checks the primary port block, any extra participant
// port blocks, and mutual disjointness across every port.
func (c Config) validatePorts() error {
	if err := c.Ports.Validate(); err != nil {
		return err
	}
	if len(c.ExtraParticipants) > MaxExtraParticipants {
		return fmt.Errorf("%w: %d extra participants exceeds max %d", ErrConfig, len(c.ExtraParticipants), MaxExtraParticipants)
	}
	seen := make(map[int]bool, BlockSize+3*len(c.ExtraParticipants))
	for _, p := range c.Ports.List() {
		seen[p] = true
	}
	for i, ep := range c.ExtraParticipants {
		if err := ep.Validate(); err != nil {
			return err
		}
		for _, p := range ep.List() {
			if seen[p] {
				return fmt.Errorf("%w: extra participant %d port %d overlaps another sandbox port", ErrPorts, i+1, p)
			}
			seen[p] = true
		}
	}
	return nil
}

// writePrivateFile creates path with O_CREATE|O_EXCL and mode 0600 inside
// the sandbox scratch dir and writes body verbatim.
func writePrivateFile(path, body string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("%w: create %s: %s", ErrConfig, filepath.Base(path), sanitize.String(err.Error()))
	}
	_, werr := f.WriteString(body)
	cerr := f.Close()
	if werr != nil {
		return fmt.Errorf("%w: write %s: %s", ErrConfig, filepath.Base(path), sanitize.String(werr.Error()))
	}
	if cerr != nil {
		return fmt.Errorf("%w: close %s: %s", ErrConfig, filepath.Base(path), sanitize.String(cerr.Error()))
	}
	return nil
}

func (s *Sandbox) launch(release func()) error {
	lf, err := os.OpenFile(s.logPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		release()
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	// Pass --log-file-name pointing inside the per-sandbox temp dir so
	// Canton's logback rolling file appender never writes to or rolls
	// over <Dir>/log/canton.log.YYYY-MM-DD.gz in the shared project dir.
	args := append(append([]string{"sandbox"}, s.cfg.Ports.flags()...),
		"--canton-port-file", s.portFile,
		"--log-file-name", s.cantonLogPath)
	if s.authPath != "" {
		args = append(args, "-c", s.authPath)
	}
	if s.participantsConfPath != "" {
		args = append(args, "-c", s.participantsConfPath)
	}
	if s.participantsBootstrapPath != "" {
		args = append(args, "--bootstrap", s.participantsBootstrapPath)
	}
	// env is the child environment, including the auth secret when one
	// exists. It is applied only for Start and then wiped, so the Cmd
	// stored on Sandbox does not keep a fmt-reachable copy.
	env := s.childEnv()
	cmd := exec.Command(s.cfg.DPM, args...) // not CommandContext: we own the teardown order
	cmd.Dir, cmd.Env = s.cfg.Dir, env
	cmd.Stdout, cmd.Stderr = lf, lf // *os.File: no copy goroutines, so Wait returns at exit
	// Pdeathsig fires when the creating *thread* exits, which can
	// be earlier than process exit (Go issue 27505). The Start
	// caller may return (or the Start goroutine may exit, as in
	// two sandboxes launched in parallel), so we fork from a
	// dedicated locked thread that lives until teardown reaps the
	// leader. Sweep is the backstop for group members (a JVM)
	// that Pdeathsig does not cover.
	errc := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: !s.cfg.noSetsid, Pdeathsig: syscall.SIGKILL}
		release() // hand the ports to dpm
		// startErr is a failure to exec dpm. Env is dropped either way:
		// after a successful Start the child already has its own copy.
		startErr := cmd.Start()
		cmd.Env = nil
		wipeEnv(env)
		if startErr != nil {
			_ = lf.Close()
			errc <- fmt.Errorf("%s: start dpm: %w", s.cfg.Name, startErr)
			return
		}
		s.cmd, s.pid, s.logFile = cmd, cmd.Process.Pid, lf
		// Our unreaped child cannot be replaced under its pid, so this
		// starttime is the leader's; the fallback uses it to pin.
		st, _ := readStat(s.pid)
		s.leaderStart = st.start
		s.keepAlive = make(chan struct{})
		errc <- nil
		<-s.keepAlive
	}()
	if err := <-errc; err != nil {
		return err
	}
	if s.cfg.started != nil {
		s.cfg.started(s.pid)
	}
	go func() { s.exitDesc, s.exitPinned = waitNoReap(s.pid, s.leaderStart); close(s.exited) }()
	return nil
}

// verifyGroup requires pgid == pid (setsid leader), retrying briefly,
// and fails closed. Nothing is group-signalled before it passes.
func (s *Sandbox) verifyGroup() error {
	var pg int
	var err error
	for i := 0; i < 5; i++ {
		if pg, err = syscall.Getpgid(s.pid); err == nil && pg == s.pid {
			s.verified = true
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("%w: %s: pgid %d (err %v) != pid %d", ErrPgidUnverified, s.cfg.Name, pg, err, s.pid)
}

func (s *Sandbox) awaitReady(ctx context.Context) error {
	deadline := time.NewTimer(s.cfg.ReadyTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(s.cfg.Poll)
	defer tick.Stop()
	for {
		if pf, err := ReadPortFile(s.portFile); err == nil {
			return s.accept(pf)
		} else if !errors.Is(err, errNotYet) {
			return err
		}
		select {
		case <-s.exited:
			return fmt.Errorf("%w: %s: %s%s", ErrExitedEarly, s.cfg.Name, s.exitDesc, s.tail())
		case <-ctx.Done():
			return fmt.Errorf("%s: waiting for readiness: %w", s.cfg.Name, context.Cause(ctx))
		case <-deadline.C:
			return fmt.Errorf("%w: %s: no ledgerApi in port file within %s%s", ErrNotReady, s.cfg.Name, s.cfg.ReadyTimeout, s.tail())
		case <-tick.C:
		}
	}
}

// accept requires a live leader, the requested ledger port, no port
// outside our block, and the J4S flag on the JVM's "Picked up" line.
func (s *Sandbox) accept(pf PortFile) error {
	select {
	case <-s.exited:
		return fmt.Errorf("%w: %s: exited after writing the port file: %s%s", ErrExitedEarly, s.cfg.Name, s.exitDesc, s.tail())
	default:
	}
	if pf.LedgerAPI != s.cfg.Ports.Ledger {
		return fmt.Errorf("%w: ledgerApi %d, requested %d", ErrPortMismatch, pf.LedgerAPI, s.cfg.Ports.Ledger)
	}
	allPorts := s.cfg.allPorts()
	for _, p := range pf.All {
		if !slices.Contains(allPorts, p) {
			return fmt.Errorf("%w: port %d outside block %v", ErrPortMismatch, p, allPorts)
		}
	}
	s.ports = pf
	f, err := os.Open(s.logPath)
	if err == nil {
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if rest, ok := strings.CutPrefix(sc.Text(), "Picked up JAVA_TOOL_OPTIONS:"); ok && lastJ4SIsOff(rest) {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: %s%s", ErrJVMFlag, s.cfg.Name, s.tail())
}

// CheckLoopback re-checks the group's sockets. Start runs it after
// ready and Stop runs it before teardown (as S4 does); callers may run
// it in between. It refuses an unverified group.
func (s *Sandbox) CheckLoopback() error {
	if !s.verified {
		return ErrPgidUnverified
	}
	_, err := CheckLoopback(s.pid)
	return err
}

// Ports is the requested block; PortFile is what dpm reported.
func (s *Sandbox) Ports() Ports                          { return s.cfg.Ports }
func (s *Sandbox) ExtraParticipants() []ParticipantPorts { return slices.Clone(s.cfg.ExtraParticipants) }
func (s *Sandbox) PortFile() PortFile { return s.ports }

// Pid is the leader's pid, which is also its pgid.
func (s *Sandbox) Pid() int { return s.pid }

// Exited is closed once dpm has exited. Stop reaps it.
func (s *Sandbox) Exited() <-chan struct{} { return s.exited }

// Stopped is closed once teardown has finished (Stop or ctx cancel).
func (s *Sandbox) Stopped() <-chan struct{} { return s.stopped }

// Stop re-checks loopback (if the sandbox was ready and is alive), then
// tears down: SIGINT to the verified group, SIGKILL after StopTimeout,
// SIGKILL to members left behind; then it reaps the leader, checks the
// ports are free and removes the temp dir. Every wait is bounded. It is
// idempotent and safe to call concurrently. A loopback violation found
// here is returned, but teardown still completes.
func (s *Sandbox) Stop() error {
	s.stopOnce.Do(func() {
		if s.unhook != nil {
			s.unhook()
		}
		s.stopErr = s.teardown()
		close(s.stopped)
	})
	return s.stopErr
}

func (s *Sandbox) waitExit(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-s.exited:
		return true
	case <-t.C:
		return false
	}
}

func (s *Sandbox) leaderExited() bool {
	select {
	case <-s.exited:
		return true
	default:
		return false
	}
}

// signalGroup signals the verified group. Never for an unverified pid,
// after the leader is reaped, or after the leader has exited with
// unknown or unpinned status. The leader is only
// reaped after the last group signal, so while we signal, the pgid is
// pinned by the live leader or its zombie and cannot name another
// group. If the leader has exited, signal only while members remain,
// checked immediately before the kill, and only if exitPinned.
func (s *Sandbox) signalGroup(sig syscall.Signal) {
	// Refs: CI-RUNNER-KILLS. A group id of 1 would make kill(-1, sig) signal every
	// process the caller may signal, and 0 would signal the caller's own group, so
	// neither is ever sent (same rule as killGroup in internal/lifecycle).
	if !s.verified || s.reaped || s.pid <= 1 {
		return
	}
	if s.leaderExited() {
		if !s.exitPinned {
			return
		}
		if m, err := groupMembers(s.pid); err != nil || len(m) == 0 {
			return
		}
	}
	_ = s.cfg.killGroup(s.pid, sig)
}

func (s *Sandbox) teardown() error {
	var errs []error
	if s.ready && !s.leaderExited() {
		if err := s.CheckLoopback(); err != nil {
			errs = append(errs, fmt.Errorf("before stop: %w", err))
		}
	}
	if s.verified {
		s.signalGroup(syscall.SIGINT)
		if !s.waitExit(s.cfg.StopTimeout) {
			s.signalGroup(syscall.SIGKILL)
			if !s.waitExit(s.cfg.WaitBound) {
				errs = append(errs, fmt.Errorf("leader %d alive after SIGKILL", s.pid))
			}
		}
		errs = append(errs, s.drainGroup())
	} else {
		// Exact pid only; os.Process signals through a pidfd, so a
		// reaped and reused pid is never hit.
		_ = s.cmd.Process.Signal(syscall.SIGTERM)
		if !s.waitExit(s.cfg.UnverifiedGrace) {
			_ = s.cmd.Process.Kill()
			if !s.waitExit(s.cfg.WaitBound) {
				errs = append(errs, fmt.Errorf("unverified pid %d alive after SIGKILL", s.pid))
			}
		}
	}
	if s.leaderExited() && s.cmd != nil {
		_ = s.cmd.Wait() // reap; immediate, it has exited. Status is in exitDesc.
		s.reaped = true
	}
	// Release the launch thread only after the reap attempt. If the
	// leader is still alive, the thread's exit makes Pdeathsig fire
	// as a last resort; then we try one more bounded wait and reap.
	// Close only; do not nil the field — the launch goroutine may
	// still be reading it (the close is the handshake).
	if s.keepAlive != nil {
		close(s.keepAlive)
	}
	if !s.reaped && s.cmd != nil {
		s.waitExit(s.cfg.SettleBound)
		if s.leaderExited() {
			_ = s.cmd.Wait()
			s.reaped = true
		}
	}
	if s.logFile != nil {
		_ = s.logFile.Close()
	}
	errs = append(errs, s.waitPortsFree(), os.RemoveAll(s.work))
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrTeardown, s.cfg.Name, err)
	}
	return nil
}

// drainGroup SIGKILLs members left after the leader (e.g. a JVM whose
// launcher exited) and waits, bounded, for the group to empty. The
// members check sits inside signalGroup, right before the kill.
func (s *Sandbox) drainGroup() error {
	deadline := time.Now().Add(s.cfg.SettleBound)
	for {
		m, err := groupMembers(s.pid)
		if err != nil || len(m) == 0 {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("process group %d still has members %v", s.pid, m)
		}
		s.signalGroup(syscall.SIGKILL)
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *Sandbox) waitPortsFree() error {
	deadline := time.Now().Add(s.cfg.SettleBound)
	for {
		err := CheckFree(s.cfg.allPorts())
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("after stop: %w", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// tail returns the last 60 log lines, sanitized, for error messages.
func (s *Sandbox) tail() string {
	b, err := os.ReadFile(s.logPath)
	if err != nil || len(b) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	lines = lines[max(0, len(lines)-60):]
	// authSecret holds the ephemeral secret bytes to scrub from log tails.
	// The closure is the copy Start kept off the fmt-visible struct. The
	// AuthConfig field is a fallback for a Sandbox built without that closure.
	var authSecret []byte
	if s.authSecret != nil {
		authSecret = s.authSecret()
	} else if s.cfg.Auth != nil {
		authSecret = s.cfg.Auth.Secret
	}
	for i := range lines {
		lines[i] = redactAuthSecret(sanitize.String(redactAuthSecret(lines[i], authSecret)), authSecret)
	}
	return "\n---- " + s.cfg.Name + " log (tail) ----\n" + strings.Join(lines, "\n")
}

// String formats Sandbox without the HMAC secret or the child environment.
// Pointer receivers are required because Sandbox contains a sync.Once;
// a value receiver would copy that lock. Verbs on a Sandbox value therefore
// do not call this method. Start keeps the secret out of fields fmt can
// walk so that value dump still cannot print it.
//
// The result is a single-line summary. A nil receiver yields "<nil>".
func (s *Sandbox) String() string {
	if s == nil {
		return "<nil>"
	}
	// auth is the redacted auth marker, or "<nil>" when this run has no auth.
	auth := "<nil>"
	if s.cfg.Auth != nil || s.authSecret != nil {
		auth = "[redacted]"
	}
	return fmt.Sprintf("sandbox.Sandbox{Name:%s, Pid:%d, Auth:%s}", sanitize.String(s.cfg.Name), s.pid, auth)
}

// GoString formats Sandbox for "%#v" with the same redacted summary as String.
// fmt calls Format, not GoString, when both exist. GoString stays for callers
// that invoke it directly.
//
// The result matches String, including "<nil>" for a nil receiver.
func (s *Sandbox) GoString() string {
	return s.String()
}

// Format implements fmt.Formatter so every verb on *Sandbox redacts the HMAC
// secret. %s and %q otherwise walk unexported fields, ignore String on those
// fields, and print both AuthConfig.Secret and a cmd.Env entry in the clear.
//
// f is the destination fmt provides. verb is ignored: every verb writes the
// same redacted summary as String.
func (s *Sandbox) Format(f fmt.State, verb rune) {
	// verb is part of the Formatter signature. It is unused on purpose.
	_ = verb
	// The blank identifier discards the short-write count.
	_, _ = f.Write([]byte(s.String()))
}

// childEnv builds the sanitized environment passed to the dpm child,
// appending the single auth-secret variable when this sandbox has one.
// The result is for exec only. launch wipes it after Start so it is not
// stored on exec.Cmd.
func (s *Sandbox) childEnv() []string {
	// env is the allowlisted parent and Config.Env set, before the auth key.
	env := buildEnv(os.Environ(), append(slices.Clip(s.cfg.Env), s.cfg.testEnv...))
	if s.authEnvKey == "" || s.authSecret == nil {
		return env
	}
	// sec is the HMAC key held off the struct. Empty means do not inject.
	sec := s.authSecret()
	if len(sec) == 0 {
		return env
	}
	return append(env, s.authEnvKey+"="+string(sec))
}

// wipeEnv clears entries in place so the launcher goroutine does not keep
// the auth secret after the child process has its own copy.
//
// env is the slice passed to exec.Cmd for Start. It may be nil.
func wipeEnv(env []string) {
	for i := range env {
		env[i] = ""
	}
}

// buildEnv keeps envAllow from parent, applies extra, then forces
// DPM_AUTO_INSTALL=false, CANTON_AUTOMATIC_PROTOCOL_VERSION=1 and the
// J4S flag in JAVA_TOOL_OPTIONS.
func buildEnv(parent, extra []string) []string {
	m := map[string]string{}
	var order []string
	set := func(k, v string) {
		if _, ok := m[k]; !ok {
			order = append(order, k)
		}
		m[k] = v
	}
	for _, kv := range parent {
		if k, v, ok := strings.Cut(kv, "="); ok && envAllow[k] {
			set(k, v)
		}
	}
	for _, kv := range extra {
		k, v, _ := strings.Cut(kv, "=")
		set(k, v)
	}
	set("DPM_AUTO_INSTALL", "false")
	set("CANTON_AUTOMATIC_PROTOCOL_VERSION", "1")
	set("JAVA_TOOL_OPTIONS", withJ4S(m["JAVA_TOOL_OPTIONS"]))
	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+m[k])
	}
	return out
}

// withJ4S appends J4SFlag unless the last UseBASE64Intrinsics option
// already disables it; a later +UseBASE64Intrinsics would win.
func withJ4S(opts string) string {
	switch {
	case lastJ4SIsOff(opts):
		return opts
	case strings.TrimSpace(opts) == "":
		return J4SFlag
	}
	return opts + " " + J4SFlag
}

func lastJ4SIsOff(opts string) bool {
	off := false
	for _, f := range strings.Fields(opts) {
		switch f {
		case J4SFlag:
			off = true
		case "-XX:+UseBASE64Intrinsics":
			off = false
		}
	}
	return off
}
