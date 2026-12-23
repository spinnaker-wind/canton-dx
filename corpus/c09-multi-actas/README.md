# Corpus C-09: Multiple actAs Parties

Models `Joint` on Daml SDK `3.7.4` (`--target=2.3`) for a step submitted by more than one party, and for the `authorizers` assertion.

The files of this case are in [`corpus/c09-multi-actas`](https://github.com/spinnaker-wind/canton-dx/tree/v0.1.0/corpus/c09-multi-actas) in the repository: the scenario [`c09-multi-actas.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.0/corpus/c09-multi-actas/c09-multi-actas.scenario.yaml), its normalized golden [`c09-multi-actas.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.0/corpus/c09-multi-actas/c09-multi-actas.normalized.golden.json), the model [`daml/C09.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.0/corpus/c09-multi-actas/daml/C09.daml) and the Daml Script test [`daml/C09Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.0/corpus/c09-multi-actas/daml/C09Test.daml). CI builds and tests the package in the `corpus-test` step and runs `cdx test --golden` on it in the `corpus-golden` step, where the expected exit is 0.

## The model

`Joint` has two signatories, `a` (Alice) and `b` (Bob). Its non-consuming choice `Both` is controlled by both parties.

## The scenario

Each step lists both parties under `actAs`. An `authorizers` block holds one of `exactly` or `includes`, so the case checks both forms on two exercises of the same choice.

| Step | What happens | Assertion in the golden |
|---|---|---|
| `create-joint` | Alice and Bob create `Joint` together. | `create-joint.expect.authorizers` with `exactly: [Alice, Bob]` passes. |
| `both` | Alice and Bob exercise `Both`. | `both.expect.authorizers` with `includes: [Alice]` passes; the ledger records Alice and Bob. |
| `both-again` | Alice and Bob exercise `Both` again. | `both-again.expect.authorizers` with `exactly: [Alice, Bob]` passes. |

The Daml Script test `C09Test` shows the boundary: Alice alone cannot create `Joint`, Bob alone cannot exercise `Both`, and both parties together can do each (`submitMustFail` for the single-party attempts).

Run it from the repository root. `cdx test` builds the Daml project itself:

    cd corpus/c09-multi-actas
    ../../cdx test c09-multi-actas.scenario.yaml --golden c09-multi-actas.normalized.golden.json

If you installed the release binary, read `../../cdx` as `cdx`.

See [Scenario file format](../../docs/scenario-format.md) for `actAs` and `authorizers`, and [How to add a corpus case](../../docs/how-to/corpus-cases.md).
