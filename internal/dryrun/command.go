// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

// command.go: the ONLY place a dry-run command's JSON is produced. The
// JSON Ledger API v2 command is a one-key wrapper object,
// {"CreateCommand": {...}} or {"ExerciseCommand": {...}} (schema
// "Command" in the 3.7.4 OpenAPI). These typed structs are handed to
// encoding/json, so a value holding a quote, a backslash or a control
// character is escaped, never interpreted (M3 plan L-6: request JSON
// from typed structs).

import (
	"bytes"
	"encoding/json"
	"sort"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Kind names the command's arm.
type Kind string

const (
	// KindCreate is a template create.
	KindCreate Kind = "create"
	// KindExercise is a choice exercise on a contract id.
	KindExercise Kind = "exercise"
)

// Command is one validated dry-run command. Build it with NewCreate,
// NewExercise or Reencode; the zero value is not valid.
type Command struct {
	// Kind says which arm is set.
	Kind Kind
	// TemplateID is the fully qualified template id (ValidTemplateID).
	// Required for a create; optional for an exercise (the participant
	// then derives it from the contract), and checked when present.
	TemplateID string
	// ContractID is the contract an exercise acts on (ValidContractID).
	// Empty for a create.
	ContractID string
	// Choice is the exercised choice (ValidChoice). Empty for a create.
	Choice string
	// Arguments are the create arguments or the choice argument, as
	// already-validated JSON (an object).
	Arguments json.RawMessage
}

// createWire is the JSON body of "CreateCommand".
type createWire struct {
	// TemplateID is "templateId".
	TemplateID string `json:"templateId"`
	// CreateArguments is "createArguments", a JSON object.
	CreateArguments json.RawMessage `json:"createArguments"`
}

// exerciseWire is the JSON body of "ExerciseCommand".
type exerciseWire struct {
	// TemplateID is "templateId"; omitted when empty.
	TemplateID string `json:"templateId,omitempty"`
	// ContractID is "contractId".
	ContractID string `json:"contractId"`
	// Choice is "choice".
	Choice string `json:"choice"`
	// ChoiceArgument is "choiceArgument", a JSON object.
	ChoiceArgument json.RawMessage `json:"choiceArgument"`
}

// commandWire is the one-key wrapper. Exactly one pointer is set.
type commandWire struct {
	// CreateCommand is the create arm.
	CreateCommand *createWire `json:"CreateCommand,omitempty"`
	// ExerciseCommand is the exercise arm.
	ExerciseCommand *exerciseWire `json:"ExerciseCommand,omitempty"`
}

// marshalArgs encodes an argument object (from ParseArgs and
// SubstituteParties) as JSON; nil becomes {}.
func marshalArgs(args map[string]any) (json.RawMessage, error) {
	if args == nil {
		args = map[string]any{}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return nil, inputErr("--args cannot be encoded as JSON")
	}
	return b, nil
}

// NewCreate validates a create and returns it. template must pass
// ValidTemplateID. args is the argument object after party substitution.
func NewCreate(template string, args map[string]any) (Command, error) {
	if !ValidTemplateID(template) {
		return Command{}, inputErr("--create %q is not a fully qualified template id (want #package-name:Module:Template or <64-hex package id>:Module:Template)", sanitize.String(clipText(template)))
	}
	raw, err := marshalArgs(args)
	if err != nil {
		return Command{}, err
	}
	return Command{Kind: KindCreate, TemplateID: template, Arguments: raw}, nil
}

// NewExercise validates an exercise and returns it. contract must pass
// ValidContractID, choice ValidChoice, and template (optional, "" for
// none) ValidTemplateID.
func NewExercise(template, contract, choice string, args map[string]any) (Command, error) {
	if !ValidContractID(contract) {
		return Command{}, inputErr("--exercise %q is not a contract id (lowercase hex starting with 00 or 01)", sanitize.String(clipText(contract)))
	}
	if !ValidChoice(choice) {
		return Command{}, inputErr("--choice %q is not a Daml choice name", sanitize.String(clipText(choice)))
	}
	if template != "" && !ValidTemplateID(template) {
		return Command{}, inputErr("--template %q is not a fully qualified template id", sanitize.String(clipText(template)))
	}
	raw, err := marshalArgs(args)
	if err != nil {
		return Command{}, err
	}
	return Command{Kind: KindExercise, TemplateID: template, ContractID: contract, Choice: choice, Arguments: raw}, nil
}

// Encode returns the command's JSON, built only by encoding/json over
// commandWire. It re-checks the grammar, so a Command assembled by hand
// cannot bypass it.
func (c Command) Encode() (json.RawMessage, error) {
	var w commandWire
	switch c.Kind {
	case KindCreate:
		if !ValidTemplateID(c.TemplateID) {
			return nil, inputErr("template id is not fully qualified")
		}
		w.CreateCommand = &createWire{TemplateID: c.TemplateID, CreateArguments: c.Arguments}
	case KindExercise:
		if !ValidContractID(c.ContractID) || !ValidChoice(c.Choice) || (c.TemplateID != "" && !ValidTemplateID(c.TemplateID)) {
			return nil, inputErr("exercise command breaks the contract id, choice or template id grammar")
		}
		w.ExerciseCommand = &exerciseWire{TemplateID: c.TemplateID, ContractID: c.ContractID, Choice: c.Choice, ChoiceArgument: c.Arguments}
	default:
		return nil, inputErr("command has no create or exercise arm")
	}
	if !isJSONObject(c.Arguments) {
		return nil, inputErr("command arguments are not a JSON object")
	}
	b, err := json.Marshal(w)
	if err != nil {
		return nil, inputErr("command cannot be encoded as JSON")
	}
	return b, nil
}

// Reencode takes a command the scenario runner encoded (internal/runner
// encodeCreate or encodeExercise, after $Party and selector
// substitution), decodes it strictly into commandWire (unknown fields
// and trailing data refused, exactly one arm), checks the grammar of
// every identifier, and returns the Command. Encode then produces the
// bytes actually sent, so a scenario step obeys the same rules as an
// ad-hoc command. Errors wrap ErrInput.
func Reencode(raw json.RawMessage) (Command, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var w commandWire
	if err := dec.Decode(&w); err != nil {
		return Command{}, inputErr("the step's command is not a single create or exercise")
	}
	if dec.More() {
		return Command{}, inputErr("the step's command has trailing data")
	}
	switch {
	case w.CreateCommand != nil && w.ExerciseCommand == nil:
		args := w.CreateCommand.CreateArguments
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		c := Command{Kind: KindCreate, TemplateID: w.CreateCommand.TemplateID, Arguments: args}
		if !ValidTemplateID(c.TemplateID) {
			return Command{}, inputErr("the step's template %q is not fully qualified (want #package-name:Module:Template)", sanitize.String(clipText(c.TemplateID)))
		}
		return c, nil
	case w.ExerciseCommand != nil && w.CreateCommand == nil:
		e := w.ExerciseCommand
		args := e.ChoiceArgument
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		c := Command{Kind: KindExercise, TemplateID: e.TemplateID, ContractID: e.ContractID, Choice: e.Choice, Arguments: args}
		if !ValidContractID(c.ContractID) || !ValidChoice(c.Choice) || (c.TemplateID != "" && !ValidTemplateID(c.TemplateID)) {
			return Command{}, inputErr("the step's exercise breaks the contract id, choice or template id grammar")
		}
		return c, nil
	}
	return Command{}, inputErr("the step's command must have exactly one of CreateCommand or ExerciseCommand")
}

// isJSONObject reports whether b is valid JSON whose first non-space
// byte is '{'.
func isJSONObject(b json.RawMessage) bool {
	t := bytes.TrimLeft(b, " \t\r\n")
	return len(t) > 0 && t[0] == '{' && json.Valid(b)
}

// clipText cuts s to 64 bytes (on a rune boundary is not needed: the
// caller sanitizes, which drops a broken trailing rune) so one pasted
// value cannot flood a message.
func clipText(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

// sortedKeys returns m's keys in byte order, for deterministic walks.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
