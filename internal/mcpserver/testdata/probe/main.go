// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Command probe is the throwaway program of guard G5 (M4 slice S7, plan
// section 4.6). It is never installed. It links the whole M4 library closure
// that "cdx mcp" uses: it names the same entry points that cmd/cdx/mcpcmd.go
// calls (the workspace, the policy loader, the kernel confinement, the
// server, the help scope and the exit codes) and imports internal/earlyenv
// for its initialization, so every function that "cdx mcp" can reach is
// reachable here too. The shipped cdx binary also links os/exec for
// "cdx test", so a symbol scan of that binary proves nothing; this probe
// isolates the M4 code.
//
// The test TestG5ProbeSymbols builds this program and checks with
// "go tool nm" that no banned symbol is linked.
package main

import (
	"context"
	"os"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/confine"
	_ "github.com/spinnaker-wind/canton-dx/internal/earlyenv"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/mcppolicy"
	"github.com/spinnaker-wind/canton-dx/internal/mcpserver"
)

// sink keeps the referenced entry points reachable for the linker.
var sink []any

func main() {
	sink = append(sink,
		claims.Scope,
		confine.Apply,
		exitcode.OK,
		mcpfs.Open,
		mcpfs.SafeReader,
		mcppolicy.SplitPath,
		mcppolicy.Load,
		mcpserver.Run,
		mcpserver.Vocabulary,
	)
	// Run the server only when asked, so the default build path does not
	// start a session; the reference above is what keeps it linked.
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		os.Exit(mcpserver.Run(context.Background(), mcpserver.Host{}))
	}
}
