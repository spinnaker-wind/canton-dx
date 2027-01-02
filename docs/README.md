# Documentation

**Who this is for / You will need.** Daml and Canton developers who use `cdx`, whether they read these pages in this repository or on the [documentation site](https://spinnaker-wind.github.io/canton-dx/).

For language models and other tools, [`llms.txt`](https://spinnaker-wind.github.io/canton-dx/llms.txt) lists the user-facing pages with a short description of each.

This index lists every user-facing and contributor page under `docs/`, other than this page. Maintainer records (architecture decision records, design notes, and spike reports) are kept in the repository and are not part of the public docs site.

## Start here

| Page | Description |
|---|---|
| [Two-minute read-only tour](tour.md) | Captured-output walkthrough showing how `cdx` catches a planted privacy leak in `vault-starter-privacy`, with no install needed. |
| [Multi-participant privacy example](../examples/multi-participant-privacy/README.md) | Privacy example with two-participant scenarios first shipped in v0.4.0, plus unreleased three-participant scenarios for contract keys, interface exercises, and a non-effectful rollback; each passing scenario has a planted failing twin. |
| [Contract-key visibility example (C-07)](../examples/contract-key-flags/README.md) | Single-participant contract-key example (v0.4.0): decided verdicts for fetchByKey, exerciseByKey, and negative lookupByKey; decided verdicts for positive lookupByKey since #48; and a planted failing twin. |
| [About canton-dx](about.md) | What "DX" stands for, how `cdx` is run, naming trivia, and the design ideas behind the tool. |
| [Installation](installation.md) | Install `cdx` from the v0.4.0 release (download, checksum check, unpack, `cdx version`), or install the pinned Go, JDK, dpm, and Daml SDK toolchain on Linux x86-64 or Linux ARM64 and build `cdx` from source. |
| [Quickstart: run cdx test, cdx matrix, and cdx dry-run](quickstart.md) | Scaffold a starter project with `cdx new --template multi-party demo`, run its scenario with `cdx test`, print the visibility matrix with `cdx matrix`, and preview a step with `cdx dry-run`. |
| [What cdx does not claim](what-cdx-does-not-claim.md) | Exact scope of a `cdx` result: what a passing run shows, what it does not show, per-command limits, platforms, and releases. |

## Tutorials

| Page | Description |
|---|---|
| [Tutorials](tutorials/README.md) | Index of step-by-step tutorials for learning `cdx`. |
| [Tutorial 1: Run your first scenario](tutorials/01-first-privacy-scenario.md) | Create a multi-party project with `cdx new`, read and run its generated scenario, add `visible`, `not_visible`, and `never` assertions, and break one expectation on purpose. |
| [Tutorial 2: Catch a privacy leak](tutorials/02-catch-a-privacy-leak.md) | Run `vault-starter-privacy`, plant a one-line leak in a copy with `mutate.sh`, watch `cdx test` exit 1 on the broken invariant, and inspect who saw what with `cdx matrix`. |
| [Tutorial 3: Debug a failing run](tutorials/03-debug-a-failing-run.md) | Read the exit code and failing assertion in a report, compare observed and derived matrix views, preview a step with `cdx dry-run`, and see when `cdx explain` helps. |

## Concepts

| Page | Description |
|---|---|
| [Concepts](concepts/README.md) | Index of concept pages that explain how `cdx` works. |
| [How cdx decides visibility](concepts/how-cdx-decides-visibility.md) | Observed versus derived views, stakeholders, informees, and witnesses, divulgence and explicit disclosure, consuming versus non-consuming choices, and how assertions use both views. |

## How-to guides

| Page | Description |
|---|---|
| [How-to guides](how-to/README.md) | Index of task-oriented how-to guides for `cdx`. |
| [How to test Daml contract visibility before shipping](how-to/test-daml-contract-visibility.md) | State per-step `visible` and `not_visible` expectations and scenario-wide `never` invariants, run `cdx test` with `--report` and `--junit`, inspect `cdx matrix`, test visibility across participants, and prove the checks can fail. |
| [How to start a Daml project with cdx new](how-to/new-project.md) | Install `cdx`, create a project in an empty directory, choose a template, and build and run the generated scenario. |
| [How to run cdx in CI](how-to/run-in-ci.md) | Use `--report`, `--junit`, and `--golden`, read JUnit XML, fail the job on exit code, and save reports as a GitHub Actions artifact. |
| [How to run cdx in a container](how-to/run-in-a-container.md) | Run `cdx` from the published `v0.4.0` GHCR `linux/amd64` image: one-time SDK volume setup, mounted project runs, host-user mode, and CI usage. |
| [How to use the `cdx` GitHub Action](how-to/github-action.md) | Run `cdx test` in GitHub Actions with the GHCR image, which defaults to the v0.4.0 tag with optional digest pinning, SARIF 2.1.0, and PR annotations. |
| [How to dry-run one scenario step with cdx dry-run](how-to/dry-run-a-step.md) | Prepare one scenario step or ad-hoc command without committing, inspect text or JSON output, and read exit codes. |
| [How to explain a ledger error with cdx explain](how-to/explain-an-error.md) | Look up a ledger error by code, saved file, or standard input, interpret unknown codes, and handle exit 4. |
| [How to connect an MCP client to cdx mcp](how-to/mcp-client.md) | Configure an MCP client with absolute paths, `--workspace`, optional `--policy`, the five read-only tools, and platform confinement. |
| [Coming from EVM and Foundry](how-to/coming-from-evm-foundry.md) | Concept map from Solidity and Foundry to Canton and `cdx`: `msg.sender` to `actAs` and `authorizers`, reverts to `expect.fails`, visibility assertions, and consuming choices. |
| [Cookbook](cookbook.md) | 24 short recipes in four groups (running scenarios, visibility and invariants, debugging and dry runs, CI, goldens, and MCP). |
| [FAQ](faq.md) | Short answers to common questions about installation, platforms, claims scope, exit `6`, invariants, unmapped error codes, ledger time, `cdx explain`, `cdx matrix`, `cdx mcp`, releases, and security reports. |
| [Troubleshooting](troubleshooting.md) | Action tables for exit codes, report and matrix reason codes, ledger error codes and `expect.fails` categories, common surprises, and installation messages. |

## Reference

| Page | Description |
|---|---|
| [Reference](reference/README.md) | Index of generated CLI, JSON Schema, MCP tool, and error catalog reference pages. |
| [cdx cheat sheet](reference/cheat-sheet.md) | Commands, key flags, exit codes and precedence, and a minimal scenario file with strict loader rules. |
| [Glossary](reference/glossary.md) | Canton, Daml, and `cdx` terms used across the documentation, each linked to where it is used. |
| [Scenario file format (version 1)](scenario-format.md) | Top-level keys, steps (`create`, `exercise`, `disclose`), assertions (`expect`, `invariants`), `args` values, strict loader rules, limits, and `schemas/scenario.v1.json`. |
| [cdx test exit codes and precedence](cdx-test-exit-codes.md) | Exit codes, precedence (`10 > 2 > 4 > 5 > 1 > 3 > 6 > 0`), check order, pre-boot dangling-reference checks, and step summary lines. |
| [cdx matrix reference](cdx-matrix.md) | Observed and derived cells, `*` disagreement flags, inconclusive cells, exit codes, and committed goldens. |
| [cdx new: scaffold a Daml project](cdx-new.md) | Options (`--template`, `--no-git`), name rules, template files, create-only writes, SDK pin, and exit codes. |
| [cdx dry-run](cdx-dry-run.md) | Prepare one command on a throwaway local sandbox without committing: scenario `--step` and ad-hoc forms, ledger-end checks, text/JSON output, and exit codes. |
| [cdx explain: explain a Canton or Daml ledger error](cdx-explain.md) | Three input forms (code, file, standard input), 256 KiB cap and current-directory confinement, known vs. unknown output, refused remote flags, and exit codes. |
| [cdx mcp: a read-only MCP server for AI agents](mcp.md) | The read-only MCP server: client setup, the five tools, the policy file, confinement, and the security model. |
| [Output paths (`--report` and `--junit`)](output-paths.md) | Atomic same-directory writes (mode 0600, fsync, rename) for report JSON and JUnit XML, and why the output directory must be trusted. |
| [Using dpm trace next to cdx: interop notes](dpm-trace-interop.md) | How `dpm trace` (`dpm-trace` v0.1.5) fits next to `cdx`, renamed flags (`--ledger-url`, `--token-file`), and witness explanations. |
| [cdx command-line reference](reference/cli.md) | Generated CLI reference: synopsis, commands, exit-code precedence, and per-command usage, flags, and verbatim help text. |
| [cdx JSON Schema reference](reference/schemas.md) | Generated reference for `schemas/` (policy, report, and scenario, format version 1) with property tables, types, and constraints. |
| [MCP tools reference](reference/mcp-tools.md) | Generated reference for the five read-only `cdx mcp` tools: titles, descriptions, annotations, and input schemas. |
| [cdx error catalog reference](reference/error-catalog.md) | Generated reference for every built-in error catalog entry: code, categories, summary, cause, remediation, links, and corpus cases. |

## Project & Contributing

| Page | Description |
|---|---|
| [Distribution and the module path](distribution.md) | Installing from the v0.4.0 release or GHCR container image, release archive layout (third-party license texts, CycloneDX SBOMs, `SHA256SUMS`), verification, and the Go module path. |
| [Roadmap](roadmap.md) | Planned work by theme (Now, Next, and Later), with no fixed dates: adoption and supply-chain features, multi-participant scenarios, and ARM architecture support. |
| [How to add a corpus case](how-to/corpus-cases.md) | Directory layout, `daml.yaml`, model, Daml Script test, case README, scenario file, and golden for a new conformance corpus case. |
| [How to build release files with the release workflow](how-to/release-workflow.md) | Manual build-only release workflow that builds archives, CycloneDX SBOMs, and `SHA256SUMS` as a 7-day workflow artifact without publishing. |
| [CI and process hardening tools](ci-process-hardening.md) | Operator guide to `./ci.sh` checks: reap self-test, `runner_id 0` triage, govulncheck staleness, `ci-handoff`, credential preflight, scaffold check, dry-run check, and example check. |
| [The error catalog](error-catalog.md) | Curated catalog of 10 Canton and Daml error codes behind `cdx explain`, strict loader limits, lookup library, and how to add an entry. |
| [Upstream watch](upstream-watch.md) | Watch list of pinned toolchain versions versus upstream releases for maintainers preparing a pin review. |

## Examples

| Page | Description |
|---|---|
| [Examples](../examples/README.md) | Index of runnable Daml example projects demonstrating `cdx`. |
| [vault-starter-privacy](../examples/vault-starter-privacy/README.md) | Small multi-party vault model with two privacy invariants, a mutation twin that proves invariant 2 can fail, and a divulgence scenario. |
