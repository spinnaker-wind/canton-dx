// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

// reportDirWritable has no check without access(2); the atomic write
// after the run finds an unwritable directory.
func reportDirWritable(string) error { return nil }
