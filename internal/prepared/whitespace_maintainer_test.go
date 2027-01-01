// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestDecodeRejectsWhitespaceOnlyKeyMaintainer checks that a maintainer
// consisting only of Unicode whitespace is rejected on every keyed node
// kind, under both hashing schemes, as a root and inside a rollback. The
// blank entry is tested alone and beside valid party names.
func TestDecodeRejectsWhitespaceOnlyKeyMaintainer(t *testing.T) {
	type kindCase struct {
		kind  string
		byKey bool
	}
	kinds := []kindCase{
		{kind: "create"},
		{kind: "fetch"}, {kind: "fetch", byKey: true},
		{kind: "exercise"}, {kind: "exercise", byKey: true},
		{kind: "query_by_key"},
	}
	whitespace := []struct {
		name  string
		value string
	}{
		{name: "space", value: " "},
		{name: "several spaces", value: "   "},
		{name: "non-breaking space", value: string(rune(0x00a0))},
		{name: "em space", value: string(rune(0x2003))},
		{name: "ideographic space", value: string(rune(0x3000))},
		{name: "line separator", value: string(rune(0x2028))},
		{name: "next line", value: string(rune(0x0085))},
		{name: "tab", value: string(rune('\t'))},
		{name: "newline", value: string(rune('\n'))},
		{name: "carriage return and newline", value: string([]rune{'\r', '\n'})},
		{name: "mixed whitespace", value: string([]rune{' ', '\t', 0x00a0, '\n'})},
	}
	for _, scheme := range []string{"V2", "V3"} {
		hs := v2
		if scheme == "V3" {
			hs = v3
		}
		for _, k := range kinds {
			for _, rolledBack := range []bool{false, true} {
				id := "0"
				if rolledBack {
					id = "2"
				}
				prefix := fmt.Sprintf("%s/%s/byKey=%t/rollback=%t", scheme, k.kind, k.byKey, rolledBack)
				for _, ws := range whitespace {
					lists := []struct {
						name        string
						maintainers []string
					}{
						{name: "alone", maintainers: []string{ws.value}},
						{name: "after valid", maintainers: []string{"alice", ws.value}},
						{name: "before valid", maintainers: []string{ws.value, "alice"}},
					}
					for _, l := range lists {
						t.Run(prefix+"/"+ws.name+"/"+l.name, func(t *testing.T) {
							tr, err := Decode(emptyMaintainerPayload(k.kind, k.byKey, emptyMaintainerKey(l.maintainers...), rolledBack), hs)
							if err == nil || tr != nil {
								t.Fatalf("Decode accepted maintainers %q: tree=%v err=%v", l.maintainers, tr, err)
							}
							want := fmt.Sprintf("node %q has an empty key maintainer", id)
							if !strings.Contains(err.Error(), want) {
								t.Errorf("error = %v, want it to contain %q", err, want)
							}
						})
					}
				}
				// A name is rejected only when it is entirely whitespace.
				// The decoder keeps any other name exactly as encoded.
				t.Run(prefix+"/non-blank preserved", func(t *testing.T) {
					tr, err := Decode(emptyMaintainerPayload(k.kind, k.byKey, emptyMaintainerKey(" alice "), rolledBack), hs)
					if err != nil || tr == nil {
						t.Fatalf("Decode of a non-blank maintainer: tree=%v err=%v", tr, err)
					}
					n := tr.Roots[0]
					if rolledBack {
						n = n.Children[0].Children[0]
					}
					if !slices.Equal(n.KeyMaintainers, []string{" alice "}) {
						t.Errorf("maintainers = %q, want the original name unchanged", n.KeyMaintainers)
					}
				})
			}
		}
	}
}
