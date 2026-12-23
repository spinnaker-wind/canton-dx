// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import "strings"

// createdOnlyFields are the fields a live created event carries and an
// exercised or archived event does not: the contract's creation time,
// its create argument, and its blob. An event holds a created shape only
// if it has at least one of them. They are matched by name in the decoded
// event body because the runner stores each body without its event kind.
//
// Provisional. The names are the JSON Ledger API v2 CreatedEvent fields
// createdAt (required), createArgument (required) and createdEventBlob
// (optional). The API v2 ExercisedEvent and ArchivedEvent schemas have
// none of them. They are provisional because no live report has been
// checked against them yet, and the fake ledger used in tests emits
// created events that carry only contractId and templateId.
var createdOnlyFields = []string{"createdAt", "createArgument", "createdEventBlob"}

// exercisedFields are the fields an exercised event carries. An event
// that has any of them is never projected as a created event, even if it
// also names a contract and a template.
//
// Provisional. The names are the JSON Ledger API v2 ExercisedEvent
// fields choice, choiceArgument, actingParties, consuming and
// exerciseResult; the created-event schema has none of them. They are
// provisional for the same reason as createdOnlyFields.
var exercisedFields = []string{"choice", "choiceArgument", "consuming", "actingParties", "exerciseResult"}

// ProjectEvent reduces one raw observed event to the golden subset: a
// map with only "contractId" and "template", where template is the short
// Module:Entity form. A raw created event names its template as
// <package-id>:Module:Entity or #<package-name>:Module:Entity and also
// carries an offset, node id, witnesses, creation time and blob; all of
// that is dropped.
//
// When the event is not a recognized created event, ProjectEvent returns
// the same value with false, so a later byte compare against a golden
// fails visibly instead of passing on a guess, and the caller can tell
// that nothing was reduced. That covers an event already reduced to the
// golden subset (so projecting twice equals projecting once), an
// exercised event (not handled by this function), and an event with
// a missing, empty or malformed contract id or template id.
//
// event is one entry of a party's observed events as the runner stores
// it: a JSON object decoded as map[string]any, with numbers as float64.
// Any other type, including nil, is returned unchanged with false.
//
// The first result is a new two-key map when the second is true, and
// event itself when the second is false. ProjectEvent never changes
// event.
//
// Pattern: Normalization. It removes per-run detail so equivalent runs
// compare equal.
func ProjectEvent(event any) (any, bool) {
	// body is the event as a JSON object; ok is false for any other type.
	body, ok := event.(map[string]any)
	if !ok || !hasAny(body, createdOnlyFields) || hasAny(body, exercisedFields) {
		return event, false
	}
	// id is the contract id; a live ledger id is a non-empty string.
	id, _ := body["contractId"].(string)
	// tmpl is the raw template id text; short is its Module:Entity form.
	tmpl, _ := body["templateId"].(string)
	short, ok := shortTemplate(tmpl)
	if id == "" || !ok {
		return event, false
	}
	return map[string]any{"contractId": id, "template": short}, true
}

// hasAny reports whether body has at least one of the named keys.
//
// body is a decoded JSON object.
//
// keys are the field names to look for.
//
// The result is true when any key is present, whatever its value.
func hasAny(body map[string]any, keys []string) bool {
	// k is each field name tried.
	for _, k := range keys {
		if _, ok := body[k]; ok {
			return true
		}
	}
	return false
}

// shortTemplate returns the Module:Entity form of a template id. It
// accepts <package-id>:Module:Entity and #<package-name>:Module:Entity.
// The package id is exactly 64 lowercase hexadecimal characters. The
// package name is non-empty and made of ASCII letters, digits, '-' and
// '_'. The module and the entity are each one or more dot-separated
// identifiers. An identifier is a run of ASCII letters, digits, '_'
// and '$' that does not start with a digit (the Daml-LF identifier
// rule). A bare Module:Entity, a package given without '#', and anything
// else do not parse.
//
// tmpl is the templateId text of a created event.
//
// The first result is the short template. The second is false, with an
// empty first result, when tmpl does not parse.
func shortTemplate(tmpl string) (string, bool) {
	// parts are the three colon-separated segments of a package-qualified
	// template id: package, module, entity.
	parts := strings.Split(tmpl, ":")
	if len(parts) != 3 || !isPackage(parts[0]) {
		return "", false
	}
	// parts[1] is the module and parts[2] the entity; both must be dotted names.
	if !isDottedName(parts[1]) || !isDottedName(parts[2]) {
		return "", false
	}
	return parts[1] + ":" + parts[2], true
}

// isPackage reports whether s is a template id's package segment: a
// 64-character lowercase hex package id, or '#' followed by a package
// name.
//
// s is the first colon-separated segment of a template id.
//
// The result is true for either accepted form.
func isPackage(s string) bool {
	if strings.HasPrefix(s, "#") {
		return isPackageName(s[1:])
	}
	return isHexPackageID(s)
}

// isHexPackageID reports whether s is a package id in the canonical
// 64-character lowercase hexadecimal form.
//
// s is the text checked.
//
// The result is true only for exactly 64 characters from '0'-'9' and
// 'a'-'f'.
func isHexPackageID(s string) bool {
	// i is the byte position and c the byte tested at it.
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return len(s) == 64
}

// isPackageName reports whether s is a Daml package name: a non-empty
// run of ASCII letters, digits, '-' and '_'.
//
// s is the text after the '#' of a package-name-qualified template id.
//
// The result is true when s is such a run.
func isPackageName(s string) bool {
	// i is the byte position and c the byte tested at it.
	for i := 0; i < len(s); i++ {
		c := s[i]
		// word is true for a letter, '_' or '-'.
		word := c == '_' || c == '-' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !word && (c < '0' || c > '9') {
			return false
		}
	}
	return s != ""
}

// isDottedName reports whether s is a dotted name: a non-empty sequence
// of Daml-LF identifiers separated by single dots, with no empty segment.
// It is the rule for both the module and the entity of a template id.
//
// s is the module or the entity text of a template id.
//
// The result is true when every dot-separated segment of s is an
// identifier. An empty s, a leading, trailing or doubled dot, or a
// segment that is not an identifier makes it false.
func isDottedName(s string) bool {
	if s == "" {
		return false
	}
	// seg is each dot-separated segment of s.
	for _, seg := range strings.Split(s, ".") {
		if !isIdent(seg) {
			return false
		}
	}
	return true
}

// isIdent reports whether s is a Daml-LF identifier: a non-empty run of
// ASCII letters, digits, '_' and '$' that does not start with a digit.
//
// s is one dot-separated segment of the module or the entity of a
// template id.
//
// The result is true when s follows that rule.
func isIdent(s string) bool {
	// i is the byte position and c the byte tested at it.
	for i := 0; i < len(s); i++ {
		c := s[i]
		// word is true for a letter, '_' or '$'.
		word := c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		digit := c >= '0' && c <= '9'
		if !word && (!digit || i <= 0) {
			return false
		}
	}
	return s != ""
}
