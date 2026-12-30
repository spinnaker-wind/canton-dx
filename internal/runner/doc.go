// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package runner walks an in-memory scenario against a ledger:
// upload the scenario's DARs, allocate parties, substitute $Party and
// typed selectors, submit create then exercise, evaluate per-step Fails
// expectations, optionally observe each committed step per party, and
// build both a JUnit suite and a Report v1 document.
//
// # Role in the architecture
//
// This is the orchestration layer. It sits on top of three tighter
// packages and does not replace them:
//
//   - internal/ledger is the JSON Ledger API v2 client (HTTP, a ban on
//     the legacy tree, flats, and GET-ACS paths, and redaction). The
//     runner talks to it through the Ledger interface so unit tests can
//     use an in-memory Fake.
//   - internal/parties builds run-unique hints and maps scenario
//     names (Alice) to ledger party ids. Run calls parties.Allocate
//     once per name before the first step.
//   - internal/selector parses $step.created[Template] and
//     $step.result and stores each committed step's contracts and
//     exercise result for later steps.
//
// DAR files are read with internal/safeio (workspace-confined, size
// capped). DAR upload, ledger end reads, and per-party observe go
// through the DARUploader, LedgerEnder, and Observer seams in Deps, so
// the runner imports no auth or observe code; the caller adapts its
// ledger client and observe component to them.
//
// The JUnit view of the run is assembled with internal/junit.
// Suite.PreserveOrder is set so cases appear in execution order. The
// ledger commandId is <runID>-<stepID>.
//
// # What this package does not do
//
// YAML parsing is not in this package: a Scenario is an in-memory
// value. Only per-step Fails (expect failure vs. expect commit) is
// evaluated here; other expect clauses and invariants are not
// evaluated. DAR build, JWT minting, the ledger client behind each
// seam, and CLI wiring (`cdx test`) are outside this package.
//
// # DARs, observe, and run bounds
//
// RunWith takes optional seams in Deps. Scenario.DARs are read
// through safeio.ReadFile under Deps.Workspace (at most MaxDARBytes
// each, at most MaxDARCount paths, and at most MaxDARAggregateBytes
// combined) and uploaded in order through Deps.Uploader before any
// party is allocated. When Scenario.DARData is set, those bytes are
// uploaded in the same way and no path is opened; checkDeps applies
// the same count and aggregate caps. DARData and DARs are mutually
// exclusive: checkDeps refuses a scenario that sets both.
// Deps.AdminUserID is always required, with no default;
// an empty value fails closed before any ledger call. When
// Deps.Observer is set, RunWith provisions it once as
// Deps.AdminUserID after allocation, reads
// the ledger end before each submit and after each committed step,
// and stores each party's events in Document.Steps[i].Observed. Every
// committed step also gets Document.Steps[i].Diff (diff.go, diffOf):
// the contracts its update created and archived, from the union of the
// submit response and every party's view of that update; a contract
// created and archived in one update is listed in both. An
// *InconclusiveError from Observe adds an inconclusive
// "<step>.observe" assertion, turns the step's JUnit case
// inconclusive if it would otherwise pass, and stops the run, as
// does a projection for a party that was not provisioned or a second
// projection for one party (reason WRONG-PARTY-READ); any other
// observe error is returned. After any stop, the steps not
// run are listed in Document.Steps with status "skipped" only; they
// get no JUnit case, no assertion, and no StepOutcome.
//
// # The read window and a failed ledger-end read
//
// With an Observer, Document.Meta.ReadInterval is the ledger offset
// window (before, after]: "before" is the ledger end read just before
// the first submitted step, and "after" is the ledger end that closes
// the last step that ran. It is an offset pair, not a duration, and a
// caller-supplied Deps.Meta.ReadInterval is discarded. Both ends are
// plain decimal strings (formatOffset), and the field is published only
// when both were read and after >= before; without an Observer it stays
// nil and no ledger end is read. When the last step that ran was
// observed, its observe read is the "after" end; otherwise (an expected
// rejection, a hard failure, an inconclusive submit or an observe stop)
// one trailing ledger-end read supplies it. A ledger-end read that fails
// or is unusable (a negative offset, or after below before) before a
// step is submitted, or on that trailing read, is not an error result:
// RunWith returns the report with one inconclusive JUnit case and one
// inconclusive assertion named "run.ledger-end", so cdx test exits 6.
// When the failed read is before a step is submitted, that step and every
// later step are listed as "skipped" and the step gets no case of its
// own. A ledger-end read that fails after a step has committed is still
// returned as an error. Design note and oracle table:
// docs/design/m2-70-part4-read-interval.md. Submits use
// Deps.ActingUserID, or ledger.DefaultUserID only when no
// Deps.Tokens source is set. The whole run is bounded by
// Deps.Timeout, or DefaultRunTimeout when it is zero.
//
// # Live sandbox hook
//
// TestLiveSandboxRunner (linux, skip when dpm or the smoke DAR is
// absent) starts one local sandbox with the already-pinned dpm and
// Daml SDK, uploads the M0 smoke DAR, allocates parties, and runs
// a create-then-Archive scenario against the real JSON Ledger API
// v2. Every submit sends Commands.userId "cdx"
// (ledger.DefaultUserID); Canton requires a non-empty userId
// even when the sandbox is unauthenticated, and an empty value
// is rejected as HTTP 400 code=INVALID_TOKEN. No Authorization
// header is sent. The Archive step uses a short $step.created[Smoke:Note]
// selector so the runner can send the contract's full stored templateId.
// After Stop it asserts the process group is gone and the ports
// are free. When CDX_E5_FIXTURE_DIR is set, it writes live response
// bodies (ledger-end, allocate, submit-and-wait, update-by-id,
// including an update oneof wrapper when the ledger sends one) as
// a supplement to the hand-written fixtures in
// internal/ledger/testdata. The go job skips this test cleanly
// when dpm is not on the machine. The existing sdk job runs it
// after sandbox-smoke and sandbox-s4, with no new job, Action,
// install, or pin; it reuses the already-pinned Go tarball via
// ./ci.sh go-install so the hook can call go test.
//
// # Failure and validation
//
// checkScenario runs before any allocate or submit. Every step id
// must satisfy selector.ValidStep, so a typo such as
// "step 1" fails closed with zero ledger calls. Substitution errors
// and rejected submits become a failed StepOutcome; a programming
// error (duplicate store key) is returned to the caller. Only a ledger
// rejection can satisfy Step.Fails, and an expected failure keeps its
// reason in the report. The runner finds the ledger client's
// *ledger.StatusError with errors.As: a rejection is an HTTP 400 or 409
// answer whose body decoded as a ledger error (a non-empty Code) with a
// code meaning the ledger evaluated and rejected the command:
// DAML_AUTHORIZATION_ERROR, LOCAL_VERDICT_LOCKED_CONTRACTS,
// DAML_INTERPRETATION_ERROR, UNHANDLED_EXCEPTION,
// INTERPRETATION_USER_ERROR, TEMPLATE_PRECONDITION_VIOLATED,
// DUPLICATE_CONTRACT_KEY, INCONSISTENT_CONTRACT_KEY, or
// CONTRACT_NOT_ACTIVE. An error that is
// not a *ledger.StatusError never counts, whatever its text. On a step
// marked Fails, a 3xx, a 401 or
// 403 whatever its body, UNAUTHENTICATED or PERMISSION_DENIED on a 400
// or 409, and a 2xx the client cannot decode or that has no update id
// are hard failures: the step's JUnit case and "<step>.fails"
// assertion are "fail" with a "hard failure: " reason, and the run
// stops. The hard-failure check still reads the client's error text;
// tests against the real client pin it. Any other submit error, such as a context
// deadline or cancellation, a transport error, any 404, a 429 or 5xx,
// a bare or undecodable 400 or 409, another code on a 400 or 409
// (such as INVALID_TOKEN, DUPLICATE_COMMAND, INVALID_ARGUMENT, or an
// unknown code), a body over the client's size limit, a connection
// dropped mid-body, or an untyped error that only reads like a
// rejection, and any step failure after the run
// context is done, is inconclusive: the step's JUnit case and
// "<step>.fails" assertion say so, with the error kept as the reason,
// and the run stops. Callers must not put tokens or
// other secrets in the ledger base URL, because a transport error's
// reason includes the request URL, and RunWith returns DAR upload,
// provision, ledger end, and observe errors wrapped or unchanged,
// so their text may include it too. A substitution or selector error
// (an unknown step, selector, party, or $ token), or a committed
// submit whose events cannot be parsed, is a hard failure, even on a
// Fails step; the run stops and the report is kept. An unknown $
// token is an error (the run fails closed). A "$$" escape for a
// literal dollar is not implemented; add it only if a scenario ever
// needs a literal $ in an argument.
package runner
