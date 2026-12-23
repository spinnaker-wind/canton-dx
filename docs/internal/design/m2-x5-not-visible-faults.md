# M2-X5 design note: fault injection for every SPEC rule 2 branch of `not_visible`

**Who this is for / You will need.** A reviewer or maintainer of
`internal/observe` and `internal/evaluate` who wants to know exactly which read
failures make a `not_visible` (or `never`) assertion inconclusive, how each one is
injected in a test, and what result each one must give, before reading the
code. You need `SPEC-cdx-v0.3.md` section 5 (rules 1, 2 and 5), the evaluator
note [m2-x3-evaluators.md](m2-x3-evaluators.md) and the read-window note
[m2-70-part4-read-interval.md](m2-70-part4-read-interval.md). Reading this page
does not contact a ledger or a network. The tests it describes start only
local in-process test servers on the loopback interface; they need no
sandbox, no new dependency and no CI change.

**Status.** Accepted for implementation on 2026-12-12 (UTC). Criterion M2-X5,
issue #290, tracker #72. The oracle table in section 4 was written **before**
the code, from SPEC section 5 rule 2 alone. The Go tests implement it row by
row, and `TestFaultMatrixMatchesDesignNote` fails if a row id exists on one
side only.

## 1. The problem in one paragraph

SPEC section 5 rule 2 says `not_visible` may pass only when (b) the target update is
confirmed committed, (c) the party's stream was read over the whole window
(before, after], and (d) that stream provably reached `after`. It then lists the
ways this can go wrong: `PERMISSION_DENIED`, `UNAUTHENTICATED`, timeout, stream error,
pruning before `before`, not reaching `after`. Every one must give
`inconclusive` (exit 6), never a pass, and "M2 tests cover each of these
branches with fault injection". Issue #289 built the evaluator half: it takes a
per-party `ReadStatus` and decides. Issue #290 closes the other half: the read
path must really produce those statuses from real failures, and a test must
prove, end to end, that each failure ends in exit 6 and the matching clean read
ends in exit 0.

## 2. What was missing

| Gap | Before this change | After |
|---|---|---|
| The reader said **why** it failed | `observe.InconclusiveError` carried only `INCOMPLETE-READ` plus free text, so the evaluator's seven-value `ReadStatus` vocabulary could not be filled from a real read | `InconclusiveError.Cause` is one of `permission_denied`, `unauthenticated`, `timeout`, `stream_error`, `pruned`, `not_reached_after`; the strings equal the evaluator's `ReadStatus` values |
| Read result to evaluator evidence | no code turned an `Observe` result into `PartyRead` values | `evaluate.PartyReadsFromObserve` (fail closed: an error gives the failed party its cause and leaves every other party unread) |
| Rule 2 (b) | the rule lived only in a comment on `StepEvidence.CommitConfirmed` | `evaluate.CommitConfirmed(updateID)` names it in one place |
| Proof | the evaluator rows N04 to N11 were fed hand-made statuses; the observe tests did not look at causes | the fault matrix in section 4 drives real HTTP failures through `internal/ledger`, `internal/observe` and `internal/evaluate` |

The "ledger-client interface with a fake client" asked for in the issue already
exists: `observe.Ledger` (a narrow Adapter interface) with in-memory fakes in the
observe tests. This slice adds a second, stronger layer on top of it: a real
`ledger.Client` talking HTTP to a fault-injecting test server, so the status code,
error body parsing, timeouts and connection drops are the production ones.

## 3. Decisions

**3.1 Cause classification (`observe.classify`).** Input: the error a `Ledger` call
returned. Output: one `Cause`. First match wins:

| Error | Cause |
|---|---|
| `*ledger.StatusError` with code `PERMISSION_DENIED` or HTTP status 403 | `permission_denied` |
| `*ledger.StatusError` with code `UNAUTHENTICATED` or HTTP status 401 | `unauthenticated` |
| `*ledger.StatusError` with code `PARTICIPANT_PRUNED_DATA_ACCESSED` | `pruned` |
| `*ledger.StatusError` with HTTP status 408 or 504 | `timeout` |
| any other `*ledger.StatusError` | `stream_error` |
| an error that matches `context.DeadlineExceeded`, or a `net.Error` whose `Timeout()` is true (the HTTP client timeout) | `timeout` |
| anything else (connection reset, cancelled context, refused dial) | `stream_error` |

The code `PARTICIPANT_PRUNED_DATA_ACCESSED` comes from the Canton error-code
catalogue and is **not yet confirmed against the pinned 3.7.4 sandbox** [U]. The
classification only picks the label: an unknown code still ends as
`stream_error`, which is inconclusive too, so a wrong guess can never produce a
pass. A live pruning case is out of scope here (the sandbox cannot be pruned
cheaply); the page-start rule below is the second, protocol-level pruning signal.

**3.2 Protocol-level causes (inside `collect`).**

| Observation | Cause |
|---|---|
| the first page's lower bound is greater than `before` (the participant starts later than asked, so the part of the window in between is gone) | `pruned` |
| a later page does not start exactly where the previous page ended (gap or overlap), a page range is inverted, or the page is nil | `stream_error` |
| an update or event is malformed, of an unrequested kind, or outside (before, after] | `stream_error` |
| an event whose witness set is not exactly the party read (reason `WRONG-PARTY-READ`) | `stream_error` (the closed vocabulary has no value for it; the original reason stays on the error for the report) |
| the last page (empty next token) ends before `after` | `not_reached_after` (rule 2 (d)) |
| the read hit `MaxPages` without a last page | `not_reached_after` (it never provably reached `after`) |
| a next-page token seen before, including the token just used (a loop, or an unchanged token) | `stream_error` |
| an empty or inverted window (`after <= before`), so no request was sent | `stream_error` |

**3.3 Bridge (`evaluate.PartyReadsFromObserve`).** `Observe` stops at the first
untrusted party, so after an error only that party's cause is known. The bridge
returns **only that party** with its cause as the status; every other party has
no entry and the evaluator reports `INCOMPLETE-READ:NO_READ` for it. It never
reports a party complete unless `Observe` returned its projection without error.
An unknown or empty cause becomes `stream_error`. An event whose template id
cannot be read from its body becomes a template with an empty id, which the
evaluator treats as ambiguous, never as absent. A party id with no symbolic name
is refused with `ErrInvalidEvidence`.

**3.4 Rule 2 (b).** `CommitConfirmed(updateID)` is true only for a non-blank update id
from the acting user's submission. In the real client a submission whose reply
has no update id is already an error (`ledger: response missing updateId`), so the
runner never has a committed step without an id; the matrix therefore covers
(b) three ways: the step is rejected, the reply has no id, the submission times
out (all three: the step did not commit, nothing is claimed), and the evaluator
branch itself (a committed step whose id is blank gives `UNCONFIRMED-COMMIT`).

**3.5 Test-only guards.** `collect` takes an unexported `guards` value (all true in
production) so tests can switch one completeness check off and prove the
matching fault then slips through or is mislabelled. This is the same pattern as
the evaluator's `config`. The page cap has no guard: it is the only loop bound,
and switching it off would hang the test.

## 4. The expected-result oracle table

Written from SPEC section 5 rule 2 before any code. Fixture: parties Alice, Bob,
Charlie, read in that order; window (10, 20]; Alice creates an `Iou` at offset 15
with observer Bob; the derived view says Alice and Bob witness it, Charlie does
not. The assertion under test is `not_visible` Charlie `Iou:Iou` plus the invariant
`never` Charlie. Charlie's clean read is two pages (10, 14] then (14, 20], and
Alice's and Bob's clean reads are two pages too, so paging is exercised in every
row. "Clean twin" means the same fixture with the fault removed. Every row ends
at exit code 6 except T01 (0) and T02 (1). **I** = inconclusive. Reason is the
entry's reason for both the `not_visible` entry and the `never` entry, with
one exception: in B02 every step was rejected, so the `never` entry is
`NO-EVIDENCE` (a run that committed nothing proved nothing, row I04 of the
evaluator note).

| ID | Rule 2 | Injection | Cause / read verdict | Expected entry |
|---|---|---|---|---|
| T01 | all | clean twin: every party complete, commit confirmed | `complete` | pass, exit 0 |
| T02 | (e) | failing twin of T01: Charlie's complete stream holds the `Iou` | `complete` | fail `OBSERVED-PRESENT`, exit 1 |
| B01 | (b) | submission answered 200 with no update id | step did not commit | I `STEP-NOT-RUN` |
| B02 | (b) | submission rejected, HTTP 409 | step rejected | I `STEP-REJECTED` (`never`: I `NO-EVIDENCE`) |
| B03 | (b) | submission times out | step did not commit | I `STEP-NOT-RUN` |
| B04 | (b) | committed step whose update id is blank | commit not confirmed | I `UNCONFIRMED-COMMIT` |
| C01 | (c) | Charlie's first page: HTTP 403, body without a code (the status alone decides) | `permission_denied` | I `INCOMPLETE-READ:PERMISSION_DENIED` |
| C02 | (c) | HTTP 400 with code `PERMISSION_DENIED` (the code alone decides) | `permission_denied` | I `INCOMPLETE-READ:PERMISSION_DENIED` |
| C03 | (c) | HTTP 401, body without a code (the status alone decides) | `unauthenticated` | I `INCOMPLETE-READ:UNAUTHENTICATED` |
| C04 | (c) | HTTP 400 with code `UNAUTHENTICATED` (the code alone decides) | `unauthenticated` | I `INCOMPLETE-READ:UNAUTHENTICATED` |
| C05 | (c) | the server stalls past the client timeout | `timeout` | I `INCOMPLETE-READ:TIMEOUT` |
| C06 | (c) | HTTP 504 | `timeout` | I `INCOMPLETE-READ:TIMEOUT` |
| C07 | (c) | HTTP 500 | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C08 | (c) | the server drops the connection without a reply | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C09 | (c) | HTTP 200 whose body is not JSON | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C10 | (c) | HTTP 200 JSON without the page offsets | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C11 | (c) | page 2 (after a good page 1): HTTP 500 (a failure in the middle of the read) | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C12 | (c) | an update of an unrequested kind (a reassignment) | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C13 | (c) | page 2 starts at 15 although page 1 ended at 14 (gap) | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C14 | (c) | page 2 starts at 12 although page 1 ended at 14 (overlap) | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C15 | (c) | an event at offset 25, outside (10, 20] | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| C16 | (c) | an event whose witnesses are Charlie and Alice (not exactly the party read), reason `WRONG-PARTY-READ` | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| P01 | (c) | HTTP 400 `PARTICIPANT_PRUNED_DATA_ACCESSED` | `pruned` | I `INCOMPLETE-READ:PRUNED` |
| P02 | (c) | the first page is (12, 14] although the window starts at 10 | `pruned` | I `INCOMPLETE-READ:PRUNED` |
| D01 | (d) | page 2 is the last page (empty token) but ends at 18 | `not_reached_after` | I `INCOMPLETE-READ:NOT_REACHED_AFTER` |
| D02 | (d) | page 1 is the last page (empty token) and ends at 14 | `not_reached_after` | I `INCOMPLETE-READ:NOT_REACHED_AFTER` |
| D03 | (d) | the server never ends the read (a fresh token on every page) | `not_reached_after` (page cap) | I `INCOMPLETE-READ:NOT_REACHED_AFTER` |
| D04 | (d) | next-page tokens loop: t1, t2, t1 | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| D05 | (d) | the token comes back unchanged: t1, then t1 again | `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` |
| E01 | (c) | Bob (read before Charlie) gets HTTP 403, so Charlie is never read | Bob `permission_denied`, Charlie no read | I `INCOMPLETE-READ:NO_READ` |
| E02 | (c) | the caller passes an empty window (before = after = 20): no request is sent | `stream_error` for the first party | I `INCOMPLETE-READ:NO_READ` |

Two further rules the matrix pins:

- **Every fault row has a clean twin.** The test runs T01's fixture with the
  same server wiring once per fault row and requires exit 0, so a fault row can
  only be inconclusive because of its single injected fault.
- **Cause and reason are separate claims.** Each read-fault row checks three
  layers independently: the `InconclusiveError` reason and cause from
  `internal/observe`, the `ReadStatus` the bridge hands the evaluator, and the
  final entry reason and exit code.

## 5. Failing twins and guard mutations

| Test | What it proves |
|---|---|
| `TestFaultMatrixEndToEnd` | every row of section 4, through real HTTP |
| T02 | the matrix can fail: a leak ends in exit 1, not 6 or 0 |
| `TestFaultMatrixMatchesDesignNote` | the table ids above and the test rows are the same set; every non-complete `ReadStatus` is produced by at least one row; every `observe.Cause` is a valid `ReadStatus` |
| `TestCoverageCheckerCanFail` | the coverage check reports a missing row, an extra row and an unproduced status when fed them |
| `TestCompletenessGuardIsNeededEndToEnd` | with the evaluator's rule 2 completeness guard switched off, every row of section 4 except the B rows and T02 evaluates to a pass (exit 0): the guard is what turns them into exit 6 |
| `TestReadGuardsAreNeeded` (observe) | switching off the window, page-contiguity, reach-after or repeated-token check lets its fault through (or, for the token loop, degrades the cause to the page-cap cause) |
| `TestClassify` (observe) | each error shape of 3.1, including wrapped errors, maps to its cause |
| `TestCheckRunCanFail` (evaluate) | the row checker reports a clean run judged as a fault row and a fault run judged as clean |
| `TestPartyReadsFromObserve` (evaluate) | the bridge never reports a party complete when `Observe` returned an error, whatever the cause text |

## 6. What this does not do

- It does not wire the evaluator into `cdx test`. The runner still refuses
  scenarios with assertions (exit 4) until #292, which will pass
  `InconclusiveError.Cause` through `runner.InconclusiveError` (today that type
  and the adapter in `cmd/cdx/testobserve.go` copy only reason, party and detail;
  they are untouched here) and call the bridge.
- It does not add the agreement rule or `CDX-W-DERIVED-MISMATCH` (#291).
- It does not fill `meta.readInterval`; that landed with #70 part 4.
- It does not prune a live ledger. The pruned branch is proven with the error
  code and the page-start rule; the code is [U] until a live case exists.
- It adds no dependency and does not touch `.github/`, `ci.sh`, `tooling/`,
  `go.mod` or `go.sum`.
