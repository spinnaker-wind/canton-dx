// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// participantNameRe matches a legal logical participant identifier: an
// ASCII letter followed by 0 to 31 ASCII letters, digits, underscores,
// or hyphens. Logical names never enter generated Canton HOCON or
// bootstrap files, but keeping them short and ASCII-safe keeps errors
// and reports clean.
var participantNameRe = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]{0,31}$")

// ErrInvalidParticipant is returned by [Validate] and [ValidateStatic]
// when a scenario's optional participants list breaks any topology rule:
// fewer than 2 or more than [runmodel.MaxParticipants] participants, an
// illegal or duplicate participant name, an empty participant parties
// list, an undeclared or duplicate party assignment, an unassigned
// declared party, or a step whose ActAs parties span multiple
// participants.
var ErrInvalidParticipant = errors.New("scenario: invalid participants configuration")

// checkParticipants validates doc.Participants when present. An omitted
// or empty list is valid and selects single-participant mode.
//
// doc is the loaded scenario document. Only its Participants, Parties,
// and Steps fields are inspected.
//
// The error result is nil when Participants is empty or satisfies every
// multi-participant topology rule, or an [*Error] wrapping
// [ErrInvalidParticipant].
func checkParticipants(doc Document) error {
	if len(doc.Participants) == 0 {
		return nil
	}
	if len(doc.Participants) < 2 || len(doc.Participants) > runmodel.MaxParticipants {
		return &Error{
			Err:    ErrInvalidParticipant,
			Detail: fmt.Sprintf("participants count %d must be between 2 and %d", len(doc.Participants), runmodel.MaxParticipants),
		}
	}

	// declared indexes every party declared in top-level doc.Parties so
	// we can verify each participant assignment names a known party.
	declared := make(map[string]bool, len(doc.Parties))
	for _, p := range doc.Parties {
		declared[p] = true
	}

	// seenNames prevents duplicate participant names; partyOwner maps
	// each scenario party to its unique hosting participant name.
	seenNames := make(map[string]bool, len(doc.Participants))
	partyOwner := make(map[string]string, len(doc.Parties))

	for i, part := range doc.Participants {
		if !participantNameRe.MatchString(part.Name) {
			return &Error{
				Err:    ErrInvalidParticipant,
				Detail: fmt.Sprintf("participants[%d]: invalid participant name %q", i, safeio.DisplayPath(part.Name)),
			}
		}
		if seenNames[part.Name] {
			return &Error{
				Err:    ErrInvalidParticipant,
				Detail: fmt.Sprintf("duplicate participant name %q", safeio.DisplayPath(part.Name)),
			}
		}
		seenNames[part.Name] = true

		if len(part.Parties) == 0 {
			return &Error{
				Err:    ErrInvalidParticipant,
				Detail: fmt.Sprintf("participant %q must host at least one party", safeio.DisplayPath(part.Name)),
			}
		}
		for _, party := range part.Parties {
			if !declared[party] {
				return &Error{
					Err:    ErrInvalidParticipant,
					Detail: fmt.Sprintf("participant %q lists undeclared party %q", safeio.DisplayPath(part.Name), safeio.DisplayPath(party)),
				}
			}
			if prev, exists := partyOwner[party]; exists {
				return &Error{
					Err:    ErrInvalidParticipant,
					Detail: fmt.Sprintf("party %q assigned to both %q and %q", safeio.DisplayPath(party), safeio.DisplayPath(prev), safeio.DisplayPath(part.Name)),
				}
			}
			partyOwner[party] = part.Name
		}
	}

	// Every declared party must be assigned to exactly one participant.
	for _, party := range doc.Parties {
		if _, ok := partyOwner[party]; !ok {
			return &Error{
				Err:    ErrInvalidParticipant,
				Detail: fmt.Sprintf("declared party %q is not assigned to any participant", safeio.DisplayPath(party)),
			}
		}
	}

	// Every step's ActAs parties must be hosted on the same participant
	// because a single JSON Ledger API submission targets one participant.
	for _, st := range doc.Steps {
		if len(st.ActAs) <= 1 {
			continue
		}
		firstHost := partyOwner[st.ActAs[0]]
		for _, party := range st.ActAs[1:] {
			if host := partyOwner[party]; host != firstHost {
				return &Error{
					Err:    ErrInvalidParticipant,
					Detail: fmt.Sprintf("step %q actAs spans participants %q and %q; all actAs parties in one step must share a participant", safeio.DisplayPath(st.ID), safeio.DisplayPath(firstHost), safeio.DisplayPath(host)),
				}
			}
		}
	}

	return nil
}
