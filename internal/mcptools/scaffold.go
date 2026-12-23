// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"

	"github.com/spinnaker-wind/canton-dx/internal/scaffold"
)

// ToolScaffoldPlan is the MCP name of the scaffold-plan tool.
const ToolScaffoldPlan = "cdx_scaffold_plan"

// ScaffoldNamePattern is the grammar of the cdx_scaffold_plan "name"
// argument as source text: lower-case ASCII words joined by single hyphens.
// It is the same text as scaffold's unexported namePattern (a test in this
// package proves the two agree on a corpus); it is exported so that the MCP
// input schema advertises it (decision M4S5b-D1). The length cap is
// [MaxProjectNameInput]. Reserved names such as "con" or "daml" match the
// pattern and are refused by the handler only, so the schema is
// deliberately a little wider than the handler there.
const ScaffoldNamePattern = `^[a-z][a-z0-9]*(-[a-z][a-z0-9]*)*$`

// TemplateNames returns the template names cdx_scaffold_plan accepts, in
// the order of scaffold.Templates. It returns a copy, so a caller cannot
// change the list the handler checks against.
func TemplateNames() []string { return append([]string(nil), scaffold.Templates...) }

// ScaffoldPlanInput is the argument object of cdx_scaffold_plan.
type ScaffoldPlanInput struct {
	// Name is the project name "cdx new" would create.
	Name string `json:"name"`
	// Template is "basic" or "multi-party".
	Template string `json:"template"`
}

// PlanFile is one file "cdx new" would write.
type PlanFile struct {
	// Path is the slash path inside the new project directory. Template
	// paths do not contain the project name.
	Path string `json:"path" src:"fixed"`
	// Size is the rendered size in bytes.
	Size int `json:"size" src:"fixed"`
	// SHA256 is the lower-case hex SHA-256 of the rendered content.
	SHA256 string `json:"sha256" src:"fixed"`
}

// ScaffoldPlanResult is the result of cdx_scaffold_plan (design note
// section 3.3).
type ScaffoldPlanResult struct {
	// Name is the caller's project name (it passed scaffold.ValidateName).
	Name string `json:"name" src:"caller"`
	// Template is the caller's template choice.
	Template string `json:"template" src:"caller"`
	// Files lists what "cdx new" would write, sorted by path.
	Files []PlanFile `json:"files" src:"fixed"`
	// HumanCommand is the command a person runs to create the project.
	HumanCommand string `json:"humanCommand" src:"caller"`
	// Writes is always "none": the tool never writes.
	Writes string `json:"writes" src:"fixed"`
	// Truncated is present and true only if [Fit] shortened Files (common
	// rule of design note section 3.1; never happens for the two
	// templates, which have six files each).
	Truncated bool `json:"truncated,omitempty" src:"fixed"`
	// Untrusted is ["/name", "/humanCommand"]: the name is caller text and
	// may be instruction-shaped within its grammar (oracle row S06).
	Untrusted []string `json:"untrusted" src:"fixed"`

	// origFiles is Files before Fit started (see TruncatableLists).
	origFiles []PlanFile
}

// TruncatableLists implements [Truncatable]: Files is the only list.
func (r *ScaffoldPlanResult) TruncatableLists() []ListField {
	r.origFiles = r.Files
	return []ListField{{Name: "files", Len: len(r.Files), Keep: func(n int) { r.Files = r.origFiles[:n] }}}
}

// SetTruncated implements [Truncatable].
func (r *ScaffoldPlanResult) SetTruncated() { r.Truncated = true }

// ScaffoldPlan is the pure logic of cdx_scaffold_plan: it renders the
// template in memory with scaffold.Render and reports each file's path,
// size and SHA-256. It never calls scaffold.Create and writes nothing
// (guard G2 denies scaffold.Create in this package).
//
// Errors: [CodeInput] for an unknown template, a name that fails
// scaffold.ValidateName (grammar, length, reserved names); [CodeInternal]
// when an embedded template is broken.
func ScaffoldPlan(in ScaffoldPlanInput) (*ScaffoldPlanResult, *ToolError) {
	// Lengths first (input caps, inputcaps.go); every refusal is CodeInput.
	if overCap(in.Template, MaxTemplateInput) || overCap(in.Name, MaxProjectNameInput) {
		return nil, NewError(CodeInput)
	}
	if !slices.Contains(scaffold.Templates, in.Template) {
		return nil, NewError(CodeInput)
	}
	if err := scaffold.ValidateName(in.Name); err != nil {
		return nil, NewError(CodeInput)
	}
	rendered, err := scaffold.Render(in.Template, in.Name)
	if err != nil {
		if errors.Is(err, scaffold.ErrInvalidName) || errors.Is(err, scaffold.ErrUnknownTemplate) {
			return nil, NewError(CodeInput)
		}
		return nil, NewError(CodeInternal)
	}
	files := make([]PlanFile, 0, len(rendered))
	for _, f := range rendered {
		sum := sha256.Sum256(f.Data)
		files = append(files, PlanFile{Path: f.Path, Size: len(f.Data), SHA256: hex.EncodeToString(sum[:])})
	}
	return &ScaffoldPlanResult{
		Name:         in.Name,
		Template:     in.Template,
		Files:        files,
		HumanCommand: "cdx new --template " + in.Template + " " + in.Name,
		Writes:       "none",
		Untrusted:    []string{"/name", "/humanCommand"},
	}, nil
}
