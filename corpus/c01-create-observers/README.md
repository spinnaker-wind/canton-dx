# Corpus C-01: Create with Observers

Models creation visibility for `ObservedNote` on Daml SDK `3.7.4` (`--target=2.3`): when a contract is created, its signatory and contract observers see it, while an outsider does not.

The files of this case are in [`corpus/c01-create-observers`](https://github.com/spinnaker-wind/canton-dx/tree/v0.1.3/corpus/c01-create-observers) in the repository: the scenario [`c01-create-observers.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.3/corpus/c01-create-observers/c01-create-observers.scenario.yaml), its normalized golden [`c01-create-observers.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.3/corpus/c01-create-observers/c01-create-observers.normalized.golden.json), the model [`daml/C01.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.3/corpus/c01-create-observers/daml/C01.daml), and the Daml Script test [`daml/C01Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.3/corpus/c01-create-observers/daml/C01Test.daml).

## The model

- `ObservedNote` is signed by `owner` (Alice) and observed by `reader` (Bob). Carol is not a stakeholder.

## The scenario

| Step | What happens | Expected visibility |
|---|---|---|
| `create-note` | Alice creates `ObservedNote` with Bob as observer. | Alice and Bob see `C01:ObservedNote`; Carol does not. |

The Daml Script test `C01Test` also checks that Bob cannot create `ObservedNote` alone (observers lack creation authority) and that Carol's active contract set query returns empty.

Run it from the root of a repository clone with `cdx` on your `PATH` (`cdx test` builds the Daml project itself):

    cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
    cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml

See [How cdx decides visibility](../../docs/concepts/how-cdx-decides-visibility.md) and the [quickstart](../../docs/quickstart.md).
