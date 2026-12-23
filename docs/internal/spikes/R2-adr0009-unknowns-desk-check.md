# R2: ADR 0009 Unknowns 1, 2, 3, and 10 desk check and CI test matrix

- Status: Desk research — pending a maintainer CI run
- Date: 2026-11-25
- Tags: adr-0009, ledger-api, choice-args, desk-research, spike
- **Who this is for:** Contributors and maintainers preparing the Continuous Integration (`CI`) runs that settle [ADR 0009](../adr/0009-choice-arg-visibility.md) unknowns before implementation starts.
- **Toolchain pins** ([`tooling/versions.env`](../../../tooling/versions.env) at `4a2ef600`): Daml Software Development Kit (`SDK`) `3.7.4`, `dpm` `1.1.3`, Eclipse Temurin Java Development Kit (`JDK`) `21.0.13.1+2`, Go `1.27.4`.

This note records documentary evidence from public Canton `v3.7.4` artifacts for Unknowns 1, 2, 3, and 10 of [ADR 0009](../adr/0009-choice-arg-visibility.md) (choice-argument visibility assertion, **Planned** for `v0.2`, `Status: Proposed`), and proposes a CI test matrix for the `sdk` job. No sandbox, JDK, or Daml build ran during this check, and no runtime result is claimed. Claims are tagged **verified in docs**, **source at tag**, **source on the 3.7 line** (`3.7-open-source-2026-11-17.22` at `b2823ccb`, `VERSION = 3.7.4-SNAPSHOT`), **source on release-line-3.7** (the `release-line-3.7` branch), **verified in this repository** (this repository at `4a2ef600`), or **unverified / needs CI run**. Note that `inconclusive` is treated as a failure in `cdx`, not as a warning or a skip. [ADR 0009](../adr/0009-choice-arg-visibility.md) records exit code 6 as `inconclusive`, distinct from exit 1.

## Terms used in this note

- **Participant:** A Canton ledger node that hosts parties and serves the Ledger Application Programming Interface (`API`).
- **Signatory:** A party that authorizes a contract and must see its creation, consumption, and nonconsuming exercises.
- **Contract observer:** A party listed in a contract's `observer` clause; sees creation and archival (or consuming exercises), not nonconsuming exercises.
- **Stakeholder:** Either a signatory or a contract observer of a contract.
- **Controller (actor):** A party authorized to exercise a choice; sees that exercise node.
- **Choice observer:** A party listed on a specific choice (`observer ...`) rather than on the contract template.
- **Informee:** A party entitled by Daml privacy rules to learn of a specific action node.
- **Witness:** A party that is an informee of a node or of any enclosing ancestor exercise node.
- **Ledger offset and ledger end:** A monotonically increasing integer (`int64`) indexing committed updates on a participant; `ledger end` is the highest committed offset.
- **Pruning offset:** An offset below which historical Ledger API data has been deleted on the participant.
- **Page token:** An opaque continuation token returned in `nextPageToken` by the paged updates endpoint.
- **Transaction shape:** Either Active Contract Set (`ACS`) delta (create and archive events for stakeholders) or Ledger Effects (create, consuming exercise, and nonconsuming exercise events for witnesses).
- **Rollback node:** A node representing a `try ... catch ...` block in Daml whose nested actions were undone after an exception was caught.

## Sources and the `v3.7.4` tag caveat

| Short name | Artifact | Pinned reference |
|---|---|---|
| `REL-OPENAPI` | `json-api/ledger-api/openapi-3.7.4.yaml` inside `canton-open-source-3.7.4-api.tar.gz` (`info.version: 3.7.4`) | [Canton v3.7.4 release asset](https://github.com/digital-asset/canton/releases/download/v3.7.4/canton-open-source-3.7.4-api.tar.gz) (asset sha256 `de0d5968dba1fec983979a63bd9fab2d970a46d44f813ddfecf91745e0dadc8e`; YAML sha256 `ea324f72018b3ab2cdfe2875b46d3852c5e09ed69d4adc7a6bf0f3150572feba`) |
| `REL-PROTO` | `protobuf/ledger-api/com/daml/ledger/api/v2/*.proto` inside the same `v3.7.4` tarball | Same asset (`event.proto` sha256 `39cc6325a82b9de17ee42f015a5913c2a975c857208fecd9726ccc16c2994c08`; `update_service.proto` sha256 `3834ec388223a93dce4b29b036ca3e9f02c2cef44ff57e58aeaa7502b0d770b2`) |
| `TAG` | `digital-asset/canton` git tag `v3.7.4` | [Commit `53625856`](https://github.com/digital-asset/canton/tree/v3.7.4) (`53625856fac791672754f4bbe308f799172d695c`) |
| `REL-NOTES` | GitHub release notes for Canton `v3.7.0` and `v3.7.4` | [`v3.7.0`](https://github.com/digital-asset/canton/releases/tag/v3.7.0), [`v3.7.4`](https://github.com/digital-asset/canton/releases/tag/v3.7.4) |
| `CF-DOCS` | Canton Ledger Model and Daml standard library docs | [`cf-docs` at `d5537a5f`](https://github.com/canton-network/cf-docs/tree/d5537a5fdb18ec6c05995c3352b66b474380480e) (`d5537a5fdb18ec6c05995c3352b66b474380480e`) |
| Repo files | Local code and docs at `4a2ef600` (read only) | [`0009-choice-arg-visibility.md`](../adr/0009-choice-arg-visibility.md), [`api.go`](../../../internal/ledger/api.go), [`versions.env`](../../../tooling/versions.env) |

**Caveat on `TAG`:** At git tag `v3.7.4` (`53625856`), the repository `VERSION` file and `openapi.yaml` `info.version` read `3.8.0-SNAPSHOT` (**source at tag**). The tag points at a `main` mirror commit rather than the `3.7.4` release branch. While `event.proto` and `update_service.proto` at `TAG` are byte-identical to `REL-PROTO`, Scala files read at `TAG` are cited as **source at tag** and require a live SDK `3.7.4` sandbox run to confirm. Some Scala at `TAG` also contains 3.8-only additions (for example `UpdatesPageToken.Version = 2` and `pageTokenSizeLimit`). Where that matters, this note cites the same file on `3.7-open-source-2026-11-17.22` (`b2823ccb`, `VERSION = 3.7.4-SNAPSHOT`).

---

## Unknown 1: Do `ExercisedEvent.witness_parties` include choice observers?

### Quoted upstream text

From `REL-PROTO` ([`event.proto:321-330`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger-api-proto/src/main/protobuf/com/daml/ledger/api/v2/event.proto#L321-L330)) and verbatim in `REL-OPENAPI` (`ExercisedEvent.witnessParties`, lines `4032-4041`) (**verified in docs**):

> "The parties that are notified of this event. The witnesses of an exercise node will depend on whether the exercise was consuming or not. If consuming, the witnesses are the union of the stakeholders, the actors and all informees of all the ancestors of this event this participant knows about. If not consuming, the witnesses are the union of the signatories, the actors and all informees of all the ancestors of this event this participant knows about. In both cases the witnesses are limited to the querying parties, or not limited in case anyParty filters are used."

By contrast, the Ledger Model ([`privacy.mdx:40-46`](https://github.com/canton-network/cf-docs/blob/d5537a5fdb18ec6c05995c3352b66b474380480e/docs-main/overview/reference/ledger-model/privacy.mdx#L40-L46), [`87-88`](https://github.com/canton-network/cf-docs/blob/d5537a5fdb18ec6c05995c3352b66b474380480e/docs-main/overview/reference/ledger-model/privacy.mdx#L87-L88)) states (**verified in docs**):

> "| **Create** | Signatories, Contract observers | ... | consuming **Exercise** | Signatories, Contract observers, Actors, Choice observers | non-consuming **Exercise** | Signatories, Actors, Choice observers |"
>
> "Formally, for a given transaction *tx*, the **witnesses** of a node in *tx* are the union of the informees of all subactions of *tx* that contain the node. In particular, every informee of the node is also a witness."

### Supporting source at tag (`v3.7.4`)

In `TAG` Scala code (**source at tag**):

1. [`Node.scala:269-273`](https://github.com/digital-asset/canton/blob/v3.7.4/community/daml-lf/transaction/src/main/scala/com/digitalasset/daml/lf/transaction/Node.scala#L269-L273) defines `Exercise.informeesOfNode` as including `choiceObservers` for both consuming (`stakeholders | actingParties | choiceObservers | choiceAuthorizers...`) and nonconsuming (`signatories | actingParties | choiceObservers | choiceAuthorizers...`) exercises.
2. [`BlindingTransaction.scala:64-83`](https://github.com/digital-asset/canton/blob/v3.7.4/community/daml-lf/interpreter/src/main/scala/com/digitalasset/daml/lf/ledger/BlindingTransaction.scala#L64-L83) computes `val witnesses = parentExerciseWitnesses union action.informeesOfNode` and stores it in `BlindingInfo.disclosure`.
3. [`UpdateToDbDto.scala:444-510`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/platform/store/backend/UpdateToDbDto.scala#L444-L510) reads `blindingInfo.disclosure.getOrElse(nodeId, Set.empty)` as the node's witnesses. For a consuming ACS-delta exercise it stores `stakeholders` plus `additional_witnesses = witnesses.diff(exercise.stakeholders)` (`:446-477`); for a witnessed or nonconsuming exercise it stores all `witnesses` in `additional_witnesses` (`:497-510`).
4. [`TransactionLogUpdatesConversions.scala:483-506`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/platform/store/dao/events/TransactionLogUpdatesConversions.scala#L483-L506) sets `ExercisedEvent.witnessParties` under `LedgerEffects` to `requestingParties.fold(exercisedEvent.treeEventWitnesses)(_.filter(exercisedEvent.treeEventWitnesses)).toSeq`.

### What this establishes and does not establish

- **Verified in docs:** The `v3.7.4` proto and OpenAPI comments omit choice observers when describing `ExercisedEvent.witness_parties` (`witnessParties`), while the Ledger Model includes choice observers in exercise informees and witnesses.
- **Source at tag:** The Scala blinding and event-conversion pipeline at `TAG` (`53625856`) includes `choiceObservers` in `informeesOfNode`, propagates them into `treeEventWitnesses`, and serves them in `witnessParties` under `LedgerEffects`.
- **Does not establish:** Whether the compiled Canton `3.7.4` binary inside `dpm sandbox` emits `ExercisedEvent` (with `choiceObserver` in `witnessParties`) when queried by a party that is a choice observer only (**unverified / needs CI run**).

### Hypothesis

Under `TRANSACTION_SHAPE_LEDGER_EFFECTS` on the `3.7.4` sandbox, `ExercisedEvent.witnessParties` includes choice observers for both consuming and nonconsuming choices, and the proto/OpenAPI comment is incomplete documentation. If CI shows a choice-observer-only read omits the exercise or excludes the choice observer from `witnessParties`, Unknown 1 closes as "API omits choice observers" and triggers `DERIVED-MISMATCH` in [ADR 0009](../adr/0009-choice-arg-visibility.md).

---

## Unknown 2: What proves that a paged read covered everything up to the recorded end?

### Quoted upstream text

From `REL-PROTO` ([`update_service.proto:169-232`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger-api-proto/src/main/protobuf/com/daml/ledger/api/v2/update_service.proto#L169-L232)) and `REL-OPENAPI` (`GetUpdatesPageRequest` lines `4837-4896`; `JsGetUpdatesPageResponse` lines `5790-5829`) (**verified in docs**):

> "`endOffsetInclusive`: If specified the response will only contain updates whose offset is less than or equal to this. If not specified response will only contain updates whose offset is less than the current ledger-end."
>
> "`nextPageToken`: If the value is not populated, this is the last page. If the value is populated, this token can be used to get the next page. If the original `GetFirstUpdatePageRequest` end_offset_inclusive was not specified and the request uses ascending order, then this token will always be populated, so you can use it to 'tail' the ledger by repeatedly polling with the new page token returned."

`REL-OPENAPI` (`lines 4885-4891`) and `REL-PROTO` (`update_service.proto:191-199`) require five preconditions for correct paging (**verified in docs**):

> "To achieve correct paging: subsequent requests must
> - be executed on the same participant,
> - have the same `begin_offset_exclusive`,
> - have the same `end_offset_inclusive`,
> - have the same `update_format` and
> - have the same `descending_order`."

### Supporting source at tag (`v3.7.4`)

In `TAG` Scala code (**source at tag**):

1. [`UpdatesPageToken.scala`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/api/messages/update/UpdatesPageToken.scala) hashes `beginOffsetExclusive`, `endOffsetInclusive`, `maxPageSize`, `updateFormat`, and `descendingOrder` into `requestChecksum`. On the 3.7 line (`3.7-open-source-2026-11-17.22` at `b2823ccb`, `VERSION = 3.7.4-SNAPSHOT`) that function is at lines `46-56`, with `maxPageSize` at `:52` and `Version: Int = 1` at `:44` (**source on the 3.7 line**). The same file at `TAG` (`:53-63`) also includes `maxPageSize` (`:59`), but `Version: Int = 2` (`:48-51`, which references `UpdateFormat.include_transactions_and_reassignments`) and `pageTokenSizeLimit` (`:124-137`) are 3.8-only and are not in the 3.7.4 OpenAPI. The proto and OpenAPI precondition lists omit `maxPageSize`. **Hypothesis (unverified / needs CI run):** reusing `nextPageToken` after changing, adding, or dropping `maxPageSize` (other fields unchanged) is rejected with `InvalidUpdatesPageToken` ("Next page token was obtained with different request parameters", HTTP `400`), as `validateToken` compares checksums (`b2823ccb` `:74-79`; `TAG` `:81-86`).
2. [`UpdateServiceRequestValidator.scala:178-196`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/api/validation/UpdateServiceRequestValidator.scala#L178-L196) rejects requests where `endOffsetInclusive > ledgerEnd` or `beginOffsetExclusive > endOffsetInclusive`. The same validator requires `endOffsetInclusive` to be a positive offset (`:166-168`), so a `begin == end` probe needs `after >= 1` (do not test `begin == end == 0` on a fresh ledger).
3. [`IndexServiceImpl.scala:627-674, 1452-1492`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/platform/index/IndexServiceImpl.scala#L1452-L1492) (`updatesPageAscendingOrder` and `buildAscendingPage`): when `transactions.lengthIs >= maxPageSize + 1`, the server returns `maxPageSize` updates, sets `highestPageOffsetInclusive` to `(offset of the (maxPageSize+1)-th update) - 1`, and populates `nextPageToken`. On the final page (`< maxPageSize + 1` updates) with `endOffsetInclusive = E` set, it sets `highestPageOffsetInclusive = E` and `nextPageToken = None`.
4. [`IndexServiceImpl.scala:742-782`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/platform/index/IndexServiceImpl.scala#L742-L782) (`fetchTransactionsWithEmptyRangeSupport`): when `beginOffsetExclusive == endOffsetInclusive` (making `endInclusive < beginInclusive`) or when zero updates in `(begin, E]` match `updateFormat`, `transactions` is empty and `buildAscendingPage` returns `updates = []`, `lowestPageOffsetExclusive = begin`, `highestPageOffsetInclusive = E`, and `nextPageToken = None`.

### Proposed coverage rule and untested empty-range case

For maintainers to confirm in CI before implementing `cdx` paged reads (**Planned**, [ADR 0009](../adr/0009-choice-arg-visibility.md)):

1. **Always set `endOffsetInclusive` to the recorded ledger end (`after`).** Never omit it, because tailing requests keep `nextPageToken` populated indefinitely.
2. **Keep all request fields identical across pages** (same participant, `beginOffsetExclusive`, `endOffsetInclusive`, `maxPageSize`, `updateFormat`, and `descendingOrder: false`).
3. **Page until `nextPageToken` is empty or absent** within a fixed page cap (`64` in ADR 0009).
4. **Check offset coverage bounds:** Page 1 `lowestPageOffsetExclusive` equals the recorded `begin` (detecting a silent lower-bound shift from pruning); consecutive pages abut (`page[k+1].lowestPageOffsetExclusive == page[k].highestPageOffsetInclusive`); the final page has `highestPageOffsetInclusive >= after` (expected `== after`); and every returned update's offset lies in `(begin, after]`. Any error or bound failure maps to `INCOMPLETE-READ` (`inconclusive`).

**Untested case — no updates in range:** Upstream component tests in [`UpdatePagesComponentTest.scala:34-74`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/test/scala/com/digitalasset/canton/platform/component/UpdatePagesComponentTest.scala#L34-L74) cover dynamic bounds on an empty ledger (`endInclusive = None`), not a bounded `(begin, end]` query where zero updates match or `begin == end`. That case remains **unverified / needs CI run**. Because `endOffsetInclusive` must be positive, a `begin == end` probe also needs `after >= 1`.

### What this establishes and does not establish

- **Verified in docs:** The five client paging preconditions, the bounded-vs-tailing meaning of `nextPageToken`, and that `endOffsetInclusive` includes offsets `<= endOffsetInclusive`.
- **Source at tag / source on the 3.7 line:** `IndexServiceImpl.scala` returns `highestPageOffsetInclusive = E` and `nextPageToken = None` on the last page (including empty ranges) when `endOffsetInclusive = E` is provided. `UpdatesPageToken` includes `maxPageSize` in `requestChecksum` (see the hypothesis under item 1; **unverified / needs CI run**).
- **Does not establish:** Exact JSON serialization on `3.7.4` (`nextPageToken` omitted vs `""`), exact `lowestPageOffsetExclusive` / `highestPageOffsetInclusive` values across multi-page boundaries, and the **"no updates in range"** / `begin == end` behavior on a `3.7.4` sandbox (**unverified / needs CI run**).

### Hypothesis

Setting `endOffsetInclusive = after` and holding all request parameters (including `maxPageSize`) constant across ascending pages proves complete coverage of `(begin, after]` when the loop terminates with `nextPageToken` absent/empty, `page[0].lowestPageOffsetExclusive == begin`, consecutive pages abut, and the final page reports `highestPageOffsetInclusive == after` — including when zero updates match in `(begin, after]`.

---

## Unknown 3: Are rolled-back subtrees left out of streams?

### Quoted upstream text

`REL-PROTO` (`event.proto:26-35`, `transaction.proto:41-48`) and `REL-OPENAPI` (`JsTransaction.events`) define transaction events strictly as `CreatedEvent`, `ArchivedEvent`, or `ExercisedEvent`, with no `Rollback` event variant (**verified in docs**). By contrast, interactive submission (`PREP`, [`interactive_submission_data.proto:162-166, 197`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger-api-proto/src/main/protobuf/com/daml/ledger/api/v2/interactive/transaction/v1/interactive_submission_data.proto#L162-L166)) explicitly defines `message Rollback` inside `Node`:

> Rollback Node
> message Rollback {
>   // Required: must be non-empty
>   repeated string children = 1;
> }

On Daml exceptions that produce rollbacks, `CF-DOCS` ([`da-exception.mdx:52, 268-271`](https://github.com/canton-network/cf-docs/blob/d5537a5fdb18ec6c05995c3352b66b474380480e/docs-main/appdev/reference/daml-standard-library/da-exception.mdx#L268-L271)) notes (**verified in docs**):

> "`class ActionThrow m => ActionCatch m`. Action type in which `try ... catch ...` is supported.
> `DEPRECATED: Avoid the use of catch in daml code, prefer error handling on client, and throwing using failWithStatus`"

On SDK `3.7.4`, `try ... catch ...` remains functional. On `release-line-3.7`, the default Daml-LF version is `2.3` and `featureExceptions` has been enabled since `2.1` (**source on release-line-3.7**). The deprecation is a compiler warning only (`da-exception.mdx:52, 61`); the build fails only under `-Werror` or `-Werror=deprecated-exceptions`, which neither `daml/m0-smoke/{main,test}/daml.yaml` nor `step_daml_build` in `ci.sh` (`dpm build --all`) sets (**verified in this repository**). The `u3_rollback_subtree_omitted` row still records the `dpm build` result in CI.

### Supporting source at tag (`v3.7.4`)

In `TAG` Scala code (**source at tag**):

1. [`Node.scala:328-330`](https://github.com/digital-asset/canton/blob/v3.7.4/community/daml-lf/transaction/src/main/scala/com/digitalasset/daml/lf/transaction/Node.scala#L328-L330) defines `Node.Rollback(children: ImmArray[NodeId])`.
2. [`TransactionTraversalUtils.scala:14-16, 46-47, 89-90`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/platform/indexer/TransactionTraversalUtils.scala#L14-L90) defines `executionOrderTraversalForIngestion` as:
   > *"omitting the fetch, the lookup, the rollback nodes and the descendants of the rollback nodes."*
   Both `executionOrderTraversalForIngestion` and `getLastDescendantMapping` handle `rollbackBegin` with `// Rollback nodes are not indexed` and `ChildrenRecursion.DoNotRecurse`.
3. [`Update.scala:279-291`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/participant/state/Update.scala#L279-L291) populates `TransactionInfo.executionOrder` using `executionOrderTraversalForIngestion`, and [`UpdateToDbDto.scala:291-316`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/platform/store/backend/UpdateToDbDto.scala#L291-L316) writes Ledger API index rows only from `executionOrder`. (By contrast, [`BlindingInfo.scala:13-15`](https://github.com/digital-asset/canton/blob/v3.7.4/community/daml-lf/transaction/src/main/scala/com/digitalasset/daml/lf/transaction/BlindingInfo.scala#L13-L15) tracks rollback disclosure separately for participant validation, not for Ledger API streams.)

### What this establishes and does not establish

- **Verified in docs:** Ledger API committed transaction payloads have no `Rollback` event type (unlike prepared transactions), and `try ... catch ...` is deprecated in Daml 3.7 standard library docs. However, the proto and OpenAPI comments do not explicitly document whether actions nested inside a caught `try`/`catch` block are excluded from Ledger API update streams.
- **Source at tag:** At `TAG` (`53625856`), the indexer stops recursion at every `Node.Rollback` (`ChildrenRecursion.DoNotRecurse`), so neither the `Rollback` node nor any nested `Create` or `Exercise` inside it enters the Ledger API index.
- **Does not establish:** Whether the `3.7.4` sandbox omits rolled-back child creates and exercises from `POST /v2/updates/get-updates-page` and `POST /v2/updates/update-by-id` while keeping committed outer/sibling events (**unverified / needs CI run**).

### Hypothesis

On the `3.7.4` sandbox, a transaction containing a caught `try ... catch ...` emits only the non-rolled-back outer and sibling events on Ledger API update reads; zero `Rollback`, `Create`, or `Exercise` events from inside the rolled-back subtree appear for any party. This supports ADR 0009's `C-08` gate (`inconclusive` when the prepared tree contains a `Rollback` node, so missing rolled-back nodes never trigger `DERIVED-MISMATCH`).

---

## Unknown 10: Does the `3.7.4` sandbox serve `POST /v2/updates/get-updates-page`?

### Quoted upstream text

From `REL-NOTES` ([`Canton v3.7.0`](https://github.com/digital-asset/canton/releases/tag/v3.7.0)) (**verified in docs**):

> "Improved the performance of Ledger API update and active contract streams, and of the paged updates endpoint (`GetUpdatesPage`)."

From `REL-OPENAPI` (`info.version: 3.7.4`, lines `1467-1496`) (**verified in docs**):

> "`/v2/updates/get-updates-page`:"
> "`post`: Read a page of ledger's filtered updates. It returns the event types in accordance with the specified contents and filters. ... `operationId`: `postV2UpdatesGet-updates-page` ... `200`: `JsGetUpdatesPageResponse`"

From `REL-PROTO` ([`update_service.proto:53-59`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger-api-proto/src/main/protobuf/com/daml/ledger/api/v2/update_service.proto#L53-L59)) (**verified in docs**):

> "`rpc GetUpdatesPage(GetUpdatesPageRequest) returns (GetUpdatesPageResponse);`"

### Supporting source at tag (`v3.7.4`)

In `TAG` Scala code (**source at tag**):

- [`JsUpdateService.scala:82-85, 138-149, 200-205`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-json-api/src/main/scala/com/digitalasset/canton/http/json/v2/JsUpdateService.scala#L200-L205) registers `POST /v2/updates/get-updates-page` and forwards directly to `UpdateServiceGrpc.GetUpdatesPage` ([`ApiUpdateService.scala:179-220`](https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/platform/apiserver/services/ApiUpdateService.scala#L179-L220)).
- **Resolution of the `3.8.0-SNAPSHOT` version concern:** [ADR 0009](../adr/0009-choice-arg-visibility.md) flagged `info.version: 3.8.0-SNAPSHOT` on `TAG`'s `openapi.yaml`. Because `REL-OPENAPI` (shipped in the `v3.7.4` release tarball with `info.version: 3.7.4`) contains the identical `POST /v2/updates/get-updates-page` path and `v3.7.0` release notes already mention `GetUpdatesPage`, the `3.8.0-SNAPSHOT` string is an artifact of `TAG` mirroring `main`, not evidence that the endpoint is `3.8`-only (**verified in docs**). Note that `internal/ledger` ([`api.go`](../../../internal/ledger/api.go), whose Client methods are `LedgerEnd`, `AllocateParty`, `SubmitAndWait`, `UpdateByID`, and `UploadDAR`) does not call this path yet.

### What this establishes and does not establish

- **Verified in docs:** `GetUpdatesPage` existed by Canton `v3.7.0`, and `POST /v2/updates/get-updates-page` is present in the shipped `3.7.4` OpenAPI and protobufs.
- **Does not establish:** Whether `dpm sandbox` under pinned SDK `3.7.4` enables and serves `POST /v2/updates/get-updates-page` at runtime with HTTP `200` for `TRANSACTION_SHAPE_LEDGER_EFFECTS` queries, and what default or maximum `maxPageSize` it enforces (**unverified / needs CI run**).

### Hypothesis

The `3.7.4` sandbox JSON Ledger API v2 server serves `POST /v2/updates/get-updates-page` and returns HTTP `200` with `JsGetUpdatesPageResponse` for valid `GetUpdatesPageRequest` bodies.

---

## CI test matrix (for the `sdk` job)

Maintainers can run these cases in the CI `sdk` job against a live `dpm sandbox` (`SDK 3.7.4`) using JSON Ledger API v2 requests (`POST /v2/commands/submit-and-wait-for-transaction`, `GET /v2/state/ledger-end`, `POST /v2/updates/get-updates-page`, and optionally `POST /v2/updates/update-by-id`). Every row is **unverified / needs CI run**.

| Unknown | Case ID | Minimal Daml shape (prose) | Request to make | Settling observable | Status |
|---|---|---|---|---|---|
| 10 | `u10_json_page_endpoint` | Any minimal single-signatory template already in the smoke DAR, created once so `ledgerEnd > 0`. | Record `after` from `GET /v2/state/ledger-end`; call `POST /v2/updates/get-updates-page` with `beginOffsetExclusive: 0`, `endOffsetInclusive: after`, `maxPageSize: 10`, `descendingOrder: false`, and `updateFormat.includeTransactions` set to `TRANSACTION_SHAPE_LEDGER_EFFECTS` for the signatory. | HTTP `200` with JSON matching `JsGetUpdatesPageResponse` (`updates` contains the create, `lowestPageOffsetExclusive == 0`, `highestPageOffsetInclusive == after`, `nextPageToken` absent/empty) settles Unknown 10 as served; HTTP `404`/`405`/`501` refutes it. | pending CI |
| 1 | `u1_choice_observer_consuming` | One template with a signatory, no contract observers, and a consuming choice controlled by the signatory that lists a separate party as a choice observer. | Create the contract and exercise the consuming choice, recording `(before, after]` and `updateId`; call `POST /v2/updates/get-updates-page` (and `POST /v2/updates/update-by-id`) with `TRANSACTION_SHAPE_LEDGER_EFFECTS` filtered by the choice observer alone, then again filtered by `[signatory, choiceObserver]`. | Choice-observer-only query returns the `ExercisedEvent` with `choiceObserver` in `witnessParties` (settles Unknown 1 as included); if omitted or absent from `witnessParties`, Unknown 1 closes as "API omits choice observers". | pending CI |
| 1 | `u1_choice_observer_nonconsuming` | Same template with one signatory, one contract observer (control), and a nonconsuming choice controlled by the signatory that lists a third party as a choice observer. | Create the contract and exercise the nonconsuming choice; query `POST /v2/updates/get-updates-page` with `TRANSACTION_SHAPE_LEDGER_EFFECTS` separately for the choice observer and for the contract observer. | Choice observer receives the nonconsuming `ExercisedEvent` with itself in `witnessParties`, while the contract observer does not receive the nonconsuming `ExercisedEvent` (confirms choice observers differ from contract observers). | pending CI |
| 2 | `u2_paged_read_multi_page` | Any minimal single-signatory template exercised at least three times in distinct transactions so at least three updates commit in `(before, after]`. | Record `before` before the first commit and `after` after the last; call `POST /v2/updates/get-updates-page` with `beginOffsetExclusive: before`, `endOffsetInclusive: after`, `maxPageSize: 1`, `descendingOrder: false`, repeating with each `nextPageToken` and identical parameters until `nextPageToken` is absent/empty. | Page 1 has `lowestPageOffsetExclusive == before`; every consecutive pair abuts (`page[k+1].lowestPageOffsetExclusive == page[k].highestPageOffsetInclusive`); final page has `highestPageOffsetInclusive == after` and no `nextPageToken`; union equals all committed updates in `(before, after]`. | pending CI |
| 2 | `u2_paged_read_no_updates_in_range` | Two independent parties on a minimal single-signatory template: commit one contract for party A between `before` and `after` first, so `after >= 1` (`endOffsetInclusive` must be positive), with zero transactions involving party B. | Issue two `POST /v2/updates/get-updates-page` calls with `endOffsetInclusive: after`, `maxPageSize: 10`, `descendingOrder: false`: (a) `beginOffsetExclusive: after` (`begin == end`, with `after >= 1`) for party A; (b) `beginOffsetExclusive: before` for party B (no matching updates in `(before, after]`). | Both calls return HTTP `200` with `updates: []`, `lowestPageOffsetExclusive == begin`, `highestPageOffsetInclusive == end`, and `nextPageToken` absent/empty (settles the untested empty-range rule). | pending CI |
| 2 | `u2_page_token_max_page_size_mismatch` | Same committed window as `u2_paged_read_multi_page` (at least three updates in `(before, after]`). | Call `POST /v2/updates/get-updates-page` with `beginOffsetExclusive: before`, `endOffsetInclusive: after`, `maxPageSize: 1`, `descendingOrder: false`; then replay the returned `nextPageToken` with `maxPageSize: 2` and every other field unchanged. | HTTP `400` with `INVALID_UPDATES_PAGE_TOKEN` (or `INVALID_ARGUMENT`) settles the hypothesis that `maxPageSize` is part of the token checksum even though the five documented preconditions omit it. | pending CI |
| 2 | `u2_paged_read_tailing_token` | Same committed window `(before, after]` with at least one update for party A. | Call `POST /v2/updates/get-updates-page` with `beginOffsetExclusive: before`, `descendingOrder: false`, `maxPageSize: 10`, and `endOffsetInclusive` omitted, then follow `nextPageToken` once past `after`. | Confirms `nextPageToken` stays non-empty even when no further updates exist, verifying why `cdx` must always set `endOffsetInclusive: after`. | pending CI |
| 3 | `u3_rollback_subtree_omitted` | One template with a nonconsuming choice whose body wraps a nested child contract creation and nested choice exercise inside a `try ... catch ...` block that throws and catches an exception, followed in the same outer choice by a sibling contract creation that succeeds. | Record whether `dpm build` compiles `try ... catch ...` (expect a deprecation warning only, unless `-Werror` is set; this repository does not set it); submit the outer choice, record `(before, after]` and `updateId`, and read with `POST /v2/updates/get-updates-page` (`TRANSACTION_SHAPE_LEDGER_EFFECTS`) for the signatory and for a party named only inside the rolled-back sub-block. | Outer `ExercisedEvent` and committed sibling `CreatedEvent` appear for the signatory; zero `Create`, `Exercise`, or `Rollback` events from inside the caught `try` block appear for either party (settles Unknown 3). | pending CI |
