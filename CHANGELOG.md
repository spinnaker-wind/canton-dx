# Changelog

All notable changes to this project are recorded in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project uses [Semantic Versioning](https://semver.org/).

## v0.2.0 (unreleased)

### CLI & runtime
- **Prepare settle-retry (FLK-01):** `cdx test`, `cdx matrix`, and `cdx dry-run` now retry up to twice with bounded backoff when a transient background Canton sandbox ledger-end tick lands inside a `PrepareSubmission` bracket, while keeping `dryrun.Prepare` strictly single-call and fail-closed on persistent ledger-end movement.
- **Missing-SDK guidance (R45/N5):** Missing-SDK errors now print the full digest-checked installation sequence (`./ci.sh dpm-cli`, `./ci.sh sdk-precheck`, `./ci.sh sdk-install`, `./ci.sh sdk-precheck`, `./ci.sh sdk-postcheck`), link the version-neutral site anchor `#4-install-dpm-and-the-daml-sdk`, and warn that `dpm`'s own `dpm install 3.7.4` suggestion skips digest checks.
- **`cdx explain` scope handling (N4):** Passing a `CDX-*` diagnostic code or uppercase hyphenated report reason code (such as `CDX-E-MCP-PATH`, `CDX-W-DERIVED-MISMATCH`, or `OBSERVED-PRESENT`) now exits `4` with a clear scope message instead of attempting to read it as a file.
- **Unified usage-error shape (N8h, N8i):** `cdx version` and `cdx mcp` CLI usage errors now use the standard two-line shape ending with `Run "cdx <cmd> --help" for options.` (adding the fixed `V13` stderr vocabulary line `cdx mcp: Run "cdx mcp --help" for options.` to `cdx mcp`), and unknown `cdx new --template` values now include `Run "cdx new --help" for options.`.

### Documentation & site
- **Quickstart & homepage (D1a–D1e, N7):** Rebuilt the Quickstart around `cdx new --template multi-party demo` (with `c01` corpus exercises in a later checkout section) and updated `tooling/quickstart-run.sh` to verify it; pointed the homepage primary CTA at Quickstart, added an above-the-fold Install button, pointed header `Docs` at `/docs/`, linked the Glossary from the homepage, and pointed Quickstart Next at Tutorial 1.
- **Decisions & polish (D2, D3, N1–N8g, P1–P16, NEW-DAR, NEW-EXIT6, R5, R43, L-V1):** Recorded the GitHub-only security reporting decision and added `v0.1.2`–`v0.2.0` to the supported versions table; added the unlisted test-only flag callout on C-12; fixed ad-hoc `cdx dry-run` examples (`app-0.0.1.dar` + `label`); aligned exit-6 documentation with automatic `<step>.fails` assertions; added unique per-page meta descriptions, literal tutorial outputs, all 17 Reference index entries, `set -e` in the reproduction recipe, `sdk-postcheck` in the CI how-to, `Authorizers` and A–Z order in the Glossary, consistent corpus names, and clean page titles on all rendered-page links.

## [Unreleased]

Changes made after the contents listed for `v0.1.3` below go here. There
are none yet.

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
install it, see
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
  dry-run output; remaining `./cdx` commands, maintainer notes and the
  broken cheat sheet row are fixed.

## [0.1.1] - 2026-12-23

Patch release of `cdx`. It fixes text that the `v0.1.0` binary and
schema printed or showed, and points the documentation at `v0.1.1`. To
install it, see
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
- Corpus goldens of cases c03, c04 and c10: removed stale internal open-item notes from the sandbox-without-
  authentication descriptions.
- Documentation: the installation guide, README, documentation index,
  quickstart, cookbook, distribution page, how-to guides, tutorials,
  homepage and `llms.txt` point readers to the `v0.1.1` release.

## [0.1.0] - 2026-12-23

[`v0.1.0`](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.0) is
the first release of `cdx`. It was published on 2026-12-23 with prebuilt
binaries for Linux x86-64 and macOS Apple Silicon.
This section lists what `v0.1.0` contains; the full history is in the git log.

### Added

- Command-line tool `cdx` with the commands `dry-run`, `explain`,
  `help`, `matrix`, `mcp`, `new`, `test` and `version` (see the
  [command-line reference](docs/reference/cli.md)).
- `cdx test`: runs scenario files against a local `dpm sandbox`, checks
  visibility and invariant assertions, and writes report JSON and JUnit
  XML. `cdx matrix` shows, per step and party, what each party sees.
- `cdx new`: scaffolds a new Daml project from the `basic` or
  `multi-party` template.
- `cdx dry-run`: prepares one scenario step on a throw-away local sandbox
  without committing it (see [cdx dry-run reference](docs/cdx-dry-run.md)).
- `cdx explain`: explains a Canton or Daml ledger error code from the
  built-in, offline error catalog (see
  [cdx explain reference](docs/cdx-explain.md)).
- `cdx mcp`: a read-only Model Context Protocol server for AI agents with
  five read-only tools (see [MCP server reference](docs/mcp.md)).
- Scenario, report and policy JSON Schemas under `schemas/`, and the
  curated error catalog used by `cdx explain`.
- Documentation under [`docs/`](docs/README.md), including the
  [quickstart](docs/quickstart.md) and
  [distribution](docs/distribution.md) pages.
- Documentation checks in `internal/docscheck`: a snippet harness, an
  internal link and anchor check, a flag and key linter, and a
  public-safety grep.
- An offline, reproducible release dry-run
  (`tooling/release-dry-run.sh`, `./ci.sh release-dry-run`) that builds
  `linux/amd64` and `darwin/arm64` archives with third-party licence
  texts, a CycloneDX SBOM for each archive, and `SHA256SUMS`, without
  publishing anything. See
  [Verifying release archives](docs/distribution.md#verifying-release-archives).
- A pre-publish audit command for maintainers (`go run ./cmd/prepublish-audit`)
  that checks content, secrets, licences, git metadata and refs, and writes
  its report outside the repository.
- The security policy ([Security policy](SECURITY.md)) and this changelog.

### Changed

- The Go module path is `github.com/spinnaker-wind/canton-dx`, which
  matches the repository path `spinnaker-wind/canton-dx` (see
  [The module path](docs/distribution.md#the-module-path)).

### Security

- On `linux/amd64`, `cdx mcp` installs a kernel filter (seccomp) that
  ends the process if it tries to start a program, open a socket or open a
  file for writing, and refuses to start if the filter cannot be installed.
- On `linux/amd64`, `cdx mcp` also turns off core dumps
  (`RLIMIT_CORE=0`) and makes itself non-dumpable (`PR_SET_DUMPABLE=0`)
  before it installs the filter, so its memory is not written to a core
  file and is harder for other processes of the same user to inspect.
- `cdx mcp` refuses to start when it inherits a socket, a pipe or file
  open for writing, or another unexpected descriptor above standard error.
- The public-safety grep of `internal/docscheck` is required in hosted CI,
  so a missing private denylist fails the check instead of skipping it.
