# Roadmap

**Who this is for / You will need.** Teams evaluating `canton-dx` who want to see what is being worked on next and where the project is heading. You need nothing installed to read this page.

This roadmap is organized by theme (`Now`, `Next`, and `Later`) rather than by fixed dates. Priorities change based on feedback from Daml and Canton developers who run `cdx` on real repositories. For what a `cdx` result does and does not show today, see [What `cdx` does not claim](what-cdx-does-not-claim.md).

## Now (`v0.3.0`: zero-friction scaffolding, SARIF, GitHub Action, and aligned rejections)

- **Scenario scaffolding from a `.dar` (shipped in `v0.3.0`):** `cdx init` inspects a compiled `.dar` defensively and writes a starter privacy scenario and party skeleton without overwriting existing files; templates with record, enum, variant, or ContractId fields are skipped. After `v0.3.0`, `cdx init` also fills record, enum, and variant fields with starter values, and fills a ContractId field with a reference to a contract of its target template created by an earlier step that it adds to the scenario; templates whose fields still cannot be filled are skipped with the reason.
- **GitHub SARIF 2.1.0 output and PR annotations (shipped in `v0.3.0`):** `cdx test --sarif PATH` and `--github-annotations` emit SARIF 2.1.0 for GitHub code scanning and escaped inline pull-request annotations alongside JUnit XML and normalized JSON.
- **Aligned `expect.fails` mapping and sandbox log isolation (shipped in `v0.3.0`):** `LOCAL_VERDICT_LOCKED_CONTRACTS` maps to `contention`, `CONTRACT_NOT_ACTIVE` aligns with `cdx explain` (`interpretation`), and sandbox runs isolate Canton's rolling log file per run.
- **Drop-in GitHub Action (shipped in `v0.3.0`):** Use the composite GitHub Action in `spinnaker-wind/canton-dx` to run `cdx test` on GitHub-hosted `ubuntu-24.04` runners. The `v0.3.0` Action pulls `ghcr.io/spinnaker-wind/canton-dx:v0.3.0` by default and runs the container as the non-root runner user. It writes JSON, JUnit, and SARIF 2.1.0 reports owned by that user and emits pull-request annotations; pin the image by digest for reproducible runs. See [How to use the `cdx` GitHub Action](how-to/github-action.md).

## Next (`v0.3.x`: drop-in CI and supply-chain trust)

- **Container build reproducibility:** Harden the reproducibility of the container build.
- **Signed releases, verified macOS, and a Homebrew tap:** Add Sigstore (`cosign`) signing for release archives and `SHA256SUMS` (matching the GHCR build provenance), verify the `darwin/arm64` binaries on Apple Silicon hardware, and publish a Homebrew tap for one-command macOS installs.

## Later (`v0.4+`: production Canton topologies)

- **Multi-participant and multi-domain privacy scenarios:** A first local multi-participant slice (2 to 4 local Canton participants connected to one local synchronizer, Tier `T3`) is implemented in source for release after `v0.3.0`; multi-domain workflows, multi-hosted parties, cross-participant co-signing, and remote clusters remain planned.
- **Broader Daml semantic verification:** Expand the conformance corpus and the evaluator beyond the cases verified today to cover interfaces (C-06), contract-key lookups (C-07), and rollbacks (C-08). After `v0.3.0`, an `exercise` step can name an interface directly with the optional `interface` key, so a scenario can exercise an interface choice without a wrapper template choice; visibility verdicts for interface exercises remain inconclusive (`UNVERIFIED-SEMANTICS:C-06`). After `v0.3.0`, non-effectful rollbacks (C-08), where a `try` block fetches a contract or looks one up by key, throws, and is caught, are decided on committed nodes only: nodes inside such a rollback no longer count toward the ledger-model view, so these rollback verdicts are no longer inconclusive (`UNVERIFIED-SEMANTICS:C-08`), and a `visible` assertion can now fail where it used to be inconclusive. The Canton ledger rejects rolled-back creates (`DAML_EFFECTFUL_ROLLBACK_ERROR`); `cdx` reports such a step as failed with its `<step>.fails` assertion inconclusive and exits `6`, so `cdx` gives no verdict on rolled-back creates. Interfaces (C-06) and contract-key lookups (C-07) on committed nodes stay inconclusive. After `v0.3.0`, C-07 applies to committed `Fetch` and `Exercise` nodes resolved by key (`fetchByKey`, `exerciseByKey`) as well as to `query_by_key` nodes. In the single-participant live example `examples/contract-key-flags`, Carol's `not_visible` assertions on the keyed template are inconclusive for both by-key operations, and the run exits `6`; this inconclusive result is not a pass, and it becomes a failure (`OBSERVED-PRESENT`, exit `1`) when Carol reads an event of that template.

## ARM architecture support

| Target | Today (`v0.3.0`) | Planned | Key prerequisites |
| --- | --- | --- | --- |
| **macOS Apple Silicon (`darwin/arm64`)** | A release binary is cross-compiled from Linux. It is built and its contents are checked, but CI does not run it, and it has not yet been verified end to end on real Apple Silicon hardware. | **Next:** Full live verification on Apple Silicon, plus a Homebrew tap. | A real `darwin/arm64` CI runner, or hardware verification of `dpm`, JDK 21, and the sandbox. |
| **Linux ARM64 (`linux/arm64`) binaries** | Not published. The `v0.3.0` release has no `linux/arm64` archive. | **Next:** `linux/arm64` release archives (`cdx_<version>_linux_arm64.tar.gz`, with a matching CycloneDX SBOM and a `SHA256SUMS` entry) and `cdx mcp` seccomp-BPF confinement (`AUDIT_ARCH_AARCH64`) are implemented in source and verified in CI, and are planned for the next release after `v0.3.0`. They are not published yet. | Publishing the next release after `v0.3.0`. |
| **GHCR container (`linux/arm64` and multi-arch)** | Linux x86-64 (`linux/amd64`) only. | **Next / Later:** A multi-arch GHCR manifest covering `linux/amd64` and `linux/arm64`. | Upstream Digital Asset `dpm` and Daml SDK 3.7.4 ARM64 artifacts that are available and can be pinned by digest, plus a Temurin JDK 21 ARM64 base image pinned by digest. |

> **No unverified claims:** `linux/arm64` container support depends on upstream Daml SDK and `dpm` ARM64 artifacts that can be verified by digest under the same supply-chain rules as `linux/amd64`. We will not ship an unpinned or emulation-only ARM64 image.

See [Distribution and the module path](distribution.md) for the release archives and the container image as they are published today, and [Installation](installation.md#platform-compatibility) for the platforms each command supports.
