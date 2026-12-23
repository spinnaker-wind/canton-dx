// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package prepublish implements the pre-publish audit package for milestone
// M6 (slice M6-S10, implementation-plan item #39, ADR 0012 section 6 and
// exit criterion M6-X9). The command-line wrapper is cmd/prepublish-audit.
//
// The audit reads one Git repository (the repository under audit) and writes
// two report files, audit-report.md (human readable) and audit-summary.json
// (machine readable), into an output directory that MUST lie outside the
// repository. Nothing is written inside the repository, and the audit never
// modifies the repository: every git command it runs is read-only and runs
// with optional locks disabled.
//
// # Audit dimensions
//
//  1. content: the public-safety content rules of internal/docscheck
//     (generic private machine paths, plus the optional external private
//     denylist) over every tracked file of the checked-out tree, and, as
//     history evidence, over every text blob reachable from any ref.
//  2. secrets: the public-safety secret rules of internal/docscheck
//     (known provider token shapes, PEM private-key headers, and generic
//     high-entropy assignments to *_KEY, *_SECRET, *_TOKEN, *_PASSWORD,
//     *_PASSWD and *_PASSPHRASE variables), over the same tree and history.
//  3. licences: the root LICENSE file exists and is the Apache License,
//     Version 2.0; NOTICE exists; every SPDX-License-Identifier line in a
//     tracked file names Apache-2.0; every module in go.mod and go.sum has a
//     row in tooling/deps-policy.txt whose SPDX licence is in the permitted
//     set; and, when the Go module cache holds a module, its LICENSE text
//     matches the policy licence.
//  4. git-metadata: every commit reachable from any ref, with unique author
//     and committer identities, Developer Certificate of Origin (DCO)
//     Signed-off-by trailers, annotated tag taggers, and commit messages and
//     identity fields scanned with the content, secret and denylist rules.
//  5. refs: every ref in the local repository (branches, remote-tracking
//     branches, tags, pull-request refs and other namespaces) and, when a
//     remote name is given, every ref advertised by that remote, including
//     refs/pull/*.
//
// The report ends with a recommendation about the published history. ADR
// 0012 decision B5 chose a fresh public repository built from a clean export
// of the release commit. The audit confirms that recommendation when the
// history or refs carry findings that a visibility flip of the existing
// repository would publish, and repeats it otherwise because it is the
// recorded decision.
//
// # Status values
//
// Each dimension and the overall result has one status:
//
//   - PASS: the check ran and found nothing.
//   - REVIEW: the check ran and found items that need a human decision
//     before publication (for example pinned test fixtures, historical
//     blobs, identity metadata, or pull-request refs).
//   - FAIL: the check ran and found a blocking problem in the tree that
//     would be published, or a required input was missing or invalid.
//   - SKIPPED: the check could not run. A skipped check is never PASS.
//
// The overall status is FAIL if any dimension is FAIL, else SKIPPED if any
// dimension is SKIPPED, else REVIEW if any dimension is REVIEW, else PASS.
//
// # Confidentiality rule
//
// The audit never prints or writes a matched denylist term, a matched secret
// value, a matched line, an author or tagger e-mail address, or a commit
// message. Every finding names only a location (file and line, commit or tag
// object ID, or ref name), a rule ID, and, for content findings, the first 12
// hex characters of the SHA-256 of the trimmed line (the same fingerprint
// the docscheck public-safety test prints). Denylist terms are referred to
// by their position in the sorted, de-duplicated term list ("denylist term
// #3"), never by value. E-mail addresses are reduced to their domain.
package prepublish
