# `cdx matrix` reference

`cdx matrix [--derived] SCENARIO` runs a scenario on a fresh local sandbox, exactly as
`cdx test` does, and prints the visibility matrix: one table per step, one row per
template (`Module:Entity`), one column per scenario party. It does not evaluate the
scenario's `expect` blocks; use `cdx test` for those. The design note behind this command is kept with the maintainer records
under `docs/internal/` and is not part of the user documentation.

## Cells

| View | Cell | Meaning |
|---|---|---|
| observed (default) | `visible` | the party's stream held an event of the template |
| observed | `not visible` | a complete read of a confirmed commit held none, and the derived model agrees |
| observed | `inconclusive (<reason>)` | anything else; never shown as `not visible` |
| `--derived` | `witness` / `non-witness` | what the ledger model derives for the party |
| `--derived` | `unavailable` / `ambiguous` | no derived view, or a template that could not be matched |
| both | `*` after a cell | observed and derived disagree (`CDX-W-DERIVED-MISMATCH`), listed under the table |

The reasons are those of assertions: `DERIVED-MISMATCH`, `INCOMPLETE-READ:<CAUSE>`,
`UNCONFIRMED-COMMIT`, `DERIVED-UNAVAILABLE`, `AMBIGUOUS-TEMPLATE`,
`UNVERIFIED-SEMANTICS:<case>`. A rejected step has no cells; a step that did not run
is `inconclusive (STEP-NOT-RUN)`.

## Exit codes

| Exit | Meaning |
|---|---|
| 0 | every cell decided; observed and derived agree (or only allowlisted divergences) |
| 1 | an unexplained disagreement is flagged |
| 2 | environment: dpm, the sandbox, standard output, or a sandbox that did not stop cleanly |
| 4 | invalid input: the command line, the scenario file, or Daml that does not compile |
| 5 | policy denied: a reader user holds more than `CanReadAs` for its own party |
| 6 | a cell or step is inconclusive (SPEC rule 5: inconclusive fails CI) |
| 10 | internal error |

Precedence is the same as for `cdx test`: `10 > 2 > 4 > 5 > 1 > 3 > 6 > 0`.

## Example

```sh illustrative
./cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml
./cdx matrix --derived corpus/c11-mutation/c11-mutation.scenario.yaml
```

The committed outputs are `corpus/c01-create-observers/*.matrix*.golden.txt` and
`corpus/c11-mutation/*.matrix*.golden.txt`; `./ci.sh matrix-golden` compares live runs
with them byte for byte.
