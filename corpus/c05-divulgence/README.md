# C-05: Divulgence and explicit disclosure

Models `Secret`, `Gate`, and `Grant` on Daml SDK `3.7.4` (`--target=2.3`) for divulgence: a party that is informed of an exercise can see a contract that the exercise fetches, even when that party is not a stakeholder of the fetched contract. In this case the divulgence alone is not enough for Bob to use the secret later; he needs an explicit disclosure.

The files of this case are in [`corpus/c05-divulgence`](https://github.com/spinnaker-wind/canton-dx/tree/v0.3.0/corpus/c05-divulgence) in the repository: the scenario [`c05-divulgence.scenario.yaml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.3.0/corpus/c05-divulgence/c05-divulgence.scenario.yaml), its normalized golden [`c05-divulgence.normalized.golden.json`](https://github.com/spinnaker-wind/canton-dx/blob/v0.3.0/corpus/c05-divulgence/c05-divulgence.normalized.golden.json), the model [`daml/C05.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.3.0/corpus/c05-divulgence/daml/C05.daml), and the Daml Script test [`daml/C05Test.daml`](https://github.com/spinnaker-wind/canton-dx/blob/v0.3.0/corpus/c05-divulgence/daml/C05Test.daml). Automated tests build and verify the package and confirm that `cdx test --golden` exits `0` against the committed golden.

## The model

- `Secret` is signed by `owner` (Alice) and has no observers.
- `Gate` is signed by `owner` (Alice) and observed by `watcher` (Bob). Its consuming choice `Reveal`, controlled by the owner, fetches the secret.
- `Grant` is signed by `owner` (Alice) and observed by `delegate` (Bob). Its non-consuming choice `UseSecret`, controlled by the delegate, fetches the secret and returns its payload.

## The scenario

| Step | What happens | What the golden records |
|---|---|---|
| `create-secret` | Alice creates `Secret`. | The step commits. |
| `create-gate` | Alice creates `Gate` with Bob as watcher. | The step commits. |
| `create-grant` | Alice creates `Grant` with Bob as delegate. | The step commits. |
| `reveal` | Alice exercises `Reveal`, which fetches `Secret`. Bob is an observer of `Gate`, so Bob is informed of the exercise and of the fetch. | `reveal.expect.visible[Bob][C05:Gate]` passes. |
| `use-without-disclosure` | Bob exercises `UseSecret` with the secret's contract id, without a disclosure. The step expects the failure category `not_found`. | The step is rejected with `CONTRACT_NOT_FOUND`, and `use-without-disclosure.expect.fails` passes. |
| `use-with-disclosure` | Bob exercises `UseSecret` again, this time with a `disclose` list naming the secret. | The step commits. |

The golden asserts `C05:Gate` rather than `C05:Secret` because `cdx` checks each party's active contract set (where Bob sees `Gate`, not `Secret`), while Bob's divulged view of `Secret` and the need for explicit disclosure are verified by the `use-without-disclosure` and `use-with-disclosure` steps.

The Daml Script test `C05Test` checks the same boundary: Bob's `UseSecret` without disclosure fails (`submitMustFail`), and with Alice's disclosure of the secret it returns `"c05-payload"`.

Run it from the root of a repository clone with `cdx` on your `PATH` (`cdx test` builds the Daml project itself):

    cdx test --golden corpus/c05-divulgence/c05-divulgence.normalized.golden.json corpus/c05-divulgence/c05-divulgence.scenario.yaml

See [How cdx decides visibility](../../docs/concepts/how-cdx-decides-visibility.md) for divulgence and disclosure, and [How to add a corpus case](../../docs/how-to/corpus-cases.md).
