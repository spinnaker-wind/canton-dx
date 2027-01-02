# `cdx matrix` reference

**Who this is for / You will need.** Daml and Canton developers who want to inspect every party's visibility across every step and template of a scenario. Running `cdx matrix` needs Linux x86-64 or Linux ARM64 with `cdx`, JDK 21, dpm 1.1.3, and Daml SDK 3.7.4 ([Installation guide](installation.md)); reading this reference needs nothing installed.

`cdx matrix [--derived] SCENARIO` runs a scenario on a fresh local sandbox, exactly as
`cdx test` does, and prints the visibility matrix: one table per step, one row per
template (`Module:Template`), one column per scenario party. It does not evaluate the
scenario's `expect` blocks; use `cdx test` for those.

## Cells

| View | Cell | Meaning |
|---|---|---|
| observed (default) | `visible` | the party's stream held an event of the template |
| observed | `not visible` | a complete read of a confirmed commit held none, and the derived model agrees |
| observed | `inconclusive (<reason>)` | anything else; never shown as `not visible` |
| `--derived` | `witness` / `non-witness` | what the ledger model derives for the party |
| `--derived` | `unavailable` / `ambiguous` | no derived view, or a template that could not be matched |
| both | `*` after a cell | observed and derived disagree (`CDX-W-DERIVED-MISMATCH`), listed under the table |

The reasons are those of assertions: `DERIVED-MISMATCH`, `MODEL-PROVEN-PRESENT`, `INCOMPLETE-READ:<CAUSE>`,
`UNCONFIRMED-COMMIT`, `DERIVED-UNAVAILABLE`, `AMBIGUOUS-TEMPLATE`,
`UNVERIFIED-SEMANTICS:<case>`. `UNVERIFIED-SEMANTICS` means the step uses a Daml feature, such as interface views or contract key lookups, that no passing corpus case covers yet (in `v0.4.0`, non-effectful rollbacks no longer produce this reason; they are decided on committed nodes only, and the ledger rejects rolled-back creates, see [Scenario file format](scenario-format.md#how-an-assertion-is-decided)) (see [Scenario file format](scenario-format.md#how-an-assertion-is-decided) and [Troubleshooting](troubleshooting.md#4-reason-codes-in-reports-and-matrices)). A rejected step has no cells; a step that did not run
is `inconclusive (STEP-NOT-RUN)`.

## Exit codes

| Exit | Meaning |
|---|---|
| 0 | every cell decided; observed and derived agree (or every disagreement is on the allowed list; see [How `cdx` decides visibility](concepts/how-cdx-decides-visibility.md)) |
| 1 | an unexplained disagreement is flagged |
| 2 | environment: dpm, the sandbox, standard output, or a sandbox that did not stop cleanly |
| 4 | invalid input: the command line, the scenario file, or Daml that does not compile |
| 5 | policy denied: a reader user holds more than `CanReadAs` for its own party |
| 6 | a cell or step is inconclusive (inconclusive results always fail CI) |
| 10 | internal error |

Precedence is the same as for `cdx test`: `10 > 2 > 4 > 5 > 1 > 3 > 6 > 0`.

## Example

```sh illustrative
cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml
cdx matrix --derived corpus/c11-mutation/c11-mutation.scenario.yaml
```

These examples use corpus scenarios, which are in the repository and not in the
release archive, so run them from the root of a repository clone. From that
clone, you can run `cdx matrix` on any corpus scenario to see its visibility grid.
