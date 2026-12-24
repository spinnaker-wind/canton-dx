# Corpus C-04: Fetch Inside a Choice by a Non-Stakeholder Actor

Models `Target` and `FetchGate` on Daml SDK `3.7.4` (`--target=2.3`) for fetch visibility: when a non-stakeholder actor exercises a choice that fetches a disclosed contract, the actor witnesses the fetch, while the target contract's own observer is **not** informed that the fetch happened.

The files of this case are in [`corpus/c04-fetch-visibility`](https://github.com/spinnaker-wind/canton-dx/tree/v0.1.2/corpus/c04-fetch-visibility) in the repository: the scenario [`c04-fetch-visibility.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c04-fetch-visibility/c04-fetch-visibility.scenario.yaml), its normalized golden [`c04-fetch-visibility.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c04-fetch-visibility/c04-fetch-visibility.normalized.golden.json), the model [`daml/C04.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c04-fetch-visibility/daml/C04.daml), and the Daml Script test [`daml/C04Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c04-fetch-visibility/daml/C04Test.daml).

## The model

- `Target` is signed by `owner` (Alice) and observed by `watcher` (Bob).
- `FetchGate` is signed by `owner` (Alice) and observed by `reader` (Charlie). Its choice `ReadTarget`, controlled by Charlie, fetches `Target` using an explicit disclosure.
- When Charlie exercises `ReadTarget`, Alice and Charlie are informed; Bob (the observer of `Target`) is **not** informed of the fetch, and Dave (an outsider) sees nothing.

## The scenario

| Step | What happens | Expected visibility |
|---|---|---|
| `create-target` | Alice creates `Target` with Bob as observer. | Alice and Bob see `C04:Target`; Charlie and Dave do not. |
| `create-gate` | Alice creates `FetchGate` with Charlie as observer. | Alice and Charlie see `C04:FetchGate`; Bob and Dave do not. |
| `read-target` | Charlie exercises `ReadTarget` with `Target` disclosed. | Alice and Charlie are informed; **Bob is not informed**; Dave is not informed. |

The Daml Script test `C04Test` also verifies that Bob cannot exercise `ReadTarget`, Charlie fails without explicit disclosure, and Charlie is never promoted into `Target`'s active contract set.

Run it from the root of a repository clone with `cdx` on your `PATH` (`cdx test` builds the Daml project itself):

    cdx test --golden corpus/c04-fetch-visibility/c04-fetch-visibility.normalized.golden.json corpus/c04-fetch-visibility/c04-fetch-visibility.scenario.yaml
    cdx matrix corpus/c04-fetch-visibility/c04-fetch-visibility.scenario.yaml

See [How cdx decides visibility](../../docs/concepts/how-cdx-decides-visibility.md) for disclosure and fetch visibility.
