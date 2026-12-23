# Architecture and Spike Design Decisions (2026-11-25)

**Who this is for / You will need.** Contributors and maintainers reading or implementing the design baselines for Canton `v3.7.4` and `dpm` `1.1.3`.

- Status: Accepted (design record; implementation and Continuous Integration (`CI`) spike runs tracked separately)
- Date: 2026-11-25
- Tags: architecture, spikes, s1, s2, s3, s5, s6, observer, daml-lf, c-07

This note records seven architecture decisions grounded in Canton `v3.7.4` and `dpm` `1.1.3` ([`tooling/versions.env`](../../../tooling/versions.env)). Pending Architecture Decision Records (`ADR`s, in `docs/adr/`) are left untouched here so this record stays conflict-free while `0001`–`0006` land. Follow-up reconciliations for `ADR 0003`, `ADR 0004`, and [ADR 0009](../adr/0009-choice-arg-visibility.md) are noted below.

## 1. S3: Per-run JWT audience, <= 5 min lifetime, env-injected secret

- **Decision:** Sandbox authentication in spike S3 and the planned per-party ledger-observation layer (`internal/observe/`, **Planned**) mints audience-based HMAC-SHA256 JSON Web Tokens (`JWT`). Each token sets `aud` to an explicit per-run `target-audience` and `sub` to the user ID, uses a short `exp` expiry, and runs with Canton `max-token-life <= 5m`.
- **Secret handling:** The per-run HMAC secret is supplied only via environment-variable substitution into a generated Human-Optimized Config Object Notation (`HOCON`) config file. The file on disk holds the environment-variable placeholder, never the secret literal. The secret is never passed on command-line `argv`, written into committed config, or echoed to logs.
- **Verification / tests:** Spike S3 must test four token cases against `dpm sandbox` `3.7.4`: (1) no `aud` (must be rejected on `3.7.4`, a negative case for corpus case **C-12**, the confused-deputy guard verifying that observation credentials are narrowly scoped and read-only), (2) wrong `aud`, (3) expired token, and (4) valid audience-scoped token. This requires configurable runner `UserID` plumbing.

## 2. S1: Separate prepare user, read-only prepare expected 200, negative submit test

- **Decision:** Canton `v3.7.4` JSON OpenAPI documents `POST /v2/interactive-submission/prepare` as requiring `readAs` scope (not `actAs`) for the submitting party. Accordingly, the S1 test matrix expects HTTP `200` (not `403`) for a `CanReadAs`-only user calling `prepare`, to be verified in the S1 `CI` run.
- **Privilege separation:** Because `prepare` runs interpretation and returns the full prepared transaction tree (which can include ancestor or disclosed contract data beyond ordinary party reads), per-party observation users remain strictly `CanReadAs`-only. Tier 1 (`T1`, `cdx dry-run`) uses a **separate prepare user**.
- **Required negative test:** Add a `C-12` negative test confirming that a `CanReadAs`-only observation user **cannot** `execute` or `submit` commands (expected HTTP `403`), while recording the status code returned for `prepare`.

## 3. S5: Time control out of v0.1; later via `dpm script` subprocess

- **Decision:** Ledger time control (`--static-time` or advancing the ledger clock) is kept **out of scope for v0.1**. No Ledger API gRPC client (`TimeService` or `google.golang.org/grpc`) is added to the v0.1 dependency set.
- **Future path:** If time control is added post-v0.1, prefer delegating to `dpm script --static-time` as a subprocess rather than introducing a gRPC transport alongside the hand-written JSON Ledger API v2 HTTP client.
- **Note for S5:** Static time freezes ledger time for all scenarios sharing a per-suite sandbox, and Canton `3.7.4` rejects `min_ledger_time_*` more than 5 minutes ahead (`INVALID_FIELD`).

## 4. S6: `dpm` component validation via `--dry-run` + local path; standalone binary default

- **Decision:** Spike S6 validates `dpm` component packaging using (1) `dpm publish component --dry-run` for manifest validation and (2) a **local-path component** that requires no container-registry image intake.
- **v0.1 distribution:** The **standalone `cdx` binary** remains the v0.1 default distribution mechanism.
- **Deferred:** Open Container Initiative (`OCI`) and public GitHub Container Registry (`GHCR`) component publishing is deferred to a later release milestone that requires separate maintainer approval before publishing packages to a public registry. Watch upstream `dpm` proposals (`#303` signed artifacts, `#338` local component versions in `componentsV2`).

## 5. S2: Request hashing scheme V2, fail closed on V4 and unknown, test V2 and V3

- **Decision:** Spike S2 and `cdx dry-run` explicitly request `HashingSchemeVersion` **V2** in `prepare` calls (`V2` is the `3.7.4` default; `V1` is unsupported).
- **Fail-closed policy:** The decoder rejects **`V4`** (development-protocol-only), any unknown `HashingSchemeVersion` enum value, and any non-empty unknown fields or unknown node variants (such as Daml-LF dev `external_call_results`).
- **Tests:** Golden fixtures on the `3.7.4` pin must cover both **V2** and **V3** payloads, plus a negative test with a hand-built V4 / `external_call_results` payload. Supply-chain tools for this decoder remain planned. `google.golang.org/protobuf` `v1.36.12` is already allowlisted in [`tooling/deps-policy.txt`](../../../tooling/deps-policy.txt), but it is not yet a Go module dependency: `go.mod` has no third-party `require` block, and there is no `go.sum`. `buf` is not present in `CI` or under `tooling/`. Both still need security review and supply-chain intake before they are added.

## 6. Observer paged reads: Always set `endOffsetInclusive` = recorded ledger end and page until empty token

- **Decision:** In the planned ledger-observation layer (`internal/observe/`, **Planned**) and [ADR 0009](../adr/0009-choice-arg-visibility.md) completeness rules, every `POST /v2/updates/get-updates-page` read MUST set `endOffsetInclusive` equal to the recorded post-step ledger end (`after`), and repeat requests with `pageToken` until `nextPageToken` is empty.
- **Why:** Per Canton `3.7.4` OpenAPI, omitting `endOffsetInclusive` on an ascending paged updates query puts the endpoint in tailing mode so `nextPageToken` remains populated.
- **Secondary check:** Earlier completeness wording required an observation stream to reach the recorded `after` offset via either an event or an offset checkpoint so extra ledger events would not perturb the scenario. Because JSON paged reads terminate via an empty `nextPageToken` on a bounded `endOffsetInclusive` query rather than stream offset checkpoints, `highestPageOffsetInclusive >= endOffsetInclusive` is retained as a secondary consistency check rather than replacing the empty-`nextPageToken` termination rule. This updated rule should be reflected in the wording of pending ADRs `0003` and `0004` when they land. [ADR 0009](../adr/0009-choice-arg-visibility.md) already records the empty-`nextPageToken` termination rule.

## 7. Pin Daml-LF `--target=2.3`; corpus case C-07 (contract-key lookup: `by_key` / `QueryByKey`) redesign tracked in #41

- **Decision:** Pin `--target=2.3` explicitly in `daml/*/daml.yaml` (`build-options`) so a future Software Development Kit (`SDK`) default change cannot silently alter compiled package IDs or golden fixtures.
- **Contract-key semantics:** Since Canton `3.5.1`, contract keys require Daml-LF `>= 2.3` (`2.3` is the default since `3.6.1`). Keys are **non-unique**, and negative lookups (`lookupByKey` returning `None`) are **not validated** by other participants.
- **C-07 tracking:** Corpus case **C-07** remains gated `inconclusive` (`UNVERIFIED-SEMANTICS:C-07`) in v0.1 per [ADR 0009](../adr/0009-choice-arg-visibility.md). The v0.2 redesign under non-unique key semantics is tracked in issue `#41`.
