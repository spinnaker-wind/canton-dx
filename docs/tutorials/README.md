# Tutorials

**Who this is for / You will need.** Developers learning `cdx` by working through a complete, end-to-end example. Before starting a tutorial, set up the pinned toolchain and build `cdx` using the [installation guide](../installation.md).

## Start here

- [Quickstart](../quickstart.md) — run your first `cdx test` and `cdx matrix` check against a conformance corpus scenario.
- [Vault starter privacy example](../../examples/vault-starter-privacy/README.md) — a multi-party Daml lending vault with two privacy invariants, a one-line leak mutation, and a divulgence scenario.

## Tutorials

1. [Tutorial 1: Run your first scenario](01-first-privacy-scenario.md) — create a multi-party project with `cdx new`, read and run its generated scenario, add visibility assertions and `never` invariants, and break one expectation on purpose.
2. [Tutorial 2: Catch a privacy leak](02-catch-a-privacy-leak.md) — plant a one-line leak in a copy of the `vault-starter-privacy` example and watch `cdx test` fail and name the broken invariant.
3. [Tutorial 3: Debug a failing scenario](03-debug-a-failing-run.md) — read the exit code and report of a failing run, compare the observed and derived matrix views, and preview the step with `cdx dry-run`.
