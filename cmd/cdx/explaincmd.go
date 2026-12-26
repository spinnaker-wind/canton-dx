// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// This file implements "cdx explain <code|file|->" (M3 slice S4, SPEC
// section 7 row "cdx explain" and section 9; independent security review M-4 items 1-6;
// reference docs/cdx-explain.md). It explains a Canton or Daml ledger
// error from the catalog built into cdx (internal/errcatalog). It is a
// pure local lookup: it opens no network connection, starts no process,
// and contacts no ledger. TestExplainImportGuard enforces that.
//
// Input, decided from the one positional argument:
//
//   - "-": standard input, read through io.LimitReader with the 256 KiB
//     cap of errcatalog.MaxInputBytes (one extra byte proves overflow);
//   - a well-formed code (errcatalog.NormalizeCode accepts it): a lookup
//     by code, for example CONTRACT_NOT_FOUND or contract_not_found;
//   - anything else: a file path relative to the working directory, read
//     through safeio.ReadFile with the same 256 KiB cap. safeio refuses
//     absolute paths, "..", symbolic links and non-regular files.
//
// File and standard input hold either one bare code, a JSON Ledger API
// JsCantonError body (strict typed decode, one document), or raw error
// text such as a log line (searched by errcatalog.Catalog.Match).
//
// Output is catalog text plus the matched code. An unknown but
// well-formed code is a normal result (exit 0): the code is shown through
// errcatalog.DisplayCode (sanitized, at most 128 characters, quoted) with
// a generic message. Raw server message text is never printed, on any
// path, and neither is any part of an unreadable or malformed input other
// than a sanitized, quoted file name.
//
// Exit codes:
//
//   - 0: an entry was printed, an unknown code was reported, or help was
//     printed;
//   - 4: invalid input: no argument or more than one, an unknown flag,
//     the remote flags --endpoint or --command-id ("remote lookup is not\n//     supported"), a malformed code that is not a readable
//     file, an oversized (> 256 KiB), unreadable or refused file, a
//     failed standard input read, input that is not valid UTF-8 text or
//     holds NUL, an empty input, or JSON that is not one well-formed
//     JsCantonError object;
//   - 2: standard output cannot be written;
//   - 10: internal error: the catalog built into cdx does not load.

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// explainHelp is the help text of "cdx explain", without the closing scope
// sentence. Help appends a blank line and claims.Scope. Changing this text
// changes what users see, so the golden file
// testdata/explain-help.stdout.txt must change with it.
const explainHelp = `usage: cdx explain <code|file|->

Explain a Canton or Daml ledger error from the error catalog built into
cdx.

The one argument is one of:
  code   a Canton error id, for example CONTRACT_NOT_FOUND (case and
         surrounding spaces do not matter)
  file   a file in the current directory holding a saved JSON Ledger API
         error body (JsCantonError), a bare code, or raw error text such
         as a log line; at most 256 KiB. The path is relative to the
         current directory; absolute paths, "..", symbolic links and
         non-regular files are refused
  -      read the same content from standard input, at most 256 KiB

An argument that is a well-formed code (letters, digits and "_", 3 to 64
characters, starting with a letter) is looked up as a code; any other
argument is read as a file. To read a file whose name is a well-formed
code, write it with "./", for example "./CONTRACT_NOT_FOUND".

The output is catalog text only. The server's own message text is never
repeated. A code the catalog does not hold is shown sanitized, truncated to 128 characters,
and quoted, with a generic message, and the command still exits 0.

cdx explain reads the catalog built into the binary, a local file or
standard input. It contacts no ledger or network and runs no other
program. The remote lookup flags --endpoint and --command-id are not
supported and are refused with exit 4.

Exit codes: 0 explained, unknown code reported, or help printed; 4
invalid input (missing or extra argument, unknown flag, remote flag,
malformed, oversized, unreadable or refused file or standard input,
malformed JSON); 2 standard output cannot be written; 10 the built-in
catalog is broken.

Examples:
  cdx explain CONTRACT_NOT_FOUND
  cdx explain error.json
  cdx explain - < error.log

Flags:
  -h, --help   show this help
`

// explainHint is the closing line of a "cdx explain" usage error.
const explainHint = `Run "cdx explain --help" for options.`

// explainRemoteMsg is the one-line message for --endpoint or
// --command-id (M-4 item 1, Q-M3-9). It is printed alone, with no scope
// sentence, because the requirement is a one-line message.
const explainRemoteMsg = "remote lookup is not supported"

// explainGeneric is the generic message printed for an unknown code
// (SPEC section 9: "the code verbatim plus a generic message") and for
// raw text that names no catalog code and no signal phrase.
const explainGeneric = "No catalog entry. This is not one of the 10 Canton error codes in the cdx error catalog; see the Canton error code documentation for details."

// explainErrBody is the typed shape of a JSON Ledger API JsCantonError
// body, the same fields the catalog tests pin. Only Code is used. Cause,
// context and the other fields are decoded so the document is checked
// against the schema, and are then discarded: they hold server text and
// are never printed. The decoder refuses unknown fields, so a body with
// a field outside this list is malformed input.
type explainErrBody struct {
	// Code is the Canton error id, for example "CONTRACT_NOT_FOUND".
	Code string `json:"code"`
	// Cause is the server message text. Never printed.
	Cause string `json:"cause"`
	// CorrelationID is the ledger correlation id, or null.
	CorrelationID *string `json:"correlationId"`
	// TraceID is the trace id, or null.
	TraceID *string `json:"traceId"`
	// Context holds string metadata such as the category.
	Context map[string]string `json:"context"`
	// Resources lists resource type and id pairs.
	Resources [][]string `json:"resources"`
	// ErrorCategory is the numeric Canton category id.
	ErrorCategory int `json:"errorCategory"`
	// GRPCCodeValue is the numeric gRPC status.
	GRPCCodeValue int `json:"grpcCodeValue"`
	// RetryInfo is the retry hint, or null.
	RetryInfo *string `json:"retryInfo"`
	// DefiniteAnswer says whether the command definitely failed, or null.
	DefiniteAnswer *bool `json:"definiteAnswer"`
}

// runExplainCmd implements "cdx explain" in the process working directory,
// reading "-" from the process standard input.
func runExplainCmd(args []string, stdout, stderr io.Writer) int {
	return runExplain(".", os.Stdin, args, stdout, stderr)
}

// isRemoteFlag reports whether arg is the --endpoint or --command-id flag,
// in any spelling Go's flag package accepts (one or two dashes, with or
// without "=value"). arg is one command-line token.
func isRemoteFlag(arg string) bool {
	if !strings.HasPrefix(arg, "-") || arg == "-" {
		return false
	}
	name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = name[:i]
	}
	return name == "endpoint" || name == "command-id"
}

// explainUsage writes a "cdx explain" usage error with the hint line and
// returns exit 4.
func explainUsage(stderr io.Writer, message string) int {
	_, _ = fmt.Fprintf(stderr, "%s\n%s\n", message, explainHint)
	return int(exitcode.InvalidInput)
}

// runExplain implements "cdx explain" with rootDir as the directory file
// paths are relative to and stdin as the source for "-". args is the
// argument list after "explain". The result is the process exit code (see
// the file comment).
func runExplain(rootDir string, stdin io.Reader, args []string, stdout, stderr io.Writer) int {
	// Remote flags are refused before anything else is parsed or read, so
	// no input is touched for them. Only tokens before "--" count, because
	// after "--" a token is an operand.
	for _, a := range args {
		if a == "--" {
			break
		}
		if isRemoteFlag(a) {
			_, _ = fmt.Fprintln(stderr, explainRemoteMsg)
			return int(exitcode.InvalidInput)
		}
		if a == "-h" || a == "--help" {
			break
		}
	}
	flags := flag.NewFlagSet("explain", flag.ContinueOnError)
	operands, err := parseFlags(flags, args)
	var oe *optionError
	switch {
	case errors.Is(err, flag.ErrHelp):
		return emit(stdout, stderr, explainHelp+"\n"+claims.Scope+"\n")
	case errors.As(err, &oe):
		return explainUsage(stderr, fmt.Sprintf("cdx: explain: unknown option %s.", quote(oe.Token)))
	case err != nil:
		return explainUsage(stderr, "cdx: explain: invalid option.")
	case len(operands) == 0:
		return explainUsage(stderr, "cdx: explain: no code, file or - given.")
	case len(operands) > 1:
		return explainUsage(stderr, fmt.Sprintf("cdx: explain: unexpected argument %s; give one code, file or -.", quote(operands[1])))
	}
	cat, err := errcatalog.Embedded()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "cdx: explain: internal error: the built-in error catalog does not load.")
		return int(exitcode.Internal)
	}
	arg := operands[0]
	switch arg {
	case "-":
		// Read at most cap+1 bytes: a longer stream is oversized.
		data, rerr := io.ReadAll(io.LimitReader(stdin, errcatalog.MaxInputBytes+1))
		if rerr != nil {
			return explainUsage(stderr, "cdx: explain: cannot read standard input.")
		}
		if len(data) > errcatalog.MaxInputBytes {
			return explainUsage(stderr, "cdx: explain: standard input is larger than 256 KiB.")
		}
		return explainContent(cat, data, "standard input", stdout, stderr)
	default:
		if _, ok := errcatalog.NormalizeCode(arg); ok {
			return explainCode(cat, arg, stdout, stderr)
		}
		data, rerr := safeio.ReadFile(rootDir, arg, errcatalog.MaxInputBytes)
		switch {
		case errors.Is(rerr, safeio.ErrTooLarge):
			return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s is larger than 256 KiB.", quote(arg)))
		case rerr != nil:
			if isCDXDiagnosticCode(arg) {
				return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s is a cdx diagnostic or report reason code, not a Canton or Daml ledger error code; cdx explain covers Canton/Daml ledger errors only. See docs/troubleshooting.md and docs/reference/schemas.md.", quote(arg)))
			}
			// The reason may name the path; the path is printed sanitized
			// and quoted, and the reason itself is not repeated.
			return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s is not a known error code and cannot be read as a file in the current directory.", quote(arg)))
		}
		return explainContent(cat, data, quote(arg), stdout, stderr)
	}
}

// upperHyphenCode matches uppercase hyphenated cdx diagnostic and report
// reason codes such as CDX-E-MCP-PATH, CDX-W-DERIVED-MISMATCH, and
// OBSERVED-PRESENT. Lowercase tokens such as "not-a-code" do not match.
var upperHyphenCode = regexp.MustCompile("^[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)+$")

// isCDXDiagnosticCode reports whether arg looks like a cdx diagnostic or
// report reason code rather than a Canton/Daml ledger error code or file
// path. It is checked only after safeio.ReadFile fails, so an existing
// file with such a name is still read as a file.
func isCDXDiagnosticCode(arg string) bool {
	if strings.ContainsAny(arg, "/\\.") {
		return false
	}
	if len(arg) > 4 && strings.HasPrefix(strings.ToUpper(arg), "CDX-") {
		return true
	}
	return upperHyphenCode.MatchString(arg)
}

// explainCode looks up one code and prints its entry, or the unknown-code
// result. code is a well-formed code as typed (NormalizeCode accepted it).
func explainCode(cat *errcatalog.Catalog, code string, stdout, stderr io.Writer) int {
	if e, ok := cat.Lookup(code); ok {
		return emit(stdout, stderr, formatExplainEntry(e, ""))
	}
	return emit(stdout, stderr, formatExplainUnknown(code))
}

// explainContent explains the bytes of a file or of standard input. data is
// the content (already within the cap); source names it in messages
// ("standard input" or a quoted file name).
func explainContent(cat *errcatalog.Catalog, data []byte, source string, stdout, stderr io.Writer) int {
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s is not valid UTF-8 text.", source))
	}
	text := string(data)
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s is empty.", source))
	}
	// A bare code.
	if _, ok := errcatalog.NormalizeCode(trimmed); ok {
		return explainCode(cat, trimmed, stdout, stderr)
	}
	// A JSON document: it must be one JsCantonError object.
	if trimmed[0] == '{' || trimmed[0] == '[' {
		if trimmed[0] == '[' {
			return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s is not a JSON error object.", source))
		}
		dec := json.NewDecoder(strings.NewReader(trimmed))
		dec.DisallowUnknownFields()
		var body explainErrBody
		if err := dec.Decode(&body); err != nil {
			return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s is not a valid JSON error body (JsCantonError).", source))
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s holds more than one JSON document.", source))
		}
		if body.Code != "" {
			if _, ok := errcatalog.NormalizeCode(body.Code); !ok {
				return explainUsage(stderr, fmt.Sprintf("cdx: explain: the code in %s is not a well-formed error code.", source))
			}
			if e, ok := cat.Lookup(body.Code); ok {
				return emit(stdout, stderr, formatExplainEntry(e, ""))
			}
			// A well-formed code the catalog lacks: it may still be
			// recognized by a signal phrase in the body text; otherwise
			// the unknown-code result names the code, sanitized.
			if m, found, merr := cat.Match(text); merr == nil && found {
				return emit(stdout, stderr, formatExplainEntry(m.Entry, string(m.Kind)))
			}
			return emit(stdout, stderr, formatExplainUnknown(body.Code))
		}
		// No code field: fall through to matching the raw text.
	}
	m, found, merr := cat.Match(text)
	if merr != nil {
		return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s is not valid input.", source))
	}
	if found {
		return emit(stdout, stderr, formatExplainEntry(m.Entry, string(m.Kind)))
	}
	// Nothing matched. A single token is a malformed code (exit 4); longer
	// text is an error cdx does not recognize, reported without echoing it.
	if len(strings.Fields(trimmed)) == 1 && trimmed[0] != '{' {
		return explainUsage(stderr, fmt.Sprintf("cdx: explain: %s holds a malformed error code.", source))
	}
	return emit(stdout, stderr, "Unknown error.\n\n"+explainGeneric+"\n")
}

// wrapExplainText folds s into lines of at most width characters, broken
// at spaces, each prefixed with indent. s is catalog text (printable
// ASCII), so byte length equals character count.
func wrapExplainText(s, indent string, width int) string {
	var b strings.Builder
	line := 0
	for _, w := range strings.Fields(s) {
		switch {
		case line == 0:
			b.WriteString(indent)
			line = len(indent)
		case line+1+len(w) > width:
			b.WriteString("\n" + indent)
			line = len(indent)
		default:
			b.WriteString(" ")
			line++
		}
		b.WriteString(w)
		line += len(w)
	}
	b.WriteString("\n")
	return b.String()
}

// formatExplainEntry renders one catalog entry. e is a copy of the entry;
// every field is printable ASCII validated by the loader. matchedBy is ""
// for a lookup by code, or the MatchKind ("code" or "signal") when the
// entry was found in file or standard input text.
func formatExplainEntry(e errcatalog.Entry, matchedBy string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", e.Code)
	fmt.Fprintf(&b, "category: %s\n", e.Category)
	fmt.Fprintf(&b, "canton category: %s (%d, gRPC %s)\n", e.CantonCategory, e.CantonCategoryID, e.GRPCStatus)
	if matchedBy != "" {
		fmt.Fprintf(&b, "matched by: %s\n", matchedBy)
	}
	b.WriteString("\nsummary:\n")
	b.WriteString(wrapExplainText(e.Summary, "  ", 78))
	b.WriteString("\ncause:\n")
	b.WriteString(wrapExplainText(e.Cause, "  ", 78))
	b.WriteString("\nremediation:\n")
	for i, r := range e.Remediation {
		prefix := fmt.Sprintf("  %d. ", i+1)
		wrapped := wrapExplainText(r, strings.Repeat(" ", len(prefix)), 78)
		b.WriteString(prefix + strings.TrimPrefix(wrapped, strings.Repeat(" ", len(prefix))))
	}
	fmt.Fprintf(&b, "\ndocs: %s\n", e.DocsURL)
	fmt.Fprintf(&b, "source: %s\n", e.SourceURL)
	if len(e.Corpus) > 0 {
		fmt.Fprintf(&b, "corpus: %s\n", strings.Join(e.Corpus, ", "))
	}
	return b.String()
}

// formatExplainUnknown renders the result for a well-formed code the
// catalog does not hold. code is shown only through
// errcatalog.DisplayCode: sanitized, capped at 128 characters, quoted.
func formatExplainUnknown(code string) string {
	return "Unknown error code " + errcatalog.DisplayCode(code) + ".\n\n" + explainGeneric + "\n"
}
