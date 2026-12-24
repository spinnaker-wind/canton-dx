# CI and process hardening tools

**Who this is for / You will need.** Maintainers who operate CI for this repository, and the reviewer who needs the CI result for an exact commit. You need `python3` (3.11 or later, standard library only) and `bash`. The tools below read data you give them, or, for the two that call the GitHub API, a token from an environment variable. Nothing here installs anything. The reasoning behind each tool and its test table is recorded in a maintainer design note under `docs/internal/`, which is not part of the user documentation.

All commands run from the repository root. Every Python tool is started as `python3 -I -B tooling/<name>.py` (isolated mode, no bytecode files) and has a test next to it that `./ci.sh test` runs.

## 1. Reap check (`./ci.sh reap-selftest`)

`corpus-golden` and `scenario1-golden-twice` run every `cdx test` through `reap_run` in `ci.sh`. It fails the step when `cdx` leaves a defunct (zombie) child: one that stays for two consecutive 0.1 s samples while `cdx` runs, or one still in `cdx`'s process group after it exits. The exit status of `cdx` is otherwise passed through. `./ci.sh reap-selftest` proves the check can fail: it plants a child that its parent never waits for and expects the check to fail. It also asserts that `quickstart-verify.yml` keeps `options: --init` for its bare container. The step runs in the `go` job of `ci.yml` and inside `./ci.sh all-go`.

```sh illustrative
./ci.sh reap-selftest        # about 3 seconds, no sandbox, no SDK; ends with: ==> reap-selftest PASS
```

## 2. Job triage hint (`tooling/ci_triage.py`)

When every job of a run fails within seconds with `runner_id 0` and no steps, or a job waits in the queue for more than 10 minutes, the cause is almost always the Actions spending limit and not the code. The tool prints one line per job and, when any job is suspect, the fixed hint `runner_id 0 or queued >10 min = check Actions spending limit first`.

```sh illustrative
# jobs.json is the body of GET /repos/spinnaker-wind/canton-dx/actions/runs/<run id>/jobs
python3 -I -B tooling/ci_triage.py jobs.json     # exit 0 nothing suspect, 3 suspect, 2 unreadable input
```

## 3. govulncheck staleness (`tooling/vuln_staleness.py`)

Looks at the last COMPLETED successful scan of `main` (a `ci.yml` run on `main` from a push, the nightly schedule or a manual dispatch), not at the cron wake. Warns above 26 hours, stale above 36 hours or when there is no such run. Every push to `main` runs `./ci.sh vuln` in the `go` job, so the nightly run is the backstop.

```sh illustrative
# runs.json is the body of GET /repos/spinnaker-wind/canton-dx/actions/workflows/ci.yml/runs?branch=main&status=completed&per_page=50
python3 -I -B tooling/vuln_staleness.py runs.json     # exit 0 fresh, 10 warn, 11 stale, 2 bad input
```

## 4. Completion signal (`ci-handoff.yml`, `tooling/ci_handoff.py`)

After the workflow file is on `main`, every completed `ci` run on a pull request gets one comment whose first line is `<!-- cdx-ci-handoff:v1 sha=<40 hex> run=<run id> attempt=<n> -->`, followed by a table of the job conclusions. Look for the marker with the head SHA you care about. The comment is information only; it is not an approval and not a check. To post any missing signal for open pull requests (for example after an outage), run the workflow **ci-handoff** by hand from the **Actions** tab (Run workflow), which runs `reconcile`. The script never runs code from a pull request and posts only validated fields; the details are in the header of `tooling/ci_handoff.py`.

## 5. Credential preflight (`tooling/cred_preflight.py`)

Run it before a land. It reads the token from one environment variable (default `CDX_GH_TOKEN_ORG`), checks that the credential can read and write Actions and how many days remain, and lists any other `CDX_GH*` variable by name so a dead one can be removed. It never prints the token or anything derived from it.

```sh illustrative
python3 -I -B tooling/cred_preflight.py --repo spinnaker-wind/canton-dx --expect CDX_GH_TOKEN_ORG
# exit 0 all OK, 10 warning, 11 failure (missing scope, near expiry, dead credential), 2 usage error or variable unset
```

The write probe is a `POST` to `actions/runs/0/cancel`. Run id 0 never exists, so an allowed credential gets 404 and nothing changes. Rotating a credential is the owner's action; this tool only reports.

## 6. Scaffold check (`./ci.sh scaffold-check` and `./ci.sh scaffold-selftest`)

`cdx new` writes a Daml project from a built-in template. Its Go tests prove that the files are written, but only the pinned dpm and Daml SDK can prove that what it writes builds and passes. `scaffold-check` closes that gap in the `sdk` job of `ci.yml`, as its last step, after `corpus-golden`:

1. It creates one fresh directory with `mktemp -d` (under `$RUNNER_TEMP`, `$TMPDIR` or `/tmp`). An `EXIT` trap removes it however the step ends, and the step then fails if the directory still exists.
2. For each template (`basic`, `multi-party`) it runs `cdx new --template <name> ci-<name>` there, then `dpm build`, `dpm test` (at least one test must report passed, as in `corpus-test`) and `cdx test --report <file> scenarios/main.scenario.yaml` **twice** (through `reap_run`, so a defunct child also fails it) inside the generated project, each run on its own fresh sandbox and each writing its normalized report. Both runs must exit 0, both reports must be non-empty, and the two normalized reports must be byte-identical (`cmp`) (two-run determinism requirement). The sandbox runs with authorization off, the default.
3. It forces `DPM_AUTO_INSTALL=false` and uses the pinned dpm through `CDX_DPM`. It never sets `JAVA_TOOL_OPTIONS`: the value from the workflow must reach the JVMs, and the step fails if it lacks `-XX:-UseBASE64Intrinsics` (the JDK Base64-intrinsics workaround flag).
4. Failing twin: it generates one more `basic` project, changes the expected authorizer of the create step from `Alice` to `Bob` (one line, count checked before and after), and runs `cdx test`. The exit status must be exactly 1 (assertion failed). 0 would mean the check cannot fail; 4, 2 or 10 mean a different problem, not the planted assertion.

`scaffold-selftest` needs no dpm, no Java and no sandbox, so it runs in the `go` job and inside `./ci.sh all-go`. It checks `bash -n ci.sh` and, when `shellcheck` is installed, the scaffold block of `ci.sh`; checks that `ci.yml` runs `scaffold-check` in the `sdk` job and has no `pull_request_target`; and then drives the same harness with the real `cdx new` and a stub `dpm` and `cdx test`. Each planted fault must be reported: a twin that exits 0 or 4, a failing `dpm build`, a test run with no passed test, a failing `cdx test` on a good project, a second run whose normalized report differs from the first, a run that writes no report, a missing `-XX:-UseBASE64Intrinsics` flag, and a temporary directory that is left behind. It also fails if a template is added to `cdx new` but not to `SCAFFOLD_TEMPLATES` in `ci.sh`.

```sh illustrative
./ci.sh scaffold-selftest    # a few seconds, no sandbox, no SDK; ends with: ==> scaffold-selftest PASS
./ci.sh scaffold-check       # sdk job only: needs the pinned dpm, the Daml SDK, a JDK and JAVA_TOOL_OPTIONS
```

## 7. Selftest cleanup and host isolation

`matrix-selftest` runs `step_matrix_golden` against a stub `cdx`. Its `run_matrix` helper sets `TMPDIR="$work"`, so the orphan baseline that `step_matrix_golden` takes is created inside the selftest's own work directory instead of the shared `/tmp`. An `EXIT` trap in the same subshell removes that baseline when the run ends, including the three negative cases (golden mismatch, wrong exit, missing golden) that stop early. After every run, `matrix_no_baseline_left` fails the selftest if the work directory still holds a `cdx-orphan-*` file. It looks only in that private directory, never in the shared `/tmp`.

`run_matrix` also sets `CDX_ORPHAN_PATTERN="canton-selftest-fake"` and `ORPHAN_WAIT=1`, as `corpus-selftest` does, so the ok case does not depend on the real process list of the host. One extra run (`STUB_MODE=host-process`) has the stub start a detached process whose command line looks like `java`/canton after the baseline was taken. The ok case must still pass and still log `orphan-check PASS`.

`scaffold-selftest` installs an `EXIT` trap right after it creates its work directory, so the directory is removed on failure paths too, not only on success.

## 8. Prepare spike (`./ci.sh prepare-spike` and `./ci.sh prepare-spike-selftest`)

This spike checks: does the JSON Ledger API endpoint `POST /v2/interactive-submission/prepare` interpret commands for ordinary local parties on the pinned sandbox (dpm 1.1.3, Daml SDK 3.7.4), and does a prepare leave the ledger unchanged? Its answers feed the prepare-local-parties and prepared-transaction-decode spike reports, which are kept with the maintainer records under `docs/internal/`. It runs as the last step of the `sdk` job, after the scaffold check.

How it works:

1. `ci.sh` starts one sandbox with Ledger API authorization off, on its own port block (18901 to 18906, JSON API on 18906), in its own process group, with the standard sandbox flags. It checks that the JVM picked up `-XX:-UseBASE64Intrinsics` and that every socket is loopback, before and after the spike. An `EXIT` trap stops the sandbox and removes its temporary directory, and the step then checks that every port is free.
2. All spike logic is in `tooling/spike/prepare_spike.py` (Python standard library only). It uploads the smoke DAR, allocates two local parties, creates a separate prepare user, waits for the ledger end to settle, and then sends one prepare per matrix row: local single `actAs`, multi `actAs`, a missing-authorization failure, a contract-not-found failure, and hashing schemes V2, V3, V4 and the server default. V2 rows and the two failures are assertions, and each failure must return its exact error code (`DAML_AUTHORIZATION_ERROR` for the missing authorization, `COMMAND_PREPROCESSING_FAILED` for the malformed contract id); a generic `400` or another code fails the row. V3, V4 and the default are recorded only. Every prepare sends `synchronizerId` (read from `GET /v2/state/connected-synchronizers`) and an empty `packageIdSelectionPreference`, which the 3.7.4 JSON API requires.
3. Safety rules, each failing closed with exit 1: the ledger end is read right before and right after every prepare and once more after a short settle delay, and any change fails the step; every request passes an allowlist that refuses any path containing `execute`, `submit` or `/v2/commands` before any network call, so the spike never calls execute (with or without a signature) and never submits; the script reads no environment variable, sends no `Authorization` header, ignores proxy settings, refuses redirects and accepts only a loopback `http` URL.
4. The readAs-only rows of the prepare-local-parties spike note are not run: they are not verifiable without sandbox auth, and are deferred to the sandbox-auth follow-up and remote-endpoint support.
5. Every request and response, a `results.json` with per-row verdicts and a `provenance.json` (SDK and dpm pins, the exact sandbox and spike commands with the temporary `--out` directory recorded as `<out>` and no absolute path, the DAR sha256, the party ids and the sha256 of every file) are printed to the log as base64 blocks between `-----BEGIN CDX-S0-FILE name=... bytes=... sha256=...-----` and `-----END CDX-S0-FILE name=...-----`, at most 256 KiB per file and 1 MiB in total. Base64 has no `:`, so a block line can never be read as a workflow command, and the step also runs inside the usual stop-commands fence. No upload action is used.

Exit codes of the script: 0 every assertion held; 1 a safety rule or an asserted row failed; 2 setup error (sandbox not ready, DAR upload or party allocation failed).

`prepare-spike-selftest` needs no dpm, no Java and no sandbox, so it runs in the `go` job and inside `./ci.sh all-go`. It runs `bash -n ci.sh`, checks the `ci.yml` wiring (with a failing twin: a copy without the step must be caught), and runs `tooling/spike/prepare_spike_test.py` against a fake sandbox on a loopback port. Its planted twins must fail: a prepare that moves the ledger end, a commit that lands only in the settle window, an execute or submit call (refused before any I/O, and the fake server never sees it), a sandbox that refuses local parties, an error row answered with a different code, absolute paths in the provenance, a redirect, and non-loopback URLs. It also checks the committed real fixtures in `internal/prepared/testdata/real/sdk-3.7.4/`: every file's sha256 against `provenance.json`, no absolute path in the provenance, and every request and response against the hand-written `expected.json`.

```sh illustrative
./ci.sh prepare-spike-selftest   # a few seconds, no sandbox, no SDK; ends with: ==> prepare-spike-selftest PASS
./ci.sh prepare-spike            # sdk job only: needs the pinned dpm, the Daml SDK, a JDK and the built smoke DAR
```

## 9. Dry-run check (`./ci.sh dry-run-check` and `./ci.sh dry-run-selftest`)

`cdx dry-run` ([cdx-dry-run.md](cdx-dry-run.md)) prepares one command on a throw-away sandbox. Its Go tests use fake ledgers and the real prepare answers captured from SDK 3.7.4; they cannot prove that the real participant accepts the request cdx builds, that the default user `cdx` may prepare on the authorization-off sandbox, that the ledger end really stays put, or that two real runs give the same normalized tree. `dry-run-check` proves those four things live. It runs in the existing `sdk` job of `ci.yml` (no new job, no new permission, no new network access, no token), as the step after the prepare spike, and it inherits the job's JDK advisory flag (`-XX:-UseBASE64Intrinsics`, set through `JAVA_TOOL_OPTIONS`).

What it does, in one fresh directory made with `mktemp -d` (removed by an `EXIT` trap; the step fails if the directory is still there):

1. **Two scenario targets, each run twice.** For the `basic` template (step `create-note`, required authorizer `Alice`) and the `multi-party` template (step `accept`, required authorizer `Bob`; the earlier step `create-proposal` really commits first, so the prepared exercise uses a contract id the runner substituted) it runs `cdx new`, `dpm build`, and then `cdx dry-run scenarios/main.scenario.yaml --step <id> --expect-success --format json` **twice**, each time on its own fresh sandbox, through `reap_run` (a defunct child of cdx fails the step).
2. **Per-document assertions.** Each JSON document must have schema `cdx-dry-run/v0`, outcome `interpretable`, a non-empty tree, a 64-hex prepared-transaction hash, exactly the required authorizers above (in the full and the normalized view), a **non-empty `costEstimation` object** (presence and shape only, never a value), and **`ledgerEnd.before` equal to `ledgerEnd.after`**: the ledger end is unchanged across the prepare. The normalized view must hold no ledger party id (no string containing `::`) and no raw contract id.
3. **Two-run normalized equality.** The `normalized` objects of run 1 and run 2 must be equal as canonical JSON (sorted keys). Party ids, contract ids, the hash, offsets and cost are not in that view, so any difference is a real difference in the interpreted tree.
4. **One real rejection.** An ad-hoc `cdx dry-run --exercise 00<32 x 0x11> --choice Archive` of a non-suffixed V1 contract id must be answered with a rejection: code `COMMAND_PREPROCESSING_FAILED`, HTTP 400, tree absent, ledger end unchanged. It matches the `interp-fail-contract-not-found` fixture, now through the real cdx path.
5. **Orphan check.** After the runs, `orphan-check` fails the step if any `dpm`, `canton` or `java` process exists that was not there when the step started. This is the repository-level orphan check that [cdx-dry-run.md](cdx-dry-run.md) refers to.
6. **Failing twin, in the live step.** Using the real documents of the first target, the step plants six faults and requires each to be refused: a ledger end that moved (`after = before + 1`), a wrong outcome, a ledger party id in the normalized view, a missing `costEstimation`, an empty `costEstimation`, and (for equality) an extra authorizer. If any planted copy is accepted, the check could not fail, and the step fails.

`DPM_AUTO_INSTALL` is forced to `false`, the pinned dpm is used through `CDX_DPM`, and `JAVA_TOOL_OPTIONS` is only read: the step fails closed if it lacks `-XX:-UseBASE64Intrinsics`. It takes five sandbox boots (two targets twice, one ad-hoc rejection), and its step timeout is 25 minutes.

`dry-run-selftest` needs no dpm, no Java and no sandbox, so it runs in the `go` job and inside `./ci.sh all-go`. It checks `bash -n ci.sh` and, when `shellcheck` is installed, the dry-run block of `ci.sh`; checks that `ci.yml` runs `dry-run-check` in the `sdk` job and `dry-run-selftest` in the `go` job (with a failing twin: a copy without the step must be caught); **parses `ci.yml` as YAML** with the repository's own YAML library (`go.yaml.in/yaml/v3`, run through a small program written to a temporary directory, no new tool), because the line-grep wiring checks cannot see a syntax error, and a workflow that does not parse makes GitHub start a run with no jobs; the parser must also refuse a copy in which a quoted string is split by a newline; runs the assertion program on hand-written documents (every planted fault, a duplicate JSON key, unreadable input and a usage error must be refused); and then drives the whole harness with the real `cdx new`, a stub `dpm` and a stub `cdx dry-run`. Each planted fault must be reported: a ledger end that moved, a second run that differs, a `cdx dry-run` exit code of 3, a wrong authorizer, a wrong schema, a party id in the normalized view, an empty tree, a wrong rejection code, a wrong outcome, a failing `dpm build`, a missing `-XX:-UseBASE64Intrinsics` flag, and an assertion program that always says yes (the live twin must catch that).

```sh illustrative
./ci.sh dry-run-selftest   # a few seconds, no sandbox, no SDK; ends with: ==> dry-run-selftest PASS
./ci.sh dry-run-check      # sdk job only: needs the pinned dpm, the Daml SDK, a JDK and JAVA_TOOL_OPTIONS
```

If you add a template to `cdx new`, add a target for it to `DRYRUN_TARGETS` in `ci.sh` only if it has a scenario step worth preparing; the entry has the form `template:step:Authorizer1,Authorizer2`.

## 10. Example check (`./ci.sh example-check` and `./ci.sh example-selftest`)

`examples/vault-starter-privacy` ([README](../examples/vault-starter-privacy/README.md)) is a Daml example whose Go tests prove only that its files agree with each other. `example-check` is the live proof, and it is the step that turns the example's "expected" results into observed ones. It runs in the existing `sdk` job of `ci.yml` (no new job, no new permission, no new network access, no token), right after the sandbox smoke step (before the corpus steps, so that a red run says so early), and it inherits the job's JDK advisory flag (`-XX:-UseBASE64Intrinsics`, set through `JAVA_TOOL_OPTIONS`). The design note for this step, with the spec-first oracle table, is kept with the maintainer records under `docs/internal/`.

What it does, in one fresh `mktemp -d` directory that an `EXIT` trap removes (removal is checked), on a **copy** of the example:

1. `dpm build` and `dpm test` (at least one passed test).
2. `cdx test --report ... scenarios/main.scenario.yaml` must exit **0**. Every assertion in the report must be `pass`, and the twelve ids in `EXAMPLE_MAIN_IDS` (the `visible` and `authorizers` ids of the four steps, and `invariants[0].never` and `invariants[1].never`) must all be present.
3. `cdx test` of `scenarios/divulgence.scenario.yaml` must exit 0 with its four ids passing, and the divulged nested-node assertion (`consuming-borrow.expect.visible[Funder][Divulgence:DivulgedPosition]`) must carry the evidence `derived: witness` and `observed: present`.
4. **The mutation twin.** `examples/vault-starter-privacy/mutate.sh` makes a temporary mutated copy (one line, `observer funders`, added to `BorrowPosition`). `cdx test` of its main scenario must exit **exactly 1**. Exit 0 would mean the check cannot fail, and exit 2 means the mutant does not build, which proves nothing. Exactly one assertion may fail: `invariants[1].never` with the reason `OBSERVED-PRESENT`, and `invariants[0].never` must pass.
5. **The divulgence twin.** `scenarios/divulgence-never-twin.scenario.yaml` asserts the opposite of the divulged case and must exit exactly 1, failing only `invariants[0].never` with `OBSERVED-PRESENT`.
6. `orphan-check` against a baseline taken before the runs, and then a **failing twin of the assertion program**: from copies of the real reports it plants a missing id, an inconclusive assertion, a failing assertion, a mutant report whose failure was turned into a pass, and a failing divulgence assertion; each must be refused, or the step fails with "so it cannot fail".

`DPM_AUTO_INSTALL` is forced to `false`, the pinned dpm is used through `CDX_DPM`, and `JAVA_TOOL_OPTIONS` is only read: the step fails closed if it lacks `-XX:-UseBASE64Intrinsics`. It takes four sandbox boots, and its step timeout is 15 minutes. After every `cdx test` run it prints a diagnostic dump of the report (step statuses and each non-pass assertion with its reason), never as a verdict. When a `cdx test` run of example-check or corpus-golden ends with a status the step did not expect, it also prints the end of the sandbox's own log (last 200 lines, then the error and stack-trace lines with context), redacted for anything token-like. The assertions are one Python 3 standard-library program (`python3 -I -B -c`); it refuses duplicate JSON keys, duplicate assertion ids, an empty assertion list and a document that is not `cdx.report.v1`.

`example-selftest` needs no dpm, no Java and no sandbox, so it runs in the `go` job and inside `./ci.sh all-go`. It checks `bash -n ci.sh` and, when `shellcheck` is installed, the example block of `ci.sh`; checks that `ci.yml` runs `example-check` in the `sdk` job and `example-selftest` in the `go` job (with a failing twin: a copy without the step must be caught; `dry-run-selftest` parses the whole `ci.yml` as YAML); runs the assertion program on hand-written reports; and then drives the whole harness, on the real example files and the real `mutate.sh`, with a stub `dpm` and a stub `cdx test`. Each planted fault must be reported by its message: a failing build, no passed test, a main scenario that exits 1 or 6, a report with a missing id, a divulgence run without the witness evidence, a mutant that exits 0 or 2, a mutant whose wrong or extra assertion fails, a wrong reason, an inconclusive mutant, a twin that exits 0 or fails the wrong id, a missing `-XX:-UseBASE64Intrinsics` flag, and an assertion program that always says yes. The stub run starts no real process, so the orphan check is exercised only live.

The required ids are in `ci.sh` (`EXAMPLE_MAIN_IDS`, `EXAMPLE_DIV_IDS`, `EXAMPLE_TWIN_IDS`). The Go test `TestCIAssertionIDsMatchScenarios` in the example directory rebuilds them from the three scenario files with the strict loader and fails in `all-go` if they drift apart, so a scenario edit must change the lists in the same commit.

```sh illustrative
./ci.sh example-selftest   # a few seconds, no sandbox, no SDK; ends with: ==> example-selftest PASS
./ci.sh example-check      # sdk job only: needs the pinned dpm, the Daml SDK, a JDK and JAVA_TOOL_OPTIONS
```

If the Daml of the example changes, run `dpm build`, `dpm test` and `cdx test` as the README says, and keep the README oracle table, the design note and the id lists in `ci.sh` in the same commit.

## 11. MCP security check (`./ci.sh mcp-check` and `./ci.sh mcp-check-selftest`)

`mcp-check` builds `cdx` and then runs the security checks of the read-only MCP server `cdx mcp` as one named step:

- in `./cmd/cdx`: the process-level security suite (`TestSec*`: golden transcripts, the injection corpus, the read-only tree hash and barrier, the PATH and bind-mount canaries, the socket descriptor check, the result and inbound caps, the environment secrets sweep and the standard output and standard error discipline), the process confinement tests (`TestMcpProcess*`) and the documentation reference test (`TestMcpDocs*`);
- in `./internal/mcpserver`: the source guards G1 to G5 and the pinned `mcpfs` exports;
- in `./internal/confine`: the kernel confinement tests.

`TestMcpProcessConfined` in `cmd/cdx` is selected: it compares the server's `Seccomp_filters` count with the test process's own baseline plus 1, so it passes inside a container whose runtime installed a seccomp filter of its own.

One test is left out on purpose, and it is counted as "not selected", not as skipped:

- `TestKernelSoak` in `internal/confine`, an opt-in soak that runs only when `CDX_CONFINE_SOAK_SECONDS` is set, so it would be skipped on every run.

**SKIPPED rules.** The step reads `go test -json`. A selected test that skips is printed as `mcp-check: SKIPPED <suite>.<test>: <reason>` and counted. The last line is `mcp-check PASS (...)` only when nothing failed and nothing was skipped. When nothing failed but at least one test was skipped, the last line is `mcp-check SKIPPED: N skipped ...`, the step exits 0, and that is not a pass. Any failure exits 1. A suite that runs no selected test, or whose `go test` fails without a named failing test (build error, panic, timeout), counts as a failure. A passing security run needs 0 skipped on linux/amd64.

**Where it runs.** Both steps are on the `all-go` line of `ci.sh`, so they run wherever `./ci.sh all-go` runs, including the quickstart-verify workflow, which runs `./ci.sh all-go` literally in a bare ubuntu:24.04 container. The `go` job of `ci.yml` lists its steps one by one and does not call `all-go`. They need Go and python3, are offline (`GOPROXY=off`, `-mod=readonly`), and need no dpm, Java, Docker or sandbox.

**Selftest.** `mcp-check-selftest` proves the step can fail and that it reports SKIPPED rather than PASS:

- the `all-go` line runs both steps, and a copy without `mcp-check` is detected;
- the result classifier on hand-written `go test -json`: a real skip, a test left out by `-skip`, a failing test, a build failure and a suite with no tests;
- three planted faults, each set through `CDX_MCP_CHECK_PLANT` (used only by the selftest): a planted marker file (the planted server writes the marker of the `dpm` PATH canary; caught by `TestSecPathCanaries`), a planted stray standard output line (caught by `TestSecGoldenTranscripts`) and a planted write in the workspace (caught by `TestSecReadOnlyTreeHash`). Each must turn `mcp-check` red through that test;
- namespaces unavailable, with a fake `unshare` that always fails first on PATH: the namespace checks are printed as SKIPPED, the result line is SKIPPED and not PASS, and the exit code is 0;
- an unknown `CDX_MCP_CHECK_PLANT` value is refused.

```sh illustrative
./ci.sh mcp-check            # ends with: ==> mcp-check PASS (...) or ==> mcp-check SKIPPED: N skipped ...
./ci.sh mcp-check-selftest   # ends with: ==> mcp-check-selftest PASS
```
