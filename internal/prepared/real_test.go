// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

// real_test.go: H-1 item 9 (plan M-7). It drives the decoder with the REAL Daml SDK 3.7.4
// prepare responses captured by the M3 S0 spike (testdata/real/sdk-3.7.4/, see its README.md)
// and compares the result with expected.json, a hand-written oracle derived from the
// submitted commands and the Daml template, never from decoder output.
//
// What is compared. The oracle names parties "Alice" and "Bob"; provenance.json maps them
// to the real party ids of that run. For each row with a "decoded" oracle the test checks
// the hashing scheme, the command id, the acting parties, the root and node counts and,
// per node, kind, package name, module and entity of the template, signatories and
// stakeholders. The Tree does not expose the create arguments or the synchronizer id, so
// the oracle's "arguments" and metadata.synchronizerId are not compared (the decoder
// behaviour reviewed under H-1 is not changed to expose them); this is stated, not hidden.
// The two HTTP 400 rows carry no preparedTransaction and must stay that way. The V4 row
// must be rejected: the decoder accepts only V2 and V3 (plan H-1).
//
// The fixture files are also checked against the sha256 values in provenance.json, so a
// silently edited fixture fails here. Missing fixtures, a missing oracle row or a row
// count that is not the expected 7 are failures, never skips.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive"
)

const realDir = "testdata/real/sdk-3.7.4"

// realOracleRows is the number of rows in expected.json at capture time (5 decoded, 2 errors).
const (
	realOracleRows   = 7
	realDecodedRows  = 5
	realErrorRows    = 2
	realRejectedRows = 1 // the V4 row, which is also one of the 5 decoded-oracle rows
)

type realNode struct {
	Kind         string   `json:"kind"`
	PackageName  string   `json:"packageName"`
	Module       string   `json:"module"`
	Entity       string   `json:"entity"`
	Signatories  []string `json:"signatories"`
	Stakeholders []string `json:"stakeholders"`
}

type realRow struct {
	CommandID             string   `json:"commandId"`
	ActAs                 []string `json:"actAs"`
	ExpectHTTP            int      `json:"expectHttp"`
	ExpectedHashingScheme string   `json:"expectedHashingScheme"`
	ExpectedErrorCode     string   `json:"expectedErrorCode"`
	Decoded               *struct {
		HashingSchemeVersion string `json:"hashingSchemeVersion"`
		Metadata             struct {
			SubmitterInfo struct {
				ActAs     []string `json:"actAs"`
				CommandID string   `json:"commandId"`
			} `json:"submitterInfo"`
		} `json:"metadata"`
		Roots int        `json:"roots"`
		Nodes []realNode `json:"nodes"`
	} `json:"decoded"`
}

func realReadJSON(t *testing.T, name string, v any) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(realDir, name))
	if err != nil {
		t.Fatalf("real fixture %s: %v", name, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("real fixture %s: %v", name, err)
	}
	return b
}

// realSorted maps oracle names (Alice, Bob) to the run's party ids and sorts the result.
func realSorted(names []string, parties map[string]string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		id, ok := parties[n]
		if !ok {
			id = n // not a party name: compare literally
		}
		out[i] = id
	}
	sort.Strings(out)
	return out
}

func realEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRealFixtures(t *testing.T) {
	var oracle struct {
		Schema string             `json:"schema"`
		Rows   map[string]realRow `json:"rows"`
	}
	realReadJSON(t, "expected.json", &oracle)
	var prov struct {
		Parties map[string]string `json:"parties"`
		Files   map[string]string `json:"files"`
	}
	realReadJSON(t, "provenance.json", &prov)
	if oracle.Schema != "cdx-s0-expected/v1" {
		t.Fatalf("unexpected oracle schema %q", oracle.Schema)
	}
	if len(oracle.Rows) != realOracleRows {
		t.Fatalf("oracle has %d rows, want %d: the fixtures changed, review this test", len(oracle.Rows), realOracleRows)
	}
	if prov.Parties["Alice"] == "" || prov.Parties["Bob"] == "" {
		t.Fatal("provenance.json has no party ids for Alice and Bob")
	}

	// Every captured file still has the sha256 recorded in provenance.json.
	for name, want := range prov.Files {
		b, err := os.ReadFile(filepath.Join(realDir, name))
		if err != nil {
			t.Fatalf("provenance lists %s: %v", name, err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s: sha256 %s, provenance.json says %s", name, got, want)
		}
	}
	// Every response file has an oracle row and vice versa.
	resp, _ := filepath.Glob(filepath.Join(realDir, "*.response.json"))
	if len(resp) != realOracleRows {
		t.Fatalf("%d response files, want %d", len(resp), realOracleRows)
	}
	for _, p := range resp {
		row := strings.TrimSuffix(filepath.Base(p), ".response.json")
		if _, ok := oracle.Rows[row]; !ok {
			t.Errorf("response %s has no oracle row", row)
		}
	}

	names := make([]string, 0, len(oracle.Rows))
	for k := range oracle.Rows {
		names = append(names, k)
	}
	sort.Strings(names)
	var decoded, errRows, rejected int
	for _, name := range names {
		row := oracle.Rows[name]
		t.Run(name, func(t *testing.T) {
			var resp struct {
				PreparedTransaction  string `json:"preparedTransaction"`
				HashingSchemeVersion string `json:"hashingSchemeVersion"`
				Code                 string `json:"code"`
			}
			realReadJSON(t, name+".response.json", &resp)
			if row.ExpectHTTP != 200 {
				errRows++
				if resp.PreparedTransaction != "" {
					t.Fatal("an HTTP 400 fixture carries a preparedTransaction")
				}
				if resp.Code != row.ExpectedErrorCode {
					t.Fatalf("error code %q, oracle says %q", resp.Code, row.ExpectedErrorCode)
				}
				return
			}
			if resp.HashingSchemeVersion != row.ExpectedHashingScheme {
				t.Fatalf("response scheme %q, oracle says %q", resp.HashingSchemeVersion, row.ExpectedHashingScheme)
			}
			if row.Decoded == nil {
				t.Fatal("HTTP 200 row without a decoded oracle")
			}
			if row.ExpectedHashingScheme == "HASHING_SCHEME_VERSION_V4" {
				// The decoder accepts only V2 and V3: the real V4 response is a rejection input.
				rejected++
				if _, err := ParseHashingScheme(resp.HashingSchemeVersion); err == nil {
					t.Fatal("ParseHashingScheme accepted V4")
				}
				tr, err := DecodeBase64(resp.PreparedTransaction, interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V4)
				if err == nil || tr != nil {
					t.Fatalf("DecodeBase64 accepted V4: tree=%v err=%v", tr, err)
				}
				return
			}
			decoded++
			sc, err := ParseHashingScheme(resp.HashingSchemeVersion)
			if err != nil {
				t.Fatal(err)
			}
			tr, err := DecodeBase64(resp.PreparedTransaction, sc)
			if err != nil {
				t.Fatal(err)
			}
			d := row.Decoded
			if tr.HashingScheme != d.HashingSchemeVersion {
				t.Errorf("hashing scheme %q, oracle %q", tr.HashingScheme, d.HashingSchemeVersion)
			}
			if tr.CommandID != d.Metadata.SubmitterInfo.CommandID || tr.CommandID != row.CommandID {
				t.Errorf("command id %q, oracle %q", tr.CommandID, d.Metadata.SubmitterInfo.CommandID)
			}
			if want := realSorted(d.Metadata.SubmitterInfo.ActAs, prov.Parties); !realEqual(tr.ActAs, want) {
				t.Errorf("act as %v, oracle %v", tr.ActAs, want)
			}
			if len(tr.Roots) != d.Roots || len(d.Nodes) != d.Roots {
				t.Fatalf("roots %d, oracle roots %d nodes %d", len(tr.Roots), d.Roots, len(d.Nodes))
			}
			for i, want := range d.Nodes {
				n := tr.Roots[i]
				if n.Kind != strings.ToLower(want.Kind) {
					t.Errorf("node %d kind %q, oracle %q", i, n.Kind, want.Kind)
				}
				if n.PackageName != want.PackageName {
					t.Errorf("node %d package name %q, oracle %q", i, n.PackageName, want.PackageName)
				}
				parts := strings.Split(n.TemplateID, ":")
				if len(parts) != 3 || len(parts[0]) != 64 || parts[1] != want.Module || parts[2] != want.Entity {
					t.Errorf("node %d template %q, oracle module %q entity %q", i, n.TemplateID, want.Module, want.Entity)
				}
				if w := realSorted(want.Signatories, prov.Parties); !realEqual(n.Signatories, w) {
					t.Errorf("node %d signatories %v, oracle %v", i, n.Signatories, w)
				}
				if w := realSorted(want.Stakeholders, prov.Parties); !realEqual(n.Stakeholders, w) {
					t.Errorf("node %d stakeholders %v, oracle %v", i, n.Stakeholders, w)
				}
				if len(n.Children) != 0 {
					t.Errorf("node %d has %d children, a create-only command has none", i, len(n.Children))
				}
			}
			// Determinism and the hash wording on real data (H-1 items 6 and 8).
			var a, b strings.Builder
			if err := Render(&a, tr); err != nil {
				t.Fatal(err)
			}
			tr2, err := DecodeBase64(resp.PreparedTransaction, sc)
			if err != nil {
				t.Fatal(err)
			}
			if err := Render(&b, tr2); err != nil {
				t.Fatal(err)
			}
			if a.String() != b.String() || !strings.HasPrefix(a.String(), "prepared transaction: decoded, hash not verified\n") {
				t.Errorf("render is not deterministic or lacks the hash wording:\n%s", a.String())
			}
		})
	}
	// Guard against a silent skip: every kind of row actually ran.
	if decoded != realDecodedRows-realRejectedRows || errRows != realErrorRows || rejected != realRejectedRows {
		t.Fatalf("ran %d decoded, %d error, %d rejected rows; want %d, %d, %d",
			decoded, errRows, rejected, realDecodedRows-realRejectedRows, realErrorRows, realRejectedRows)
	}
}
