# Design note: issue #70 part 4, the ledger read window (meta.readInterval)

**Who this is for / You will need.** Reviewers of the M2 slice for issue #70 part 4, and anyone who reads a `cdx test` report and wants to know what `meta.readInterval` means. Reading this page does not contact a ledger or a network. It needs no new dependency, no schema change and no CI change.

- Status: Accepted for M2 (implemented in the same pull request as this note)
- Date: 2026-12-12
- Tags: runner, report, read-interval, ledger-end, junit, issue-70, M2
- Criterion: M2-X3 / M2-X5 prerequisite (`#70` part 4)
- Builds on: the design note in draft pull request #118 (written against a pre-merge tree), re-based onto `main`, where parts 1 to 3 of #70 have already landed.

## What this slice does

Part 4 of issue #70 does two things and nothing else:

1. **Fill `meta.readInterval`.** When a run has an observer, the report states the ledger offset window the run read: the ledger end before the first submitted step and the ledger end after the last step that ran.
2. **Record a failed ledger-end read as a run-level result.** A ledger-end read that fails (before a step is submitted, or on the one trailing read) no longer throws the report away. The run is recorded as inconclusive, which `cdx test` turns into exit code 6.

Rulings this follows (all already decided on issue #70, not reopened here): the window is an offset pair, never a duration (B-70 Q1); a step whose pre-submit ledger-end read fails never ran, so it and every later step are `skipped`, and it does not get its own failing case (B-71 Q5, B-73 item 3); the run-level id is `run.ledger-end` (B-83 Q2). SPEC section 5 rules 2 and 3 and 4 give the product reason: the report must state its read interval, absence claims need a known (before, after] window, and goldens compare the normalized view only.

## The contract

`meta.readInterval` is an object with two decimal strings:

| JSON key | Ledger API meaning | Value |
|---|---|---|
| `before` | exclusive start (the Ledger API's `beginExclusive`) | ledger end read just before the first submitted step |
| `after` | inclusive end (the Ledger API's `endInclusive`) | ledger end that closes the last step that ran |

The window is (before, after]. The key names are the ones already in `schemas/report.v1.json` and `artifact.ReadInterval`; they are not renamed.

Rules:

- **Both ends or neither.** One end alone would look like a finished window. Without an observer, or when either end is unknown or unusable, the field is omitted (nil).
- **Offsets are non-negative int64, written as plain decimal** (`strconv.FormatInt`: no sign, no padding, no hex). Zero is a real offset on an empty ledger, so "zero" is never read as "missing".
- **after >= before.** `after == before` is a legal empty window (the steps that ran wrote nothing to the ledger). `after < before` is a broken read: no window is published and the run records `run.ledger-end` as inconclusive with the fixed reason `runner: ledger-end moved backwards` (the numbers are not echoed; they are untrusted ledger data).
- **A negative offset is an unusable read**, reason `runner: ledger-end: negative offset` (the number is not echoed).
- **A caller cannot supply the window.** `Deps.Meta.ReadInterval` is still discarded; only offsets the runner read itself are published.
- **No new read when one is in hand.** The "after" end is the offset `observeStep` already read for the last committed, observed step. One extra ledger-end read happens only when the last step that ran was not observed (expected rejection, hard failure, inconclusive submit, observe stop). It is a single read, not a poll, and not a timeout.

### Where it appears

- **Report JSON (`--report`, normalized):** `meta.readInterval` with `before` and `after` symbolized as `$read.before` and `$read.after` by the existing `artifact.Normalize` (unchanged). Normalize names the meta window first, so any observed offset equal to the window end now carries the `$read.*` symbol instead of `$<step>.<Party>.offset`. Consequence for the corpus goldens: the **last step's** offset symbols become `$read.after` and each golden gains the `readInterval` block. Earlier steps keep their `$<step>.<Party>.offset` symbols. See "Goldens" below.
- **Equal ends collapse in the normalized view.** If `before == after` (empty window), both strings map to the same symbol, `$read.after` (the later assignment wins). That is deterministic and byte-stable; it is documented here rather than "fixed" because `Normalize` is out of scope for this slice.
- **Failure record:** `Document.Assertions` gets one row `run.ledger-end` with outcome `inconclusive`, and `Suite.Cases` gets one case named `run.ledger-end` (classname = scenario name, outcome inconclusive, same reason). **This deviates from draft #118, which proposed a JUnit case only.** Reason: `cdx test` computes its exit code from `Document.Assertions` alone. A JUnit-only record would let a run in which nothing ran (every step skipped) exit 0. SPEC section 5 rule 5 says inconclusive fails CI (exit 6), so the assertion row is required. The schema already allows any string id, so no schema change is needed.

## Edge cases and decisions

| Case | Decision |
|---|---|
| No `Deps.Observer` | No ledger-end read, `readInterval` nil, even if the caller set one. `Deps.End` is still optional in this case. |
| Pre-submit read fails on step i | Steps i.. recorded `skipped`; no step outcome, case or assertion for step i; `run.ledger-end` inconclusive; report returned, error nil; no window. |
| Context cancelled or deadline on that read | Same path. Never a pass for a Fails step. Reason kept (sanitized, clipped). |
| Trailing read fails | Steps that ran stay as recorded; window nil; `run.ledger-end` inconclusive; report returned. |
| Read after a committed step fails (inside `observeStep`) | Unchanged: the error is returned and the report dropped. Pinned by a test so it is a decision, not an accident. |
| `after < before`, either end negative | No window, `run.ledger-end` inconclusive, fixed reason, no numbers. |
| Run with two steps whose ends touch | Allowed. Only the pair (first before, last after) is published. |

Out of scope, unchanged: `schemas/report.v1.json`, `artifact.Normalize`, `internal/ledger`, `go.mod`, `ci.sh`, `.github/`, the step status vocabulary (issue #112), any timeout or polling.

## Oracle table (written from the spec before the code)

Offsets are scripted by a fake ledger end, one value per `LedgerEnd` call, in call order. "calls" is the number of ledger-end reads. Every row is a test in `internal/runner/read_interval_test.go`.

| # | Scenario and script | Window | Extra record | calls |
|---|---|---|---|---|
| O1 | 1 create commits; 10, 11 | (10, 11] | none | 2 |
| O2 | 2 creates commit; 10, 11, 12, 13 | (10, 13] | none | 4 |
| O3 | create commits, then a Fails step is rejected (expected); 10, 11, 12, then trailing 12 | (10, 12] | none | 4 |
| O4 | only step is an expected rejection; 10, trailing 10 | (10, 10], empty | none | 2 |
| O5 | create commits, then a hard failure (selector typo); 10, 11, 12, trailing 12 | (10, 12] | step fails (existing) | 4 |
| O6 | no observer; supplied `Meta.ReadInterval` {1, 2} | nil | none | 0 |
| O7 | 3 steps; read 1 fails | nil | steps skipped x3; `run.ledger-end` inconclusive; no submit | 1 |
| O8 | 3 steps; 10, 11, then read 3 fails | nil | step 1 recorded; steps 2, 3 skipped; `run.ledger-end` last | 3 |
| O9 | Fails step; read 1 returns `context.Canceled` | nil | inconclusive, never pass | 1 |
| O10 | read 1 returns -1 | nil | reason `runner: ledger-end: negative offset` | 1 |
| O11 | last step is an expected rejection; 10, trailing fails | nil | step kept; `run.ledger-end` inconclusive | 2 |
| O12 | last step is an expected rejection; 10, 11, 12, trailing 9 | nil | reason `runner: ledger-end moved backwards` | 4 |
| O13 | 1 create commits; 10, then post-step read returns 9 | nil | reason `runner: ledger-end moved backwards` | 2 |
| O14 | 1 create commits; 10, then post-step read fails | n/a | error returned, no report (unchanged) | 2 |
| O15 | O2 run twice, different run-unique party ids | normalized bytes identical | | |
| O16 | supplied `Meta.ReadInterval` {1, 2}, observed run 10, 11 | (10, 11] | supplied value ignored | 2 |

Failing twins (each must fail closed, with the exact result): O7, O9, O10, O11, O12, O13 must all give `run.ledger-end` inconclusive and `exitcode.FromOutcomes` code 6, and none may publish a window. O3 and O4 are the guard against reading a missing trailing offset as a window.

## Goldens

`cdx test --golden` compares bytes, so the five corpus goldens (C-01, C-02, C-03, C-04, C-10) are updated **in this pull request, from the rule above, before any live run**: add `meta.readInterval` `{before: $read.before, after: $read.after}` and replace the last step's offset symbols with `$read.after`. The unit twin `TestRunDiffThroughNormalizeMatchesCorpusGoldens` proves C-01 and C-02 offline; C-03, C-04 and C-10 are proven by the live `corpus-golden` CI step. `scenario1-golden-twice` compares two live runs with each other, so it stays byte-stable as long as the symbols are deterministic, which they are: the window is read from the ledger, then symbolized, and both runs use the same step structure.

## Routines

All in `internal/runner`; no new package, no new dependency.

- `formatOffset(n int64) string` is the one decimal formatter, shared by `PartyObservation.Offset` and the window so equal integers give equal text (this is what lets Normalize share one symbol).
- `readLedgerEnd(ctx, end) (int64, error)` calls `LedgerEnder.LedgerEnd` and rejects a negative offset.
- `readWindow` is a small value holding `before`, `after` and two presence flags (a legal zero is not "missing"). `assign` publishes it into `artifact.Meta` or returns the backwards error.
- `appendSkippedSteps` is the one place a skipped step row is built (the existing post-stop loop now calls it).
- `appendLedgerEndFailure` appends the `run.ledger-end` case and assertion.
- `observeStep` also returns the offset it read.
