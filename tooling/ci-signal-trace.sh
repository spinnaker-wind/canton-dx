#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# ci-signal-trace.sh: job-start process identity log and a kernel-level signal-sender trace for
# GitHub-hosted CI jobs (Refs: CI-RUNNER-KILLS, council 2026-12-16 Fix 5).
#
# WHY
#   CI steps died with exit 143 (SIGTERM) and go jobs saw "The runner has received a shutdown
#   signal". The job logs could not say WHO sent the signal. This script records, in the kernel,
#   every SIGHUP, SIGINT, SIGQUIT, SIGABRT, SIGKILL and SIGTERM that is generated during the job,
#   with the sending task and the target task, and prints them at the end of the job. A sender
#   that is bash running ci.sh points at ci.sh (for example reap_run); a sender that is cdx or a
#   *.test binary points at the Go code or its tests; a sender that is the runner, systemd or
#   another host agent points at the runner or host (hypothesis H3).
#
# HOW (no package is installed; nothing new is downloaded)
#   The Linux kernel's own trace facility (ftrace, mounted as tracefs at /sys/kernel/tracing) is
#   used through two private trace "instances" (directories under instances/, each with its own
#   ring buffer, so nothing else that uses tracing is disturbed):
#     cdx-sig      signal/signal_generate (every generated signal: sender = the task writing the
#                  event, target = comm/pid fields), filtered in the kernel to signal numbers
#                  1, 2, 3, 6, 9 and 15, plus the entry of the kill, tkill, tgkill,
#                  pidfd_send_signal, rt_sigqueueinfo and rt_tgsigqueueinfo system calls with the
#                  same filter (these show a negative or zero pid argument, that is a
#                  process-group or broadcast kill, directly).
#     cdx-lineage  sched/sched_process_fork and sched/sched_process_exec (who started whom, and
#                  which program each pid runs), so a sender pid can be traced to its ancestors
#                  even after it has exited.
#   Writing to tracefs needs root. On a GitHub-hosted runner the job user has passwordless sudo,
#   so the script re-runs itself with "sudo -n". Without root (for example inside the
#   quickstart-verify container, where tracefs is not mounted and sudo is absent) it prints why
#   the trace is unavailable and exits 0.
#
# USAGE
#   ci-signal-trace.sh jobinfo FILE   print (and save to FILE) the pid, ppid, pgid and sid of this
#                                     step's shell and all its ancestors, and of every
#                                     Runner.Worker and Runner.Listener process that is visible
#   ci-signal-trace.sh start          create the two instances and start tracing
#   ci-signal-trace.sh stop [FILE]    stop tracing, print a summary (counts by sender, target
#                                     and signal), every record that looks dangerous (a negative
#                                     or zero pid in a kill system call, or a target that is the
#                                     runner or one of the pids saved by jobinfo FILE), the
#                                     ancestry of every SIGTERM/SIGKILL sender, and the last raw
#                                     records; then remove the instances
#   Every command always exits 0: this is a diagnostic and must never change a job's verdict.
#   It only reads and writes tracefs files; it never sends a signal to any process.

set -u
set -o pipefail

cmd="${1:-}"
shift || true

SIGS_FILTER='sig == 1 || sig == 2 || sig == 3 || sig == 6 || sig == 9 || sig == 15'
SIG_INSTANCE=cdx-sig
LIN_INSTANCE=cdx-lineage

# stat_line PID: print "pid=<pid> ppid=<ppid> pgid=<pgid> sid=<sid> comm=<comm>" from
# /proc/PID/stat, or nothing if PID is gone. Fields are counted from the last ")", because the
# comm field may contain spaces or ")".
stat_line() {
  local line rest comm
  line="$(cat "/proc/$1/stat" 2>/dev/null)" || return 0
  rest="${line##*) }"
  comm="${line#*(}"; comm="${comm%) *}"
  awk -v p="$1" -v c="$comm" '{ printf "pid=%s ppid=%s pgid=%s sid=%s comm=%s\n", p, $2, $3, $4, c }' <<<"$rest"
}

jobinfo() {
  local file="${1:-/dev/null}" p depth=0 d c
  {
    echo "===== job-start process identity (Refs: CI-RUNNER-KILLS, Fix 5) ====="
    echo "time=$(date -u +%FT%TZ) uid=$(id -u) pid_namespace=$(readlink /proc/self/ns/pid 2>/dev/null || echo '?') pid1_comm=$(cat /proc/1/comm 2>/dev/null || echo '?')"
    echo "this script:      $(stat_line "$$")"
    echo "step shell:       $(stat_line "$PPID")"
    echo "ancestors of the step shell, nearest first:"
    # Field 2 after the last ")" of /proc/PID/stat is the parent pid (ppid).
    p="$(sed 's/.*) //' "/proc/$PPID/stat" 2>/dev/null | awk '{ print $2 }' || true)"
    while [[ "$p" =~ ^[0-9]+$ ]] && (( p > 0 && depth < 30 )); do
      echo "  $(stat_line "$p")"
      p="$(sed 's/.*) //' "/proc/$p/stat" 2>/dev/null | awk '{ print $2 }' || true)"
      depth=$((depth + 1))
    done
    echo "runner processes visible from here:"
    local found=0
    for d in /proc/[0-9]*; do
      c="$(cat "$d/comm" 2>/dev/null || true)"
      case "$c" in
        Runner.Worker|Runner.Listener|provjobd|hosted-compute-*)
          echo "  $(stat_line "${d#/proc/}")"; found=1 ;;
      esac
    done
    (( found )) || echo "  (none visible: this step runs in a separate pid namespace, for example a container job)"
  } | tee "$file" 2>/dev/null || true
  return 0
}

# need_root CMD ARGS...: re-run this script as root with sudo -n, or report unavailable.
need_root() {
  if [[ "$(id -u)" == "0" ]]; then return 0; fi
  if command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    exec sudo -n bash "$0" "$@"
  fi
  echo "signal trace: UNAVAILABLE (not root and no passwordless sudo; for example a container job)"
  exit 0
}

# tracefs_dir: print the tracefs mount point, mounting it if needed, or nothing.
tracefs_dir() {
  local t
  for t in /sys/kernel/tracing /sys/kernel/debug/tracing; do
    if [[ -d "$t/instances" ]]; then printf '%s' "$t"; return 0; fi
  done
  if [[ -d /sys/kernel/tracing ]] && mount -t tracefs nodev /sys/kernel/tracing 2>/dev/null && [[ -d /sys/kernel/tracing/instances ]]; then
    printf '%s' /sys/kernel/tracing; return 0
  fi
  return 0
}

# put FILE VALUE: write VALUE to a tracefs FILE; return non-zero on failure.
put() { printf '%s\n' "$2" >"$1" 2>/dev/null; }

# enable_event INSTANCE_DIR EVENT [FILTER]: enable one trace event, with an in-kernel filter.
# An event whose filter cannot be set is NOT enabled unfiltered (signal_generate without the
# filter would record every SIGCHLD and every Go runtime SIGURG and flood the buffer).
enable_event() {
  local dir="$1/events/$2"
  if [[ ! -d "$dir" ]]; then echo "signal trace: event $2 not available on this kernel"; return 0; fi
  if [[ -n "${3:-}" ]] && ! put "$dir/filter" "$3"; then
    echo "signal trace: event $2: filter refused; not enabled"; return 0
  fi
  if put "$dir/enable" 1; then echo "signal trace: enabled $2$([[ -n "${3:-}" ]] && echo " (filter: $3)")"; else echo "signal trace: event $2 could not be enabled"; fi
}

start() {
  need_root start
  local t s l ev
  t="$(tracefs_dir)"
  if [[ -z "$t" ]]; then echo "signal trace: UNAVAILABLE (tracefs not mounted and cannot be mounted)"; return 0; fi
  s="$t/instances/$SIG_INSTANCE"; l="$t/instances/$LIN_INSTANCE"
  # A fresh hosted VM has no such instance; remove a leftover one (same name, ours) first.
  rmdir "$s" "$l" 2>/dev/null || true
  if ! mkdir "$s" 2>/dev/null; then echo "signal trace: UNAVAILABLE (cannot create trace instance $s)"; return 0; fi
  put "$s/buffer_size_kb" 2048 || true
  put "$s/options/record-tgid" 1 || true
  put "$s/tracing_on" 0 || true
  enable_event "$s" signal/signal_generate "$SIGS_FILTER"
  for ev in kill tkill tgkill pidfd_send_signal rt_sigqueueinfo rt_tgsigqueueinfo; do
    enable_event "$s" "syscalls/sys_enter_$ev" "$SIGS_FILTER"
  done
  put "$s/tracing_on" 1 || true
  if mkdir "$l" 2>/dev/null; then
    put "$l/buffer_size_kb" 4096 || true
    put "$l/tracing_on" 0 || true
    enable_event "$l" sched/sched_process_fork
    enable_event "$l" sched/sched_process_exec
    put "$l/tracing_on" 1 || true
  else
    echo "signal trace: lineage instance could not be created; senders will have no ancestry"
  fi
  echo "signal trace: STARTED at $(date -u +%FT%TZ) in $t/instances ($SIG_INSTANCE, $LIN_INSTANCE)"
  return 0
}

stop() {
  need_root stop "$@"
  local jobfile="${1:-}" t s l sigf linf
  echo "===== signal-sender trace (Refs: CI-RUNNER-KILLS, Fix 5) ====="
  t="$(tracefs_dir)"
  s="$t/instances/$SIG_INSTANCE"; l="$t/instances/$LIN_INSTANCE"
  if [[ -z "$t" || ! -d "$s" ]]; then echo "signal trace: not running (it was unavailable at start)"; return 0; fi
  put "$s/tracing_on" 0 || true
  [[ -d "$l" ]] && { put "$l/tracing_on" 0 || true; }
  sigf="$(mktemp)"; linf="$(mktemp)"
  grep -v '^#' "$s/trace" >"$sigf" 2>/dev/null || true
  [[ -d "$l" ]] && { grep -v '^#' "$l/trace" >"$linf" 2>/dev/null || true; }
  echo "records: signal=$(wc -l <"$sigf") lineage=$(wc -l <"$linf")"
  # Record timestamps are seconds since boot (the default "local" trace clock); this line maps them to UTC.
  echo "time base: record time $(cut -d' ' -f1 /proc/uptime) s since boot = $(date -u +%FT%T.%NZ)"
  echo "ring-buffer overruns (lost oldest records), signal instance: $(cat "$s"/per_cpu/cpu*/stats 2>/dev/null | awk '$1 == "overrun:" { n += $2 } END { print n + 0 }')$([[ -d "$l" ]] && echo ", lineage instance: $(cat "$l"/per_cpu/cpu*/stats 2>/dev/null | awk '$1 == "overrun:" { n += $2 } END { print n + 0 }')")"
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$sigf" "$linf" "$jobfile" <<'PY' || { echo "(summary failed; last raw records follow)"; tail -n 300 "$sigf"; }
import collections, re, sys

sigf, linf, jobf = sys.argv[1], sys.argv[2], sys.argv[3]
NAMES = {1: "SIGHUP", 2: "SIGINT", 3: "SIGQUIT", 6: "SIGABRT", 9: "SIGKILL", 15: "SIGTERM"}
# ftrace line: "<comm>-<tid> (<tgid>) [cpu] flags timestamp: event: fields" for trace events and
# "... timestamp: sys_kill(pid: <hex>, sig: <hex>)" for syscall events; (<tgid>) only with record-tgid.
HEAD = re.compile(r"^\s*(?P<comm>.*?)-(?P<tid>\d+)\s+(?:\(\s*(?P<tgid>[-\d]+)\)\s+)?\[\d+\]\s+\S+\s+(?P<ts>[\d.]+):\s+(?P<ev>\w+)(?::\s*|\()(?P<rest>.*)$")

def hexint(s):
    # Syscall tracepoints print each argument as unsigned 64-bit hex: "0x2bc3", or, on newer
    # kernels, a bare digit for values below 10 ("9"). Both parse as base 16. Turn the unsigned
    # value back into a signed int, so kill(-PGID) shows as a negative pid.
    v = int(s, 16)
    return v - (1 << 64) if v >= (1 << 63) else v

watch = {}
try:
    for line in open(jobf, errors="replace"):
        for m in re.finditer(r"pid=(\d+) ppid=\d+ pgid=\d+ sid=\d+ comm=(\S+)", line):
            watch[int(m.group(1))] = m.group(2)
except OSError:
    pass

# Lineage: tid -> (parent tid, parent comm, child comm) from fork; tid -> exec filename.
parent, execs = {}, collections.defaultdict(list)
for line in open(linf, errors="replace"):
    m = HEAD.match(line)
    if not m:
        continue
    r = m.group("rest")
    if m.group("ev") == "sched_process_fork":
        f = dict(re.findall(r"(\w+)=(\S+)", r))
        try:
            parent[int(f["child_pid"])] = (int(f["pid"]), f.get("comm", "?"), f.get("child_comm", "?"))
        except (KeyError, ValueError):
            pass
    elif m.group("ev") == "sched_process_exec":
        f = re.search(r"filename=(\S+) pid=(\d+)", r)
        if f:
            execs[int(f.group(2))].append(f.group(1))

def name_of(comm, tid):
    # ftrace prints "<...>" when the sender's comm was not cached; use the lineage records instead.
    if comm and comm != "<...>":
        return comm
    ex = execs.get(tid)
    if ex:
        return ex[-1].rsplit("/", 1)[-1]
    p = parent.get(tid)
    return p[2] if p else "<...>"

def ancestry(tid):
    out, seen = [], set()
    while tid and tid not in seen and len(out) < 10:
        seen.add(tid)
        ex = execs.get(tid)
        p = parent.get(tid)
        out.append("%d(%s%s)" % (tid, p[2] if p else "?", (" exec " + ex[-1]) if ex else ""))
        if not p:
            break
        tid = p[0]
    return " <- ".join(out)

gen, sysc, bad = [], [], []
for line in open(sigf, errors="replace"):
    m = HEAD.match(line)
    if not m:
        continue
    ev, r = m.group("ev"), m.group("rest")
    sender = "%s-%s" % (name_of(m.group("comm"), int(m.group("tid"))), m.group("tid"))
    if ev == "signal_generate":
        f = dict(re.findall(r"(\w+)=(\S+)", r))
        try:
            sig, tpid = int(f["sig"]), int(f["pid"])
        except (KeyError, ValueError):
            continue
        rec = (m.group("ts"), sender, int(m.group("tid")), sig, f.get("comm", "?"), tpid, f.get("grp", "?"), f.get("res", "?"))
        gen.append(rec)
        if tpid in watch or f.get("comm", "").startswith("Runner."):
            bad.append("TARGET-IS-STEP-OR-RUNNER %s %s -> %s[%d] %s grp=%s res=%s" % (rec[0], sender, rec[4], tpid, NAMES.get(sig, sig), rec[6], rec[7]))
    elif ev.startswith("sys_"):
        args = dict((k, hexint(v)) for k, v in re.findall(r"(\w+): (0x[0-9a-fA-F]+|[0-9a-fA-F]+)", r))
        sysc.append((m.group("ts"), sender, ev, args))
        target = args.get("pid", args.get("tgid"))
        if ev == "sys_kill" and target is not None and target <= 0:
            what = "BROADCAST kill(-1)" if target == -1 else ("OWN-GROUP kill(0)" if target == 0 else "GROUP kill(-%d)" % -target)
            bad.append("%s %s %s sig=%s ancestry: %s" % (what, m.group("ts"), sender, NAMES.get(args.get("sig"), args.get("sig")), ancestry(int(m.group("tid")))))

print("watched pids from the job-start log: %s" % (", ".join("%d(%s)" % kv for kv in sorted(watch.items())) or "none"))
print("--- counts by sender comm -> target comm, signal (signal_generate) ---")
cnt = collections.Counter((g[1].rsplit("-", 1)[0], g[4], NAMES.get(g[3], g[3])) for g in gen)
for (s, t, sig), n in cnt.most_common(60):
    print("%6d  %-20s -> %-20s %s" % (n, s, t, sig))
print("--- counts of signalling system calls (syscall, sender comm, signal) ---")
cnt2 = collections.Counter((c[2], c[1].rsplit("-", 1)[0], NAMES.get(c[3].get("sig"), c[3].get("sig"))) for c in sysc)
for (e, s, sig), n in cnt2.most_common(40):
    print("%6d  %-22s %-20s %s" % (n, e, s, sig))
print("--- DANGEROUS: group/broadcast kills and signals to the step shell or the runner (%d) ---" % len(bad))
for b in bad[:300]:
    print(b)
print("--- ancestry of every SIGTERM/SIGKILL sender (pid(comm exec file) <- parent ...) ---")
done = set()
for g in gen:
    if g[3] in (9, 15) and g[2] not in done and len(done) < 60:
        done.add(g[2])
        print("%s: %s" % (g[1], ancestry(g[2])))
print("--- last 100 signalling system calls: time sender syscall decoded-arguments ---")
for c in sysc[-100:]:
    print("%s %s %s %s" % (c[0], c[1], c[2], " ".join("%s=%s" % (k, NAMES.get(v, v) if k == "sig" else v) for k, v in c[3].items())))
print("--- last 200 SIGTERM/SIGKILL/SIGINT/SIGHUP/SIGQUIT/SIGABRT records: time sender -> target[pid] signal grp res ---")
for g in gen[-200:]:
    print("%s %s -> %s[%d] %s grp=%s res=%s" % (g[0], g[1], g[4], g[5], NAMES.get(g[3], g[3]), g[6], g[7]))
PY
  else
    echo "(python3 not found; last raw records follow)"
    tail -n 300 "$sigf"
  fi
  rm -f "$sigf" "$linf"
  rmdir "$s" 2>/dev/null || true
  [[ -d "$l" ]] && { rmdir "$l" 2>/dev/null || true; }
  echo "signal trace: STOPPED at $(date -u +%FT%TZ)"
  return 0
}

case "$cmd" in
  jobinfo) jobinfo "$@" ;;
  start) start ;;
  stop) stop "$@" ;;
  *) echo "usage: $0 jobinfo FILE | start | stop [JOBINFO_FILE]" >&2; exit 0 ;;
esac
exit 0
