// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package selector

import (
	"strings"
	"testing"
)

func TestResolveCreatedReturnsStoredTemplate(t *testing.T) {
	t.Parallel()
	hexID := strings.Repeat("ab", 32)
	s := NewStore()
	if err := s.Put("issue", Outcome{Created: []Created{{
		Template: hexID + ":Main:Iou",
		ID:       "cid-1",
		Aliases:  []string{"#my-pkg:Main:Iou", "Main:Iou"},
	}}}); err != nil {
		t.Fatal(err)
	}
	sel, err := Parse("$issue.created[Main:Iou]")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.ResolveCreated(sel)
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != "cid-1" || c.Template != hexID+":Main:Iou" {
		t.Fatalf("got %+v", c)
	}
	if len(c.Aliases) != 2 {
		t.Fatalf("aliases=%v", c.Aliases)
	}
	c.Aliases[0] = "mutated"
	c2, err := s.ResolveCreated(sel)
	if err != nil {
		t.Fatal(err)
	}
	if c2.Aliases[0] != "#my-pkg:Main:Iou" {
		t.Fatalf("alias copy was mutated: %v", c2.Aliases)
	}

	if _, err := s.ResolveCreated(Sel{Step: "issue", Kind: KindResult}); err == nil {
		t.Fatal("KindResult should be rejected")
	}
	var nilStore *Store
	if _, err := nilStore.ResolveCreated(sel); err == nil {
		t.Fatal("nil store")
	}
}
