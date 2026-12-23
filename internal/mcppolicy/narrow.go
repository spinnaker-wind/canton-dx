// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcppolicy

// This file turns the "roots" and the two file-size limits of a policy
// file into a reader wrapper.
//
// The workspace (internal/mcpfs) reads every file through a reader function
// that the host passes to mcpfs.Open (the reader seam, design note section
// 8 item 7). The host (cmd/cdx/mcpcmd.go) passes either the production
// reader or, when a policy file narrows the roots or the file-size limits,
// the wrapper below around it. The wrapper can only refuse more reads and
// lower a byte cap; it never reads anything the inner reader would not.

import (
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
)

// NeedsReader reports whether the narrowing changes what the workspace
// reads: it has a "roots" key, or it lowers maxScenarioBytes or
// maxReportBytes.
func (n *Narrowing) NeedsReader() bool {
	if n == nil {
		return false
	}
	if n.rootsSet {
		return true
	}
	_, s := n.limits["maxScenarioBytes"]
	_, r := n.limits["maxReportBytes"]
	return s || r
}

// Reader returns a reader that applies the narrowing on top of inner.
//
//   - With a "roots" key, a relative path is read only when it is one of
//     the roots or lies below one of them ("sub" allows "sub/a.json" but
//     not "sub2/a.json"). Any other path is refused with mcpfs.ErrPath, the
//     same error a path outside the grammar gets, so the tool answers its
//     fixed path error and nothing says that a policy narrowed the roots.
//     mcpfs.ReadFile keeps an mcpfs.ErrPath returned by its reader.
//   - The byte cap of a read is lowered to maxScenarioBytes when the caller
//     asks for the scenario cap, and to maxReportBytes when it asks for the
//     report cap. The two tools that read files each pass their own
//     constant, so the cap identifies the kind of file.
//
// Known limitation (independent security review S6 INFO 3): the kind of file is recognised
// ONLY by the requested cap being exactly the current default read size
// (DefaultMaxScenarioBytes for a scenario, DefaultMaxReportBytes for a
// report). A future tool that read a file with another cap would not get
// the lowered maxScenarioBytes or maxReportBytes; it would still be bound
// by its own cap, by the roots and by the kernel write filter. A new
// file-reading tool must therefore pass one of the two default sizes, or
// the reader seam must first carry the kind of file explicitly.
func (n *Narrowing) Reader(inner mcpfs.Reader) mcpfs.Reader {
	// roots and rootsSet are copied out so the closure does not depend on
	// later changes of n.
	roots, rootsSet := n.Roots()
	scenario, hasScenario := n.Limit("maxScenarioBytes")
	report, hasReport := n.Limit("maxReportBytes")
	return func(root, rel string, maxBytes int64) ([]byte, error) {
		if rootsSet && !underRoots(rel, roots) {
			return nil, mcpfs.ErrPath
		}
		if hasScenario && maxBytes == int64(DefaultMaxScenarioBytes) && int64(scenario) < maxBytes {
			maxBytes = int64(scenario)
		}
		if hasReport && maxBytes == int64(DefaultMaxReportBytes) && int64(report) < maxBytes {
			maxBytes = int64(report)
		}
		return inner(root, rel, maxBytes)
	}
}

// underRoots reports whether rel is equal to one of roots or lies below
// one of them.
func underRoots(rel string, roots []string) bool {
	for _, r := range roots {
		if rel == r || strings.HasPrefix(rel, r+"/") {
			return true
		}
	}
	return false
}
