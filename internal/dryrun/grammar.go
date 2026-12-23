// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

// grammar.go: the grammars every user- or runner-supplied identifier must
// match before it is placed in a prepare request (M3 plan L-6). Each check
// is a pure function over a string with a hard length cap, so a hostile
// value costs at most a bounded scan. Messages built from these checks
// never repeat the value itself unless the caller sanitizes it.

import "strings"

const (
	// MaxTemplateIDBytes caps a template id. Unit: bytes. A real
	// package-id-qualified id is about 64 + 2 + module + entity bytes.
	MaxTemplateIDBytes = 512
	// MaxNameBytes caps one Daml name (a module segment, an entity or a
	// choice). Unit: bytes.
	MaxNameBytes = 256
	// MaxContractIDBytes caps a contract id. Unit: bytes (hex characters).
	// A Canton V1 contract id is "00" + 64 hex discriminator + a suffix
	// of at most 94 bytes (188 hex): 254 characters. 512 leaves room for
	// the V2 format without accepting unbounded input.
	MaxContractIDBytes = 512
	// MaxPartyNameBytes caps a symbolic party name such as "Alice"; the
	// party allocator (internal/parties) adds its own run-id suffix and
	// its own total cap.
	MaxPartyNameBytes = 64
)

// isLetter reports whether c is an ASCII letter.
func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// ValidName reports whether s is one Daml name: a letter or '_', then
// letters, digits or '_', at most MaxNameBytes. This is the identifier
// rule the scenario loader uses for template references
// (internal/scenario templateRefPattern), so both paths agree.
func ValidName(s string) bool {
	if s == "" || len(s) > MaxNameBytes || (!isLetter(s[0]) && s[0] != '_') {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !isLetter(c) && !isDigit(c) && c != '_' {
			return false
		}
	}
	return true
}

// validDotted reports whether s is Name(.Name)*: a Daml module name.
func validDotted(s string) bool {
	if s == "" {
		return false
	}
	for _, seg := range strings.Split(s, ".") {
		if !ValidName(seg) {
			return false
		}
	}
	return true
}

// validPackageID reports whether s is a 64-character lowercase hex
// package id (a SHA-256 of the package).
func validPackageID(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !isDigit(c) && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// validPackageName reports whether s is a Daml package name in the form
// the rest of cdx accepts (internal/selector isPkgName): a letter, then
// letters, digits, '_' or '-', no doubled and no trailing hyphen.
func validPackageName(s string) bool {
	if s == "" || !isLetter(s[0]) || s[len(s)-1] == '-' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isLetter(c) && !isDigit(c) && c != '_' && c != '-' {
			return false
		}
		if c == '-' && s[i-1] == '-' {
			return false
		}
	}
	return true
}

// ValidTemplateID reports whether s is a fully qualified template id in
// the JSON Ledger API v2 form: "<package-ref>:<Module.Path>:<Entity>",
// where <package-ref> is either "#<package-name>" (package-name
// reference, resolved by the participant) or a 64-hex package id. An
// unqualified "Module:Entity" is refused: the participant cannot resolve
// it, and cdx does not guess the package. At most MaxTemplateIDBytes.
func ValidTemplateID(s string) bool {
	if len(s) > MaxTemplateIDBytes {
		return false
	}
	parts := strings.Split(s, ":")
	if len(parts) != 3 || !validDotted(parts[1]) || !ValidName(parts[2]) {
		return false
	}
	if name, ok := strings.CutPrefix(parts[0], "#"); ok {
		return validPackageName(name)
	}
	return validPackageID(parts[0])
}

// ValidChoice reports whether s is a legal choice name: one Daml name.
func ValidChoice(s string) bool { return ValidName(s) }

// ValidContractID reports whether s has the shape of a Canton contract
// id: lowercase hex of even length, starting with the version byte "00"
// (V1: then a 32-byte discriminator, so at least 66 characters) or "01"
// (V2: at least one more byte), at most MaxContractIDBytes. The check is
// about shape only: a well-formed id that does not exist on the sandbox
// is sent, and the participant's rejection is reported as the answer.
func ValidContractID(s string) bool {
	if len(s) < 4 || len(s) > MaxContractIDBytes || len(s)%2 != 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !isDigit(c) && (c < 'a' || c > 'f') {
			return false
		}
	}
	switch s[:2] {
	case "00":
		return len(s) >= 66
	case "01":
		return true
	}
	return false
}

// ValidPartyName reports whether s is a symbolic party name such as
// "Alice": a letter, then letters, digits, '_' or '-' (the bytes the
// party allocator accepts in a hint), at most MaxPartyNameBytes.
func ValidPartyName(s string) bool {
	if s == "" || len(s) > MaxPartyNameBytes || !isLetter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !isLetter(c) && !isDigit(c) && c != '_' && c != '-' {
			return false
		}
	}
	return true
}
