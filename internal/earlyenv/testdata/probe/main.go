// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Command probe is a test fixture of internal/earlyenv (never installed). It
// links the same two things the cdx binary links for the MCP server: the
// earlyenv package and internal/mcpserver (and with it the SDK and its
// package that reads MCPGODEBUG during initialization). If main is reached it
// prints "MAIN reached" to standard error and exits 0.
package main

import (
	"os"

	_ "github.com/spinnaker-wind/canton-dx/internal/earlyenv"
	_ "github.com/spinnaker-wind/canton-dx/internal/mcpserver"
)

func main() {
	_, _ = os.Stderr.WriteString("MAIN reached\n")
}
