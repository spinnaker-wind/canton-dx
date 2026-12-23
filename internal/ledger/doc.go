// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package ledger is a hand-written JSON Ledger API v2 client (M1-e e1).
//
// # Role in the architecture
//
// This is the only package that talks HTTP to a ledger. The M1-e
// runner (internal/runner) depends on a narrow Ledger interface that
// *Client implements: AllocateParty and SubmitAndWait. Party-name
// mapping lives in internal/parties; step selectors live in
// internal/selector. This package does not know about scenarios,
// $Alice, or $step.created[...].
//
// # Transport and safety
//
// The package owns its http.Client: no redirects, no proxy, a
// default 30s timeout, and an X3 ban on every outgoing URL (the
// legacy tree/flats/GET-ACS paths). Authorization is never logged
// and is redacted from transport and read errors. HTTP responses
// with status >= 400 are returned as a *StatusError and never
// copy the raw body into the error string (the runner would
// otherwise store it as the step Reason and the JUnit failure
// message). The error reports only the numeric status code (never
// the HTTP reason phrase), a sanitised Content-Type, the body
// length, a 16-hex sha256 prefix, and, when present, a strictly
// allowlisted JSON "code". Request headers and tokens are not
// stored. Redirects (3xx) also omit the body and interpolate only
// the numeric code.
// ACS page
// tokens are not stored (X4). Only the stdlib net/http stack is
// used; there is no OpenAPI generator and no JSON-Schema library.
//
// Values follow the JSON API v2 rules the runner relies on: decimals
// as strings, command oneof wrappers (CreateCommand / ExerciseCommand),
// and created events that carry both templateId and packageName. The
// runner, not this package, normalizes package-name template ids and
// builds aliases from packageName. SubmitAndWait requires a
// non-empty UserID (DefaultUserID is "cdx"): Canton rejects an
// empty Commands.userId with HTTP 400 code=INVALID_TOKEN, including
// on an unauthenticated sandbox. That code is not a JWT failure.
//
// # PrepareSubmission (M3 slice S7, issue #61)
//
// Client.PrepareSubmission calls POST /v2/interactive-submission/prepare,
// the first half of Canton's interactive submission: the participant
// works out what a set of commands would do and returns a "prepared
// transaction" (serialized protobuf bytes) plus the 32-byte hash an
// external party would sign. This package only PREPARES. No execute or
// submit-prepared call exists here, a prepare call leaves the ledger
// end unchanged, and a test fails if a non-test source file names the
// interactive-submission execute routes. Decoding the returned bytes is
// the job of internal/prepared, not this package. The hash is reported,
// never verified: "decoded, hash not verified".
//
// The request is built only by encoding/json marshalling of the typed
// struct prepareWire, never by string concatenation, so a value holding
// a quote, a backslash or a control character is escaped as data. It
// explicitly sets hashingSchemeVersion HASHING_SCHEME_VERSION_V2 and
// the response must report the same scheme, otherwise the call fails.
// It ALWAYS sends synchronizerId and packageIdSelectionPreference (as []
// when empty): the real Canton 3.7.4 participant refuses a prepare
// request without them although its OpenAPI marks both optional (S0
// spike run 49173483398, fixtures in internal/prepared/testdata/real).
//
// Response size (L-5): the transport reads at most maxBody = 1 MiB. A
// successful prepare response over that is the error "prepared
// transaction too large", matching ErrPreparedTransactionTooLarge with
// errors.Is. The body is base64 inside JSON, so 1 MiB holds about
// 768 KiB of raw transaction bytes; the decoder's own input cap is
// derived from this number. An oversized ERROR body is not reported as
// a prepared transaction; other calls keep the generic "response too
// large". The cap is tested at exactly 1 MiB (accepted) and 1 MiB plus
// one byte (refused).
//
// # Bearer tokens and redaction (Y-L6, Y-L8)
//
// WithBearerToken sets "Authorization: Bearer <token>" after
// checkBearerToken accepts the token: 1 to 8192 characters of letters,
// digits and -._~+/ with optional trailing "=" (RFC 6750 b64token). That
// set has no space, control byte or non-ASCII byte, so the header cannot
// carry a CR or LF (header injection). A refusal is a fixed error that
// never repeats the token. WithAuthorization still sets any value
// verbatim and is redacted the same way.
//
// The Authorization value is redacted from every error the client
// returns, AND from everything those errors wrap (Y-L6). The earlier
// design kept the raw error and exposed it through Unwrap, so a custom
// RoundTripper that echoed the header into its error leaked it through
// errors.Unwrap, errors.As or a %+v of the chain. Now every level of the
// chain is rebuilt from redacted text and the original error is not
// reachable. What still works: errors.Is for context.Canceled,
// context.DeadlineExceeded, io.EOF, io.ErrUnexpectedEOF, os.ErrDeadlineExceeded,
// net.ErrClosed and the common connection errno values; a Timeout()
// method on levels that had one; and errors.As to *StatusError (the
// client's own error, which holds only a status and an allowlisted
// code). What is deliberately lost: errors.As to arbitrary third-party
// error types, because handing out the original value would hand out
// whatever fields it holds. Redaction removes the credential in its
// exact, lower-case, upper-case, URL-escaped, Go-quoted and hex
// spellings, checks its own output (a very short token such as "red"
// is part of the marker "[redacted]"), and bounds the chain it rebuilds
// at 32 levels.
//
// Fuzz targets (Y-L8) in fuzz_test.go: FuzzCheckBearerToken,
// FuzzCheckUserID and FuzzRedactErrorChain. Their seed corpora are
// committed under testdata/fuzz/<Name>/ and run inside plain "go test".
//
// # Credential handling (independent security review of PR #327)
//
// MEDIUM-1: fmt never prints the Authorization value. Client has a
// value-receiver Format method, so %v, %+v, %#v, %s, %q, %x and %d on a
// Client or a *Client (and on a struct, slice or map holding one) print
// "ledger.Client{base:<URL> auth:<state>}", with the state "none",
// "set(redacted)" or "refused".
//
// MEDIUM-2: New refuses any Authorization value (WithAuthorization or
// WithBearerToken) when the base URL is plain http and its host is not a
// loopback IP literal (127.0.0.0/8 or ::1). The error is fixed and
// repeats neither the credential nor the host. https is always allowed,
// and http without a credential is allowed to any host. The name
// "localhost" is NOT accepted with a credential: a name depends on the
// resolver, which can map it to a non-loopback address, and New does not
// resolve names. Write 127.0.0.1 instead. The in-repo callers use
// http://127.0.0.1:<port> (cmd/cdx jsonDialer, internal/lifecycle).
//
// LOW-1: a redacted timeout level implements Timeout() and Temporary()
// (always false), so errors.As to net.Error matches on authed clients as
// it does on unauthenticated ones.
//
// INFO-3: rejectLegacy refuses every route under
// /v2/interactive-submission/ other than prepare, for every method, so
// the transport itself refuses the interactive execute routes. The
// source scan TestNoExecutePathInPackage stays as a second layer.
//
// # Paging loop bound (Y-L7)
//
// GetUpdatesPage returns one page and does not loop; its doc comment
// says the loop belongs to the caller. The loop bound and the
// repeated-token (unchanged nextPageToken) fault injection are covered
// at the consumer, in internal/observe (MaxPages = 64 pages per read,
// and a read that cannot be shown complete is reported inconclusive),
// not inside GetUpdatesPage. S7 states this and does not change
// GetUpdatesPage.
//
// Live fixtures against a real dpm sandbox are an e5 concern; the
// testdata in this package is hand-written from the published API
// shapes and is labeled as such.
package ledger
