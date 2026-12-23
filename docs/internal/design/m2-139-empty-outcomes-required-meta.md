# Design note: issue #139, an evaluation that checked nothing must not exit 0

**Who this is for / You will need.** Reviewers of the M2 slice for issue #139, and anyone who calls `exitcode.FromOutcomes` or writes a report with `artifact.Write`. Reading this page does not contact a ledger or a network. It needs no new dependency, no schema change and no CI change.

- Status: Accepted for M2 (implemented in the same pull request as this note)
- Date: 2026-12-12
- Tags: exitcode, report, artifact, inconclusive, fail-closed, issue-139, M2
- Criterion: M2 safety net for the evaluator (SPEC section 5 rule 5: `inconclusive` fails CI)
- Owner decision: the owner confirmed on issue #139 (2026-12-01) that an empty evaluation must not exit 0.

## What this slice does

Two library guards, and nothing else:

1. **`exitcode.FromOutcomes` of no outcomes is 6 (inconclusive), not 0.** A nil or empty slice means no assertion was evaluated, so nothing was proven. Before this change that looked like a pass.
2. **`artifact.Write` and `artifact.WriteNormalized` refuse a report whose `meta.backend`, `meta.tier` or `meta.evidenceClass` is missing, and a `meta.tier` that is not `T1`, `T2` or `T3`.** They write nothing. A report that does not say what produced it, at what tier, with what kind of evidence, cannot be read as a claim.

What this slice does **not** do (all stated on the issue):

- **No CLI, runner or flag change.** There is no allow-empty flag. The runner already fills `backend` ("sandbox"), `tier` ("T2") and `evidenceClass` ("observed") when the caller leaves them empty, so a production report always passes the new check.
- **`Resolve()` of no codes stays 0.** It is a different function with a different empty-list meaning: no codes were supplied, which is not an evaluation that checked nothing. A test pins it.
- **Rejecting a scenario that declares no checks (proposed exit 4) is a later evaluator ticket.** It is not decided here and is not done by returning 0 from an empty `FromOutcomes`.
- **The hashed specification is not edited.** The fold-in for the pull request body is: a run that evaluates no assertion never exits 0.
- The exit-2 "path" wording is a different ticket (T5).

## Behaviour contract

### `FromOutcomes`

| Input | Result | Why |
|---|---|---|
| any `fail` | 1 | unchanged, a failure beats everything below |
| else any `inconclusive` | 6 | unchanged |
| else any unrecognized value | 10 | unchanged, fail closed |
| else non-empty and all `pass` | 0 | unchanged, the only way to 0 |
| **nil or empty slice** | **6** | **new: nothing was evaluated** |

The empty check is the last step after the loop, so an unrecognized value or a `fail` can never be hidden by it, and the loop body is untouched.

### `artifact.Write` meta check

`checkMeta` runs after the size caps and the teardown check and before sanitizing, and runs again on the sanitized copy (the second run catches a value made only of characters that sanitizing deletes, such as a zero-width space, which would otherwise be written as an empty string).

| Field | Rule | Error (exact text) |
|---|---|---|
| `meta.backend` | not empty and not only white space | `artifact: meta.backend is required` |
| `meta.tier` | exactly `T1`, `T2` or `T3`; no trimming, no case folding | `artifact: meta.tier is required (T1, T2 or T3)` |
| `meta.evidenceClass` | not empty and not only white space | `artifact: meta.evidenceClass is required` |

- When more than one field is bad, the first in the table order is reported. One error, one cause.
- The error never echoes the rejected value: it is untrusted input and may hold control characters.
- Each error is an exported sentinel (`ErrBackendRequired`, `ErrTierRequired`, `ErrEvidenceClassRequired`) so a caller can use `errors.Is`.
- `evidenceClass` has no fixed vocabulary in `schemas/report.v1.json` (a string), so only "present" is checked. `observed` (the runner's value) and `observed+derived` (the form in the issue) both pass.
- `WriteFile` and `WriteNormalizedFile` call `Write`, so they refuse too and create no file (they encode into a buffer first).
- `Normalize` is not changed; it is a pure copy and does not write.
- A report with valid meta and empty `parties`, `steps` and `assertions` still encodes (they become `{}`, `[]`, `[]`).

### What the CLI does with this

`cdx test` already calls `FromOutcomes` on the assertion outcomes (plus one failed outcome for a golden mismatch). A report with zero assertions therefore now exits **6** instead of 0. That is the intended consequence of the owner's decision and needs no CLI edit. The runner records at least one assertion for every step that runs, so a normal run is unaffected; a test seam that returns zero assertions pins the new exit code. A report write refused for bad meta goes through the existing write-failure path (exit 2); it cannot happen in a production run because the runner fills the defaults, and mapping it to another code is left to a later ticket.

## Oracle table (written from the spec and the issue before the code)

Expected results come from SPEC section 5 rule 5 ("inconclusive fails CI") and section 7 (exit-code table and "a run with only passes and inconclusives exits 6"), and from issue #139. The code was written to match this table, not the other way round.

### exitcode (`internal/exitcode`)

| # | Call | Expected |
|---|---|---|
| X1 | `FromOutcomes(nil)` | 6 |
| X2 | `FromOutcomes([]Outcome{})` | 6 |
| X3 | `FromOutcomes([pass])` | 0 |
| X4 | `FromOutcomes([pass, pass])` | 0 |
| X5 | `FromOutcomes([fail])` | 1 |
| X6 | `FromOutcomes([inconclusive])` | 6 |
| X7 | `FromOutcomes([pass, inconclusive])` | 6 |
| X8 | `FromOutcomes([inconclusive, fail])` | 1 |
| X9 | `FromOutcomes([unknown])`, `[pass, ""]` | 10 |
| X10 | `Resolve()` | 0 (unchanged) |
| X11 | `Resolve(FromOutcomes(nil))` | 6 |
| X12 | `Resolve(Environment, FromOutcomes(nil))` | 2 (precedence unchanged) |
| X13 | `cdx test` seam report with zero assertions | 6 |

### artifact (`internal/artifact`)

| # | Call | Expected |
|---|---|---|
| A1 | `Write(Report{})` | `ErrBackendRequired`, nothing written |
| A2 | valid tier and evidenceClass, empty backend | `ErrBackendRequired`, nothing written |
| A3 | valid backend and evidenceClass, empty tier | `ErrTierRequired`, nothing written |
| A4 | tier `T4`, `t2`, ` T2`, `T2 `, `T0` | `ErrTierRequired`, nothing written |
| A5 | valid backend and tier, empty evidenceClass | `ErrEvidenceClassRequired`, nothing written |
| A6 | backend or evidenceClass of only spaces, or only a zero-width space | the matching error, nothing written |
| A7 | backend, tier and evidenceClass all bad | `ErrBackendRequired` (first in table order) |
| A8 | `{sandbox, T2, observed+derived}` and empty slices | encodes; `steps` and `assertions` are `[]` |
| A9 | tier `T1`, `T2`, `T3` | each encodes |
| A10 | `WriteNormalized(Report{})` | `ErrBackendRequired`, nothing written |
| A11 | `WriteFile` and `WriteNormalizedFile` of an invalid report | the error, no file created |
| A12 | the error text of A1, A3 and A5 | exactly the three strings in the table above |
| A13 | a rejected value is never in the error text | the error does not contain the bad value |

**Failing twins.** Each check has a test that must fail if the check is removed: X1 and X2 are the twins of X3 and X4 (an empty list must not equal an all-pass list); X7 and X8 keep the loop precedence unchanged; X10 is the twin that proves `Resolve` was not touched; A1 to A6, A10 and A11 are the twins of A8 and A9 (one bad field at a time against the one good report), and A7 pins the order.

## Routines

- `exitcode.FromOutcomes`: the empty-set return added after the loop.
- `artifact.checkMeta(Report) error`: the three-field check above, one function, called twice from `Write`.
- `artifact.ErrBackendRequired`, `ErrTierRequired`, `ErrEvidenceClassRequired`: exported sentinel errors with the exact texts.

No new package and no new dependency.

## Docs changed in the same pull request

`internal/exitcode/doc.go` and the `FromOutcomes` comment (empty-set wording), `internal/artifact/doc.go`, `docs/cdx-test-exit-codes.md` (table, step 11 and the E3 matrix), `docs/README.md` (index), and the examples and tests listed above.
