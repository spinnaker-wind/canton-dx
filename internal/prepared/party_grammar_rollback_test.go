// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive"
)

// grammarRollbackPayload builds the same node as grammarPayload, but places
// it inside a rollback: root exercise "0" -> rollback "1" -> node "2".
// It shows that the grammar check also runs on rolled-back nodes.
func grammarRollbackPayload(kind, field, bad string) []byte {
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
	return prepared(damlTx("2.1", []string{"0"},
		exerciseNode("0", "#root", "1"),
		rollbackNode("1", "2"),
		node("2", v1node(arm, msg(fs...)))), md)
}

// TestDecodePartyGrammarInsideRollback checks grammar-invalid, non-blank
// parties on nodes inside a rollback, under both hashing schemes. The
// values are a zero-width space (U+200B), a non-ASCII letter and a dot.
// They are placed on signatories, stakeholders, acting parties, choice
// observers and key maintainers. A mutation that skips the grammar check
// inside a rollback but keeps the blank-maintainer check must fail here.
func TestDecodePartyGrammarInsideRollback(t *testing.T) {
	bad := []struct{ name, value string }{
		{"zero-width space", "\u200b"},
		{"name with zero-width space", "alice\u200b"},
		{"non-ascii", "al\u00e9ce"},
		{"dot", "a.b"},
	}
	fields := map[string][]string{
		"create":       {"signatories", "stakeholders", "key_maintainers"},
		"fetch":        {"signatories", "stakeholders", "acting_parties", "key_maintainers"},
		"exercise":     {"signatories", "stakeholders", "acting_parties", "choice_observers", "key_maintainers"},
		"query_by_key": {"key_maintainers"},
	}
	for _, hs := range []interactive.HashingSchemeVersion{v2, v3} {
		for kind, names := range fields {
			for _, f := range names {
				for _, b := range bad {
					tr, err := Decode(grammarRollbackPayload(kind, f, b.value), hs)
					if err == nil || tr != nil {
						t.Errorf("%s rollback %s %s %s: accepted %q", hs, kind, f, b.name, b.value)
						continue
					}
					if !strings.Contains(err.Error(), "invalid") {
						t.Errorf("%s rollback %s %s %s: error %v, want an invalid-party error", hs, kind, f, b.name, err)
					}
				}
				// Control: the same rolled-back node with valid parties decodes.
				tr, err := Decode(grammarRollbackPayload(kind, f, "alice"), hs)
				if err != nil || tr == nil {
					t.Errorf("%s rollback %s %s control: rejected valid parties: %v", hs, kind, f, err)
				}
			}
		}
	}
}
