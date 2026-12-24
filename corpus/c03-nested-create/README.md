# Corpus C-03: Nested Exercise to Child Create

Models `Parent` and `Child` on Daml SDK `3.7.4` (`--target=2.3`) to demonstrate **witness closure**: in Canton, any party informed of an outer exercise also witnesses every descendant action inside that exercise's subtree, including a nested `create` of a contract they are not a stakeholder of.

The files of this case are in [`corpus/c03-nested-create`](https://github.com/spinnaker-wind/canton-dx/tree/v0.1.2/corpus/c03-nested-create) in the repository: the scenario [`c03-nested-create.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c03-nested-create/c03-nested-create.scenario.yaml), its normalized golden [`c03-nested-create.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c03-nested-create/c03-nested-create.normalized.golden.json), the model [`daml/C03.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c03-nested-create/daml/C03.daml), and the Daml Script test [`daml/C03Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c03-nested-create/daml/C03Test.daml).

## The model

- `Parent` is signed by `owner` (Alice). Its non-consuming choice `SpawnChild` names Bob as a choice observer and creates a `Child` contract whose only stakeholder is Alice.
- Because Bob is informed of `SpawnChild`, witness closure means Bob also witnesses the nested `Child` create event, even though Bob is neither a signatory nor an observer of `Child` (and never holds `Child` in his active contract set). Carol is an outsider and sees neither.

## The scenario

| Step | What happens | Expected visibility |
|---|---|---|
| `create-parent` | Alice creates `Parent`. | Alice sees `C03:Parent`; Bob and Carol do not. |
| `spawn-child` | Alice exercises `SpawnChild` with Bob as choice observer, creating `Child`. | Alice sees `C03:Child`; Bob witnesses the nested create of `C03:Child` (without ACS membership); Carol sees nothing. |

The Daml Script test `C03Test` confirms that Bob cannot exercise `SpawnChild` and never holds `Parent` or `Child` in his active contract set.

Run it from the root of a repository clone with `cdx` on your `PATH` (`cdx test` builds the Daml project itself):

    cdx test --golden corpus/c03-nested-create/c03-nested-create.normalized.golden.json corpus/c03-nested-create/c03-nested-create.scenario.yaml
    cdx matrix corpus/c03-nested-create/c03-nested-create.scenario.yaml

See [How cdx decides visibility](../../docs/concepts/how-cdx-decides-visibility.md) for a visual explanation of witness closure.
