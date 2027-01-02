# Examples

**Who this is for / You will need.** Developers who want a runnable Daml project demonstrating `cdx test` and `cdx matrix` on a small multi-party model. Follow the [Installation guide](../docs/installation.md#install-from-the-v040-release) first to install `cdx` and the pinned toolchain, then clone the repository to run the examples.

## Included examples

| Example | What it demonstrates |
|---|---|
| [vault-starter-privacy](vault-starter-privacy/README.md) | A multi-party vault model built to show privacy properties, not real lending, with two privacy invariants, a mutation script that introduces a real privacy leak, and a divulgence scenario. |
| [multi-participant-privacy](multi-participant-privacy/README.md) | A two-participant privacy example (v0.4.0) with a passing cross-participant visibility scenario (`bank` and `counterparty`) and a planted failing twin, and additional three-participant scenarios for contract keys, interface exercises, and a non-effectful rollback. |
