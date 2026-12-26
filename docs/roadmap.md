# Roadmap

**Who this is for / You will need.** Teams evaluating `canton-dx` who want to see what is being worked on next and where the project is heading. You need nothing installed to read this page.

This roadmap is organized by theme (`Now`, `Next`, and `Later`) rather than by fixed dates. Priorities change based on feedback from Daml and Canton developers who run `cdx` on real repositories. For what a `cdx` result does and does not show today, see [What `cdx` does not claim](what-cdx-does-not-claim.md).

## Now (`v0.2.x`: polish, verification, and first adopters)

- **Docs accuracy and release-state alignment (`v0.2.1`):** Resolve documentation contradictions (step summary rules, exit codes, `expect.fails` mapping tables, and links to the published `v0.2.0` GHCR image digests) and tighten the onboarding guides.
- **CI and container hardening:** Add automated container smoke testing to CI, and harden the reproducibility of the container build.
- **Early-adopter feedback:** Validate `cdx` against 3 to 5 external Daml and Canton repositories to settle the scenario schema and the exit-code contract before beta.

## Next (`v0.3.x`: zero-friction adoption and supply-chain trust)

- **Drop-in GitHub Action:** A first-party GitHub Action backed by the GHCR container image, so teams can add Daml privacy checks to CI in a few lines of YAML instead of maintaining custom install scripts.
- **Scenario scaffolding from a `.dar`:** A planned cdx init command that generates a starter scenario file and party skeleton from an existing `.dar`, so teams can get a first green privacy run on an existing repository in under a minute.
- **GitHub SARIF output and PR annotations:** Emit SARIF alongside JUnit XML and normalized JSON, so privacy regressions show up inline on pull requests and in GitHub code scanning.
- **Signed releases, verified macOS, and a Homebrew tap:** Add Sigstore (`cosign`) signing for release archives and `SHA256SUMS` (matching the GHCR build provenance), verify the `darwin/arm64` binaries on Apple Silicon hardware, and publish a Homebrew tap for one-command macOS installs.

## Later (`v0.4+`: production Canton topologies)

- **Multi-participant and multi-domain privacy scenarios:** Extend `cdx` beyond single-sandbox topologies to test cross-participant visibility, multi-domain workflows, and realistic production privacy boundaries.
- **Broader Daml semantic verification:** Expand the conformance corpus and the evaluator beyond the cases verified today to cover interfaces (C-06), contract-key lookups (C-07), and rollbacks (C-08).

## ARM architecture support

| Target | Today (`v0.2.0`) | Planned | Key prerequisites |
| --- | --- | --- | --- |
| **macOS Apple Silicon (`darwin/arm64`)** | A release binary is cross-compiled from Linux. It is built and its contents are checked, but CI does not run it, and it has not yet been verified end to end on real Apple Silicon hardware. | **Next:** Full live verification on Apple Silicon, plus a Homebrew tap. | A real `darwin/arm64` CI runner, or hardware verification of `dpm`, JDK 21, and the sandbox. |
| **Linux ARM64 (`linux/arm64`) binaries** | Not built. On `linux/arm64`, `cdx mcp` refuses to start (`cdx mcp: unsupported platform`, exit `2`). | **Next / Later:** Native `linux/arm64` release archives, plus seccomp BPF confinement (`AUDIT_ARCH_AARCH64`) for `cdx mcp`. | A dedicated `linux/arm64` seccomp syscall filter and test suite, and reproducible verification of the archives. |
| **GHCR container (`linux/arm64` and multi-arch)** | Linux x86-64 (`linux/amd64`) only. | **Next / Later:** A multi-arch GHCR manifest covering `linux/amd64` and `linux/arm64`. | Upstream Digital Asset `dpm` and Daml SDK 3.7.4 ARM64 artifacts that are available and can be pinned by digest, plus a Temurin JDK 21 ARM64 base image pinned by digest. |

> **No unverified claims:** `linux/arm64` container support depends on upstream Daml SDK and `dpm` ARM64 artifacts that can be verified by digest under the same supply-chain rules as `linux/amd64`. We will not ship an unpinned or emulation-only ARM64 image.

See [Distribution and the module path](distribution.md) for the release archives and the container image as they are published today, and [Installation](installation.md#platform-compatibility) for the platforms each command supports.
