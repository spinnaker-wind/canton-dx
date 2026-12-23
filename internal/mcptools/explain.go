// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"regexp"

	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
)

// ToolExplainError is the MCP name of the error-explanation tool.
const ToolExplainError = "cdx_explain_error"

// UnknownCodeMessage is the fixed text returned for a well-formed code
// that is not in the catalog (design note section 3.2). It never repeats
// anything the caller sent.
const UnknownCodeMessage = "This code is not in the cdx error catalog. cdx explains catalog codes only; raw server text is never passed on."

// ExplainCodePattern is the one grammar of the cdx_explain_error "code"
// argument, as the source text of a regular expression. It is exported so
// that the MCP input schema (package internal/mcpserver, slice S5b) is
// built from the very same string the handler compiles, instead of a second
// copy that could drift (decision M4S5b-D1, closing the independent security reviewer's condition on
// decision M4S2-D1 of the review of PR 346: "the schema and handler
// patterns must be tested to agree, with a twin").
//
// History. Design note section 3.2 first froze the upper-case-only pattern
// ^[A-Z0-9_.-]{3,80}$, but oracle row E02 requires the lower-case
// "contract_not_found" to find CONTRACT_NOT_FOUND. The handler therefore
// accepts lower-case letters (errcatalog.NormalizeCode upper-cases the code
// and re-validates it against the stricter catalog grammar), and S5b widens
// the advertised schema to match, so that E02 stays a normal lookup and not
// a schema rejection. The handler is the authority; the schema only
// advertises it.
const ExplainCodePattern = `^[A-Za-z0-9_.-]{3,80}$`

// explainInputPattern is the handler's compiled copy of [ExplainCodePattern]
// (the pure function repeats the check so it is safe when called directly).
var explainInputPattern = regexp.MustCompile(ExplainCodePattern)

// ExplainErrorInput is the argument object of cdx_explain_error.
type ExplainErrorInput struct {
	// Code is the error code the caller asks about, for example
	// "CONTRACT_NOT_FOUND".
	Code string `json:"code"`
}

// CantonCategory is the Canton error category of a catalog entry.
type CantonCategory struct {
	// Name is the Canton ErrorCategory name.
	Name string `json:"name" src:"fixed"`
	// ID is the numeric Canton category id.
	ID int `json:"id" src:"fixed"`
	// GRPCStatus is the gRPC status the category maps to.
	GRPCStatus string `json:"grpcStatus" src:"fixed"`
}

// ExplainErrorResult is the result of cdx_explain_error (design note
// section 3.2). For a catalog hit every text field is catalog text byte
// for byte; for an unknown code only Code, Known, Message and Untrusted
// are present.
type ExplainErrorResult struct {
	// Code is the catalog code (hit) or the normalized, screened code
	// (unknown; [InvalidIdentifier] when the screen refuses it).
	Code string `json:"code" src:"caller"`
	// Known is true for a catalog hit.
	Known bool `json:"known" src:"fixed"`
	// Category is the cdx category of the entry (hit only).
	Category string `json:"category,omitempty" src:"fixed"`
	// CantonCategory is the Canton category of the entry (hit only).
	CantonCategory *CantonCategory `json:"cantonCategory,omitempty" src:"fixed"`
	// Summary is the one-line explanation (hit only).
	Summary string `json:"summary,omitempty" src:"fixed"`
	// LikelyCause is the catalog's likely cause (hit only).
	LikelyCause string `json:"likelyCause,omitempty" src:"fixed"`
	// Remediation lists what to try, in order (hit only).
	Remediation []string `json:"remediation,omitempty" src:"fixed"`
	// Docs are the documentation and source links; printed, never fetched
	// (hit only).
	Docs []string `json:"docs,omitempty" src:"fixed"`
	// Message is [UnknownCodeMessage] (unknown code only).
	Message string `json:"message,omitempty" src:"fixed"`
	// Untrusted lists the JSON pointers of caller- or file-derived fields:
	// empty for a hit, ["/code"] for an unknown code.
	Untrusted []string `json:"untrusted" src:"fixed"`
}

// ExplainError is the pure logic of cdx_explain_error. It never reads a
// file other than the embedded catalog, and never matches free text (the
// file and standard-input matching of "cdx explain" is not exposed).
//
// Errors: [CodeInput] when the code is outside the input pattern or fails
// errcatalog.NormalizeCode (oracle row E08); [CodeInternal] when the
// embedded catalog cannot be loaded.
func ExplainError(in ExplainErrorInput) (*ExplainErrorResult, *ToolError) {
	// The length is tested before the pattern (input caps, inputcaps.go).
	if overCap(in.Code, MaxErrorCodeInput) || !explainInputPattern.MatchString(in.Code) {
		return nil, NewError(CodeInput)
	}
	norm, ok := errcatalog.NormalizeCode(in.Code)
	if !ok {
		return nil, NewError(CodeInput)
	}
	cat, err := errcatalog.Embedded()
	if err != nil {
		return nil, NewError(CodeInternal)
	}
	entry, found := cat.Lookup(norm)
	if !found {
		var echo Echo
		return &ExplainErrorResult{
			Code:      echo.Identifier(GrammarCode, norm),
			Known:     false,
			Message:   UnknownCodeMessage,
			Untrusted: []string{"/code"},
		}, nil
	}
	return &ExplainErrorResult{
		Code:     entry.Code,
		Known:    true,
		Category: string(entry.Category),
		CantonCategory: &CantonCategory{
			Name:       entry.CantonCategory,
			ID:         entry.CantonCategoryID,
			GRPCStatus: entry.GRPCStatus,
		},
		Summary:     entry.Summary,
		LikelyCause: entry.Cause,
		Remediation: entry.Remediation,
		Docs:        []string{entry.DocsURL, entry.SourceURL},
		Untrusted:   []string{},
	}, nil
}
