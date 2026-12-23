// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func testClient(t *testing.T, h http.HandlerFunc, opts ...Option) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	opts = append([]Option{WithHTTPClient(srv.Client())}, opts...)
	c, err := New(srv.URL, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLedgerEnd(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v2/state/ledger-end" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write(fixture(t, "ledger-end.json"))
	})
	off, err := c.LedgerEnd(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if off != 16 {
		t.Fatalf("offset=%d", off)
	}
}

func TestLedgerEndEmptyIsZero(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"offset":0}`))
	})
	off, err := c.LedgerEnd(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if off != 0 {
		t.Fatalf("offset=%d", off)
	}
}

func TestLedgerEndRejectsStringOffset(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"offset":"16"}`))
	})
	if _, err := c.LedgerEnd(context.Background()); err == nil {
		t.Fatal("string offset should fail")
	}
}

func TestLedgerEndRejectsNegativeOffset(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"offset":-1}`))
	})
	_, err := c.LedgerEnd(context.Background())
	if err == nil || !strings.Contains(err.Error(), "negative offset") {
		t.Fatalf("err=%v", err)
	}
}

func TestAllocateParty(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/parties" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["partyIdHint"] != "Alice" {
			t.Fatalf("hint=%v", body)
		}
		_, _ = w.Write(fixture(t, "allocate-party.json"))
	})
	party, err := c.AllocateParty(context.Background(), "Alice")
	if err != nil {
		t.Fatal(err)
	}
	if party != "Alice::fingerprint" {
		t.Fatalf("party=%q", party)
	}
}

func TestSubmitAndWait(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/commands/submit-and-wait-for-transaction" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "TRANSACTION_SHAPE_LEDGER_EFFECTS") {
			t.Fatalf("missing LEDGER_EFFECTS: %s", raw)
		}
		if !strings.Contains(string(raw), `"userId":"cdx"`) {
			t.Fatalf("missing userId: %s", raw)
		}
		_, _ = w.Write(fixture(t, "submit-and-wait-for-transaction.json"))
	})
	u, err := c.SubmitAndWait(context.Background(), SubmitRequest{
		CommandID: "cmd-1",
		UserID:    "cdx",
		ActAs:     []string{"Alice::fingerprint"},
		Commands:  []json.RawMessage{json.RawMessage(`{"CreateCommand":{}}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "upd-001" || !strings.Contains(string(u.Events), "00abc") {
		t.Fatalf("update=%+v", u)
	}
}

func TestUpdateByID(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/updates/update-by-id" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "TRANSACTION_SHAPE_LEDGER_EFFECTS") {
			t.Fatalf("missing LEDGER_EFFECTS: %s", raw)
		}
		_, _ = w.Write(fixture(t, "update-by-id.json"))
	})
	u, err := c.UpdateByID(context.Background(), "upd-001", "Alice::fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "upd-001" {
		t.Fatalf("id=%q", u.ID)
	}
}

func TestUpdateByIDOneofWrapper(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fixture(t, "update-by-id-oneof.json"))
	})
	u, err := c.UpdateByID(context.Background(), "upd-001", "Alice::fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "upd-001" || !strings.Contains(string(u.Events), "00abc") {
		t.Fatalf("update=%+v", u)
	}
}

func TestDecimalIsJSONString(t *testing.T) {
	got, err := Decimal("100.0")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `"100.0"` {
		t.Fatalf("got %s, want a JSON string", got)
	}
	var v any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.(string); !ok {
		t.Fatalf("decoded type %T, want string", v)
	}
	if _, err := Decimal(""); err == nil {
		t.Fatal("expected empty decimal to fail")
	}
	if _, err := Decimal("1e3"); err == nil {
		t.Fatal("expected scientific notation to fail")
	}
}

func TestAllocateAndSubmitValidate(t *testing.T) {
	c := testClient(t, func(http.ResponseWriter, *http.Request) {
		t.Fatal("must not be called")
	})
	if _, err := c.AllocateParty(context.Background(), ""); err == nil {
		t.Fatal("empty hint")
	}
	if _, err := c.SubmitAndWait(context.Background(), SubmitRequest{}); err == nil {
		t.Fatal("empty submit")
	}
	if _, err := c.UpdateByID(context.Background(), "", "Alice"); err == nil {
		t.Fatal("empty update id")
	}
}

// TestSubmitAndWaitRequiresUserID reproduces the e5 hook failure
// on 0eae53ba (CI #68): a submit with commandId, actAs and
// commands but an empty userId must not reach the ledger. Canton
// answers that case with HTTP 400 code=INVALID_TOKEN even on an
// unauthenticated sandbox.
func TestSubmitAndWaitRequiresUserID(t *testing.T) {
	c := testClient(t, func(http.ResponseWriter, *http.Request) {
		t.Fatal("submit must not be sent when userId is empty")
	})
	_, err := c.SubmitAndWait(context.Background(), SubmitRequest{
		CommandID: "cmd-1",
		ActAs:     []string{"Alice::fingerprint"},
		Commands:  []json.RawMessage{json.RawMessage(`{"CreateCommand":{}}`)},
	})
	if err == nil || !strings.Contains(err.Error(), "userId") {
		t.Fatalf("err=%v", err)
	}
}

// TestSubmitAndWaitDisclosure pins the wire shape of a disclosing
// submit: disclosedContracts carries templateId, contractId and
// createdEventBlob, and IncludeBlobs puts includeCreatedEventBlob true
// in the event filter. A plain submit carries neither.
func TestSubmitAndWaitDisclosure(t *testing.T) {
	var got string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = string(raw)
		_, _ = w.Write(fixture(t, "submit-and-wait-for-transaction.json"))
	})
	req := SubmitRequest{CommandID: "c", UserID: "cdx", ActAs: []string{"A::f"}, Commands: []json.RawMessage{json.RawMessage(`{}`)}}
	if _, err := c.SubmitAndWait(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "disclosedContracts") || strings.Contains(got, "includeCreatedEventBlob") {
		t.Fatalf("plain submit has disclosure fields: %s", got)
	}
	req.IncludeBlobs = true
	req.Disclosed = []DisclosedContract{{TemplateID: "pk:M:T", ContractID: "00abc", Blob: "QkxPQg=="}}
	if _, err := c.SubmitAndWait(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"disclosedContracts":[{"contractId":"00abc","createdEventBlob":"QkxPQg==","templateId":"pk:M:T"}]`, `"includeCreatedEventBlob":true`} {
		if !strings.Contains(got, want) {
			t.Errorf("request lacks %s: %s", want, got)
		}
	}
}
