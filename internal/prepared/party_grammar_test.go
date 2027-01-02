// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive"
)

// grammarPayload builds one node of the given kind whose party lists all
// hold "alice", except the list named by field, which holds bad instead.
// field is one of signatories, stakeholders, acting_parties,
// choice_observers, key_maintainers or act_as.
func grammarPayload(kind, field, bad string) []byte {
	pick := func(name string) string {
		if name == field {
			return bad
		}
		return "alice"
	}
	key := func(n protowire.Number) fld {
		return sub(n, msg(sub(1, msg()), strs(2, pick("key_maintainers"))))
	}
	var arm protowire.Number
	var fs []fld
	switch kind {
	case "create":
		arm = 1
		fs = []fld{str(1, "2.1"), str(2, "#c1"), str(3, "keys"), sub(4, ident3("pkg1", "Keys", "Asset")),
			strs(6, pick("signatories")), strs(7, pick("stakeholders")), key(8)}
	case "fetch":
		arm = 2
		fs = []fld{str(1, "2.1"), str(2, "#c1"), str(3, "keys"), sub(4, ident3("pkg1", "Keys", "Asset")),
			strs(5, pick("signatories")), strs(6, pick("stakeholders")), strs(7, pick("acting_parties")), key(9)}
	case "exercise":
		arm = 3
		fs = []fld{str(1, "2.1"), str(2, "#c1"), str(3, "keys"), sub(4, ident3("pkg1", "Keys", "Asset")),
			strs(5, pick("signatories")), strs(6, pick("stakeholders")), strs(7, pick("acting_parties")),
			str(9, "Touch"), strs(14, pick("choice_observers")), key(15)}
	case "query_by_key":
		arm = 5
		fs = []fld{str(1, "2.1"), str(2, "keys"), sub(3, ident3("pkg1", "Keys", "Asset")), vint(4, 1), key(5)}
	default:
		panic("unknown node kind " + kind)
	}
	actAs := "alice"
	if field == "act_as" {
		actAs = bad
	}
	md := msg(sub(2, msg(strs(1, actAs), str(2, "cmd-1"))), str(3, "sync::1"))
	return prepared(damlTx("2.1", []string{"0"}, node("0", v1node(arm, msg(fs...)))), md)
}

// TestDecodePartyGrammar checks every party field of every node kind
// against the Daml-LF party grammar: malformed values fail decoding with
// no tree, and boundary-valid values still decode.
func TestDecodePartyGrammar(t *testing.T) {
	bad := []struct{ name, value string }{
		{"empty", ""},
		{"spaces only", "   "},
		{"nbsp", "alice\u00a0"},
		{"zero-width space", "\u200b"},
		{"zero-width beside a name", "alice\u200b"},
		{"non-ascii", "alíce"},
		{"dot", "a.b"},
		{"at sign", "a@b"},
		{"slash", "a/b"},
		{"length 256", strings.Repeat("p", 256)},
	}
	good := []struct{ name, value string }{
		{"length 255", strings.Repeat("p", 255)},
		{"colon", "Alice::1220abcd"},
		{"minus", "a-b"},
		{"underscore", "a_b"},
		{"inner space", "a b"},
	}
	fields := map[string][]string{
		"create":       {"signatories", "stakeholders", "key_maintainers"},
		"fetch":        {"signatories", "stakeholders", "acting_parties", "key_maintainers"},
		"exercise":     {"signatories", "stakeholders", "acting_parties", "choice_observers", "key_maintainers"},
		"query_by_key": {"key_maintainers"},
	}
	for _, hs := range []interactive.HashingSchemeVersion{v2, v3} {
		for kind, names := range fields {
			for _, f := range append(append([]string{}, names...), "act_as") {
				for _, b := range bad {
					tr, err := Decode(grammarPayload(kind, f, b.value), hs)
					if err == nil || tr != nil {
						t.Errorf("%s %s %s %s: accepted %q", hs, kind, f, b.name, b.value)
					}
				}
				for _, g := range good {
					tr, err := Decode(grammarPayload(kind, f, g.value), hs)
					if err != nil || tr == nil {
						t.Errorf("%s %s %s %s: rejected %q: %v", hs, kind, f, g.name, g.value, err)
					}
				}
			}
		}
	}
}
