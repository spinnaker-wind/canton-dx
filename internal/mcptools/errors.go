// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

// ErrorCode is one stable tool-error code of design note section 9. The
// set is closed: [NewError] maps anything else to [CodeInternal].
type ErrorCode string

// The tool-error codes (design note section 9). A tool execution error is
// returned to the client as isError: true with {code, category, message};
// protocol problems (unknown method, malformed JSON-RPC) stay JSON-RPC
// errors and never use these codes.
const (
	// CodeInput: an argument fails a handler check after the schema.
	CodeInput ErrorCode = "CDX-E-MCP-INPUT"
	// CodePath: path grammar failure, symlink, FIFO, directory, hard link.
	CodePath ErrorCode = "CDX-E-MCP-PATH"
	// CodeTooLarge: a file over its byte cap, or a schema result over the
	// output cap.
	CodeTooLarge ErrorCode = "CDX-E-MCP-TOO-LARGE"
	// CodeNotFound: file, step or party not found.
	CodeNotFound ErrorCode = "CDX-E-MCP-NOT-FOUND"
	// CodeParse: the file is not valid JSON or YAML at all.
	CodeParse ErrorCode = "CDX-E-MCP-PARSE"
	// CodeSchema: wrong schema constant, unknown field, wrong type.
	CodeSchema ErrorCode = "CDX-E-MCP-SCHEMA"
	// CodeBusy: another call holds the single call slot.
	CodeBusy ErrorCode = "CDX-E-MCP-BUSY"
	// CodeTimeout: the 10-second deadline passed.
	CodeTimeout ErrorCode = "CDX-E-MCP-TIMEOUT"
	// CodeInternal: a recovered panic or an internal failure.
	CodeInternal ErrorCode = "CDX-E-MCP-INTERNAL"
	// CodeWorkspace: the workspace pin changed.
	CodeWorkspace ErrorCode = "CDX-E-MCP-WORKSPACE"
	// CodeLimit: an element, depth or string cap of the report reader.
	CodeLimit ErrorCode = "CDX-E-MCP-LIMIT"
)

// ErrorCategory is the category field of a tool error (design note
// section 3.1): input, policy, environment, not_found or internal.
type ErrorCategory string

// The error categories.
const (
	CategoryInput       ErrorCategory = "input"
	CategoryPolicy      ErrorCategory = "policy"
	CategoryEnvironment ErrorCategory = "environment"
	CategoryNotFound    ErrorCategory = "not_found"
	CategoryInternal    ErrorCategory = "internal"
)

// errorRow is the fixed category and message of one code.
type errorRow struct {
	category ErrorCategory
	message  string
}

// errorTable is the closed table of design note section 9. Every message
// is fixed text: it never contains input text, a path or an
// operating-system error string, so an error result cannot carry
// attacker-chosen bytes back to the model.
var errorTable = map[ErrorCode]errorRow{
	CodeInput:     {CategoryInput, "An argument was not accepted by the tool."},
	CodePath:      {CategoryInput, "The path was not accepted: it must name a regular file inside the workspace."},
	CodeTooLarge:  {CategoryInput, "The input or the result is larger than the tool allows."},
	CodeNotFound:  {CategoryNotFound, "The requested file, step or party was not found."},
	CodeParse:     {CategoryInput, "The file could not be parsed."},
	CodeSchema:    {CategoryInput, "The file does not follow its schema."},
	CodeBusy:      {CategoryPolicy, "Another tool call is running; try again when it has finished."},
	CodeTimeout:   {CategoryPolicy, "The tool call took longer than its deadline."},
	CodeInternal:  {CategoryInternal, "The tool failed internally."},
	CodeWorkspace: {CategoryEnvironment, "The workspace changed after the server started; restart the server."},
	CodeLimit:     {CategoryInput, "The file exceeds a size, count or depth limit of the reader."},
}

// ToolError is the body of a tool execution error: the JSON object a
// client sees with isError: true. All three fields come from
// [errorTable].
type ToolError struct {
	// Code is the stable error code, for example "CDX-E-MCP-INPUT".
	Code ErrorCode `json:"code" src:"fixed"`
	// Category is the coarse class of the error.
	Category ErrorCategory `json:"category" src:"fixed"`
	// Message is the fixed explanation of the code.
	Message string `json:"message" src:"fixed"`
}

// Error implements the error interface with the code and the fixed
// message, so a ToolError can travel through Go error plumbing.
func (e *ToolError) Error() string { return string(e.Code) + ": " + e.Message }

// NewError returns the tool error for code, with its fixed category and
// message. A code outside the closed table gives the [CodeInternal] error,
// so a typo can never produce an error with a made-up shape.
func NewError(code ErrorCode) *ToolError {
	row, ok := errorTable[code]
	if !ok {
		code, row = CodeInternal, errorTable[CodeInternal]
	}
	return &ToolError{Code: code, Category: row.category, Message: row.message}
}

// ErrorCodes returns every code of the closed table, for tests and for
// the documentation generator of a later slice. The order is the order of
// design note section 9.
func ErrorCodes() []ErrorCode {
	return []ErrorCode{
		CodeInput, CodePath, CodeTooLarge, CodeNotFound, CodeParse, CodeSchema,
		CodeBusy, CodeTimeout, CodeInternal, CodeWorkspace, CodeLimit,
	}
}
