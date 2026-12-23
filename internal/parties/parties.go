// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package parties

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"reflect"
	"sync"
)

// MaxHintLen is a conservative bound, in bytes, below the usual
// LedgerString limit of 255, leaving room for a participant
// namespace suffix such as "::fp" or a Canton namespace. validName
// rejects a name that would make name + "-" + 32-hex-run-id longer
// than this cap, so Hint never has to truncate.
const MaxHintLen = 128

const (
	// runIDBytes is the number of random bytes NewRun reads. 16
	// bytes (128 bits) is enough to make hint collisions across
	// suites sharing one sandbox vanishingly unlikely.
	runIDBytes = 16
	// runIDHexLen is the length of the lowercase hex encoding of
	// runIDBytes, and therefore the suffix length of every hint.
	runIDHexLen = 32 // hex encoding of runIDBytes
	// hintSep separates the scenario name from the run id in a hint.
	// It is a hyphen, which is allowed in isHintByte, and is the
	// same separator the runner later uses in commandId (I-AU).
	hintSep = "-"
)

// reservedSentinel is stored in Map.byName while a ledger allocate is
// in flight. It is never a valid party id (Put and bind reject an
// empty party). Party treats a reserved name as unknown so a concurrent
// reader cannot observe a half-finished allocate (I-AN).
const reservedSentinel = ""

// isLetter reports whether c is an ASCII letter. Scenario names and
// hints are ASCII-only by design (I-AK): no lookalike letters.
func isLetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// isHintByte reports whether c may appear after the first letter of
// a scenario name / hint: ASCII letters, digits, underscore, or
// hyphen. ':' is omitted so a hint cannot be confused with an
// allocated party id (name::namespace). '.' is omitted; scenario
// names do not need it.
func isHintByte(c byte) bool {
	return isLetter(c) || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

// validName checks that name is a legal scenario party name: non-empty,
// starting with a letter, continuing with isHintByte, and short enough
// that name + hintSep + run id stays within MaxHintLen. Errors mention
// the name only, never a party id.
func validName(name string) error {
	if name == "" {
		return fmt.Errorf("parties: name is required")
	}
	if !isLetter(name[0]) {
		return fmt.Errorf("parties: invalid name %q", name)
	}
	for i := 1; i < len(name); i++ {
		if !isHintByte(name[i]) {
			return fmt.Errorf("parties: invalid name %q", name)
		}
	}
	if len(name)+len(hintSep)+runIDHexLen > MaxHintLen {
		return fmt.Errorf("parties: name too long")
	}
	return nil
}

// Run is a per-suite identifier used as the unique suffix of every
// hint this process issues. A new Run is required for every suite;
// reusing one across process retries would reproduce the same hints,
// which Canton rejects as an existing party (I-AL).
type Run struct {
	// id is the 32-character lowercase hex encoding of 16 random
	// bytes. It is unexported so callers cannot overwrite it with a
	// shorter or attacker-chosen suffix; ID() exposes a copy.
	id string
}

// NewRun returns a Run whose 16-byte id comes from crypto/rand.
// It fails if the entropy source cannot fill 16 bytes.
func NewRun() (*Run, error) {
	return newRunFrom(rand.Reader)
}

// newRunFrom reads exactly runIDBytes from r and encodes them as hex.
// Tests pass a deterministic io.Reader. Production code must use
// NewRun so two suites cannot accidentally share a suffix.
func newRunFrom(r io.Reader) (*Run, error) {
	if r == nil {
		return nil, fmt.Errorf("parties: nil entropy source")
	}
	var b [runIDBytes]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return nil, fmt.Errorf("parties: read run id: %w", err)
	}
	return &Run{id: hex.EncodeToString(b[:])}, nil
}

// ID returns the lowercase hex run id, or "" if r is nil. The runner
// uses this as the prefix of every ledger commandId (I-AU).
func (r *Run) ID() string {
	if r == nil {
		return ""
	}
	return r.id
}

// Hint returns a deterministic, length-bounded party hint for name:
// name + "-" + run id. A nil or empty Run, or a name that fails
// validName, is an error. The hint is unique per Run for a given
// name; two Runs produce different hints (e2 tests cover this).
func (r *Run) Hint(name string) (string, error) {
	if r == nil || r.id == "" {
		return "", fmt.Errorf("parties: run is required")
	}
	if err := validName(name); err != nil {
		return "", err
	}
	return name + hintSep + r.id, nil
}

// Map is an in-memory name-to-party-id table. It is safe for
// concurrent use. The zero value is ready to use (maps are created
// on first use). A name may be reserved (empty sentinel) while
// Allocate is in flight; public Put rejects reserved names (L-27).
type Map struct {
	// mu guards byName and byParty. Allocate's reserve/bind/release
	// and the public Put/Party methods all take it.
	mu sync.RWMutex
	// byName maps a scenario name to a party id, or to
	// reservedSentinel while an allocate is in flight.
	byName map[string]string
	// byParty is the inverse of byName for bound (non-reserved)
	// ids, used to reject a party id already bound to another name.
	byParty map[string]string
}

// NewMap returns an empty name-to-party map with both directions
// allocated. The zero value also works; this constructor is for
// callers that want a ready-to-use pointer.
func NewMap() *Map {
	return &Map{
		byName:  make(map[string]string),
		byParty: make(map[string]string),
	}
}

// initLocked lazily allocates byName and byParty. The caller must
// already hold m.mu for writing.
func (m *Map) initLocked() {
	if m.byName == nil {
		m.byName = make(map[string]string)
	}
	if m.byParty == nil {
		m.byParty = make(map[string]string)
	}
}

// Put records name → party. It rejects a nil map, empty or invalid
// names, an empty party id (including when the name is reserved), a
// reserved or already-mapped name, and a party id already bound to
// another name. Errors mention names only, never party ids. This is
// the public API; Allocate cannot use it to finish a reservation
// (L-27) and calls bind instead.
func (m *Map) Put(name, party string) error {
	if m == nil {
		return fmt.Errorf("parties: map is required")
	}
	if err := validName(name); err != nil {
		return err
	}
	if party == "" {
		return fmt.Errorf("parties: party id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.initLocked()
	if existing, ok := m.byName[name]; ok {
		if existing == reservedSentinel {
			return fmt.Errorf("parties: name %q is reserved", name)
		}
		return fmt.Errorf("parties: name %q already mapped", name)
	}
	if other, ok := m.byParty[party]; ok {
		return fmt.Errorf("parties: party id already mapped to %q", other)
	}
	m.byName[name] = party
	m.byParty[party] = name
	return nil
}

// bind records a party id for a name that reserve already holds.
// Put cannot do this: a reserved name is rejected there (L-27).
// The name must still be valid, the party id must be non-empty and
// not already bound, and the reservation must still be in place
// (otherwise a release-after-panic could let bind overwrite a name
// that a later Put already claimed).
func (m *Map) bind(name, party string) error {
	if m == nil {
		return fmt.Errorf("parties: map is required")
	}
	if err := validName(name); err != nil {
		return err
	}
	if party == "" {
		return fmt.Errorf("parties: party id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.initLocked()
	existing, ok := m.byName[name]
	if !ok || existing != reservedSentinel {
		return fmt.Errorf("parties: name %q is not reserved", name)
	}
	if other, ok := m.byParty[party]; ok {
		return fmt.Errorf("parties: party id already mapped to %q", other)
	}
	m.byName[name] = party
	m.byParty[party] = name
	return nil
}

// Party returns the party id for a previously Put (or Allocate'd)
// name. A nil map, a missing name, or a name that is only reserved
// is an error: callers must not observe an in-flight allocate as a
// bound id. The error mentions the name only.
func (m *Map) Party(name string) (string, error) {
	if m == nil {
		return "", fmt.Errorf("parties: map is required")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.byName == nil {
		return "", fmt.Errorf("parties: unknown name %q", name)
	}
	p, ok := m.byName[name]
	if !ok || p == reservedSentinel {
		return "", fmt.Errorf("parties: unknown name %q", name)
	}
	return p, nil
}

// reserve marks name as in-flight so a concurrent Allocate cannot
// start a second ledger call for the same name. The caller must
// bind (on success) or release (on failure or panic, via defer).
// A name already present, reserved or bound, is an error.
func (m *Map) reserve(name string) error {
	if m == nil {
		return fmt.Errorf("parties: map is required")
	}
	if err := validName(name); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.initLocked()
	if _, ok := m.byName[name]; ok {
		return fmt.Errorf("parties: name %q already mapped", name)
	}
	m.byName[name] = reservedSentinel
	return nil
}

// release drops an in-flight reservation. A completed binding is
// left alone: bind has already replaced the sentinel with a party
// id, so comparing to reservedSentinel is what makes
// `defer m.release(name)` after a successful Allocate a no-op
// (L-26). A nil map is ignored.
func (m *Map) release(name string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.byName[name]; ok && p == reservedSentinel {
		delete(m.byName, name)
	}
}

// Allocator allocates a ledger party by hint. *ledger.Client
// implements it, as does the runner's Fake ledger. A typed-nil
// pointer stored in this interface is not a usable allocator;
// checkAllocator rejects it (I-AM).
type Allocator interface {
	// AllocateParty creates a ledger party whose identifier is
	// derived from hint. The returned string is the party id, not
	// the hint.
	AllocateParty(ctx context.Context, hint string) (string, error)
}

// checkAllocator rejects a nil or typed-nil Allocator so Allocate
// does not panic on a.AllocateParty and so a *T(nil) stored in the
// interface is not mistaken for a live client (I-AM).
func checkAllocator(a Allocator) error {
	if a == nil || isTypedNil(a) {
		return fmt.Errorf("parties: allocator is required")
	}
	return nil
}

// isTypedNil reports whether v is a nil interface or a typed nil
// (a nil pointer, slice, map, function, channel, or interface value
// stored in any). It uses reflect.Pointer, not the deprecated
// reflect.Ptr alias, because govet's inline analyzer flags //go:fix
// aliases and golangci-lint in CI runs that check.
func isTypedNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

// Allocate builds a run-unique hint for name, reserves the name,
// allocates a party on a, and binds the party id in m. defer
// release immediately after a successful reserve (L-26) drops the
// reservation on failure or panic; a successful bind is left alone
// because release only deletes the sentinel. A nil allocator (including
// a typed nil), a missing Run, or a nil Map is an error before any
// reservation is taken. Ledger errors from a are returned unchanged
// (I-AI).
func Allocate(ctx context.Context, a Allocator, run *Run, m *Map, name string) (string, error) {
	if err := checkAllocator(a); err != nil {
		return "", err
	}
	if run == nil || run.id == "" {
		return "", fmt.Errorf("parties: run is required")
	}
	if m == nil {
		return "", fmt.Errorf("parties: map is required")
	}
	hint, err := run.Hint(name)
	if err != nil {
		return "", err
	}
	if err := m.reserve(name); err != nil {
		return "", err
	}
	defer m.release(name)
	party, err := a.AllocateParty(ctx, hint)
	if err != nil {
		return "", err
	}
	if err := m.bind(name, party); err != nil {
		return "", err
	}
	return party, nil
}
