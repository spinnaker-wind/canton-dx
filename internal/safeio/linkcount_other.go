// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package safeio

import "os"

// linkCount is the non-Unix stub: these platforms give os.FileInfo no
// portable link count, so known is always false and
// [ReadFileNoHardLink] reads a hard-linked file like [ReadFile] does. That
// is a documented, untested residual (the read-only MCP server is
// supported on linux/amd64 only; design note section 8).
//
// info is ignored.
func linkCount(os.FileInfo) (n uint64, known bool) { return 0, false }
