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

// keyedRefusalBody is the error Canton 3.7.4 returns when a keyed node
// is prepared under hashing scheme V2.
const keyedRefusalBody = `{"code":"FAILED_TO_PREPARE_TRANSACTION","cause":"The participant failed to prepare the transaction: Cannot hash node with LF serialization version V2 using hashing scheme V2. Does the transaction use contract keys? Please use hashing scheme V3 or higher."}`

// TestPrepareSubmissionRetriesV3AfterKeyedRefusal checks that a V2
// prepare refused with FAILED_TO_PREPARE_TRANSACTION is retried once
// under hashing scheme V3, and that the V3 answer is kept.
func TestPrepareSubmissionRetriesV3AfterKeyedRefusal(t *testing.T) {
	v3 := fixture(t, "prepare-submission-response.json")
	var body map[string]any
	if err := json.Unmarshal(v3, &body); err != nil {
		t.Fatal(err)
	}
	body["hashingSchemeVersion"] = HashingSchemeV3
	v3, _ = json.Marshal(body)

	var calls atomic.Int32
	var schemes []string
	h := func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(raw, &req)
		scheme, _ := req["hashingSchemeVersion"].(string)
		schemes = append(schemes, scheme)
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			if scheme != HashingSchemeV2 {
				t.Errorf("first request scheme %q, want V2", scheme)
			}
			w.WriteHeader(400)
			_, _ = w.Write([]byte(keyedRefusalBody))
			return
		}
		if scheme != HashingSchemeV3 {
			t.Errorf("retry scheme %q, want V3", scheme)
		}
		w.WriteHeader(200)
		_, _ = w.Write(v3)
	}
	c := testClient(t, h)
	res, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest())
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
	if res.HashingSchemeVersion != HashingSchemeV3 {
		t.Fatalf("scheme = %q, want V3", res.HashingSchemeVersion)
	}
}

// TestPrepareSubmissionDoesNotRetryOtherRefusals keeps a non-prepare
// rejection as one request and the original status error.
func TestPrepareSubmissionDoesNotRetryOtherRefusals(t *testing.T) {
	cs := &captureServer{}
	c := testClient(t, cs.handler(400, fixture(t, "prepare-submission-error.json")))
	res, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest())
	var se *StatusError
	if res != nil || !errors.As(err, &se) || se.Code != "DAML_AUTHORIZATION_ERROR" {
		t.Fatalf("want DAML_AUTHORIZATION_ERROR, got %v (%v)", err, res)
	}
	if cs.calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", cs.calls.Load())
	}
}

// TestPrepareSubmissionKeepsV2ErrorWhenV3AlsoFails checks that a failed
// V3 retry does not replace the original V2 refusal.
func TestPrepareSubmissionKeepsV2ErrorWhenV3AlsoFails(t *testing.T) {
	var calls atomic.Int32
	h := func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		if calls.Load() == 1 {
			_, _ = w.Write([]byte(keyedRefusalBody))
			return
		}
		_, _ = w.Write([]byte(`{"code":"FAILED_TO_PREPARE_TRANSACTION","cause":"still refused"}`))
	}
	c := testClient(t, h)
	res, err := c.PrepareSubmission(context.Background(), minimalPrepareRequest())
	var se *StatusError
	if res != nil || !errors.As(err, &se) || se.Code != "FAILED_TO_PREPARE_TRANSACTION" {
		t.Fatalf("want FAILED_TO_PREPARE_TRANSACTION, got %v (%v)", err, res)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
	if strings.Contains(err.Error(), "still refused") {
		t.Fatalf("cause text leaked: %v", err)
	}
}
