# Corpus C-10: Propose-Accept Workflow

Models `Proposal` and `Agreement` using the standard Daml propose-accept pattern on Daml SDK `3.7.4` (`--target=2.3`): the proposer and accepter both see the proposal, its archival on `Accept`, and the resulting bilateral agreement, while an outsider sees none of them.

The files of this case are in [`corpus/c10-propose-accept`](https://github.com/spinnaker-wind/canton-dx/tree/v0.1.2/corpus/c10-propose-accept) in the repository: the scenario [`c10-propose-accept.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c10-propose-accept/c10-propose-accept.scenario.yaml), its normalized golden [`c10-propose-accept.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c10-propose-accept/c10-propose-accept.normalized.golden.json), the model [`daml/C10.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c10-propose-accept/daml/C10.daml), and the Daml Script test [`daml/C10Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c10-propose-accept/daml/C10Test.daml).

## The model

- `Proposal` is signed by `proposer` (Alice) and observed by `accepter` (Bob).
- Its consuming choice `Accept`, controlled by Bob, archives `Proposal` and creates `Agreement` signed by both Alice and Bob. Carol is an outsider.

## The scenario

| Step | What happens | Expected visibility |
|---|---|---|
| `propose` | Alice creates `Proposal` with Bob as observer. | Alice and Bob see `C10:Proposal`; Carol does not. |
| `accept` | Bob exercises `Accept`, archiving `Proposal` and creating `Agreement`. | Alice and Bob see the archival and `C10:Agreement`; Carol sees nothing. |

The Daml Script test `C10Test` also checks that Alice cannot create `Agreement` unilaterally or exercise `Accept` on Bob's behalf.

Run it from the root of a repository clone with `cdx` on your `PATH` (`cdx test` builds the Daml project itself):

    cdx test --golden corpus/c10-propose-accept/c10-propose-accept.normalized.golden.json corpus/c10-propose-accept/c10-propose-accept.scenario.yaml
    cdx matrix corpus/c10-propose-accept/c10-propose-accept.scenario.yaml

See [How cdx decides visibility](../../docs/concepts/how-cdx-decides-visibility.md) and [Tutorial 1](../../docs/tutorials/01-first-privacy-scenario.md).
