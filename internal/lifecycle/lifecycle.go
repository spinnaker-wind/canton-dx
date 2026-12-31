// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package lifecycle boots a throw-away Canton sandbox, hands a ledger
// client for it to a caller-supplied body, and stops it on return,
// error and panic, but not on SIGKILL or os.Exit. The caller must
// cancel via signal.NotifyContext; see Run for detail.
//
// Run boots dpm sandbox on loopback ports chosen from a random block,
// verifies the process group listens only on loopback, builds a JSON
// Ledger API client from the port the sandbox reports, runs the body,
// and stops the sandbox even when the body fails or panics. The
// sandbox is started without authentication. Run never reads or writes
// DAR paths and never runs dpm build; the caller names the project
// directory and does its own uploads. Build runs dpm build separately,
// before the sandbox is booted.
//
// Booting is Linux-only (it kills the sandbox's process group). Config
// is validated first: a bad Config returns ErrConfig on any OS, and a
// valid Config on a non-Linux system returns ErrUnsupportedOS.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/backend/sandbox"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
)

const (
	// portLow and portSpan bound the random block base: the base is
	// portLow + k*portStride for k in [0, portSpan/portStride).
	portLow, portSpan = 21000, 8000
	// portStride is the distance between blocks; it is a multiple of
	// sandbox.BlockSize, so blocks cannot overlap.
	portStride = 10
	// blockCount is how many aligned blocks fit in the range.
	blockCount = portSpan / portStride
)

var (
	// ErrConfig: the Config failed a hygiene check; nothing was started.
	ErrConfig = errors.New("lifecycle: invalid config")
	// ErrUnsupportedOS: sandbox boot is implemented for Linux only.
	ErrUnsupportedOS = errors.New("lifecycle: sandbox boot is supported on Linux only")
	// ErrSandboxExited: the sandbox process exited while the body was
	// still running; Run canceled the body's context. Run does not
	// report it when the caller's own context is done: canceling that
	// context also stops the sandbox, so the exit is the caller's doing.
	ErrSandboxExited = errors.New("lifecycle: sandbox exited while the body was running")
	// ErrLoopbackViolation: the loopback-only check made immediately
	// before the sandbox was stopped (ADR 0007) found a socket that was
	// not loopback. The Linux start code adds it to the Stop error; a
	// caller finds it with errors.Is inside a *TeardownError.
	ErrLoopbackViolation = errors.New("lifecycle: sandbox teardown found a non-loopback socket")
)

// TeardownError is the error Run joins into its result when the
// sandbox's Stop fails. It marks the failure as one of teardown, so a
// caller can tell it apart from a body error, which the same joined
// result may also hold: errors.As(err, &te) finds it, and Err is the
// error Stop returned (errors.Is still reaches the causes inside it,
// such as ErrLoopbackViolation). Run's result holds at most one.
type TeardownError struct {
	// Err is what the sandbox's Stop returned. It is never nil.
	Err error
}

// Error prefixes the Stop error with "lifecycle: teardown".
func (e *TeardownError) Error() string { return "lifecycle: teardown: " + e.Err.Error() }

// Unwrap returns the Stop error.
func (e *TeardownError) Unwrap() error { return e.Err }

// Config says what to boot or build. DPM and Dir are checked before
// any process starts, by both Run and Build.
type Config struct {
	// DPM is the absolute path of the dpm executable. It must be a
	// regular file, executable, and not group- or world-writable. A
	// symlink is followed: the mode checked is the target's, and the
	// directories on the path are not checked. This is a hygiene check,
	// not a defense against a path changed after the check.
	DPM string
	// Dir is the project directory dpm runs in (for Build, "dpm build"
	// runs there). It must exist; neither Run nor Build looks for a
	// daml.yaml or touches DAR paths inside it.
	Dir string
	// TempDir is the parent for the sandbox's private temp directory;
	// empty means the system default.
	TempDir string
	// ParticipantCount is the number of local Canton participants to boot.
	// 0 or 1 boots the default single-participant sandbox (unchanged).
	// Values 2..4 boot one sandbox JVM with ParticipantCount-1 additional
	// participants connected to the local synchronizer.
	ParticipantCount int
	// Alloc hands out the port blocks: the first is booted and the
	// second is the single retry if a port is busy. Nil means the
	// default random block-aligned draw in [21000, 29000). Tests set it
	// to make the ports deterministic. Run does not check that the
	// blocks lie in that range or are free; the caller owns them.
	Alloc Allocator
}

// Allocator hands out port blocks, one per call. Run calls it twice at
// most: for the block to boot on and for the single retry block.
type Allocator interface {
	// Next returns the next block, which must not overlap earlier ones.
	Next() (sandbox.Ports, error)
}

// ringAlloc is the default Allocator. It starts at a drawn block of the
// range and walks to the following blocks, wrapping from the last block
// back to the first, so every block it returns lies inside the range.
// (sandbox.Allocator would run past the top of the range.)
type ringAlloc struct {
	// start is the index of the first block, in [0, blockCount).
	start int
	// handed counts the blocks returned so far.
	handed int
}

// newRingAlloc starts a ringAlloc at the block draw picks. draw(n)
// must return a number in [0, n); production passes rand.IntN, tests
// pass a fixed function.
func newRingAlloc(draw func(n int) int) *ringAlloc {
	return &ringAlloc{start: draw(blockCount)}
}

// Next returns the following block, wrapping at the top of the range.
func (a *ringAlloc) Next() (sandbox.Ports, error) {
	k := (a.start + a.handed) % blockCount
	a.handed++
	return sandbox.BlockAt(portLow + portStride*k)
}

// Env is what the body receives.
type Env struct {
	// Ledger talks to the sandbox's JSON Ledger API (no auth).
	Ledger *ledger.Client
	// Ports is the block the sandbox actually bound, which differs from
	// the first request if the sandbox retried on a busy port.
	Ports sandbox.Ports
	// ExtraLedgers holds one JSON Ledger API client per additional
	// participant when Config.ParticipantCount > 1, in participant order
	// (index 0 corresponds to scenario participant index 1). Nil in
	// single-participant mode.
	ExtraLedgers []*ledger.Client
	// ExtraPorts holds the explicit loopback ports bound by each
	// additional participant. Nil in single-participant mode.
	ExtraPorts []sandbox.ParticipantPorts
}

// handle is the part of a started sandbox that Run uses; the real
// *sandbox.Sandbox satisfies it, and unit tests substitute a fake.
type handle interface {
	// Ports reports the bound block.
	Ports() sandbox.Ports
	// CheckLoopback verifies every socket of the group is loopback.
	CheckLoopback() error
	// Stop tears the group down; it is idempotent.
	Stop() error
	// Exited is closed once the sandbox process has exited, on its own
	// or because of Stop.
	Exited() <-chan struct{}
}

// startReq is everything the start seam needs to boot one sandbox.
type startReq struct {
	// DPM, Dir and TempDir come from the validated Config.
	DPM, Dir, TempDir string
	// Ports is the first block to try.
	Ports sandbox.Ports
	// Next returns the disjoint block for one retry on a busy port.
	Next func() (sandbox.Ports, error)
	// ExtraParticipants holds the explicit 3-port blocks for additional
	// participants when Config.ParticipantCount > 1.
	ExtraParticipants []sandbox.ParticipantPorts
}

// Run boots a sandbox per cfg and calls body with a client for it. The
// result joins the body's error with any Stop error (a *TeardownError).
// A panic in body keeps unwinding after Stop. Canceling ctx also stops it.
// Stop runs on return, error and panic; it does not run if the process
// is killed (SIGKILL) or calls os.Exit. The command that calls Run must
// cancel through its context on SIGINT/SIGTERM (signal.NotifyContext)
// and must not call os.Exit before Run returns.
// If the sandbox process exits before body returns, Run cancels the
// context given to body and returns ErrSandboxExited joined with the
// body's own error; Stop still runs. Exits seen only after body has
// returned are not reported, and neither is any exit once ctx itself
// is done (cancel stops the sandbox too, so it cannot tell the two apart).
// Config is validated before the OS check: a bad Config returns
// ErrConfig on any OS, and a valid Config on a non-Linux system
// returns ErrUnsupportedOS.
func Run(ctx context.Context, cfg Config, body func(context.Context, *Env) error) error {
	return run(ctx, cfg, body, startSandbox)
}

// run is Run with the start seam injected for tests.
func run(ctx context.Context, cfg Config, body func(context.Context, *Env) error,
	start func(context.Context, startReq) (handle, error)) (err error) {
	if err := cfg.check(); err != nil {
		return err
	}
	// alloc hands out the first block and the single retry block.
	alloc := cfg.Alloc
	if alloc == nil {
		alloc = newRingAlloc(rand.IntN)
	}
	first, err := alloc.Next()
	if err != nil {
		return fmt.Errorf("lifecycle: ports: %w", err)
	}
	var extraPorts []sandbox.ParticipantPorts
	if cfg.ParticipantCount > 1 {
		extraCount := cfg.ParticipantCount - 1
		extraPorts = make([]sandbox.ParticipantPorts, 0, extraCount)
		for i := 0; i < extraCount; i++ {
			b, berr := alloc.Next()
			if berr != nil {
				return fmt.Errorf("lifecycle: extra participant %d ports: %w", i+1, berr)
			}
			extraPorts = append(extraPorts, sandbox.ParticipantPorts{Ledger: b.Ledger, Admin: b.Admin, JSON: b.JSON})
		}
	}
	h, err := start(ctx, startReq{DPM: cfg.DPM, Dir: cfg.Dir, TempDir: cfg.TempDir, Ports: first, Next: alloc.Next, ExtraParticipants: extraPorts})
	if err != nil {
		return fmt.Errorf("lifecycle: start sandbox: %w", err)
	}
	// Stop runs on return and while a panic unwinds; the panic then
	// continues with its original stack. A Stop failure is joined in as
	// a *TeardownError so the caller can tell it from a body failure.
	defer func() {
		if serr := h.Stop(); serr != nil {
			err = errors.Join(err, &TeardownError{Err: serr})
		}
	}()
	if err = h.CheckLoopback(); err != nil {
		return fmt.Errorf("lifecycle: loopback check: %w", err)
	}
	// bound is the block the sandbox reports, not the one requested.
	bound := h.Ports()
	client, err := ledger.New("http://127.0.0.1:" + strconv.Itoa(bound.JSON))
	if err != nil {
		return fmt.Errorf("lifecycle: ledger client: %w", err)
	}
	// bodyCtx is canceled with ErrSandboxExited as its cause if the
	// sandbox dies while the body runs; watched closes when the
	// watcher goroutine has finished.
	bodyCtx, cancel := context.WithCancelCause(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case <-h.Exited():
			cancel(ErrSandboxExited)
		case <-bodyCtx.Done():
		}
	}()
	// Runs before the Stop defer above (last in, first out): end the
	// watcher so it cannot see the exit that Stop itself causes.
	defer func() { cancel(nil); <-watched }()
	var extraLedgers []*ledger.Client
	if len(extraPorts) > 0 {
		extraLedgers = make([]*ledger.Client, len(extraPorts))
		for i, ep := range extraPorts {
			ec, cerr := ledger.New("http://127.0.0.1:" + strconv.Itoa(ep.JSON))
			if cerr != nil {
				return fmt.Errorf("lifecycle: extra participant %d ledger client: %w", i+1, cerr)
			}
			extraLedgers[i] = ec
		}
		if rerr := waitExtraParticipantsReady(bodyCtx, extraLedgers); rerr != nil {
			return fmt.Errorf("lifecycle: extra participants ready: %w", rerr)
		}
	}
	err = body(bodyCtx, &Env{Ledger: client, Ports: bound, ExtraLedgers: extraLedgers, ExtraPorts: extraPorts})
	if ctx.Err() == nil && errors.Is(context.Cause(bodyCtx), ErrSandboxExited) {
		err = errors.Join(err, ErrSandboxExited)
	}
	return err
}

// check applies the hygiene rules; it never starts anything.
// waitExtraParticipantsReady polls GET /v2/state/ledger-end on every
// extra participant until all respond cleanly or bodyCtx/timeout ends.
func waitExtraParticipantsReady(ctx context.Context, clients []*ledger.Client) error {
	deadline := time.NewTimer(60 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	ready := make([]bool, len(clients))
	for {
		allReady := true
		for i, cl := range clients {
			if ready[i] {
				continue
			}
			probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, err := cl.LedgerEnd(probeCtx)
			cancel()
			if err == nil {
				ready[i] = true
			} else {
				allReady = false
			}
		}
		if allReady {
			return nil
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for %d extra participant(s) JSON Ledger API", len(clients))
		case <-tick.C:
		}
	}
}

func (c Config) check() error {
	if c.ParticipantCount < 0 || c.ParticipantCount > sandbox.MaxExtraParticipants+1 {
		return fmt.Errorf("%w: participant count %d must be 0..%d", ErrConfig, c.ParticipantCount, sandbox.MaxExtraParticipants+1)
	}
	if !filepath.IsAbs(c.DPM) {
		return fmt.Errorf("%w: dpm path %q is not absolute", ErrConfig, c.DPM)
	}
	fi, err := os.Stat(c.DPM)
	if err != nil {
		return fmt.Errorf("%w: dpm: %v", ErrConfig, err)
	}
	if m := fi.Mode(); !m.IsRegular() || m.Perm()&0o111 == 0 || m.Perm()&0o022 != 0 {
		return fmt.Errorf("%w: dpm %q must be an executable regular file that is not group/world-writable", ErrConfig, c.DPM)
	}
	if di, err := os.Stat(c.Dir); c.Dir == "" || err != nil || !di.IsDir() {
		return fmt.Errorf("%w: project dir %q is not a directory", ErrConfig, c.Dir)
	}
	return nil
}
