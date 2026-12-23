# ADR 0012: Milestone M6: public release readiness, supply-chain hardening and v0.1.0

- Status: Accepted (design decision for milestone M6; this ADR ships no code, docs pages, workflow, tag or release). Accepted on 2026-12-18: the owner answered the M6 kickoff questions A1-A4 and the release questions B1-B5 (section 8).
- Date: 2026-12-18
- Tags: release, publication, supply-chain, M6

**Who this is for / You will need.** Anyone who wants to know what milestone
M6 ("public v0.1.0") delivers, which tools it uses, which decisions the owner
made, what it must never do without a separate approval, and how it is
scored, before reading the M6 slice plan or any code. Nothing in this ADR
contacts a ledger or a network. This ADR changes no code, schema, dependency,
workflow or CI file.

Numbered **0012**: ADRs 0007-0011 exist in this tree; 0001-0006 are reserved
(see [ADR 0007](0007-sandbox-backend.md) and
[ADR 0011](0011-m5-docs-release-dry-run.md)). The numbering rule used since
0007 is "the next free number", so M6 takes 0012.

## Context and Problem Statement

The cdx specification v0.3 (**not in this repository**; ADRs 0007, 0009, 0010
and 0011 rely on it too) defines milestone M6 as "public v0.1.0": the
visibility flip and publication, each separately approved, with pre-publish
checks (no personal names, internal paths or secrets; git-metadata scrub;
licence scan; owner approval). The implementation plan lists M6 as the
pre-publish audit (#39), the visibility flip and approved publication
channels (#40), and announcement drafts (#41).

[ADR 0011](0011-m5-docs-release-dry-run.md) delivered the documentation set
and an unsigned, offline release dry-run, and deferred to M6: publication,
remote tags, GitHub Releases, GHCR/OCI or dpm component publishing; signing
(L5); a standard SBOM (L6); OpenSSF Scorecard (L12); the module-path
decision (ADR 0011 Q7); and switching SECURITY.md to GitHub Security
Advisories (ADR 0011 Q11). ADR 0011 Q1 chose an in-repo release script over
GoReleaser and left GoReleaser available for M6. Milestone M5 closed on
2026-12-18 with all M5 exit criteria scored PASS (M5-X6 PASS-WITH-NOTES for
pre-existing content listed in section 7).

Current facts on `main` at the start of M6:

- `go.mod` declares `github.com/spinnakergit/canton-dx`; the repository is
  `spinnaker-wind/canton-dx` ([docs/distribution.md](../../distribution.md)).
  201 tracked files contain the current module path.
- The release dry-run is `tooling/release-dry-run.sh`, run by
  `./ci.sh release-dry-run`. It builds linux/amd64 and darwin/arm64
  archives, the third-party licence texts, SHA256SUMS and a `go version -m`
  module list, and it checks reproducibility.
- No release workflow exists. The workflows are `ci.yml`, `ci-handoff.yml`
  and `quickstart-verify.yml`, with top-level `permissions: contents: read`.
- The public-safety check reads its private denylist from outside the
  repository. Hosted CI does not supply it, so that rule prints SKIPPED in
  hosted CI, and a skipped check is never PASS.
- There are no tags and no releases.

So the question is: **what exactly does M6 deliver, with which tools, which
steps stay behind a separate owner approval, and which properties are
checked by CI rather than claimed?**

## Decision Drivers

- Nothing is published, tagged on the remote, uploaded, signed or made
  public in M6 without the owner's separate yes for that channel. A yes to
  one approval row is never a yes to another.
- Every new tool, Action, binary or module is an intake (independent security scan, then
  owner approval, then an intake record) before its first use.
- No personal name, internal path, internal role name or secret becomes
  public, in the tree or in the history that is published.
- Release artifacts stay reproducible and verifiable: checksums, and a
  signature or SBOM where approved.
- Signing and result publication can themselves be publication-like, because
  they write to public transparency logs. They happen only after the
  repository is public and approved.
- The working repository's recorded commit SHAs, clears and review trail
  stay valid; any change to published history is a separate, explicit
  decision.

## Considered Options

For how the public repository is produced (section 6):

1. **Keep one repository**: audit and scrub the tree and history, then flip
   visibility. Old commit messages, identity metadata and closed pull
   request refs stay reachable unless rewritten and purged.
2. **Fresh public repository**: publish a clean export of the release
   commit into a new public repository, and keep the private repository as
   the development history.
3. **Stay private** and publish only binary archives elsewhere.

For the release tooling: keep and extend the in-repo release script, or
adopt GoReleaser (a new intake).

## Decision Outcome

Option 2 for the published history (fresh public repository export, B5),
with the in-repo release script (A2), the module path changed to match the
repository before any tag (A1), a CycloneDX SBOM via `cyclonedx-gomod`
after its intake and owner OK (B2), and keyless signing and OpenSSF
Scorecard deferred until the repository is public (B1, B3). Every
publication channel stays an explicit owner gate at the end of M6 (B4).

### 1. Scope of M6

In scope:

1. The Go module path change (section 2).
2. Pre-public content fixes and the pre-publish audit of content, secrets,
   licences, git metadata and reachable refs (sections 6 and 7).
3. The release workflow that builds with the in-repo release script and
   keeps artifacts inside the workflow run; publishing only when approved
   (section 3).
4. The SBOM for release archives (section 4).
5. Release documentation: CHANGELOG.md v0.1.0 entry, SECURITY.md switched to
   GitHub Security Advisories wording, install-from-release and verification
   instructions in [docs/distribution.md](../../distribution.md).
6. Carried-over hardening from M5 reviews (section 7).
7. The v0.1.0 tag and release, only as approved, after the publication gate.

Out of scope (deferred or other milestones): the Starlight docs site,
GitHub Pages and Vale (v0.2); linux/arm64 and Windows release builds (v0.2);
SLSA provenance, GitHub artifact attestations and the reproducibility
rebuild job (v0.2; attestations in private repositories also need GitHub
Enterprise Cloud); commit signing (off by owner decision); keyless signing
and Scorecard until the repository is public (B1, B3).

### 2. Module path (A1)

The Go module path changes from `github.com/spinnakergit/canton-dx` to
`github.com/spinnaker-wind/canton-dx` before any `v0.x` tag (slice
M6-S5). The change covers the `module` line in `go.mod`, every import, the
`$id` of `schemas/report.v1.json`, docs, examples, the release `ldflags`
path and the dependency-policy test. It is done before release candidates
and SBOM work, so later artifacts carry the final path. After the change,
`go build ./...` and all tests pass, and a search finds no occurrence of
the old path except an optional recorded history note. The stale counts in
[docs/distribution.md](../../distribution.md) are refreshed in M6-S6 or M6-S9.

### 3. Release build and publication (A2)

M6 keeps and extends the in-repo release script from M5 and does not adopt
GoReleaser (slice M6-S8). Reasons: the script already produces the two
archives, SHA256SUMS, the licence bundle and the reproducibility check; it
has no network, tag or upload step; and it needs no new intake. Build and
publish stay separate, auditable steps. A release workflow may run the
script and upload artifacts **within the workflow run only**, with minimal
permissions, and with no tag, no release and no signing step. Targets stay
linux/amd64 and darwin/arm64. GoReleaser is reconsidered only if v0.2 needs
multi-channel publishing.

### 4. Signing, SBOM and Scorecard (B1, B2, B3)

- **Signing (L5, B1):** deferred until the repository is public. Release
  artifacts stay unsigned with SHA256SUMS. If L5 is approved later, signing
  uses cosign keyless (OIDC), only in the real release after the repository
  is public and the owner has checked the identity fields, never in a
  dry-run, because keyless signing writes the identity to the public Rekor
  transparency log. The release workflow may carry a signing step that stays
  disabled.
- **SBOM (L6, B2):** a CycloneDX JSON SBOM per archive, generated by
  `cyclonedx-gomod`, added to the release dry-run (slice M6-S7) only after
  its independent security review intake, the owner OK and an intake record. The SBOM output
  is deterministic across two runs and lists the same modules as
  `go version -m`. This records CycloneDX as the v0.1.0 SBOM format, where
  the specification mentions SPDX; using the pre-approved tool avoids a
  second intake.
- **Scorecard (L12, B3):** deferred until the repository is public (slice
  M6-S13), conditional on L12 and the Action intake; published results only
  once public.

The conditional M5 items (SBOM, Scorecard, signing) that ADR 0011 left open
are folded into M6 under B1, B2 and B3.

### 5. Public-safety denylist in CI (A4)

Hosted CI supplies the private denylist from a repository Actions secret and
sets `CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST=1` (slice M6-S4), through a
protected-path pull request, after the owner has created the secret. The
denylist rule then fails closed in hosted CI instead of printing SKIPPED.
Fork pull requests cannot read repository secrets, so their behaviour is
defined explicitly: the denylist rule fails closed, or prints SKIPPED and is
counted as skipped, never as PASS. The job never prints secret values or
matched terms; failures report only counts and file locations. In addition,
the independent security review runs the denylist check manually as part of
the pre-publish audit.

### 6. Pre-publish audit and history (B5)

The pre-publish audit (issue #39, slice M6-S10) produces, outside the
repository: a content grep with the external denylist, a secrets scan, a
licence scan, a git-metadata report (authors, committers, trailers and
commit messages), and a refs inventory (branches and pull request refs,
including closed ones).

At the publication gate (slice M6-S11), the public repository is a **fresh
public repository** built from a clean export of the release commit; the
private repository stays the development history. This keeps old commit
messages, identity metadata, internal role names in messages and closed
pull request refs out of the public history without rewriting the working
repository or invalidating its recorded SHAs. The cost is that public
commit history and pull request discussion start clean. The export happens
only after M6 development has stopped, and only with the owner's yes. If the
owner later prefers one repository instead, the fallback is a history
rewrite plus a GitHub Support purge of all pull request refs, again only
with the owner's yes. Tree content is fixed first either way (section 7).
Branch deletion always waits for the owner's explicit OK.

### 7. Carried-over hardening and pre-public hygiene (A3)

- **CI hygiene (M6-S2, protected `tooling/`):** coredump-guard restore
  requires an explicit state file, refuses a symlink, a wrong owner or a
  group- or world-writable state file, and restores only the recorded value
  (review #401 LOW-2). The leak check emits a warning, or fails, when a
  given process snapshot is missing or empty, instead of silently skipping
  the process-diff rule (review #401 LOW-3).
- **Production `cdx mcp` non-dumpable (M6-S3):** on linux/amd64,
  `confine.Apply` sets `RLIMIT_CORE=0` and then `PR_SET_DUMPABLE=0`,
  before the seccomp filter. A failure refuses to start; there is no
  environment-variable opt-out. A kernel-run test checks the result.
- **Timing input width:** the quickstart timing verdict function caps the
  width of its numeric inputs (at most 15 digits) before bash arithmetic,
  so a very large value cannot wrap in 64-bit arithmetic and pass (review
  #411 INFO-1). Not reachable from the real measurement path; hardening.
- **Pre-public content (M6-S6):** pre-existing comments and strings that
  name internal coordinators or roles, carried forward from M5 (in
  `tooling/quickstart-run.sh`, `internal/backend/sandbox/sandbox_linux.go`
  and its test), are reworded to neutral terms, and pinned lines are
  adjusted if they change. Whether the reviewer name used in review
  references counts as an internal project name is reviewed before
  publication. Any content pin or safety pin that a reworded line touches
  is updated in the same pull request.
- **Stale documentation facts:** counts and statements in
  [docs/distribution.md](../../distribution.md) (for example the number of
  files that contain the module path) are refreshed in M6-S6 or M6-S9.
- **Other open INFO items** from M5 reviews (stale local binary handling in
  a docs harness helper, `mkdir` without `--`, release side files naming
  a temporary build path, one uncalled-module vulnerability advisory) are
  tracked as non-blocking hygiene and fixed or accepted explicitly before
  the publication gate.

### 8. Owner decisions recorded for this milestone

| # | Question | Decision |
|---|---|---|
| A1 | Go module path | change to `github.com/spinnaker-wind/canton-dx` before any `v0.x` tag (M6-S5) |
| A2 | Release tooling | in-repo release script, no GoReleaser (M6-S8) |
| A3 | Carried-over hardening | #401 LOW-2 and LOW-3 in M6-S2; production `cdx mcp` `RLIMIT_CORE=0` and `PR_SET_DUMPABLE=0` in M6-S3 |
| A4 | Denylist in hosted CI | `CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST=1` with the denylist from a repository secret, via a protected pull request with explicit fork pull request handling; never print secret values or matched terms (M6-S4) |
| B1 | Signing (L5) | defer cosign keyless OIDC signing until the repository is public |
| B2 | SBOM (L6) | CycloneDX via `cyclonedx-gomod`, after independent security review intake and owner OK (M6-S7) |
| B3 | OpenSSF Scorecard (L12) | defer until the repository is public (M6-S13) |
| B4 | Publication channels (L3, L4, L7, L11, L16) | kept as explicit owner gates at the end of M6; no slice publishes, tags the remote, flips visibility or contacts GitHub Support on its own |
| B5 | History before public | fresh public repository export at the publication gate (M6-S11) |

SECURITY.md switches to GitHub Security Advisories wording at M6, as
already decided in ADR 0011 Q11. A later change to any decision updates
this ADR in the same pull request.

### 9. Slice plan

| Slice | Scope | Protected paths |
|---|---|---|
| M6-S1 | This ADR and its index line | no |
| M6-S2 | CI hygiene: #401 LOW-2 and LOW-3; timing input width cap | yes (`tooling/`) |
| M6-S3 | Production `cdx mcp` non-dumpable | no (runtime confinement; full review) |
| M6-S4 | Denylist in hosted CI with the require flag and fork pull request handling | yes (`.github/`) |
| M6-S5 | Module path change | yes (`go.mod`, `schemas/`) |
| M6-S6 | Pre-public content fixes and stale documentation facts | maybe (`tooling/`) |
| M6-S7 | CycloneDX SBOM in the release dry-run, after intake | yes (`tooling/`, `ci.sh`) |
| M6-S8 | Release workflow, build-only, in-repo script | yes (`.github/`) |
| M6-S9 | Release docs and metadata: CHANGELOG, SECURITY.md switch, distribution and verification instructions | no |
| M6-S10 | Pre-publish audit package (#39) | maybe (`tooling/`) |
| M6-S11 | Publication gate: B4 decisions and the B5 fresh public export | n/a |
| M6-S12 | v0.1.0 release, only as approved | yes |
| M6-S13 | Scorecard, after the repository is public | yes (`.github/`) |
| M6-S14 | M6 close-out scoring; announcement drafts for review only (L16) | no |

A slice skipped because of a later owner decision is recorded in this ADR.

## Security and Threat Model

| Threat | Defence | Checked by |
|---|---|---|
| Personal or internal identifiers in the tree or history become public | public-safety grep with the external denylist, required in hosted CI; content fixes; fresh public export | pre-publish audit; failing twins |
| Old history or closed pull request refs expose private content | fresh public repository from a clean export of the release commit | refs inventory and git-metadata report in the audit |
| A release workflow publishes, tags or signs without approval | build and publish separated; no tag, release or signing step in the build workflow; minimal permissions | grep test for publish, tag and signing steps |
| A slice performs an owner-gated action on its own | L3, L4, L7, L11 and L16 stay explicit owner gates | audit of remote tags, releases and visibility at close-out |
| Tampered or unreproducible artifact | reproducible build, SHA256SUMS, CycloneDX SBOM, optional signature after public | double build; verification instructions |
| A secret or denylist term is printed by CI | denylist terms and secret values never printed; failures report counts and locations | inspection of test and job output |
| Core dumps expose process memory of `cdx mcp` | `RLIMIT_CORE=0` and `PR_SET_DUMPABLE=0` before the seccomp filter; fail closed | kernel-run test; planted removal of the prctl fails |
| Supply-chain risk from new release tooling | no new release tool; `cyclonedx-gomod` only after intake; pinned versions | dependency policy; intake records; review |

## Acceptance Criteria (M6 exit)

Each criterion is PASS only with evidence on one `main` SHA, scored by
the builder and independently by the independent security reviewer. Every gate has a failing
twin. A check that cannot run prints SKIPPED and is counted as skipped,
never as PASS. Criteria that depend on an owner gate are scored on whether
the gate was respected, not on whether publication happened.

| ID | Criterion | PASS evidence | Negative proof (failing twin) |
|---|---|---|---|
| M6-X1 | **Decisions recorded** | This ADR is Accepted and records A1-A4 and B1-B5 and the carried-over items; docs/README.md indexes it | A planted page missing from the index fails the index test |
| M6-X2 | **Module path consistent** | `go.mod`, imports, schema `$id`, docs, examples and release `ldflags` use `github.com/spinnaker-wind/canton-dx`; `go build ./...` and all tests pass; done before any `v0.x` tag | A planted old-path occurrence fails the search check |
| M6-X3 | **Denylist required in hosted CI** | Hosted CI runs the public-safety denylist rule with `CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST=1` and does not print SKIPPED; fork pull request behaviour is as defined; no secret value or matched term appears in logs | With the require flag and no denylist the rule fails; a planted synthetic term fails |
| M6-X4 | **Carried-over hardening** | Coredump-guard restore refuses unsafe state files; the leak check warns or fails on a missing or empty snapshot; production `cdx mcp` runs with core dumps disabled and non-dumpable; timing inputs over 15 digits are rejected | A planted symlink state file is refused; a planted missing snapshot produces the warning or failure; a planted removal of the prctl fails the test; a planted 2^64 value fails the timing verdict |
| M6-X5 | **Pre-public content clean** | No personal name, internal path, internal coordinator or role name, or secret shape in the release tree; docs checks (links, snippets, flag linter, public safety) pass; stale distribution facts refreshed | A planted private term fails the public-safety grep with the denylist |
| M6-X6 | **Release artifacts reproducible and complete** | The build-only release workflow and the local dry-run produce byte-identical linux/amd64 and darwin/arm64 archives and SHA256SUMS; every linked module's licence text ships; the CycloneDX SBOM, once its intake is approved, is deterministic and matches `go version -m`; artifacts stay inside the workflow run | A planted non-determinism fails; a planted missing licence fails; a planted SBOM module mismatch fails |
| M6-X7 | **Build cannot publish** | The release workflow uses the in-repo release script and contains no publish, tag, release or signing step; permissions are minimal | A planted publish, tag or signing step fails the grep test |
| M6-X8 | **Release docs and metadata** | CHANGELOG.md has the v0.1.0 entry; SECURITY.md uses GitHub Security Advisories wording; distribution and verification instructions (SHA256SUMS, SBOM) are present and checked | A planted broken link or unknown flag on these pages fails the docs checks |
| M6-X9 | **Pre-publish audit** | The audit package reports PASS on the release commit for content, secrets, licences, git metadata and refs; the B5 fresh export is recommended or confirmed | A planted private term, secret and licence violation are each detected |
| M6-X10 | **Owner gates respected** | No slice has published, created a remote tag or release, flipped visibility, contacted GitHub Support or deleted a branch without the owner's yes; signing and Scorecard stay off while private; M1-M5 criteria stay green | A remote tag, release or visibility change without a recorded owner yes fails the close-out check |

## Dependencies

No new Go module, Action, binary or service is needed for M6-S1. Conditional
intakes, each needing independent security review intake and owner approval before use:
`cyclonedx-gomod` (SBOM, B2), cosign (signing, only after the repository is
public and L5 is approved), and the OpenSSF Scorecard Action (only after the
repository is public and L12 is approved). GoReleaser is not used.

## Consequences

- The M6 slice plan turns each decision here into small, CI-able slices.
- The decisions in section 8 keep signing and Scorecard off until the
  repository is public, and keep every publication channel behind its own
  owner yes.
- The fresh public export means the public repository does not carry the
  development history; the private repository keeps it.
- Later slices that change a decision here update this ADR in the same
  pull request.
