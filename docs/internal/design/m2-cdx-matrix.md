# Design note: `cdx matrix` (M2-X7, issue #293)

Status: accepted with the PR that closes #293. Spec: `SPEC-cdx-v0.3.md` section 7
(row `cdx matrix`), section 5 rules 1, 2, 5 and 6, section 8 (text output) and
section 19 (M2 row). Depends on the evaluators (#289), the not-visible fault matrix
(#290), the agreement rule and matrix cell (#291) and the test runner (#292).

This note, the oracle tables of sections 3 and 5, and the six matrix goldens were
written before any live run. The goldens were then compared with live SDK 3.7.4
sandbox output, byte for byte; none was recorded from a live run.

## 1. What the command does

`cdx matrix [--derived] SCENARIO` builds the Daml project that holds SCENARIO, starts
one local sandbox and runs the scenario exactly as `cdx test` does (same pipeline
`runTest`, same per-party `CanReadAs`-only reads, same C-12 rights guard, same
teardown). Instead of evaluating the expect blocks it prints the visibility matrix
(party x step x template) to standard output. Progress lines go to standard error
with the prefix `cdx: matrix:`.

- **Observed view (default).** Each cell is decided by `evaluate.VisibilityCell`
  (the matrix cell of #291), which uses the not_visible code path
  (`evaluator.absent`), so a cell is never more optimistic than an assertion:
  - `visible`: the party's stream held an event of the template (rule 1: observed
    is the oracle; a false "visible" is the safe direction);
  - `not visible`: a complete read (rule 2 (d)) of a confirmed commit (rule 2 (b))
    held no event of the template, the derived view says non-witness, and no open
    unverified case (rule 6) touches the template;
  - `inconclusive (<reason>)`: anything else, with the same reason codes as an
    assertion (`DERIVED-MISMATCH`, `INCOMPLETE-READ:<CAUSE>`, `UNCONFIRMED-COMMIT`,
    `DERIVED-UNAVAILABLE`, `AMBIGUOUS-TEMPLATE`, `UNVERIFIED-SEMANTICS:<case>`).
- **Derived view (`--derived`).** Each cell is the derive engine's claim:
  `witness`, `non-witness`, `unavailable` or `ambiguous`, with
  `(UNVERIFIED-SEMANTICS:<cases>)` when an open rule 6 case touches it. The derived
  view has no "not visible" value: it is a model claim, not evidence.
- **Disagreements.** Every cell is also put through `evaluator.agreement` (the
  rule that writes `CDX-W-DERIVED-MISMATCH` into a report) and `evaluator.explain`
  (the committed allowlist `internal/evaluate/divergences.json`, keyed by corpus
  case). A cell with a diagnostic is marked `*` in both views and listed after the
  tables as explained (with its `DV-` id) or unexplained.

**Rule: an inconclusive cell is never rendered as "not visible"** (issue #291). It is
enforced three times: `VisibilityCell` has no path from a non-pass to
`MatrixNotVisible`; `observedText` prints every non-visible, non-not-visible state
as `inconclusive (...)`; and tests X01 to X11 and `TestMatrixNeverPrintsInconclusiveAsNotVisible`
check every reason code.

Steps: a committed step gets a table. Its rows are every template of a derived node
(rollback nodes excluded) and of an observed event, as `Module:Entity`, sorted by
byte order; its columns are the scenario's `parties` in declaration order. A
rejected step commits nothing and prints one line, no cells. A step that did not run
prints `not run: inconclusive (STEP-NOT-RUN)`. A committed step with no template at
all prints `inconclusive (NO-EVIDENCE)`. An observed event whose template id cannot
be read adds no row but makes that party's absence cells `AMBIGUOUS-TEMPLATE`.

## 2. Code

- `internal/evaluate/grid.go`: `BuildGrid(Input, parties)` returns a `Grid`
  (steps, rows, cells with observed cell, derived cell and diagnostic) and
  `Grid.Counts()`. Pure; refuses bad evidence or an empty or repeated party with
  `ErrInvalidEvidence` (exit 10 in the command).
- `cmd/cdx/matrixcmd.go`: the command line, `renderMatrix`, `matrixExit`, the
  stderr prefix writer, and the fault-injection flag of section 6.
- `cmd/cdx/testrun.go`: `testPipeline.matrix`; when set, `runTest` prints the
  matrix after the run instead of evaluating assertions and writing report, JUnit or
  golden (those flags do not exist on `cdx matrix`).

## 3. Exit codes (SPEC section 7 confirmed before pinning)

SPEC section 7 lists `0 · 1` for `cdx matrix`: 0 when observed and derived agree, 1
when a disagreement is flagged. The global table and precedence
`10 > 2 > 4 > 5 > 1 > 3 > 6 > 0` apply to every command, and rule 5 says an
inconclusive result fails CI with exit 6 and has no downgrade. So:

| Row | Situation | Exit |
|---|---|---|
| E1 | every cell decided, no diagnostic | 0 |
| E2 | at least one unexplained `CDX-W-DERIVED-MISMATCH` | 1 |
| E3 | only explained diagnostics, but the flagged cell is inconclusive | 6 |
| E4 | an inconclusive cell, no unexplained diagnostic | 6 |
| E5 | unexplained diagnostic and an inconclusive cell | 1 (1 beats 6) |
| E6 | a step did not run | 6 |
| E7 | a rejected step (expected failure) next to decided cells | 0 |
| E8 | a committed step with nothing to show | 6 |
| E9 | no cell at all (empty evaluation proves nothing, #139) | 6 |
| - | environment (dpm, build start, sandbox, stdout write, teardown) | 2 |
| - | command line, scenario file, Daml compile error | 4 |
| - | C-12 reader rights guard (`OBSERVER-RIGHTS`) | 5 |
| - | evidence the evaluator refuses, malformed committed events | 10 |

Only an **unexplained** disagreement is exit 1, the same line `CheckReport` draws
(an allowlisted divergence is by design). E2 to E9 are pinned by `TestMatrixExitMapping`.

## 4. Text format

```
cdx matrix: "<scenario name>": observed view|derived view
<blank>
step "<id>": committed
  template<pad>  <party 1><pad>  ...  <party n>
  <Module:Entity><pad>  <cell>[*]<pad>  ...  <cell>[*]
<blank>
cells: N (V visible, NV not visible, I inconclusive)
disagreements: none | D (U unexplained, E explained)
  * step "<id>", party P, template T: observed O, derived D: CDX-W-DERIVED-MISMATCH, unexplained|explained by DV-NNN
<blank>
<claims.Scope>
```

Each column is padded to its widest entry plus two spaces; the last column is not
padded, so no line ends in a space. Scenario names, step ids, party names and
template names pass through `safeio.DisplayPath` (control and bidirectional
characters removed). The claims scope sentence closes every output (SPEC section 5,
"What cdx must never claim").

## 5. Oracle tables (written from the spec before coding)

Grid rows (`internal/evaluate/grid_oracle_test.go`, parties Alice, Bob, Charlie;
fixture: Alice creates an `Iou:Iou` with signatory Alice and observer Bob):

| Row | Evidence | Alice | Bob | Charlie | Diagnostic |
|---|---|---|---|---|---|
| X01 | plain commit, complete reads | visible / witness | visible / witness | not visible / non-witness | none |
| X02 | Bob's complete read is empty | visible | inconclusive (DERIVED-MISMATCH) / witness | not visible | Bob unexplained |
| X03 | Charlie's complete read holds the Iou | visible | visible | visible / non-witness | Charlie unexplained |
| X04 | X03 with an allowlist entry for C-03 | visible | visible | visible | Charlie explained |
| X05 | Charlie's read timed out | visible | visible | inconclusive (INCOMPLETE-READ:TIMEOUT) | none |
| X06 | step rejected | no rows | | | |
| X07 | step not run | no rows | | | |
| X08 | committed, no derived view | visible / unavailable | visible / unavailable | inconclusive (DERIVED-UNAVAILABLE) | none |
| X09 | committed, no derived view, no events | no rows (NO-EVIDENCE) | | | |
| X10 | commit not confirmed | visible | visible | inconclusive (UNCONFIRMED-COMMIT) | none |
| X11 | Charlie's read holds an unreadable template id | visible | visible | inconclusive (AMBIGUOUS-TEMPLATE) | none |
| X12 | repeated or empty party | ErrInvalidEvidence | | | |

Guard mutation twins (`TestGridGuardMutations`): with the completeness, derived or
agreement guard switched off, at least one row changes, so losing a guard fails.

Corpus goldens (one step each; parties Alice, Bob, Carol; SPEC derived projection
rules: a create informs signatories and observers):

| Row | Run | Alice | Bob | Carol | Exit | Golden |
|---|---|---|---|---|---|---|
| C01-M | `cdx matrix` C-01 (observer Bob) | visible | visible | not visible | 0 | `c01-create-observers.matrix.golden.txt` |
| C01-D | `cdx matrix --derived` C-01 | witness | witness | non-witness | 0 | `c01-create-observers.matrix-derived.golden.txt` |
| C01-H | C-01 with `--plant-hide-observed Bob` | visible | inconclusive (DERIVED-MISMATCH)* | not visible | 1 | `c01-create-observers.matrix-hidden-bob.golden.txt` |
| C11-M | C-11 (watchers [Bob]) | visible | visible | not visible | 0 | `c11-mutation.matrix.golden.txt` |
| C11-D | C-11 `--derived` | witness | witness | non-witness | 0 | `c11-mutation.matrix-derived.golden.txt` |
| C11-X | C-11 mutant (watchers [Bob, Carol]) | visible | visible | visible | 0 | `c11-mutation-mutant.matrix.golden.txt` |

C11-X exits 0 on purpose: the matrix reports what was seen and observed and derived
agree that Carol now sees the contract; it is `cdx test` whose `not_visible` claim
fails (exit 1) on the mutant. `TestMatrixRenderMatchesSpecFirstGoldens` renders these
oracle grids and compares them with the committed files.

## 6. Fault injection for the live disagreement twin

`--plant-hide-observed PARTY` (not in the help, like `cdx test
--plant-any-party-reader`) wraps the observer and drops every event of that party's
reads while the read still counts as complete. The derived view still says witness,
so the cell is `inconclusive (DERIVED-MISMATCH)*` and the run exits 1. It can never
produce a "not visible" cell, and it never widens a read.

## 7. CI and quickstart-verify

- `./ci.sh matrix-golden` runs the six rows of section 5 in fresh sandboxes and
  byte-compares standard output with the goldens, with the expected exit code.
  `./ci.sh corpus-golden` (the sdk job step and the quickstart-verify step) now runs
  `corpus-golden`, then `matrix-selftest`, then `matrix-golden`; `.github/` is
  unchanged.
- `./ci.sh matrix-selftest` (no sandbox; part of `corpus-selftest` and `all-go`)
  proves the gate can fail: a golden mismatch, a wrong exit code (the disagreement
  twin exiting 0), and a missing golden each fail.
- `docs/quickstart.md` step 8 runs `cdx matrix` on C-01; `tooling/quickstart-run.sh`
  runs that block in the bare container and requires its output to equal the doc's
  text block, which must equal the committed golden. The script's corpus list and
  `corpus-golden` line are updated for the nine cases #292 slice 3 added (the old
  five-case check would fail on `main` at `3e710f6a`).

## 8. Folded independent security review of PR #309 LOW findings

- LOW-1 (`ci.sh` `corpus-selftest`): the `wrong-exit` stub mode answers the planted
  C-12 run like `planted-ok`, so it fails on the per-case exit comparison alone.
- LOW-2 (`cmd/cdx/testevaluate.go`): the same-transaction `local` stakeholder map
  records a created event only when both `signatories` and `observers` lists are
  present; `TestLow309LocalStakeholdersNeedTheirFields` pins it with twins.

## 9. Not in this slice

`--format json` for the matrix, a matrix in `cdx test --matrix` (SPEC section 7 lists
the flag), and per-package rows when two packages share a `Module:Entity` name (they
share one row today; `match` treats both as the same template reference).
