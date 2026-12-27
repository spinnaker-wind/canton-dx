#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# tooling/quickstart-run.sh: prove docs/quickstart.md AS WRITTEN, from a clean
# checkout, on a machine that has none of the pinned tools yet.
#
# Written 2026-12-11 against canton-dx main c6393f46. It has not been run
# on the box: the box must not run go, ci.sh, dpm or java
# (approval A3, builds and tests run in GitHub Actions only). It is meant to be
# run by .github/workflows/quickstart-verify.yml inside an ubuntu:24.04
# container, but it can also be read, linted and run with --list anywhere.
#
# REVIEW RULE FOR docs/quickstart.md. This script runs the doc's fenced `sh` blocks
# verbatim, so a change to a fence in docs/quickstart.md changes what runs in CI,
# although docs/ is not a protected path. Treat any change to a fence there like a
# change to this script: full review of the exact head commit. (The fail-closed
# block-set check below catches added, removed or renamed fences, not an edited
# command inside an existing fence.) docs/quickstart.md carries the same notice.
#
# WHAT THIS SCRIPT DOES, IN ORDER
#   0. Print the commit SHA and tree under test. If QS_EXPECT_SHA (40 hex) is set,
#      fail unless HEAD is exactly that commit. Fail unless the checkout is clean.
#   1. Extract the fenced code blocks of docs/quickstart.md (`sh` and `text`
#      fences only), keyed by the step number of the "## N. ..." or "### N. ..." heading they sit
#      under. FAIL CLOSED if the set of blocks is not exactly the set this script
#      knows (a doc change then needs a matching change here, on purpose).
#   2. Start from a BARE environment (`env -i`): no Go, no JDK, no dpm, no
#      JAVA_HOME, no DPM_REGISTRY, no GOTOOLCHAIN, no RUNNER_TEMP, no GITHUB_PATH,
#      and a fresh empty HOME. Assert that go, java and dpm are really absent.
#      That is how a missing `export` in the doc makes this script fail.
#   3. Run the doc's `sh` blocks for steps 2 to 7, VERBATIM and in document order,
#      each in its own bash process that inherits only the EXPORTED variables and
#      the working directory left by the previous block (that is what a reader
#      gets by pasting the blocks into one terminal, and the doc says to export
#      everything it needs). After a block, check only the outputs the doc itself
#      states (listed in section "WHAT IS CHECKED" below).
#   4. Run the four other corpus cases with the same command as the doc's c01
#      example (the doc says "The same command works for the other four cases").
#   4b. Run the doc's step 8 block (`cdx matrix` on C-01); its output must equal
#      the doc's text block, which must equal the committed matrix golden.
#   5. Run `./ci.sh corpus-golden` (every corpus run, twice each, byte-compared with
#      the golden, then an orphan check). This REUSES ci.sh and does not rewrite it.
#   6. Run `./ci.sh all-go` LITERALLY. The steps it runs are the ones listed on
#      the `all-go)` line of ci.sh (and in the header comment of ci.sh). They are
#      not repeated here, so this comment cannot go stale when a step is added
#      (M4 slice S8 added mcp-check and mcp-check-selftest).
#   Any failure stops the run at once with a non-zero exit (fail closed).
#
# STEP 1 OF THE DOC IS NOT RUN. Step 1 is `git clone https://github.com/spinnaker-wind/canton-dx.git`
# then `cd canton-dx`. The repository is public, so a bare `git clone` needs
# no credentials. The workflow replaces step 1 with actions/checkout (pinned by SHA,
# persist-credentials: false) at the requested commit, and this script starts in
# the root of that checkout, which is where `cd canton-dx` would have left a reader.
# The block is still extracted, and checked to contain `git clone`, so a rewritten
# step 1 is noticed.
#
# THE PINNED GO IS ALWAYS INSTALLED. Older doc text let a reader skip the Go
# install if a Go 1.27 was already present. This script never skips it: the bare
# environment has no Go, the doc's step 2 block runs `./ci.sh go-install`, and the
# result must print go1.27.5 (the value in tooling/versions.env GO_VERSION).
#
# WHAT IS CHECKED (every item is stated by docs/quickstart.md itself)
#   step 2  `go version` prints go1.27.5 (doc: "`go version` must print `go1.27.5`"),
#           and the `go` that runs is the one under $CDX_TOOLS_DIR/go/bin.
#   step 3  `sha256sum -c -` prints OK (doc: "must print `OK`");
#           `./ci.sh java-assert` ends with `JDK 21.0.13.1+2; UseBASE64Intrinsics=false`.
#   step 4  (before the block) probes of the DPM_REGISTRY behaviour the doc describes:
#           unset -> ci.sh uses the pinned registry and prints a notice;
#           a different value -> ci.sh stops with the "must be" message.
#           Then every `./ci.sh` command of the block must exit 0.
#   step 5  `java -version` shows 21.0.13.1; `dpm --version` shows `version: 1.1.3`.
#   step 6  `./cdx version` prints exactly the doc's "Expected output" text block.
#   step 7  c01 with --golden: exit code printed by `echo $?` is 0, and standard
#           error contains, as whole lines, the three lines of the doc's text block;
#           the --report block leaves a non-empty out/c01.json.
#           (Derived, not literal: the doc says the same command works for c02, c03,
#           c04 and c10, so those four are run the same way and must exit 0 and
#           print the "matches the golden file" line for their own golden path.)
# NOT CHECKED, because the doc gives only prose and no exact text: the --junit
# flag, the time per run ("about 30 seconds"), the exit-code table of step 8, and
# the rows of "If it does not work" other than DPM_REGISTRY.
#
# WHAT IS NOT PART OF THE QUICKSTART. Steps 5 and 6 above need `ss` and a C
# compiler (go test -race uses cgo). A bare ubuntu:24.04 container has neither
# (it does have `ps`, from procps). They are tools of ci.sh, not of the
# quickstart, so they are installed only after the quickstart blocks have run,
# and only when --install-harness-prereqs is passed (the workflow passes it).
# Do not hide a quickstart prerequisite in that list. The doc's prerequisites are
# git, curl, ca-certificates and python3 (python3 is used by ./ci.sh
# sdk-postcheck in doc step 4), plus tar, gzip and sha256sum, which the base
# image already has.
#
# USAGE
#   tooling/quickstart-run.sh [--list] [--timing-selftest] [--doc FILE] [--install-harness-prereqs]
#     --list                      extract and print the blocks and the plan; run nothing.
#                                 Works anywhere, with or without CI=true.
#     --timing-selftest           run only the timing failing twins (M5-X7); install nothing.
#                                 Works anywhere, with or without CI=true.
#     --doc FILE                  read FILE instead of docs/quickstart.md (testing)
#     --install-harness-prereqs   apt-get install the ci.sh tools listed above
#                                 (root and CI=true required; never use on a developer machine)
# REFUSES TO RUN OUTSIDE CI. Apart from --list and --timing-selftest, the script downloads and installs
#   toolchains (Go, a JDK, dpm, the Daml SDK), starts sandboxes and, with
#   --install-harness-prereqs, runs apt-get. Approval A3 says builds and tests run
#   in GitHub Actions only, never on the box or a developer machine. So unless the
#   environment variable CI is exactly the string `true` (GitHub Actions sets it
#   on every job), the script stops with a message BEFORE it changes anything.
#   The check sits right after the --list branch (section "CI gate" below).
# ENVIRONMENT
#   CI              must be exactly `true` for anything except --list (set by Actions)
#   (all of these are optional)
#   QS_EXPECT_SHA   40-hex commit that HEAD must equal
#   QS_KEEP_WORK    if non-empty, keep the scratch directory after the run
#   GIT_CONFIG_COUNT  if already set (the box sets it), the script ADDS one entry after
#                   the existing ones and leaves the others alone; see the block
#                   "git safe.directory" in the source below
#   GITHUB_STEP_SUMMARY  if set, a short markdown summary is appended to it
#
# Config rule: no secrets are read or written here, and no path is hard-coded;
# every path is derived from this script's location or from mktemp.

set -Eeuo pipefail

# ---------------------------------------------------------------------------
# Small helpers
# ---------------------------------------------------------------------------

# say: progress line on stderr, prefixed so it stands out between tool output.
say() { printf '\n##### quickstart-verify: %s\n' "$*" >&2; }

# fail: print why, then stop. The EXIT trap prints the final verdict.
fail() {
  printf '\nQUICKSTART-VERIFY FAIL: %s\n' "$*" >&2
  # Injection selftest dry run only (see qs_signal_test_dry): keep going, so every phase is
  # reached without running the doc's installs. Never active in a normal run.
  if qs_signal_test_dry; then QS_DRY_FAILED=1; return 0; fi
  exit 1
}
QS_DRY_FAILED=0

# qs_signal_test_dry: true only inside the injection selftest's dry run, which needs
# QS_SIGNAL_TEST_DRY=1, a phase in QS_SIGNAL_TEST_HOLD, and a GitHub-hosted runner
# (GITHUB_ACTIONS=true, RUNNER_ENVIRONMENT=github-hosted). In that mode fail() records the
# failure and returns, and run_block / run_in_state do not run the doc blocks or ci.sh.
# A normal run never sets these variables, and outside a hosted runner they are ignored.
qs_signal_test_dry() {
  [[ "${QS_SIGNAL_TEST_DRY:-}" == "1" && -n "${QS_SIGNAL_TEST_HOLD:-}" ]] && qs_signal_test_hosted
}

# Hold-sleep bookkeeping (Refs: Fix5-qsv-orphans; independent security review post-land #401 MEDIUM-1).
# QS_HOLD_PID: pid of the background hold sleep that qs_phase started and that is still running,
#   or empty when no hold sleep is running. Only this exact pid is ever signalled.
# QS_HOLD_START: kernel start time of that pid (field 22 of /proc/PID/stat), recorded right after
#   it was started, so a pid that the kernel reused later is never mistaken for the hold sleep.
QS_HOLD_PID=""
QS_HOLD_START=""

# qs_proc_start PID: print the kernel start time of PID, or nothing if PID is gone.
qs_proc_start() {
  local stat rest
  local -a f=()
  stat="$(cat "/proc/$1/stat" 2>/dev/null)" || return 0
  [[ -n "$stat" ]] || return 0
  rest="${stat##*) }"
  read -r -a f <<< "$rest"
  printf '%s' "${f[19]:-}"
}

# qs_stop_hold: stop and reap the hold sleep recorded in QS_HOLD_PID, if it is still running.
# Called when a hold ends normally is not needed (wait already reaped it), but it is called on
# every signal (on_signal) and at the start of the EXIT trap (on_exit), so a quickstart-run.sh
# that is stopped by SIGTERM/SIGINT, or that exits for any other reason, never leaves its hold
# sleep behind as an orphan of pid 1. Before this, each signalled injection run of
# ./ci.sh quickstart-signal-selftest left one "sleep 600" alive for up to 600 s, and those sleeps
# kept the ci-all-go log pipes (the process-substitution tees) open, so the quickstart-verify
# leak check found 16 orphaned sleeps and 2 orphaned tees.
# Safety: it signals only QS_HOLD_PID, only when that pid is numeric and > 1, is still a direct
# child of this shell, has the recorded start time, and is named "sleep" or "bash" (the
# background subshell before its exec). It never signals a process group, and never 0, 1 or -1.
qs_stop_hold() {
  local pid="${QS_HOLD_PID:-}" ppid comm
  QS_HOLD_PID=""
  [[ "$pid" =~ ^[0-9]+$ && "$pid" -gt 1 ]] || return 0
  ppid="$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d '[:space:]')" || ppid=""
  [[ "$ppid" == "$$" ]] || return 0
  [[ -n "${QS_HOLD_START:-}" && "$(qs_proc_start "$pid")" == "$QS_HOLD_START" ]] || return 0
  comm="$(cat "/proc/$pid/comm" 2>/dev/null)" || comm=""
  [[ "$comm" == "sleep" || "$comm" == "bash" ]] || return 0
  kill -TERM -- "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  return 0
}
qs_signal_test_hosted() {
  [[ "${GITHUB_ACTIONS:-}" == "true" && "${RUNNER_ENVIRONMENT:-}" == "github-hosted" ]]
}
# on_exit: prints one last verdict line and removes the scratch directory.
on_exit() {
  local rc=$?
  IN_EXIT_TRAP=1   # read by on_signal: a signal here cannot reach the EXIT trap again
  qs_stop_hold     # a hold sleep left by an earlier phase must not outlive this script (Refs: Fix5-qsv-orphans)
  qs_phase cleanup
  if [[ -n "${KILLED_BY:-}" ]]; then
    printf '\nQUICKSTART-VERIFY RESULT: KILLED/%s rc=%s (sha %s)\n' "$KILLED_BY" "$rc" "${SHA:-unknown}" >&2
  elif [[ "${QS_DRY_FAILED:-0}" -eq 1 && "${QS_MCP_FIXTURE_USED:-0}" -eq 0 && -z "${KILLED_BY:-}" ]]; then
    printf '\nQUICKSTART-VERIFY RESULT: FAIL (injection selftest dry run, rc=%s) -> exit 1 (sha %s)\n' "$rc" "${SHA:-unknown}" >&2
    QS_EXIT_OVERRIDE=1   # a dry run that hit fail() must not exit 0 (Refs: CI-RUNNER-KILLS)
  elif [[ "${SIGNAL_SELFTEST_MISSING:-0}" -eq 1 ]]; then
    printf '\nQUICKSTART-VERIFY RESULT: INCOMPLETE rc=%s (quickstart-signal-selftest did not run and pass on a GitHub-hosted runner) (sha %s)\n' "$rc" "${SHA:-unknown}" >&2
  elif [[ "${MCP_CHECK_SKIPPED:-0}" -eq 1 ]]; then
    printf '\nQUICKSTART-VERIFY RESULT: INCOMPLETE rc=%s (./ci.sh all-go reported mcp-check SKIPPED; a skip is not a pass) (sha %s)\n' "$rc" "${SHA:-unknown}" >&2
  elif [[ "$rc" -eq 0 && "${ALL_PASS_REACHED:-0}" -eq 1 ]]; then
    if [[ -n "${MCP_NA_NAMES:-}" ]]; then
      printf '\nQUICKSTART-VERIFY RESULT: PASS (sha %s) N/A: %s\n' "${SHA:-unknown}" "$MCP_NA_NAMES" >&2
    else
      printf '\nQUICKSTART-VERIFY RESULT: PASS (sha %s)\n' "${SHA:-unknown}" >&2
    fi
  elif [[ "$rc" -eq 0 ]]; then
    # The ALL PASS line was not reached, so the run did not finish: INCOMPLETE, and the exit
    # status must be nonzero too (exit 1), not 0 (Refs: CI-RUNNER-KILLS).
    printf '\nQUICKSTART-VERIFY RESULT: INCOMPLETE rc=0 -> exit 1 (the ALL PASS line was not reached) (sha %s)\n' "${SHA:-unknown}" >&2
    if [[ -n "${WORK:-}" && -z "${QS_KEEP_WORK:-}" ]]; then rm -rf -- "$WORK"; fi
    exit 1
  else
    printf '\nQUICKSTART-VERIFY RESULT: FAIL rc=%s (sha %s)\n' "$rc" "${SHA:-unknown}" >&2
  fi
  if [[ -n "${WORK:-}" && -z "${QS_KEEP_WORK:-}" ]]; then rm -rf -- "$WORK"; fi
  if [[ "${QS_EXIT_OVERRIDE:-0}" -eq 1 ]]; then exit 1; fi
}
trap on_exit EXIT
ALL_PASS_REACHED=0   # set to 1 right after the "ALL PASS" line; PASS needs it (Refs: CI-RUNNER-KILLS)
MCP_CHECK_SKIPPED=0  # set to 1 when ./ci.sh all-go printed "==> mcp-check SKIPPED"; then no PASS (Refs: CI-RUNNER-KILLS)

# Refs: CI-RUNNER-KILLS. When bash receives SIGTERM (exit 143) or SIGINT (exit 130) and has no trap
# for it, it still runs the EXIT trap, and inside that trap $? is 0, not 143. So a run stopped by a
# signal printed "QUICKSTART-VERIFY RESULT: PASS" although it had stopped mid-way and never printed
# "ALL PASS" (for example runs 49464111470, 49691601241, 49699884554, 49701052521 and 49703541280).
# Catch TERM and INT, remember the signal, dump the process list (to help find the sender), and
# exit with 128 + signal number. on_exit then reports KILLED instead of PASS.
KILLED_BY=""
IN_EXIT_TRAP=0   # set to 1 when on_exit starts (the cleanup phase runs inside it)
on_signal() {
  local name="$1" num="$2"
  KILLED_BY="$name"
  # A TERM or INT during the cleanup phase arrives while the EXIT trap runs. Exiting from
  # inside the EXIT trap does not run it a second time, so on_exit would never print the
  # verdict. Print the KILLED verdict here instead (Refs: CI-RUNNER-KILLS, independent security review #384 HIGH 3).
  if [[ "${IN_EXIT_TRAP:-0}" -eq 1 ]]; then
    printf '\nQUICKSTART-VERIFY RESULT: KILLED/%s rc=%s (during cleanup, inside the EXIT trap) (sha %s)\n' "$name" "$((128 + num))" "${SHA:-unknown}" >&2
  fi
  # Stop the qs_phase hold sleep first (Refs: Fix5-qsv-orphans). When this runs inside the EXIT
  # trap (a signal during the cleanup hold) the EXIT trap does not run again, so this is the
  # only chance to stop and reap that sleep before the shell exits.
  qs_stop_hold
  printf '\nQUICKSTART-VERIFY: received SIG%s; process listing follows (pid ppid pgid stat etime comm; no command-line arguments)\n' "$name" >&2
  if command -v ps >/dev/null 2>&1; then
    ps -eo pid,ppid,pgid,stat,etime,comm >&2 || printf 'QUICKSTART-VERIFY: ps failed\n' >&2
  else
    printf 'QUICKSTART-VERIFY: ps is not installed; no process listing\n' >&2
  fi
  exit "$((128 + num))"
}
trap 'on_signal TERM 15' TERM
trap 'on_signal INT 2' INT

# Phases whose final verdict must be truthful (Refs: CI-RUNNER-KILLS; list from the independent security reviewer's
# outage-logging assessment, item 3.5: "each phase" = before step 1, during each numbered
# step 1-8, during the corpus and matrix runs, during all-go, after "ALL PASS" but before
# exit, and during cleanup). A SIGTERM or SIGINT in any of these phases must end the run
# with a verdict other than PASS and a nonzero exit (143 for TERM, 130 for INT):
#   before-step-1       argument parsing, doc extraction and the checks before step 1
#   step-1              step 1 (git clone), replaced by the checkout
#   step-2 .. step-8    the doc's numbered steps 2 to 8 (step 7 includes the c01 runs)
#   corpus              the other four corpus cases, and ./ci.sh corpus-golden
#   matrix              step 8, cdx matrix on C-01 (also covered by step-8)
#   all-go              ./ci.sh all-go
#   after-all-pass      after the "ALL PASS" line, before the script exits
#   cleanup             inside the EXIT trap (on_exit), before the verdict is printed
# Also not a truthful PASS (independent security review INFO note): ./ci.sh all-go runs mcp-check, which exits 0
# when it prints "==> mcp-check SKIPPED: N skipped ..." (tests skipped, nothing failed). A skip
# is not a pass, so when all-go's output holds that line this script does not print "ALL PASS"
# and ends with "QUICKSTART-VERIFY RESULT: INCOMPLETE ... mcp-check SKIPPED" and exit 1.
# ./ci.sh quickstart-signal-selftest injects the signals at each of these phases, but only
# on a GitHub-hosted runner (never on a shared machine).
#
# qs_phase NAME: record the phase. Only when the injection selftest sets QS_SIGNAL_TEST_HOLD
# to NAME (and only on a GitHub-hosted runner) it prints QUICKSTART-PHASE NAME and waits, so
# the selftest can send the signal to this script's own pid while it is in that phase.
# Otherwise it does nothing. The wait is a background sleep plus wait, so a trapped signal
# is handled at once instead of after the sleep. The hold sleep is detached from every
# inherited file descriptor above 2 and is stopped by qs_stop_hold on a signal or exit
# (Refs: Fix5-qsv-orphans).
QS_PHASE=""
qs_phase() {
  QS_PHASE="$1"
  if [[ -n "${QS_SIGNAL_TEST_HOLD:-}" && "${QS_SIGNAL_TEST_HOLD}" == "$1" ]] && qs_signal_test_hosted; then
    printf 'QUICKSTART-PHASE %s\n' "$1" >&2
    # QS_SIGNAL_TEST_HOLD_SECS (selftest only, default 600, at most 600) bounds the wait, so
    # the no-signal case does not sit for the full 600 s.
    local hold_secs="${QS_SIGNAL_TEST_HOLD_SECS:-600}"
    [[ "$hold_secs" =~ ^[0-9]+$ && "$hold_secs" -le 600 ]] || hold_secs=600
    # Refs: Fix5-qsv-orphans. The hold runs in a background subshell that first closes every file
    # descriptor above 2 and then replaces itself with sleep (exec), so the sleep keeps the
    # subshell's pid. Why close them: when ./ci.sh all-go runs under the process substitutions
    # of run_in_state (> >(tee ...)), bash keeps its own copies of the tee pipes on fds 62/63,
    # and every descendant inherits them, even one whose stdout and stderr were redirected to a
    # log file (as the selftest does). A hold sleep that survived would keep those pipes open,
    # and the tee processes would live on as orphans. stdin, stdout and stderr go to /dev/null.
    (
      for qs_fd in /proc/"$BASHPID"/fd/*; do
        qs_fd="${qs_fd##*/}"
        [[ "$qs_fd" =~ ^[0-9]+$ && "$qs_fd" -gt 2 ]] || continue
        eval "exec ${qs_fd}>&-" 2>/dev/null || true
      done
      exec sleep "$hold_secs"
    ) </dev/null >/dev/null 2>&1 &
    QS_HOLD_PID=$!
    QS_HOLD_START="$(qs_proc_start "$QS_HOLD_PID")"
    wait "$QS_HOLD_PID" || true
    QS_HOLD_PID=""
    QS_HOLD_START=""
  fi
  return 0
}

# ---------------------------------------------------------------------------
# Timed quickstart (M5-S8, ADR 0011 M5-X7)
# ---------------------------------------------------------------------------
# ADR 0011 M5-X7: the quickstart must finish in 10 minutes or less, measured from
# "prerequisites installed" to the last quickstart step, and the full time
# including the downloads must be recorded too.
#
# Measurement points in this script (monotonic clock, milliseconds):
#   QS_T_FULL_START  just before doc step 2, the first block a reader runs after the
#                    clone. Everything from here on, including the Go, JDK, dpm and
#                    SDK downloads and installs of doc steps 2 to 5, is the FULL time.
#   QS_T_PREREQ_END  right after doc step 5 (dpm on PATH, java and dpm versions
#                    checked). At this point Go, the JDK, dpm and the SDK are
#                    installed (ADR 0011 Q8: prerequisites = Go, JDK, dpm, SDK).
#   QS_T_LAST_STEP   right after the last quickstart block, doc step 8 (cdx matrix),
#                    when "quickstart blocks: PASS" is printed. The harness steps that
#                    follow (apt-get of ss and gcc, ./ci.sh corpus-golden, ./ci.sh
#                    all-go) are NOT part of the quickstart and are not timed.
#   QS_TIMING_AFTER_STEPS_MS = QS_T_LAST_STEP - QS_T_PREREQ_END   (the scored time)
#   QS_TIMING_FULL_MS        = QS_T_LAST_STEP - QS_T_FULL_START   (recorded only)
# The scored time must be <= 600000 ms (600 s). A longer time fails the run (fail
# closed). A missing or malformed measurement, or a clock that went backwards, also
# fails the run: an unmeasured time is never a pass.
#
# Negative proof (failing twin): the budget check is the function qs_timing_verdict.
# `tooling/quickstart-run.sh --timing-selftest` runs it on planted values, including
# a planted 601 s (a sleep over the budget, without really sleeping), and checks that
# each planted defect is rejected and each good value accepted. It installs nothing
# and runs anywhere, like --list. Every normal run also executes this selftest before
# it starts timing, so a hosted quickstart-verify run proves the twin as well.
QS_TIMING_BUDGET_MS=600000
QS_T_FULL_START=""
QS_T_PREREQ_END=""
QS_T_LAST_STEP=""
QS_TIMING_AFTER_STEPS_MS=""
QS_TIMING_FULL_MS=""

# qs_now_ms: print the monotonic clock in whole milliseconds. python3 is one of the
# doc's prerequisites, so it is present wherever this script runs for real.
qs_now_ms() {
  python3 -c 'import time; print(time.monotonic_ns() // 1000000)'
}

# qs_timing_mark NAME: store the current monotonic milliseconds in the variable NAME.
qs_timing_mark() {
  local v
  v="$(qs_now_ms)" || v=""
  printf -v "$1" '%s' "$v"
}

# qs_ms_text MS: print MS milliseconds as seconds with three decimals (601000 -> 601.000).
qs_ms_text() {
  printf '%d.%03d' "$(( $1 / 1000 ))" "$(( $1 % 1000 ))"
}

# qs_timing_verdict AFTER_MS FULL_MS: judge the two measured times (milliseconds).
# Prints one line
#   QUICKSTART-TIMING after-prerequisites=<s> s budget=600.000 s full-including-downloads=<s> s: PASS|FAIL (<reason>)
# and returns 0 only when both values are whole non-negative numbers of at most
# QS_TIMING_MAX_DIGITS digits, the full time is not shorter than the timed part, and the
# timed part is at most QS_TIMING_BUDGET_MS.
#
# Width cap (#411 INFO-1, ADR 0012 section 7): bash arithmetic is 64-bit, so a value of
# 2^64 or more wraps around; for example 18446744073709551616 (2^64, 20 digits) becomes 0
# and would PASS. Every value of at most 15 digits is below 10^15, far below 2^63, so
# rejecting inputs longer than 15 digits before any arithmetic rules the wrap out. The
# real measurement path is not affected: its marks are monotonic milliseconds.
QS_TIMING_MAX_DIGITS=15
qs_timing_verdict() {
  local after="$1" full="$2" why=""
  if [[ ! "$after" =~ ^[0-9]+$ || ! "$full" =~ ^[0-9]+$ ]] ||
     (( ${#after} > QS_TIMING_MAX_DIGITS || ${#full} > QS_TIMING_MAX_DIGITS )); then
    printf 'QUICKSTART-TIMING after-prerequisites=%s full-including-downloads=%s: FAIL (missing or malformed measurement)\n' "${after:-unset}" "${full:-unset}" >&2
    return 1
  fi
  # Strip leading zeros so bash arithmetic never reads the value as octal.
  after="$(( 10#$after ))"; full="$(( 10#$full ))"
  if (( full < after )); then
    why="the full time is shorter than the time after prerequisites"
  elif (( after > QS_TIMING_BUDGET_MS )); then
    why="over the $(qs_ms_text "$QS_TIMING_BUDGET_MS") s budget"
  fi
  if [[ -n "$why" ]]; then
    printf 'QUICKSTART-TIMING after-prerequisites=%s s budget=%s s full-including-downloads=%s s: FAIL (%s)\n' \
      "$(qs_ms_text "$after")" "$(qs_ms_text "$QS_TIMING_BUDGET_MS")" "$(qs_ms_text "$full")" "$why" >&2
    return 1
  fi
  printf 'QUICKSTART-TIMING after-prerequisites=%s s budget=%s s full-including-downloads=%s s: PASS\n' \
    "$(qs_ms_text "$after")" "$(qs_ms_text "$QS_TIMING_BUDGET_MS")" "$(qs_ms_text "$full")" >&2
  return 0
}

# qs_timing_selftest: the failing twins of the timing check. Each case calls
# qs_timing_verdict with planted values; "pass" cases must return 0 and "fail" cases
# must return non-zero. Returns 0 only when every case behaves as expected.
qs_timing_selftest() {
  local bad=0 n=0 want after full rc label
  # want|after_ms|full_ms|label
  local -a cases=(
    "pass|0|0|zero time"
    "pass|259717|343282|a recorded hosted run (about 260 s after prerequisites)"
    "pass|600000|700000|exactly 600 s is within the budget"
    "fail|600001|700000|just over the budget"
    "fail|601000|900000|planted sleep over the budget (601 s)"
    "fail|1800000|1900000|planted sleep far over the budget (1800 s)"
    "fail||343282|missing timed part"
    "fail|259717||missing full time"
    "fail|abc|343282|non-numeric timed part"
    "fail|-5|343282|negative timed part"
    "fail|259717|100000|full time shorter than the timed part"
    "fail|99999999999999999999|99999999999999999999|value too large for bash arithmetic"
    "pass|000000000259717|000000000343282|valid 15-digit value (a recorded run, written with leading zeros)"
    "fail|18446744073709551616|18446744073709551616|planted 2^64 value (20 digits) that wraps to 0 in 64-bit arithmetic (#411 INFO-1)"
    "fail|18446744073709551616|18446744073709552000|planted 2^64 timed part with a larger full time (#411 INFO-1)"
    "fail|0000000000259717|0000000000343282|planted 16-digit value (leading zeros, would otherwise PASS) (#411 INFO-1)"
    "fail|259717|0000000000343282|planted 16-digit full time only (#411 INFO-1)"
  )
  local c
  for c in "${cases[@]}"; do
    IFS='|' read -r want after full label <<< "$c"
    n=$((n + 1))
    rc=0
    qs_timing_verdict "$after" "$full" >/dev/null 2>&1 || rc=$?
    if [[ "$want" == pass && "$rc" -eq 0 ]] || [[ "$want" == fail && "$rc" -ne 0 ]]; then
      printf 'quickstart-timing-selftest ok: %s (expected %s)\n' "$label" "$want" >&2
    else
      bad=$((bad + 1))
      printf 'quickstart-timing-selftest FAIL: %s (expected %s, rc=%s)\n' "$label" "$want" "$rc" >&2
    fi
  done
  # Clock check: the monotonic clock must give whole milliseconds that do not go backwards.
  local t1 t2
  t1="$(qs_now_ms)" || t1=""
  sleep 0.05
  t2="$(qs_now_ms)" || t2=""
  n=$((n + 1))
  if [[ "$t1" =~ ^[0-9]+$ && "$t2" =~ ^[0-9]+$ ]] && (( t2 >= t1 )); then
    printf 'quickstart-timing-selftest ok: monotonic clock gives milliseconds (%s -> %s)\n' "$t1" "$t2" >&2
  else
    bad=$((bad + 1))
    printf 'quickstart-timing-selftest FAIL: monotonic clock unusable (%s -> %s)\n' "${t1:-unset}" "${t2:-unset}" >&2
  fi
  if (( bad == 0 )); then
    printf 'quickstart-timing-selftest PASS: %s/%s cases (M5-X7)\n' "$n" "$n" >&2
    return 0
  fi
  printf 'quickstart-timing-selftest FAIL: %s of %s cases wrong (M5-X7)\n' "$bad" "$n" >&2
  return 1
}

# ---------------------------------------------------------------------------
# Arguments
# ---------------------------------------------------------------------------
LIST_ONLY=0
TIMING_SELFTEST_ONLY=0
INSTALL_HARNESS=0
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"   # repository root (the checkout)
INSTALL_DOC="$REPO/docs/installation.md"
DOC="$REPO/docs/quickstart.md"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --list) LIST_ONLY=1 ;;
    --timing-selftest) TIMING_SELFTEST_ONLY=1 ;;
    --install-harness-prereqs) INSTALL_HARNESS=1 ;;
    --install-doc) shift; [[ $# -gt 0 ]] || fail "--install-doc needs a file"; INSTALL_DOC="$1" ;;
    --doc) shift; [[ $# -gt 0 ]] || fail "--doc needs a file"; DOC="$1" ;;
    *) fail "unknown argument: $1" ;;
  esac
  shift
done
[[ -f "$INSTALL_DOC" ]] || fail "install doc not found: $INSTALL_DOC"
[[ -f "$DOC" ]] || fail "doc not found: $DOC"

# --timing-selftest: run only the timing failing twins (M5-X7) and exit. Like --list it
# installs nothing, so it is allowed outside GitHub Actions.
if [[ "$TIMING_SELFTEST_ONLY" -eq 1 ]]; then
  rc=0
  qs_timing_selftest || rc=$?
  trap - EXIT
  exit "$rc"
fi

# BEGIN git-safe-directory
# git safe.directory, scoped to THIS checkout only (never `*`).
# Why: in a container job the checkout can be owned by a different user than the
# one that runs git (the workflow container runs as root; the workspace
# directory is created by the runner user). Git then refuses with "detected
# dubious ownership", and Go's `go build` (VCS stamping, doc step 6) and
# ci.sh's `git grep` would fail for that reason alone, not because the doc is
# wrong. The doc blocks also run under `env -i` with a fresh empty HOME, so a
# safe.directory entry that actions/checkout wrote to the real global git config
# is not visible to them.
# How: git reads config from GIT_CONFIG_COUNT / GIT_CONFIG_KEY_n / GIT_CONFIG_VALUE_n
# (scope "command", which is allowed to carry safe.directory). The value is the
# absolute path of this checkout and nothing else. No file is written, no global
# config is touched, and `safe.directory=*` is never used.
# The bare doc environment (env -i) gets its own single entry, see the printf for STATE_ENV.
# If GIT_CONFIG_COUNT is already set (some environments, including the box, set it), the new
# entry is appended at index N and the count becomes N+1, so existing entries are kept.
GIT_N="${GIT_CONFIG_COUNT:-0}"
[[ "$GIT_N" =~ ^[0-9]+$ ]] || fail "GIT_CONFIG_COUNT is not a number: '${GIT_N}'"
export "GIT_CONFIG_KEY_${GIT_N}=safe.directory" "GIT_CONFIG_VALUE_${GIT_N}=$REPO"
export GIT_CONFIG_COUNT=$((GIT_N + 1))
# END git-safe-directory

# Scratch space: extracted blocks, captured logs, and the carried-over state.
WORK="$(mktemp -d)"
BLOCKS="$WORK/blocks"; LOGS="$WORK/logs"; QSHOME="$WORK/home"
mkdir -p "$BLOCKS" "$LOGS" "$QSHOME"
STATE_ENV="$WORK/state.env"      # NUL-separated NAME=value of the exported variables
STATE_PWD="$WORK/state.pwd"      # working directory left by the previous block

qs_phase before-step-1

# ---------------------------------------------------------------------------
# 0. Which commit is under test
# ---------------------------------------------------------------------------
cd "$REPO"
SHA="$(git rev-parse HEAD)"
TREE="$(git rev-parse 'HEAD^{tree}')"
say "commit under test: ${SHA} (tree ${TREE})"
if [[ -n "${QS_EXPECT_SHA:-}" ]]; then
  [[ "$QS_EXPECT_SHA" =~ ^[0-9a-f]{40}$ ]] || fail "QS_EXPECT_SHA is not 40 lowercase hex characters"
  [[ "$SHA" == "$QS_EXPECT_SHA" ]] || fail "HEAD is ${SHA}, expected ${QS_EXPECT_SHA}"
fi

# ---------------------------------------------------------------------------
# 1. Extract the fenced blocks of the doc
# ---------------------------------------------------------------------------
# One file per block: s<step>-sh<n>.sh or s<step>-text<n>.txt, where <step> is
# the number in the "## N. Title" or "### N. Title" heading above the fence (0 = before step 1,
# "x" = a heading without a number, such as "Recorded run").
AWK_PROGRAM='
  /^###? [0-9]+\. / { match($0, /[0-9]+/); sec = substr($0, RSTART, RLENGTH); next }
  /^## /          { sec = "x"; next }
  !infence && /^```(sh|text)$/ {
    infence = 1; lang = substr($0, 4); n[sec, lang]++
    file = sprintf("%s/s%s-%s%d.%s", out, sec, lang, n[sec, lang], (lang == "sh" ? "sh" : "txt"))
    printf "" > file; next }
  !infence && /^```/ { printf "unknown fence: %s\n", $0 > "/dev/stderr"; bad = 1; next }
  infence && /^```$/ { infence = 0; close(file); next }
  infence { print > file }
  END { exit bad }
'
# Each doc is extracted on its own, so the step numbers of the two pages never
# share a block name. docs/installation.md keeps its numbers (steps 1 to 6, prefix
# "s"). docs/quickstart.md numbers its own steps from 1; its blocks are renamed
# to the historical names s7 (quickstart step 1) and s8 (quickstart step 2), so the
# checks below keep the names they were written with. Any other quickstart step
# number keeps a "q" prefix and then fails the block-set check below.
QS_BLOCKS="$WORK/blocks-quickstart"
mkdir -p "$QS_BLOCKS"
awk -v out="$BLOCKS" "$AWK_PROGRAM" "$INSTALL_DOC" || fail "docs/installation.md has a code fence that is not sh or text; update this script and the docs together"
awk -v out="$QS_BLOCKS" "$AWK_PROGRAM" "$DOC" || fail "docs/quickstart.md has a code fence that is not sh or text; update this script and the docs together"
for f in "$QS_BLOCKS"/*; do
  [[ -e "$f" ]] || continue
  b="$(basename "$f")"
  case "$b" in
    s1-*)       nb="q1-${b#s1-}" ;;
    s2-*)       nb="q2-${b#s2-}" ;;
    s3-*)       nb="q3-${b#s3-}" ;;
    s4-sh1.sh)  nb="s7-sh1.sh" ;;
    s4-text1.txt) nb="s7-text1.txt" ;;
    s4-sh2.sh)  nb="s7-sh2.sh" ;;
    s4-sh3.sh)  nb="s8-sh1.sh" ;;
    s4-text2.txt) nb="s8-text1.txt" ;;
    *)          nb="q-$b" ;;
  esac
  [[ ! -e "$BLOCKS/$nb" ]] || fail "block name collision: $nb"
  mv -- "$f" "$BLOCKS/$nb"
done

# The exact set of blocks this script was written for. Anything else: stop.
EXPECTED_BLOCKS="s1-sh1.sh
s2-sh1.sh
s2-sh2.sh
s3-sh1.sh
s3-sh2.sh
s4-sh1.sh
s5-sh1.sh
s6-sh1.sh
s6-text1.txt
q1-sh1.sh
q1-sh2.sh
q1-text1.txt
q2-sh1.sh
q2-text1.txt
q3-sh1.sh
s7-sh1.sh
s7-sh2.sh
s7-text1.txt
s8-sh1.sh
s8-text1.txt"
GOT_BLOCKS="$(cd "$BLOCKS" && ls -1 | LC_ALL=C sort)"
WANT_BLOCKS="$(printf '%s\n' "$EXPECTED_BLOCKS" | LC_ALL=C sort)"
[[ "$GOT_BLOCKS" == "$WANT_BLOCKS" ]] || {
  printf 'blocks found:\n%s\nblocks expected:\n%s\n' "$GOT_BLOCKS" "$WANT_BLOCKS" >&2
  fail "the doc's code blocks changed; update tooling/quickstart-run.sh to match"; }

# need_in FILE TEXT: a cheap structural check that the block is still the block
# this script thinks it is (so s2-sh2 really is the Go install, and so on).
need_in() { grep -Fq -- "$2" "$BLOCKS/$1" || fail "block $1 no longer contains: $2"; }
need_in s1-sh1.sh 'git clone'
need_in s2-sh1.sh 'CDX_TOOLS_DIR'
need_in s2-sh2.sh './ci.sh go-install'
need_in s2-sh2.sh 'go version'
need_in s3-sh1.sh 'sha256sum -c'
need_in s3-sh2.sh './ci.sh java-assert'
need_in s4-sh1.sh './ci.sh dpm-cli'
need_in s4-sh1.sh './ci.sh sdk-postcheck'
need_in s5-sh1.sh 'dpm --version'
need_in s6-sh1.sh 'go build'
need_in s6-sh1.sh 'cdx version'
need_in q1-sh1.sh 'cdx new --template multi-party demo'
need_in q1-sh1.sh 'cdx test scenarios/main.scenario.yaml'
need_in q1-sh2.sh '--report out/demo.json'
need_in q2-sh1.sh 'cdx matrix scenarios/main.scenario.yaml'
need_in q3-sh1.sh 'cdx dry-run --step create-proposal scenarios/main.scenario.yaml'
need_in s7-sh1.sh 'cdx test --golden corpus/c01-create-observers/'
need_in s7-sh2.sh '--report out/c01.json'
need_in s8-sh1.sh 'cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml'
# The doc's matrix text block must be the committed spec-first golden, byte for
# byte, so the doc cannot drift from what CI compares (issue #293).
cmp -s "$BLOCKS/s8-text1.txt" "$REPO/corpus/c01-create-observers/c01-create-observers.matrix.golden.txt" \
  || fail "the doc's step 8 text block differs from corpus/c01-create-observers/c01-create-observers.matrix.golden.txt"
# The pinned Go install must not be optional in the doc (the older wording said
# "you can skip the rest of this step"). Fail if that wording comes back.
if grep -Fqi 'you can skip' "$INSTALL_DOC" "$DOC"; then fail "docs/installation.md or docs/quickstart.md again says a step can be skipped; the pinned Go install must not be optional"; fi

if [[ "$LIST_ONLY" -eq 1 ]]; then
  say "--list: blocks extracted from $INSTALL_DOC and $DOC (nothing is run)"
  for f in $(cd "$BLOCKS" && ls -1 | LC_ALL=C sort -V); do
    printf '\n----- %s -----\n' "$f"; cat "$BLOCKS/$f"
  done
  say "--list: plan: run s2-sh1 s2-sh2 s3-sh1 s3-sh2 [registry probes] s4-sh1 s5-sh1 s6-sh1 s7-sh1 s7-sh2, other four cases, s8-sh1 (cdx matrix), ./ci.sh corpus-golden, ./ci.sh all-go"
  trap - EXIT; rm -rf -- "$WORK"
  exit 0
fi

# ---------------------------------------------------------------------------
# CI gate: nothing below this line runs outside GitHub Actions
# ---------------------------------------------------------------------------
# BEGIN ci-gate
# Everything below installs toolchains, starts sandboxes or runs apt-get. Approval
# A3 allows that in GitHub Actions only. GitHub sets CI=true for every job step.
# Only the exact string `true` passes; unset, empty, `1`, `yes`, `false` all stop.
# (`--list` returned above and is unaffected.)
if [[ "${CI:-}" != "true" ]]; then
  fail "refusing to run: this script downloads and installs toolchains and starts sandboxes, so it runs only in GitHub Actions (CI=true). CI is '${CI:-}'. Use --list to read the plan. See approval A3."
fi
# END ci-gate

# A "clean clone" means no local edits to tracked files and no untracked files.
# (Checked after --list returns, so the blocks can be listed from a work tree.)
[[ -z "$(git status --porcelain --untracked-files=all)" ]] || {
  git status --short >&2; fail "the checkout is not clean before the run"; }

# ---------------------------------------------------------------------------
# 2. Bare starting environment
# ---------------------------------------------------------------------------
# The initial exported environment of the "reader's terminal". Only PATH (taken
# from this process, so system tools such as git, curl and tar are found), HOME
# (a fresh empty directory), and harmless locale and terminal settings. Nothing
# from the GitHub runner leaks in: no RUNNER_TEMP or GITHUB_PATH (ci.sh would
# then install Go under $RUNNER_TEMP instead of $CDX_TOOLS_DIR, as the doc says
# it does on a normal machine), no GOTOOLCHAIN, JAVA_HOME, DPM_* or TMPDIR.
printf 'PATH=%s\0HOME=%s\0LANG=C.UTF-8\0TERM=dumb\0GIT_CONFIG_COUNT=1\0GIT_CONFIG_KEY_0=safe.directory\0GIT_CONFIG_VALUE_0=%s\0' "$PATH" "$QSHOME" "$REPO" > "$STATE_ENV"
printf '%s\n' "$REPO" > "$STATE_PWD"

# state_get NAME: print the value of an exported variable in the carried state.
state_get() {
  local v
  while IFS= read -r -d '' v; do
    if [[ "$v" == "$1="* ]]; then printf '%s' "${v#*=}"; return 0; fi
  done < "$STATE_ENV"
  return 1
}

# in_state CMD...: run a quiet command in the carried environment and directory.
in_state() {
  local -a envv=()
  mapfile -d '' -t envv < "$STATE_ENV"
  env -i "${envv[@]}" bash --noprofile --norc -c 'cd "$(cat "$1")" && shift && "$@"' _ "$STATE_PWD" "$@"
}

# CHILD: the program each doc block (or probe) runs in. Arguments:
#   $1 file holding the starting directory   $2 file to write the exported env to
#   $3 file to write the final directory to  $4 persist (1 = carry state forward)
#   $5 kind: source (a doc block, run in this shell so its exports persist) or exec
#   $6.. the block file (source) or the command words (exec)
# `set -eo pipefail` and not `-u`: a reader's terminal does not stop on an unset
# variable, but a failing command must stop the block here.
CHILD='
set -eo pipefail
cd "$(cat "$1")"
sf="$2"; pf="$3"; persist="$4"; kind="$5"; shift 5
if [ "$kind" = source ]; then blk="$1"; set --; source "$blk"; else "$@"; fi
if [ "$persist" = 1 ]; then env -0 > "$sf"; pwd > "$pf"; fi
'

RC=0
# run_in_state LABEL PERSIST KIND ARGS...: run in the carried state, tee the
# output live to the job log and to $LOGS/LABEL.out and LABEL.err, set RC (never
# exits, so the caller decides whether a non-zero RC is the expected result).
run_in_state() {
  local label="$1" persist="$2" kind="$3"; shift 3
  local -a envv=()
  if qs_signal_test_dry; then RC=0; : > "$LOGS/$label.out"; : > "$LOGS/$label.err"; return 0; fi
  mapfile -d '' -t envv < "$STATE_ENV"
  # Refs: CI-RUNNER-KILLS. ./ci.sh all-go runs quickstart-signal-selftest, which runs only
  # when GITHUB_ACTIONS=true and RUNNER_ENVIRONMENT=github-hosted. The carried state starts
  # from env -i, so both were unset inside all-go and the selftest printed SKIPPED on the
  # hosted runner (quickstart-verify runs 49936303497 and 49951183446). For the all-go run
  # only, forward each of the two variables that is set in this script's own environment.
  # Nothing else is forwarded, and the doc blocks keep their bare environment.
  if [[ "$label" == ci-all-go ]]; then
    if [[ -n "${GITHUB_ACTIONS+x}" ]]; then envv+=("GITHUB_ACTIONS=${GITHUB_ACTIONS}"); fi
    if [[ -n "${RUNNER_ENVIRONMENT+x}" ]]; then envv+=("RUNNER_ENVIRONMENT=${RUNNER_ENVIRONMENT}"); fi
  fi
  RC=0
  if [[ "$label" == ci-all-go && "$persist" == 0 ]]; then
    # M6-S4: no "env -i NAME=value ..." here. Command-line arguments are visible in
    # /proc/<pid>/cmdline, so the denylist secret must never become an argument of env.
    # Instead the child bash inherits this script's environment, drops every inherited
    # variable, restores the carried bare state from $STATE_ENV, re-exports the two
    # forwarded runner variables from shell variables, and re-exports the two denylist
    # variables from shell variables. Shell variables and "export NAME=value" builtins are
    # not command-line arguments, and nothing is written to a file (persist is 0, so CHILD
    # does not dump the environment with "env -0").
    # The carried state is read by the child from the $STATE_ENV file (which never holds the
    # denylist), because bash arrays are not inherited by a child process.
    bash --noprofile --norc -c "$ALLGO_CHILD" _ \
        "$STATE_PWD" "$STATE_ENV.new" "$STATE_PWD.new" "$persist" "$kind" "$STATE_ENV" "$@" \
        > >(tee "$LOGS/$label.out") 2> >(tee "$LOGS/$label.err" >&2) || RC=$?
  else
    env -i "${envv[@]}" bash --noprofile --norc -c "$CHILD" _ \
        "$STATE_PWD" "$STATE_ENV.new" "$STATE_PWD.new" "$persist" "$kind" "$@" \
        > >(tee "$LOGS/$label.out") 2> >(tee "$LOGS/$label.err" >&2) || RC=$?
  fi
  wait || true     # let both tee processes finish so the log files are complete
  if [[ "$RC" -eq 0 && "$persist" == 1 ]]; then
    mv -f -- "$STATE_ENV.new" "$STATE_ENV"; mv -f -- "$STATE_PWD.new" "$STATE_PWD"
  fi
}

# ALLGO_CHILD (M6-S4): CHILD for the "./ci.sh all-go" run, entered WITHOUT "env -i" so that the
# denylist secret never appears on a command line. Arguments:
#   $1 starting directory file   $2 exported-env output file   $3 final directory file
#   $4 persist (always 0 for all-go)   $5 kind   $6 carried-state file   $7.. command words
# $1..$5 are read first, then "shift 6" leaves the command words (or doc block file).
# Steps:
#   1. Copy the denylist variables into shell variables, remembering which were set
#      (an empty value counts as set).
#   2. Drop every variable inherited from this script (runner variables included).
#   3. Restore the carried bare state from the $STATE_ENV file ($6), then re-export
#      GITHUB_ACTIONS and RUNNER_ENVIRONMENT when they were set in the inherited environment
#      (the same two variables run_in_state forwards for this label).
#   4. Re-export the denylist variables that were set, then run the command.
# The doc blocks never use this path; they keep their bare "env -i" environment.
ALLGO_CHILD='
set -eo pipefail
qs_deny_set=0; qs_req_set=0; qs_file_set=0
if [ "${CDX_PUBLIC_SAFETY_DENYLIST+x}" = x ]; then qs_deny_set=1; qs_deny_val=${CDX_PUBLIC_SAFETY_DENYLIST}; fi
if [ "${CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST+x}" = x ]; then qs_req_set=1; qs_req_val=${CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST}; fi
if [ "${CDX_PUBLIC_SAFETY_DENYLIST_FILE+x}" = x ]; then qs_file_set=1; qs_file_val=${CDX_PUBLIC_SAFETY_DENYLIST_FILE}; fi
qs_ga_set=0; qs_re_set=0
if [ "${GITHUB_ACTIONS+x}" = x ]; then qs_ga_set=1; qs_ga_val=${GITHUB_ACTIONS}; fi
if [ "${RUNNER_ENVIRONMENT+x}" = x ]; then qs_re_set=1; qs_re_val=${RUNNER_ENVIRONMENT}; fi
while IFS= read -r qs_name; do
  unset "$qs_name" 2>/dev/null || true
done < <(compgen -e)
while IFS= read -r -d "" qs_kv; do
  export "$qs_kv"
done < "$6"
# The NUL delimiter is written as "" (an empty double-quoted word). It must not be written
# as two single quotes, because ALLGO_CHILD itself is a single-quoted string and a single
# quote inside it would end that string early and silently drop the delimiter.
if [ "$qs_ga_set" = 1 ]; then export GITHUB_ACTIONS="$qs_ga_val"; fi
if [ "$qs_re_set" = 1 ]; then export RUNNER_ENVIRONMENT="$qs_re_val"; fi
if [ "$qs_deny_set" = 1 ]; then export CDX_PUBLIC_SAFETY_DENYLIST="$qs_deny_val"; fi
if [ "$qs_req_set" = 1 ]; then export CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST="$qs_req_val"; fi
if [ "$qs_file_set" = 1 ]; then export CDX_PUBLIC_SAFETY_DENYLIST_FILE="$qs_file_val"; fi
unset qs_deny_val qs_req_val qs_file_val qs_deny_set qs_req_set qs_file_set qs_name qs_kv
unset qs_ga_val qs_re_val qs_ga_set qs_re_set
cd "$(cat "$1")"
sf="$2"; pf="$3"; persist="$4"; kind="$5"
shift 6   # $1 is now the first command word (or doc block file)
if [ "$kind" = source ]; then blk="$1"; set --; source "$blk"; else "$@"; fi
# persist is always 0 on this path (run_in_state checks it), so the environment, which now
# holds the denylist, is never dumped to the exported-env file $sf. Refuse persist=1 anyway.
if [ "$persist" = 1 ]; then echo "quickstart-run: internal error: all-go denylist path called with persist=1" >&2; exit 2; fi
'

# run_block LABEL FILE: run one doc block verbatim, carry its exports forward.
# The block text is echoed first so the job log shows exactly what ran.
run_block() {
  local label="$1" file="$BLOCKS/$2"
  say "BEGIN doc block ${label} (${2}); text follows"
  sed 's/^/    | /' "$file" >&2
  run_in_state "$label" 1 source "$file"
  [[ "$RC" -eq 0 ]] || fail "doc block ${label} exited ${RC}"
  say "END   doc block ${label}: exit 0"
}

# Output assertions. All read the captured logs of one block.
expect_line()     { grep -Fxq -- "$2" "$LOGS/$1" || fail "$1: expected a whole line: $2"; }
expect_contains() { grep -Fq  -- "$2" "$LOGS/$1" || fail "$1: expected to contain: $2"; }
expect_match()    { grep -Eq  -- "$2" "$LOGS/$1" || fail "$1: expected to match: $2"; }
# expect_last_line_ends FILE SUFFIX: the last non-empty line ends with SUFFIX.
expect_last_line_ends() {
  # `|| true`: an empty or missing log makes grep exit 1; with pipefail and set -e that
  # would end the script here without a message (for example in the injection selftest's
  # dry run, whose logs are empty). Treat it as "no last line" and fail below instead.
  local last; last="$(grep -v '^[[:space:]]*$' "$LOGS/$1" 2>/dev/null | tail -n 1 || true)"
  if [[ -z "$last" ]]; then
    fail "$1: the log is empty or missing, so there is no last line to check for '$2'"
    return 0
  fi
  [[ "$last" == *"$2" ]] || fail "$1: last line is '${last}', expected it to end with '$2'"
}

say "bare-environment check: go, java and dpm must NOT be found yet"
for tool in go java dpm; do
  if in_state bash -c "command -v $tool" >/dev/null 2>&1; then
    fail "$tool is already on PATH in the starting environment; the check would not prove the doc"
  fi
done
for tool in git curl tar sha256sum python3; do   # what the doc's commands and the ci.sh steps it calls use
  in_state bash -c "command -v $tool" >/dev/null 2>&1 || fail "$tool is missing; the quickstart needs it (see the doc prerequisites)"
done
say "starting exported environment (names only): $(tr '\0' '\n' < "$STATE_ENV" | cut -d= -f1 | tr '\n' ' ')"

# ---------------------------------------------------------------------------
# 3. The doc, steps 2 to 7 (step 1 replaced by the checkout, see header)
# ---------------------------------------------------------------------------
say "step 1 (git clone) is replaced by actions/checkout of ${SHA}; starting in ${REPO}"
qs_phase step-1

# Step 2: tools directory, then the pinned Go install. Never skipped.
qs_phase step-2

# Timed quickstart (M5-X7): prove the timing check can fail, then start the full clock
# just before the first doc block (doc step 2).
if ! qs_timing_selftest; then fail "quickstart-timing-selftest failed; the timing check is not trusted"; fi
qs_timing_mark QS_T_FULL_START
run_block step2-tools-dir s2-sh1.sh
[[ -d "$(state_get CDX_TOOLS_DIR)" ]] || fail "step 2: CDX_TOOLS_DIR is not an existing directory after the block"
run_block step2-go-install s2-sh2.sh
expect_match step2-go-install.out '^go version go1\.27\.5 '
GO_PATH_GOT="$(in_state bash -c 'command -v go')"
[[ "$GO_PATH_GOT" == "$(state_get CDX_TOOLS_DIR)/go/bin/go" ]] || fail "step 2: go resolves to ${GO_PATH_GOT}, not the pinned install under CDX_TOOLS_DIR"

qs_phase step-3
# Step 3: JDK download with checksum, then java-assert.
run_block step3-jdk-download s3-sh1.sh
expect_match step3-jdk-download.out ': OK$'
run_block step3-java-assert s3-sh2.sh
expect_last_line_ends step3-java-assert.err 'JDK 21.0.13.1+2; UseBASE64Intrinsics=false'

qs_phase step-4
# Step 4: probes of the DPM_REGISTRY behaviour the doc describes, then the block.
# These two probes run BEFORE the block, in the state that has no DPM_REGISTRY,
# so they see exactly what a reader who forgot the export sees.
if in_state bash -c '[ -n "${DPM_REGISTRY:-}" ]'; then fail "DPM_REGISTRY is set before step 4"; fi
PINNED_REGISTRY="europe-docker.pkg.dev/da-images/public"
say "probe: a DPM_REGISTRY that is not the pinned one must stop ci.sh with the doc's message"
run_in_state probe-registry-wrong 0 exec env DPM_REGISTRY=registry.invalid/not-the-pinned-one ./ci.sh sdk-precheck
[[ "$RC" -ne 0 ]] || fail "probe: ci.sh sdk-precheck accepted a wrong DPM_REGISTRY"
expect_contains probe-registry-wrong.err "DPM_REGISTRY must be ${PINNED_REGISTRY}"
say "probe: an unset DPM_REGISTRY must make ci.sh use the pinned registry and say so"
run_in_state probe-registry-unset 0 exec ./ci.sh sdk-precheck
[[ "$RC" -eq 0 ]] || fail "probe: ci.sh sdk-precheck failed with DPM_REGISTRY unset (exit ${RC})"
expect_contains probe-registry-unset.err "DPM_REGISTRY was unset; using the pinned ${PINNED_REGISTRY}"
run_block step4-dpm-sdk s4-sh1.sh
[[ "$(state_get DPM_REGISTRY)" == "$PINNED_REGISTRY" ]] || fail "step 4: DPM_REGISTRY is not the pinned registry after the block"
[[ "$(state_get DPM_AUTO_INSTALL)" == "false" ]] || fail "step 4: DPM_AUTO_INSTALL is not false after the block"

qs_phase step-5
# Step 5: PATH, java -version, dpm --version.
run_block step5-path s5-sh1.sh
cat "$LOGS/step5-path.out" "$LOGS/step5-path.err" > "$LOGS/step5-path.all"
expect_contains step5-path.all '21.0.13.1'
expect_contains step5-path.all 'version: 1.1.3'
# Timed quickstart (M5-X7): prerequisites (Go, JDK, dpm, SDK) are installed now.
qs_timing_mark QS_T_PREREQ_END

qs_phase step-6
# Step 6: build cdx; the doc gives the exact expected output.
run_block step6-build s6-sh1.sh
diff -u "$BLOCKS/s6-text1.txt" "$LOGS/step6-build.out" >&2 || fail "step 6: ./cdx version output differs from the doc's Expected output"

qs_phase step-7
# Quickstart steps 1-3 (D1a): scaffold multi-party demo in a fresh directory outside the
# repository checkout, run cdx test, --report, cdx matrix, and cdx dry-run verbatim.
QS_DEMO_ROOT="$WORK/qs-demo"
mkdir -p "$QS_DEMO_ROOT"
printf '%s' "$QS_DEMO_ROOT" > "$STATE_PWD"
run_block qs1-demo-test q1-sh1.sh
[[ "$(grep -v '^[[:space:]]*$' "$LOGS/qs1-demo-test.out" | tail -n 1)" == "0" ]] || fail "quickstart step 1: echo $? did not print 0"
while IFS= read -r want; do
  [[ -z "$want" ]] && continue
  expect_line qs1-demo-test.err "$want"
done < "$BLOCKS/q1-text1.txt"
run_block qs1-demo-report q1-sh2.sh
[[ -s "$QS_DEMO_ROOT/demo/out/demo.json" ]] || fail "quickstart step 1: out/demo.json is missing or empty after the --report block"
run_block qs2-demo-matrix q2-sh1.sh
[[ "$(grep -v '^[[:space:]]*$' "$LOGS/qs2-demo-matrix.out" | tail -n 1)" == "0" ]] || fail "quickstart step 2: echo $? did not print 0"
head -n -1 "$LOGS/qs2-demo-matrix.out" > "$LOGS/qs2-demo-matrix.matrix"
cmp -s "$LOGS/qs2-demo-matrix.matrix" "$BLOCKS/q2-text1.txt" || { diff -u "$BLOCKS/q2-text1.txt" "$LOGS/qs2-demo-matrix.matrix" >&2 || true; fail "quickstart step 2: cdx matrix output differs from the doc's text block"; }
run_block qs3-demo-dryrun q3-sh1.sh
[[ "$(grep -v '^[[:space:]]*$' "$LOGS/qs3-demo-dryrun.out" | tail -n 1)" == "0" ]] || fail "quickstart step 3: echo $? did not print 0"
expect_contains qs3-demo-dryrun.out 'dry-run (scenario step create-proposal): interpretable'
# Return to the repository checkout for quickstart step 4 (corpus checkout exercises).
printf '%s' "$REPO" > "$STATE_PWD"

# Step 7 (quickstart step 4): c01 with --golden. The doc's text block gives the three stderr lines.
run_block step7-c01-golden s7-sh1.sh
[[ "$(grep -v '^[[:space:]]*$' "$LOGS/step7-c01-golden.out" | tail -n 1)" == "0" ]] || fail "step 7: echo \$? did not print 0"
while IFS= read -r want; do
  [[ -z "$want" ]] && continue
  expect_line step7-c01-golden.err "$want"
done < "$BLOCKS/s7-text1.txt"
run_block step7-c01-report s7-sh2.sh
[[ -s "$REPO/out/c01.json" ]] || fail "step 7: out/c01.json is missing or empty after the --report block"

qs_phase corpus
# Step 7, other four cases (doc: "The same command works for the other four
# cases: c02-choice-observers, c03-nested-create, c04-fetch-visibility and
# c10-propose-accept."). Derived from the c01 block by renaming c01-create-observers.
for c in c02-choice-observers c03-nested-create c04-fetch-visibility c10-propose-accept; do
  [[ -d "$REPO/corpus/$c" ]] || fail "corpus/$c does not exist"
  sed "s/c01-create-observers/$c/g" "$BLOCKS/s7-sh1.sh" > "$BLOCKS/derived-$c.sh"
  run_block "step7-$c" "derived-$c.sh"
  [[ "$(grep -v '^[[:space:]]*$' "$LOGS/step7-$c.out" | tail -n 1)" == "0" ]] || fail "step 7 ($c): echo \$? did not print 0"
  expect_line "step7-$c.err" "cdx: test: the normalized report matches the golden file \"corpus/$c/$c.normalized.golden.json\""
done
# All five corpus directories must be covered: no corpus case may be missed.
[[ "$(cd "$REPO/corpus" && ls -1d */ | tr -d '/' | LC_ALL=C sort | tr '\n' ' ')" == "c01-create-observers c02-choice-observers c03-nested-create c04-fetch-visibility c05-divulgence c09-multi-actas c10-propose-accept c11-mutation c12-any-party-reader " ]] \
  || fail "corpus/ does not hold exactly the nine known cases (issue #292 slice 3 added c05, c09, c11, c12; ./ci.sh corpus-golden runs them all)"
qs_phase step-8
qs_phase matrix
# Step 8: cdx matrix on C-01. Standard output must be the doc's text block (which
# was checked above to equal the committed golden), then the 0 of `echo $?`.
run_block step8-matrix s8-sh1.sh
[[ "$(grep -v '^[[:space:]]*$' "$LOGS/step8-matrix.out" | tail -n 1)" == "0" ]] || fail "step 8: echo \$? did not print 0"
head -n -1 "$LOGS/step8-matrix.out" > "$LOGS/step8-matrix.matrix"
cmp -s "$LOGS/step8-matrix.matrix" "$BLOCKS/s8-text1.txt" || { diff -u "$BLOCKS/s8-text1.txt" "$LOGS/step8-matrix.matrix" >&2 || true; fail "step 8: cdx matrix output differs from the doc's text block"; }
say "quickstart blocks: PASS (steps 2 to 8, five corpus cases once each, cdx matrix on C-01)"

# Timed quickstart (M5-X7): the last quickstart step (doc step 8) has finished. Stop both
# clocks, record the times, and fail closed when the time after prerequisites is over
# 600 s or could not be measured.
qs_timing_mark QS_T_LAST_STEP
if [[ "$QS_T_FULL_START" =~ ^[0-9]+$ && "$QS_T_PREREQ_END" =~ ^[0-9]+$ && "$QS_T_LAST_STEP" =~ ^[0-9]+$ ]] \
   && (( QS_T_LAST_STEP >= QS_T_PREREQ_END && QS_T_PREREQ_END >= QS_T_FULL_START )); then
  QS_TIMING_AFTER_STEPS_MS=$(( QS_T_LAST_STEP - QS_T_PREREQ_END ))
  QS_TIMING_FULL_MS=$(( QS_T_LAST_STEP - QS_T_FULL_START ))
fi
say "timed quickstart (M5-X7): from the end of doc step 5 (prerequisites installed) to the end of doc step 8"
if ! qs_timing_verdict "$QS_TIMING_AFTER_STEPS_MS" "$QS_TIMING_FULL_MS"; then
  fail "timed quickstart (M5-X7): the quickstart after prerequisites took longer than 600 s, or its time was not measured"
fi
if [[ -n "${GITHUB_STEP_SUMMARY:-}" && "$QS_TIMING_AFTER_STEPS_MS" =~ ^[0-9]+$ && "$QS_TIMING_FULL_MS" =~ ^[0-9]+$ ]]; then
  {
    printf '### quickstart timing (M5-X7)

'
    printf -- '- commit `%s`
' "$SHA"
    printf -- '- after prerequisites (end of doc step 5 to end of doc step 8): %s s (budget 600 s)
' "$(qs_ms_text "$QS_TIMING_AFTER_STEPS_MS")"
    printf -- '- full, including downloads (start of doc step 2 to end of doc step 8): %s s
' "$(qs_ms_text "$QS_TIMING_FULL_MS")"
  } >> "$GITHUB_STEP_SUMMARY"
fi

# ---------------------------------------------------------------------------
# 4. CI harness: corpus-golden twice, then ./ci.sh all-go literally
# ---------------------------------------------------------------------------
# The quickstart must not have edited any tracked file (for example go.sum).
git -C "$REPO" diff --quiet || { git -C "$REPO" diff --stat >&2; fail "the quickstart changed tracked files"; }
[[ "$(git -C "$REPO" rev-parse HEAD)" == "$SHA" ]] || fail "HEAD moved during the run"
say "untracked files left by the quickstart (informational; ci.sh all-go runs with them present): $(git -C "$REPO" status --short --untracked-files=normal | tr '\n' ' ')"

if [[ "$INSTALL_HARNESS" -eq 1 ]]; then
  [[ "$(id -u)" -eq 0 ]] || fail "--install-harness-prereqs needs root (the workflow container runs as root)"
  [[ "${CI:-}" == "true" ]] || fail "--install-harness-prereqs only runs when CI=true; it must never touch a developer machine"
  say "installing the tools ci.sh needs and the quickstart does not (ss, gcc): NOT part of the quickstart"
  DEBIAN_FRONTEND=noninteractive apt-get update
  # python3 is no longer installed here: it is a documented quickstart prerequisite
  # (./ci.sh sdk-postcheck, doc step 4) and is installed before the quickstart runs.
  DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends procps iproute2 gcc libc6-dev
fi
for tool in ps ss python3 gcc; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is missing; ci.sh corpus-golden and all-go need it (pass --install-harness-prereqs in CI)"
done

qs_phase corpus
say "./ci.sh corpus-golden (reuses ci.sh): five cases, two runs each, byte-compared with the golden, then orphan check"
run_in_state ci-corpus-golden 0 exec ./ci.sh corpus-golden
[[ "$RC" -eq 0 ]] || fail "./ci.sh corpus-golden exited ${RC}"
expect_contains ci-corpus-golden.err 'corpus-golden PASS (11 runs)'
expect_contains ci-corpus-golden.err 'matrix-selftest PASS'
expect_contains ci-corpus-golden.err 'matrix-golden PASS (6 runs)'

say "./ci.sh all-go (literal): every step on the all-go line of ci.sh"
qs_phase all-go
run_in_state ci-all-go 0 exec ./ci.sh all-go
[[ "$RC" -eq 0 ]] || fail "./ci.sh all-go exited ${RC}"
# Injection selftest only (dry mode on a GitHub-hosted runner): the dry run does not execute
# ci.sh, so QS_SIGNAL_TEST_MCP_FIXTURE may name a file that stands in for all-go's output.
# It lets ./ci.sh quickstart-signal-selftest check the mcp-check skip rules below. Ignored
# in every normal run. QS_MCP_FIXTURE_USED makes on_exit judge the verdict by the normal
# rules instead of the dry-run FAIL rule.
QS_MCP_FIXTURE_USED=0
if qs_signal_test_dry && [[ -n "${QS_SIGNAL_TEST_MCP_FIXTURE:-}" ]]; then
  [[ -r "$QS_SIGNAL_TEST_MCP_FIXTURE" ]] || fail "QS_SIGNAL_TEST_MCP_FIXTURE is not readable"
  cat -- "$QS_SIGNAL_TEST_MCP_FIXTURE" > "$LOGS/ci-all-go.err"
  QS_MCP_FIXTURE_USED=1
fi
# mcp-check exits 0 on SKIPPED. quickstart-run.sh checks exit codes, so without this check a
# skipped mcp-check would still end in PASS. Treat it as INCOMPLETE (Refs: CI-RUNNER-KILLS).
#
# Not-applicable list (maintainer decision, 2026-12-16): on a GitHub-hosted runner the
# quickstart-verify container skips exactly these 5 mcp-check tests, and they cannot be made to
# run without a workflow or runner change:
#   - the container runs as uid 0 (root), which can write into a chmod 0555 directory, so the
#     two read-only-barrier tests cannot prove the barrier;
#   - the container refuses "unshare -rm" / "unshare -rn" (Operation not permitted), so the
#     three namespace tests cannot create their namespaces.
# Only when RUNNER_ENVIRONMENT=github-hosted, and only when EVERY skipped test is on this list
# (and the number of named skipped tests equals the count in the SKIPPED summary line), the
# skips are recorded as not applicable: the run continues and the PASS verdict line names them
# ("N/A: <names>"). Any other skipped test, any skip outside a GitHub-hosted runner, or a
# SKIPPED summary whose named tests cannot be read, stays INCOMPLETE and exits 1.
MCP_NA_HOSTED_LIST=(
  cmd-cdx.TestSecBarrierSelfProofTwins      # uid 0 can write into a read-only directory, so the barrier cannot be proved
  cmd-cdx.TestSecBindMountCanaries          # unshare -rm is not permitted in the hosted container
  cmd-cdx.TestSecBindMountCanaryTwin        # unshare -rm is not permitted in the hosted container
  cmd-cdx.TestSecNoSocketFDNetNamespace     # unshare -rn is not permitted in the hosted container
  cmd-cdx.TestSecReadOnlyBarrier            # uid 0 can write into a read-only directory, so the barrier cannot be proved
)
MCP_NA_NAMES=""   # comma-separated not-applicable skips, printed in the PASS verdict line
if grep -Eq '^==> mcp-check SKIPPED:' "$LOGS/ci-all-go.err" "$LOGS/ci-all-go.out" 2>/dev/null; then
  # Named skipped tests: lines "==> mcp-check: SKIPPED <suite>.<test>: <reason>".
  mapfile -t mcp_skipped < <(cat "$LOGS/ci-all-go.err" "$LOGS/ci-all-go.out" 2>/dev/null | sed -n 's/^==> mcp-check: SKIPPED \([^: ]*\): .*/\1/p' | LC_ALL=C sort -u)
  # Count announced by the summary line "==> mcp-check SKIPPED: N skipped, ...".
  mcp_count="$(cat "$LOGS/ci-all-go.err" "$LOGS/ci-all-go.out" 2>/dev/null | sed -n 's/^==> mcp-check SKIPPED: \([0-9][0-9]*\) skipped.*/\1/p' | tail -n 1)"
  mcp_unlisted=()   # skipped tests that are not on the not-applicable list
  for t in "${mcp_skipped[@]}"; do
    listed=0
    for na in "${MCP_NA_HOSTED_LIST[@]}"; do [[ "$t" == "$na" ]] && listed=1; done
    [[ "$listed" -eq 1 ]] || mcp_unlisted+=("$t")
  done
  if [[ "${RUNNER_ENVIRONMENT:-}" == "github-hosted" && "${#mcp_skipped[@]}" -gt 0 && "$mcp_count" == "${#mcp_skipped[@]}" && "${#mcp_unlisted[@]}" -eq 0 ]]; then
    MCP_NA_NAMES="$(IFS=,; printf '%s' "${mcp_skipped[*]}")"
    printf '\nQUICKSTART-VERIFY: ./ci.sh all-go skipped %s mcp-check test(s), all on the GitHub-hosted not-applicable list; recorded as N/A: %s\n' "${#mcp_skipped[@]}" "$MCP_NA_NAMES" >&2
  else
    MCP_CHECK_SKIPPED=1
    printf '\nQUICKSTART-VERIFY: ./ci.sh all-go reported mcp-check SKIPPED; a skip is not a pass, so this run is INCOMPLETE (skipped: %s; not on the hosted not-applicable list: %s; RUNNER_ENVIRONMENT=%s)\n' "${mcp_skipped[*]:-none named}" "${mcp_unlisted[*]:-none}" "${RUNNER_ENVIRONMENT:-unset}" >&2
    exit 1
  fi
fi

# Refs: CI-RUNNER-KILLS. On a GitHub-hosted runner (GITHUB_ACTIONS=true or
# RUNNER_ENVIRONMENT=github-hosted) ./ci.sh quickstart-signal-selftest must really run.
# If all-go's output shows it SKIPPED, or does not show its PASS line, the hosted signal
# proof is missing, so this run is INCOMPLETE and exits 1 instead of RESULT: PASS.
# Outside a hosted runner the selftest skips on purpose and this check does nothing.
# The injection selftest's own dry runs do not execute ci.sh, so they are not checked.
if ! qs_signal_test_dry && [[ "${GITHUB_ACTIONS:-}" == "true" || "${RUNNER_ENVIRONMENT:-}" == "github-hosted" ]]; then
  if grep -Eq '^==> quickstart-signal-selftest SKIPPED' "$LOGS/ci-all-go.err" "$LOGS/ci-all-go.out" 2>/dev/null \
     || ! grep -Eq '^==> quickstart-signal-selftest PASS' "$LOGS/ci-all-go.err" "$LOGS/ci-all-go.out" 2>/dev/null; then
    SIGNAL_SELFTEST_MISSING=1
    printf '\nQUICKSTART-VERIFY: on a GitHub-hosted runner ./ci.sh quickstart-signal-selftest did not run and pass (SKIPPED or no PASS line), so this run is INCOMPLETE (GITHUB_ACTIONS=%s, RUNNER_ENVIRONMENT=%s)\n' "${GITHUB_ACTIONS:-unset}" "${RUNNER_ENVIRONMENT:-unset}" >&2
    exit 1
  fi
fi

# ---------------------------------------------------------------------------
# 5. Summary
# ---------------------------------------------------------------------------
say "ALL PASS for ${SHA} (tree ${TREE})"
ALL_PASS_REACHED=1
qs_phase after-all-pass
if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  {
    printf '### quickstart-verify: PASS\n\n'
    printf -- '- commit `%s`, tree `%s`\n' "$SHA" "$TREE"
    printf -- '- docs/quickstart.md steps 2 to 7 ran verbatim in a bare ubuntu:24.04 container (pinned Go installed by the doc)\n'
    printf -- '- five corpus cases once each via the doc command, then `./ci.sh corpus-golden` (twice each, golden match), then `./ci.sh all-go`\n'
  } >> "$GITHUB_STEP_SUMMARY"
fi
