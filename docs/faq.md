# FAQ

Short answers to common questions about `canton-dx` and the `cdx` command, each with a link to the page that explains it in full. You need nothing installed to read this page.

## How do I install `cdx`?

Follow the [Installation guide](installation.md#install-from-the-v040-release) to download the prebuilt `v0.4.0` release binary (no Go required), or build from source if you prefer. For `cdx test`, `cdx matrix`, and `cdx dry-run`, also install the pinned JDK 21, `dpm` 1.1.3, and Daml SDK 3.7.4 on Linux x86-64 or Linux ARM64. The [Quickstart](quickstart.md) then walks you through your first scenario.

To check a release archive, compare it with `SHA256SUMS`, as [Verifying release archives](distribution.md#verifying-release-archives) describes.

## Can I install `cdx` with `go install`?

No. `go install github.com/spinnaker-wind/canton-dx/cmd/cdx@<version>` is not a supported install path. Download the prebuilt archive from the [v0.4.0 release](installation.md#install-from-the-v040-release) or build from source as the [Installation guide](installation.md) shows. See [The module path](distribution.md#the-module-path).

## Can I run `cdx` as `dpm cdx`?

Not in this release. The name `cdx` was chosen so that it can later work as a `dpm` plugin, invoked as `dpm cdx`, but that packaging is not available yet. Use the standalone `cdx` binary. See [About canton-dx](about.md).

## Does `cdx` run on macOS or Windows?

Running scenarios needs Linux x86-64 (`linux/amd64`) or Linux ARM64 (`linux/arm64`). CI on native `linux/arm64` runners runs the Go tests, a smoke test of the release binary, and live sandbox checks. `cdx test`, `cdx matrix`, and `cdx dry-run` start a local `dpm sandbox`, and the sandbox lifecycle is implemented for Linux only. On macOS Apple Silicon you can download the prebuilt `darwin_arm64` binary from the [v0.4.0 release](installation.md#install-from-the-v040-release) (or build from source) to run `cdx new`, `cdx init`, `cdx explain`, `cdx mcp`, and `cdx version`, but not the sandbox-backed commands; use a virtual machine running Linux x86-64 or Linux ARM64, or a Linux x86-64 container, for those. On Windows, use WSL 2 with a Linux x86-64 distribution. See [Platform compatibility](installation.md#platform-compatibility).

## What does a passing run prove?

A passing run shows that, for this scenario, this party set, this API query, and this read interval, the visibility and authorizer assertions held on a fresh local sandbox running the pinned Daml SDK. It is a regression test for the Daml model, not an audit. See [What `cdx` does not claim](what-cdx-does-not-claim.md).

## Is an inconclusive result a warning?

No. Inconclusive is a failure. A run whose only non-passing results are inconclusive exits `6`, and there is no option to downgrade it. In CI, treat exit `6` as a failure. See [`cdx test` exit codes and precedence](cdx-test-exit-codes.md) and [How to run `cdx` in CI](how-to/run-in-ci.md).

## Why did my run exit `6` when no step failed?

Exit `6` means nothing failed, but at least one assertion ended `inconclusive` because the evidence could not be trusted. Common causes are an `expect.fails` step whose ledger rejection code is not in `cdx`'s category map (see below), an incomplete party read, an observed/derived disagreement (`DERIVED-MISMATCH`), an unmapped or unavailable derived view, unverified Daml semantics (C-07; in `v0.4.0`, non-effectful rollbacks (C-08) no longer make an assertion inconclusive), a step that the ledger rejected with a code outside `cdx`'s category map, such as `DAML_EFFECTFUL_ROLLBACK_ERROR` when a `try`/`catch` rolls back a create, or a ledger end that could not be read.

Note that a scenario without `expect` blocks or `invariants` does **not** exit `6` when every step commits: every executed step automatically records a `<step>.fails` assertion, so the run exits `0`. (The empty-outcome-list exit `6` rule only applies to the internal evaluator API.) See [`cdx test` exit codes and precedence](cdx-test-exit-codes.md) and [Scenario file format](scenario-format.md#what-cdx-test-does-with-assertions-today).

## Why do all step lines say `pass` when the run exits `1`?

Step summary lines report only each step's execution status and its two built-in runner assertions (`<id>.fails` and `<id>.observe`). They do not include step `expect.*` assertions or top-level `invariants`. When an `expect` assertion or an invariant fails, every step line can still read `pass`. Read the exit code and the report, which names the failing assertion, for example `invariants[1].never`. See [The step summary lines](cdx-test-exit-codes.md#the-step-summary-lines) and [Tutorial 2: catch a privacy leak](tutorials/02-catch-a-privacy-leak.md).

## Can I say that a party never sees one owner's contracts of a template?

No. `invariants[].never` is scoped to a template across the whole scenario. It names one party and one template and is checked at every committed step, including contracts of that template that the party signed itself. It cannot be narrowed to one step or to one owner's contracts. Use `not_visible` on a step when you mean one step. See [Tutorial 1](tutorials/01-first-privacy-scenario.md).

## Why is my expected failure inconclusive?

A step with `expect.fails` is checked against a category, and `cdx` maps the ledger's rejection code to a category with a fixed table. On the pinned SDK, a failed `assertMsg`, a violated `ensure` clause, or a numeric overflow can arrive as `DAML_FAILURE`, and an archived contract can be rejected with `LOCAL_VERDICT_INACTIVE_CONTRACTS`. Neither code counts as a ledger rejection for `cdx`, so the report marks `<step>.fails` inconclusive and quotes the ledger answer, including `code=DAML_FAILURE` or `code=LOCAL_VERDICT_INACTIVE_CONTRACTS`, and marks the step's `<step>.expect.fails` inconclusive with `STEP-NOT-RUN`. The run exits `6`. Test those negative paths with Daml Script (`dpm test`), and use `expect.fails` for rejections whose code maps, such as `DAML_AUTHORIZATION_ERROR` (`authorization`) or `CONTRACT_NOT_FOUND` (`not_found`). See [Troubleshooting](troubleshooting.md#5-ledger-error-codes).

## Can a scenario advance ledger time?

No. Scenario files have no key for ledger time, so a scenario cannot make a time period elapse, for example to trigger interest accrual. Test time-dependent behavior with Daml Script, where `passTime` advances time, and keep the scenario focused on visibility and authorization.

## Does `cdx explain` explain a failed privacy assertion?

No. `cdx explain` explains Canton and Daml ledger error codes from the built-in catalog. A failed `visible`, `not_visible`, or `never` assertion carries a `cdx` reason code, such as `OBSERVED-PRESENT`, which you read in the report. See [Troubleshooting](troubleshooting.md) and [Tutorial 3: debug a failing run](tutorials/03-debug-a-failing-run.md).

`cdx explain` stays an offline catalog of Canton and Daml ledger error codes. It does not replay a transaction or show the values inside it. For witness explanations, use the separate `dpm trace` plugin; see [Using `dpm trace` next to `cdx`](dpm-trace-interop.md). A value-level transaction debugger, `dpm debug`, is proposed in [Canton Dev Fund proposal 1387](https://github.com/canton-foundation/canton-dev-fund/pull/1387). It is not part of the pinned `dpm` 1.1.3 toolchain, and `cdx` does not include a value-level debugger.

## Does `cdx matrix` check my assertions?

No. `cdx matrix` shows who saw what, one table per step, but it does not evaluate `expect` blocks or invariants. Its exit code says whether the views are decided and agree, not whether the assertions passed. Use `cdx test` for assertions. See [`cdx matrix` reference](cdx-matrix.md).

## Why does `cdx new --no-git` do nothing different?

`--no-git` is accepted and ignored, because `cdx new` never runs git. See [`cdx new`](cdx-new.md).

## Can an AI agent change files or run commands through `cdx mcp`?

No. `cdx mcp` is a read-only server. It offers five tools and has no tool that writes a file, runs a program, or connects to a network, and the agent never gets a path outside the workspace. You run `cdx test --report` yourself, and the agent can then inspect the report with `cdx_inspect_step`, check a scenario file with `cdx_validate_scenario`, or look up an error code with `cdx_explain_error`. See [How to connect an MCP client](how-to/mcp-client.md).

## Are the release archives signed?

No. The release files are not signed, and there is no signature to check. You can check the checksums and the SBOMs; see [Verifying release archives](distribution.md#verifying-release-archives).

## How do I report a security problem?

Report it privately through GitHub Security Advisories, using GitHub's private vulnerability reporting. Do not open an issue, pull request, discussion, or other shared thread for a security vulnerability. See [Security policy](../SECURITY.md).

## Where to go next

- **A command failed?** [Troubleshooting](troubleshooting.md) starts from the exit code.
- **Looking for a command?** See the [cheat sheet](reference/cheat-sheet.md).
- **Looking for a recipe?** Browse the [Cookbook](cookbook.md).
- **New here?** Take the [two-minute tour](tour.md), then [install and run your first scenario](quickstart.md).
