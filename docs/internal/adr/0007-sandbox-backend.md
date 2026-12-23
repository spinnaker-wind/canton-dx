# ADR 0007: Sandbox backend

- Status: Accepted
- Date: 2026-11-22
- Tags: sandbox, ci

This is numbered **0007** because ADRs 0001–0006 are reserved for
positioning, Go, observed-as-oracle with the agreement rule,
inconclusive-fails-CI, read-only MCP, and Apache-2.0.
The sandbox-backend decision was not given a number in that reserved
set. It follows spike S4.

## Context and Problem Statement

Each `cdx test` suite needs its own `dpm sandbox` with readiness
detection, no port collisions, a loopback-only bind, process-group
teardown that leaves no orphans, and ports released afterwards.
These are the questions the sandbox spike, S4, was set up to answer.
The cdx specification, which is not in this repository, also fixes
the reuse model: one sandbox per `cdx test` invocation, booted after
the build and stopped at exit, with scenarios kept apart by run-unique
party hints. How should the sandbox backend start, discover, and stop that process?

## Decision Drivers

- Fail closed on a bad process-group id (never `kill -- -` a
  non-numeric or mismatched pgid).
- Prefer the pinned CLI's `dpm sandbox --help` over unversioned docs
  when naming flags (`--port` is only on `sandbox-console`).
- Evidence from a real runner, not only a local HTTP stand-in.
- Keep CI time predictable; two JVMs must actually fit on
  `ubuntu-24.04`.

## Considered Options

- One `dpm sandbox` per suite, explicit disjoint port blocks, readiness
  and discovery via `--canton-port-file`, `setsid` process-group kill
  with pgid verification, loopback checks after start and before stop.
- One sandbox at a time (sequential suites only).
- OS-chosen / port-0 assignment, treating the port file as the only
  source of the bind addresses.

## Decision Outcome

Chosen option: **one `dpm sandbox` per suite**, started with explicit
disjoint port blocks (`--ledger-api-port`, `--admin-api-port`,
`--json-api-port`, `--sequencer-public-port`,
`--sequencer-admin-port`, `--mediator-admin-port`) plus
`--canton-port-file`. The sandbox runs in its own `setsid` process
group; after start the pgid must be numeric and equal to the pid
(brief retry, then fail closed). Teardown sends SIGINT/SIGKILL to
that group only after the same numeric check. Loopback-only bind is
checked after start and again immediately before stop.

This is a **GO** for that model. The S4 evidence run, on 9c211d9,
started two sandboxes at once on `ubuntu-24.04`: both
ready in ~62 s (ledger ports 18701 and 18801), port-file sets
disjoint, 6 loopback listeners and 8 established connections per
group after start and before stop, groups gone, ports released, no
leftover `java`. The same step's smoke test still passed. Evidence
and caveats are in
[docs/spikes/S4-sandbox-backend.md](../spikes/S4-sandbox-backend.md).

Sequential one-at-a-time suites remain an acceptable fallback if a
runner cannot hold two JVMs; each `cdx test` invocation still gets
exactly one sandbox, which is all the reuse model requires.

### Consequences

- The sandbox backend can implement per-suite lifecycle against this CI-proven shape
  without waiting on port-0 or a 50-party timing study.
- Budget about a minute of two-JVM cold start on `ubuntu-24.04`
  (~62 s ready, 1 m 50 s for the fenced step, 4 m 36 s for the sdk
  job on that evidence run). The start budget (`DefaultReadyTimeout` /
  `SANDBOX_READY_TIMEOUT`, 240 s) is unchanged so real S4 still has
  time to start two JVMs.
- The pinned dpm is 1.1.3 (`DPM_VERSION` in `tooling/versions.env`).
  From 1.1.2, dpm force-kills about 10 s after it receives SIGTERM
  (PR #339, prior-art X1); that window still applies to 1.1.3 when a
  parent SIGTERMs dpm or the wrapping job. Our backend and `ci.sh`
  do not SIGTERM a verified sandbox group: they send SIGINT, then
  SIGKILL after the configurable SIGINT grace
  (`DefaultStopTimeout` / `SANDBOX_STOP_TIMEOUT`). Verified
  teardown must finish in 10 s or less so it completes inside dpm's
  SIGTERM-then-SIGKILL window. The Go backend worst case is 9 s
  with 1 s of margin: SIGINT grace 4 s + SIGKILL wait
  `DefaultWaitBound` 2 s + `drainGroup` 1 s + post-keepAlive reap
  1 s + `waitPortsFree` 1 s (`DefaultSettleBound` 1 s for those
  last three). `ci.sh` uses the same numbers
  (`SANDBOX_STOP_TIMEOUT=4`, `S4_WAIT_BOUND=2`,
  `S4_UNVERIFIED_GRACE=2`). Unverified teardown is 6 s (TERM
  grace + SIGKILL wait + post-keepAlive + ports).
- `ci.sh` rejects any reintroduction of the dpm 1.1.2-removed JSON
  tree endpoints (`/v2/updates/trees`, `/v2/updates/flats`,
  `transaction-tree-by-id`, `transaction-tree-by-offset`,
  `transaction-by-id`, `transaction-by-offset`,
  `submit-and-wait-for-transaction-tree`), GET `/v2/package-vetting`,
  or the deprecated GET `/v2/state/active-contracts-page` (prior-art
  X3). Only `ci.sh` and this ADR (which list those paths as
  forbidden) are excluded from the guard.
- The canton-port-file may list only a subset of the bound ports
  (on the evidence run: ledger, admin, json). Combine it with a listener check.
- OS-chosen ports and 50-party allocation cost are not decided here
  and need their own evidence.
- Flag names must follow `dpm sandbox --help` for the pinned SDK, not
  unversioned docs.

### Confirmation

The S4 evidence run was green, plus `./ci.sh sandbox-s4-selftest` for the no-SDK
teardown stand-in. Further sandbox-backend work should keep the two-sandbox
experiment (or an equivalent) in the sdk job until the Go backend
owns the same assertions.
