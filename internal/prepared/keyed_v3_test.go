// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive"
)

// TestKeyedCreateV3DecodesVersion2 checks the captured Canton 3.7.4
// prepare response for a keyed create. The participant labels that
// hashing-scheme V3 payload with transaction version "2" and node
// lf_version "2", and it carries the contract key. The decoder must
// accept that form under V3 and keep the key maintainers.
func TestKeyedCreateV3DecodesVersion2(t *testing.T) {
	b, err := os.ReadFile("testdata/keyed-v3/keyed-create-v3.response.json")
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		PreparedTransaction  string `json:"preparedTransaction"`
		HashingSchemeVersion string `json:"hashingSchemeVersion"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.HashingSchemeVersion != "HASHING_SCHEME_VERSION_V3" {
		t.Fatalf("fixture scheme %q, want V3", resp.HashingSchemeVersion)
	}
	raw, err := base64.StdEncoding.DecodeString(resp.PreparedTransaction)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Decode(raw, interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V3)
	if err != nil {
		t.Fatalf("V3 keyed create: %v", err)
	}
	if tree.TransactionVersion != "2" {
		t.Fatalf("transaction version %q, want \"2\"", tree.TransactionVersion)
	}
	if len(tree.Roots) != 1 || tree.Roots[0].Kind != "create" {
		t.Fatalf("roots = %+v, want one create", tree.Roots)
	}
	n := tree.Roots[0]
	if n.LFVersion != "2" {
		t.Fatalf("node lf_version %q, want \"2\"", n.LFVersion)
	}
	if len(n.KeyMaintainers) != 1 {
		t.Fatalf("key maintainers = %v, want the one maintainer", n.KeyMaintainers)
	}
	var buf bytes.Buffer
	if err := Render(&buf, tree); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "key maintainers:") {
		t.Fatalf("render dropped key maintainers:\n%s", buf.String())
	}

	// The same bytes under hashing scheme V2 must stay rejected: "2"
	// is the V3 label, and a keyed node is not prepared under V2.
	if _, err := Decode(raw, interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V2); err == nil {
		t.Fatal("version \"2\" was accepted under hashing scheme V2")
	} else if !strings.Contains(err.Error(), `unsupported transaction version "2"`) {
		t.Fatalf("V2 rejection = %v", err)
	}
}

// TestVersion2DevStillRejectedUnderV3 keeps the existing fail-closed
// labels rejected when the scheme is V3.
// Related limit: docs/scenario-format.md, Explicit choice authorizers (unsupported limit).
func TestVersion2DevStillRejectedUnderV3(t *testing.T) {
	md := metadata()
	payload := prepared(damlTx("2.dev", []string{"0"}, createNode("0", "#0")), md)
	if _, err := Decode(payload, interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V3); err == nil {
		t.Fatal("2.dev was accepted under hashing scheme V3")
	}
}
