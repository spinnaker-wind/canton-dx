// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import "github.com/spinnaker-wind/canton-dx/internal/safeio"

// checkInterfaceExercises reports the first exercise step whose
// optional interface identifier is present but is not a legal
// template reference. The identifier is checked with the same rule
// as a template reference in an assertion ([validTemplateRef]:
// [templateRefPattern] and at most [maxTemplateRefBytes] bytes), so
// "Asset:Holding", "Assets.V1:Holding" and "#pkg:Asset:Holding" are
// accepted and a bare name, an empty module or entity, spaces, or an
// over-long value are refused. The loader does not read a DAR, so it
// cannot tell whether the interface exists or declares the choice;
// the participant decides that when the command is submitted.
//
// An absent key leaves the identifier empty and is always accepted,
// so existing scenarios are unchanged.
//
// doc is the document being checked.
//
// The error result is nil when every interface identifier is empty
// or legal, or an [*Error] wrapping [ErrInvalidInterface] whose
// Detail names the step.
func checkInterfaceExercises(doc Document) error {
	_, err := interfaceProblem(doc)
	return err
}

// interfaceProblem is checkInterfaceExercises that also returns the
// index of the offending step, or -1.
func interfaceProblem(doc Document) (int, error) {
	for i := range doc.Steps {
		ex := doc.Steps[i].Exercise
		if ex == nil || ex.Interface == "" {
			continue
		}
		if !validTemplateRef(ex.Interface) {
			return i, &Error{Err: ErrInvalidInterface, Detail: safeio.DisplayPath(doc.Steps[i].ID + ": exercise.interface must be an interface identifier such as Module:Interface or #package-name:Module:Interface")}
		}
	}
	return -1, nil
}
