# B1: LocalNet GitHub Action evaluation

- Status: Proposed
- Date: 2026-11-24
- Tags: localnet, ci, v0.2, spike

Evaluation only, for product v0.2. It proposes no workflow, `ci.sh`, pin or dependency change,
and it does not adopt the Action. Evidence below was read from public sources on 2026-11-24.
This evaluation did not run Docker, a JDK, or the Action, and it did not contact the maintainer.

## Question

Can canton-dx use the public composite Action `peacefulstudio/canton-localnet` to boot a real
Splice LocalNet in GitHub Actions, and should it? Compared with the `dpm sandbox` path already
used by the `sdk` job, what are the license, pin, resource, cost and supply-chain facts, and is
the recommendation adopt, defer or reject?

## What LocalNet is

LocalNet is the upstream Docker Compose topology for a local Canton Network: typically a Super
Validator, additional validator participants, PostgreSQL, Splice apps (wallet, Scan, validator
APIs) and web UIs behind a gateway. It is a development and test environment, not a production
network. The canonical compose tree lives under `cluster/compose/localnet` in the Splice
repository (official overview:
[LocalNet Development](https://docs.canton.network/appdev/modules/m5-localnet-development)).

`dpm sandbox` is a different tool: a single-participant ledger started as a local process, with
no Docker and no Splice apps. This repository already uses it in the `sdk` job
(see [ADR 0007](../adr/0007-sandbox-backend.md) and [spike S4](S4-sandbox-backend.md)).

The Action under review wraps a vendored copy of that compose stack plus a Go CLI, and boots it
inside a caller workflow.

## Verified facts

### Project and versions

| Item | Value | Source |
|---|---|---|
| Project | `peacefulstudio/canton-localnet` (public; default branch `dev`) | [repository](https://github.com/peacefulstudio/canton-localnet) |
| Evaluated release | `v0.10.2-1`, published 2026-11-17T10:53:31Z, marked immutable | [release](https://github.com/peacefulstudio/canton-localnet/releases/tag/v0.10.2-1) |
| Release commit | `742e26f7080491340664e9586e7e96302687cb76` (lightweight tag object type `commit`) | `git/ref/tags/v0.10.2-1` |
| Vendored Splice | 0.10.2, compose tree at `hyperledger-labs/splice` `e214318836feb7cee420dee33e85c7a6abbc7c04` | `compose/splice.sha`, `compose/links.csv`, `compose/.env.defaults` |
| Canton inside that stack | 3.7.3 | release notes and `docs/public/github-action.md` at the tag |
| Default protocol version | 37 | same Action doc |
| Image tag | `IMAGE_TAG=0.10.2` (`SPLICE_VERSION` in `compose/.env.defaults`) from GitHub Container Registry (GHCR) `ghcr.io/digital-asset/decentralized-canton-sync/docker/` (`IMAGE_REPO` in `compose/modules/localnet/compose.env`) | those two files at the tag |
| CLI module | Go 1.26 (`github.com/peacefulstudio/canton-localnet/cli`) | `cli/go.mod` at the tag |

The release notes also say the Daml SDK in this stack remains 3.5.2 (unchanged from
`v0.10.1-2`). That figure was not independently re-checked against the image contents (no image
pull). This repository pins Daml SDK 3.7.4 and dpm 1.1.3 in `tooling/versions.env`.
Compatibility of our DARs and tests with the 3.7.3 ledger (and with any 3.5.2 SDK still in the
stack) is deferred to a later, separately approved trial (open question 4).

### License

- The Action, CLI and repository `LICENSE` are Apache License 2.0. Copyright 2026
  Peaceful Studio OÜ (`NOTICE`, `action.yml` SPDX).
- GitHub's license API reports `Apache-2.0`.
- `NOTICE` states that vendored compose content under `compose/modules/` comes from
  `hyperledger-labs/splice` (Copyright Digital Asset (Switzerland) GmbH and/or its
  affiliates; originally also Digital Asset's `cn-quickstart`) and is Apache License
  2.0 or 0BSD per the SPDX identifier on each vendored file.

This is compatible with this repository's Apache License 2.0 in principle. A formal intake still
has to record the vendored 0BSD files and the Digital Asset image terms; those were not re-read
file-by-file here.

### Maintainer and activity

The repository was created 2026-06-07. Releases have been regular from at least `v0.7.5-1`
(2026-09-02) through `v0.10.2-1` (2026-11-17), each an immutable GitHub release. The public
commit history is active (human commits plus a release bot). As of 2026-11-24 the API reported 4
stars, 0 forks and 1 open issue. It is a small, single-organization project, not an official
Digital Asset or Canton Foundation Action.

A public forum post on 2026-11-17 (Canton forum thread 9530) describes the Action and states
that the Canton Rust SDK runs its LocalNet suite on it nightly. URL:
https://forum.canton.network/t/spin-up-a-full-canton-localnet-in-your-github-actions-ci-in-one-step/9530
That external use was not independently audited here.

`SECURITY.md` at the tag gives a reporting address and process, and states that demo credentials
are public (see Risks). The supported-versions table in that file still says `unreleased`, which
is stale relative to the tagged releases.

### Pinning (commit SHA and checksums)

The consumer contract in `docs/public/github-action.md` at `v0.10.2-1` asks callers to pin the
full 40-character commit of the release tag, and to bump the boot Action and the teardown Action
together. A tag can be moved; a SHA cannot. Proposed pin:

```
uses: peacefulstudio/canton-localnet@742e26f7080491340664e9586e7e96302687cb76 # v0.10.2-1
uses: peacefulstudio/canton-localnet/teardown@742e26f7080491340664e9586e7e96302687cb76 # v0.10.2-1
```

The `cli` input has two modes:

- `source` (default): `go build` from the Action's own checkout (`github.action_path`).
  This is the mode that works with a SHA pin.
- `release`: download the release asset matching `github.action_ref` and verify it
  against that release's `checksums.txt` (and, in this tag's `action.yml`, a build
  provenance attestation). This mode is valid only when `uses:` is pinned to a
  literal tag. A SHA pin makes `action_ref` the SHA, so `cli: release` fails closed.
  This repository's existing workflows pin third-party Actions by full SHA, so a
  future job should use `cli: source`.

`checksums.txt` for `v0.10.2-1` (linux-amd64 CLI, the asset a Linux runner would take
if `cli: release` were used):

```
d8595c174ea7d100d96bc8959aeab0c1c5d2da901815c7b8ef27174cd874f178  ./canton-localnet-0.10.2-1-linux-amd64
```

The same file also lists darwin-amd64, darwin-arm64, linux-arm64, windows-amd64 and the `.nupkg`
testing asset; those sha256 values were checked against `checksums.txt` at the tag and are not
needed for the SHA-pin / `cli: source` path.

`cli: source` still pulls two nested Actions, already SHA-pinned in `action.yml` at this tag:
`actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e` (v7.0.0) and
`actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9` (v7.0.2, diagnostics on
failure). Those would need their own intake rows before first use.

Container images are only partly digest-pinned. At this tag,
`compose/modules/localnet/compose.env` pins Postgres 18.6-trixie and nginx 1.30.6-alpine-slim by
tag plus sha256, and `compose.yaml` pins `busybox:1.38.0` and `swaggerapi/swagger-ui:v5.34.1` by
digest. Keycloak, on by default (`AUTH_MODE=oauth2`), is digest-pinned in
`compose/modules/keycloak/compose.env` as
`26.6.1@sha256:dea26401d06341095cc4ea9d66896200b55de5ca1daa1d2fcbe58493afa6e0ad`. Optional
Participant Query Store (PQS) and observability images are digest-pinned too
(`compose/modules/pqs/compose.env` and `compose/modules/observability/compose.env`). The Splice
images (`canton`, `splice-app`, `wallet-web-ui`, `ans-web-ui`, `sv-web-ui`, `scan-web-ui`) and
the locally built `localnet-console` use the shared mutable tag `${IMAGE_REPO}*:${IMAGE_TAG}`
(0.10.2). Upstream Splice compose has the same shape: one `IMAGE_TAG` cannot carry six different
digests.

### Runner, time, disk and secrets

The Action requires a Linux x86_64 runner with Docker and Docker Compose. It is tested on
GitHub-hosted `ubuntu-latest` and `ubuntu-26.04`, and on self-hosted runners with rootless
Docker. arm64, macOS and Windows are untested. Only one LocalNet per Docker daemon (fixed
container names, network and host ports). Ports are published on `127.0.0.1` by default
(`HOST_BIND_IP`).

Documented memory: the stack peaks near 7.6 GiB and "starves a 2 vCPU / 8 GB runner". The
contract asks for 4 vCPU and 16 GB, "such as the standard `ubuntu-latest` runner of a public
repository or a larger runner" (Action doc, "Runner requirements", same `github-action.md` at
the tag). The forum post says the same.

Official GitHub-hosted standard Linux runners
([reference](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)):

| Repository visibility | Label such as `ubuntu-latest` / `ubuntu-24.04` | CPU | RAM | Listed storage |
|---|---|---|---|---|
| Public | standard | 4 vCPU | 16 GB | 14 GB SSD |
| Private | standard | 2 vCPU | 8 GB | 14 GB SSD |

This repository is private, and the `sdk` job already uses `ubuntu-24.04`. On a standard private
runner the Action's own docs say the boot is under-resourced. Public-runner size is not a reason
to change visibility.

GitHub documents that 4-vCPU Linux x64 larger runners bill at USD 0.012 per minute, and that
larger runners are available only to organizations and enterprises on GitHub Team or GitHub
Enterprise Cloud
([Actions runner pricing](https://docs.github.com/en/billing/reference/actions-runner-pricing)).
Whether this organization's plan includes them is unverified.

The default boot budget is 15 minutes (`timeout`), covering pre-boot cleanup, `up` (one retry)
and wait-ready. Public evidence that `v0.10.2-1` at `742e26f70804` actually boots, from the
project's `action-selftest` run
[44067604245](https://github.com/peacefulstudio/canton-localnet/actions/runs/44067604245) on
2026-11-17 (public repository, so 4 vCPU / 16 GB):

| Job | Runner | Boot step | Teardown step |
|---|---|---|---|
| T2, validators `a,c` + PQS | `ubuntu-latest` | 256 s | 16 s |
| T2, validators `a,c` + PQS | `ubuntu-26.04` | 299 s | 19 s |
| T4, masking-probe (real boot) | `ubuntu-latest` | 373 s | 18 s |

Those figures do not apply to a 2 vCPU / 8 GB private runner, and they are not a measurement on
this repository.

Disk is unverified for this Action. Official standard runners list 14 GB of storage; public and
private SKUs can have more free space in practice, but the published listed size is 14 GB. Image
and volume sizes were not measured here (no pull). A related but different toolkit (Canton
DevKit) documents about 20 GB free disk for Splice images and volumes
(https://bitdynamics-ab.github.io/canton-devkit/getting-started/). Separately, DevKit warns that
on private `ubuntu-latest` runners (8 GB RAM) `up` may start while Splice onboarding does not
finish (https://bitdynamics-ab.github.io/canton-devkit/reference/limitations/); that is a memory
warning, not a disk measurement, and it is not a measurement of this Action. The disk fit
remains an open question.

No repository secrets are required to boot. The Action needs no checkout of its own repository
and no GitHub App token. It passes `github.token` into `action/resolve-cli.sh` (used at least by
`cli: release`). It writes endpoints and credentials to `$GITHUB_ENV` with `::add-mask::` on
secrets, and never to `$GITHUB_OUTPUT`. Demo credentials are fixed and public (Keycloak admin,
Postgres superuser, OAuth2 client secrets, wallet passwords). Anyone who can reach a published
port can use them. The Action fails closed if a job-level `CANTON_LOCALNET_*_CLIENT_ID` or
`_CLIENT_SECRET` override disagrees with those demo values. JWT tokens, when minted, last 300
seconds; callers must refresh. The Action documents that masking does not follow a secret into a
file, summary or in-process log the caller's own step writes.

## What it would replace in the sdk job

Nothing in the current `sdk` job should be replaced.

`.github/workflows/ci.yml:63-116` defines job `sdk` (timeout 50 minutes, sandbox step 20
minutes, `ubuntu-24.04`). It installs Temurin JDK `21.0.13.1+2`, dpm 1.1.3 and Daml SDK 3.7.4
(Open Container Initiative (OCI) digests pinned and checked before and after install), builds
`daml/m0-smoke`, and runs `./ci.sh sandbox-smoke sandbox-s4` behind a stop-commands fence. That
path has no Docker. Spike S4 showed two `dpm sandbox` instances ready in about 62 s on
`ubuntu-24.04`. Those steps prove the pinned toolchain and the single-participant lifecycle in
ADR 0007. Pins themselves live in `tooling/versions.env`.

The Action boots a different stack (Canton 3.7.3, Splice 0.10.2, Keycloak, validator apps, Scan)
and does not install or exercise our 3.7.4 SDK pin. A future v0.2 job would sit *beside* `sdk`,
for tests that need more than one participant, OAuth2, Splice apps, the Scan / token-standard
registry, or Amulet funding (`canton-localnet tap`). The `go`, `dco` and `depcheck` jobs are also unaffected. The marketplace
`dependency-review` job was dropped on `main` at `bf11d33` after `depcheck` was
green. `depcheck` (`.github/workflows/ci.yml:124-144`) remains the local policy
and govulncheck job and was green on this evaluation's head `137dd433`.

## Supply-chain risks

1. **Third-party composite Action in the job context.** Composite steps run on the caller runner
   with access to that job's `github.token` and any secrets the job can see. The pin must be a
   full SHA. Moving tags, `@dev` or `@v0` must never be used.
2. **Mutable Splice image tags.** Most Splice images are pulled by a shared `IMAGE_TAG`, not a
   per-image digest. A retag at the registry could change what CI runs without a version bump. A
   later vet may record running digests, but adoption must not proceed on the mutable shared
   `IMAGE_TAG=0.10.2`.
3. **`cli: release` and SHA pins do not combine.** This repository's pin style therefore builds the
   CLI from the pinned tree (`cli: source`) and also takes `actions/setup-go` as a transitive
   dependency.
4. **`cli: source` still fetches at boot.** `actions/setup-go` installs the Go 1.26 toolchain from
   `cli/go.mod` (not this repository's 1.27.4 pin), and `go build` in `action/resolve-cli.sh`
   has no `cli/vendor/` directory, so modules can come from the proxy. Those fetches need intake
   with `setup-go`. At this tag the Action and its workflows have no `pull_request_target` and
   no `curl|sh`.
5. **Public demo credentials.** Safe only on loopback or behind a firewall, and never against real
   assets. CI logs, diagnostics artefacts and job summaries must not print `_CLIENT_SECRET`,
   `_JWT` or PQS URLs. The project's own selftest checks masking; a consumer job still has to
   obey the same rule, including existing log-fence practice.
6. **Small maintainer surface.** A single organization, a short public history, and no official
   Foundation ownership. A security review of the Action tree at `742e26f70804`, the nested
   Actions, and the image set is required before first use. The supported-versions table in
   `SECURITY.md` is stale.
7. **Version skew with our pin.** Canton 3.7.3 (and a release-note claim of Daml SDK 3.5.2) versus
   dpm 1.1.3 / SDK 3.7.4 here.
8. **Diagnostics artefacts** (7-day retention) are intended to omit secrets; a vet should confirm
   that under our log and artefact rules.
9. **Third-party images and compose.** Postgres, nginx, Keycloak, busybox, swagger-ui and Digital
   Asset GHCR images are part of the boot and need intake alongside the Action itself.

## Options

| Option | What it gives | When it is enough |
|---|---|---|
| 1. Keep `dpm sandbox` only | All current v0.1 tests; no new tool. Risk: no multi-validator, Amulet, Scan or OAuth2 coverage. Cost: $0 added. | Until those tests exist |
| 2. Candidate after a vet: this Action as a *new* job | A real multi-participant LocalNet in CI, language-neutral env contract, public boot evidence on 4 vCPU / 16 GB. Risks: unproven runner fit on a private repo; mutable image tags; version skew; third-party composite Action. | After the vet gates below, when multi-validator, Amulet or token-standard tests are actually scheduled |
| 3. Wait for an official DevKit LocalNet Action | Might align with `dpm localnet` and a `devkit` env dialect. This Action's `dialect: devkit` is not supported yet and fails closed. Cost: $0 until something ships. | If those tests can wait and a DevKit Action becomes pin-able |
| 4. Vendor compose and drive it ourselves | Full control of pins and resource flags. Risk: we would take on compose, health, credentials and teardown; more work, same Docker resource problem. Cost: same runner cost as option 2, plus maintenance. | Only if option 2 fails a vet and LocalNet is still required |

Option 3 notes: a Dev Fund proposal (#935)
(https://github.com/canton-foundation/canton-dev-fund/pull/935) was approved on 2026-11-20; this
evaluation did not find a shipped, pin-able consumer Action to compare. Waiting has delay risk
and no current pin.

Cost of option 2: private standard minutes are USD 0.006/min after the included allowance (plan
unverified), but that SKU is 2 vCPU / 8 GB and is documented as too small. A Linux 4-core larger
runner is USD 0.012/min if the plan offers larger runners. Public standard runners are free, but
changing visibility is a separate decision and is not recommended here. A roughly 5–7 minute
boot plus tests would add minutes on every run of that job.

Simpler than all of 2–4: do nothing new in CI until a multi-validator or Canton Coin test is
written. Option 1 is the default until then.

## Draft INTAKE row

Draft only. Not a scan, not an approval, and not an instruction to install or add a workflow.

| Field | Value |
|---|---|
| Date (UTC) | 2026-11-24 |
| Requester | canton-dx maintainers |
| Item | `peacefulstudio/canton-localnet` composite Action, plus `.../teardown` |
| Version | `v0.10.2-1` |
| Commit SHA | `742e26f7080491340664e9586e7e96302687cb76` |
| linux-amd64 CLI sha256 | `d8595c174ea7d100d96bc8959aeab0c1c5d2da901815c7b8ef27174cd874f178` (used only if `cli: release`; SHA-pin path uses `cli: source`) |
| License | Apache License 2.0; `NOTICE` also records vendored Splice Apache License 2.0 / 0BSD files |
| Source | https://github.com/peacefulstudio/canton-localnet |
| Purpose | Candidate v0.2 CI job to boot a multi-validator Splice LocalNet |
| Pin | `uses: peacefulstudio/canton-localnet@742e26f7080491340664e9586e7e96302687cb76 # v0.10.2-1` and the same SHA for `.../teardown`; `cli: source` |
| Nested Actions | `actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e` (v7.0.0); `actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9` (v7.0.2) — each needs its own row if not already intaken |
| Images | GHCR Splice tag `0.10.2` (not digest-pinned); digest-pinned Keycloak `26.6.1@sha256:dea26401d06341095cc4ea9d66896200b55de5ca1daa1d2fcbe58493afa6e0ad`; digest-pinned Postgres, nginx, busybox, swagger-ui as in `compose.env` / `compose.yaml` at the tag; optional PQS and observability images also digest-pinned in their module `compose.env` files |
| Scan | Not run. This row is a draft. |
| Rollback | Not installed; no rollback required. If a later workflow adds these pins, delete those `uses:` lines and drop the job. |
| Approval | pending owner yes |
| Status | Draft. Do not install, fork, or add to a workflow on the strength of this document. |

## Recommendation

**Defer.** That is not a reject. Keep the current `sdk` job and `dpm sandbox` as the
default. Treat `peacefulstudio/canton-localnet` at `v0.10.2-1`
(`742e26f7080491340664e9586e7e96302687cb76`) as the v0.2 candidate for a *separate*
LocalNet job after a vet, because it is already a public, Apache License 2.0,
SHA-pinnable Action with a documented env contract, loopback ports, paired teardown,
and a measured public-runner boot of about four to six minutes. It is a better first
candidate than writing our own compose driver.

Do not add it to any workflow, and do not change `ci.sh` or dependencies, until all of the
following have happened:

1. A security review of the Action tree at that SHA, the nested Actions, and the image set, with
   intake rows completed (this draft is not that review).
2. A later, separately approved trial on the *runner class this private repository would actually
   use*, measuring memory, free disk before and after the pull, boot and teardown time, and log
   / artefact hygiene. The public selftest is not that trial.
3. SHA pins for boot and teardown, digest pins for Splice images, `cli: source`,
   least-privilege job permissions, and a rule that caller steps never print
   exported secrets.
4. An answer to the version-skew question (our SDK 3.7.4 versus the stack's Canton 3.7.3).
5. An explicit owner yes for the trial and, separately, for any workflow change. Changing
   repository visibility to obtain a free 4 vCPU / 16 GB public runner is not recommended and is
   not implied by this document.

If the trial cannot be given a 4 vCPU / 16 GB runner, or disk does not fit, stay on option 1
(and optionally re-evaluate option 3) rather than forcing the stack onto the standard private
SKU.

## Open questions

Maintainer answers recorded here do not change the five gates above. Questions 1,
5 and 7 are owner decisions and remain pending. This document does not invent a
scope for them.
Questions 2–4 are deferred to a later, separately approved trial and version-skew
check; they are not merge blockers for this evaluation.

1. Does this organization's GitHub plan include 4 vCPU / 16 GB (or larger) hosted runners for a
   private repository? Larger runners are documented as Team / Enterprise Cloud only.
   **Owner decision pending.** Changing repository visibility to obtain a public 4 vCPU /
   16 GB runner is not recommended (see the runner section and gate 5 above).
2. Do the Splice images and volumes fit in the runner's *listed* 14 GB, and what are the actual
   pulled sizes for tag 0.10.2?
   **Deferred** to a later, separately approved trial. Not a merge blocker for this
   evaluation.
3. Will the stack reach ready on the runner class we would use (memory, disk and minutes), with
   `validators: a` only and with any extra profiles (PQS, multi-sync, observability)?
   **Deferred** to a later, separately approved trial. Not a merge blocker for this
   evaluation.
4. Can our 3.7.4 DARs and tests talk to this 3.7.3 LocalNet, and what does the release-note "Daml
   SDK 3.5.2" claim mean for us?
   **Deferred** to a later, separately approved trial and version-skew check. Not a merge
   blocker for this evaluation.
5. When is the first multi-validator, Amulet or token-standard test actually scheduled, so a new
   job would have work to do?
   **Owner decision pending.** Until that work exists, option 1 (`dpm sandbox` only) stays
   the default.
6. Must Splice image tags be digest-pinned before any adoption?
   **Yes.** Splice images must be digest-pinned before any adoption. A later vet may record
   running digests, but adoption must not proceed on the mutable shared `IMAGE_TAG=0.10.2`.
7. What included Actions minutes remain, and what billing alert applies, before a 5–15 minute extra
   job is added? The plan tier is unverified.
   **Owner decision pending.**
8. If a DevKit consumer Action ships, should this evaluation be reopened before a workflow is
   added?
   **Yes.** If a pin-able DevKit consumer Action ships before any workflow is added, reopen
   this evaluation first.

## Confirmation

- License, maintainer activity, commit SHA, CLI checksums, and pin method are
  recorded above.
- The Action would not replace the `sdk` job (`.github/workflows/ci.yml:63-116`);
  it would only be a future adjacent job.
- Supply-chain risks and a draft intake row are recorded.
- The recommendation is defer. The Action remains a candidate after a vet,
  with reasons, costs and simpler alternatives.
- This change set is the present document only.
