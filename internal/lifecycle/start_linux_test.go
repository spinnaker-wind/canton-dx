// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package lifecycle

import (
	"errors"
	"fmt"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/backend/sandbox"
)

// TestTagLoopback checks which Stop errors get ErrLoopbackViolation: a
// sandbox.ErrNotLoopback anywhere in the chain (the shape the sandbox's
// teardown returns, wrapped by "before stop" and ErrTeardown) does,
// other teardown failures and nil do not, and the original error and its
// text are kept.
func TestTagLoopback(t *testing.T) {
	// loop is what the sandbox returns when the pre-stop loopback check fails.
	loop := fmt.Errorf("%w: cdx-test: %w", sandbox.ErrTeardown, fmt.Errorf("before stop: %w: tcp 0.0.0.0:21000", sandbox.ErrNotLoopback))
	other := fmt.Errorf("%w: cdx-test: leader 7 alive after SIGKILL", sandbox.ErrTeardown)
	if err := tagLoopback(nil); err != nil {
		t.Errorf("nil became %v", err)
	}
	if err := tagLoopback(other); err != other || errors.Is(err, ErrLoopbackViolation) {
		t.Errorf("a non-loopback teardown failure was changed or tagged: %v", err)
	}
	got := tagLoopback(loop)
	if !errors.Is(got, ErrLoopbackViolation) || !errors.Is(got, sandbox.ErrNotLoopback) || !errors.Is(got, sandbox.ErrTeardown) {
		t.Errorf("tagged error lost a cause: %v", got)
	}
}

// TestLoopbackTaggedHasPid pins that the handle startSandbox returns
// (loopbackTagged, a wrapper around the sandbox) still offers the Pid
// method, which TestLiveRun reads through the interface
// interface{ Pid() int } to check that the process group is gone. A type
// assertion on *sandbox.Sandbox itself panicked in CI once the wrapper
// was added.
func TestLoopbackTaggedHasPid(t *testing.T) {
	var h handle = loopbackTagged{&sandbox.Sandbox{}}
	if _, ok := h.(interface{ Pid() int }); !ok {
		t.Fatalf("%T has no Pid() int method", h)
	}
}
