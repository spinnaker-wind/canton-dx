# Multi-Participant Privacy Example (v0.4.0)

**Who this is for / You will need.** Developers testing cross-participant
Daml contract visibility with `cdx test` on a local two-participant Canton
topology. Multi-participant scenarios are included in `v0.4.0`. Follow the [Installation guide](../../docs/installation.md)
and build `cdx` from source before running this example.

## Topology

The two `MP:PrivateNote` scenarios declare two local Canton participants connected to one local
synchronizer:

- `bank`: hosts `Alice`
- `counterparty`: hosts `Bob` and `Carol`

## Scenarios

| File | Expected exit | What it checks |
| --- | --- | --- |
| `scenarios/two-participant-privacy.scenario.yaml` | `0` | Step 1 creates a `bank`-only `MP:PrivateNote` invisible to `Bob` and `Carol` on `counterparty`. Step 2 creates a cross-participant `MP:PrivateNote` visible to `Alice` (`bank`) and `Bob` (`counterparty`), and invisible to `Carol` (`counterparty`). |
| `scenarios/two-participant-privacy-mutant.scenario.yaml` | `1` | Planted failing twin: adds `Carol` to `watchers` in Step 2 while keeping `not_visible` and the `never` invariant for `Carol`. Must fail with `OBSERVED-PRESENT`. |

## Contract keys, interfaces, and rollbacks

The additional scenarios use `daml/CrossChecks.daml` and three logical
participants: `issuer` hosts `Alice`, `counterparty` hosts `Bob`, and
`outsider` hosts `Carol`.

| File | Expected exit | What it checks |
| --- | --- | --- |
| `scenarios/three-participant-cross-checks.scenario.yaml` | `0` | Contract-key fetches, exercises, and lookups; direct interface exercises, including one submitted by `Bob` on Alice's contract; and a fetch by key that is rolled back. Checks visibility for the parties involved and that `Carol` sees none of the checked events. |
| `scenarios/three-participant-cross-checks-mutant.scenario.yaml` | `1` | Planted failing twin: Alice falsely claims not to see a committed fetch by key (`MODEL-PROVEN-PRESENT`), and Carol falsely claims not to see receipts deliberately shared with her after a contract-key exercise, an interface exercise, and a rollback (`OBSERVED-PRESENT`). |

CI on `linux/amd64` and `linux/arm64` runs both additional scenarios with
the existing multi-participant live check.
For a step-by-step walkthrough, see [Test contract keys, interfaces, and
rollbacks across participants](../../docs/how-to/test-daml-contract-visibility.md#test-contract-keys-interfaces-and-rollbacks-across-participants).

## Run

```sh illustrative
cdx test examples/multi-participant-privacy/scenarios/two-participant-privacy.scenario.yaml
cdx test examples/multi-participant-privacy/scenarios/two-participant-privacy-mutant.scenario.yaml
cdx test examples/multi-participant-privacy/scenarios/three-participant-cross-checks.scenario.yaml
cdx test examples/multi-participant-privacy/scenarios/three-participant-cross-checks-mutant.scenario.yaml
```
