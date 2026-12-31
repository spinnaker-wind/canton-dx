// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
)

// rejectionReason runs a one-step scenario against a fake participant
// that answers every submit with status and body, and returns the step's
// report reason and whether the step is a rejection.
func rejectionReason(t *testing.T, status int, body string) (string, bool) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v2/parties":
			var b map[string]string
			_ = json.NewDecoder(r.Body).Decode(&b)
			_, _ = w.Write([]byte(`{"partyDetails":{"party":"` + b["partyIdHint"] + `::fp","isLocal":true}}`))
		default:
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := ledger.New(srv.URL, ledger.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	sc := Scenario{Name: "digest", Parties: []string{"Alice"}, Steps: []Step{{ID: "s", ActAs: []string{"Alice"},
		Create: &Create{Template: "Iou:Iou", Args: map[string]any{"owner": "$Alice"}}}}}
	rep, err := Run(context.Background(), c, sc, "admin")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rep.Steps[0].Reason, rep.Records[0].Rejected
}

// TestRejectionReasonHasNoBodyDigest pins issue #292 slice 3 (corpus
// C-05 determinism): a 404 CONTRACT_NOT_FOUND rejection keeps its status
// and code but no per-run sha256, and two different bodies with the same
// status and code give the same reason. Twin: a non-rejection 500 keeps
// its digest (only rejections are normalized).
func TestRejectionReasonHasNoBodyDigest(t *testing.T) {
	a, ra := rejectionReason(t, 404, `{"code":"CONTRACT_NOT_FOUND","cause":"run one id 111"}`)
	b, rb := rejectionReason(t, 404, `{"code":"CONTRACT_NOT_FOUND","cause":"run two, a different and longer body 22222"}`)
	if !ra || !rb {
		t.Fatalf("a 404 CONTRACT_NOT_FOUND must be a rejection (got %v, %v)", ra, rb)
	}
	if strings.Contains(a, "sha256") || strings.Contains(b, "sha256") {
		t.Fatalf("digest left in %q / %q", a, b)
	}
	if !strings.Contains(a, "HTTP 404") || !strings.Contains(a, "code=CONTRACT_NOT_FOUND") {
		t.Fatalf("status or code lost: %q", a)
	}
	// Two bodies of different length differ only in "bytes=", never in a digest.
	strip := func(s string) string { return bodyBytesRe.ReplaceAllString(s, "") }
	if strip(a) != strip(b) {
		t.Fatalf("reasons differ beyond the body length: %q vs %q", a, b)
	}
	c, rc := rejectionReason(t, 500, `{"code":"COMMAND_PREPROCESSING_FAILED"}`)
	if rc || !strings.Contains(c, "sha256=") {
		t.Fatalf("a non-rejection must keep its digest: rejected=%v %q", rc, c)
	}
}

// bodyBytesRe matches the body length part of a ledger error text.
var bodyBytesRe = regexp.MustCompile("bytes=[0-9]+")

// TestRejectionReasonCanonicalizesTimestampFraction pins the arm64
// c05-divulgence flake: two CONTRACT_NOT_FOUND bodies that differ only
// in the submittedAt fractional-second width must produce the same
// rejection reason, and that reason must keep bytes=.
func TestRejectionReasonCanonicalizesTimestampFraction(t *testing.T) {
	longFrac := `{"code":"CONTRACT_NOT_FOUND","context":{"commands":"{submittedAt: '2026-12-13T23:42:52.064336Z'}"}}`
	shortFrac := `{"code":"CONTRACT_NOT_FOUND","context":{"commands":"{submittedAt: '2026-12-13T23:42:52.064Z'}"}}`
	if len(longFrac)-len(shortFrac) != 3 {
		t.Fatalf("fixture length delta = %d, want 3", len(longFrac)-len(shortFrac))
	}
	a, ra := rejectionReason(t, 404, longFrac)
	b, rb := rejectionReason(t, 404, shortFrac)
	if !ra || !rb {
		t.Fatalf("both answers must be rejections: %v %v", ra, rb)
	}
	if a != b {
		t.Fatalf("reasons differ only by timestamp fraction width:\n%s\n%s", a, b)
	}
	if !strings.Contains(a, "bytes=") {
		t.Fatalf("bytes= was removed: %q", a)
	}
	// A body whose length differs for a reason other than the timestamp
	// fraction must still report a different bytes= value.
	other := `{"code":"CONTRACT_NOT_FOUND","cause":"extra","context":{"commands":"{submittedAt: '2026-12-13T23:42:52.064336Z'}"}}`
	c, _ := rejectionReason(t, 404, other)
	if c == a {
		t.Fatalf("unrelated body length change was hidden: %q", c)
	}
}
