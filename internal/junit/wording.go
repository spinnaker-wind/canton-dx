// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package junit

// This file is the one place that holds the words a reader of a JUnit
// file sees that cdx chose itself. Every other string in the encoder
// is either structure (element and attribute names) or text that the
// caller supplied. A reviewer of the wording needs to read only this
// file.
const (
	// scopePropertyName is the name attribute of the <property> that
	// carries claims.Scope. It is a key that CI tools and scripts can
	// match on, so it is part of the output contract, not prose.
	scopePropertyName = "claimsScope"
	// defaultFailText replaces the text of a "fail" case whose Reason
	// is blank. It is used for both the message attribute and the
	// element body, so a failure is never shown without words.
	defaultFailText = "assertion failed"
	// defaultInconclusiveText replaces the text of an "inconclusive"
	// case whose Reason is blank. It says that cdx could not decide, as
	// opposed to a check that ran and failed.
	defaultInconclusiveText = "inconclusive: cdx could not decide"
)
