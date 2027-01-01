# Contract-key flags

This example exercises contract-key (C-07) flagging on the single-participant
sandbox. Alice owns a keyed `Keys:Asset`, Bob observes it, and Carol is a
stakeholder of neither contract.

Run both scenarios and check their exact verdicts from the repository root:

```sh
./ci.sh contract-keys-check
```

The repository's CI runs this check on `linux/amd64` and `linux/arm64`.

| Step in `keys.scenario.yaml` | Carol `not_visible` on `Keys:Asset` |
|---|---|
| `fetch-by-id` | pass |
| `rolled-back-fetch-by-key` | pass |
| `fetch-by-key` | inconclusive `UNVERIFIED-SEMANTICS:C-07` |
| `exercise-by-key` | inconclusive `UNVERIFIED-SEMANTICS:C-07` |

`keys.scenario.yaml` exits `6`. The inconclusive results are a limit of `cdx`:
it does not decide who sees a committed key lookup, and inconclusive is not a
pass. The planted twin `keys-mutant.scenario.yaml` creates a `Keys:Asset`
that Carol observes after each by-key operation. Carol's assertions fail with
`OBSERVED-PRESENT`, and the twin exits `1`; the CI check succeeds only when
the twin fails in exactly that way.
