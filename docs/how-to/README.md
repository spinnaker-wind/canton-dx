# How-to guides

**Who this is for / You will need.** Developers who already have `cdx` installed ([Installation guide](../installation.md)) and want to accomplish a specific task.

## Guides

| Guide | What it covers |
|---|---|
| [Start a new project](new-project.md) | Generate a Daml project with `cdx new` (`basic` or `multi-party` template) and run its scenario. |
| [Explain a ledger error](explain-an-error.md) | Look up a Canton or Daml error code, log line, or error body with `cdx explain`. |
| [Dry-run a single step](dry-run-a-step.md) | Prepare one scenario step or ad-hoc command with `cdx dry-run` without committing to the ledger. |
| [Connect an MCP client](mcp-client.md) | Set up the read-only `cdx mcp` server for AI coding tools, with a workspace limit and optional policy controls. |
| [Test Daml contract visibility before shipping](test-daml-contract-visibility.md) | State who must and must not see each contract, check those promises at every step, inspect visibility with `cdx matrix`, and write JUnit and JSON reports for CI. |
| [Coming from EVM and Foundry](coming-from-evm-foundry.md) | Map Solidity and Foundry testing habits onto Canton and `cdx`: `actAs` and `authorizers`, expected failures, and the visibility assertions that have no EVM counterpart. |
| [Run `cdx` in CI](run-in-ci.md) | Run scenarios in CI with JSON and JUnit reports and an optional golden comparison, fail the job on a non-zero exit, and keep the reports as a build artifact. |
| [Run `cdx` in a container](run-in-a-container.md) | Run `cdx` from the published `v0.3.0` GHCR `linux/amd64` container image, install the pinned SDK once into a named volume, and mount the project directory. |
| [Cookbook](../cookbook.md) | Short recipes for common `cdx` scenario patterns, assertions, reports, and troubleshooting. |

## For contributors

| Guide | What it covers |
|---|---|
| [Add a corpus case](corpus-cases.md) | Author a new conformance corpus case, Daml Script test, scenario file, and normalized golden. |
| [How to build release files with the release workflow](release-workflow.md) | Run the build-only release workflow to produce reproducible archives, CycloneDX SBOMs, and `SHA256SUMS`. |
