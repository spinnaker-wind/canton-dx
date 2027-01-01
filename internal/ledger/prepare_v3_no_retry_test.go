// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// TestPrepareSubmissionDoesNotRetryUnrelatedPrepareErrors checks that
// FAILED_TO_PREPARE_TRANSACTION does not trigger a V3 retry unless the
// cause itself mentions the hashing scheme. Every later request would
// receive a successful V3 answer, so an unwanted retry would turn the
// original failure into a success and fail this test.
func TestPrepareSubmissionDoesNotRetryUnrelatedPrepareErrors(t *testing.T) {
	v3 := fixture(t, "prepare-submission-response.json")
	var body map[string]any
	if err := json.Unmarshal(v3, &body); err != nil {
		t.Fatal(err)
	}
	body["hashingSchemeVersion"] = HashingSchemeV3
	v3, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}

	// cases covers unrelated causes, malformed causes, and mismatches
	// in the other fields required to trigger the single V3 retry.
	cases := []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"unrelated cause", 400, `{"code":"FAILED_TO_PREPARE_TRANSACTION","cause":"Could not interpret the command: unknown template"}`, "FAILED_TO_PREPARE_TRANSACTION"},
		{"missing cause", 400, `{"code":"FAILED_TO_PREPARE_TRANSACTION"}`, "FAILED_TO_PREPARE_TRANSACTION"},
		{"non-string cause", 400, `{"code":"FAILED_TO_PREPARE_TRANSACTION","cause":{"detail":"hashing scheme"}}`, "FAILED_TO_PREPARE_TRANSACTION"},
		{"phrase outside cause", 400, `{"code":"FAILED_TO_PREPARE_TRANSACTION","cause":"unknown template","message":"hashing scheme"}`, "FAILED_TO_PREPARE_TRANSACTION"},
		{"different code", 400, `{"code":"DAML_AUTHORIZATION_ERROR","cause":"Please use hashing scheme V3 or higher."}`, "DAML_AUTHORIZATION_ERROR"},
		{"different status", 500, keyedRefusalBody, "FAILED_TO_PREPARE_TRANSACTION"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			h := func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var req map[string]any
				_ = json.Unmarshal(raw, &req)
				if req["hashingSchemeVersion"] != HashingSchemeV2 {
					t.Errorf("unexpected request scheme %v", req["hashingSchemeVersion"])
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
					return
				}
				w.WriteHeader(200)
				_, _ = w.Write(v3)
			}
			res, err := testClient(t, h).PrepareSubmission(context.Background(), minimalPrepareRequest())
			var se *StatusError
			if res != nil || !errors.As(err, &se) {
				t.Fatalf("want the original status error, got result %v, error %v", res, err)
			}
			if se.Status != tc.status || se.Code != tc.code {
				t.Errorf("error status=%d code=%q, want status=%d code=%q", se.Status, se.Code, tc.status, tc.code)
			}
			if got := calls.Load(); got != 1 {
				t.Errorf("calls = %d, want 1 (no V3 retry)", got)
			}
			if strings.Contains(err.Error(), "unknown template") || strings.Contains(err.Error(), "Cannot hash node") {
				t.Errorf("cause text leaked: %v", err)
			}
		})
	}
}
