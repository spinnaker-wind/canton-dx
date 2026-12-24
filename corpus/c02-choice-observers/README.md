# Corpus C-02: Consuming vs Non-Consuming Exercise with Choice Observer

Models `Watchable` on Daml SDK `3.7.4` (`--target=2.3`) to contrast consuming and non-consuming exercise visibility. The key Canton rule demonstrated here: **a contract observer is not informed of a non-consuming exercise** on that contract — only the actor and explicit choice observers see it. By contrast, a consuming exercise archives the contract, so contract observers are informed.

The files of this case are in [`corpus/c02-choice-observers`](https://github.com/spinnaker-wind/canton-dx/tree/v0.1.2/corpus/c02-choice-observers) in the repository: the scenario [`c02-choice-observers.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c02-choice-observers/c02-choice-observers.scenario.yaml), its normalized golden [`c02-choice-observers.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c02-choice-observers/c02-choice-observers.normalized.golden.json), the model [`daml/C02.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c02-choice-observers/daml/C02.daml), and the Daml Script test [`daml/C02Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.1.2/corpus/c02-choice-observers/daml/C02Test.daml).

## The model

- `Watchable` is signed by `owner` (Alice) and observed by `watcher` (Bob).
- `Ping` is a **non-consuming** choice controlled by Alice with Charlie as a choice observer. Because `Ping` does not archive the contract, Bob (the contract observer) is **not** informed of the exercise.
- `Close` is a **consuming** choice controlled by Alice with Charlie as a choice observer. Because `Close` archives `Watchable`, Bob **is** informed along with Alice and Charlie. Dave is an outsider throughout.

## The scenario

| Step | What happens | Expected visibility |
|---|---|---|
| `create-watchable` | Alice creates `Watchable` with Bob as contract observer. | Alice and Bob see it; Charlie and Dave do not. |
| `ping` | Alice exercises non-consuming `Ping` with Charlie as choice observer. | Alice and Charlie are informed; **Bob is not informed**; Dave is not informed. |
| `close` | Alice exercises consuming `Close` with Charlie as choice observer. | Alice, Bob, and Charlie are informed; Dave is not informed. |

The Daml Script test `C02Test` checks that Bob cannot exercise `Ping`, Charlie is never promoted into the active contract set, and `Ping` fails after `Close`.

Run it from the root of a repository clone with `cdx` on your `PATH` (`cdx test` builds the Daml project itself):

    cdx test --golden corpus/c02-choice-observers/c02-choice-observers.normalized.golden.json corpus/c02-choice-observers/c02-choice-observers.scenario.yaml
    cdx matrix corpus/c02-choice-observers/c02-choice-observers.scenario.yaml

See [How cdx decides visibility](../../docs/concepts/how-cdx-decides-visibility.md) for why non-consuming choices hide activity from contract observers.
