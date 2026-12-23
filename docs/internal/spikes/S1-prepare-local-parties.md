# S1: Interactive-submission prepare with local parties

- Status: Resolved (GO) — M3 S0 CI spike, 2026-12-13; readAs-only rows deferred (sandbox auth off)
- Date: 2026-11-25
- Tags: prepare, dry-run, t1, ledger-api, spike
- **Who this is for:** Contributors and Continuous Integration (`CI`) maintainers. **You will need:** `dpm` `1.1.3` and Daml Software Development Kit (`SDK`) `3.7.4` ([versions.env](../../../tooling/versions.env)).

This spike decides whether `cdx dry-run` can interpret a single command before it is committed (Tier 1, `T1`) on the disposable sandbox. That path stays blocked until this design is confirmed on the pinned SDK.

Cites below to the shipped Canton 3.7.4 API use `canton-open-source-3.7.4-api.tar.gz` (sha256 `de0d5968dba1fec983979a63bd9fab2d970a46d44f813ddfecf91745e0dadc8e`, `info.version` `3.7.4`). Behavior cites from `digital-asset/canton` `release-line-3.7` use `a027553cead0265a9cfaccd40f2691cb17ae5d32` (`VERSION` `3.7.5-SNAPSHOT`; the public `v3.7.4` tag reports `3.8.0-SNAPSHOT`).

## Result (M3 S0 CI spike, 2026-12-13)

**Verdict: GO.** `POST /v2/interactive-submission/prepare` interprets commands for ordinary local parties on the auth-off `dpm` `1.1.3` / SDK `3.7.4` sandbox over JSON. No external party is needed, and prepare commits nothing. The fallbacks below (throwaway external party, `dpm trace prepare`) are not needed.

Source: CI run `49176394370` (job `sdk`, step `./ci.sh prepare-spike`, script [prepare_spike.py](../../../tooling/spike/prepare_spike.py)), captured at 2026-12-13T23:42:55Z. The exact requests, responses, verdicts and provenance are committed under [internal/prepared/testdata/real/sdk-3.7.4](../../../internal/prepared/testdata/real/sdk-3.7.4/README.md). Ledger end was 17 before and after every call and after a 3-second settle. The spike never called execute or submit.

| Row | Request | Result | Verdict |
|---|---|---|---|
| Local single `actAs` | Alice acts; create `Smoke:Note` (owner Alice, reader Bob); V2 requested | HTTP `200`; `preparedTransaction` (1004 bytes decoded), 32-byte `preparedTransactionHash`, `hashingSchemeVersion` V2, `costEstimation` present, `hashingDetails` null (no `verboseHashing`) | **PASS** |
| Multi-`actAs` | Alice and Bob act; same create; V2 | HTTP `200`; both party ids present in the prepared payload | **PASS** |
| Interpretation failure: missing authorization | Only Bob acts on a create whose signatory is Alice | HTTP `400`, code `DAML_AUTHORIZATION_ERROR` (asserted exactly) | **PASS** |
| Malformed contract id | Exercise `Archive` on a non-suffixed V1 id | HTTP `400`, code `COMMAND_PREPROCESSING_FAILED` (asserted exactly). The id is rejected during preprocessing, before any lookup, so this is not a `CONTRACT_NOT_FOUND` case | **PASS** |
| V3 requested | as single `actAs` | HTTP `200`, V3 returned | OBSERVED |
| No scheme requested | as single `actAs` | HTTP `200`, V2 returned (default V2 confirmed) | OBSERVED |
| V4 requested | as single `actAs` | HTTP `200`, V4 returned (the sandbox runs a protocol version that allows V4; the decoder must still reject V4) | OBSERVED |
| External party `actAs` | not run | not needed: local parties work | NOT RUN |
| `readAs`-only `prepare` | not run | not verifiable without sandbox auth; deferred to the sandbox-auth follow-up and #72 (plan finding M-1) | DEFERRED |
| `readAs`-only execute or submit | not run | not verifiable without sandbox auth; deferred to the sandbox-auth follow-up and #72 (plan finding M-1) | DEFERRED |

**Request shape finding:** the 3.7.4 JSON API rejects a prepare body that lacks `synchronizerId` or `packageIdSelectionPreference` with HTTP `400` "Invalid value for: body (Missing required field ...)", even though the shipped OpenAPI marks both optional (CI run `49173483398`). `cdx dry-run` must send both: the synchronizer id from `GET /v2/state/connected-synchronizers?party=...`, and `[]` for the preference. `userId` was a separate prepare user (`cdx-s0-prepare`, `CanActAs` Alice and Bob), never an observation user.

## Question

Does the Ledger Application Programming Interface (`API`) endpoint `POST /v2/interactive-submission/prepare` interpret commands for ordinary **local parties** (parties hosted directly on the participant without an external signing key) on the `dpm` `1.1.3` sandbox with SDK `3.7.4`, via JavaScript Object Notation (`JSON`) or gRPC, and does a `CanReadAs`-only user (read permission only) receive HTTP `200` on `prepare` for an `actAs` (acting) party?

## Hypothesis

- **Local parties (no external party required for `prepare`):** `prepare` (interpreting a Daml command without committing it to the ledger) accepts ordinary local parties via JSON `POST /v2/interactive-submission/prepare` without requiring an **external party** (a party backed by an off-participant signing key). Live sandbox behavior remains `to verify`. Canton `release-line-3.7` (`a027553cead0265a9cfaccd40f2691cb17ae5d32`) conformance test `ISSPrepareSubmissionRequestBasic` allocates `SingleParty` and calls `prepare` (`community/ledger-test-tool/src/main/scala/com/daml/ledger/api/testtool/suites/v2_2/InteractiveSubmissionServiceIT.scala#L58-L76`). `SingleParty` is a non-external allocation (`community/ledger-test-tool/src/main/scala/com/daml/ledger/api/testtool/infrastructure/Allocation.scala#L50-L52`). The matching `execute` test `ISSPrepareSubmissionExecuteBasic` allocates `SingleExternalParty` (`InteractiveSubmissionServiceIT.scala#L227-L229`). The shipped OpenAPI states that `execute` requires a signature from the submitting external party (`json-api/ledger-api/openapi-3.7.4.yaml:2064`). Execute with a local party was not found (`to verify`).
- **Response encoding and defaults:** `preparedTransaction` and `preparedTransactionHash` are JSON strings in the shipped OpenAPI (`openapi-3.7.4.yaml:6068-6087`). The gRPC fields are a `PreparedTransaction` message and `bytes` (`protobuf/ledger-api/com/daml/ledger/api/v2/interactive/interactive_submission_service.proto:283,289`, same asset). The JSON Ledger API encodes those `protobuf.ByteString` fields with `java.util.Base64.getEncoder` (`digital-asset/canton@a027553cead0265a9cfaccd40f2691cb17ae5d32:community/ledger/ledger-json-api/src/main/scala/com/digitalasset/canton/http/json/v2/JsSchema.scala#L408-L411`). Decode the Base64 payload in [S2](S2-prepared-tx-decode.md). `hashingSchemeVersion` defaults to `HASHING_SCHEME_VERSION_V2`, and the enum is `UNSPECIFIED`, `V2`, `V3`, and `V4` (`openapi-3.7.4.yaml:6050-6063`). `V4` requires protocol version 36 or later (`:6054-6055`). Canton `3.7.4` supports protocol versions 36 and 37 (GitHub release `v3.7.4`, Compatibility table). Traffic cost estimation is enabled by default (`openapi-3.7.4.yaml:6036`). An unchanged ledger-end after `prepare` remains `to verify` live.
- **Read-only rights for `prepare`:** A user holding only `CanReadAs` (read permission for a party) can call `prepare` for that party in `actAs`. The shipped OpenAPI (`openapi-3.7.4.yaml:2028-2029`) states that this endpoint requires `readAs` scope for the submitting party when Ledger API user authorization is enabled. Lacking read rights maps `PERMISSION_DENIED` to HTTP `403` (`JsCantonError`, `to verify` live). The S1 CI run must verify HTTP `200` on the pinned SDK `3.7.4` sandbox.
- **Users stay purpose-separated:** Per-party **observation users** stay strictly read-only (used only for observation reads; see [S3](S3-sandbox-auth-canreadas.md)). `T1` (`cdx dry-run`) uses a **separate prepare user**, because `prepare` runs interpretation and returns the prepared transaction tree. That result is more than an observation read, so the observation user is not reused for `prepare`.

## Method

**Status: executed by the M3 S0 spike (see Result above).** In the CI `sdk` job (Temurin Java Development Kit `21.0.13.1+2`, `dpm` `1.1.3`, Daml SDK `3.7.4`), start one `dpm sandbox` using the verified flags from [S4](S4-sandbox-backend.md). Upload the `m0-smoke` Daml Archive (`DAR`, a compiled Daml package bundle) via `POST /v2/dars?vetAllPackages=true` ([api.go](../../../internal/ledger/api.go)), allocate two local parties via `POST /v2/parties`, and record `GET /v2/state/ledger-end`. Create a **separate prepare user** for the `T1` cases, distinct from each party's observation user.

The following command is `illustrative` and **pending CI** (not yet executed). The ready budget is 240 seconds, from [S4](S4-sandbox-backend.md):

```sh
# illustrative — not yet executed; ready budget 240 s, from S4
dpm sandbox --canton-port-file "$PORTFILE" --ledger-api-port 18701 \
  --admin-api-port 18702 --json-api-port 18706  # plus the other S4 port flags
# wait until ledgerApi appears in $PORTFILE, fail if not ready in 240 s
```

Run the five matrix cases against `POST /v2/interactive-submission/prepare` using `JsPrepareSubmissionRequest` from the shipped `3.7.4` OpenAPI (`openapi-3.7.4.yaml:5909-6063`: required `commandId`, `commands`, `actAs`; optional `userId`, `readAs`, `disclosedContracts`, `synchronizerId`, `packageIdSelectionPreference`, `hashingSchemeVersion`, `estimateTrafficCost`, `verboseHashing`, `minLedgerTime`, `maxRecordTime`, `prefetchContractKeys`, `tapsMaxPasses`). This spike sends exactly one command in `commands`. Set `hashingSchemeVersion` to `HASHING_SCHEME_VERSION_V2` explicitly (per the maintainers' v0.1 design decisions; live behavior `to verify`). Run the negative case against execute and submit. Re-check `ledger-end` to confirm zero commits after every `prepare` call. If JSON `prepare` unexpectedly rejects local parties, probe gRPC `InteractiveSubmissionService/PrepareSubmission` (`to verify`) and an onboarded external party.

## Test Matrix

| Case | Actor / User Rights | Expected Check (`to verify` on the live sandbox) |
|---|---|---|
| Local single `actAs` | 1 local party in `actAs`; separate prepare user; request `HASHING_SCHEME_VERSION_V2` | HTTP `200`; `preparedTransaction`, `preparedTransactionHash`, `hashingSchemeVersion`, `costEstimation` present; `ledger-end` unchanged |
| External party `actAs` | 1 onboarded external party; separate prepare user | HTTP `200`; optional baseline comparison (`prepare` does not require an external party, `to verify`) |
| Multi-`actAs` | 2 local parties in `actAs`; separate prepare user | HTTP `200`; both `actAs` parties preserved in decoded metadata |
| `readAs`-only `prepare` | User with `CanReadAs` only (the separate prepare user, not an observation user) | expected HTTP `200`; `preparedTransaction` present; `ledger-end` unchanged; the S1 CI run must verify it (`to verify`) |
| `readAs`-only execute or submit | Same `CanReadAs`-only user calls execute or submit | HTTP `403` on `POST /v2/interactive-submission/execute` (shipped 3.7.4 OpenAPI, same asset, `:2061-2063`: requires `actAs` or `executeAs` scope when Ledger API user authorization is enabled) and on `POST /v2/commands/submit-and-wait-for-transaction` ([api.go](../../../internal/ledger/api.go)); the live HTTP `403` and exact Canton error code are `to verify` |

## Pass / Fail Criteria & Fallbacks

- **Pass:** Local single-`actAs` and multi-`actAs` return HTTP `200` (or gRPC `OK`) with a non-empty `preparedTransaction`, a valid `hashingSchemeVersion`, and an unchanged `ledger-end` offset. The `readAs`-only `prepare` row is expected HTTP `200`; the S1 CI run must verify it (`to verify`). The same `CanReadAs`-only user is expected to receive HTTP `403` on execute and on submit (`to verify`).
- **Fail / Fallback:** If `prepare` unexpectedly rejects ordinary local parties, `cdx dry-run` may allocate a throwaway external party in the disposable sandbox for `T1`, or delegate `T1` to `dpm trace prepare` (subject to maintainer supply-chain intake for `dpm trace`; version `to verify`, not pinned in `versions.env`). The constraint is that dry-run must still interpret the command without committing ledger state.
- **Maintainer intake dependencies:** None for JSON over Go `net/http`. Switching to gRPC or `dpm trace` requires maintainer review in [deps-policy.txt](../../../tooling/deps-policy.txt) (`google.golang.org/grpc`) or [versions.env](../../../tooling/versions.env).

## Open CI Checks

- [x] Verify `POST /v2/interactive-submission/prepare` request and response behavior on the live SDK `3.7.4` sandbox (done: see Result; `synchronizerId` and `packageIdSelectionPreference` are required in practice).
- [x] Execute the auth-off matrix cases against a live `dpm` `1.1.3` sandbox with SDK `3.7.4` (done). The `readAs`-only rows are not verifiable without sandbox auth; deferred to the sandbox-auth follow-up and #72.
- [x] Confirm `ledger-end` offset is unchanged after every `prepare` call (done: 17 throughout, plus a settle re-check).
- [x] Record final `GO` or fallback decision in this file (`GO`, see Result).
