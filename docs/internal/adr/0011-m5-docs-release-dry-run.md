# ADR 0011: Milestone M5: documentation set and release dry-run, built with the existing Go toolchain and no new dependency

- Status: Accepted (design decision for milestone M5; this ADR ships no code, docs pages, workflow or release). Accepted on 2026-12-17: the owner accepted all recommended defaults for the open questions Q1-Q11 (section 5).
- Date: 2026-12-15 (proposed); accepted 2026-12-17
- Tags: docs, release, dry-run, supply-chain, M5

**Who this is for / You will need.** Anyone who wants to know what milestone
M5 ("docs and release dry-run") delivers, which tools it uses, what it must
never do, and how it is scored, before reading the M5 slice plan or any code.
Nothing in this ADR contacts a ledger or a network. This ADR changes no code,
schema, dependency, workflow or CI file.

Numbered **0011**: ADRs 0007-0010 exist in this tree; 0001-0006 are reserved
(see [ADR 0007](0007-sandbox-backend.md) and [ADR 0010](0010-read-only-mcp.md)).
The numbering rule used since 0007 is "the next free number", so M5 takes 0011.

## Context and Problem Statement

The cdx specification v0.3 (**not in this repository**; ADRs 0007, 0009 and
0010 rely on it too) defines milestone M5 as:

> **M5** docs + release dry-run | ~Jan 8-11 | README + `docs/*.md` (DOCS-PLAN), quickstart timing test, release pipeline | Fresh-machine quickstart ≤10 min after prerequisites; release dry-run (signed if approved)

The implementation plan lists M5 issues #33-#38: README and `docs/*.md`;
generated reference (`cdx docs gen`) with a drift check; executable-snippet
harness and timed quickstart in CI; link check, flag/key linter and
public-safety grep, with a Scorecard workflow; GoReleaser for linux/amd64
and darwin/arm64, with cosign and an SBOM only if the "later" approval rows
L5/L6 are approved, and a release dry-run; model-assisted docs passes within
an approved cap. SPEC section 17 says the release job builds linux/amd64 and
darwin/arm64, and publishes a GitHub Release and a dpm component "each of
these needs its own approval". Publication itself is milestone M6.

Some of this already exists on main:

- `docs/quickstart.md`, executed as written by
  `.github/workflows/quickstart-verify.yml` in a bare `ubuntu:24.04`
  container, but **not timed** against the 10-minute budget;
- a snippet harness in `internal/docscheck` that runs the no-sandbox
  command blocks of README.md, docs/cookbook.md and
  docs/how-to/corpus-cases.md and requires every other `sh` block to carry
  the `illustrative` tag;
- `docs/distribution.md`, which proposes a release-tarball layout and
  records the open **module-path question** (go.mod says
  `github.com/spinnakergit/canton-dx`, the repository is
  `spinnaker-wind/canton-dx`);
- seven command references and guides under `docs/`.

Missing: SECURITY.md, CHANGELOG.md, CODE_OF_CONDUCT.md, a generated CLI
reference, the link check, the flag/key linter, the public-safety grep, the
timed quickstart, any release build, and `llms.txt`.

The binary now links eleven third-party modules (the MCP Go SDK v1.9.1 and
its closure, yaml/v3, protobuf), not the one module docs/distribution.md
names. The M4 plan records that, when binaries are first distributed, the
SDK's LICENSE text must ship with them.

So the question is: **what exactly does M5 deliver, with which tools, and
which properties are checked by CI rather than claimed?**

## Decision Drivers

- Nothing is published, tagged, uploaded or pushed to any registry in M5.
  Publication is M6 and needs the owner's separate yes for each channel.
- Every new tool, Action or module is an intake (independent security scan, then owner
  approval). Fewer new tools means fewer supply-chain risks and less review.
- Documentation claims must be executable or generated; drift must fail CI.
- Release artifacts must be reproducible enough that a second build gives
  the same bytes, and must carry the licence texts of everything linked in.
- Docs and release inputs are untrusted text only in the sense that a
  contributor's pull request can edit them; checks must not execute
  contributor-controlled shell beyond the fences the existing harness
  already runs under review.

## Considered Options

1. **Adopt the planned external tools**: GoReleaser for builds and archives,
   lychee for links, and (if approved) cosign, syft and the Scorecard Action.
2. **Build in-repo with what is already pinned**: a Go test-based docs
   checker set extending `internal/docscheck`, and a small release
   dry-run script that drives the pinned `go build`, `tar`, `gzip` and
   `sha256sum`. External tools only where an approval row is granted.
3. **Docs only**: finish the docs and defer the release dry-run to M6.

## Decision Outcome

Option 2. It meets every M5 exit criterion that does not
depend on an unapproved row, adds no dependency, and keeps the release
dry-run offline and unable to publish. Option 1 stays available for M6 if
the owner wants GoReleaser's release features (signing, SBOM, publishing)
once publication channels are approved; it would need its own intake.

### 1. Scope of M5

In scope:

1. The v0.1.0 Markdown documentation set rendered by GitHub: README,
   quickstart, tutorials and how-to guides for the commands that exist,
   the generated CLI reference, the scenario and report schema references,
   the MCP reference (`docs/mcp.md`), the error catalog, an explanation
   page "What cdx does not claim", SECURITY.md, CHANGELOG.md, and an
   `llms.txt` generated into the repository root.
2. Docs-as-tests: snippet harness extended to every user-facing page,
   internal link and anchor check, flag/key linter, public-safety grep,
   and the generated-reference drift check.
3. The timed quickstart: measured in CI from "prerequisites installed" to
   the last quickstart step, with the budget of 10 minutes.
4. The release dry-run: archives for linux/amd64 and darwin/arm64, the
   third-party licence texts, SHA256SUMS, a module list from the binary,
   a reproducibility check, and a proof that nothing was uploaded.

Out of scope (deferred or other milestones): publication, tags on the
remote, GitHub Releases, GHCR/OCI or dpm component publishing (M6, each
a separate yes); the Starlight docs site, GitHub Pages, Vale (v0.2 per
DOCS-PLAN section 0; a separate docs-site proposal is decided at the M5 gate,
not built by the maintainers); signing (L5), SBOM tool (L6) and Scorecard (L12)
unless the owner approves them; model-assisted docs passes (L13/L14)
unless approved; linux/arm64 and Windows release builds (v0.2).

### 2. Documentation rules

- Reference pages for the CLI are **generated** from the command table and
  the per-command help texts in `cmd/cdx`, and from `schemas/*.json` and
  `errors/catalog.yaml`. A test regenerates them in memory and fails if the
  committed page differs. Reference pages are never written by hand or by a
  model.
- Every `sh` fence on a user-facing page is either run by a harness or
  tagged `illustrative`. The existing REVIEW RULE comment on
  docs/quickstart.md stays: editing a quickstart fence is reviewed like a
  tooling change.
- The docs are written without model assistance (default for L13/L14). If
  model-assisted passes are approved later, every model output passes the
  same CI as human text.
- Pages state honest scope: what cdx does not claim, which platforms run
  `cdx test` (Linux only), and the confinement scope of `cdx mcp` as
  recorded in ADR 0010.

### 3. Release dry-run

- One script, `tooling/release-dry-run.sh`, run by `./ci.sh release-dry-run`
  on the existing go job or locally. It writes only under a fresh output
  directory outside the source tree.
- Build flags: the pinned Go, `CGO_ENABLED=0`, `-trimpath`,
  `-buildvcs=false`, `-ldflags "-s -w -buildid= -X .../internal/version.Version=<version>"`.
  The version comes from an argument (default `0.0.0-dryrun`); the script
  never reads, creates or pushes a git tag.
- Archives follow the layout proposed in docs/distribution.md, extended
  with `THIRD_PARTY_LICENSES/` holding the LICENSE (and NOTICE or PATENTS
  where present) of every module linked into the binary, copied from the
  module cache at the pinned versions.
- `SHA256SUMS` lists every archive. A second build in a different directory
  must produce byte-identical archives; a difference fails the dry-run.
- A module list is produced with `go version -m` on each binary and
  compared with go.mod. This is a bill of materials in Go's own format; a
  CycloneDX or SPDX SBOM is added only if L6 is approved.
- Targets are linux/amd64 and darwin/arm64, as SPEC section 17 says. The
  docs say that only Linux runs `cdx test`, and that the darwin binary is
  built, not run, in CI.
- M5 distributes archives only. `go install` by module path is not
  promised, and the module-path question is settled before M6 publication.
- The script has no upload, push, `gh`, `curl` or registry step, and runs
  with no token in its environment. A test checks that it contains none.

### 4. Signing, SBOM and Scorecard

These stay off unless the owner approves rows L5, L6 and L12. If L5 is
approved, keyless cosign signing in a dry-run still writes to the public
transparency log, so a signed dry-run would itself be a publication-like
act; the default is to keep signing for M6, after the identity fields are
checked.

### 5. Defaults accepted for this decision

The open questions of the M5 design were answered with the recommended
defaults, relayed on 2026-12-15. On 2026-12-17 the owner accepted all of
these recommended defaults (Q1-Q11) unchanged, and this ADR moved from
**Proposed** to **Accepted**. A later change to any default updates this
ADR.

| # | Question | Default |
|---|---|---|
| Q1 | Release tooling | in-repo script on the pinned Go toolchain, not GoReleaser |
| Q2 | Release targets | linux/amd64 and darwin/arm64 (SPEC section 17) |
| Q3 | Signing (L5) | unsigned dry-run with SHA256SUMS; signing decided at M6 |
| Q4 | SBOM (L6) | `go version -m` module list; a standard SBOM only if wanted for M6 |
| Q5 | OpenSSF Scorecard (L12) | deferred to M6 or later |
| Q6 | Model-assisted docs passes (L13/L14) | docs written without model assistance |
| Q7 | Module path | archives only for M5; settle before M6 publication |
| Q8 | Quickstart timing | from "prerequisites installed" (Go, JDK, dpm, SDK) to the last quickstart step; the full time including downloads is also recorded |
| Q9 | Clean machine | the bare `ubuntu:24.04` quickstart-verify container counts as the clean machine (a container, not a VM) |
| Q10 | Docs site | decided at the M5 gate by the coordination and security reviewers; not a maintainers' M5 deliverable; the maintainers build Markdown docs only |
| Q11 | SECURITY.md while the repository is private | add SECURITY.md with private reporting by contacting the maintainer; switch to GitHub Security Advisories at M6 |

## Security and Threat Model

| Threat | Defence | Checked by |
|---|---|---|
| A dry-run accidentally publishes (tag, release, upload) | script has no network or tag step; no credentials passed; output is a local directory | grep test for network/tag commands; tree check that only the output dir changed |
| A secret or token ends up in an archive | archive contents are an allowlist (binary, LICENSE, NOTICE, versions.env, third-party licence texts, README excerpt); no `.env`, no `.git` | archive listing compared with the allowlist; secret-shape scan of text files |
| Licence texts of linked modules missing (Apache-2.0 section 4 obligation) | licence bundle built from the module list of the binary | test: every module in `go version -m` has its licence file in the archive |
| Build not reproducible, so a later artifact cannot be checked | fixed flags, pinned toolchain, double build | byte comparison of the two builds |
| Docs leak personal names, internal paths or internal project names | public-safety grep over tracked files | failing twin with a planted name |
| Docs tell a reader to run a flag or key that does not exist (drift, or a model hallucination) | generated reference plus flag/key linter | planted unknown flag fails |
| A docs fence runs an unintended command in CI | fences run only through the existing harness rules; new runnable fences are reviewed | review; harness refuses untagged unrun blocks |
| Supply-chain risk from new release tooling | no new tool by default | go.mod and workflows unchanged |

## Acceptance Criteria (M5 exit)

Each criterion is PASS only with evidence on one `main` SHA, scored by
the builder and independently by the independent security reviewer. Every gate has a failing twin.
A check that cannot run prints SKIPPED and is counted as skipped, never
as PASS.

| ID | Criterion | PASS evidence | Negative proof (failing twin) |
|---|---|---|---|
| M5-X1 | **Docs set complete** | Every page in the M5 docs list (section 1) exists; docs/README.md indexes every file under docs/; README links the quickstart, install and reference | A planted page missing from the index fails the index test |
| M5-X2 | **Every snippet runs or is tagged** | The snippet harness covers every user-facing page; each `sh` fence is run or tagged `illustrative`; outputs printed next to run blocks match | A planted untagged, unrun `sh` block fails; a planted wrong expected output fails |
| M5-X3 | **Generated reference has no drift** | CLI reference, exit codes, schema references, MCP tool reference and error catalog are regenerated in memory and equal the committed pages; every command and flag in `cdx help` appears in the reference | A planted edit to a generated page fails the drift test; a planted new flag without regeneration fails |
| M5-X4 | **Internal links and anchors resolve** | Every relative link and `#anchor` in tracked Markdown resolves to an existing file and heading | A planted broken link and a planted bad anchor each fail |
| M5-X5 | **Flag and key linter** | Every `--flag`, `cdx <command>` and scenario key named in prose exists in the command help or schema | A planted `--no-such-flag` and a planted unknown YAML key each fail |
| M5-X6 | **Public-safety grep** | No personal name outside the public handle, no internal machine path, no internal project name, no secret shape in tracked files | A planted name, path and fake token each fail |
| M5-X7 | **Timed quickstart ≤ 10 min** | quickstart-verify (or its successor step) records wall time from the end of prerequisite installation to the last quickstart step; the recorded time is ≤ 600 s on the scored SHA; the full time including downloads is recorded too; the bare `ubuntu:24.04` quickstart-verify container is the clean machine | A planted sleep over the budget makes the timing check fail |
| M5-X8 | **Release dry-run artifacts** | `./ci.sh release-dry-run` produces `cdx_<v>_linux_amd64.tar.gz`, `cdx_<v>_darwin_arm64.tar.gz`, SHA256SUMS; each archive matches the content allowlist; `cdx version` of the linux binary prints `<v>`; both binaries carry the module list of go.mod | A planted extra file in an archive fails the allowlist; a planted version mismatch fails |
| M5-X9 | **Reproducible and licence-complete** | Two builds give byte-identical archives and SHA256SUMS; every module in `go version -m` has its licence text under THIRD_PARTY_LICENSES/ | A planted non-determinism (for example a timestamp) fails; a planted missing licence file fails |
| M5-X10 | **Nothing published, no new dependency** | No remote tag, release or upload exists or is created by M5; go.mod, go.sum and workflow action pins unchanged unless an approved intake says otherwise; the dry-run script contains no network, tag or upload command; M1-M4 criteria stay green | A planted `curl` or `git tag` line in the script fails the check |

## Dependencies

No new Go module, Action, binary or service is needed for the default
design. Conditional items, each needing independent security review intake and owner approval
before use: GoReleaser (only if chosen instead), cosign (L5), syft or
cyclonedx-gomod (L6), Scorecard Action (L12), lychee or Vale (not needed;
in-repo checks replace them).

## Consequences

- The M5 slice plan turns each decision here into small, CI-able slices.
- The defaults in section 5 keep the conditional rows (L5, L6, L12,
  L13/L14) off in M5; an owner change to any default is recorded here
  before the slice that would use it.
- Later slices that change a decision here update this ADR in the same
  pull request.
