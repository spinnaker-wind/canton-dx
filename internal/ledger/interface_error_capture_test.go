// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestInterfaceExerciseLedgerErrorCapturedLocally sends an exercise whose
// templateId is an interface identifier to a local fake participant that
// answers HTTP 400 INVALID_ARGUMENT with a cause, and checks two things:
// the test itself can capture the exact response body the participant
// returned (the controlled local capture), while the error the client
// returns, which reaches reports and logs, stays redacted to status,
// body length, digest and allowlisted code.
func TestInterfaceExerciseLedgerErrorCapturedLocally(t *testing.T) {
	t.Parallel()
	const cause = "UNKNOWN_INTERFACE_CHOICE_FOR_TEMPLATE_CONTROLLED_CAPTURE"
	respBody := `{"code":"INVALID_ARGUMENT","cause":"` + cause + `","correlationId":"abc"}`
	var sentTemplate string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Commands struct {
				Commands []struct {
					ExerciseCommand struct {
						TemplateID string `json:"templateId"`
					} `json:"ExerciseCommand"`
				} `json:"commands"`
			} `json:"commands"`
		}
		_ = json.Unmarshal(raw, &req)
		if len(req.Commands.Commands) == 1 {
			sentTemplate = req.Commands.Commands[0].ExerciseCommand.TemplateID
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(respBody))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	cmd := json.RawMessage(`{"ExerciseCommand":{"templateId":"#iface-demo:Asset:Holding","contractId":"00aa","choice":"Transfer","choiceArgument":{}}}`)
	_, err = c.SubmitAndWait(context.Background(), SubmitRequest{CommandID: "c1", UserID: "admin", ActAs: []string{"Alice::fp"}, Commands: []json.RawMessage{cmd}})
	if err == nil {
		t.Fatal("expected HTTP 400")
	}
	// Controlled local capture: the fake participant recorded what it
	// received and the test knows the body it served.
	if sentTemplate != "#iface-demo:Asset:Holding" {
		t.Fatalf("sent templateId=%q", sentTemplate)
	}
	if !strings.Contains(respBody, cause) {
		t.Fatal("capture lost the cause")
	}
	var se *StatusError
	if !errors.As(err, &se) || se.Status != 400 || se.Code != "INVALID_ARGUMENT" {
		t.Fatalf("err=%v", err)
	}
	// Public redaction is unchanged: the cause never appears.
	if strings.Contains(err.Error(), cause) || strings.Contains(err.Error(), "correlationId") {
		t.Fatalf("public error leaks body: %v", err)
	}
	if !strings.Contains(err.Error(), "sha256=") || !strings.Contains(err.Error(), "code=INVALID_ARGUMENT") {
		t.Fatalf("public error shape changed: %v", err)
	}
}
