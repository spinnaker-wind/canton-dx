# S5: Sandbox time control (out of v0.1 scope)

- Status: Draft — deferred from v0.1; pending a maintainer confirmation of the v0.1 limit
- Date: 2026-11-25
- Tags: time, static-time, sandbox, spike
- **Who this is for:** Contributors and Continuous Integration (`CI`) maintainers. **You will need:** `dpm` `1.1.3` and Daml Software Development Kit (`SDK`) `3.7.4` ([versions.env](../../../tooling/versions.env)).

This note records how the sandbox clock can be controlled. Per the maintainers' v0.1 design decisions, `--static-time` and Ledger API `TimeService` stay **out of v0.1** scope. v0.1 scenarios therefore omit `advanceTime` and may only assert relative ordering of events, because a wall-clock sandbox does not offer a settable ledger clock in this release. After v0.1, the preferred route is `dpm script --static-time` as a subprocess. `google.golang.org/grpc` is not an intake candidate for v0.1.

Behavior cites from `digital-asset/canton` `release-line-3.7` use `a027553cead0265a9cfaccd40f2691cb17ae5d32` (`VERSION` `3.7.5-SNAPSHOT`). Cites to the shipped Canton 3.7.4 API use `canton-open-source-3.7.4-api.tar.gz` (sha256 `de0d5968dba1fec983979a63bd9fab2d970a46d44f813ddfecf91745e0dadc8e`).

## Desk-check facts (not a v0.1 implementation plan)

Canton defaults `canton.parameters.clock` to wall-clock (`community/app-base/src/main/scala/com/digitalasset/canton/config/CantonConfig.scala#L369-L370`). Canton `sandbox --static-time` sets `canton.parameters.clock.type = sim-clock` and `canton.participants.sandbox.testing-time.type = monotonic-time` (`community/app/src/main/scala/com/digitalasset/canton/cli/Cli.scala#L538-L542`). Whether the `dpm sandbox` wrapper accepts `--static-time` remains `to verify`.

`TimeService` (`GetTime` / `SetTime`) is gRPC-only in package `com.daml.ledger.api.v2.testing` (`protobuf/ledger-api/com/daml/ledger/api/v2/testing/time_service.proto`, same asset). It is registered only when a testing-time backend or a sim/remote clock exists (`community/participant/src/main/scala/com/digitalasset/canton/participant/ledger/api/LedgerApiServer.scala#L170-L184`; `community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/platform/apiserver/ApiServices.scala#L168-L174`). On a wall-clock sandbox the service is absent (gRPC `UNIMPLEMENTED` is inferred from that wiring, `to verify` live). There is no JSON or HTTP `TimeService` path in the shipped `3.7.4` OpenAPI; the only time-related HTTP path is `/v2/state/convert-record-time-to-offset` (`json-api/ledger-api/openapi-3.7.4.yaml:1254`). A later spike that calls gRPC `TimeService` must use the Ledger API port (this repository's sandbox commands use `--ledger-api-port 18701`, not the stock default).

The Canton `3.7.4` release notes, section "Bounded minimum ledger time", state that `min_ledger_time_abs` or `min_ledger_time_rel` more than `canton.participants.<participant>.ledger-api.command-service.min-ledger-time-max-delay` (default 5 minutes) ahead of ledger time is rejected with `INVALID_FIELD` (GitHub release `v3.7.4`; live behavior `to verify`).

## v0.1 decision and later work

- **v0.1:** Do not enable `--static-time`, do not add a gRPC `TimeService` client, and do not start `google.golang.org/grpc` intake. Omit `advanceTime` from v0.1 scenarios and document this platform limit plainly.
- **After v0.1:** Prefer `dpm script --static-time` as a subprocess (per the maintainers' v0.1 design decisions) rather than a second Ledger API transport.
- Optional CI note (`to verify`): a wall-clock `dpm` `1.1.3` / SDK `3.7.4` sandbox rejects a command whose `min_ledger_time_*` is more than 5 minutes ahead with `INVALID_FIELD`.

## Open CI Checks

- [ ] Confirm the v0.1 limit (no `advanceTime`, relative time assertions only) and, if maintainers want the optional check, the 5-minute `min-ledger-time-max-delay` bound (`to verify`) (**pending CI**).
- [ ] Record the deferral of `--static-time` / `TimeService` and the post-v0.1 `dpm script --static-time` route in this file (**pending CI**).
