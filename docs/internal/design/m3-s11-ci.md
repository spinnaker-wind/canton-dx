# M3 slice S11-ci: run the vault-starter-privacy example in CI

**Who this is for / You will need.** A maintainer or reviewer of the `example-check` step of `ci.sh`. You need
[the example's README](../../../examples/vault-starter-privacy/README.md), [the S11 design note](m3-s11-vault-starter-privacy.md)
and [ci-process-hardening.md](../../ci-process-hardening.md), section 10. Reading this page does not contact a network.

**Status: design note, written spec-first.** Every expected outcome below comes from the S11 design note (section 3, rows
V1 to D3), which was itself written from SPEC section 5 before any run. Nothing on this page is an observed result: the first
live run is the `sdk` job of the pull request that adds this step. **This slice changes `ci.sh` and `.github/workflows/ci.yml`
and is flagged as a protected-path slice.** It changes no schema, no `go.mod` or `go.sum`, no `tooling/`, no `internal/safeio`
and no Go code outside one test file.

## 1. Scope

- **Does:**
  - Adds the `./ci.sh example-check` step to the existing `sdk` job (no new job, no new permission, no new network access, no
    token, no new tool). It runs the S11 example on a temporary copy: `dpm build`, `dpm test`, `cdx test` of the main scenario
    and of the divulged nested-node scenario, the mutation twin, and the divulgence twin.
  - Adds `./ci.sh example-selftest` to the `go` job and to `all-go`. It proves the harness with a stub `dpm` and a stub `cdx test`,
    on the real example files, with a planted failure for every check.
  - Adds one Go test (`TestCIAssertionIDsMatchScenarios` in `examples/vault-starter-privacy/example_test.go`) that rebuilds the
    required assertion ids from the three scenario files and compares them with the lists in `ci.sh`.
- **Does not:**
  - Promote the divulged nested-node case to `corpus/` or record any golden. A golden must come from a reviewed live run, and
    `corpus/` cases are listed in `ci.sh` and recorded by hand; both belong to a later slice after this step has run green
    (decision D5 below).
  - Change the Daml, the scenarios, the mutation recipe or `mutate.sh`.
  - Change any timeout of the `sdk` job (see section 4).

## 2. Decisions

| ID | Decision | Reason |
|---|---|---|
| CI-D1 | The step runs on a **copy** of the example in one fresh `mktemp -d` directory that an `EXIT` trap removes, and its removal is checked (the `scaffold_with_workdir` helper of `scaffold-check`). | `dpm build` writes `.daml/` and `cdx test` writes `.cdx/` into the project directory; the checkout must stay clean. |
| CI-D2 | Assertions are checked **by stable id** from the `--report` file (`cdx.report.v1`, `assertions[]`), by one Python 3 standard-library program (`python3 -I -B -c`, the way `dry-run-check` does). No `jq`, no new tool. | M3 plan row S11: "assertions by id". An exit code alone cannot say **which** assertion failed. |
| CI-D3 | For a run that must pass, **every** assertion of the report must be `pass` and every listed id must be present. A step's own `<step>.fails` assertions are not listed (they exist in real reports), but they must pass too. | Listing only some ids would let an unlisted inconclusive assertion hide behind exit 0; `cdx test` gives exit 6 then, and the check also refuses it. |
| CI-D4 | For a run that must fail, **exactly one** assertion may be not-pass, it must have outcome `fail` (an `inconclusive` is not a failure) and the reason `OBSERVED-PRESENT`, and the other listed ids must pass. The exit code must be **exactly 1**. | The plan: "exit exactly 1 naming invariant 2". Exit 2 is a build error (a mutant that does not compile proves nothing, S11 oracle row M3); exit 0 would mean the check cannot fail. |
| CI-D5 | The divulgence case stays inside the example. The step checks its four ids and that the divulged nested-node assertion carries the evidence `derived: witness` and `observed: present`. Promotion to `corpus/` with a recorded golden is deferred. | A golden recorded from an unreviewed first run would make the run its own oracle. The evidence check is the spec value (S11 row D1), written before any run. |
| CI-D6 | The required id lists live in `ci.sh` (`EXAMPLE_MAIN_IDS`, `EXAMPLE_DIV_IDS`, `EXAMPLE_TWIN_IDS`, between `# BEGIN example-ids <name>` and `# END example-ids <name>` markers) and a Go test in the example directory rebuilds them from the scenarios with the strict loader. | The lists are the oracle; if a scenario changes and the list does not, `all-go` fails in the `go` job instead of the `sdk` job failing 40 minutes later. |
| CI-D7 | The step has its own `timeout-minutes: 15` and sits **right after the sandbox smoke step** of the `sdk` job, before the corpus steps (fail fast: the first live run of an unbuilt Daml example should say so in about 10 minutes, not after the 22-minute corpus step). The job limit (80 minutes) is unchanged. | See section 4. |
| CI-D9 | On any run of `cdx test` the step prints a diagnostic dump of the report (step statuses and every non-pass assertion with its reason, cut at 700 characters, at most 40). It is never a verdict. | `cdx test` prints only a step count; the first CI run failed with "exited 6" and no reason. |
| CI-D10 | When a `cdx test` run of example-check or corpus-golden ends with a status the step did not expect, `ci.sh` prints the end of the sandbox's own log: the last 200 lines, then every ERROR, exception, `Caused by`, `LEDGER_API_INTERNAL_ERROR` and stack-frame line with 3 lines of context (at most 120 lines). cdx deletes that log when it stops, so `slog_run` points `TMPDIR` of the run at a private directory and copies the newest `cdx-sandbox-*/sandbox.log` every 0.2 s. All of it passes through `slog_redact` (control characters removed, leading `::` neutralized, Bearer/JWT/GitHub-token/`token=`/password values and any 40+ character base64-like run replaced; a 64-hex package id is kept). It never changes an exit status. | The round-1 failure said only `HTTP 500 ... LEDGER_API_INTERNAL_ERROR`; the cause is in the sandbox log. `example-selftest` covers the capture, the redaction rules (each with a planted secret), an expected status printing nothing, a missing log, and the harness end to end. |
| CI-D8 | `DPM_AUTO_INSTALL` is forced to `false`, `JAVA_TOOL_OPTIONS` is only read and must carry `-XX:-UseBASE64Intrinsics`, and the pinned `dpm` is used through `CDX_DPM`. | The same rules as `scaffold-check` and `dry-run-check` (M3 plan I-3, J4S flag). |

## 3. Expected-result oracle (spec-first)

"Exit" is the exit code of `cdx test`. Row ids V1 to D3 are those of [the S11 design note](m3-s11-vault-starter-privacy.md), section 3.

| Row | Run | Required result | What the step checks |
|---|---|---|---|
| E1 | `dpm build` in the copy | exit 0 | the Daml compiles on the pinned SDK |
| E2 | `dpm test` in the copy | exit 0 and at least one passed test | the Daml Script tests (`privacyScript`, `divulgenceScript`) pass |
| E3 | `cdx test scenarios/main.scenario.yaml` | exit 0; rows V1 to V4, I1, I2 pass | all assertions pass; the twelve ids of `EXAMPLE_MAIN_IDS` are present |
| E4 | `cdx test scenarios/divulgence.scenario.yaml` | exit 0; rows D1 and D2 pass | all assertions pass; the four ids of `EXAMPLE_DIV_IDS` are present; the witness id has `derived: witness`, `observed: present` |
| E5 | `mutate.sh` copy, `cdx test scenarios/main.scenario.yaml` | exit **exactly 1**; rows M1 and M2 | exactly one assertion fails: `invariants[1].never`, reason `OBSERVED-PRESENT`; `invariants[0].never` passes |
| E6 | `cdx test scenarios/divulgence-never-twin.scenario.yaml` | exit **exactly 1**; row D3 | exactly one assertion fails: `invariants[0].never`, reason `OBSERVED-PRESENT` |
| E7 | `orphan-check` after E3 to E6 | no new `dpm`, `canton` or `java` process | no leftover process |
| E8 | planted faults in copies of the real reports | each refused | a missing id, an inconclusive assertion, a failing assertion, a mutant report with its failure turned into a pass, and a failing divulgence assertion are each refused by the assertion program |

## 4. Runtime and the sdk job timeout (independent security review INFO-4)

On the push run of #330 the `sdk` job took 45.2 of its 80 minutes. The corpus `cdx test --golden` step alone took 23.4 of its
30 minutes. This slice does **not** touch that step, and S10 (a prepare per step) will make it slower, which is S10's to
account for. The new step adds one explicit `dpm build`, the build that each of the four `cdx test` runs does itself, and four sandbox boots; by comparison `dry-run-check` (five boots, three builds) took 4.7 minutes. The estimate is therefore about 4 to 6 minutes, **unmeasured until the first CI run**, and the 15-minute step timeout
bounds it. The `sdk` job then needs about 50 of 80 minutes. If S10 pushes the corpus step towards its 30-minute limit, the
fix belongs to that step, not to this one.

## 5. What this slice does not prove

- **The Daml has never been built.** The box that wrote S11 had no `dpm` or JDK, and neither has the box that wrote this slice.
  If the first `sdk` run fails at E1 or E2 the fix is in the Daml (a follow-up commit on the S11 files, not a change to the check).
- **The expected ids, the `OBSERVED-PRESENT` reason and the `witness` evidence key and value** are taken from the evaluator's source and
  from the corpus goldens (`c05`, `c11`), not from a run of this example. If a real report spells one differently, the step fails with a
  message that names the id; it never passes silently.
- **The `dpm test` "passed" pattern** (`[1-9][0-9]* (test )?passed`) is the one `scaffold-check` and `corpus-test` already use on this
  runner; it is not checked against the two Daml Script names.
- `example-selftest` cannot exercise the orphan check, because the stub run starts no process (the same limit as `dry-run-selftest`);
  the orphan check is exercised only live.
- Shellcheck is not installed on the box that wrote this slice; `example-selftest` runs it on the new block when it exists (the hosted runner has it).

## Encoding desk check (round 2, 2026-12-14)

Question: is the HTTP 500 on `create-market` caused by how `cdx test` encodes the bare YAML integers (`rateBps: 500`) or the list of parties (`funders: [$Funder]`)?

- **Spec.** The Daml-LF JSON value specification (docs.daml.com, `json-api/lf-value-specification`), section Int64, Input: "Int64 ... can be represented as JSON numbers and as strings", numbers without a fractional part inside the int64 range. `42` and `"+42"` are both valid input; only the *output* may be strings (`encodeInt64AsString`). Party is a string, List is a JSON array. Both are what we send.
- **Our encoder.** `internal/runner/runner.go` `substValue` passes numbers through unchanged and `encodeCreate` marshals `createArguments` with `encoding/json`. The scenario loader (`internal/scenario/yaml.go`) yields `int64` for a plain base-10 integer, which marshals as `500`, and a party list as `["Funder::..."]`. A decimal is refused unless quoted (Numeric is a string, as the format doc says).
- **Corpus.** No corpus scenario sends an integer argument, so the live path for Int64 had no evidence before S11.
- **Desk-check verdict (before the log).** The Daml-LF JSON specification says a number is valid Int64 input, so the desk check found no mismatch.
- **Live result (run 49280961480, sandbox log, CI-D10).** The desk check was wrong for this server. The Canton JSON Ledger API v2 of SDK 3.7.4 decodes arguments with the transcode `JsonCodec`, which accepts a Daml Int (Int64) only as a JSON **string**: `LEDGER_API_INTERNAL_ERROR ... ujson.Value$InvalidData: Expected ujson.Str (data: 7500)` at `JsonCodec.scala:189`, raised from `/v2/interactive-submission/prepare` (and again from `/v2/commands/submit-and-wait-for-transaction`). The 500 (instead of a 400) is that server's own mapping of the decoding error.
- **Fix, in the encoder, not in the scenarios.** `substValue` in `internal/runner/runner.go` now turns every integer (`int64` from the loader, `int` in tests) into a decimal string. No Daml value type is a bare JSON number in this API (Numeric is already a string and the loader requires it quoted), so the conversion cannot break a valid argument. Tests: the table in `TestSubstValueAndToken` and `TestEncodeCreateSendsIntegersAsStrings` (the exact command JSON of the Market create). The scenarios, the README and the format doc keep writing integers as `7500`.
- **Corpus.** No corpus scenario has an integer argument, so no golden changes.
