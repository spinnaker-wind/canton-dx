# S4: sandbox backend

2026-11-22. Spike write-up for S4, the sandbox-backend spike that the cdx
specification (not in this repository) asks for. Results seen on a
GitHub-hosted runner are labelled with the recorded run that produced
them (the failed flag-name run, then the green evidence run). The
decision is recorded in
[docs/adr/0007-sandbox-backend.md](../adr/0007-sandbox-backend.md).
ADRs 0001–0006 are reserved for earlier decisions.

## Question

Can each test suite get its own `dpm sandbox` with:

- dynamic ports, discovered via `--canton-port-file` (or the equivalent)
- readiness detection
- process-group kill
- a loopback-only bind check
- no orphan processes
- ports released afterwards

The spike's brief also asks for cold-start time and the cost of 50 party
allocations on a GitHub runner, because both set how long every CI suite
waits before its first scenario runs. Cold start for two concurrent JVMs was measured on
the evidence run (~62 s). Fifty party allocations were not measured and remain an
open follow-up.

## Method

1. **Reuse the existing sdk job.** The `sandbox-smoke` path already
   starts one `dpm sandbox` with `setsid`, waits on `--canton-port-file`,
   checks every process-group socket is loopback, runs the smoke script,
   SIGINT/SIGKILL the group, and checks the default ports are free. That
   path is unchanged and still runs first.
2. **Add `./ci.sh sandbox-s4` in the same fenced step**, after smoke.
   It starts **two** sandboxes at once, with disjoint explicit port
   blocks (18701–18706 and 18801–18806) passed as the 3.7.4 help flags
   `--ledger-api-port`, `--admin-api-port`, `--sequencer-public-port`,
   `--sequencer-admin-port`, `--mediator-admin-port` and
   `--json-api-port`. Each instance gets its own `--canton-port-file`.
   Both must become ready (ledgerApi in the port file matches the
   requested ledger port) within 240 s, both must bind loopback only
   (checked after start and again immediately before teardown), both
   logs must show `JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics`, the
   port-file port sets must be disjoint, and after process-group
   teardown the groups must be empty, the twelve ports must be free,
   and no `java` process may remain. After `setsid`, each sandbox pid
   is checked to be a numeric pgid equal to that pid (retried briefly,
   then fail closed); the same numeric check is required before a
   group kill.
3. **Local stand-in (no SDK).** `./ci.sh sandbox-s4-selftest` starts two
   loopback `http.server` processes in separate `setsid` groups, runs the
   same socket, pgid, and teardown assertions, removes its temp dirs,
   and is invoked from `./ci.sh test`. It does not install or start dpm,
   Java or a Daml SDK.
4. **Log hygiene.** Sandbox log tails (smoke and S4) go through
   `tooling/sandbox-log-filter.py` and the existing `::stop-commands::`
   fence. The filter decodes UTF-8 with `errors='replace'` and drops
   U+FFFD as well as C0 (except tab/newline), DEL and C1. The fenced
   step runs `exec 2>&1` before `::stop-commands::` so ci.sh's stderr
   cannot appear after the resume line in the combined log.

Port 0 / OS-ephemeral assignment is **not** used. A 2021 Canton forum
thread said Canton does not auto-pick free ports from port 0; this
spike uses explicit disjoint port sets and treats the port file as the
source of truth for the keys it contains, plus `ss` for the full
listener set.

## Flag-name correction

The first recorded GitHub-hosted run of this spike, on
`2e1bd6da59de47349fb50e603cec3ccdcaf5d535`, failed after smoke passed
(`listen OK` on 6864–6869, loopback, `sandbox stopped; ports released`).
S4 printed `dpm CLI 1.1.3` and `S4: dpm sandbox --help`. The Canton
v3.7.4 help-like text appeared three times, then the step exited 1.

What actually happened (the earlier "killed silently / help exit
non-zero / three command sections in one `--help`" reading was wrong):

- `dpm sandbox --help` **succeeded**. It was invoked once and printed
  the real 3.7.4 help.
- The first S4 commit then launched both sandboxes with `--port`,
  taken from the unversioned [sandbox docs](https://docs.canton.network/sdks-tools/development-tools/sandbox).
  `dpm sandbox` and `sandbox-interactive` have no `--port` flag;
  `--port` exists only under `sandbox-console`. The sandbox flags are
  `--ledger-api-port`, `--admin-api-port`, `--json-api-port`,
  `--sequencer-public-port`, `--sequencer-admin-port`,
  `--mediator-admin-port`, and `--canton-port-file`.
- Both sandboxes rejected `--port` and wrote a usage-error tail (the
  help text again) into their logs, then exited. The ready-wait
  noticed that and failed **loudly** with
  `ci.sh: s4-a exited before it became ready` (this was before the
  `S4 FAIL:` prefix). The three help-like copies in the step log were
  the one captured `--help` dump plus the two sandboxes' usage-error
  tails.

The 9c211d9 follow-up captures help once into a file, greps the
required flags from that file, launches with the six real port flags
plus `--canton-port-file`, and prints `S4 FAIL: <reason>` on S4
failure paths. The 18701–6 / 18801–6 blocks are unchanged and do not
collide with the default 6864–6869 smoke ports when all six flags are
set.

## Evidence run

The follow-up recorded GitHub-hosted run, on
`9c211d96fc33e0f38a43deae3c94edf2aea53c9f`, was **green**. Line
numbers below are from the sdk job's raw log.

- 435: smoke still passed (`sandbox stopped; ports released`).
- 438: `==> S4: dpm sandbox --help captured once (129 lines, exit 0)`.
- 568: `==> S4: required flags present (six port flags plus --canton-port-file)`.
- 571: `==> S4 both ready after ~62s (s4-a ledger=18701, s4-b ledger=18801)`.
- 574: `s4 port sets disjoint: a=[18701, 18702, 18706] b=[18801, 18802, 18806]`.
  The canton-port-file listed three ports per instance (ledger, admin,
  json). `ss` still showed six listeners per group, so the sequencer
  and mediator ports were bound but not named in the file.
- 575–634: 56 `listen OK` and `estab OK` lines, all on
  `[::ffff:127.0.0.1]`, with no `BAD` lines. Each of s4-a and s4-b had
  6 listeners and 8 established connections, after start and before
  stop.
- 643: `==> S4 PASS: two sandboxes, disjoint ports, loopback only, groups gone, ports released, no leftover java`.
- 644: the `::***::` resume marker, with nothing from S4 after it.

The fenced step took 1 m 50 s and the sdk job 4 m 36 s.

## Findings

| Claim | Evidence | Status |
|---|---|---|
| Process-group start, loopback-only listeners (after start and before stop), SIGINT/SIGKILL teardown, group empty, ports released, temp dirs removed, pgid numeric and equal to pid | `./ci.sh sandbox-s4-selftest` (two loopback HTTP servers) | **Verified locally** |
| Log tail filter: C0 except tab/newline, DEL, C1 as code points, invalid UTF-8 and U+FFFD dropped; U+0800 (UTF-8 `E0 A0 80`) kept | `tooling/sandbox-log-filter_test.py` | **Verified locally** |
| `dpm sandbox` / `sandbox-interactive` accept `--ledger-api-port` and the other five port flags plus `--canton-port-file`; `--port` is only on `sandbox-console` | Help text from the flag-name run and the captured 129-line help on the evidence run (dpm 1.1.3, Canton v3.7.4, exit 0). Unversioned docs had listed `--port`. | **Observed on the flag-name run and the evidence run** |
| One sandbox on the default ports, readiness via `--canton-port-file`, loopback check, group teardown, default ports released | `sandbox-smoke` in the same fenced step | **Shown on CI**, including the flag-name run and the evidence run (raw log line 435 on the evidence run) |
| Two concurrent `dpm sandbox` JVMs, requested ledger ports honoured, disjoint port files, both loopback after start and before stop, both torn down, no leftover `java`, two-JVM cold start ~62 s | `sandbox-s4` in the sdk job, evidence run | **Observed on the evidence run** |
| Stop-commands token is not expanded in the step's command echo | The `run:` script assigns `fence=...` and only prints it via `printf '...%s...' "$fence"` on the two marker lines. The runner's pre-step echo is the script *text* (`$fence`), not the value. The script does not use `set -x`. | **Verified by inspection** of `.github/workflows/ci.yml` |
| Resume marker appears as `::***::` in the GitHub log; nothing from S4 after it on the evidence run | evidence run raw log line 644 | **Observed on the evidence run**. `exec 2>&1` before `::stop-commands::` is now structural so stderr cannot land after resume (the flag-name run had post-resume output; the evidence run happened to show none). |
| `::add-mask::` on the fence token | Not added. See "Workflow command token" below. | Inspection of the [actions/runner](https://github.com/actions/runner) `ActionCommandManager` (main, 2026-11-22) |

## Workflow command token

The fence token is 32 hex characters from `/dev/urandom`, checked against
`^[0-9a-f]{32}$`, generated before `./ci.sh` runs, and interpolated only
into `::stop-commands::<token>` and the resume line `::<token>::`.

The fenced step runs `exec 2>&1` **before** `::stop-commands::`, so
ci.sh's stderr shares the stdout stream and cannot appear after the
resume marker in the combined log.

`::add-mask::` is **not** used:

- Commands are parsed from the process's **raw** stdout
  (`ActionCommandManager.TryProcessCommand` calls `ActionCommand.TryParse`
  / `TryParseV2` on `input`, then compares the in-memory `_stopToken`).
  Masking therefore would not, on current runner code, stop resume from
  being recognised.
- However, for any stop-commands token **longer than 6 characters** the
  runner already calls `HostContext.SecretMasker.AddValue(_stopToken)`
  when it processes `::stop-commands::`. An explicit `::add-mask::` of
  the same value is redundant. The evidence run showed the resume line as
  `::***::`.
- Because masking is already applied by the runner, and because a mask
  registered *before* `::stop-commands::` is an extra moving part we do
  not need, this workflow does not emit `::add-mask::`.

## Verdict: GO

**GO** for parallel per-suite sandboxes with explicit disjoint port
blocks. Two concurrent `dpm sandbox` JVMs became ready in ~62 s on
`ubuntu-24.04` (the evidence run), bound loopback only, honoured the requested
ledger ports (18701 and 18801), tore down cleanly (groups gone, ports
released, no leftover `java`), and left the smoke test passing in the
same step.

That is enough to close S4's lifecycle question and to start the
sandbox backend against this model. It is **not** a GO for OS-chosen / port-0
assignment, and it does not include a 50-party allocation timing
figure. Those remain open follow-ups. The ~62 s two-JVM cold start is
a CI-time cost to budget for (the fenced step was 1 m 50 s and the
sdk job 4 m 36 s on the evidence run).

If a later runner cannot hold two JVMs (memory or bind failure), the
sandbox backend can fall back to one sandbox at a time. That still keeps the reuse model
of one sandbox per `cdx test` invocation, booted after the build and
stopped at exit.

## Open follow-ups

- **50 party allocations.** Not measured. Needed for S4's performance
  question; requires ledger API party allocation on a live sandbox.
- **Port 0 / OS-chosen ports.** Not tested. This spike used explicit
  blocks. A later check is required before the sandbox backend relies on ephemeral
  assignment.
- **canton-port-file coverage.** On the evidence run the file listed three ports
  per instance (18701/18702/18706 and 18801/18802/18806 — ledger,
  admin, json). Six listeners were bound. The sandbox backend should treat the file
  as source of truth for the keys it contains and use `ss` (or the
  equivalent) for the full listener set.
- **CI-time cost.** Record ~62 s as the two-JVM cold-start sample on
  `ubuntu-24.04`. The 20-minute step / 50-minute job caps have plenty
  of headroom at 1 m 50 s / 4 m 36 s, but a suite that boots two
  sandboxes should expect about a minute of ready-wait.
- **`--port-file` vs `--canton-port-file`.** ci.sh historically used
  `--canton-port-file` because an earlier note said dpm 1.1.3 had no
  `--port-file`. Current docs list both. S4 keeps `--canton-port-file`.
- **Docs vs `--help`.** Unversioned sandbox docs listed `--port`. The
  3.7.4 binary uses `--ledger-api-port` for `dpm sandbox`. Prefer the
  pinned CLI's `--help` over unversioned docs when wiring flags.
- **Runner memory.** Two Canton JVMs fit on the evidence run's
  `ubuntu-24.04` runner. If a later job is killed or a sandbox exits
  before ready, prefer sequential suites for the sandbox backend.
