// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

// Command confinehelper exists only on Linux (see main.go). This file keeps
// the package buildable on other systems.
package main

func main() {}
