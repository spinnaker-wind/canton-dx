// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox_test

import (
	"fmt"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/backend/sandbox"
)

// ExampleAuthConfig demonstrates building an AuthConfig value for a sandbox
// run and verifies that formatting the struct never exposes Secret bytes.
func ExampleAuthConfig() {
	// cfg configures sandbox-only HS256 JWT verification with a fake test secret.
	cfg := sandbox.AuthConfig{
		TargetAudience: "cdx-run-example",
		MaxTokenLife:   2 * time.Minute,
		Secret:         []byte("fake-example-hs256-secret-32byte"),
	}
	fmt.Println(cfg)
	// Output:
	// sandbox.AuthConfig{TargetAudience:cdx-run-example, MaxTokenLife:2m0s, Secret:[redacted]}
}
