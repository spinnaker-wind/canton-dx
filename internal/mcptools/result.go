// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"encoding/json"
	"sort"
)

// MaxResultBytes is the largest serialized result a tool may return:
// 65,536 bytes of JSON (design note section 3.1).
const MaxResultBytes = 65536

// TruncationOrder is the fixed order in which list fields are shortened
// when a serialized result would exceed [MaxResultBytes] (design note
// section 3.1): failures, inconclusive, diagnostics, assertions, the
// per-party event lists, files. A list not named here can never be
// shortened; [Fit] refuses a result that offers one.
var TruncationOrder = []string{"failures", "inconclusive", "diagnostics", "assertions", "events", "files"}

// ListField describes one shortenable list of a result for [Fit].
type ListField struct {
	// Name is one of [TruncationOrder].
	Name string
	// Len is the length of the list as it was before Fit started.
	Len int
	// Keep sets the list to its first n elements of the original list
	// (0 <= n <= Len). Fit may call it several times with different n,
	// so it must slice the original, not the current, list.
	Keep func(n int)
}

// Truncatable is a result that [Fit] can shorten.
type Truncatable interface {
	// TruncatableLists returns the result's shortenable lists. It is
	// called once, before any change.
	TruncatableLists() []ListField
	// SetTruncated sets the result's "truncated" field to true.
	SetTruncated()
}

// EncodeNoTruncate serializes v and returns [CodeTooLarge] if the result is
// over [MaxResultBytes]. It is for results that must never be shortened,
// such as cdx_get_schema (a cut JSON Schema would be an invalid schema). A
// value that cannot be serialized gives [CodeInternal].
func EncodeNoTruncate(v any) ([]byte, *ToolError) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, NewError(CodeInternal)
	}
	if len(b) > MaxResultBytes {
		return nil, NewError(CodeTooLarge)
	}
	return b, nil
}

// Fit serializes v; when the result is over [MaxResultBytes] it sets the
// truncated flag and shortens the lists of v from the end, one list at a
// time in [TruncationOrder], keeping as many leading elements of each
// list as fit, until the result fits. It returns the serialized result.
//
// Errors: [CodeInternal] when v cannot be serialized or offers a list
// name outside [TruncationOrder]; [CodeTooLarge] when the result is still
// too large with every list emptied.
func Fit(v Truncatable) ([]byte, *ToolError) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, NewError(CodeInternal)
	}
	if len(b) <= MaxResultBytes {
		return b, nil
	}
	rank := map[string]int{}
	for i, n := range TruncationOrder {
		rank[n] = i
	}
	lists := v.TruncatableLists()
	for _, l := range lists {
		if _, ok := rank[l.Name]; !ok || l.Keep == nil || l.Len < 0 {
			return nil, NewError(CodeInternal)
		}
	}
	// A stable sort keeps the result's own order among lists of the same
	// name (for example several per-party event lists).
	sort.SliceStable(lists, func(i, j int) bool { return rank[lists[i].Name] < rank[lists[j].Name] })
	v.SetTruncated()
	// fits reports whether v serializes within the cap; it remembers the
	// last fitting encoding in b.
	fits := func() (bool, *ToolError) {
		enc, err := json.Marshal(v)
		if err != nil {
			return false, NewError(CodeInternal)
		}
		if len(enc) <= MaxResultBytes {
			b = enc
			return true, nil
		}
		return false, nil
	}
	if ok, terr := fits(); terr != nil || ok {
		return b, terr
	}
	for _, l := range lists {
		// Empty this list first; if the result still does not fit, move on
		// to the next list with this one left empty.
		l.Keep(0)
		ok, terr := fits()
		if terr != nil {
			return nil, terr
		}
		if !ok {
			continue
		}
		// It fits with this list empty: binary-search the largest prefix
		// that still fits. lo always fits, hi never does.
		lo, hi := 0, l.Len
		for hi-lo > 1 {
			mid := lo + (hi-lo)/2
			l.Keep(mid)
			ok, terr := fits()
			if terr != nil {
				return nil, terr
			}
			if ok {
				lo = mid
			} else {
				hi = mid
			}
		}
		l.Keep(lo)
		if _, terr := fits(); terr != nil {
			return nil, terr
		}
		return b, nil
	}
	return nil, NewError(CodeTooLarge)
}
