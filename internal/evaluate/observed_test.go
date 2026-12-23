// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package evaluate

// Tests of the read path to evidence bridge (observed.go, issue #290):
// the bridge must never report a party complete unless Observe returned
// that party's projection without error, whatever the cause text, and it
// refuses what it cannot map instead of guessing.

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/observe"
)

// TestCauseVocabularyMatchesReadStatuses: every observe cause converts to
// the identically spelled non-complete ReadStatus, and an unknown, empty
// or "complete" cause becomes a stream error, never a complete read.
func TestCauseVocabularyMatchesReadStatuses(t *testing.T) {
	for _, c := range observe.Causes() {
		got := statusOfCause(c)
		if string(got) != string(c) || got == ReadComplete {
			t.Errorf("cause %q became status %q", c, got)
		}
	}
	for _, c := range []observe.Cause{"", "complete", "made_up", "TIMEOUT"} {
		if got := statusOfCause(c); got != ReadStreamError {
			t.Errorf("cause %q became %q, want stream_error", c, got)
		}
	}
}

// TestPartyReadsFromObserve covers the bridge's three inputs: success, an
// inconclusive verdict and a non-verdict error, plus its refusals.
func TestPartyReadsFromObserve(t *testing.T) {
	syms := map[string]string{"Alice::fp": "Alice", "Bob::fp": "Bob"}
	body := func(id, pkg string) json.RawMessage {
		return json.RawMessage(`{"templateId":"` + id + `","packageName":"` + pkg + `"}`)
	}
	t.Run("success: every projection is complete, with templates", func(t *testing.T) {
		got, err := PartyReadsFromObserve(syms, []observe.Projection{
			{Party: "Alice::fp", Events: []observe.Event{{Body: body(pkgID+":Iou:Iou", "iou")}}},
			{Party: "Bob::fp"},
		}, nil)
		if err != nil || len(got) != 2 || got["Alice"].Status != ReadComplete || got["Bob"].Status != ReadComplete {
			t.Fatalf("got %v, %v", got, err)
		}
		if ev := got["Alice"].Events; len(ev) != 1 || ev[0] != iou {
			t.Errorf("Alice events %v, want [%v]", ev, iou)
		}
	})
	t.Run("an event body without a template id is an unknown template", func(t *testing.T) {
		got, err := PartyReadsFromObserve(syms, []observe.Projection{{Party: "Alice::fp", Events: []observe.Event{{Body: json.RawMessage(`not json`)}, {Body: json.RawMessage(`{}`)}}}}, nil)
		if err != nil || len(got["Alice"].Events) != 2 || got["Alice"].Events[0] != (Template{}) || got["Alice"].Events[1] != (Template{}) {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("an inconclusive verdict is one entry and never complete", func(t *testing.T) {
		for _, c := range append(observe.Causes(), "", "complete", "made_up") {
			err := &observe.InconclusiveError{Reason: observe.IncompleteRead, Party: "Bob::fp", Cause: c}
			// The error is wrapped, as a caller might, to prove errors.As is used.
			got, berr := PartyReadsFromObserve(syms, nil, errors.Join(errors.New("context"), err))
			if berr != nil || len(got) != 1 || got["Bob"].Status == ReadComplete || got["Bob"].Status == "" {
				t.Errorf("cause %q: got %v, %v", c, got, berr)
			}
			if _, ok := got["Alice"]; ok {
				t.Errorf("cause %q: Alice must be unread", c)
			}
		}
	})
	t.Run("an inconclusive verdict wins over projections", func(t *testing.T) {
		// Observe never returns both, but a caller bug must not turn the
		// projections into complete reads.
		err := &observe.InconclusiveError{Reason: observe.IncompleteRead, Party: "Bob::fp", Cause: observe.CauseTimeout}
		got, berr := PartyReadsFromObserve(syms, []observe.Projection{{Party: "Alice::fp"}}, err)
		if berr != nil || len(got) != 1 || got["Bob"].Status != ReadTimeout {
			t.Fatalf("got %v, %v", got, berr)
		}
	})
	t.Run("refusals echo nothing", func(t *testing.T) {
		secret := "MARKER-\x1b[31m-party"
		for name, run := range map[string]func() (map[string]PartyRead, error){
			"unknown projection party": func() (map[string]PartyRead, error) {
				return PartyReadsFromObserve(syms, []observe.Projection{{Party: secret}}, nil)
			},
			"repeated projection party": func() (map[string]PartyRead, error) {
				return PartyReadsFromObserve(syms, []observe.Projection{{Party: "Alice::fp"}, {Party: "Alice::fp"}}, nil)
			},
			"unknown party in a verdict": func() (map[string]PartyRead, error) {
				return PartyReadsFromObserve(syms, nil, &observe.InconclusiveError{Party: secret, Cause: observe.CauseTimeout})
			},
			"error that is not a verdict": func() (map[string]PartyRead, error) {
				return PartyReadsFromObserve(syms, nil, errors.New(secret))
			},
			"empty symbol": func() (map[string]PartyRead, error) {
				return PartyReadsFromObserve(map[string]string{"Alice::fp": ""}, nil, nil)
			},
			"repeated symbol": func() (map[string]PartyRead, error) {
				return PartyReadsFromObserve(map[string]string{"Alice::fp": "A", "Bob::fp": "A"}, nil, nil)
			},
		} {
			got, err := run()
			if !errors.Is(err, ErrInvalidEvidence) || got != nil {
				t.Errorf("%s: got %v, %v", name, got, err)
			} else if strings.Contains(err.Error(), "MARKER") {
				t.Errorf("%s: the error echoes its input: %v", name, err)
			}
		}
	})
}

// TestCommitConfirmed: only a non-blank update id confirms a commit.
func TestCommitConfirmed(t *testing.T) {
	for id, want := range map[string]bool{"upd-1": true, "1220ab": true, "": false, " ": false, "\t\n": false} {
		if got := CommitConfirmed(id); got != want {
			t.Errorf("CommitConfirmed(%q) = %v, want %v", id, got, want)
		}
	}
}
