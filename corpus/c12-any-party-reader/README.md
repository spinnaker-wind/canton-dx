# Corpus C-12: A Reader User With Too Many Rights

Models `Note` on Daml SDK `3.7.4` (`--target=2.3`) for the observer-rights check, the one case in which `cdx test` exits 5 (policy denied).

The files of this case are in [`corpus/c12-any-party-reader`](https://github.com/spinnaker-wind/canton-dx/tree/v0.1.0/corpus/c12-any-party-reader) in the repository: the scenario [`c12-any-party-reader.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.0/corpus/c12-any-party-reader/c12-any-party-reader.scenario.yaml), its normalized golden [`c12-any-party-reader.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.0/corpus/c12-any-party-reader/c12-any-party-reader.normalized.golden.json), the model [`daml/C12.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.0/corpus/c12-any-party-reader/daml/C12.daml) and the Daml Script test [`daml/C12Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.0/corpus/c12-any-party-reader/daml/C12Test.daml). CI builds and tests the package in the `corpus-test` step. In `corpus-golden`, the scenario must exit 0, and the same scenario run with `--plant-any-party-reader Carol` must exit 5 with `OBSERVER-RIGHTS` and write no report.

## The model

`Note` is signed by `owner` (Alice) and observed by `reader` (Bob).

## The scenario

Alice creates `Note` with Bob as reader. The scenario expects Bob to see `C12:Note` and Carol not to see it. Both assertions pass, and the run exits 0. The Daml Script test `C12Test` checks that Carol does not see the note.

## The planted failure

`cdx test` reads the ledger as one reader user per party, and each reader user must hold exactly `CanReadAs` for its own party. `--plant-any-party-reader Carol` is a test option that gives Carol's reader user wider rights (`CanReadAsAnyParty`). `cdx test` then refuses to trust Carol's reads: it reports `OBSERVER-RIGHTS`, exits 5, and writes no report. This keeps a visibility result from being based on a read that could see more than the party itself. The option is corpus fault injection only; it is not meant for normal runs.

Run it from the repository root. `cdx test` builds the Daml project itself:

    cd corpus/c12-any-party-reader
    ../../cdx test c12-any-party-reader.scenario.yaml --golden c12-any-party-reader.normalized.golden.json

If you installed the release binary, read `../../cdx` as `cdx`.

See [cdx test exit codes](../../docs/cdx-test-exit-codes.md) for exit 5, and [How to add a corpus case](../../docs/how-to/corpus-cases.md).
