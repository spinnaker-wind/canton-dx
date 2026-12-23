// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package selector parses and resolves typed step selectors used by
// the test runner to name a contract or an exercise result produced
// by an earlier step.
//
// # Role in the architecture
//
// canton-dx walks a scenario against a ledger (internal/runner)
// after allocating run-unique parties (internal/parties) through a
// hand-written JSON Ledger API v2 client (internal/ledger). This
// package is the name-resolution layer between those steps: after a
// step commits, the runner records an Outcome in a Store; later
// steps refer to that outcome with a token such as
//
//	$issue.created[Iou:Iou]
//	$issue.created[Iou:Iou]#2
//	$transfer.result
//
// Positional forms such as $issue.created[0] are rejected. The
// parser is ASCII-only and length-capped so untrusted text cannot
// inflate errors or bypass the positional check with a lookalike.
//
// # Template ids
//
// A template in [ ] must be Module:Entity or pkg:Module:Entity.
// Module may be dotted. pkg is either a 64-character lowercase hex
// package id (the real ledger form) or a package name. JSON API v2
// requires a '#' prefix on package-name form; Normalize adds it on
// input so "my-pkg:Main:Iou" and "#my-pkg:Main:Iou" compare equal.
// Short hex strings such as "cafe" are names, not package ids.
// When a created event carries a 64-hex templateId and a
// packageName, AliasesFor plus the derived short form let a later
// selector match any of <64-hex>:Module:Entity, #name:Module:Entity,
// or Module:Entity.
//
// A short selector (Module:Entity only) that matches created events
// from more than one package is an error, even with an explicit #N.
// The caller must then name the package, as
// #name:Module:Entity or <64-hex>:Module:Entity. Two contracts of
// the same short form in one package remain addressable as #1 and
// #2. The check compares package-name aliases first so a 64-hex
// templateId plus a packageName is the same package as the
// corresponding #name form.
//
// A '#'-prefixed qualifier is always a package name, even when the
// name is 64 hex characters. It does not share a packageKey
// with a template whose package id is that same hex.
//
// # Shared names and missing names
//
// packageKey prefers a package-name key ("#name") over a 64-hex
// package id when either Template or an Alias carries a name. That
// has three intended consequences, which this package documents
// rather than "fixes":
//
// Two Created events whose template ids are *different* 64-hex
// package ids, but which share the same packageName (Daml upgrade
// lineage: two versions of the same package), have the same
// packageKey. A short selector (Main:Iou) then first-wins in store
// order: #1 is the first event, #2 the second. That matches the
// meaning of #name:Main:Iou. A hex-qualified selector
// (<64-hex>:Main:Iou) still names one version and separates them.
// Do not turn this into a cross-package error.
//
// Two events from the *same* 64-hex id, where only one carries
// a valid packageName, get two keys ("#name" vs the hex). A short
// selector can then raise a fail-closed cross-package error even
// though both events came from one package. A conforming JSON API v2
// ledger always sends packageName on created events, so this should
// not appear in production. The keying is left as-is unless a later
// brief asks to treat a missing name as the hex of Template.
//
// After the leading-'#' rule, a letter-leading 64-hex *packageName*
// is a name like any other (AliasesFor accepts it). The shared-name
// and missing-name rules therefore also apply when the shared or
// missing name happens to look like a package id: two hex ids that
// both claim packageName <hexB> first-wins; the same hex id with
// name <hexB> on only one event is a fail-closed cross-package
// error. Digit-leading 64-hex strings are not package names under
// isPkgName, so they do not take this path.
//
// # Results
//
// $step.result of a JSON string is the unquoted text, which is what
// a contract id looks like. A non-string JSON result is kept as raw
// JSON: ResolveValue returns it for substitution into arguments, and
// Resolve rejects it so it cannot be used as a contract id.
// Store.Put rejects a non-nil ResultJSON that is not json.Valid;
// a nil ResultJSON still means the step had no non-string
// result. The invalid bytes are not copied into the error.
//
// The package has no network, no ledger types, and no YAML. It is
// safe for concurrent use at the Store.
package selector
