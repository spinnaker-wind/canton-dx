// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

const (
	// maxBuildOutput is how many bytes of dpm's combined output Build
	// keeps in memory; older bytes are dropped.
	maxBuildOutput = 64 << 10
	// buildTailLines is how many of the last output lines an error shows.
	buildTailLines = 40
	// buildWaitDelay is how long Build waits for dpm's output pipes to
	// close after it kills dpm, so a stray child holding a pipe cannot
	// stall the return.
	buildWaitDelay = 2 * time.Second
)

// ErrBuild: "dpm build" failed, timed out or could not start. The
// wrapped error holds the cause and a sanitized tail of dpm's output.
var ErrBuild = errors.New("lifecycle: dpm build failed")

// buildEnvAllow is the only part of the caller's environment dpm build
// copies. Tokens, loader overrides (LD_*) and the parent's
// JAVA_TOOL_OPTIONS, _JAVA_OPTIONS and JDK_JAVA_OPTIONS are not
// copied. Build then sets JAVA_TOOL_OPTIONS itself (see buildChildEnv).
var buildEnvAllow = map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true,
	"LANG": true, "LC_ALL": true, "TZ": true, "TMPDIR": true, "JAVA_HOME": true, "DPM_HOME": true}

// Build runs "dpm build" in cfg.Dir and returns nil when it exits 0.
// It applies the same Config hygiene checks as Run (absolute, safe dpm
// path and an existing project directory) and returns ErrConfig before
// starting anything if they fail. Only cfg.DPM and cfg.Dir are used.
//
// dpm runs with the allowlisted environment, DPM_AUTO_INSTALL=false,
// and JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics (set by Build, not
// inherited; a parent value is overridden). Callers must pass a
// deadline; Build has no internal timeout. When ctx ends, Linux
// SIGKILLs dpm's process group (so a child such as a JVM cannot
// outlive the cancel); other systems kill only the dpm process. There
// is no parent-death kill: if the process that called Build dies
// (SIGKILL or os.Exit), dpm and its children are not killed.
// os/exec also adds PWD=<cfg.Dir> to the child's environment, because
// Dir is set and the allowlisted environment has no PWD; that one
// entry is not from the allowlist and carries no secret. A
// failure returns ErrBuild with the cause (exit status, or the
// context error) and the last lines of dpm's combined output,
// sanitized and capped. Build wraps the exec error with %w on every
// path, with the context error as well when ctx ended, so errors.As
// finds the *exec.ExitError or the start error. Build never looks for
// the built DAR; callers name it.
func Build(ctx context.Context, cfg Config) error {
	if err := cfg.check(); err != nil {
		return err
	}
	// out receives stdout and stderr through one writer, so lines keep their order.
	out := &tailBuf{max: maxBuildOutput}
	cmd := exec.CommandContext(ctx, cfg.DPM, "build")
	cmd.Dir, cmd.Env = cfg.Dir, ToolEnv(os.Environ())
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = out, out, buildWaitDelay
	configureBuildCmd(cmd)
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ce := ctx.Err(); ce != nil {
		return fmt.Errorf("%w: %w: %w%s", ErrBuild, ce, err, out.tail())
	}
	return fmt.Errorf("%w: %w%s", ErrBuild, err, out.tail())
}

// ToolEnv returns the environment cdx gives dpm build and the dpm
// version probe: exactly what buildChildEnv builds from parent
// (KEY=value strings), the buildEnvAllow allowlist plus
// DPM_AUTO_INSTALL=false and JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics.
// dpm sandbox, started by Run, gets the sandbox package's own
// environment, which keeps the parent's JAVA_TOOL_OPTIONS and appends
// the flag.
func ToolEnv(parent []string) []string { return buildChildEnv(parent) }

// buildChildEnv keeps only buildEnvAllow keys from parent (KEY=value
// strings) and appends DPM_AUTO_INSTALL=false and
// JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics. Both win over any
// caller value because the caller's is never copied.
func buildChildEnv(parent []string) []string {
	// env is the child's environment, built fresh.
	env := make([]string, 0, len(buildEnvAllow)+2)
	for _, kv := range parent {
		if k, _, ok := strings.Cut(kv, "="); ok && buildEnvAllow[k] {
			env = append(env, kv)
		}
	}
	return append(env, "DPM_AUTO_INSTALL=false", "JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics")
}

// tailBuf is an io.Writer that keeps only the newest max bytes written
// to it, so a chatty build cannot use unbounded memory.
type tailBuf struct {
	// max is the most bytes kept.
	max int
	// b holds the newest bytes, at most max of them.
	b []byte
}

// Write appends p, drops the oldest bytes beyond max, and always
// reports len(p) written so dpm never sees a short write. A p longer
// than max is cut to its last max bytes first, so one write adds
// at most max bytes before the trim.
func (t *tailBuf) Write(p []byte) (int, error) {
	n := len(p)
	t.b = append(t.b, p[max(0, n-t.max):]...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	return n, nil
}

// tail returns the last buildTailLines lines of the kept output,
// sanitized, under a header; it returns "" when there was no output.
func (t *tailBuf) tail() string {
	text := strings.TrimRight(sanitize.String(string(t.b)), "\n")
	if text == "" {
		return ""
	}
	// lines is the sanitized output split for trimming to the tail.
	lines := strings.Split(text, "\n")
	if len(lines) > buildTailLines {
		lines = lines[len(lines)-buildTailLines:]
	}
	return "\n---- dpm build output (tail) ----\n" + strings.Join(lines, "\n")
}
