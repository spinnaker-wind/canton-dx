// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package lifecycle

import (
	"context"
	"errors"

	"github.com/spinnaker-wind/canton-dx/internal/backend/sandbox"
)

// startSandbox boots the real sandbox: dpm in its own process group,
// no auth, one retry block on a busy port. Stop kills the group.
func startSandbox(ctx context.Context, r startReq) (handle, error) {
	sb, err := sandbox.Start(ctx, sandbox.Config{Name: "cdx-test", DPM: r.DPM, Dir: r.Dir,
		Ports: r.Ports, NextPorts: r.Next, TempDir: r.TempDir, ExtraParticipants: r.ExtraParticipants})
	if err != nil {
		return nil, err
	}
	return loopbackTagged{sb}, nil
}

// loopbackTagged is the handle startSandbox returns: the real sandbox,
// except that a Stop failure caused by the loopback-only check is
// marked with ErrLoopbackViolation. The sandbox package's own error
// (sandbox.ErrNotLoopback) is Linux-only, so this is where the
// portable lifecycle code learns about it.
type loopbackTagged struct{ *sandbox.Sandbox }

// Stop stops the sandbox and tags the error; see tagLoopback.
func (h loopbackTagged) Stop() error { return tagLoopback(h.Sandbox.Stop()) }

// tagLoopback returns err unchanged unless it wraps
// sandbox.ErrNotLoopback, in which case it also wraps
// ErrLoopbackViolation. Both stay reachable with errors.Is, and the
// message of err is kept as it was.
func tagLoopback(err error) error {
	if err != nil && errors.Is(err, sandbox.ErrNotLoopback) {
		return errors.Join(ErrLoopbackViolation, err)
	}
	return err
}
