// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// TestRunTestInterrupt checks that SIGINT during the build cancels the
// build's context (signal.NotifyContext) instead of killing cdx, and
// that the run stops there with exit 2.
func TestRunTestInterrupt(t *testing.T) {
	f := newFixture(t, nil, "", "pass")
	f.p.build = func(ctx context.Context, _ lifecycle.Config) error {
		if err := syscall.Kill(syscall.Getpid(), syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			t.Error("SIGINT did not cancel the build context")
			return nil
		}
	}
	if code := f.run(); code != 2 || f.log != nil {
		t.Errorf("code %d, log %v; want 2 and no boot", code, f.log)
	}
}

// TestRunTestStartErrorErrDot checks a build that fails with the
// *exec.Error os/exec returns for a bare dpm name found only through a
// relative PATH entry (exec.ErrDot). lifecycle.Build never passes a
// bare name, so the error is injected; the line is could-not-start with
// the relative-PATH wording and no next-step sentence, exit 2.
func TestRunTestStartErrorErrDot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dpm"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	startErr := bareDPMError(t, dir)
	var xe *exec.Error
	if !errors.As(startErr, &xe) || !errors.Is(startErr, exec.ErrDot) {
		t.Fatalf("want an *exec.Error that is exec.ErrDot, got %v", startErr)
	}
	f := newFixture(t, nil, "", "pass")
	f.p.build = func(context.Context, lifecycle.Config) error {
		return fmt.Errorf("%w: %w", lifecycle.ErrBuild, startErr)
	}
	if code := f.run(); code != 2 || f.log != nil {
		t.Errorf("code %d, log %v; want 2 and no boot\n%s", code, f.log, f.stderr.String())
	}
	f.golden("test-build-exec-error")
}

// bareDPMError returns the error exec.Command gives for the bare name
// "dpm" when the only PATH entry is the relative ".", where an
// executable dpm sits in dir. It restores the directory and PATH, so
// the testdata path still resolves for the caller.
func bareDPMError(t *testing.T, dir string) error {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	t.Cleanup(func() { _ = os.Chdir(wd); _ = os.Setenv("PATH", path) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Setenv("PATH", "."); err != nil {
		t.Fatal(err)
	}
	startErr := exec.Command("dpm", "build").Err
	_ = os.Chdir(wd)
	_ = os.Setenv("PATH", path)
	return startErr
}

// TestRunTestBuildExit checks the build exit codes and lines with the
// real lifecycle.Build and a script for dpm: a non-zero exit is the
// user's Daml failing to compile (4) and damlc's output is shown
// unchanged; a death by signal is 2. A dpm that started and was killed
// at the deadline or by SIGINT is 2 with the stopped or canceled line
// and its output, never the did-not-start line; a deadline that passed
// before dpm could start is 2 with the did-not-start line. A cancelled
// build is 2 even when the error still holds a non-zero ExitError,
// because the context is checked first; a start failure is 2
// (test-build-fails).
func TestRunTestBuildExit(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		code         int
		timeout      time.Duration
		sigint       bool
	}{
		{"test-build-compile-fails", "echo 'Main.daml:3:1: error: parse error' >&2\necho second line\nexit 3\n", 4, 0, false},
		{"test-build-signal", "kill -9 $$\n", 2, 0, false},
		{"test-build-deadline-killed", "echo started >&2\nsleep 5\nexit 0\n", 2, 200 * time.Millisecond, false},
		{"test-build-canceled-started", "echo started >&2\nsleep 5\nexit 0\n", 2, 0, true},
		{"test-build-never-started", "echo started >&2\n", 2, -time.Second, false},
	} {
		f := newFixture(t, nil, "", "pass")
		if tc.timeout != 0 {
			f.p.buildTimeout = tc.timeout
		}
		if err := os.WriteFile(f.p.dpm.getenv("CDX_DPM"), []byte("#!/bin/sh\n"+tc.script), 0o700); err != nil {
			t.Fatal(err)
		}
		f.p.build = lifecycle.Build
		if tc.sigint {
			f.p.build = func(ctx context.Context, cfg lifecycle.Config) error {
				time.AfterFunc(300*time.Millisecond, func() { _ = syscall.Kill(syscall.Getpid(), syscall.SIGINT) })
				return lifecycle.Build(ctx, cfg)
			}
		}
		if code := f.runMaybeBounded(); code != tc.code || f.log != nil {
			t.Errorf("%s: code %d, log %v; want %d and no boot", tc.name, code, f.log, tc.code)
		}
		if tc.timeout >= 0 && strings.Contains(f.stderr.String(), "did not start") {
			t.Errorf("%s: dpm started, but the did-not-start line was printed:\n%s", tc.name, f.stderr.String())
		}
		f.golden(tc.name)
	}
	f := newFixture(t, nil, "", "pass")
	exit3 := exec.Command("sh", "-c", "exit 3").Run()
	f.p.buildTimeout = time.Millisecond
	f.p.build = func(ctx context.Context, _ lifecycle.Config) error {
		<-ctx.Done()
		return fmt.Errorf("%w: %w", lifecycle.ErrBuild, exit3)
	}
	if code := f.runMaybeBounded(); code != 2 || f.log != nil {
		t.Errorf("cancelled build: code %d, log %v; want 2", code, f.log)
	}
	f.golden("test-build-canceled")
}

// TestRunTestSandboxCancel checks that SIGINT during the sandbox body
// cancels the context the body was given (boot must get the signal
// context, not context.Background) and that the run exits 2.
func TestRunTestSandboxCancel(t *testing.T) {
	f := newFixture(t, nil, "", "pass")
	f.p.run = func(ctx context.Context, _ runner.Ledger, _ runner.Scenario, _ runner.Deps) (*runner.Report, error) {
		_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			t.Error("SIGINT did not cancel the sandbox body's context")
			return nil, nil
		}
	}
	if code := f.run(); code != 2 {
		t.Errorf("code %d, want 2", code)
	}
}

// TestRunTestProjectErrors checks the two exit codes of the project
// step: a daml.yaml that cannot be looked for is 2 (an unreadable
// directory), and a scenario reached through two symbolic links, whose
// target has no daml.yaml above it, is 4 with the symlink text naming
// the outer link (the one nearest the root).
func TestRunTestProjectErrors(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	f := newFixture(t, nil, "", "pass")
	locked := filepath.Join(f.proj, "s")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(locked, 0o700); err != nil {
			t.Error(err)
		}
	})
	if code := runTest(context.Background(), f.p, filepath.Join(locked, "x.scenario.yaml"), &f.stderr); code != 2 {
		t.Errorf("unreadable directory: code %d, want 2", code)
	}
	f.golden("test-project-check")
	g := newFixture(t, nil, "", "pass")
	writeFile(t, filepath.Join(g.root, "real", "p", "s", "x.scenario.yaml"))
	// Two links: l1 (outer) points at mid, and mid/l2 (inner) at real/p.
	if err := os.MkdirAll(filepath.Join(g.root, "mid"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(g.root, "real", "p"), filepath.Join(g.root, "mid", "l2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(g.root, "mid"), filepath.Join(g.root, "l1")); err != nil {
		t.Fatal(err)
	}
	if code := runTest(context.Background(), g.p, filepath.Join(g.root, "l1", "l2", "s", "x.scenario.yaml"), &g.stderr); code != 4 {
		t.Errorf("symlinked scenario: code %d, want 4", code)
	}
	g.golden("test-symlink-hint")
}
