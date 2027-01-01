# Contract-key visibility example (C-07)

**Who this is for / You will need.** Developers checking how `cdx` evaluates
committed contract-key operations (`fetchByKey`, `exerciseByKey`, and
`lookupByKey`) on a single-participant local sandbox. You need the pinned Daml
SDK (`dpm`) and a built `cdx` binary.

## What this example runs

- `keys.scenario.yaml` (**exit `0`**): Exercises `fetchByKey`, non-consuming
  `exerciseByKey`, and an exhaustive negative `lookupByKey` (miss) alongside
  a by-id fetch control and a rolled-back `fetchByKey`. All assertions pass:
  Alice sees `Keys:Gate` and the exercised `Keys:Asset`, while Bob
  (contract observer only) and Carol (non-stakeholder) do not see `Keys:Asset`.
- `keys-inconclusive.scenario.yaml` (**exit `0`**): Runs a positive
  `lookupByKey` (hit, not exhaustive) and an exhaustive positive
  `lookupNByKey`. Both are decided with the key maintainers as the
  informees. Bob (contract observer only) and Carol (non-stakeholder)
  pass `not_visible` on `Keys:Asset`.
- `keys-fetch-informee.scenario.yaml` (**exit `1`**): Alice is the signatory and
  acting party of a committed fetch by contract id and of a committed fetch by
  key. Her `not_visible` assertion on `Keys:Asset` fails
  `MODEL-PROVEN-PRESENT` in both steps, because the prepared tree proves that
  the fetch informs her. The reason does not say that her read held an event. Bob (contract observer only) and Carol (non-stakeholder) pass,
  and Alice passes after the rolled-back fetch by key.
- `keys-mutant.scenario.yaml` (**exit `1`**): Planted failing twin. After
  each by-key operation, Alice creates a `Keys:Asset` that Carol observes.
  Carol's `not_visible` assertions and `never` invariant all fail with
  `OBSERVED-PRESENT`.

Run the full live check from the repository root with `./ci.sh contract-keys-check`.
