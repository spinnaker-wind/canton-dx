// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package selector

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// maxSelectorLen is the Parse input cap. Longer input is
// rejected with a short error and is never echoed into the message,
// so a 1 MiB typo cannot inflate logs or JUnit reasons.
const maxSelectorLen = 512

// maxEcho is the cap, in bytes, on text interpolated into errors
// with %q. clip appends truncMark when it shortens a value.
const maxEcho = 64

// truncMark is appended by clip when a value is longer than maxEcho.
// It is a single Unicode ellipsis, distinct from a truncated ASCII
// letter, so tests and readers can see that shortening happened.
const truncMark = "…"

// MaxStepID is the maximum length of a step identifier, in bytes.
// It matches parties.MaxHintLen: long enough for a readable
// name such as alice-double-spend, short enough that a selector like
// $id.created[Module:Entity]#N stays well under maxSelectorLen.
const MaxStepID = 128

// clip shortens s for interpolation into an error. Inputs at or
// under maxEcho are returned unchanged; longer inputs are cut to
// maxEcho bytes and given truncMark. The result is meant to be used
// with %q, which still escapes control and ANSI bytes.
func clip(s string) string {
	if len(s) <= maxEcho {
		return s
	}
	return s[:maxEcho] + truncMark
}

// Kind is the selector form after Parse. It is an integer enum so a
// typo cannot be stored as an unexpected string, and so a switch in
// Resolve can have a default that rejects a zero value used by
// mistake.
type Kind int

const (
	// KindCreated is $step.created[Template] or $step.created[Template]#N.
	// N is 1-based; omitting the #N suffix means N=1 (the first match).
	KindCreated Kind = iota
	// KindResult is $step.result. A string exercise result is returned
	// unquoted; a non-string JSON result is not a contract id.
	KindResult
)

// Sel is a parsed typed selector. It is a value type: Parse never
// returns a pointer, and Store methods take Sel by value so a caller
// cannot mutate the stored parse after the call starts.
type Sel struct {
	// Step is the step id between '$' and the first '.', already
	// checked by ValidStep. It is the key Store uses in Put/Resolve.
	Step string
	// Kind is KindCreated or KindResult. Any other value is rejected
	// by Resolve and ResolveValue.
	Kind Kind
	// Template is the Module:Entity (or package-qualified) text
	// inside [ ] for KindCreated. It is the raw input, not yet
	// Normalize'd; matching normalizes both sides. Empty for KindResult.
	Template string
	// N is the 1-based occurrence of Template in the step's created
	// events. Parse sets it to 1 when the caller omits #N. Values
	// less than 1 are rejected by Resolve.
	N int
}

// isLetter reports whether c is an ASCII letter. Daml identifiers
// and this package's step ids are ASCII-only by design (no lookalikes).
func isLetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// isStepByte reports whether c may appear after the first letter of
// a step id: ASCII letters, digits, underscore, or hyphen.
func isStepByte(c byte) bool {
	return isLetter(c) || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

// ValidStep reports whether id is a legal step identifier: non-empty,
// at most MaxStepID bytes, starting with an ASCII letter, and
// continuing with isStepByte only. The runner calls this on every
// step before any ledger allocate or submit. Parse and Store.Put
// use the same rule so a selector cannot name a step the runner would
// refuse to record.
func ValidStep(id string) bool {
	if id == "" || len(id) > MaxStepID || !isLetter(id[0]) {
		return false
	}
	for i := 1; i < len(id); i++ {
		if !isStepByte(id[i]) {
			return false
		}
	}
	return true
}

// digitsOnly reports whether s is a non-empty string of ASCII digits.
// It is used to reject positional $step.created[0] without treating
// a template like "-1" as a position.
func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isIdent reports whether s is a Daml-LF identifier: an ASCII letter
// followed by letters, digits, or underscore. Hyphens are not allowed
// in identifiers (they are allowed in package names).
func isIdent(s string) bool {
	if s == "" || !isLetter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isLetter(c) && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// isDottedModule reports whether s is Ident(.Ident)*. A trailing or
// doubled dot fails, as does an empty segment.
func isDottedModule(s string) bool {
	if s == "" {
		return false
	}
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '.' {
			if !isIdent(s[start:i]) {
				return false
			}
			start = i + 1
		}
	}
	return true
}

// isHexPkgID reports whether s is a Daml package id in the canonical
// 64-character lowercase hex form. Shorter hex strings such as
// "cafe" or "deadbeef" are not package ids; they are treated as
// package names so Normalize can add the '#' JSON API v2 prefix.
func isHexPkgID(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// isPkgName reports whether s is a Daml package name: a letter,
// then letters, digits, '_' or '-', with no trailing hyphen and no
// consecutive hyphens. This rule is relaxed only if a real package
// on a ledger needs it.
func isPkgName(s string) bool {
	if s == "" || !isLetter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		ok := isLetter(c) || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return false
		}
		if c == '-' && s[i-1] == '-' {
			return false
		}
	}
	return s[len(s)-1] != '-'
}

// validTemplate reports whether s is Module:Entity or [#]pkg:Module:Entity.
// Module may be dotted. A package qualifier is a 64-char lowercase hex
// package id or a package name; '#' is allowed only as the leading
// character and then pkg must be a name (JSON API v2 package-name form).
func validTemplate(s string) bool {
	rest := s
	hashed := false
	if strings.HasPrefix(s, "#") {
		hashed = true
		rest = s[1:]
		if rest == "" {
			return false
		}
	}
	parts := strings.Split(rest, ":")
	switch len(parts) {
	case 2:
		if hashed {
			return false
		}
		return isDottedModule(parts[0]) && isIdent(parts[1])
	case 3:
		pkg, mod, ent := parts[0], parts[1], parts[2]
		if !isDottedModule(mod) || !isIdent(ent) {
			return false
		}
		if hashed {
			return isPkgName(pkg)
		}
		return isHexPkgID(pkg) || isPkgName(pkg)
	default:
		return false
	}
}

// Normalize rewrites a package-name-qualified template to the JSON
// API v2 form (#name:Module:Entity). A 64-character hex package id
// and a Module:Entity short form are left unchanged. Both sides of
// a Store match should go through Normalize so "my-pkg:Main:Iou" and
// "#my-pkg:Main:Iou" compare equal. A short hex string such as
// "cafe" is a name, not a package id, and therefore gains '#'.
func Normalize(tmpl string) string {
	if tmpl == "" || strings.HasPrefix(tmpl, "#") {
		return tmpl
	}
	parts := strings.Split(tmpl, ":")
	if len(parts) != 3 {
		return tmpl
	}
	if isHexPkgID(parts[0]) {
		return tmpl
	}
	if isPkgName(parts[0]) && isDottedModule(parts[1]) && isIdent(parts[2]) {
		return "#" + tmpl
	}
	return tmpl
}

// shortForm returns the Module:Entity tail of a template id, or ""
// if the id does not have two or three colon-separated segments whose
// last two parts are a valid dotted module and identifier. A single
// leading '#' (JSON API v2 package-name form) is stripped first, so
// both #name:Module:Entity and <64-hex>:Module:Entity reduce to
// Module:Entity. That is how a ledger event whose templateId is a
// 64-hex package id is still matched by $step.created[Module:Entity].
//
// shortForm does not validate the package qualifier. After the one
// leading '#' is removed, a '#' that remains in the package segment
// is ignored: "##pkg:Mod:Ent" and "pkg#x:Mod:Ent" both return
// "Mod:Ent". Callers that need a well-formed template should use
// validTemplate or Parse, not shortForm alone.
func shortForm(tmpl string) string {
	// strings.TrimPrefix drops at most one leading '#' and is a
	// no-op when that prefix is absent. That is the same as the
	// old HasPrefix-then-s=s[1:] form (staticcheck S1017).
	// A second '#' or a '#' in the middle of the package segment
	// is not stripped here and is not rejected here; see the
	// function comment.
	s := strings.TrimPrefix(tmpl, "#")
	parts := strings.Split(s, ":")
	switch len(parts) {
	case 2:
		if isDottedModule(parts[0]) && isIdent(parts[1]) {
			return parts[0] + ":" + parts[1]
		}
	case 3:
		if isDottedModule(parts[1]) && isIdent(parts[2]) {
			return parts[1] + ":" + parts[2]
		}
	}
	return ""
}

// AliasesFor returns the alternate forms a created event may be
// selected by, given the event's templateId and the optional
// packageName that JSON API v2 created events carry. The
// primary, Normalize'd templateId is not included; the runner stores
// that on Created.Template. A package name produces
// #name:Module:Entity; the short Module:Entity form is always added
// when it differs from the primary id. Unknown or invalid package
// names are ignored rather than stored as aliases.
func AliasesFor(templateID, packageName string) []string {
	tmpl := Normalize(templateID)
	short := shortForm(tmpl)
	seen := map[string]struct{}{tmpl: {}}
	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		s = Normalize(s)
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if isPkgName(packageName) && short != "" {
		add("#" + packageName + ":" + short)
	}
	add(short)
	return out
}

// createdMatches reports whether a stored created event should be
// counted for a selector whose Normalize'd template is want. The
// event matches if its Template, any Alias, or the derived short
// form equals want after Normalize. Deriving the short form here
// means a caller that stored a 64-hex template id without filling
// Aliases still matches $step.created[Module:Entity].
func createdMatches(c Created, want string) bool {
	if Normalize(c.Template) == want {
		return true
	}
	if s := shortForm(c.Template); s != "" && Normalize(s) == want {
		return true
	}
	for _, a := range c.Aliases {
		if Normalize(a) == want {
			return true
		}
	}
	return false
}

// Parse parses a typed selector. The input must be at most
// maxSelectorLen bytes and start with '$'. Positional forms such as
// $step.created[0] fail with "positional index not allowed"; a
// template that is not a valid Daml shape (including "-1") fails
// with "invalid template" so the positional check cannot be bypassed.
// On success, KindCreated selectors have N >= 1 and a raw Template;
// KindResult selectors have an empty Template and N == 0.
func Parse(s string) (Sel, error) {
	if len(s) > maxSelectorLen {
		return Sel{}, fmt.Errorf("selector: input too long")
	}
	if s == "" || s[0] != '$' {
		return Sel{}, fmt.Errorf("selector: missing $ prefix")
	}
	body := s[1:]
	dot := strings.IndexByte(body, '.')
	if dot <= 0 {
		return Sel{}, fmt.Errorf("selector: expected .created or .result")
	}
	step := body[:dot]
	if !ValidStep(step) {
		return Sel{}, fmt.Errorf("selector: invalid step id")
	}
	rest := body[dot+1:]
	if rest == "result" {
		return Sel{Step: step, Kind: KindResult}, nil
	}
	const head = "created["
	if !strings.HasPrefix(rest, head) {
		return Sel{}, fmt.Errorf("selector: expected .created or .result")
	}
	rest = rest[len(head):]
	end := strings.IndexByte(rest, ']')
	if end < 0 {
		return Sel{}, fmt.Errorf("selector: unclosed [")
	}
	tmpl := rest[:end]
	after := rest[end+1:]
	if tmpl == "" {
		return Sel{}, fmt.Errorf("selector: empty template")
	}
	if digitsOnly(tmpl) {
		return Sel{}, fmt.Errorf("selector: positional index not allowed")
	}
	if !validTemplate(tmpl) {
		return Sel{}, fmt.Errorf("selector: invalid template %q", clip(tmpl))
	}
	n := 1
	if after != "" {
		if after[0] != '#' || len(after) < 2 {
			return Sel{}, fmt.Errorf("selector: invalid index")
		}
		idx := after[1:]
		if idx[0] == '0' || !digitsOnly(idx) {
			return Sel{}, fmt.Errorf("selector: invalid index")
		}
		v, err := strconv.Atoi(idx)
		if err != nil || v < 1 {
			return Sel{}, fmt.Errorf("selector: invalid index")
		}
		n = v
	}
	return Sel{Step: step, Kind: KindCreated, Template: tmpl, N: n}, nil
}

// Created is one contract created by a step, in appearance order.
// Later $step.created[Template]#N indexes into the subset that
// matches Template, not into the whole slice.
type Created struct {
	// Template is the primary template id as stored, usually the
	// Normalize'd templateId from the ledger event. Matching also
	// considers Aliases and the derived Module:Entity short form.
	Template string
	// ID is the ledger contract id. It is the value Resolve returns.
	ID string
	// Aliases are alternate template ids that should match this
	// contract, typically #packageName:Module:Entity when the
	// ledger event carried a 64-hex templateId plus a packageName.
	// Store.Put copies this slice so the caller can reuse it.
	Aliases []string
}

// Outcome is what a step left behind for later selectors. Result and
// ResultJSON are mutually exclusive: a JSON string exercise result is
// unquoted into Result; any other JSON value is kept in
// ResultJSON so it can be substituted as raw JSON in arguments, but
// not used as a contract id.
type Outcome struct {
	// Created is the contracts this step created, in event order.
	// Store.Put copies the slice and each Aliases slice.
	Created []Created
	// Result is the unquoted string exercise result, or empty when
	// the step had no string result. An empty Result with a nil
	// ResultJSON is treated as "no result" by Resolve.
	Result string
	// ResultJSON is a non-string JSON exercise result (object,
	// array, number, or bool). Store.Put copies the bytes. A
	// non-nil value must be json.Valid complete JSON;
	// a nil value still means "no non-string result". When this
	// field is non-empty, Resolve rejects KindResult as
	// "not a string" and ResolveValue returns a copy of the bytes
	// as json.RawMessage.
	ResultJSON json.RawMessage
}

// Store maps step ids to outcomes. It is safe for concurrent use.
// The zero value is usable: Put lazily allocates the map. A nil
// *Store is rejected by Put, Resolve, and ResolveValue.
type Store struct {
	// mu guards steps. Resolve takes a read lock; Put takes a write lock.
	mu sync.RWMutex
	// steps is keyed by ValidStep ids. Entries are never overwritten;
	// a second Put for the same id is an error.
	steps map[string]Outcome
}

// NewStore returns an empty step store with an allocated map. Callers
// may also use new(Store) or Store{}; Put will create the map.
func NewStore() *Store {
	return &Store{steps: make(map[string]Outcome)}
}

// copyCreated returns a deep copy of in: a new slice, and a new
// Aliases slice on each element that has one. A nil input stays nil
// so a stored Outcome does not grow an empty slice.
func copyCreated(in []Created) []Created {
	if in == nil {
		return nil
	}
	out := append([]Created(nil), in...)
	for i := range out {
		if out[i].Aliases != nil {
			out[i].Aliases = append([]string(nil), out[i].Aliases...)
		}
	}
	return out
}

// Put records an outcome for a step id. The id must be a ValidStep
// and must not already be in the store. The Created slice, each
// Aliases slice, and ResultJSON are copied so the caller can mutate
// its buffers after Put without changing later Resolve results
// (the copy covers the later-added fields too). A nil store is an error.
//
// A non-nil ResultJSON must be json.Valid (a complete JSON
// value). The only producer today is the runner's decoder, and
// json.Marshal later re-validates, but a future producer could
// otherwise store truncated or junk bytes that ResolveValue would
// hand to substitution. A nil ResultJSON is still "no non-string
// result". The invalid bytes are not echoed in the error.
func (s *Store) Put(id string, o Outcome) error {
	if s == nil {
		return fmt.Errorf("selector: store is required")
	}
	if !ValidStep(id) {
		return fmt.Errorf("selector: invalid step id")
	}
	if o.ResultJSON != nil && !json.Valid(o.ResultJSON) {
		return fmt.Errorf("selector: step %q ResultJSON is not valid JSON", clip(id))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.steps == nil {
		s.steps = make(map[string]Outcome)
	}
	if _, ok := s.steps[id]; ok {
		return fmt.Errorf("selector: step %q already recorded", clip(id))
	}
	o.Created = copyCreated(o.Created)
	if o.ResultJSON != nil {
		o.ResultJSON = append(json.RawMessage(nil), o.ResultJSON...)
	}
	s.steps[id] = o
	return nil
}

// lookup returns the stored outcome for sel.Step. The caller must
// already hold at least a read lock. A missing step is an error;
// the error text echoes a clipped step id.
func (s *Store) lookup(sel Sel) (Outcome, error) {
	o, ok := s.steps[sel.Step]
	if !ok {
		return Outcome{}, fmt.Errorf("selector: unknown step %q", clip(sel.Step))
	}
	return o, nil
}

// isShortTemplate reports whether tmpl, after Normalize, is the
// Module:Entity short form with no package qualifier. Those are the
// selectors this package treats as cross-package-ambiguous: a qualified
// selector such as #name:Module:Entity or <64-hex>:Module:Entity
// already names one package and is not subject to that check.
func isShortTemplate(tmpl string) bool {
	n := Normalize(tmpl)
	s := shortForm(n)
	return s != "" && s == n
}

// packageOf returns a comparison key for the package qualifier of
// tmpl, or "" when tmpl has no qualifier (the short Module:Entity
// form). A package-name form, with or without the leading '#',
// becomes "#name" so the two spellings compare equal. A 64-hex
// package id with no '#' is returned as the hex itself.
//
// A leading '#' means package-name form, even when the name
// happens to be 64 lowercase hex characters. The 64-hex test is
// not applied to a '#'-prefixed qualifier, so
// packageOf("#"+hex+":Module:Entity") is "#"+hex and
// packageOf(hex+":Module:Entity") is hex. Those are different
// packages: a short selector that matches both is an error
// rather than silently first-wins. A '#'-prefixed qualifier that
// is neither a package name nor 64-hex still yields "".
func packageOf(tmpl string) string {
	n := Normalize(tmpl)
	hashed := strings.HasPrefix(n, "#")
	s := strings.TrimPrefix(n, "#")
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return ""
	}
	// A leading '#' is JSON API v2 package-name form. Do not run
	// isHexPkgID first: that would collapse a 64-hex *name* with a
	// package whose id is that same hex.
	if hashed {
		if isPkgName(parts[0]) || isHexPkgID(parts[0]) {
			return "#" + parts[0]
		}
		return ""
	}
	if isHexPkgID(parts[0]) {
		return parts[0]
	}
	if isPkgName(parts[0]) {
		return "#" + parts[0]
	}
	return ""
}

// packageKey returns a comparison key for the package that produced
// created event c. A package-name form (#name) is preferred when
// Template or any Alias carries one, so a 64-hex templateId plus a
// packageName alias is treated as the same package as
// #name:Module:Entity. Otherwise a 64-hex package id is used.
// A purely short Module:Entity form with no qualifier yields "".
//
// Two different hex ids that share a packageName therefore
// share a packageKey; a short selector first-wins and a hex-qualified
// selector still separates the versions. The same hex id with
// a name on only one event yields two keys ("#name" vs the hex) and
// a short selector fails closed. A letter-leading 64-hex
// packageName is a name, so the same rules apply to those names.
func packageKey(c Created) string {
	var hex string
	ids := make([]string, 0, 1+len(c.Aliases))
	ids = append(ids, c.Template)
	ids = append(ids, c.Aliases...)
	for _, t := range ids {
		k := packageOf(t)
		if k == "" {
			continue
		}
		if strings.HasPrefix(k, "#") {
			return k
		}
		if hex == "" {
			hex = k
		}
	}
	return hex
}

// uniquePackageCount is the number of distinct packageKey values in
// keys, including the empty key used for an event with no qualifier.
func uniquePackageCount(keys []string) int {
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		seen[k] = struct{}{}
	}
	return len(seen)
}

// resolveCreated returns the Nth contract id (1-based) whose template
// matches sel.Template, including aliases and the short form.
// A short selector (Module:Entity only) that matches created events
// from more than one package is an error, even with an explicit #N.
// The caller must then use a package-qualified template.
// The check runs after the match list is built and before the index
// is applied, so a typo of #99 on an ambiguous short selector is
// reported as the cross-package error, not as "missing #99".
func resolveCreated(o Outcome, sel Sel) (string, error) {
	c, err := matchCreated(o, sel)
	if err != nil {
		return "", err
	}
	return c.ID, nil
}

// matchCreated returns the Nth Created record that matches sel,
// applying the same package-id and short-selector rules as resolveCreated. Aliases
// are copied so the caller can mutate the slice.
func matchCreated(o Outcome, sel Sel) (Created, error) {
	if sel.N < 1 || sel.Template == "" {
		return Created{}, fmt.Errorf("selector: invalid created selector")
	}
	want := Normalize(sel.Template)
	var hits []Created
	var pkgs []string
	for _, c := range o.Created {
		if createdMatches(c, want) {
			hits = append(hits, c)
			pkgs = append(pkgs, packageKey(c))
		}
	}
	if len(hits) == 0 {
		return Created{}, fmt.Errorf("selector: unknown template %q", clip(sel.Template))
	}
	if isShortTemplate(sel.Template) && uniquePackageCount(pkgs) > 1 {
		return Created{}, fmt.Errorf("selector: short template %q matches more than one package", clip(sel.Template))
	}
	if sel.N > len(hits) {
		return Created{}, fmt.Errorf("selector: missing #%d", sel.N)
	}
	c := hits[sel.N-1]
	if c.Aliases != nil {
		c.Aliases = append([]string(nil), c.Aliases...)
	}
	return c, nil
}

// ResolveCreated returns the matched Created record for a
// KindCreated selector, including the stored Template and a copy
// of Aliases. The runner uses this so an exercise with a
// short $step.created[Module:Entity] selector can send the
// contract's full templateId to the ledger. Other kinds, a nil
// store, or a failed lookup are an error.
func (s *Store) ResolveCreated(sel Sel) (Created, error) {
	if s == nil {
		return Created{}, fmt.Errorf("selector: store is required")
	}
	if sel.Kind != KindCreated {
		return Created{}, fmt.Errorf("selector: not a created selector")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, err := s.lookup(sel)
	if err != nil {
		return Created{}, err
	}
	return matchCreated(o, sel)
}

// Resolve returns the contract id or the unquoted string result for
// sel. For KindResult, a missing result or a ResultJSON-only outcome
// is an error: non-string results must not be used as contract ids.
// Use ResolveValue to obtain the raw JSON. A nil store is an
// error. Matching for KindCreated goes through Normalize and aliases.
func (s *Store) Resolve(sel Sel) (string, error) {
	v, err := s.ResolveValue(sel)
	if err != nil {
		return "", err
	}
	str, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("selector: step %q result is not a string", clip(sel.Step))
	}
	return str, nil
}

// ResolveValue is like Resolve, but KindResult with a non-string
// JSON value returns a copy of ResultJSON as json.RawMessage instead
// of an error. The runner uses this when substituting a
// result into create/exercise arguments, and still uses Resolve (or
// a string type-assert) when the value must be a contract id.
// KindCreated always returns a string contract id.
func (s *Store) ResolveValue(sel Sel) (any, error) {
	if s == nil {
		return nil, fmt.Errorf("selector: store is required")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, err := s.lookup(sel)
	if err != nil {
		return nil, err
	}
	switch sel.Kind {
	case KindResult:
		if len(o.ResultJSON) > 0 {
			return append(json.RawMessage(nil), o.ResultJSON...), nil
		}
		if o.Result == "" {
			return nil, fmt.Errorf("selector: step %q has no result", clip(sel.Step))
		}
		return o.Result, nil
	case KindCreated:
		return resolveCreated(o, sel)
	default:
		return nil, fmt.Errorf("selector: invalid kind")
	}
}
