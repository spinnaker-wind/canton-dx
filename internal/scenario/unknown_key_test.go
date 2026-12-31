// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"strings"
	"testing"
)

// TestUnknownKeyNamesTheKey pins the unknown-key message: it names the
// refused key (cleaned and quoted) and lists the keys that are allowed
// at that position, and the source line, so an author can fix a typo
// such as "actAS" for "actAs" without guessing.
func TestUnknownKeyNamesTheKey(t *testing.T) {
	t.Parallel()
	rows := []struct{ yaml, want string }{
		{"version: \"1\"\nname: x\ndars: [a.dar]\nparties: [Alice]\nsteps:\n  - id: a\n    actAS: [Alice]\n    create: {template: \"M:T\", args: {}}\n",
			`scenario: unknown YAML key: "actAS"; allowed keys here: id, actAs, create, exercise, disclose, expect; line 7`},
		{"version: \"1\"\nname: x\ndars: [a.dar]\nparty: [Alice]\n",
			`scenario: unknown YAML key: "party"; allowed keys here: version, name, dars, participants, parties, steps, invariants; line 4`},
	}
	for _, r := range rows {
		_, err := (YAMLLoader{}).Parse([]byte(r.yaml))
		if !errors.Is(err, ErrUnknownField) || err.Error() != r.want {
			t.Errorf("got %q, want %q", err, r.want)
		}
	}
}

// TestUnknownKeyCleansTheKey pins that a key holding control or
// bidirectional characters is escaped in the message.
func TestUnknownKeyCleansTheKey(t *testing.T) {
	t.Parallel()
	in := "version: \"1\"\nname: x\ndars: [a.dar]\nparties: [Alice]\nsteps:\n  - id: a\n    \"act\\u202eAs\": [Alice]\n    create: {template: \"M:T\", args: {}}\n"
	_, err := (YAMLLoader{}).Parse([]byte(in))
	if !errors.Is(err, ErrUnknownField) || strings.Contains(err.Error(), "\u202e") {
		t.Fatalf("err = %q", err)
	}
}
