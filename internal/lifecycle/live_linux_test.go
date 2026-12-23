// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package lifecycle

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/backend/sandbox"
)

// TestLiveRun boots a real sandbox through the real start path, uploads
// the M0 smoke DAR, reads the ledger end, then checks that the process
// group is gone and the ports are free after Run returns, both when
// the body succeeds and when it fails. It skips unless CDX_DPM (an
// absolute dpm path), CDX_SMOKE_DAR (the built smoke DAR) and java are
// all present. CI does not run it; it is a local hook that runs only
// when CDX_DPM, CDX_SMOKE_DAR and java are all present.
func TestLiveRun(t *testing.T) {
	dpm, dar := os.Getenv("CDX_DPM"), os.Getenv("CDX_SMOKE_DAR")
	if _, err := exec.LookPath("java"); dpm == "" || dar == "" || err != nil {
		t.Skip("CDX_DPM, CDX_SMOKE_DAR or java is missing; live test skipped")
	}
	// data is the DAR the body uploads; project is the dpm directory.
	data, err := os.ReadFile(dar)
	if err != nil {
		t.Fatal(err)
	}
	project, err := filepath.Abs(filepath.Join("..", "..", "daml", "m0-smoke", "test"))
	if err != nil {
		t.Fatal(err)
	}
	// errBody is the failure the second case returns on purpose.
	errBody := errors.New("body failed")
	for name, bodyErr := range map[string]error{"success": nil, "body error": errBody} {
		// pid and used record the real sandbox for the after-checks.
		var pid int
		var used sandbox.Ports
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
		err := run(ctx, Config{DPM: dpm, Dir: project, TempDir: t.TempDir()}, func(ctx context.Context, env *Env) error {
			used = env.Ports
			if err := env.Ledger.UploadDAR(ctx, data); err != nil {
				return err
			}
			if _, err := env.Ledger.LedgerEnd(ctx); err != nil {
				return err
			}
			return bodyErr
		}, func(ctx context.Context, r startReq) (handle, error) {
			h, err := startSandbox(ctx, r)
			if err == nil {
				// Read the pid through a method, not a type assertion
				// on *sandbox.Sandbox: startSandbox returns a wrapper
				// (loopbackTagged) around the sandbox, and the promoted
				// Pid method reaches through it.
				pid = h.(interface{ Pid() int }).Pid()
			}
			return h, err
		})
		cancel()
		if !errors.Is(err, bodyErr) || (bodyErr == nil && err != nil) {
			t.Fatalf("%s: err=%v, want %v", name, err, bodyErr)
		}
		if syscall.Kill(-pid, 0) == nil {
			t.Errorf("%s: process group %d still alive", name, pid)
		}
		if err := sandbox.CheckFree(used.List()); err != nil {
			t.Errorf("%s: ports not free: %v", name, err)
		}
	}
}
