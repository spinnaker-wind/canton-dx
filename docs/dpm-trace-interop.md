# Using `dpm trace` next to `cdx`: interop notes

**Who this is for / You will need.** Anyone who debugs a failed `cdx test`
visibility assertion and wants to see *why* a party did or did not see a
contract, using the separate `dpm trace` command (from the optional third-party `dpm-trace` plugin).
`dpm trace` is not a dependency of `cdx`, is not pinned in
`tooling/versions.env`, and is not run by CI. This page only says how the
two tools fit together and which `dpm trace` flag names to use.

## Flag names in the `dpm-trace` plugin v0.1.5

The `dpm-trace` plugin v0.1.5 (released 2026-12-14) renamed its ledger flags:

| Use this (v0.1.5) | Replaces (older releases) |
|---|---|
| `--ledger-url` | `--participant-url`, and the participant part of `--submitter` |
| `--token-file` | `--access-token-file` |

The old names still work in v0.1.5 but print a warning. Any note, script,
or hint that mentions `dpm trace` flags should use `--ledger-url` and
`--token-file`. Pass a token only through `--token-file`, never as a
literal on the command line, where it would show in process lists and logs.

Example shape (not run or verified in this repository's CI):

```sh illustrative
dpm trace test --integration --ledger-url http://127.0.0.1:PORT --token-file PATH_TO_TOKEN_FILE
```

## When a visibility assertion fails

`cdx test` decides `visible`, `not_visible`, and `never` assertions from
what each party actually observed on the ledger, and compares that with the
derived view (witness / non-witness) from the prepared transaction. A failed
assertion names the step, the party, the template, and the reason, for
example `OBSERVED-PRESENT` for a `not_visible` assertion whose party did see
the contract. See [cdx matrix reference](cdx-matrix.md) for the observed and
derived views side by side, and [How `cdx` decides visibility](concepts/how-cdx-decides-visibility.md) for how each assertion is evaluated.

`cdx` reports *that* the observed and expected visibility differ. To see
*why* a party saw (or did not see) a node, the v0.1.5 release notes say its trace output
"explains skipped ids and witnesses". Run `dpm trace` against the same
transaction or test and read its witness explanation for that party and
node. `cdx` does not call `dpm trace`, and a `dpm trace` explanation is
never an input to a `cdx` verdict.

`cdx` remains the tool that asserts per-party visibility in CI; `dpm trace`
explains witnesses but does not assert them.

## Value-level inspection and `dpm debug`

`dpm trace` explains witnesses. It does not, by itself, show the values that made a Daml check fail. A value-level transaction debugger, `dpm debug`, is proposed in [Canton Dev Fund proposal 1387](https://github.com/canton-foundation/canton-dev-fund/pull/1387) as part of `dpm trace`. It is proposed, not shipped, and it is not part of the pinned `dpm` 1.1.3 toolchain. `cdx` does not build a value-level debugger; `cdx explain` remains the offline error-code catalog.
