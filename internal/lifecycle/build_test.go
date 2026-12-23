// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeDPM writes an executable shell script named dpm that runs script,
// and returns a Config that points at it with a fresh project
// directory. The script runs with that directory as its working
// directory, so "rec" in the script lands in cfg.Dir.
func fakeDPM(t *testing.T, script string) Config {
	t.Helper()
	// bin holds the script; dir is the project directory handed to Build.
	bin, dir := t.TempDir(), t.TempDir()
	dpm := filepath.Join(bin, "dpm")
	if err := os.WriteFile(dpm, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return Config{DPM: dpm, Dir: dir}
}

// TestBuildRunsInDirWithCleanEnv checks Build runs exactly "dpm build"
// in cfg.Dir, forces DPM_AUTO_INSTALL=false over the caller's value,
// keeps PATH, hides a token and a loader override, and sets
// JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics even when the parent
// has a different value.
func TestBuildRunsInDirWithCleanEnv(t *testing.T) {
	t.Setenv("CDX_TEST_TOKEN", "hunter2")
	t.Setenv("LD_PRELOAD", "evil.so")
	t.Setenv("JAVA_TOOL_OPTIONS", "-Xmx1k")
	t.Setenv("DPM_AUTO_INSTALL", "true")
	cfg := fakeDPM(t, `{ echo "args=$*"; echo "pwd=$(pwd -P)"; echo "auto=$DPM_AUTO_INSTALL"
echo "token=${CDX_TEST_TOKEN-unset}"; echo "ld=${LD_PRELOAD-unset}"; echo "jto=${JAVA_TOOL_OPTIONS-unset}"; echo "path=${PATH:+set}"; } > rec
`)
	if err := Build(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	rec, err := os.ReadFile(filepath.Join(cfg.Dir, "rec"))
	if err != nil {
		t.Fatal(err)
	}
	// want is the child's report of the calling directory, symlinks resolved.
	want, _ := filepath.EvalSymlinks(cfg.Dir)
	for _, line := range []string{"args=build", "pwd=" + want, "auto=false", "token=unset", "ld=unset", "jto=-XX:-UseBASE64Intrinsics", "path=set"} {
		if !strings.Contains(string(rec), line+"\n") {
			t.Errorf("child report lacks %q:\n%s", line, rec)
		}
	}
}

// TestBuildFailureCarriesCappedSanitizedTail checks a failing build
// returns ErrBuild with the exit status and only the tail of a large
// output, with terminal escapes removed.
func TestBuildFailureCarriesCappedSanitizedTail(t *testing.T) {
	cfg := fakeDPM(t, `echo HEAD-MARKER
i=0; while [ $i -lt 5000 ]; do echo "filler line $i xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"; i=$((i+1)); done
printf 'esc\033[31mRED\033[0m\n'
echo TAIL-MARKER
exit 3
`)
	err := Build(context.Background(), cfg)
	if !errors.Is(err, ErrBuild) {
		t.Fatalf("err=%v, want ErrBuild", err)
	}
	// msg is the whole error text a caller would print.
	msg := err.Error()
	for _, want := range []string{"exit status 3", "TAIL-MARKER", "filler line 4999", "escRED"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error lacks %q", want)
		}
	}
	for _, bad := range []string{"HEAD-MARKER", "filler line 100 ", "\x1b"} {
		if strings.Contains(msg, bad) {
			t.Errorf("error holds %q; want it capped or sanitized", bad)
		}
	}
	if len(msg) > 8<<10 {
		t.Errorf("error is %d bytes; the tail must stay small", len(msg))
	}
}

// TestTailBufKeepsOnlyTheLastBytes checks the capture buffer never
// holds more than its cap and keeps the newest bytes.
func TestTailBufKeepsOnlyTheLastBytes(t *testing.T) {
	// b caps at 10 bytes; three writes total 24.
	b := &tailBuf{max: 10}
	for _, s := range []string{"aaaaaaaa", "bbbbbbbb", "cccccccc"} {
		if n, err := b.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if string(b.b) != "bbcccccccc" {
		t.Fatalf("kept %q, want the last 10 bytes", b.b)
	}
	// one write 10x the cap must not be stored whole, even briefly.
	big := &tailBuf{max: 10}
	if _, _ = big.Write(make([]byte, 100)); len(big.b) != 10 || cap(big.b) >= 20 {
		t.Fatalf("oversized write: len=%d cap=%d, want len 10, cap < 20", len(big.b), cap(big.b))
	}
}

// TestBuildTimeoutKillsDpm checks a context deadline stops a hung dpm
// promptly and the error wraps both ErrBuild and the deadline error.
func TestBuildTimeoutKillsDpm(t *testing.T) {
	cfg := fakeDPM(t, "exec sleep 30\n")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := Build(ctx, cfg)
	if !errors.Is(err, ErrBuild) || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
		t.Fatalf("err=%v after %v, want ErrBuild+DeadlineExceeded well under 30s", err, time.Since(start))
	}
}

// TestBuildDeadlineWrapsExitError checks that when the deadline kills
// a dpm that did start, the error wraps ErrBuild, the deadline error
// and the *exec.ExitError, and the printed text is unchanged.
func TestBuildDeadlineWrapsExitError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := Build(ctx, fakeDPM(t, "echo started >&2\nsleep 5\nexit 0\n"))
	var ee *exec.ExitError
	if !errors.Is(err, ErrBuild) || !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &ee) {
		t.Fatalf("err %v: want ErrBuild, DeadlineExceeded and an ExitError", err)
	}
	if want := "lifecycle: dpm build failed: context deadline exceeded: signal: killed\n---- dpm build output (tail) ----\nstarted"; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("text %q, want prefix %q", err.Error(), want)
	}
}

// TestBuildRejectsBadConfigBeforeRunning checks a Config that fails
// the hygiene rules returns ErrConfig and never starts dpm.
func TestBuildRejectsBadConfigBeforeRunning(t *testing.T) {
	// marker is created by the script only if it runs.
	marker := filepath.Join(t.TempDir(), "ran")
	good := fakeDPM(t, fmt.Sprintf("touch %q\n", marker))
	// rows maps a label to a Config that must be refused.
	rows := map[string]Config{
		"relative dpm": {DPM: "dpm", Dir: good.Dir},
		"empty dir":    {DPM: good.DPM},
		"missing dir":  {DPM: good.DPM, Dir: filepath.Join(good.Dir, "none")},
	}
	for name, cfg := range rows {
		if err := Build(context.Background(), cfg); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: err=%v, want ErrConfig", name, err)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("dpm ran for a refused Config")
	}
}

// TestBuildEnvEqualsToolEnv checks that the environment dpm build
// receives is exactly ToolEnv of the parent, so Build and every other
// caller of ToolEnv share one allowlist. The only extra entries are
// the ones the shell or os/exec add themselves: PWD (os/exec sets it to
// cfg.Dir), and SHLVL, OLDPWD and _ if the shell exports them.
func TestBuildEnvEqualsToolEnv(t *testing.T) {
	t.Setenv("CDX_TEST_TOKEN", "hunter2")
	t.Setenv("JAVA_TOOL_OPTIONS", "-Xmx1k")
	t.Setenv("_JAVA_OPTIONS", "-Xevil")
	cfg := fakeDPM(t, "env > rec\n")
	if err := Build(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	rec, err := os.ReadFile(filepath.Join(cfg.Dir, "rec"))
	if err != nil {
		t.Fatal(err)
	}
	// got is the child's environment without the shell's own entries.
	var got []string
	for _, kv := range strings.Split(strings.TrimSuffix(string(rec), "\n"), "\n") {
		if k, _, _ := strings.Cut(kv, "="); k != "PWD" && k != "SHLVL" && k != "OLDPWD" && k != "_" {
			got = append(got, kv)
		}
	}
	want := ToolEnv(os.Environ())
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("Build env differs from ToolEnv:\n got %q\nwant %q", got, want)
	}
}

// TestBuildChildEnvExactSlice checks the whole environment slice
// buildChildEnv builds from a hostile parent: only allowlisted keys
// are copied, in parent order, then exactly one DPM_AUTO_INSTALL=false
// and exactly one JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics are
// appended. Comparing the full slice catches a second JAVA_TOOL_OPTIONS
// entry, the parent's value copied alongside ours, and _JAVA_OPTIONS or
// JDK_JAVA_OPTIONS slipping through the allowlist.
func TestBuildChildEnvExactSlice(t *testing.T) {
	parent := []string{"PATH=/bin", "JAVA_TOOL_OPTIONS=-Xmx1k", "_JAVA_OPTIONS=-Xevil", "JDK_JAVA_OPTIONS=-Xbad",
		"CDX_TEST_TOKEN=hunter2", "DPM_AUTO_INSTALL=true", "HOME=/h", "LD_PRELOAD=evil.so", "noequals"}
	want := []string{"PATH=/bin", "HOME=/h", "DPM_AUTO_INSTALL=false", "JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics"}
	if got := buildChildEnv(parent); !slices.Equal(got, want) {
		t.Errorf("buildChildEnv:\n got %q\nwant %q", got, want)
	}
	if got := ToolEnv(parent); !slices.Equal(got, want) {
		t.Errorf("ToolEnv:\n got %q\nwant %q", got, want)
	}
}

// TestBuildExitErrorIsReachable checks that a failed dpm build wraps
// both ErrBuild and the *exec.ExitError, so a caller can tell a
// non-zero exit (with its code) from a start failure, and that the
// printed text keeps its cause and output tail.
func TestBuildExitErrorIsReachable(t *testing.T) {
	err := Build(context.Background(), fakeDPM(t, "echo compile error >&2\nexit 3\n"))
	var ee *exec.ExitError
	if !errors.Is(err, ErrBuild) || !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("err %v: want ErrBuild and an ExitError with code 3", err)
	}
	if want := "lifecycle: dpm build failed: exit status 3\n---- dpm build output (tail) ----\ncompile error"; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("text %q, want prefix %q", err.Error(), want)
	}
	if err := Build(context.Background(), Config{DPM: "/nonexistent/dpm", Dir: t.TempDir()}); errors.As(err, &ee) {
		t.Errorf("start failure %v must not be an ExitError", err)
	}
}
