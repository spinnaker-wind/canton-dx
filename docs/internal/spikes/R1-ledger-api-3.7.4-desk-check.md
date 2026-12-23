# R1: JSON Ledger API v2 desk-check against Canton 3.7.4

- Status: Desk research — runtime unverified
- Date: 2026-11-25
- Tags: ledger-api, openapi, desk-research, spike
- **Who this is for:** Contributors and maintainers who change `internal/ledger` or plan the next client slices.
- **Pins this note was checked against** ([`tooling/versions.env`](../../../tooling/versions.env) at canton-dx `4a2ef600`): Daml Software Development Kit (`SDK`) `3.7.4`, `dpm` `1.1.3`, Temurin Java Development Kit (`21.0.13.1+2`), Go `1.27.4`.

Field-by-field check of the hand-written JSON Ledger API v2 client in [`internal/ledger/api.go`](../../../internal/ledger/api.go) against the OpenAPI that ships with Canton 3.7.4, plus the planned calls named in [ADR 0009](../adr/0009-choice-arg-visibility.md) and issue #40. Nothing in this note is a runtime result. Facts taken from a read of a document or source file are marked **verified in docs** or **source at tag**. Facts that need a live participant are marked **unverified / needs Continuous Integration (`CI`) run** or `to verify`.

## Sources

| Short name | What it is | Pin |
|---|---|---|
| `REL` | File `json-api/ledger-api/openapi-3.7.4.yaml` inside the GitHub release asset `canton-open-source-3.7.4-api.tar.gz` of [Canton v3.7.4](https://github.com/digital-asset/canton/releases/tag/v3.7.4) (published 2026-11-18T19:02:19Z). This is the OpenAPI that 3.7.4 shipped; `info.version` is `3.7.4`. | Asset sha256 `de0d5968dba1fec983979a63bd9fab2d970a46d44f813ddfecf91745e0dadc8e`; extracted file sha256 `ea324f72018b3ab2cdfe2875b46d3852c5e09ed69d4adc7a6bf0f3150572feba`. URL: https://github.com/digital-asset/canton/releases/download/v3.7.4/canton-open-source-3.7.4-api.tar.gz |
| `TAG` | `community/ledger/ledger-json-api/src/test/resources/json-api-docs/openapi.yaml` in `digital-asset/canton` at git tag `v3.7.4`. | Tag commit `53625856fac791672754f4bbe308f799172d695c` (2026-11-17T08:54:56Z, message `[main] Update 2026-11-16.20 (#768)`). Raw file: https://raw.githubusercontent.com/digital-asset/canton/v3.7.4/community/ledger/ledger-json-api/src/test/resources/json-api-docs/openapi.yaml |
| Notes 3.7.0–3.7.4 | GitHub release notes for those tags | https://github.com/digital-asset/canton/releases/tag/v3.7.0 through [v3.7.4](https://github.com/digital-asset/canton/releases/tag/v3.7.4) |
| `api.go` | Current client, read only, at canton-dx `4a2ef600` | [`internal/ledger/api.go`](../../../internal/ledger/api.go) |

Cites of the form `REL:1234` are 1-based line numbers in the shipped OpenAPI. Required fields below are the OpenAPI schema `required` arrays and any path parameter with `required: true`. Description text that says a formally optional field is needed in some setups is called out in words, not listed as a formal required field.

### Trap: the `v3.7.4` git tag is not 3.7.4 source

At tag `v3.7.4`, the repository `VERSION` file and the OpenAPI `info.version` both read `3.8.0-SNAPSHOT` (**source at tag**). The tag points at a `[main]` mirror commit, not at 3.7.4 sources. That version string is **not** evidence that an endpoint listed in the tag file is 3.8-only.

This note therefore takes request shapes from `REL` (`info.version: 3.7.4`). For the eleven operations in the tables below, the `TAG` path and method blocks are byte-identical to `REL`. The only differences in the schemas those operations use are optional 3.8-line additions in `TAG`: `accountId` on `JsCommands` and `JsPrepareSubmissionRequest`, and `includeTransactionsAndReassignments` on `UpdateFormat`. None of those fields exist in `REL`, and none is required there.

## Table 1. Endpoints the client calls today

None of these five operations is marked `deprecated` in `REL` (**verified in docs**). None of them omits a field that `REL` marks required.

| Method and path | `operationId` (`REL` lines) | Required request fields | What the client sends (`api.go`) | Required field omitted? | Deprecated? |
|---|---|---|---|---|---|
| `GET /v2/state/ledger-end` | `getV2StateLedger-end` (`REL:1193-1227`) | None. Query `synchronizer_id` is optional (`required: false`). | No query and no body (`(*Client).LedgerEnd`). Reads response field `offset`. | No | No |
| `POST /v2/parties` | `postV2Parties` (`REL:752-799`) | Request body required. Schema `AllocatePartyRequest` (`REL:2576-2619`) lists no formal `required` fields; `partyIdHint`, `localMetadata`, `identityProviderId`, `synchronizerId`, and `userId` are all described as optional. | Body `{"partyIdHint": hint}` only (`(*Client).AllocateParty`). The client rejects an empty hint locally. | No | No |
| `POST /v2/commands/submit-and-wait-for-transaction` | `postV2CommandsSubmit-and-wait-for-transaction` (`REL:41-73`) | Body required. `JsSubmitAndWaitForTransactionRequest` (`REL:6248-6268`) requires `commands`. Nested `JsCommands` (`REL:5300-5443`) requires `commandId`, `commands`, and `actAs`. `userId` is not in that array; its description says it is required unless a user token is used. `transactionFormat` is optional (default shape `TRANSACTION_SHAPE_ACS_DELTA`). | `commands.commandId`, `commands.userId`, `commands.actAs`, `commands.commands`, and `transactionFormat` with `transactionShape: "TRANSACTION_SHAPE_LEDGER_EFFECTS"`, `eventFormat.filtersByParty` for each acting party, and `verbose: false` (`(*Client).SubmitAndWait` and `effectsFormat`). | No | No |
| `POST /v2/updates/update-by-id` | `postV2UpdatesUpdate-by-id` (`REL:1398-1430`) | Body required. `GetUpdateByIdRequest` (`REL:4796-4815`) requires `updateId` and `updateFormat`. | Both required fields. `updateFormat.includeTransactions` uses the same `effectsFormat` as submit, with a single party (`(*Client).UpdateByID`). | No | No |
| `POST /v2/dars` | `postV2Dars` (`REL:439-482`) | Body required, content type `application/octet-stream` (binary). Query `vetAllPackages` and `synchronizerId` are both `required: false`. | Raw Daml Archive (`DAR`) bytes as `application/octet-stream` and query `vetAllPackages=true`. No `synchronizerId` (`(*Client).UploadDAR`). | No | No |

Notes, all **verified in docs** unless marked otherwise:

- `AllocatePartyRequest.synchronizerId` is formally optional, but its description says it may be omitted only if the participant is connected to one synchronizer; otherwise a synchronizer must be specified (`REL:2605-2612`; see Items for maintainers).
- On submit, if `transactionFormat` were omitted, the default would be `TRANSACTION_SHAPE_ACS_DELTA` with verbose wildcard filters (`REL:6261-6268`). The client sets `TRANSACTION_SHAPE_LEDGER_EFFECTS` explicitly.
- The 3.7.4 submit response is `{ "transaction": JsTransaction }` (`REL:6269-6281`). `JsTransaction` requires `updateId`, `effectiveAt`, `offset`, `synchronizerId`, `recordTime`, and `events` (`REL:6344-6356`). The client's `parseUpdate` only reads `updateId` and `events`. The 3.7.4 update-by-id response is `{ "update": Update }`, and a transaction variant is `{ "Transaction": { "value": JsTransaction } }` (`REL:5784-5789`, `:8088-8114`, `:7848-7857`). The client's `parseUpdate` (with helper `updateFromRaw` in `api.go`) reads both shapes. That decoder was not run against a participant (`to verify`).

## Table 2. Planned calls

The client in `api.go` at `4a2ef600` does not call these operations. The "sends" and "omitted required" columns are therefore not applicable. None of these six operations is marked `deprecated` in `REL` (**verified in docs**). Spike files [S1](S1-prepare-local-parties.md) and [S3](S3-sandbox-auth-canreadas.md) are on this branch; they landed in commit `ad2ef317`. This table links those files for the planned `prepare` and user-rights calls.

| Method and path | `operationId` (`REL` lines) | Required request fields | Planned by | Deprecated? |
|---|---|---|---|---|
| `POST /v2/updates/get-updates-page` | `postV2UpdatesGet-updates-page` (`REL:1468-1504`) | Body required. `GetUpdatesPageRequest` (`REL:4837-4896`) requires only `updateFormat`. `beginOffsetExclusive`, `endOffsetInclusive`, `maxPageSize`, `descendingOrder`, and `pageToken` are optional. An empty `nextPageToken` on the response means the last page (`REL:5820-5828`). | [ADR 0009](../adr/0009-choice-arg-visibility.md) (chosen paged read; Unknown 10 asks whether the 3.7.4 sandbox serves this path). | No |
| `POST /v2/interactive-submission/prepare` | `postV2Interactive-submissionPrepare` (`REL:2027-2058`) | Body required. `JsPrepareSubmissionRequest` (`REL:5906-6063`) requires `commandId`, `commands`, and `actAs`. `userId` has the same "required unless a user token is used" wording as `JsCommands`. Other listed fields (`minLedgerTime`, `readAs`, `hashingSchemeVersion`, and the rest) are optional. | [ADR 0009](../adr/0009-choice-arg-visibility.md); also the [S1](S1-prepare-local-parties.md) spike, which specifies JSON `prepare` cases for local, external, multi-`actAs`, and `readAs`-only users on a `dpm sandbox` with SDK `3.7.4`, with a fallback of allocating an external party for Tier 1 (`T1`) dry-run. Those cases remain **unverified / needs CI run**. The operation description says prepare needs `readAs` scope for the submitting party when Ledger API user authorization is enabled (`REL:2028-2029`). | No |
| `POST /v2/users` | `postV2Users` (`REL:1548-1578`) | Body required. `CreateUserRequest` (`REL:3337-3361`) requires `user`. Nested `User` (`REL:8451-8461`) requires `id`. `rights` is optional (and "SHOULD include appropriate rights for `user.primary_party`"). | [S3](S3-sandbox-auth-canreadas.md) (create one read-only user per scenario party). [ADR 0009](../adr/0009-choice-arg-visibility.md) requires per-party read-only users but does not name this path. | No |
| `POST /v2/users/{user-id}/rights` | `postV2UsersUser-idRights` (`REL:1749-1787`) | Path parameter `user-id` is required. Body required. `GrantUserRightsRequest` (`REL:4949-4979`) requires `userId`. `rights` and `identityProviderId` are optional (the `rights` description allows an empty list). | [S3](S3-sandbox-auth-canreadas.md) (`CanReadAs` grant). | No |
| `GET /v2/authenticated-user` | `getV2Authenticated-user` (`REL:1686-1716`) | None. Query `identity-provider-id` is optional. Description: "Get the user data of the current authenticated user." | Listed as planned in issue #40. This note did not find this path named in [ADR 0009](../adr/0009-choice-arg-visibility.md) or in the on-tree spike files. | No |
| `POST /v2/contracts/contract-by-id` | `postV2ContractsContract-by-id` (`REL:2255-2289`) | Body required. `GetContractRequest` (`REL:4525-4548`) requires `contractId`. `queryingParties` is optional. | Listed as planned in issue #40 (the issue also names ADR 0009 and the S1 and S3 spikes). This note did not find this path in [ADR 0009](../adr/0009-choice-arg-visibility.md), [S1](S1-prepare-local-parties.md), or [S3](S3-sandbox-auth-canreadas.md). See item 3 below: the operation is experimental. | No |

`POST /v2/updates` is rejected as an observation read in [ADR 0009](../adr/0009-choice-arg-visibility.md) because it has no last-page signal. It is not a row in this table. Its request shape was not fully desk-checked here. The [S3](S3-sandbox-auth-canreadas.md) method uses `POST /v2/updates/get-updates-page`, not this path.

Whether the `dpm` `1.1.3` sandbox with SDK `3.7.4` actually serves `get-updates-page`, `prepare`, the user and rights calls, `authenticated-user`, and `contract-by-id` is **unverified / needs CI run**. Presence in `REL` is not a runtime result.

## 3.7.x Ledger API breaking changes and deprecations

These items come from the GitHub release notes (**verified in docs**). They are relevant to the operations above or to adjacent Ledger API reads the client might grow into. This section does not record a runtime check.

1. **Incomplete reassignments excluded by default** ([Canton 3.7.0](https://github.com/digital-asset/canton/releases/tag/v3.7.0), Breaking changes, Ledger API). `StateService` snapshots used to always include `IncompleteAssigned` and `IncompleteUnassigned` events. A flag `includeIncompleteReassignments` was added to the active-contract requests (and to the JSON API). The default is `false`, so those events are omitted unless the client sets the flag to `true`. This matters for active-contract reads, not for the five current client calls.

2. **Older Active Contract Set (`ACS`) continuation and page tokens are rejected** (same 3.7.0 section). The `GetActiveContracts` stream continuation token and the `GetActiveContractsPage` page token formats changed with that flag. Tokens issued by previous Canton versions are rejected with `INVALID_CONTINUATION_TOKEN` and `INVALID_ACS_PAGE_TOKEN` respectively. The OpenAPI at `REL` also marks the deprecated GET form of the paged ACS endpoint as `deprecated: true`. The five current client calls do not use these tokens. The notes do not say that `get-updates-page` tokens changed in 3.7.0.

3. **Bounded minimum ledger time** ([Canton 3.7.4](https://github.com/digital-asset/canton/releases/tag/v3.7.4), Breaking changes, Ledger API). Commands whose `min_ledger_time_abs` or `min_ledger_time_rel` lies more than `canton.participants.<participant>.ledger-api.command-service.min-ledger-time-max-delay` (default 5 minutes) ahead of the current ledger time are rejected with `INVALID_FIELD`. Previously such commands were accepted. This applies to submit (`JsCommands.minLedgerTimeAbs` / `minLedgerTimeRel`, `REL:5371-5388`) and can apply to prepare (`JsPrepareSubmissionRequest.minLedgerTime`, `REL:5943`). The current client omits these optional fields.

4. **Deprecations in 3.7.0** that are not among the table rows: `TrafficService.PruneEvents` and `POST /v2/traffic/events/prune` are deprecated, to be disabled by default in 3.8 and removed in 3.9 ([Canton 3.7.0](https://github.com/digital-asset/canton/releases/tag/v3.7.0), Deprecations). None of the eleven operations in the tables is marked `deprecated` in `REL`.

5. **Canton 3.7.1 and 3.7.2** have no Ledger API breaking changes or deprecations in their release notes ([v3.7.1](https://github.com/digital-asset/canton/releases/tag/v3.7.1), [v3.7.2](https://github.com/digital-asset/canton/releases/tag/v3.7.2)). Canton 3.7.3 notes a JSON Ledger API `Request-Timeout` header now also accepts a time unit (for example `15s`); that is an improvement, not a break, and the current client was not checked for that header (**unverified / needs CI run**).

## Items for maintainers

No client code change is proposed here. Each item is a suspected mismatch or risk. Items are **unverified / needs CI run** unless the OpenAPI or release-note text is unambiguous.

1. **No formally required request field is omitted by the current client.** Unambiguous from `REL` plus a read of `api.go` at `4a2ef600` (Table 1). This is not a runtime result.

2. **Multi-synchronizer allocation and DAR upload.** `AllocatePartyRequest.synchronizerId` is formally optional, but its description says a synchronizer must be specified when the participant is connected to more than one synchronizer (`REL:2605-2612`; unambiguous as documentation). The client never sends it. `POST /v2/dars` also has an optional query `synchronizerId` that the client omits; the OpenAPI text does not add the same "must specify if more than one synchronizer" sentence (`to verify`). On a single-synchronizer `dpm` sandbox this is expected to work (`to verify`).

3. **`POST /v2/contracts/contract-by-id` is experimental.** The operation description says the endpoint is experimental / alpha, that no backwards compatibility is guaranteed, and that it must not be used to look up contracts which entered the participant via party replication or repair (`REL:2255-2260`). Unambiguous from the OpenAPI text. A later client slice that adopts this path should treat stability and those excluded contracts as constraints.

4. **`get-updates-page` exists in the shipped 3.7.4 OpenAPI.** ADR 0009 Unknown 10 notes that an `openapi.yaml` `info.version` of `3.8.0-SNAPSHOT` made it unclear whether the path is 3.8-only. That version string is the tag trap above. `REL` includes `postV2UpdatesGet-updates-page`, and the `TAG` operation block is identical, so the path is documented for 3.7.4. Whether the 3.7.4 sandbox *serves* it remains **unverified / needs CI run**.

5. **Bounded minimum ledger time in 3.7.4.** If a later client sets `minLedgerTimeAbs` / `minLedgerTimeRel` (or prepare's `minLedgerTime`) more than the participant limit ahead of ledger time, submit and prepare are rejected with `INVALID_FIELD`. The current client does not send those fields. Unambiguous from the 3.7.4 notes; runtime rejection was not checked.

6. **Issue #40 lists `GET /v2/authenticated-user` and `POST /v2/contracts/contract-by-id` as planned**, and it attributes contract-by-id to ADR 0009 and the S1 and S3 spikes. This desk-check could not find those two paths in [ADR 0009](../adr/0009-choice-arg-visibility.md), [S1](S1-prepare-local-parties.md), or [S3](S3-sandbox-auth-canreadas.md). Maintainers should confirm the intended planning cite before implementing them.

7. **User-rights body versus path.** `POST /v2/users/{user-id}/rights` requires both the path `user-id` and the body field `userId`. Whether they must be equal is not stated in the `REL` descriptions read here (`to verify`).
