// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package observe reads what each scenario party can see on the ledger,
// using one read-only user per party, and refuses to report a view it
// cannot prove is complete.
//
// # Key terms
//
//   - Party: an identity on a Canton ledger, for example "Alice::1220ab".
//     Contracts and events are visible only to the parties involved.
//   - Ledger API user: a named account on one participant node (the
//     server a client talks to) that holds rights. A CanReadAs(P) right
//     lets the user read what party P can see and never lets it submit
//     commands.
//   - Offset: a position in this participant's ledger. It only grows,
//     and every committed update (such as a transaction) has one.
//   - Window: the offsets (before, after], meaning greater than before
//     and at most after. A caller records the ledger end before and after
//     a scenario step; the window then holds exactly that step's updates.
//   - Witness parties: for each event, the requested parties that the
//     participant says were told about it. A read for party P should only
//     ever show events whose witness parties are exactly [P].
//   - Projection: one party's complete view of a window, as returned here.
//   - JSON Web Token (JWT): a signed text credential. The participant
//     reads the user from its "sub" (subject) claim, checks "aud"
//     (audience) against its configuration, and refuses it after "exp"
//     (expiry). HS256 means the token is signed with HMAC-SHA-256 and a
//     shared secret.
//   - Inconclusive: a result that cannot be trusted either way. It is a
//     failure, never a warning or a skip.
//
// # Role in the architecture
//
// The scenario runner (internal/runner) submits each step as the acting
// user, records the ledger end before and after each committed step and
// calls Observe to learn what every party saw. "cdx test" connects the
// two in cmd/cdx/testobserve.go (sandboxObserver), so every cdx test run
// fills steps[i].observed in its report. The pass or fail decision is
// made elsewhere: the normalized report is compared with the committed
// golden (cdx test --golden); this package only collects and verifies
// the views, and makes no pass or fail decision about privacy.
//
// The sandbox cdx test starts has no authentication yet, so the tokens
// minted here are sent but not checked by the participant: on that
// backend each view is scoped by the per-party read filter and the
// witness check in collect, not by the reader user's rights (#151).
//
// This package talks to the participant only through its own narrow
// Ledger interface (the Adapter (backend interface) pattern), so it is
// built and tested against an in-memory Fake (test double) with no
// participant running. The adapter from the JSON Ledger API client in
// internal/ledger to Ledger and Dialer is cmd/cdx/testobserve.go
// (observeLedger and jsonDialer): the page types here have the same
// fields as internal/ledger's, so it is plain conversions.
//
// # Reading order
//
//  1. Minter and NewMinter (token.go): per-suite secret, audience and
//     token signing. Observer.Minter and Minter.Secret expose the signing
//     key for the Planned sandbox wiring only: scenario code must not
//     call them.
//  2. Ledger, Dialer, UpdatesPageRequest and UpdatesPage (observe.go):
//     what this package needs from a participant.
//  3. Observer: New, then Provision once, then Observe after each step.
//  4. collect: the paging loop and every completeness and witness check.
//  5. Projection, Event, InconclusiveError and Reason: the results.
//
// # Invariants and absences
//
//   - Every read runs as a user holding CanReadAs for one party only, made
//     by Provision and separate from the user that submits commands and
//     from any user that prepares transactions. It never reads with
//     administrator rights; the administrator token is used only to
//     create users and grant rights.
//   - Every token lives at most 5 minutes (MaxTokenLifetime) and carries
//     the suite's own random audience. Minted tokens carry no "jti"
//     (JWT ID) claim, so the same token can be presented again within
//     that life (tokens this package's Observer mints always use 5
//     minutes; Mint itself also accepts a shorter ttl). Within a run, a
//     token can be presented again until it expires. The per-run
//     audience stops another run's participant from accepting the
//     token — the Planned sandbox wiring is to configure the
//     participant to accept only that audience — and the package is to
//     be used only against a loopback sandbox. This package does not
//     check that the participant is on loopback. A unique jti is
//     required before any use outside a loopback sandbox. The 256-bit
//     signing secret is 32 random bytes stored as 43 ASCII
//     base64url characters, which are
//     both the env-var value and the HMAC key. It comes from the
//     operating system's secure random source, is held only in memory,
//     and is never logged, put in an error, or passed on a command
//     line. fmt field dumps do not print it.
//   - Callers must never pass a Minter or Observer to text/template,
//     html/template, or any other printer that calls methods by name.
//     {{.Secret}} on a *Minter and {{.Minter.Secret}} on a *Observer
//     call Secret and write the signing key.
//   - Bearer tokens are removed from every error this package returns,
//     both as sent and as unbroken lower- or upper-case hex (what fmt's
//     %x and %X print). Other encodings of a token, such as spaced or
//     0x-prefixed hex, a hex dump, base64, decimal or octal byte lists,
//     or reversed text, are not removed.
//   - Every paged read sets its end offset to the window's end and pages
//     until the participant sends an empty next-page token, at most
//     MaxPages pages. A read that cannot be shown complete and aimed at
//     exactly one party is inconclusive (the Fail closed pattern). The
//     rules follow docs/adr/0009-choice-arg-visibility.md.
//   - It never writes files, starts processes, or keeps state between
//     suites.
//
// # Errors
//
// Observe returns an *InconclusiveError for every untrusted read; test
// for it with errors.As and read its Reason (IncompleteRead or
// WrongPartyRead) and its Cause, which names the SPEC section 5 rule 2
// failure (permission_denied, unauthenticated, timeout, stream_error,
// pruned or not_reached_after; see docs/design/m2-x5-not-visible-faults.md).
// Provision and calls made in the wrong order return
// plain errors; the caller should stop the run.
//
// # Concurrency
//
// A Minter is safe to share between goroutines. An Observer is not;
// use it from one goroutine.
package observe
