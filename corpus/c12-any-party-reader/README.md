# C-12: Reader rights

Models `Note` on Daml SDK `3.7.4` (`--target=2.3`) for the observer-rights check, the one case in which `cdx test` exits 5 (policy denied).

The files of this case are in [`corpus/c12-any-party-reader`](https://github.com/spinnaker-wind/canton-dx/tree/v0.2.0/corpus/c12-any-party-reader) in the repository: the scenario [`c12-any-party-reader.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.2.0/corpus/c12-any-party-reader/c12-any-party-reader.scenario.yaml), its normalized golden [`c12-any-party-reader.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.2.0/corpus/c12-any-party-reader/c12-any-party-reader.normalized.golden.json), the model [`daml/C12.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.2.0/corpus/c12-any-party-reader/daml/C12.daml) and the Daml Script test [`daml/C12Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.2.0/corpus/c12-any-party-reader/daml/C12Test.daml). Automated tests build and verify the package, confirm the unmodified scenario exits `0` against its golden, and confirm that running with the unlisted harness flag `--plant-any-party-reader Carol` exits `5` with `OBSERVER-RIGHTS` and writes no report.

## The model

`Note` is signed by `owner` (Alice) and observed by `reader` (Bob).

## The scenario

Alice creates `Note` with Bob as reader. The scenario expects Bob to see `C12:Note` and Carol not to see it. Both assertions pass, and the run exits 0. The Daml Script test `C12Test` checks that Carol does not see the note.

## The planted failure

`cdx test` reads the ledger as one reader user per party, and each reader user must hold exactly `CanReadAs` for its own party. `--plant-any-party-reader Carol` is a test option that gives Carol's reader user wider rights (`CanReadAsAnyParty`). `cdx test` then refuses to trust Carol's reads: it reports `OBSERVER-RIGHTS`, exits 5, and writes no report. This keeps a visibility result from being based on a read that could see more than the party itself. 
> **Unlisted test-only flag (project decision):** `--plant-any-party-reader` is an unlisted test-harness fault-injection flag, intentionally omitted from `cdx help test`. It is **not** a supported user interface and exists solely to test the `OBSERVER-RIGHTS` refusal guard.

Run it from the root of a repository clone with `cdx` on your `PATH` (`cdx test` builds the Daml project itself):

    cdx test --golden corpus/c12-any-party-reader/c12-any-party-reader.normalized.golden.json corpus/c12-any-party-reader/c12-any-party-reader.scenario.yaml

See [cdx test exit codes](../../docs/cdx-test-exit-codes.md) for exit 5, and [How to add a corpus case](../../docs/how-to/corpus-cases.md).
