// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package lifecycle

import "context"

// startSandbox is the non-Linux stub: it always refuses.
func startSandbox(context.Context, startReq) (handle, error) { return nil, ErrUnsupportedOS }
