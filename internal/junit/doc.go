// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package junit writes deterministic JUnit XML reports.
//
// Beginners can treat a Suite as a list of test cases that CI
// will render next to other JUnit files. Each Case has a name
// (usually a step id), a classname (usually the scenario name),
// an outcome (pass, fail, or inconclusive), and an optional
// failure reason. Write encodes the suite as XML; WriteFile
// writes it through safeio. There are no timestamps, durations,
// or skipped attributes, so two equivalent suites compare as
// golden files.
//
// # Role in the architecture
//
// The runner builds a Suite from step and assertion outcomes and
// sets PreserveOrder so a scenario report lists cases in
// execution order. Other callers leave PreserveOrder
// false: Write then sorts by classname, then name, and two
// suites with the same cases produce byte-identical XML
// regardless of input order. Size caps (MaxCases, MaxFieldBytes,
// MaxWriteBytes) are applied before encoding. Exceeding a cap
// returns safeio.ErrTooLarge (CLI exit 4). SuiteName ("cdx") is
// the default <testsuite name> when Suite.Name is empty, so cdx
// output can sit beside "dpm trace test" in one job.
//
// # Design and why
//
// Inconclusive is encoded as <failure type="inconclusive">, never
// as skipped. A skipped case would look like "not run" in CI;
// inconclusive means the runner could not decide. An unknown
// Outcome is rejected so a typo cannot be silently dropped.
// Names, classnames, and reasons are sanitized before they
// become XML attributes. Every document starts with the standard
// XML declaration (<?xml version="1.0" encoding="UTF-8"?>) and ends
// with a trailing newline for stable diffs.
//
// The first child of <testsuite> is always a <properties> element
// with one property, claimsScope, whose value is claims.Scope
// byte for byte. The specification requires the claims scope in
// every report, so a reader cannot mistake a green JUnit file for
// a hosting or confidentiality guarantee. Callers cannot change or
// omit it. The wording cdx chooses itself is kept in wording.go.
//
// A fail or inconclusive case is never written with a blank
// message. When the sanitized Reason is empty or only whitespace,
// Write uses a default text instead, and writes the same text
// both as the message attribute and as the <failure> element
// body. A reason that has real text is written unchanged in both
// places.
//
// # What this package does not do
//
// It does not run tests, compute an exit code, or choose an
// output path. The destination passed to WriteFile must be
// trusted and must never come from a scenario file (see
// docs/output-paths.md).
package junit
