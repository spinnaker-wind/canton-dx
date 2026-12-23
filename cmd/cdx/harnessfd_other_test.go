// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

// markInheritedCloexec does nothing outside Linux: there is no kernel
// confinement there that could refuse an inherited descriptor.
func markInheritedCloexec() {}
