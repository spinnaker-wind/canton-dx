# Corpus C-11: A One-Line Mutation That Leaks

Models `Guarded` on Daml SDK `3.7.4` (`--target=2.3`) for a privacy regression: one added party in an observer list makes a contract visible to a party that must not see it. This is the before-and-after example featured on the [documentation homepage](../../README.md) and in the [two-minute tour](../../docs/tour.md).

The files of this case are in [`corpus/c11-mutation`](https://github.com/spinnaker-wind/canton-dx/tree/v0.1.2/corpus/c11-mutation) in the repository: the scenario [`c11-mutation.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c11-mutation/c11-mutation.scenario.yaml), its failing twin [`c11-mutation-mutant.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c11-mutation/c11-mutation-mutant.scenario.yaml), the normalized goldens, the matrix goldens, the model [`daml/C11.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c11-mutation/daml/C11.daml) and the Daml Script test [`daml/C11Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c11-mutation/daml/C11Test.daml). CI builds and tests the package in the `corpus-test` step. In `corpus-golden`, the unmutated scenario must exit 0 and the mutant must exit 1.

## The model

`Guarded` is signed by `owner` (Alice) and observed by the parties in `watchers`. The observer list is a contract argument, so the mutant uses the same compiled package.

## Before: the unmutated scenario

Alice creates `Guarded` with `watchers: [Bob]`. The scenario expects Bob to see `C11:Guarded` and Carol not to see it. Both assertions pass, and the run exits 0. The observed matrix is:

    step "create-guarded": committed
      template     Alice    Bob      Carol
      C11:Guarded  visible  visible  not visible

## After: the mutant

The mutant scenario is the same, except that Alice creates `Guarded` with `watchers: [Bob, Carol]`. The create still commits, but Carol now sees the contract. The assertion `create-guarded.expect.not_visible[Carol][C11:Guarded]` fails with reason `OBSERVED-PRESENT`, and the run exits 1. The observed matrix is:

    step "create-guarded": committed
      template     Alice    Bob      Carol
      C11:Guarded  visible  visible  visible

The Daml Script test `C11Test` checks the same two cases through the active contract set: Carol does not see the unmutated contract and does see the mutant.

Run both from the root of a repository clone with `cdx` on your `PATH` (`cdx test` builds the Daml project itself):

    cdx test --golden corpus/c11-mutation/c11-mutation.normalized.golden.json corpus/c11-mutation/c11-mutation.scenario.yaml
    cdx test --golden corpus/c11-mutation/c11-mutation-mutant.normalized.golden.json corpus/c11-mutation/c11-mutation-mutant.scenario.yaml
    cdx matrix corpus/c11-mutation/c11-mutation.scenario.yaml
    cdx matrix corpus/c11-mutation/c11-mutation-mutant.scenario.yaml

The second `cdx test` exits 1, which is the expected result for the mutant.

See [Tutorial 2: catch a privacy leak](../../docs/tutorials/02-catch-a-privacy-leak.md) for the same idea in the vault example, and [How to add a corpus case](../../docs/how-to/corpus-cases.md).
