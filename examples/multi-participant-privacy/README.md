# Multi-Participant Privacy Example (Post-`v0.3.0`)

**Who this is for / You will need.** Developers testing cross-participant
Daml contract visibility with `cdx test` on a local two-participant Canton
topology. Multi-participant scenarios are implemented in source for release
after `v0.3.0`. Follow the [Installation guide](../../docs/installation.md)
and build `cdx` from source before running this example.

## Topology

Both scenarios declare two local Canton participants connected to one local
synchronizer:

- `bank`: hosts `Alice`
- `counterparty`: hosts `Bob` and `Carol`

## Scenarios

| File | Expected exit | What it checks |
| --- | --- | --- |
| `scenarios/two-participant-privacy.scenario.yaml` | `0` | Step 1 creates a `bank`-only `MP:PrivateNote` invisible to `Bob` and `Carol` on `counterparty`. Step 2 creates a cross-participant `MP:PrivateNote` visible to `Alice` (`bank`) and `Bob` (`counterparty`), and invisible to `Carol` (`counterparty`). |
| `scenarios/two-participant-privacy-mutant.scenario.yaml` | `1` | Planted failing twin: adds `Carol` to `watchers` in Step 2 while keeping `not_visible` and the `never` invariant for `Carol`. Must fail with `OBSERVED-PRESENT`. |

## Run

```sh illustrative
```sh
cdx test examples/multi-participant-privacy/scenarios/two-participant-privacy.scenario.yaml
cdx test examples/multi-participant-privacy/scenarios/two-participant-privacy-mutant.scenario.yaml
```
