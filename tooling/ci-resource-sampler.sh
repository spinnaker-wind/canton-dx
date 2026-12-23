#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# ci-resource-sampler.sh: a lightweight background recorder of machine resources for CI jobs
# (Refs: CI-RUNNER-KILLS). Several canton-dx jobs died mid-step with exit 143 and, in the go job,
# "The runner has received a shutdown signal". On GitHub-hosted runners that message commonly
# means the virtual machine ran out of memory or disk, or the runner agent stopped responding.
# The job logs did not show memory, disk or process counts, so those kills could not be
# explained. This script records them, so the next kill leaves evidence.
#
# USAGE (plain bash, coreutils, awk and df only; no new tool, no new action)
#   ci-resource-sampler.sh start FILE [INTERVAL_SECONDS]
#       Starts the sampler in the background and returns at once. Every INTERVAL_SECONDS
#       (default 30; a value that is not a whole number from 1 to 3600 is replaced by 30) it
#       appends one block to FILE: UTC time, load average, runnable and blocked task counts,
#       memory, swap, disk use of / and /tmp, the number of processes, the 5 processes with the
#       largest resident memory (RSS), and the whole user-space process tree with pid, ppid,
#       pgid (process group id), sid (session id), state, RSS and comm (the kernel's 15-byte
#       command name; never the command line, so no argument or secret is ever recorded).
#       It also writes one block at start and one last block when it is stopped.
#   ci-resource-sampler.sh stop FILE
#       Stops the sampler started for FILE, but only after checking that the recorded pid is
#       still that sampler loop (see "STOP IDENTITY CHECK" below). Then it prints the summary
#       lines of the recorded samples (everything but the process tree), the process tree of the
#       last two samples, and the kernel's out-of-memory or disk-full messages, with a clear note
#       when the kernel log cannot be read.
#       Always exits 0: the sampler only observes and must never change a job's verdict.
#
# HOW IT WORKS
#   * The loop runs in its own session (setsid), with stdin, stdout and stderr detached from the
#     step, so it never holds a step's output pipe open. A background process that keeps the pipe
#     open would make the runner wait for the step to finish.
#   * FILE.pid holds "<pid> <starttime>" of the loop. starttime is field 22 of /proc/PID/stat
#     (clock ticks since boot when the process started); a reused pid has a different starttime.
#   * The loop ends by itself after 3 hours, so a forgotten sampler cannot outlive the job. The
#     runner also removes leftover processes when the job ends.
#   * Everything is read from /proc, awk and df, so it also works in the bare ubuntu:24.04
#     container of quickstart-verify, where procps (ps, free) is not installed at job start.
#   * A value that cannot be read is recorded as "?" and never stops the loop.
#
# STOP IDENTITY CHECK (independent security review #390 LOW-1)
#   "stop" sends SIGTERM to the recorded pid only, never to a process group, and only when all of
#   these hold: the pid is a decimal number greater than 1; /proc/PID exists; its starttime equals
#   the recorded one (when one was recorded); and its command line is this script run as
#   "loop FILE ...". Otherwise it prints why and signals nothing. This stops a stale or rewritten
#   pid file from making "stop" signal an unrelated process that now holds the pid.
#
# PIPEFAIL (independent security review #390 LOW-3)
#   "set -o pipefail" makes a pipeline fail when any part fails, not only the last one. The kernel
#   log is read into a variable first, so "not readable" and "readable, no matching message" are
#   reported as two different notes.

set -u
set -o pipefail

# Page size in kB, used to turn the RSS field of /proc/PID/stat (counted in pages) into kB.
PAGE_KB=4
if ps_bytes="$(getconf PAGESIZE 2>/dev/null)" && [[ "$ps_bytes" =~ ^[0-9]+$ ]] && (( ps_bytes >= 1024 )); then
  PAGE_KB=$(( ps_bytes / 1024 ))
fi

# read_kb FILE KEY: print the value in kB of KEY in a /proc file such as /proc/meminfo, or "?".
read_kb() {
  awk -v k="$2" '$1 == k":" { print $2; found = 1 } END { if (!found) print "?" }' "$1" 2>/dev/null || echo "?"
}

# proc_starttime PID: print field 22 (starttime) of /proc/PID/stat, or nothing. The comm field
# (field 2) is in parentheses and may contain spaces or ")", so fields are counted from the last ")".
proc_starttime() {
  local line rest
  line="$(cat "/proc/$1/stat" 2>/dev/null)" || return 0
  rest="${line##*) }"
  awk '{ print $20 }' <<<"$rest" 2>/dev/null || true
}

# proc_table: print one line per user-space process: "pid ppid pgid sid state rss_kb comm".
# Kernel threads (pid 2 and its children) are left out and counted on a final "#kthreads N" line.
# cat (not awk on the file list) is used so a process that exits mid-walk is skipped, not fatal.
proc_table() {
  cat /proc/[0-9]*/stat 2>/dev/null | awk -v pk="$PAGE_KB" '
    {
      line = $0
      i = index(line, "(")
      j = 0
      for (p = length(line); p > 0; p--) if (substr(line, p, 1) == ")") { j = p; break }
      if (i == 0 || j == 0) next
      pid = substr(line, 1, i - 2); comm = substr(line, i + 1, j - i - 1)
      n = split(substr(line, j + 2), f, " ")
      # f[1] state, f[2] ppid, f[3] pgrp, f[4] session, f[22] rss in pages (stat fields 3..24).
      if (pid == 2 || f[2] == 2) { kt++; next }
      gsub(/[ \t]/, "_", comm)
      printf "%s %s %s %s %s %s %s\n", pid, f[2], f[3], f[4], f[1], f[22] * pk, comm
    }
    END { printf "#kthreads %d\n", kt }'
}

# print_tree: read proc_table lines on stdin and print them as a tree (depth-first from the
# processes whose parent is not in the table), each line prefixed with "ps " and indented by depth.
print_tree() {
  awk '
    /^#/ { next }
    { n++; P[n] = $1; PP[$1] = $2; L[$1] = $0; seen[$1] = 1 }
    END {
      for (k = 1; k <= n; k++) { c = PP[P[k]]; kids[c] = kids[c] " " P[k] }
      printf "ps %-24s %7s %7s %7s %-5s %9s %s\n", "pid", "ppid", "pgid", "sid", "state", "rss_kb", "comm"
      for (k = 1; k <= n; k++) if (!(PP[P[k]] in seen)) walk(P[k], 0)
    }
    function walk(p, d,    m, a, q, ind, x) {
      if (d > 40 || done[p]++) return
      split(L[p], x, " ")
      ind = ""; for (q = 0; q < d; q++) ind = ind ". "
      printf "ps %-24s %7s %7s %7s %-5s %9s %s\n", ind x[1], x[2], x[3], x[4], x[5], x[6], x[7]
      m = split(kids[p], a, " ")
      for (q = 1; q <= m; q++) walk(a[q], d + 1)
    }'
}

# sample FILE: append one block describing the machine right now.
sample() {
  local out="$1" tab
  tab="$(proc_table)"
  {
    printf '=== %s\n' "$(date -u +%FT%TZ)"
    # /proc/loadavg: 1, 5 and 15 minute load averages, then runnable/total scheduling entities.
    printf 'load %s\n' "$(cut -d' ' -f1-4 /proc/loadavg 2>/dev/null || echo '?')"
    printf 'procs_running=%s procs_blocked=%s\n' \
      "$(awk '$1 == "procs_running" { print $2 }' /proc/stat 2>/dev/null || echo '?')" \
      "$(awk '$1 == "procs_blocked" { print $2 }' /proc/stat 2>/dev/null || echo '?')"
    printf 'mem_total_kb=%s mem_available_kb=%s swap_total_kb=%s swap_free_kb=%s\n' \
      "$(read_kb /proc/meminfo MemTotal)" "$(read_kb /proc/meminfo MemAvailable)" \
      "$(read_kb /proc/meminfo SwapTotal)" "$(read_kb /proc/meminfo SwapFree)"
    # df -Pk: POSIX output in 1024-byte blocks: filesystem, blocks, used, available, use%, mount.
    df -Pk / /tmp 2>/dev/null | awk 'NR > 1 && !seen[$6]++ { printf "disk %s used_kb=%s avail_kb=%s use=%s\n", $6, $3, $4, $5 }'
    printf 'processes=%s kernel_threads=%s\n' \
      "$(grep -vc '^#' <<<"$tab" || true)" "$(awk '$1 == "#kthreads" { print $2 }' <<<"$tab")"
    grep -v '^#' <<<"$tab" | sort -k6,6 -rn | head -n 5 | while read -r pid _ pgid sid _ rss comm; do
      printf 'top_rss rss_kb=%s pid=%s pgid=%s sid=%s comm=%s\n' "$rss" "$pid" "$pgid" "$sid" "$comm"
    done
    print_tree <<<"$tab"
  } >>"$out" 2>/dev/null
  return 0
}

# kernel_log_report: print kernel out-of-memory and disk-full messages, or a note saying the
# kernel log was read and had none, or a note saying it could not be read at all.
kernel_log_report() {
  local klog how="" matches
  if klog="$(dmesg 2>/dev/null)"; then
    how="dmesg"
  elif command -v sudo >/dev/null 2>&1 && klog="$(sudo -n dmesg 2>/dev/null)"; then
    how="sudo -n dmesg"
  fi
  if [[ -z "$how" ]]; then
    echo "(kernel log not readable: dmesg failed and there is no passwordless sudo, for example in a container)"
    return 0
  fi
  # grep exits 1 when nothing matches; under pipefail that is not an error here.
  matches="$(grep -Ei 'out of memory|oom-kill|oom_reaper|killed process|no space left' <<<"$klog" | tail -n 20 || true)"
  if [[ -n "$matches" ]]; then
    printf '%s\n' "$matches"
  else
    echo "(kernel log read with ${how}: no out-of-memory or disk-full messages)"
  fi
}

case "${1:-}" in
  start)
    out="${2:?start needs FILE}"
    interval="${3:-30}"
    if ! [[ "$interval" =~ ^[0-9]+$ ]] || (( 10#$interval < 1 || 10#$interval > 3600 )); then
      echo "resource sampler: interval '${interval}' is not a whole number from 1 to 3600; using 30"
      interval=30
    fi
    mkdir -p "$(dirname "$out")" 2>/dev/null || true
    : >"$out"
    setsid bash "$0" loop "$out" "$interval" </dev/null >/dev/null 2>&1 &
    pid=$!
    printf '%s %s\n' "$pid" "$(proc_starttime "$pid")" >"$out.pid"
    echo "resource sampler started: $out (every ${interval}s, pid ${pid})"
    ;;
  loop)
    # Internal: the detached loop.
    out="$2"; interval="$3"
    sp=""   # pid of the current background sleep, or "" when none is running
    trap '[[ -n "$sp" ]] && kill "$sp" 2>/dev/null; sample "$out"; exit 0' TERM INT
    started="$(cut -d' ' -f1 /proc/uptime | cut -d. -f1)"
    sample "$out"
    while :; do
      # Background sleep + wait, so SIGTERM is handled at once instead of after the sleep. The
      # trap stops that sleep too (our own child, by its pid), so the runner finds no orphan
      # sleep at job end (independent security review #390 INFO-2).
      sleep "$interval" &
      sp=$!
      wait "$sp"
      sp=""
      now="$(cut -d' ' -f1 /proc/uptime | cut -d. -f1)"
      (( now - started < 10800 )) || break
      sample "$out"
    done
    sample "$out"
    ;;
  stop)
    out="${2:?stop needs FILE}"
    if [[ -s "$out.pid" ]]; then
      pid=""; st=""
      read -r pid st <"$out.pid" || true
      why=""
      if ! [[ "$pid" =~ ^[0-9]+$ ]] || (( 10#$pid <= 1 )); then
        why="recorded pid '${pid}' is not a number greater than 1"
      elif [[ ! -d "/proc/$pid" ]]; then
        why="pid ${pid} is no longer running"
      elif [[ -n "$st" && "$(proc_starttime "$pid")" != "$st" ]]; then
        why="pid ${pid} has a different start time than the recorded sampler (pid reused)"
      else
        # argv of the loop is: bash, this script, "loop", FILE, INTERVAL.
        argv=()
        mapfile -t argv < <(tr '\0' '\n' <"/proc/$pid/cmdline" 2>/dev/null)
        if (( ${#argv[@]} < 4 )) || [[ "${argv[1]##*/}" != "ci-resource-sampler.sh" || "${argv[2]}" != "loop" || "${argv[3]}" != "$out" ]]; then
          why="pid ${pid} is not this sampler's loop for ${out}"
        fi
      fi
      if [[ -z "$why" ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        # Give the loop a moment to write its last block.
        for _ in 1 2 3 4 5 6 7 8 9 10; do kill -0 "$pid" 2>/dev/null || break; sleep 0.2; done
      else
        echo "resource sampler: not signalling: ${why}"
      fi
      rm -f "$out.pid"
    fi
    echo "===== resource sampler: summary of every sample in $out (process trees left out) ====="
    if [[ -s "$out" ]]; then
      grep -v '^ps ' "$out" | tail -n 400 || true
      echo "===== resource sampler: process tree (pid/ppid/pgid/sid) of the last two samples ====="
      awk '/^=== / { b++ } { blk[b] = blk[b] $0 "\n" } END { if (b > 1) printf "%s", blk[b - 1]; printf "%s", blk[b] }' "$out" | grep -E '^(=== |ps )' || true
    else
      echo "(no samples recorded)"
    fi
    echo "===== kernel OOM / disk messages ====="
    kernel_log_report
    exit 0
    ;;
  *)
    echo "usage: $0 start FILE [INTERVAL_SECONDS] | stop FILE" >&2
    exit 2
    ;;
esac
