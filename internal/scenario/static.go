// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import "github.com/spinnaker-wind/canton-dx/internal/runmodel"

// ValidateStatic runs every check of [Validate] that needs no file system,
// and none that does: the step, party, user, selector-reference, assertion
// and secret checks, plus the DAR count cap. It never opens, stats or
// reads a DAR file and takes no workspace root, so a caller cannot make it
// touch the disk by passing a different root.
//
// It exists for the read-only MCP server (milestone M4): guard G2 refuses
// [Validate], [LoadFile] and [ReadDARs] in the MCP packages, because each
// of them accepts a root directory and could read host files outside the
// pinned workspace. ValidateStatic has no such argument. Behavior is
// pinned by TestValidateStaticMatchesValidate: for every document it
// returns the same error as Validate does on a copy whose DARs list is
// empty, and additionally [ErrTooManyDARs] when the list is longer than
// [runmodel.MaxDARCount].
//
// doc is the loaded document. Only its in-memory fields are read.
//
// The error result is nil when all static checks pass, or the first
// failure in the order Validate uses: steps, party references, user
// references, step references, assertions, secrets, then the DAR count.
// It wraps the same sentinels as Validate ([ErrNoSteps], [ErrInvalidStep],
// [ErrDuplicateStep], [ErrStepAction], [ErrUnknownParty], [ErrDanglingRef],
// [ErrInvalidAssertion], [ErrSecretHash], [ErrTooManyDARs] and the others
// those checks return). It never returns [ErrNoWorkspace], [ErrMissingDAR]
// or [ErrInvalidDAR].
func ValidateStatic(doc Document) error {
	// checks mirrors the list inside Validate; keep the two in step (the
	// equivalence test fails if they drift).
	for _, fn := range []func(Document) error{checkSteps, checkPartyRefs, checkParticipants, checkUserRefs, checkStepRefs, checkInterfaceExercises, checkAssertions, checkSecrets} {
		// err is why that check failed; nil means it passed.
		if err := fn(doc); err != nil {
			return err
		}
	}
	// The DAR count cap is a pure length check, the same one checkDARs
	// applies before it needs a workspace.
	if len(doc.DARs) > runmodel.MaxDARCount {
		return &Error{Err: ErrTooManyDARs, Detail: darCountDetail(len(doc.DARs))}
	}
	return nil
}
