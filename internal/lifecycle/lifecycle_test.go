// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/backend/sandbox"
)

// fakeHandle is a Fake (test double) for a started sandbox. It counts
// Stop calls and returns configured errors, so no dpm is needed.
type fakeHandle struct {
	// ports is what the fake reports as the bound block.
	ports sandbox.Ports
	// loopErr and stopErr are returned by CheckLoopback and Stop.
	loopErr, stopErr error
	// stops counts Stop calls; Run must make exactly one.
	stops int
	// exited is what Exited returns; a test closes it to play a sandbox
	// that died. Nil (never closes) means the sandbox stays up.
	exited chan struct{}
}

// Ports returns the configured block.
func (h *fakeHandle) Ports() sandbox.Ports { return h.ports }

// CheckLoopback returns the configured loopback error.
func (h *fakeHandle) CheckLoopback() error { return h.loopErr }

// Exited returns the channel a test closes to simulate sandbox death.
func (h *fakeHandle) Exited() <-chan struct{} { return h.exited }

// Stop counts the call and returns the configured stop error.
func (h *fakeHandle) Stop() error { h.stops++; return h.stopErr }

// fakeStart is a start seam that records every request and returns h,
// or startErr when set.
type fakeStart struct {
	// h is the handle returned on success.
	h *fakeHandle
	// startErr, when set, is returned instead of a handle.
	startErr error
	// reqs holds every request the fake saw, in order.
	reqs []startReq
	// cancelClosesExited makes the fake behave like sandbox.Start, which
	// stops the sandbox (so Exited closes) when the start context ends.
	cancelClosesExited bool
}

// start records r and returns the configured handle or error.
func (f *fakeStart) start(ctx context.Context, r startReq) (handle, error) {
	f.reqs = append(f.reqs, r)
	if f.startErr != nil {
		return nil, f.startErr
	}
	if f.cancelClosesExited {
		context.AfterFunc(ctx, func() { close(f.h.exited) })
	}
	return f.h, nil
}

// setup returns a valid Config (an executable temp "dpm" and a real
// project directory) and a fakeStart whose handle reports the JSON
// port of a local fake ledger that answers ledger-end with offset 7.
func setup(t *testing.T) (Config, *fakeStart) {
	t.Helper()
	// srv is the fake JSON Ledger API; its port plays the sandbox's.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"offset":7}`))
	}))
	t.Cleanup(srv.Close)
	// dir holds the executable stand-in for dpm.
	dir := t.TempDir()
	dpm := filepath.Join(dir, "dpm")
	if err := os.WriteFile(dpm, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Config{DPM: dpm, Dir: dir}, &fakeStart{h: &fakeHandle{ports: sandbox.Ports{JSON: srv.Listener.Addr().(*net.TCPAddr).Port}}}
}

// TestRunSuccess checks one boot, a client aimed at the port the
// sandbox reported, and exactly one Stop.
func TestRunSuccess(t *testing.T) {
	cfg, fs := setup(t)
	// calls counts body invocations; end is the ledger-end seen.
	calls, end := 0, int64(0)
	err := run(context.Background(), cfg, func(ctx context.Context, env *Env) (err error) {
		calls++
		end, err = env.Ledger.LedgerEnd(ctx)
		return err
	}, fs.start)
	if err != nil || calls != 1 || end != 7 || len(fs.reqs) != 1 || fs.h.stops != 1 {
		t.Fatalf("err=%v calls=%d end=%d starts=%d stops=%d", err, calls, end, len(fs.reqs), fs.h.stops)
	}
}

// TestRunStopsOnBodyErrorAndJoinsStopError checks Stop runs when the
// body fails and that both errors survive errors.Is.
func TestRunStopsOnBodyErrorAndJoinsStopError(t *testing.T) {
	cfg, fs := setup(t)
	// errBody and errStop are the two distinct failures.
	errBody, errStop := errors.New("body"), errors.New("stop")
	fs.h.stopErr = errStop
	err := run(context.Background(), cfg, func(context.Context, *Env) error { return errBody }, fs.start)
	if !errors.Is(err, errBody) || !errors.Is(err, errStop) || fs.h.stops != 1 {
		t.Fatalf("err=%v stops=%d, want both errors and one stop", err, fs.h.stops)
	}
}

// TestRunReturnsStopErrorOnSuccess checks a Stop failure is not lost
// when the body succeeds.
func TestRunReturnsStopErrorOnSuccess(t *testing.T) {
	cfg, fs := setup(t)
	errStop := errors.New("stop")
	fs.h.stopErr = errStop
	if err := run(context.Background(), cfg, func(context.Context, *Env) error { return nil }, fs.start); !errors.Is(err, errStop) {
		t.Fatalf("err=%v, want the stop error", err)
	}
}

// TestRunStopsOnPanic checks a panicking body still gets Stop and
// that the same panic value reaches the caller.
func TestRunStopsOnPanic(t *testing.T) {
	cfg, fs := setup(t)
	defer func() {
		if r := recover(); r != "boom" || fs.h.stops != 1 {
			t.Fatalf("recovered=%v stops=%d, want boom and one stop", r, fs.h.stops)
		}
	}()
	_ = run(context.Background(), cfg, func(context.Context, *Env) error { panic("boom") }, fs.start)
	t.Fatal("run returned after a panic")
}

// TestRunStartFailureRunsNoBody checks a start error wraps its cause,
// runs no body, and has nothing to stop.
func TestRunStartFailureRunsNoBody(t *testing.T) {
	cfg, fs := setup(t)
	errStart := errors.New("start")
	fs.startErr = errStart
	ran := false
	err := run(context.Background(), cfg, func(context.Context, *Env) error { ran = true; return nil }, fs.start)
	if !errors.Is(err, errStart) || ran || fs.h.stops != 0 {
		t.Fatalf("err=%v ran=%v stops=%d", err, ran, fs.h.stops)
	}
}

// TestRunLoopbackFailureStopsAndSkipsBody checks a non-loopback bind
// stops the sandbox and never reaches the body.
func TestRunLoopbackFailureStopsAndSkipsBody(t *testing.T) {
	cfg, fs := setup(t)
	errLoop := errors.New("not loopback")
	fs.h.loopErr = errLoop
	ran := false
	err := run(context.Background(), cfg, func(context.Context, *Env) error { ran = true; return nil }, fs.start)
	if !errors.Is(err, errLoop) || ran || fs.h.stops != 1 {
		t.Fatalf("err=%v ran=%v stops=%d", err, ran, fs.h.stops)
	}
}

// TestRunPortBlocks checks the requested block is aligned, inside
// [21000, 29000), and that NextPorts gives a different, disjoint block.
func TestRunPortBlocks(t *testing.T) {
	cfg, fs := setup(t)
	_ = run(context.Background(), cfg, func(context.Context, *Env) error { return nil }, fs.start)
	// r is the single request; first is its block.
	r := fs.reqs[0]
	first := r.Ports
	if first.Ledger < 21000 || first.Ledger >= 29000 || first.Ledger%10 != 0 {
		t.Fatalf("first block %+v not aligned in [21000,29000)", first)
	}
	// second is the retry block, which must not overlap the first.
	second, err := r.Next()
	if err != nil || second.Overlaps(first) {
		t.Fatalf("retry block %+v err=%v overlaps first %+v", second, err, first)
	}
}

// TestRunRejectsBadConfig checks each unsafe Config is refused with
// ErrConfig before any start.
func TestRunRejectsBadConfig(t *testing.T) {
	cfg, fs := setup(t)
	// plain is a non-executable regular file; gw is group-writable.
	plain, gw := filepath.Join(cfg.Dir, "plain"), filepath.Join(cfg.Dir, "gw")
	for p, m := range map[string]os.FileMode{plain: 0o644, gw: 0o775} {
		if err := os.WriteFile(p, nil, m); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, m); err != nil {
			t.Fatal(err)
		}
	}
	// rel names the real dpm relatively, so only the absolute-path rule can refuse it.
	wd, _ := os.Getwd()
	rel, err := filepath.Rel(wd, cfg.DPM)
	if err != nil {
		t.Fatal(err)
	}
	// rows maps a label to the mutated Config.
	rows := map[string]Config{
		"empty dpm": {Dir: cfg.Dir}, "relative dpm": {DPM: rel, Dir: cfg.Dir},
		"missing dpm":   {DPM: filepath.Join(cfg.Dir, "none"), Dir: cfg.Dir},
		"directory dpm": {DPM: cfg.Dir, Dir: cfg.Dir}, "not executable": {DPM: plain, Dir: cfg.Dir},
		"group writable": {DPM: gw, Dir: cfg.Dir}, "empty dir": {DPM: cfg.DPM},
		"dir is a file": {DPM: cfg.DPM, Dir: cfg.DPM},
	}
	for name, c := range rows {
		if err := run(context.Background(), c, func(context.Context, *Env) error { return nil }, fs.start); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: err=%v, want ErrConfig", name, err)
		}
	}
	if len(fs.reqs) != 0 {
		t.Fatalf("start called %d times for bad configs", len(fs.reqs))
	}
}

// fakeAlloc is a Fake (test double) Allocator that returns its blocks
// in order, then err; it records how many times it was called.
type fakeAlloc struct {
	// blocks are handed out first to last.
	blocks []sandbox.Ports
	// err is returned once blocks run out, or at once when blocks is empty.
	err error
	// calls counts Next calls.
	calls int
}

// Next returns the next configured block, or err when none is left.
func (f *fakeAlloc) Next() (sandbox.Ports, error) {
	f.calls++
	if len(f.blocks) == 0 {
		return sandbox.Ports{}, f.err
	}
	p := f.blocks[0]
	f.blocks = f.blocks[1:]
	return p, nil
}

// TestRunUsesInjectedAllocator checks Run boots on the injected
// allocator's first block and offers its second block as the retry.
func TestRunUsesInjectedAllocator(t *testing.T) {
	cfg, fs := setup(t)
	// a and b are the first and retry blocks the fake hands out.
	a, _ := sandbox.BlockAt(30000)
	b, _ := sandbox.BlockAt(30010)
	cfg.Alloc = &fakeAlloc{blocks: []sandbox.Ports{a, b}}
	if err := run(context.Background(), cfg, func(context.Context, *Env) error { return nil }, fs.start); err != nil {
		t.Fatal(err)
	}
	// retry is what the sandbox would get on a busy port.
	retry, err := fs.reqs[0].Next()
	if fs.reqs[0].Ports != a || err != nil || retry != b {
		t.Fatalf("first=%+v retry=%+v err=%v, want %+v then %+v", fs.reqs[0].Ports, retry, err, a, b)
	}
}

// TestRunAllocatorFailureStartsNothing checks an allocator error is
// wrapped, nothing is started, and the body never runs.
func TestRunAllocatorFailureStartsNothing(t *testing.T) {
	cfg, fs := setup(t)
	errAlloc := errors.New("no ports")
	cfg.Alloc = &fakeAlloc{err: errAlloc}
	ran := false
	err := run(context.Background(), cfg, func(context.Context, *Env) error { ran = true; return nil }, fs.start)
	if !errors.Is(err, errAlloc) || ran || len(fs.reqs) != 0 {
		t.Fatalf("err=%v ran=%v starts=%d", err, ran, len(fs.reqs))
	}
}

// TestRingAllocRangeEdges sweeps every drawn block index with a fixed
// draw function. The first block is 21000+10k, the retry is the next
// block, and the last block's retry (28990) wraps to 21000. Both
// blocks lie inside [21000, 29000) and never overlap.
func TestRingAllocRangeEdges(t *testing.T) {
	for k := 0; k < 800; k++ {
		a := newRingAlloc(func(n int) int {
			if n != 800 {
				t.Errorf("draw asked for %d choices, want 800", n)
			}
			return k
		})
		first, err1 := a.Next()
		second, err2 := a.Next()
		if err1 != nil || err2 != nil || first.Ledger != 21000+10*k || second.Ledger != 21000+10*((k+1)%800) ||
			first.JSON >= 29000 || second.JSON >= 29000 || first.Overlaps(second) {
			t.Fatalf("index %d: got %+v then %+v (%v, %v)", k, first, second, err1, err2)
		}
	}
}

// TestRunCancelsBodyWhenSandboxExits checks that a sandbox dying
// mid-body cancels the body's context, that Run returns
// ErrSandboxExited alongside the body's own error, and that Stop still
// runs exactly once.
func TestRunCancelsBodyWhenSandboxExits(t *testing.T) {
	cfg, fs := setup(t)
	fs.h.exited = make(chan struct{})
	// started tells the test the body is running; seen records that the
	// body observed cancellation and why.
	started, seen := make(chan struct{}), error(nil)
	go func() { <-started; close(fs.h.exited) }()
	err := run(context.Background(), cfg, func(ctx context.Context, _ *Env) error {
		close(started)
		select {
		case <-ctx.Done():
			seen = context.Cause(ctx)
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return errors.New("body was not canceled")
		}
	}, fs.start)
	if !errors.Is(err, ErrSandboxExited) || !errors.Is(err, context.Canceled) || !errors.Is(seen, ErrSandboxExited) || fs.h.stops != 1 {
		t.Fatalf("err=%v cause=%v stops=%d, want ErrSandboxExited, Canceled and one stop", err, seen, fs.h.stops)
	}
}

// TestRunCallerCancelIsNotSandboxExit checks that canceling the
// caller's context never reports a dead sandbox. With seenFirst false
// the fake closes Exited on cancel, as sandbox.Start does. With
// seenFirst true the test forces the losing interleaving of that
// race: the watcher sees Exited and cancels the body with
// ErrSandboxExited, and only then does the caller cancel.
func TestRunCallerCancelIsNotSandboxExit(t *testing.T) {
	for _, seenFirst := range []bool{false, true} {
		cfg, fs := setup(t)
		fs.h.exited, fs.cancelClosesExited = make(chan struct{}), !seenFirst
		ctx, cancel := context.WithCancel(context.Background())
		err := run(ctx, cfg, func(bctx context.Context, _ *Env) error {
			if seenFirst {
				close(fs.h.exited)
				<-bctx.Done()
			}
			cancel()
			<-fs.h.exited
			return bctx.Err()
		}, fs.start)
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrSandboxExited) || fs.h.stops != 1 {
			t.Errorf("seenFirst=%v: err=%v stops=%d, want plain Canceled and one stop", seenFirst, err, fs.h.stops)
		}
	}
}

// TestRunSuccessWithLiveSandboxHasNoExitError checks a body that
// returns normally while the sandbox is still up gets no exit error,
// and that the watcher does not outlive Run.
func TestRunSuccessWithLiveSandboxHasNoExitError(t *testing.T) {
	cfg, fs := setup(t)
	fs.h.exited = make(chan struct{})
	if err := run(context.Background(), cfg, func(context.Context, *Env) error { return nil }, fs.start); err != nil {
		t.Fatalf("err=%v, want nil", err)
	}
}
