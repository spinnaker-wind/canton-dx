// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"context"
	"errors"
	"testing"
)

// TestRunMarksStopFailureAsTeardownError checks that a Stop failure is
// joined into Run's result as a *TeardownError holding the Stop error,
// and that a body error is not mistaken for one: the same joined
// result carries both, the teardown marker only for Stop.
func TestRunMarksStopFailureAsTeardownError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bodyErr error
		stopErr error
		wantTD  bool
	}{
		{"stop fails after a good body", nil, errors.New("stop"), true},
		{"stop fails after a failed body", errors.New("body"), errors.New("stop"), true},
		{"stop is fine after a failed body", errors.New("body"), nil, false},
		{"everything fine", nil, nil, false},
	} {
		cfg, fs := setup(t)
		fs.h.stopErr = tc.stopErr
		err := run(context.Background(), cfg, func(context.Context, *Env) error { return tc.bodyErr }, fs.start)
		// td is the teardown marker inside err, if any.
		var td *TeardownError
		if got := errors.As(err, &td); got != tc.wantTD {
			t.Errorf("%s: errors.As(*TeardownError) = %v, want %v (err %v)", tc.name, got, tc.wantTD, err)
		}
		if tc.wantTD && (td.Err != tc.stopErr || !errors.Is(err, tc.stopErr)) {
			t.Errorf("%s: teardown error %v does not hold the stop error %v", tc.name, td.Err, tc.stopErr)
		}
		if tc.bodyErr != nil && !errors.Is(err, tc.bodyErr) {
			t.Errorf("%s: the body error was lost: %v", tc.name, err)
		}
		if tc.wantTD && td.Error() != "lifecycle: teardown: stop" {
			t.Errorf("%s: message %q", tc.name, td.Error())
		}
		if !tc.wantTD && tc.bodyErr == nil && err != nil {
			t.Errorf("%s: err = %v, want nil", tc.name, err)
		}
	}
}

// TestRunTeardownLoopbackViolationReachable checks that a Stop error
// carrying ErrLoopbackViolation stays reachable with errors.Is through
// the *TeardownError, which is how cdx test picks its reason code.
func TestRunTeardownLoopbackViolationReachable(t *testing.T) {
	cfg, fs := setup(t)
	fs.h.stopErr = errors.Join(ErrLoopbackViolation, errors.New("before stop: socket on 0.0.0.0:21000"))
	err := run(context.Background(), cfg, func(context.Context, *Env) error { return nil }, fs.start)
	var td *TeardownError
	if !errors.As(err, &td) || !errors.Is(td, ErrLoopbackViolation) || fs.h.stops != 1 {
		t.Fatalf("err=%v stops=%d, want a TeardownError wrapping ErrLoopbackViolation and one stop", err, fs.h.stops)
	}
}
