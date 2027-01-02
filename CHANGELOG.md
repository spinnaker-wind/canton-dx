# Changelog

All notable changes to this project are recorded in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- **Live multi-participant checks for contract keys, interfaces, and rollbacks:** The [multi-participant example](examples/multi-participant-privacy/README.md#contract-keys-interfaces-and-rollbacks) adds a three-participant scenario and a planted failing twin. CI on `linux/amd64` and `linux/arm64` runs `fetchByKey`, `exerciseByKey`, positive and negative `lookupByKey`, direct nonconsuming, delegated, and consuming interface exercises, and a non-effectful rolled-back `fetchByKey` across those participants, and checks that the twin fails with the expected assertion reasons.

- **`cdx init --template Module:Template`:** `cdx init --template Module:Template DAR` writes a starter privacy scenario for the named template in the DAR's main package. The name is exact and case-sensitive. Without `--template`, `cdx init` chooses a template as before, and that output stays byte-identical. An unknown template, a malformed name, or a template whose fields `cdx init` cannot fill exits with code 4 and writes no file. Existing output files are still not overwritten. The scenario schema is unchanged.

### Changed

- The native `linux/arm64` CI job now also checks the SDK and dpm pins reported by the published release binary, retries downloads briefly when a newly published release does not yet have its files, and fences the binary's output.
- The `init-structured-check` CI check now removes its temporary directory when it exits unexpectedly, detects a symbolic link written for an unknown template, and checks the unknown-template error message.
- The native `linux/arm64` CI job now downloads the latest published `linux/arm64` release archive, verifies its checksum, and runs `cdx version`. The [release workflow guide](docs/how-to/release-workflow.md#canonical-release-path) records the canonical release path.
- When the `init-structured-check` CI check fails and its two reports differ, it now prints both reports.

## [0.4.0] - 2027-01-02

### Added

- **Container vulnerability scan in CI:** The `container-scan` workflow scans the `linux/amd64` candidate image and `go.mod` on pull requests and on pushes to `main`. It fails on HIGH or CRITICAL findings in `cdx` or its Go modules and discloses Debian and upstream findings. See [Container vulnerability scan in CI](docs/how-to/run-in-a-container.md#container-vulnerability-scan-in-ci).

- **Multi-participant privacy scenarios (first slice):** Scenarios can now declare an optional top-level `participants` list (2 to 4 local Canton participants partitioning `parties`, with single-participant `actAs` per step). `cdx test` boots distinct local Canton participants (`sandbox`, `sandbox_p1`..`sandbox_p3`) connected to one local synchronizer inside a single `dpm sandbox` JVM with disjoint loopback ports, uploads DARs to every participant, allocates each party on its assigned participant, waits for party topology convergence, reads per-party views from each party's hosting participant, and writes Tier `T3` reports (`meta.backend: "sandbox-multi-participant"`). Single-participant scenarios and golden reports remain byte-identical.
- **Direct interface exercises:** An `exercise` step can now carry an optional `interface` key naming the interface whose choice it exercises, written like a template reference (`Module:Interface` or `#package-name:Module:Interface`). The identifier is sent as the `templateId` of the JSON Ledger API v2 `ExerciseCommand`, which is how that API exercises a choice on an interface. The identifier is checked with the same grammar as a template reference, and a malformed value is refused with an error that names the step. Steps without `interface`, and their reports, stay byte-identical. Ledger error bodies stay redacted in reports and logs, and interface exercises were inconclusive (`UNVERIFIED-SEMANTICS:C-06`) until the interface verdict change below.
- **`cdx init` starter scenarios for structured fields:** `cdx init` now fills record, enum, and variant fields, including variants with a record payload, with starter values: a record becomes a mapping of its fields, an enum becomes its first constructor, and a variant becomes its first constructor with its payload. A ContractId field refers to a contract of its target template created by an earlier step, which `cdx init` adds before the chosen template's step, when the target template is in the DAR's main package and can itself be scaffolded. Templates are still skipped, and named on stderr, when a field cannot be filled: a directly recursive type, nesting deeper than 8 levels, a type from an imported package, a type synonym, or a ContractId whose target is not a scaffoldable template in the main package or forms a cycle; the skipped-template comment names the reason. The chosen template is the scaffoldable one with the fewest top-level Party fields, preferring a template that could already be scaffolded on a tie. Output for a DAR whose chosen template and skipped templates are unchanged stays byte-identical.

- **`linux/arm64` release archives:** The release dry-run and the build-only release workflow now also build `cdx_<version>_linux_arm64.tar.gz` and its CycloneDX SBOM, list both in `SHA256SUMS`, and check them for reproducibility and the pinned Go version. The `v0.3.0` release did not publish a `linux/arm64` archive; `v0.4.0` includes it.
- **`cdx mcp` seccomp confinement on `linux/arm64`:** `cdx mcp` now installs a deny-by-default `AUDIT_ARCH_AARCH64` seccomp-BPF filter on `linux/arm64` with the same confinement guarantees as `linux/amd64` (38 allowed syscalls; `arch_prctl` is absent on AArch64; `clone3` returns `ENOSYS`; default `SECCOMP_RET_KILL_PROCESS`), verified by an independent BPF oracle, committed golden listing, kernel-run denied/write-class/positive tests, and the full process-level MCP security suite on native `ubuntu-24.04-arm` runners. It ships with the `linux/arm64` release archives in `v0.4.0`.
- **`linux/arm64` CI:** A CI job on GitHub-hosted `ubuntu-24.04-arm` runners runs the Go tests and a smoke test of the `linux/arm64` `cdx` binary, and runs the live Daml SDK and sandbox checks with the pinned `linux/arm64` toolchain downloads.

### Changed

- **Interface exercise (C-06) visibility verdicts decided by the ordinary exercise rules (behavior change):** An interface exercise and its subtree are no longer marked `UNVERIFIED-SEMANTICS:C-06`. The prepared node records signatories, stakeholders, acting parties, choice observers and whether the exercise is consuming, and Canton computes an exercise's informees from those fields without regard to the interface. A root interface exercise's authorizers are its acting parties, as for a template exercise. The `interface-exercise-check` live check runs `examples/interface-exercise/c06.scenario.yaml`, which expects exit `0` and passing visibility assertions for a non-consuming interface choice, a consuming interface choice, a delegated non-consuming interface choice whose actor is not a signatory, a create under a non-consuming interface choice, an interface choice reached from a template choice, and fetches of an interface contract id. A fetch of an interface contract id was already an ordinary fetch. An interface exercise that is also an undecided contract-key node stays inconclusive (`UNVERIFIED-SEMANTICS:C-07`).

- **A provable fetch-witness `not_visible` now fails (behavior change, stricter):** When the prepared transaction tree proves that a party witnesses a committed fetch, by contract id or by key, a `not_visible` assertion or a `never` invariant by that party on the fetched template fails with the new reason `MODEL-PROVEN-PRESENT` (exit `1`) if the party's complete read holds no event of the template. The witnesses are those of the tree: the fetched contract's signatories, the fetch's acting parties, and parties that witness the fetch through an ancestor. The reason does not say that the party's read held an event, because `LEDGER_EFFECTS` carries no fetch event. A `cdx matrix` cell for that party is inconclusive `MODEL-PROVEN-PRESENT`, not `not visible`. Where the tree proof is incomplete, the claim stays inconclusive `DERIVED-MISMATCH`, or keeps the open `UNVERIFIED-SEMANTICS` reason when C-05, C-06, or C-07 applies first. An incomplete carried fetch affects only the parties it cannot decide. When the fetch's only outstanding reason is that its template cannot be matched, or every recorded reason is a verified case (C-05), and its witness list was read, a party that list does not name is not made inconclusive by that fetch. A missing or empty witness list, a C-07 fetch, or an incomplete fetch with another unverified or unknown reason still leaves every party on the template inconclusive, without relying on an earlier check. `OBSERVED-PRESENT` is still reported first when the party read an event it must not see. Contract observers of the fetched contract, non-stakeholders, rolled-back fetches, and `visible` assertions are unchanged. The `contract-keys-check` live check expects `keys-fetch-informee.scenario.yaml` to exit `1`.
- **A committed fetch no longer supports an absence pass for a party that witnesses it (behavior change, more cautious):** Fetch nodes are not compared with observations, because `LEDGER_EFFECTS` carries no fetch events. Before, a `not_visible` assertion, a `never` invariant, or a `cdx matrix` cell on a fetched template could pass for a signatory or acting party of a committed fetch, by contract id or by key, when that party read no event of the template. Such a claim was then inconclusive `DERIVED-MISMATCH` (exit `6`); a later change makes a tree-proven fetch witness fail `MODEL-PROVEN-PRESENT`, because the ledger model informs that party of the fetch. Parties that witness the fetch through an ancestor are treated the same way. Contract observers of the fetched contract, which a fetch does not inform, and non-stakeholders are unaffected, fetches inside a non-effectful rollback have no effect, and `visible` assertions and agreement diagnostics are unchanged. In multi-participant scenarios, an unchanged ledger end on a non-submitting participant is no longer treated as a complete empty read when the prepared transaction holds an undecided contract-key node (C-07); the read stays inconclusive instead. The `contract-keys-check` live check adds `keys-fetch-informee.scenario.yaml` on `linux/amd64` and `linux/arm64`.
- **Rollback (C-08) verdicts decided on committed nodes only, for non-effectful rollbacks (behavior change):** A node inside a rollback is not a committed effect, and the prepared transaction marks it as such. Nodes inside a non-effectful rollback (a `try` block that fetches a contract or looks one up by key, throws, and is caught) no longer count toward the ledger-model view of a template: they do not make a party a witness, and they no longer add `UNVERIFIED-SEMANTICS:C-08` or the `UNVERIFIED-SEMANTICS:C-07` of a rolled-back lookup. `visible`, `not_visible`, `never`, and `cdx matrix` cells on a template with such rolled-back nodes are now decided by the usual rules on the committed nodes and the events each party read. A `visible` assertion can now fail (`OBSERVED-ABSENT`) where it used to be inconclusive, when the party was read completely, saw no event of the template, and witnesses the template only through rolled-back nodes. A party that read an event it must not see still fails (`OBSERVED-PRESENT`), and an absence still needs a complete read, a confirmed commit, and agreement with the ledger model. The Canton ledger rejects a transaction whose rollback undoes a create (`DAML_EFFECTFUL_ROLLBACK_ERROR`). `cdx` marks that step as failed, records its `<step>.fails` assertion as `inconclusive` with the ledger error as the reason, records the step's other assertions as `inconclusive` (`STEP-NOT-RUN`), and exits `6`, so it gives no verdict on rolled-back creates. Key lookups (C-07) on committed nodes stay inconclusive unless they are one of the decided contract-key cases. Scenarios whose steps contain no rollback keep byte-identical reports.
- **Contract-key (C-07) visibility verdicts first slice:** Committed `fetchByKey` and `exerciseByKey` nodes now receive decided visibility verdicts using the ledger-model witness and informee rules when the prepared node carries non-empty key maintainers that are a subset of the contract's signatories. Committed exhaustive negative `lookupByKey` (`QueryByKey` with `exhaustive: true` and empty result) is decided with key maintainers as the sole informees. Positive `QueryByKey` lookups, including a positive lookup whose prepared node is not exhaustive, are decided with the key's maintainers as the informees. A non-exhaustive `QueryByKey` with an empty result, and any keyed `Fetch` or `Exercise` with missing maintainers or a maintainer outside signatories (even when `by_key` is unset), remain inconclusive `UNVERIFIED-SEMANTICS:C-07` (exit `6`). The decoder also fails closed when a `GlobalKeyWithMaintainers` message arrives without maintainers, and multi-participant witness host resolution fails closed on an empty witness set. The `contract-keys-check` live check verifies the decided cases (exit `0`), the positive lookups in `keys-inconclusive.scenario.yaml` (exit `0`), and the planted failing twin (exit `1`, `OBSERVED-PRESENT`) on `linux/amd64` and `linux/arm64`; see [the scenario format](docs/scenario-format.md).
- **Contract-key (C-07) detection covers Fetch and Exercise by key:** The prepared-transaction decoder now keeps the `by_key` flag of `Fetch` and `Exercise` nodes, so a committed fetch by key (`fetchByKey`) or exercise by key (`exerciseByKey`) is marked as a contract-key lookup (C-07), like a `query_by_key` node. Before, only `query_by_key` nodes were marked. Such nodes receive the contract-key visibility verdicts described in the preceding entry, and remain inconclusive `UNVERIFIED-SEMANTICS:C-07` (which is not a pass) when they do not meet the conditions for a decided verdict. `not_visible` and `never` still fail (`OBSERVED-PRESENT`) when the party read an event it must not see. A fetch by key inside a non-effectful rollback adds no C-07. Previously reported `CDX-W-DERIVED-MISMATCH` diagnostics for these fetches and exercises are kept, and `cdx matrix` adds a row for a template fetched by key without adding witnesses. The new `contract-keys-check` live check runs these cases and a failing twin on `linux/amd64` and `linux/arm64`; see [the scenario format](docs/scenario-format.md). The `internal/confine` BPF golden comparison now allows only the Go patch number in its header to differ; every instruction is still compared exactly.

- **Container image digest:** The `v0.4.0` `linux/amd64` container image has a different digest from the image published for `v0.3.0`. Since `v0.3.0`, the Dockerfile and the build process have changed. The build exports the image with rewritten timestamps and removes build logs and the linker cache that recorded the build time ([#57](https://github.com/spinnaker-wind/canton-dx/pull/57)). It sets files copied from the build context to the commit time in a separate Dockerfile stage, which was later renamed to `ctx-normalize` ([#63](https://github.com/spinnaker-wind/canton-dx/pull/63), [#76](https://github.com/spinnaker-wind/canton-dx/pull/76)). The publishing workflow pins BuildKit. The Dockerfile now sets the `cdx` account's password-change day in `/etc/shadow` (and in `/etc/shadow-`, if present) to 0, so that value no longer depends on the build date. As in `v0.3.0`, the image also embeds its source commit in the `org.opencontainers.image.revision` label, its version in `org.opencontainers.image.version`, and the source commit time in `org.opencontainers.image.created`, and `v0.4.0` is built from a later commit with version `0.4.0`, so the values of all three labels differ from `v0.3.0`. These changes account for the digest difference; this entry does not claim any other change to the image contents. Reproducibility of the `linux/arm64` container image remains on the roadmap and is not checked.

### Fixed

- **Keyed prepared transactions decode under hashing scheme V3:** Canton 3.7.4 refuses to prepare a command that uses contract keys under hashing scheme V2, and labels the V3 prepared transaction with version `"2"`. `cdx` now requests V2 first and retries once under V3 only when the participant returns HTTP 400 `FAILED_TO_PREPARE_TRANSACTION` and the cause mentions the hashing scheme. Other prepare errors are returned unchanged, without a second request. The prepared hash is still not recomputed locally.
- **Empty and whitespace-only key maintainers are rejected:** The decoder previously accepted a contract key whose maintainer list contained an empty party name, and a whitespace-only maintainer could make an exhaustive key lookup pass an absence claim. The decoder now rejects a `Create`, `Fetch`, `Exercise` or `QueryByKey` whose key maintainer list contains an empty or whitespace-only party name, so preparation reports the transaction as unavailable and the affected claims stay inconclusive (`DERIVED-UNAVAILABLE`).
- **Daml-LF party grammar on every party field:** The decoder applies the Canton 3.7.4 Daml-LF party grammar (non-empty US-ASCII, at most 255 characters, letters, digits, colon, minus, underscore and space) to signatories, stakeholders, acting parties, choice observers, key maintainers and submitter `act_as`. Derivation applies the same grammar to every party list, and the observer treats a malformed witness party as a wrong-party read.
- **Bounded `cdx init` decoding of shared interned types:** The structured decoder resolved an interned type again on every reference, so a small synthetic DAR with a wide fan-out of shared interned types could exhaust memory. Each interned type is now resolved once and shared, and a node budget stops decoding if the visited type nodes exceed the limit. The depth and recursion refusals are unchanged, and templates whose fields cannot be filled are still skipped.
- **Multi-participant unchanged ledger end:** A non-submitting participant whose ledger end does not advance counts as a complete read with no events only when the prepared transaction's witness set names no party hosted on that participant. If that participant hosts a witness, or the witness set is unknown, the unchanged end stays inconclusive.
- **CI report checks reject malformed reports without a traceback:** The report checks in `ci.sh` reject a structurally malformed report, a report missing `assertions` or `steps`, and assertion or step ids that are not strings or are empty or whitespace-only, with one error line and exit `1`, instead of printing a Python traceback. A `cdx` report always writes `assertions` and `steps`, so valid reports are unchanged. These checks are repository CI checks, not a `cdx` command.

### Container security

- Container vulnerability scan: The v0.4.0 linux/amd64 container image was scanned on 2027-01-02 (UTC) with Trivy v0.77.0 in GitHub CI (workflow run https://github.com/spinnaker-wind/canton-dx/actions/runs/53315377556). The scan was of commit bcf55e1d8b7bf4d7e27ac172eaaecae77120372b. The scanned image config digest is sha256:790928c98c5be93d1eccbe39e474ac4b6f98a841497ebc1b3c2350a1ef860d96. The scan reported 2 CRITICAL, 108 HIGH, 288 MEDIUM, 205 LOW, and 24 UNKNOWN findings. In the cdx binary, it found 0 CRITICAL and 0 HIGH findings. Debian 12 packages have 2 CRITICAL and 103 HIGH findings; the bundled dpm 1.1.3 has 0 CRITICAL and 5 HIGH findings. 105 of the HIGH and CRITICAL findings have no reported fix. For dpm package golang.org/x/net, fixes are reported in 0.64.0 for CVE-2026-97044; these remain unfixed in this image and are disclosed here. For dpm package stdlib, fixes are reported in 1.26.12, 1.27.5 for CVE-2026-97044, CVE-2026-97048, CVE-2026-97049, CVE-2026-97053; these remain unfixed in this image and are disclosed here. The CRITICAL findings are CVE-2025-7458 in libsqlite3-0, CVE-2023-45853 in zlib1g. These findings will be re-evaluated when upstream releases a newer dpm that includes the fixes, when Debian publishes a fix, or if the base image changes. See [Known container CVEs (v0.4.0)](docs/how-to/run-in-a-container.md#known-container-cves-v040).

## [0.3.0] - 2026-12-31

### Added

- **`cdx init` from a `.dar`:** Inspect a compiled Daml archive (`.dar`) defensively (size, ZIP entry-count, path-traversal, module, interface, expanded-name, and identifier allowlist checks) and scaffold a starter `version: 1` privacy scenario YAML with party skeletons, `visible`/`not_visible` assertions, and a `never` invariant without overwriting existing files (`O_EXCL`, mode `0644`, like `cdx new`). It reads only the DAR's main package and scaffolds one template whose fields are Party, Text, Int, Bool, Numeric, Date, Time, Unit, Optional, or List, filled with starter values. Templates with record, enum, variant, or ContractId fields are skipped and named on stderr. If every template is skipped, `cdx init` writes nothing and exits 4. It refuses (exit 4) an output path that contains a `..` segment and a relative output path that passes through a symbolic-link directory below the working directory; for an absolute output path it does not check parent directories, so paths under `/tmp` and `/var` on macOS work. It never overwrites an existing destination. It also omits a package version that is not a short alphanumeric version string. It does not read `ensure` clauses, signatory expressions, or interface choices, so a starter scenario can still fail `cdx test` and should be reviewed.
- **SARIF 2.1.0 output and GitHub PR annotations:** `cdx test --sarif PATH` writes deterministic SARIF 2.1.0 JSON for GitHub code scanning (mode `0600`, `safeio` atomic write, same path-collision rules as `--report` and `--junit`), and `cdx test --github-annotations` emits escaped `::error` / `::warning` workflow commands on stderr without changing exit codes or report bytes. A `--golden` mismatch is reported as a SARIF error result and an `::error` annotation (rule `cdx/GOLDEN-MISMATCH`); the exit code stays authoritative. SARIF artifact URIs percent-encode each path segment, while annotation file paths are not percent-encoded. Results point at the scenario line of the named step, `expect` entry, or invariant when it can be found, and otherwise at line 1. Line lookup uses the scenario text loaded at the start of the run and matches complete template names.
- **Drop-in GitHub Action:** Use the composite GitHub Action in `spinnaker-wind/canton-dx` to run `cdx test` on GitHub-hosted `ubuntu-24.04` runners. The `v0.3.0` Action pulls `ghcr.io/spinnaker-wind/canton-dx:v0.3.0` by default and runs the container as the non-root runner user. It writes JSON, JUnit, and SARIF 2.1.0 reports owned by that user and emits pull-request annotations; pin the image by digest for reproducible runs. See [How to use the `cdx` GitHub Action](docs/how-to/github-action.md).

### Changed

- **Aligned `expect.fails` rejection mapping (behavior change):** `LOCAL_VERDICT_LOCKED_CONTRACTS` (HTTP 400/409) is now accepted as a ledger rejection and mapped to `contention`, and `CONTRACT_NOT_ACTIVE` moved from `not_found` to `interpretation` to match `cdx explain`. Existing scenarios with `expect.fails: not_found` for `CONTRACT_NOT_ACTIVE` will now fail and should update to `expect.fails: interpretation`.
- **Isolated sandbox Canton logs:** `sandbox.Start` now passes `dpm sandbox --log-file-name` inside each per-sandbox temporary directory so Canton's rolling logback appender never collides across consecutive runs or UTC midnight rollovers; Canton logs no longer accumulate in the project's `log/canton.log`.
- **Documentation:** Updated installation, quickstart, container, CI, distribution, and scenario-format guides for `v0.3.0`; documented `canton-dx-sdk-setup --verify-only` HTTPS network requirements and direct interface-choice limitations on `exercise` steps.

### Known limitations

- **Container vulnerability scan:** The v0.3.0 linux/amd64 container image was scanned on 2026-12-31 (UTC) with Trivy v0.77.0. The scan reported 2 CRITICAL, 108 HIGH, 288 MEDIUM, 205 LOW, and 24 UNKNOWN findings. The cdx binary has 0 CRITICAL and 0 HIGH findings. Debian 12 packages have 2 CRITICAL and 103 HIGH findings with no Debian 12 fix reported. The bundled dpm 1.1.3 has 5 HIGH findings for which no released dpm includes fixes; one of them, CVE-2026-97044, could cause a client-side denial of service if dpm processes a crafted hostname. See [Run in a container](docs/how-to/run-in-a-container.md#known-container-cves-v030).

## [0.2.1] - 2026-12-27

### Added

- **Public Roadmap:** Added `docs/roadmap.md` covering Now, Next, Later, and ARM architecture support.

### Changed

- **Alpha status and prose alignment:** Switched site-wide maturity wording from pre-alpha to alpha, aligned docs prose and sidebar titles, synced embedded MCP schema copies, and updated generated CLI reference sources and `llms.txt`.
- **Quickstart heading extraction:** Updated `tooling/quickstart-run.sh` to match both H2 (`## N.`) and H3 (`### N.`) step headings in `docs/installation.md`.

## [0.2.0] - 2026-12-26

### Changed

- **Prepare settle-retry:** `cdx test`, `cdx matrix`, and `cdx dry-run` now retry up to twice when the sandbox's ledger end moves briefly during a prepare call; `cdx dry-run` itself still makes one call and fails if the ledger end keeps moving.
- **Missing-SDK guidance:** Missing-SDK errors now print the full digest-checked installation sequence (`./ci.sh dpm-cli`, `./ci.sh sdk-precheck`, `./ci.sh sdk-install`, `./ci.sh sdk-precheck`, `./ci.sh sdk-postcheck`), link the version-neutral site anchor `#4-install-dpm-and-the-daml-sdk`, and warn that `dpm`'s own `dpm install 3.7.4` suggestion skips digest checks.
- **`cdx explain` scope handling:** Passing a `CDX-*` diagnostic code or uppercase hyphenated report reason code (such as `CDX-E-MCP-PATH`, `CDX-W-DERIVED-MISMATCH`, or `OBSERVED-PRESENT`) now exits `4` with a clear scope message instead of attempting to read it as a file.
- **Unified usage-error shape:** `cdx version` and `cdx mcp` CLI usage errors now use the standard two-line shape ending with `Run "cdx <cmd> --help" for options` (adding the fixed stderr line `cdx mcp: Run "cdx mcp --help" for options.` to `cdx mcp`), and unknown `cdx new --template` values now include `Run "cdx new --help" for options`.
- **Quickstart & homepage:** Rebuilt the Quickstart around `cdx new --template multi-party demo` (with `c01` corpus exercises in a later checkout section) and updated `tooling/quickstart-run.sh` to verify it; made the homepage's main button open the Quickstart and added an Install button at the top, pointed header `Docs` at `/docs/`, linked the Glossary from the homepage, and pointed Quickstart Next at Tutorial 1.
- **Documentation & site polish:** Recorded the GitHub-only security reporting policy and added `v0.1.2`–`v0.2.0` to the supported versions table; added the unlisted test-only flag callout on C-12; fixed ad-hoc `cdx dry-run` examples (`app-0.0.1.dar` + `label`); aligned exit-6 documentation with automatic `<step>.fails` assertions; added unique per-page meta descriptions, literal tutorial outputs, all 17 Reference index entries, `set -e` in the reproduction recipe, `sdk-postcheck` in the CI how-to, `Authorizers` and A–Z order in the Glossary, consistent corpus names, and clean page titles on all rendered-page links.

## [0.1.3] - 2026-12-24

Patch release of `cdx`, built with the pinned Go `1.27.5` toolchain. To
install it, see
[Install from the v0.1.3 release](docs/installation.md#install-from-the-v013-release).

### Changed

- Usage errors across all commands (`test`, `matrix`, `dry-run`, `version`,
  `new`, `explain`, `mcp`, and unknown commands) now omit the Scope banner.
- Missing-SDK errors now print the same message from any working directory
  and point to the digest-checked Installation steps (`./ci.sh sdk-precheck`,
  `./ci.sh sdk-install`, `./ci.sh sdk-precheck`).
- `cdx dry-run --step <unknown>` now exits `4` (invalid input) from any
  working directory, including inside a Daml project when the SDK is missing.
- `cdx help` now mentions `cdx help <command>` and `cdx <command> --help`.
- Shipped `tooling/versions.env` removes internal review/ADR comment notes
  without changing any pin, URL, or checksum.
- Documentation and site: fixed the release-workflow numbered list, disabled
  en-dash conversion on CLI flags, switched illustrative code blocks to the
  `sh illustrative` fence tag, fixed the homepage title and `llms.txt` comment,
  pinned clone commands to `v0.1.3`, added a copyable `cdx dry-run` command to
  the Quickstart, marked contributor rows in the docs index, moved Output paths
  to Reference, cleaned internal notes from the vault example and CI hardening
  guide, and added a self-contained release reproduction recipe.

## [0.1.2] - 2026-12-24

Patch release of `cdx`, built with the pinned Go `1.27.5` toolchain. To
install it, see the
[v0.1.2 release](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.2).

### Changed

- Reproducible release build: built with pinned Go `1.27.5` (matching
  `tooling/versions.env`), and `tooling/release-dry-run.sh` now checks
  `go version -m` against `GO_VERSION` and fails closed on any mismatch.
- Binary strings: removed previous-version `v0.1.0` strings from
  `cdx explain`, `cdx mcp`, the embedded error catalog, and evaluator
  messages.
- `cdx test`, `cdx matrix`, and `cdx dry-run`: a missing Daml SDK
  (`SDK_NOT_INSTALLED`) now consistently exits `2` (environment) regardless
  of the working directory.
- `cdx new` and `cdx explain`: usage errors no longer append the Scope
  banner.
- `cdx mcp`: `cdx_explain_error` tool title and description now refer to
  Canton error codes, and so does the tool list in `cdx mcp --help`.
- Documentation and site: updated repository links to `v0.1.2`, made
  commands copy-pasteable with `cdx` on `PATH`, fixed Installation release
  step 4 (`CDX_TOOLS_DIR`), separated contributor pages, rewrote corpus
  pages C-01..C-04 and C-10 with links, expanded `llms.txt` to all site
  pages, and cleaned up stale version text and exit-code notes.
- Documentation follow-up: every exit-code table now says a missing Daml
  SDK exits `2`; the Documentation index lists pages by title; Tutorial 2
  shows the captured vault matrix excerpt and Tutorial 3 the captured
  dry-run output; remaining `./cdx` commands, maintainer notes, and the
  broken cheat sheet row are fixed.

## [0.1.1] - 2026-12-23

Patch release of `cdx`. It fixes text that the `v0.1.0` binary and
schema printed or showed, and points the documentation at `v0.1.1`. To
install it, see the
[Installation guide](docs/installation.md).

### Changed

- `cdx test` and `cdx dry-run`: when `dpm --version` fails because the
  Daml SDK is not installed, the message now says that the Daml SDK is not
  installed and how to install it, instead of "dpm version is not
  usable". The exit code stays `2`.
- `cdx help test`: lists exit `5` (policy denied), which `cdx test`
  returns for `OBSERVER-RIGHTS`.
- `cdx explain`: the remote lookup message and the help text no longer
  reference an internal tracker issue number. The message now reads "remote lookup is
  not supported".
- The scenario schema (`schemas/scenario.v1.json` and the copy embedded in
  `cdx`): the descriptions of `expect` and `invariants` no longer say
  "not evaluated yet"; they say that `cdx test` evaluates them.
- Corpus goldens of cases c03, c04, and c10: removed stale internal open-item
  notes from the sandbox-without-authentication descriptions.
- Documentation: the installation guide, README, documentation index,
  quickstart, cookbook, distribution page, how-to guides, tutorials,
  homepage, and `llms.txt` point readers to the `v0.1.1` release.

## [0.1.0] - 2026-12-23

[`v0.1.0`](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.0) is
the first release of `cdx`. It was published on 2026-12-23 with prebuilt
binaries for Linux x86-64 and macOS Apple Silicon.
This section lists what `v0.1.0` contains; the full history is in the git log.

### Added

- Command-line tool `cdx` with the commands `dry-run`, `explain`,
  `help`, `matrix`, `mcp`, `new`, `test`, and `version` (see the
  [command-line reference](docs/reference/cli.md)).
- `cdx test`: runs scenario files against a local `dpm sandbox`, checks
  visibility and invariant assertions, and writes report JSON and JUnit
  XML. `cdx matrix` shows, per step and party, what each party sees.
- `cdx new`: scaffolds a new Daml project from the `basic` or
  `multi-party` template.
- `cdx dry-run`: prepares one scenario step on a throwaway local sandbox
  without committing it (see [cdx dry-run reference](docs/cdx-dry-run.md)).
- `cdx explain`: explains a Canton or Daml ledger error code from the
  built-in, offline error catalog (see
  [cdx explain reference](docs/cdx-explain.md)).
- `cdx mcp`: a read-only Model Context Protocol server for AI agents with
  five read-only tools (see [MCP server reference](docs/mcp.md)).
- Scenario, report, and policy JSON Schemas under `schemas/`, and the
  curated error catalog used by `cdx explain`.
- Documentation under [`docs/`](docs/README.md), including the
  [Quickstart](docs/quickstart.md) and
  [Distribution and the module path](docs/distribution.md) pages.
- Documentation checks in `internal/docscheck`: a snippet harness, an
  internal link and anchor check, a flag and key linter, and a
  public-safety grep.
- An offline, reproducible release dry-run
  (`tooling/release-dry-run.sh`, `./ci.sh release-dry-run`) that builds
  `linux/amd64` and `darwin/arm64` archives with third-party license
  texts, a CycloneDX SBOM for each archive, and `SHA256SUMS`, without
  publishing anything. See
  [Verifying release archives](docs/distribution.md#verifying-release-archives).
- A pre-publish audit command for maintainers (`go run ./cmd/prepublish-audit`)
  that checks content, secrets, licenses, git metadata, and refs, and writes
  its report outside the repository.
- The security policy ([Security policy](SECURITY.md)) and this changelog.

### Changed

- The Go module path is `github.com/spinnaker-wind/canton-dx`, which
  matches the repository path `spinnaker-wind/canton-dx` (see
  [The module path](docs/distribution.md#the-module-path)).

### Security

- On `linux/amd64`, `cdx mcp` installs a kernel filter (seccomp) that
  ends the process if it tries to start a program, open a socket, or open a
  file for writing, and refuses to start if the filter cannot be installed.
- On `linux/amd64`, `cdx mcp` also turns off core dumps
  (`RLIMIT_CORE=0`) and makes itself non-dumpable (`PR_SET_DUMPABLE=0`)
  before it installs the filter, so its memory is not written to a core
  file and is harder for other processes of the same user to inspect.
- `cdx mcp` refuses to start when it inherits a socket, a pipe or file
  open for writing, or another unexpected descriptor above standard error.
- The public-safety grep of `internal/docscheck` is required in hosted CI,
  so a missing private denylist fails the check instead of skipping it.
