// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package claims holds the fixed claims-scope text: the statement,
// required by the cdx specification, of what a cdx run must never be
// taken to claim.
//
// # Role in the architecture
//
// A passing canton-dx run is a regression test of the Daml model
// under a chosen party set, API query, and read interval. It is
// not an audit of validators, synchronizer metadata, or production
// privacy. The specification requires that this limitation be printed, with
// the same wording, in the CLI footer and in every report so a
// reader cannot mistake a green JUnit file for a hosting or
// confidentiality guarantee.
//
// This package exists so that wording lives in one constant,
// Scope, and cannot drift between the CLI and the report writer
// (internal/artifact, later slices). The text is part of the
// published contract with the user; it must not be paraphrased,
// shortened, or assembled from pieces at print time. There is no
// localization and no parameter substitution.
//
// The package has no I/O, no dependencies, and no types beyond
// that one string.
package claims
