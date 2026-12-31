# Multi-Participant Privacy Scenarios (First Slice)

- **Status:** Draft (post-`v0.3.0`, first slice)
- **Date:** 2026-12-31
- **Scope:** Local multi-participant Canton topology within a single `dpm sandbox` JVM (`dpm` 1.1.3, Canton / Daml SDK 3.7.4), with zero new dependencies.

## 1. Motivation and Scope

Until now, `cdx test` booted a single Canton participant (`sandbox`) and hosted every scenario party on that one participant. Single-participant tests validate Daml ledger-model visibility rules and per-party projection filtering, but they do not exercise Canton's cross-participant sub-transaction privacy protocol: encrypting transaction views across participants over a synchronizer so that a non-stakeholder's participant never receives the contract at all.

This design defines an honest, buildable first slice of multi-participant scenarios that:

1. Lets scenario authors declare 2 to 4 local participants and assign each scenario party to exactly one participant.
2. Boots real, distinct Canton participant nodes connected to one local synchronizer inside a single `dpm sandbox` process, reusing the existing process-group isolation, loopback-only enforcement, reaping, log isolation, and orphan checks.
3. Uploads DARs to every participant, allocates each party on its assigned participant, routes each step to the participant hosting its `actAs` parties, and reads each party's observed projection from that party's own hosting participant.
4. Evaluates existing `expect.visible`, `expect.not_visible`, `expect.authorizers`, `expect.fails`, and `invariants` assertions against genuine cross-participant observations.
5. Preserves 100% byte-for-byte backward compatibility for all existing single-participant scenarios and golden reports.

This feature ships **after `v0.3.0`** and does not alter any `v0.3.0` release artifact.

## 2. User-Facing Scenario Syntax

Format version remains `"1"`. A single optional top-level key `participants` is added to `schemas/scenario.v1.json` and `internal/scenario`:

```yaml
version: "1"
name: two-participant-privacy
dars:
  - .daml/dist/two-participant-privacy-0.0.1.dar
participants:
  - name: bank
    parties:
      - Alice
  - name: counterparty
    parties:
      - Bob
      - Carol
parties:
  - Alice
  - Bob
  - Carol
steps:
  - id: alice-private-note
    actAs:
      - Alice
    create:
      template: "#two-participant-privacy:MP:PrivateNote"
      args:
        owner: $Alice
        reader: $Alice
        label: "bank-only"
    expect:
      visible:
        Alice:
          - "MP:PrivateNote"
      not_visible:
        Bob:
          - "MP:PrivateNote"
        Carol:
          - "MP:PrivateNote"
  - id: shared-deal
    actAs:
      - Alice
    create:
      template: "#two-participant-privacy:MP:PrivateNote"
      args:
        owner: $Alice
        reader: $Bob
        label: "cross-participant"
    expect:
      visible:
        Alice:
          - "MP:PrivateNote"
        Bob:
          - "MP:PrivateNote"
      not_visible:
        Carol:
          - "MP:PrivateNote"
```

### Validation Rules (Fail Closed, Exit 4)

- **Omitted `participants`:** Single-participant mode. Every party is hosted on the default `sandbox` participant. Behavior and golden outputs are unchanged.
- **Count bounds:** When present, `participants` must contain at least `2` and at most `MaxParticipants` (`4`) entries. A 1-participant list is rejected so authors do not accidentally write a single-participant test under multi-participant syntax.
- **Participant names:** Each `name` must match `^[A-Za-z][A-Za-z0-9_-]{0,31}$` and be unique within the scenario.
- **Party assignment (exact partition):**
  - Each participant's `parties` list must be non-empty and contain unique party names.
  - Every party listed under `participants[*].parties` must be declared in top-level `parties`.
  - Every party declared in top-level `parties` must appear in **exactly one** participant's `parties` list. Unassigned parties and multi-hosted parties are refused.
- **Single-participant `actAs` per step:** For every step, all parties in `step.actAs` must be hosted on the **same** participant. Cross-participant co-signing in one command submission is refused at validation time.
- **Strict YAML rules:** Existing strict loader rules apply unchanged: unknown keys, duplicate keys, anchors, aliases, merge keys, explicit tags, and multi-document YAML are rejected.

## 3. Canton Topology, Stand-Up, and Teardown

### Topology: One JVM, One Local Synchronizer, N Distinct Participants

Running N separate `dpm sandbox` JVMs would create N disconnected synchronizers that cannot transact with one another, and would multiply JVM memory and cold-start time. Instead, `cdx` boots **one** `dpm sandbox` process configured with:

- The built-in `sandbox` participant (representing `participants[0]`), bound to the standard 6-port block (`--ledger-api-port`, `--admin-api-port`, `--sequencer-public-port`, `--sequencer-admin-port`, `--mediator-admin-port`, `--json-api-port`).
- `N - 1` additional local Canton participants with fixed internal node identifiers `sandbox_p1`, `sandbox_p2`, `sandbox_p3` (representing `participants[1..N-1]`), declared in a generated mode-0600 HOCON file `participants.conf` inside the per-sandbox `0700` temp directory and passed to `dpm sandbox` via `-c`.
- Each extra participant receives its own disjoint 3-port block (`ledger-api`, `admin-api`, `http-ledger-api`), explicitly bound to `127.0.0.1`, with `storage.type = memory`.
- A generated mode-0600 Canton bootstrap script `participants-bootstrap.sc` (passed via `--bootstrap`) connects each extra participant `sandbox_p1`..`sandbox_p(N-1)` to the local synchronizer at `http://127.0.0.1:<SequencerPublic>` (or uses Canton's local synchronizer connection).

### Security and Injection Resistance

- User-supplied participant names (e.g., `bank`, `counterparty`) **never** appear in the generated HOCON config or bootstrap script. Only the fixed ASCII identifiers `sandbox_p1`..`sandbox_p3` and validated numeric ports (`1024..65535`) are written to those files.
- All `6 + 3*(N-1)` ports are validated disjoint, reserved on `127.0.0.1` via `reserve(...)` immediately before `exec`, verified loopback-only by `CheckLoopback()` (which inspects every socket of the entire process group), and verified free after teardown.
- The process group (`setsid`), pgid verification, `JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics`, `--log-file-name` isolation, SIGINT/SIGKILL teardown, `reap_run`, and `orphan-check` are reused without modification.

### Readiness

1. Wait for `--canton-port-file` to report the `sandbox` participant ready (existing behavior).
2. Poll `GET http://127.0.0.1:<p.JSON>/v2/state/ledger-end` on **every** participant until all N participants return HTTP 200 within `ReadyTimeout`.
3. Run `CheckLoopback()` across the process group before returning control to the runner.

## 4. Execution, Cross-Participant Observation, and Assertions

When `len(scenario.Participants) > 0`:

1. **DAR Upload:** Upload every DAR in `scenario.DARData` / `scenario.DARs` to **every** participant in declared order so all participants have the packages vetted.
2. **Party Allocation:** Allocate each party in `scenario.Parties` on its assigned participant via `AllocateParty`.
3. **Topology Convergence:** Wait until every participant's Ledger API (`GET /v2/parties`) observes all allocated scenario party IDs (polling with a short interval and bounded timeout, failing closed if convergence does not occur). This eliminates races where Participant A submits a transaction referencing a party on Participant B before Participant A observes B's topology mapping.
4. **Per-Participant Observers:** Provision one `internal/observe.Observer` per participant, creating per-party `CanReadAs` reader users on each party's hosting participant.
5. **Step Execution:**
   - Read `before[p] = LedgerEnd(p)` on every participant `p`.
   - Route `SubmitAndWait` (and `Prepare`, when enabled) to the participant hosting `step.ActAs[0]`.
   - After commit, synchronize non-submitting participants:
     - For any non-submitting participant `p` that hosts a derived-witness party (from `Prepare`), poll `LedgerEnd(p)` until `after[p] > before[p]` (bounded timeout) so indexer lag never causes a false `not_visible`.
     - For any other non-submitting participant `p`, wait a brief bounded settle window (e.g., 250 ms) and read `after[p] = LedgerEnd(p)`. If an unexpected leak occurred (such as a planted mutant), Canton delivers the event to `p` and `after[p] > before[p]`.
   - Call each participant's `Observer.Observe(ctx, before[p], after[p])` and combine the per-party projections into `steps[i].observed.byParty`.
6. **Assertions & Report:**
   - Existing `expect.visible`, `expect.not_visible`, `expect.authorizers`, `expect.fails`, and `invariants` evaluators run unchanged over the combined per-party projections.
   - Report metadata records `meta.backend = "sandbox-multi-participant"` and `meta.tier = "T3"` (already reserved in `schemas/report.v1.json`). Single-participant runs continue to emit `"sandbox"` and `"T2"` with byte-identical output.

## 5. Failure Modes and Fail-Closed Behavior

| Failure Mode | Handling | Exit Code |
| --- | --- | --- |
| Invalid `participants` syntax, <2 or >4 entries, duplicate name, unassigned/multi-hosted party, or cross-participant `actAs` | Refused by `scenario.Parse` / `scenario.Validate` before booting any process | 4 |
| Extra participant port out of range, overlapping, or busy | Refused before `exec` (or retried once with a fresh disjoint block); full group teardown | 2 |
| Non-loopback socket bound by any participant | Detected by `CheckLoopback()`; full group teardown; `LOOPBACK-VIOLATION` on teardown | 2 |
| Extra participant fails to start, connect to synchronizer, or answer `/v2/state/ledger-end` | Ready wait times out or leader exits early; full group teardown | 2 |
| Party topology fails to converge across participants within timeout | Fail closed before Step 1; full teardown | 6 (inconclusive) or 2 |
| Any participant's `Observer` fails completeness or witness check | Recorded as inconclusive assertion (`<step>.observe`) | 6 |
| Cross-participant `not_visible` violated (e.g., planted observer leak) | Fails with `OBSERVED-PRESENT` | 1 |

## 6. Resource Limits

- `MaxParticipants = 4` (maximum `6 + 3*3 = 15` loopback TCP ports).
- Single JVM keeps memory footprint within GitHub-hosted `ubuntu-24.04` and `ubuntu-24.04-arm` runner limits.
- Existing limits (`DefaultReadyTimeout = 240s`, `DefaultRunTimeout = 10m`, `MaxScenarioBytes = 256 KiB`, `MaxDARBytes = 32 MiB`, `MaxDARCount = 16`, `MaxDARAggregateBytes = 64 MiB`) apply unchanged.

## 7. Explicitly Out of Scope (Deferred)

- **Multi-synchronizer / multi-domain topologies** and cross-domain contract reassignment.
- **Multi-hosted parties** (one party hosted on multiple participants) and party migration.
- **Multi-participant co-signing** (`actAs` spanning multiple participants in a single step).
- **Remote or non-loopback participants** (e.g., external LocalNet or Docker Compose clusters).
- **Per-participant JWT authentication enforcement** (same local unauthenticated sandbox posture as T2).
- **`cdx mcp` confinement changes** (seccomp-BPF filters and read-only policy are untouched; `internal/mcptools/schemas/scenario.v1.json` is kept byte-equal with `schemas/scenario.v1.json` so `validate_scenario` recognizes `participants`).
- **`cdx dry-run` multi-participant execution** (dry-run remains single-participant `T1` prepare).
- **Value-level transaction debugging.** `cdx` does not build a value-level debugger. `cdx explain` stays the offline error-code catalog. `dpm trace` is the separate plugin for witness explanations, and `dpm debug` is proposed (Canton Dev Fund PR #1387), not shipped, and not part of pinned `dpm` 1.1.3.

## 8. Test Plan

1. **Schema & Parser Unit Tests (`internal/scenario/participants_test.go`):**
   - Valid 2- and 4-participant scenarios parse and validate cleanly.
   - Schema sync test confirms `schemas/scenario.v1.json` and `internal/mcptools/schemas/scenario.v1.json` stay byte-equal and accept valid / reject invalid `participants` blocks.
   - Rejects: 0 or 1 participant, >4 participants, bad or duplicate participant names, empty participant `parties`, undeclared party, unassigned party, party assigned to two participants, cross-participant `actAs`.
2. **Sandbox Backend Unit Tests (`internal/backend/sandbox/multiparticipant_linux_test.go`):**
   - Disjoint port allocation and validation for `N` participants (rejects overlaps and out-of-range ports).
   - Generated HOCON config and bootstrap script contain only fixed internal names (`sandbox_p1`..`sandbox_p3`) and loopback addresses `127.0.0.1`.
   - Fake-`dpm` launch test verifies `-c` and `--bootstrap` flags and clean teardown.
3. **Runner Unit Tests (`internal/runner/multiparticipant_test.go`):**
   - Fake multi-participant ledger & observers verify: DAR uploaded to all participants, each party allocated on its assigned participant, steps routed to hosting participant, cross-participant `visible` and `not_visible` pass, planted visibility leak on participant B fails with `OBSERVED-PRESENT`, and report sets `meta.backend = "sandbox-multi-participant"` and `meta.tier = "T3"`.
   - Single-participant regression check confirms existing `T2` reports and all corpus goldens are unchanged.
4. **Live Two-Participant CI Scenario + Planted Failing Twin:**
   - Example project `examples/multi-participant-privacy/` with two scenarios:
     - Passing scenario (`two-participant-privacy.scenario.yaml`): `Alice` on `bank`, `Bob` and `Carol` on `counterparty`. Verifies bank-only contract is invisible to `Bob` and `Carol` on `counterparty`, and cross-participant contract is visible to `Alice` (on `bank`) and `Bob` (on `counterparty`) while invisible to `Carol` (on `counterparty`). Must exit `0`.
     - Planted failing twin (`two-participant-privacy-mutant.scenario.yaml`): adds `Carol` as observer while keeping `not_visible: { Carol: [...] }`. Must exit `1` with `OBSERVED-PRESENT`.
   - The example and its planted twin are committed. The live CI check (`multi-participant-check` in `ci.sh`, `ci.yml`, and `arm64.yml`) is not wired yet, so a live run of two participants under pinned `dpm sandbox` 3.7.4 is not yet proven.

## 9. Prior art, and why not canton-devkit LocalNet or Dev Fund #935

Two existing efforts already start and check multi-participant Canton networks:

- **canton-devkit LocalNet from a config file.** [canton-devkit](https://github.com/bitdynamics-ab/canton-devkit) added a config-driven LocalNet flow: start a LocalNet from a config file (#474), create the parties and resources the config declares (#478), check a running LocalNet against that config (#479), and cover the flow end to end (#481). Later changes run DAR and token commands across synchronizers and validators (#485).
- **Canton Dev Fund proposal #935, Multi-Synchronizer Tooling.** [Proposal #935](https://github.com/canton-foundation/canton-dev-fund/pull/935) is an approved Dev Fund proposal for tooling around multi-synchronizer setups.

`cdx` does its own local multi-participant sandbox for this first slice, for these reasons:

- The slice needs no Docker, no LocalNet, and no new dependency. It reuses the pinned `dpm sandbox` (dpm 1.1.3, Canton 3.7.4) and the existing sandbox lifecycle: process-group isolation, loopback-only checks, log isolation, reaping, and orphan checks.
- The value of the slice is the privacy assertions (`visible`, `not_visible`, `never`) over observations read from each party's own participant. That is separate from starting or operating a LocalNet.
- A LocalNet or multi-synchronizer backend remains a later option. This slice does not grow a second orchestration layer for it.

Compatibility: the user-facing `participants` declaration names only a logical participant `name` and the `parties` hosted there. It has no sandbox node names, ports, Docker settings, or LocalNet settings. The same scenario file can later be pointed at a devkit-managed LocalNet, including a multi-synchronizer LocalNet, without changing the scenario syntax. Backend choice stays outside the scenario file.

Neutrality rule: `schemas/scenario.v1.json` (and its byte-equal copy under `internal/mcptools/schemas/`) must not name a backend, a sandbox node, a port, or a loopback address in the `participants` property or the `participant` definition. The current backend may be described in prose docs, but not in the schema that editors and a later backend share.

Benchmark kept in view: canton-devkit #479 checks a running network against its config. The matching `cdx` behavior is the pre-step check that every declared participant is ready and that party topology has converged, failing closed before step 1. That check is implemented in the runner, but it is not yet proven by a live two-participant CI run.
