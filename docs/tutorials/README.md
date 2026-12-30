# Tutorials

**Who this is for / You will need.** Developers learning `cdx` by working through a complete, end-to-end example. Before starting a tutorial, install `cdx`, for example [from the v0.3.0 release](../installation.md#install-from-the-v030-release), and the pinned toolchain for running scenarios, using the [Installation guide](../installation.md). Tutorials 2 and 3 use the vault example from the repository, so they start with a checkout; the repository is public and the clone needs no GitHub account.

## Start here

- [Quickstart](../quickstart.md) — scaffold a `multi-party` starter project and run your first `cdx test`, `cdx matrix`, and `cdx dry-run` checks.
- [Vault starter privacy example](../../examples/vault-starter-privacy/README.md) — a deliberately tiny vault model, built to show privacy properties rather than real lending, with two privacy invariants, a one-line leak mutation, and a [divulgence](../reference/glossary.md#divulgence) scenario.

## Tutorials

1. [Tutorial 1: Run your first scenario](01-first-privacy-scenario.md) — create a multi-party project with `cdx new`, read and run its generated scenario, add visibility assertions and `never` invariants, and break one expectation on purpose.
2. [Tutorial 2: Catch a privacy leak](02-catch-a-privacy-leak.md) — plant a one-line leak in a copy of the `vault-starter-privacy` example and watch `cdx test` fail and name the broken invariant.
3. [Tutorial 3: Debug a failing run](03-debug-a-failing-run.md) — read the exit code and report of a failing run, compare the observed and derived matrix views, and preview the step with `cdx dry-run`.
