// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

// checkOwner is a no-op on systems without Unix owners and mode bits
// (Windows): every path passes, so a project there is never refused.
func checkOwner(string) error { return nil }
