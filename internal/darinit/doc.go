// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package darinit inspects a compiled Daml archive (.dar) defensively
// and renders a starter cdx privacy scenario YAML file without ever
// overwriting an existing file.
//
// Security and resource limits:
//   - Archive size is bounded by darinit.MaxDARBytes.
//   - ZIP entry count is bounded by MaxZipEntries; entries containing
//     path traversal segments (".."), absolute paths, or NUL bytes are
//     refused.
//   - Manifest and main DALF decompression are strictly capped with
//     io.LimitReader to prevent ZIP-bomb memory exhaustion.
//   - Daml-LF protobuf wire decoding uses bounded recursion depth and
//     strictly validates every extracted package, module, template,
//     choice, and field identifier against a safe ASCII allowlist so
//     untrusted DAR bytes cannot inject YAML structure or control chars.
//   - Scenario file creation uses O_CREATE|O_EXCL (mode 0644, matching cdx new) and
//     refuses symlinks, directories, or pre-existing files. Relative
//     output paths are also refused if a directory below the working
//     directory is a symbolic link; absolute output paths do not check
//     parent directories.
package darinit
