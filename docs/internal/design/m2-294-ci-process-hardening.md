# Design note: issue #294, Week-1 CI and process hardening (M2)

**Who this is for / You will need.** Reviewers of the M2 slice for issue #294, and anyone who runs the CI helper scripts it adds. Reading this page does not contact a network. Running the scripts needs only `python3` (standard library) and `bash`; nothing new is installed.

- Status: Accepted for M2 (implemented in the same pull request as this note)
- Date: 2026-12-12
- Tags: ci, process, reap-check, govulncheck, handoff, credential-preflight, issue-294, M2
- Criterion: M2 council mitigations (SYNTHESIS rows "PID-1 zombies", "Actions spending limit", "Nightly govulncheck", "Missed overnight wakes", "Push credential missing Actions scope")

## What this slice does

Five items, each automation or hygiene. **No new gate**: the exact-SHA reviewer CLEAR, the four required check names (`dco`, `depcheck`, `go`, `sdk`) and the rulesets are unchanged, and no existing CI step is weakened or removed.

| # | Item | What ships | Where |
|---|---|---|---|
| 1 | Container `--init` and an unreaped-child check | `options: --init` on the bare-container job; `reap_run` wrapper around every `cdx test` in `corpus-golden` and `scenario1-golden-twice`; `reap-selftest` with planted failures | `.github/workflows/quickstart-verify.yml`, `ci.sh`, `.github/workflows/ci.yml` |
| 2 | `runner_id 0` billing hint | one fixed hint sentence plus a classifier for jobs that never got a runner | `tooling/ci_triage.py` (+ test); the same hint is printed in the handoff comment |
| 3 | govulncheck staleness | a staleness check on the last COMPLETED scan of main (warn above 26 h, stale above 36 h); diagnosis of the 4-second failure; push-to-main scan confirmed | `tooling/vuln_staleness.py` (+ test); see "Item 3" |
| 4 | Event-driven handoff keyed by SHA | a `workflow_run` workflow that posts one idempotent marker comment per run and attempt, plus a reconcile mode | `.github/workflows/ci-handoff.yml`, `tooling/ci_handoff.py` (+ test) |
| 5 | Credential scope and expiry preflight | probes for Actions read and write, days to expiry, and a name-only list of unexpected `CDX_GH*` variables | `tooling/cred_preflight.py` (+ test) |

Out of scope (decided, not reopened): rotating the credential (the owner's action); the box-side land and CI-check scripts that live outside this repository (they should call `tooling/ci_triage.py` and `tooling/cred_preflight.py`; see "Follow-ups"); any change to `go.mod`, `internal/`, schemas or corpus goldens.

## Item 1: why `--init` alone is not enough

PRs #280 and #281 made the sandbox teardown assertions treat a zombie as "not alive" (`group_live_members`). In a bare `ubuntu:24.04` container PID 1 does not collect adopted children, so a killed grandchild stayed a zombie. That fix is right, but it also means a `cdx` that forgets to `wait()` for a child it started would pass every teardown assertion.

Two measures, one for each environment:

1. `options: --init` makes docker put tini at PID 1, so adopted orphans are reaped like on a normal host (and the zombie noise that run 48964654681 hit cannot recur).
2. `reap_run` runs each `cdx test` in its own session (so its process group id equals its pid) and fails when
   - a zombie whose parent is the `cdx` process is seen on **two consecutive samples** while `cdx` is still running (a child that has just exited and is about to be waited for is seen on one sample at most; this catches the leak even when an init reaper would remove the zombie after `cdx` exits), or
   - any zombie is still in the process group after `cdx` has exited (this catches the leak in a container with no init).
   A failure prints the pid and command name of each defunct process and dies with a message naming the label. Otherwise `reap_run` returns `cdx`'s own exit status unchanged, so the exit-code handling in `corpus-golden` and `scenario1-golden-twice` is untouched. If `setsid` did not give the command its own group, `reap_run` fails closed.

Limits, stated plainly: the check sees only children of the `cdx` process itself and zombies left in its group. A zombie that `dpm` leaves behind (the sandbox is its own process group, torn down by the existing S4 code) is deliberately not `cdx`'s and stays covered by the existing teardown assertions. The 0.1 s sample interval and the two-sample rule are a trade between false alarms and detection; both are in one place (`REAP_SAMPLE_SECS`).

## Item 3: diagnosis of the 4-second scheduled failure, and the push-to-main scan

- Run **48900185259** (schedule, 2026-12-11 23:43:18Z, head `c6393f46`): jobs `dco`, `go` and `sdk` each completed `failure` in 3 s with **`runner_id 0`, `runner_name ""` and zero steps**; `depcheck` was skipped (it only runs on pull requests). No job ever received a runner, so no workflow step executed. That is the same signature as the pull request #276 incident, which was an Actions spending-limit block, not a workflow or code fault. It cannot be fixed from this repository, so this slice adds the hint (item 2) rather than a code change.
- Run **48668895424** (schedule, 2026-12-10 23:05:08Z, head `20a57509`) is a different failure: a real runner, 11 steps, and the step `govulncheck (pinned module, sumdb hash checked)` failed, i.e. the scan completed and reported a finding. Pushes to main since then are green, so the finding was cleared by a later change.
- Scheduled success history: every night from 2026-11-26 to 2026-12-09, then the two failures above, and no run at all for the 2026-12-12 06:20Z slot. Wake times are far from the cron time (03:00Z to 23:43Z), which is why the alert looks at the last COMPLETED scan and not at the wake.
- **Push-to-main scan already exists.** `ci.yml` has `push: branches: [main]` and its `go` job ends with `./ci.sh vuln` (the pinned govulncheck). Every landed commit therefore scans main, and the nightly schedule stays as the backstop. No workflow change is needed for that half of the item; the oracle row S7 pins that a push run counts as a completed scan.

## Item 4: the handoff signal

`ci-handoff.yml` listens for `workflow_run` of `ci` (completed) and runs `tooling/ci_handoff.py event`; `workflow_dispatch` runs `reconcile`. The comment's first line is the marker `<!-- cdx-ci-handoff:v1 sha=<40 hex> run=<id> attempt=<n> -->`. The script is the whole trust boundary: it accepts only a completed run from this repository with a 40-hex lowercase SHA and integer ids; it copies only a fixed conclusion vocabulary and sanitized job names into the comment (never a branch name, title or commit message); it counts only comments by `github-actions[bot]` when deciding "already posted", so a pasted marker cannot suppress the signal. It never checks out or runs pull request code. **A `workflow_run` workflow fires only from the default branch, so it cannot run before this pull request lands; the unit tests with a fake API are the pre-merge evidence, and the first live evidence is the next pull request after the land.** That limit is also why the reconcile mode exists: it can be run by hand (`workflow_dispatch`) the moment the file is on main.

## Item 5: credential preflight

The read probe is `GET /repos/{repo}/actions/runs?per_page=1`. The write probe is `POST /repos/{repo}/actions/runs/0/cancel`: run id 0 never exists, so a credential that may write Actions gets 404 and nothing changes; 403 means the scope is missing; 401 means the credential is dead. Expiry comes from the `github-authentication-token-expiration` response header. Thresholds: FAIL under 3 days, WARN under 7 days, WARN when the header is absent (expiry cannot be proven). Nothing derived from the token is ever printed. Dead-variable detection lists names only. The tool has not been run against the live API in this slice (tests use a fake transport); the first live run is the operator's, before the next land.

## Oracle table (written before the code, from the council synthesis and the issue text)

"Twin" marks a row that is a planted failure: the check must fail or flag, and the test fails if the check is a no-op.

| # | Input | Expected result | Test |
|---|---|---|---|
| R1 | command waits for its child, exits 0 | `reap_run` returns 0 | `ci.sh reap-selftest` |
| R2 | command exits 7, no children | returns 7 (status passes through) | `ci.sh reap-selftest` |
| R3 (twin) | child exits at 0.1 s, parent never waits, runs 1.5 s | die, "did not wait for a child" | `ci.sh reap-selftest` |
| R4 (twin) | zombie left in the group after exit (group scan stubbed) | die | `ci.sh reap-selftest` |
| R5 | real planted zombie, scanners called directly | both scanners print its pid | `ci.sh reap-selftest` |
| R6 (twin) | `quickstart-verify.yml` without `options: --init` | the init check returns false; the real file returns true | `ci.sh reap-selftest` |
| T1 (twin) | job: failure, runner_id 0, steps [] (shape of run 48900185259) | infra-suspect | `ci_triage_test.py` |
| T2 | job: failure, real runner, steps present (shape of run 48668895424); or runner_id 0 with steps; or runner_id `false` | ok | `ci_triage_test.py` |
| T3 (twin) | job queued 12 min | infra-suspect | `ci_triage_test.py` |
| T4 | job queued 2 min; or exactly 10 min | ok (limit is strictly greater) | `ci_triage_test.py` |
| T5 | skipped job, runner_id null | ok | `ci_triage_test.py` |
| T6 to T9 | success; mixed run (exit 3 plus the exact hint); healthy run (exit 0, no hint); malformed input (exit 2) | as stated | `ci_triage_test.py` |
| S1 | last success finished 10 h ago | exit 0 | `vuln_staleness_test.py` |
| S2 | 30 h | exit 10 (warn) | `vuln_staleness_test.py` |
| S3 (twin) | 40 h | exit 11 (stale) | `vuln_staleness_test.py` |
| S4 (twin) | no runs | exit 11 | `vuln_staleness_test.py` |
| S5 | exactly 26 h; exactly 36 h | 0; 10 (strictly greater) | `vuln_staleness_test.py` |
| S6 (twin) | only failed, pull_request, in-progress, other-branch and cancelled runs | exit 11 | `vuln_staleness_test.py` |
| S7 | an older success, a newer push success, a newer failure | newest success wins; failure reported on its own line | `vuln_staleness_test.py` |
| S8 | created 40 h ago, finished 5 h ago | exit 0 (finish time, not the wake) | `vuln_staleness_test.py` |
| S9 | bad `--now`, bad JSON, warn above stale | exit 2 | `vuln_staleness_test.py` |
| H1 | valid completed run with one PR | one comment on that PR, marker first line, 4 job rows | `ci_handoff_test.py` |
| H2 (twin) | same marker already posted by the bot | no write | `ci_handoff_test.py` |
| H2b | same run, new attempt | posts | `ci_handoff_test.py` |
| H3 (twin) | marker pasted by a person | still posts | `ci_handoff_test.py` |
| H4 (twin) | head_sha uppercase, 39 chars, trailing newline, not a string | exit 2, zero writes | `ci_handoff_test.py` |
| H5 (twin) | run from another repository | exit 2, zero writes | `ci_handoff_test.py` |
| H6, H7 | run with no PR; run not completed | no write; exit 2 | `ci_handoff_test.py` |
| H8 | required job failed with runner_id 0 | "all success: no" and the HINT line | `ci_handoff_test.py` |
| H9 (twin) | job name, conclusion, branch and title carrying markup and mentions | none of it appears in the comment | `ci_handoff_test.py` |
| H10 to H12 | reconcile: missing signal posts; present signal does not; foreign head or other SHA skipped | as stated | `ci_handoff_test.py` |
| P1 | read 200, write 404, expiry 19 days | exit 0 | `cred_preflight_test.py` |
| P2 (twin) | expiry in 2 days | exit 11 | `cred_preflight_test.py` |
| P3 | expiry in 5 days | exit 10 | `cred_preflight_test.py` |
| P4 | no expiry header | exit 10 | `cred_preflight_test.py` |
| P5 (twin) | write probe 403 | exit 11 | `cred_preflight_test.py` |
| P6 (twin) | 401 on both probes; read 403 | exit 11 | `cred_preflight_test.py` |
| P7 | extra `CDX_GH*` variables with `--expect` | exit 10, names printed, values never | `cred_preflight_test.py` |
| P8 | token variable unset | exit 2, nothing probed, nothing printed | `cred_preflight_test.py` |
| P9 | any outcome | the token value never appears in the output | `cred_preflight_test.py` |

## Follow-ups (not in this pull request)

1. The box-side CI-check and land preflight scripts (outside this repository) should call `tooling/ci_triage.py` and `tooling/cred_preflight.py` and print the hint; that change belongs to those tools' owner.
2. After the land, run `workflow_dispatch` on `ci-handoff` once to see the reconcile mode post its first live signal, and run `tooling/cred_preflight.py` with the operator's credential.
3. The owner rotates the push credential (Actions: read and write) and removes dead credential variables; `--expect` lists the leftovers by name.
