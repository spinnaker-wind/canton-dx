#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# ci-leak-check.sh: fail loudly when a Go test process survives "go test" (Refs: CI-RUNNER-KILLS,
# council 2026-12-16 Fix 5; process diff and crash-reporter rule added by Refs: Fix5-apport, which
# closes the independent security reviewer's #397 LOW-2).
#
# WHY
#   A test binary, a cdx process started by a test, or a helper binary built into a test's
#   temporary directory that outlives "go test" keeps running into the next CI steps. It can hold
#   memory or CPU, keep a pipe open, or later receive or send signals there. The council plan asks
#   for a check right after "go test" that fails if any such process survives.
#   The name rules alone miss a survivor with another name (a helper built into an os.MkdirTemp
#   directory not called Test..., a JVM or sandbox child started from a system path), so when a
#   process snapshot taken BEFORE the test step is given, the check also compares the process
#   list before and after (rule 3 below). And a core-dump pipe helper (apport on Ubuntu) started
#   during the job means some process died with a core dump; dozens of them overloaded the hosted
#   runners, so a new one is a finding too (rule 2).
#
# WHAT COUNTS AS A SURVIVOR (any one of these, for any process other than this script)
#   1. Name rules (always on):
#      * argv[0] or the executable ends in ".test" (a "go test" binary, for example confine.test);
#      * argv[0] or the executable is named "cdx";
#      * the executable lives under a Go build directory (".../go-build...") or under a test's
#        temporary directory ("<TMPDIR or /tmp>/Test...", which is where t.TempDir puts files).
#      Zombies are listed too (state Z): a zombie test binary means its parent never collected it.
#   2. Crash reporter: a process whose comm is apport, whoopsie or systemd-coredump (the kernel
#      truncates comm to 15 bytes: "systemd-coredum"), of any user, that is not in the snapshot
#      (any such process when no snapshot is given).
#   3. Orphan diff (only with a snapshot): a process that is NOT in the snapshot (identity = pid
#      plus the kernel start time, field 22 of /proc/PID/stat, so a reused pid is still "new"),
#      runs as the same user as this script, and whose parent chain reaches pid 1 (the init that
#      adopts orphans: systemd on the runner, docker-init in a container job) without first
#      passing a process that is in the snapshot, this script, or one of this script's ancestors.
#      A child of a daemon that existed before the tests (the resource sampler's sleep, a
#      "systemd --user" service) is therefore not flagged, nor is anything of another user (the
#      runner's own root services), nor a process whose parent is outside this pid namespace
#      (ppid 0: the docker exec of a container step), nor a kernel thread (pid 2 or ppid 2).
#   Rules 2 and 3 are re-checked once after 2 seconds, and only a process still alive with the
#   same start time counts, so a process that was just exiting does not fail the job.
#   Known limit: a survivor adopted by a child subreaper that existed before the snapshot (none
#   on the GitHub-hosted runners: orphans go to pid 1 there) looks like that daemon's child and is
#   not flagged by rule 3; rule 1 still applies to it.
#
# USAGE
#   ci-leak-check.sh snapshot FILE    record every visible process (pid, start time, uid, comm) in
#                                     FILE and exit 0. It never fails the job: when FILE cannot be
#                                     written it prints a warning and the later check runs without
#                                     rule 3.
#   ci-leak-check.sh [LABEL [SNAPSHOT]]
#                                     exit 0 and print LEAK-CHECK PASS when there is no survivor;
#                                     otherwise print a table (pid, ppid, pgid, sid, state, comm,
#                                     executable, argv truncated to 200 bytes, rule) and a ps forest
#                                     when ps is installed, emit a GitHub ::error:: line, and exit 1.
#                                     A SNAPSHOT that is given but missing, empty, or without any
#                                     process line is reported as "process diff: SKIPPED" (rules 1
#                                     and 2 still run) and announced with a GitHub ::warning::
#                                     line, so the skipped rule 3 is never silent (independent security review #401
#                                     LOW-3). The exit status does not change: the snapshot step
#                                     itself never fails the job, and rules 1 and 2 still decide.
#   ci-leak-check.sh selftest         run the missing/empty snapshot checks and the happy path on
#                                     scratch snapshots; prints PASS and exits 0, or FAIL, exit 1.
#   It only reads /proc. It never signals or stops any process: the failure is the evidence.

set -u
set -o pipefail

self="$$"

# selftest: planted missing/empty snapshot twins and the happy path (independent security review #401 LOW-3).
# It uses scratch snapshots only and reads /proc like the check itself. Each case runs the check
# in a child bash and looks for the ::warning:: line, the process-diff note and the exit status.
# Prints one line per case, then PASS (exit 0) or FAIL (exit 1).
leak_selftest() {
  local self="$1" dir bad=0 n=0 out rc
  dir="$(mktemp -d "${TMPDIR:-/tmp}/cdx-leak-check-selftest-XXXXXX")" || return 1

  # expect WARN WANT_NOTE LABEL [SNAPSHOT]
  #   WARN  yes = a "::warning title=leak-check::" line must be printed; no = none may be printed
  #   WANT_NOTE  text that must appear in the LEAK-CHECK line
  # The exit status must be 0 unless a real survivor is found (LEAK-CHECK FAIL), which the
  # selftest reports as such instead of blaming the snapshot handling.
  expect() {
    local warn="$1" want_note="$2" label="$3" ok=1 has_warn=0; shift 3
    n=$((n + 1))
    rc=0
    out="$(bash "$self" "selftest: $label" "$@" 2>&1)" || rc=$?
    [[ "$out" == *"::warning title=leak-check::"* ]] && has_warn=1
    [[ "$warn" == yes && "$has_warn" == 0 ]] && ok=0
    [[ "$warn" == no && "$has_warn" == 1 ]] && ok=0
    [[ "$out" == *"$want_note"* ]] || ok=0
    if [[ "$out" == *"LEAK-CHECK FAIL"* ]]; then ok=0; fi
    [[ "$rc" == 0 ]] || ok=0
    if (( ok )); then
      echo "leak-check-selftest ok: $label (rc=$rc, warning=$has_warn)"
    else
      bad=$((bad + 1))
      echo "leak-check-selftest FAIL: $label (rc=$rc, warning=$has_warn, want warning=$warn and '$want_note')"
      printf '%s\n' "$out" | sed 's/^/    /'
    fi
  }

  # Happy path: a real snapshot gives the process diff and no warning.
  bash "$self" snapshot "$dir/good.txt" >/dev/null 2>&1
  expect no "process diff against $dir/good.txt" "happy path: a recorded snapshot is used, no warning" "$dir/good.txt"
  expect no "process diff: SKIPPED (no snapshot given)" "no snapshot argument: unchanged, no warning"

  # Planted failing twins.
  expect yes "process diff: SKIPPED (snapshot $dir/missing.txt missing or empty)" "planted: given snapshot is missing" "$dir/missing.txt"
  : >"$dir/empty.txt"
  expect yes "process diff: SKIPPED (snapshot $dir/empty.txt missing or empty)" "planted: given snapshot is empty (0 bytes)" "$dir/empty.txt"
  echo "# ci-leak-check.sh snapshot: header only" >"$dir/header.txt"
  expect yes "process diff: SKIPPED (snapshot $dir/header.txt has no process lines)" "planted: given snapshot has only its header" "$dir/header.txt"

  rm -rf "$dir"
  if (( bad == 0 )); then
    echo "leak-check-selftest PASS: $n/$n cases (#401 LOW-3)"
    return 0
  fi
  echo "leak-check-selftest FAIL: $bad of $n cases wrong (#401 LOW-3)"
  return 1
}

if [[ "${1:-}" == "selftest" ]]; then
  leak_selftest "$0"
  exit $?
fi


# proc_start PID: print the start time (field 22 of /proc/PID/stat) of PID, or nothing.
proc_start() {
  local stat rest
  stat="$(cat "/proc/$1/stat" 2>/dev/null)" || return 0
  rest="${stat##*) }"
  local -a f
  read -r -a f <<<"$rest"
  printf '%s' "${f[19]:-}"
}

if [[ "${1:-}" == "snapshot" ]]; then
  out="${2:-}"
  if [[ -z "$out" ]]; then
    echo "::warning title=leak-check::snapshot: no FILE given; the later check runs without the process diff"
    exit 0
  fi
  n=0
  {
    echo "# ci-leak-check.sh snapshot: pid start_time uid comm (taken $(date -u +%Y-%m-%dT%H:%M:%SZ))"
    for d in /proc/[0-9]*; do
      pid="${d#/proc/}"
      stat="$(cat "$d/stat" 2>/dev/null)" || continue
      rest="${stat##*) }"
      comm="${stat#*(}"; comm="${comm%) *}"
      read -r -a f <<<"$rest"
      uid="?"
      while read -r k v _; do
        if [[ "$k" == "Uid:" ]]; then uid="$v"; break; fi
      done 2>/dev/null <"$d/status"
      printf '%s %s %s %s\n' "$pid" "${f[19]:-?}" "$uid" "$comm"
      n=$((n + 1))
    done
  } >"$out" 2>/dev/null || {
    echo "::warning title=leak-check::snapshot: cannot write $out; the later check runs without the process diff"
    exit 0
  }
  echo "leak-check snapshot: $n processes recorded in $out"
  exit 0
fi

label="${1:-after go test}"
snapfile="${2:-}"
tmp="${TMPDIR:-/tmp}"; tmp="${tmp%/}"
hits=()
myuid="$EUID"

# Current process table: one pass over /proc.
declare -A P_PPID P_PGID P_SID P_STATE P_COMM P_START P_UID
for d in /proc/[0-9]*; do
  pid="${d#/proc/}"
  stat="$(cat "$d/stat" 2>/dev/null)" || continue
  rest="${stat##*) }"
  read -r -a f <<<"$rest"
  P_COMM[$pid]="${stat#*(}"; P_COMM[$pid]="${P_COMM[$pid]%) *}"
  P_STATE[$pid]="${f[0]:-?}"; P_PPID[$pid]="${f[1]:-0}"; P_PGID[$pid]="${f[2]:-?}"
  P_SID[$pid]="${f[3]:-?}"; P_START[$pid]="${f[19]:-?}"
  P_UID[$pid]="?"
  while read -r k v _; do
    if [[ "$k" == "Uid:" ]]; then P_UID[$pid]="$v"; break; fi
  done 2>/dev/null <"$d/status"
done

# This script and its ancestors (the step shell, Runner.Worker, ...) are never survivors, and a
# process whose chain reaches one of them is not an orphan.
declare -A MINE
p="$self"
for _ in $(seq 1 64); do
  [[ -n "$p" && "$p" != 0 ]] || break
  MINE[$p]=1
  p="${P_PPID[$p]:-}"
done

# The snapshot taken before the test step, if any.
declare -A BASE
diff_note="process diff: SKIPPED (no snapshot given)"
have_base=0
base_lines=0 # number of "pid start_time ..." lines read from the snapshot
snap_warn=""
if [[ -n "$snapfile" ]]; then
  if [[ -s "$snapfile" ]]; then
    while read -r bpid bstart _; do
      [[ "$bpid" == \#* || -z "$bpid" ]] && continue
      BASE["$bpid:$bstart"]=1
      base_lines=$((base_lines + 1))
    done <"$snapfile"
    have_base=1
    diff_note="process diff against $snapfile"
  elif [[ -e "$snapfile" ]]; then
    diff_note="process diff: SKIPPED (snapshot $snapfile missing or empty)"
    snap_warn="snapshot $snapfile is empty"
  else
    diff_note="process diff: SKIPPED (snapshot $snapfile missing or empty)"
    snap_warn="snapshot $snapfile is missing"
  fi
  # A snapshot that exists and is not empty but holds no "pid start_time ..." line (for example
  # only its header) would make every process look new, so it counts as unusable as well.
  if (( have_base )) && (( base_lines == 0 )); then
    have_base=0
    diff_note="process diff: SKIPPED (snapshot $snapfile has no process lines)"
    snap_warn="snapshot $snapfile has no process lines"
  fi
  if [[ -n "$snap_warn" ]]; then
    echo "::warning title=leak-check::$snap_warn; the process diff (rule 3) is skipped, rules 1 and 2 still run"
  fi
fi

is_base() { [[ -n "${BASE[$1:${P_START[$1]:-}]:-}" ]]; }

# orphan PID: true when the parent chain of PID reaches pid 1 before a snapshot process, this
# script or its ancestors, or a parent outside this pid namespace (ppid 0).
orphan() {
  local q="${P_PPID[$1]:-0}" i
  for i in $(seq 1 64); do
    : "$i"
    if [[ "$q" == 1 ]]; then return 0; fi
    if [[ "$q" == 0 || -z "${P_PPID[$q]:-}" ]]; then return 1; fi
    if [[ -n "${MINE[$q]:-}" ]] || is_base "$q"; then return 1; fi
    q="${P_PPID[$q]}"
  done
  return 1
}

declare -A RULE=()
recheck_count=0
new_count=0
for pid in "${!P_COMM[@]}"; do
  [[ "$pid" == "$self" || -n "${MINE[$pid]:-}" ]] && continue
  # Our own subshells (command substitutions) have this script as parent and run bash.
  [[ "${P_PPID[$pid]}" == "$self" ]] && continue
  comm="${P_COMM[$pid]}"
  exe="$(readlink "/proc/$pid/exe" 2>/dev/null || true)"
  exe="${exe% (deleted)}"
  argv0="$(tr '\0' '\n' 2>/dev/null <"/proc/$pid/cmdline" | head -n 1 || true)"
  match=""
  # Rule 1: names and paths.
  for name in "${argv0##*/}" "${exe##*/}"; do
    [[ -z "$name" ]] && continue
    if [[ "$name" == *.test || "$name" == cdx ]]; then match="name $name"; fi
  done
  if [[ -z "$match" && -n "$exe" ]]; then
    if [[ "$exe" == */go-build* || "$exe" == "$tmp"/Test* || "$exe" == /tmp/Test* ]]; then match="test-temp executable"; fi
  fi
  if [[ -z "$match" && "$comm" == *.test ]]; then match="comm $comm"; fi
  isnew=1
  if (( have_base )) && is_base "$pid"; then isnew=0; fi
  if (( have_base && isnew )); then new_count=$((new_count + 1)); fi
  # Rule 2: crash reporters (any user) that are new, or any when there is no snapshot.
  if [[ -z "$match" && ( "$comm" == apport || "$comm" == apport-* || "$comm" == whoopsie || "$comm" == systemd-coredum* ) ]] && (( isnew )); then
    match="crash reporter $comm"; RULE[$pid]=recheck; recheck_count=$((recheck_count + 1))
  fi
  # Rule 3: new same-user orphans (only with a snapshot); kernel threads never count.
  if [[ -z "$match" ]] && (( have_base && isnew )) && [[ "${P_UID[$pid]}" == "$myuid" && "$pid" != 2 && "${P_PPID[$pid]}" != 2 ]] && orphan "$pid"; then
    match="new since snapshot, parent chain reaches pid 1"; RULE[$pid]=recheck; recheck_count=$((recheck_count + 1))
  fi
  [[ -n "$match" ]] || continue
  if [[ "${RULE[$pid]:-}" == recheck ]]; then
    RULE[$pid]="$match"
    continue
  fi
  args="$(tr '\0' ' ' 2>/dev/null <"/proc/$pid/cmdline" | head -c 200 || true)"
  hits+=("$(printf '%-7s %-7s %-7s %-7s %-5s %-16s %-40s %s  [%s]' "$pid" "${P_PPID[$pid]}" "${P_PGID[$pid]}" "${P_SID[$pid]}" "${P_STATE[$pid]}" "$comm" "${exe:-?}" "$args" "$match")")
done

# Rules 2 and 3: count a process only if it is still alive, with the same start time, 2 s later.
if (( recheck_count > 0 )); then
  sleep 2
  for pid in "${!RULE[@]}"; do
    [[ "$(proc_start "$pid")" == "${P_START[$pid]}" ]] || continue
    exe="$(readlink "/proc/$pid/exe" 2>/dev/null || true)"
    exe="${exe% (deleted)}"
    args="$(tr '\0' ' ' 2>/dev/null <"/proc/$pid/cmdline" | head -c 200 || true)"
    hits+=("$(printf '%-7s %-7s %-7s %-7s %-5s %-16s %-40s %s  [%s]' "$pid" "${P_PPID[$pid]}" "${P_PGID[$pid]}" "${P_SID[$pid]}" "${P_STATE[$pid]}" "${P_COMM[$pid]}" "${exe:-?}" "$args" "${RULE[$pid]}")")
  done
fi

if (( have_base )); then
  diff_note="$diff_note: $new_count new process(es) since the snapshot, $recheck_count flagged by rule 2 or 3 before the 2 s re-check"
fi

if (( ${#hits[@]} == 0 )); then
  echo "LEAK-CHECK PASS ($label): no surviving *.test, cdx, go-build or test-temp process; no new crash reporter; $diff_note"
  exit 0
fi

echo "LEAK-CHECK FAIL ($label): ${#hits[@]} test process(es) survived go test"
echo "($diff_note)"
printf '%-7s %-7s %-7s %-7s %-5s %-16s %-40s %s  [%s]\n' pid ppid pgid sid state comm executable argv match
printf '%s\n' "${hits[@]}"
if command -v ps >/dev/null 2>&1; then
  echo "----- ps forest -----"
  ps -eo pid,ppid,pgid,sid,stat,etimes,comm,args --forest 2>/dev/null | cut -c1-220 || true
fi
echo "::error title=leak-check::${#hits[@]} test process(es) survived go test ($label); see the table above"
exit 1
