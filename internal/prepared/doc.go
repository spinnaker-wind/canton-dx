// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package prepared is the home of the fail-closed decoder for Canton 3.7.4
// PreparedTransaction payloads (issue #68, M3 plan slice S5).
//
// Layout:
//
//   - proto/: the vendored proto subset from canton-open-source-3.7.4-api.tar.gz.
//     Three files are verbatim upstream files; prepared_transaction_subset.proto is a
//     derived file whose message and enum blocks are byte-identical extracts of
//     interactive_submission_service.proto. proto/MANIFEST records the upstream
//     source, the tarball sha256, a sha256 per file and a sha256 per extracted block.
//     vendor_test.go checks all of it, so any drift fails go test.
//   - buf.yaml, buf.gen.yaml: the local-only buf configuration used by
//     "./ci.sh proto-gen", which regenerates pb/ offline (pinned buf, locally built
//     protoc-gen-go, docker --network none) and fails CI if the checked-in pb/ differs.
//   - pb/: generated Go bindings, checked in unchanged from the CI generator output.
//
// Nothing in this package verifies preparedTransactionHash: output is
// "decoded, hash not verified".
package prepared
