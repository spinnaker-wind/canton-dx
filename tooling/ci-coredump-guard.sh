#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# ci-coredump-guard.sh: keep the core dumps of a CI job from starting one crash-reporter process
# per crash (Refs: Fix5-apport, CI-RUNNER-KILLS).
#
# WHY
#   On the GitHub-hosted ubuntu-24.04 runners kernel.core_pattern is a pipe to Ubuntu's crash
#   reporter ("|/usr/share/apport/apport ..."). For a pipe pattern the kernel starts the helper
#   for EVERY core-dumping death (SIGSYS, SIGSEGV, SIGABRT, SIGQUIT, ...) and ignores RLIMIT_CORE
#   (fs/coredump.c: only the special limit 1 stops a pipe dump), so "ulimit -c 0" does not help.
#   The kernel-run tests of internal/confine kill dozens of helper processes by SIGSYS on purpose;
#   on the hosted runner each death started an apport process of about 100 MB, 23 to 35 at a
#   time, with load about 97, free memory about 250 MB and swap about 3 GB for about 4 minutes.
#   The first line of defence is in the test helper itself (confinehelper makes itself
#   non-dumpable, so do_coredump returns before it looks at core_pattern). This script is the
#   second, runner-wide line: it replaces a PIPE core_pattern with "/dev/null" for the rest of
#   the job. With "/dev/null" no helper process is ever started, and no core file is written
#   either: when RLIMIT_CORE is 0 the kernel stops before opening anything, and otherwise it
#   opens /dev/null, sees that it is not a regular file and gives up (fs/coredump.c, S_ISREG).
#   A crash still ends the process with the same signal, and the job log still shows it.
#
# WHAT IT CHANGES
#   Only kernel.core_pattern, only when it starts with "|", only as root or through "sudo -n"
#   (passwordless sudo exists on the hosted runners). It does not stop or disable the apport
#   service and installs nothing. The GitHub-hosted VM is discarded after the job, so nothing
#   needs to be undone there; "restore" writes the saved value back on a long-lived machine.
#   When it cannot write (no root and no passwordless sudo, or /proc/sys read-only as inside the
#   quickstart-verify container) it prints UNAVAILABLE and changes nothing. It is never run by
#   ci.sh, so it never touches a developer machine.
#
# USAGE (start, report and an unknown command print what they saw and exit 0; they never fail
# the job. restore and selftest exit non-zero when they refuse or fail; restore is never run by CI)
#   ci-coredump-guard.sh start [STATEFILE]   log kernel.core_pattern, fs.suid_dumpable,
#                                            kernel.core_pipe_limit, "ulimit -c" (soft/hard), the
#                                            apport service state and the number of files in
#                                            /var/crash; save the pattern to STATEFILE; then, if
#                                            the pattern is a pipe, write "/dev/null" and read it
#                                            back (ACTIVE, or UNAVAILABLE with the reason).
#   ci-coredump-guard.sh report [STATEFILE]  log the same values again and the /var/crash change.
#   ci-coredump-guard.sh restore STATEFILE   write the saved pattern back (long-lived machines).
#                                            STATEFILE is required: there is no default. restore
#                                            refuses (prints REFUSED, writes nothing, exits 1) a
#                                            STATEFILE that is a symbolic link, is not a regular
#                                            file, is not owned by the effective user, or is
#                                            group- or world-writable, and a saved value that is
#                                            not a plain core_pattern (see "restore" below). A
#                                            missing STATEFILE argument is a usage error (exit 2).
#   ci-coredump-guard.sh selftest            run the restore checks on planted state files in a
#                                            scratch directory (never touches core_pattern);
#                                            prints PASS and exits 0, or FAIL and exits 1.
#   CDX_COREDUMP_GUARD_DRYRUN=1              print what start or restore would write; write nothing.
#   CDX_COREDUMP_GUARD_FILE=PATH             test hook: act on PATH instead of core_pattern.

set -u
set -o pipefail

cmd="${1:-}"
state="${2:-${RUNNER_TEMP:-/tmp}/cdx-coredump-guard.state}"
# CDX_COREDUMP_GUARD_FILE is a test hook only: a scratch file that stands in for core_pattern.
cp_file="${CDX_COREDUMP_GUARD_FILE:-/proc/sys/kernel/core_pattern}"
new_pattern=/dev/null

readv() { cat "$1" 2>/dev/null || echo "?"; }
crash_count() { { find /var/crash -mindepth 1 -maxdepth 1 2>/dev/null || true; } | wc -l | tr -d ' '; }

show() {
  echo "coredump-guard ($1): kernel $(uname -r 2>/dev/null || echo ?)"
  echo "  kernel.core_pattern    = $(readv "$cp_file")"
  echo "  fs.suid_dumpable       = $(readv /proc/sys/fs/suid_dumpable)"
  echo "  kernel.core_pipe_limit = $(readv /proc/sys/kernel/core_pipe_limit)"
  echo "  ulimit -c soft/hard    = $(ulimit -S -c 2>/dev/null || echo ?)/$(ulimit -H -c 2>/dev/null || echo ?)"
  if command -v systemctl >/dev/null 2>&1; then
    echo "  apport.service         = $(systemctl is-active apport.service 2>/dev/null || true)"
  else
    echo "  apport.service         = ? (no systemctl)"
  fi
  echo "  /var/crash entries     = $(crash_count)"
}

# write_pattern VALUE: write VALUE to kernel.core_pattern as root or through sudo -n.
write_pattern() {
  if [[ "${CDX_COREDUMP_GUARD_DRYRUN:-}" == 1 ]]; then
    echo "  DRYRUN: would write '$1' to $cp_file"
    return 1
  fi
  if [[ "$EUID" == 0 ]]; then
    printf '%s\n' "$1" 2>/dev/null >"$cp_file"
  elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    printf '%s\n' "$1" | sudo -n tee "$cp_file" >/dev/null 2>&1
  else
    return 2
  fi
}

# selftest: planted failing twins and the happy path of "restore" (independent security review #401 LOW-2).
# It works only on scratch files: CDX_COREDUMP_GUARD_FILE points at a scratch file that stands in
# for kernel.core_pattern, so the real core_pattern is never written.
# Each case runs "restore" in a child bash and checks the exit status, the message and whether
# the stand-in changed. Prints one line per case, then PASS (exit 0) or FAIL (exit 1).
guard_selftest() {
  local self="$1" dir st cp bad=0 n=0 out rc
  local apport='|/usr/share/apport/apport -p%p -s%s -c%c -d%d -P%P -u%u -g%g -- %E'
  local sysd='|/usr/lib/systemd/systemd-coredump %P %u %g %s %t 9223372036854775808 %h %d'
  dir="$(mktemp -d "${TMPDIR:-/tmp}/cdx-coredump-guard-selftest-XXXXXX")" || return 1
  st="$dir/state"; cp="$dir/core_pattern"

  # fresh: reset the stand-in core_pattern to "/dev/null" and write a valid state file $st
  # (first line = the apport pipe, second line = a /var/crash count), mode 0600.
  fresh() {
    rm -rf "$st" "$dir/real"
    printf '%s\n' /dev/null >"$cp"
    printf '%s\n%s\n' "$apport" 0 >"$st"
    chmod 600 "$st"
  }
  # expect WANT_RC WANT_TEXT CHANGED LABEL -- ARGS...
  #   WANT_RC    expected exit status of the guard
  #   WANT_TEXT  text that must appear in its output
  #   CHANGED    yes = the stand-in must hold the apport pipe afterwards; no = still /dev/null
  expect() {
    local want_rc="$1" want_text="$2" changed="$3" label="$4" after ok=1; shift 4
    n=$((n + 1))
    rc=0
    out="$(CDX_COREDUMP_GUARD_FILE="$cp" bash "$self" "$@" 2>&1)" || rc=$?
    after="$(cat "$cp")"
    [[ "$rc" == "$want_rc" && "$out" == *"$want_text"* ]] || ok=0
    if [[ "$changed" == yes ]]; then [[ "$after" == "$apport" ]] || ok=0; else [[ "$after" == /dev/null ]] || ok=0; fi
    if (( ok )); then
      echo "coredump-guard-selftest ok: $label (rc=$rc)"
    else
      bad=$((bad + 1))
      echo "coredump-guard-selftest FAIL: $label (rc=$rc, want rc=$want_rc and '$want_text'; stand-in afterwards '$after')"
      printf '%s\n' "$out" | sed 's/^/    /'
    fi
  }
  # expect_value WANT_VALUE LABEL: restore $st and check that the stand-in then holds WANT_VALUE.
  expect_value() {
    n=$((n + 1))
    rc=0
    out="$(CDX_COREDUMP_GUARD_FILE="$cp" bash "$self" restore "$st" 2>&1)" || rc=$?
    if [[ "$rc" == 0 && "$(cat "$cp")" == "$1" ]]; then
      echo "coredump-guard-selftest ok: $2 (rc=$rc)"
    else
      bad=$((bad + 1)); echo "coredump-guard-selftest FAIL: $2 (rc=$rc, stand-in '$(cat "$cp")')"
    fi
  }

  # Happy path: start saves the pipe pattern into a new mode 0600 state file, then restore
  # writes exactly that value back.
  rm -rf "$st"; printf '%s\n' "$apport" >"$cp"
  CDX_COREDUMP_GUARD_FILE="$cp" bash "$self" start "$st" >/dev/null 2>&1
  n=$((n + 1))
  if [[ "$(cat "$cp")" == /dev/null && "$(sed -n 1p "$st")" == "$apport" && "$(stat -c %a "$st")" == 600 ]]; then
    echo "coredump-guard-selftest ok: start saved the pipe pattern and created the state file with mode 600"
  else
    bad=$((bad + 1)); echo "coredump-guard-selftest FAIL: start did not save the pattern into a mode 600 state file (stand-in '$(cat "$cp")', mode $(stat -c %a "$st" 2>/dev/null))"
  fi
  expect 0 "RESTORED" yes "happy path: restore writes back the exact recorded value" restore "$st"

  fresh; printf '%s\n%s\n' "$sysd" 0 >"$st"
  expect_value "$sysd" "happy path: restore writes back a recorded systemd-coredump pipe"
  fresh; printf '%s\n%s\n' '/tmp/core.%e.%p.%t' 0 >"$st"
  expect_value '/tmp/core.%e.%p.%t' "happy path: restore writes back a recorded plain file pattern"

  # Planted failing twins.
  fresh
  expect 2 "explicit STATEFILE is required" no "planted: restore without a STATEFILE argument (no default)" restore
  expect 2 "explicit STATEFILE is required" no "planted: restore with an empty STATEFILE argument" restore ""

  fresh; cp "$st" "$dir/real"; rm -f "$st"; ln -s "$dir/real" "$st"
  expect 1 "is a symbolic link" no "planted: state file is a symbolic link to a valid state file" restore "$st"

  fresh; chmod 620 "$st"
  expect 1 "group- or world-writable" no "planted: state file is group-writable (mode 620)" restore "$st"
  fresh; chmod 602 "$st"
  expect 1 "group- or world-writable" no "planted: state file is world-writable (mode 602)" restore "$st"
  fresh; chmod 666 "$st"
  expect 1 "group- or world-writable" no "planted: state file is group- and world-writable (mode 666)" restore "$st"

  fresh; rm -f "$st"
  expect 1 "no state file" no "planted: state file is missing" restore "$st"
  fresh; : >"$st"
  expect 1 "no saved pattern" no "planted: state file is empty" restore "$st"
  fresh; rm -f "$st"; mkdir "$st"
  expect 1 "not a regular file" no "planted: state file is a directory" restore "$st"

  fresh; printf '%s\n' '|/tmp/planted-helper %p' >"$st"
  expect 1 "not a known crash reporter" no "planted: saved value is a pipe to another program" restore "$st"
  fresh; printf '%s\n' '|/usr/share/apport/apport; /tmp/x' >"$st"
  expect 1 "not a known crash reporter" no "planted: saved pipe value has a shell metacharacter" restore "$st"
  # Pipe values that only end with a known crash-reporter path (review MEDIUM-1): the pipe
  # allowlist must be anchored at the leading "|", so none of these may be restored.
  for v in '|/tmp/x/usr/share/apport/apport -p%p' \
           '|/tmp/evil|/usr/share/apport/apport' \
           '|/tmp/evil|/usr/lib/systemd/systemd-coredump' \
           '||/usr/share/apport/apport' \
           '|//usr/share/apport/apport' \
           '| /usr/share/apport/apport'; do
    fresh; printf '%s\n' "$v" >"$st"
    expect 1 "not a known crash reporter" no "planted: saved pipe value only ends with a crash-reporter path: $v" restore "$st"
  done
  fresh; printf '%s\n' 'core; planted' >"$st"
  expect 1 "not a plain core_pattern" no "planted: saved plain value has unexpected characters" restore "$st"
  fresh; printf '%s\n' '?' >"$st"
  expect 1 "no saved pattern" no "planted: saved value is '?' (core_pattern was unreadable at start)" restore "$st"

  # Wrong owner: only possible when the selftest can give the file to another uid (root, or
  # passwordless sudo). Otherwise the case is reported as not exercised, never as a pass.
  fresh
  local other=""
  if [[ "$EUID" == 0 ]]; then other=65534; chown "$other" "$st" 2>/dev/null || true
  elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then other=0; sudo -n chown 0 "$st" 2>/dev/null || true
  fi
  if [[ -n "$other" && "$(stat -c %u "$st")" == "$other" ]]; then
    expect 1 "not by the effective user" no "planted: state file is owned by another uid ($other)" restore "$st"
    if [[ "$EUID" == 0 ]]; then chown 0 "$st" 2>/dev/null || true; else sudo -n chown "$EUID" "$st" 2>/dev/null || true; fi
  else
    echo "coredump-guard-selftest not exercised: wrong-owner twin (needs root or passwordless sudo to change the owner)"
  fi

  rm -rf "$dir"
  if (( bad == 0 )); then
    echo "coredump-guard-selftest PASS: $n/$n cases (#401 LOW-2)"
    return 0
  fi
  echo "coredump-guard-selftest FAIL: $bad of $n cases wrong (#401 LOW-2)"
  return 1
}

if [[ "$cmd" == "selftest" ]]; then
  guard_selftest "$0"
  exit $?
fi

case "$cmd" in
  start)
    show start
    cur="$(readv "$cp_file")"
    # A new state file is created private to its owner (mode 0600), so that restore accepts the
    # file that start wrote. noclobber (>|) makes the shell create it with O_EXCL: a file or
    # symbolic link that appears in between is then opened as before, not replaced.
    if [[ ! -e "$state" && ! -L "$state" ]]; then
      ( umask 077; set -o noclobber; : >"$state" ) 2>/dev/null || true
    fi
    { printf '%s\n' "$cur"; crash_count; } >"$state" 2>/dev/null || echo "  (cannot save the state to $state)"
    if [[ "$cur" != \|* ]]; then
      echo "coredump-guard: NOT NEEDED (core_pattern is not a pipe; no crash-reporter process can start)"
      exit 0
    fi
    write_pattern "$new_pattern"; rc=$?
    now="$(readv "$cp_file")"
    if [[ "$rc" == 0 && "$now" == "$new_pattern" ]]; then
      echo "coredump-guard: ACTIVE (kernel.core_pattern '$cur' -> '$now' for the rest of this job; no core-dump helper process can start)"
    elif [[ "$rc" == 2 ]]; then
      echo "coredump-guard: UNAVAILABLE (not root and no passwordless sudo; core_pattern stays '$now')"
    elif [[ "${CDX_COREDUMP_GUARD_DRYRUN:-}" == 1 ]]; then
      echo "coredump-guard: DRYRUN (nothing written; core_pattern stays '$now')"
    else
      echo "coredump-guard: UNAVAILABLE (write refused, for example a read-only /proc/sys in a container; core_pattern stays '$now')"
    fi
    ;;
  report)
    show report
    if [[ -r "$state" ]]; then
      before="$(sed -n 2p "$state" 2>/dev/null)"
      echo "  /var/crash entries at start = ${before:-?}; saved core_pattern = $(sed -n 1p "$state" 2>/dev/null)"
    fi
    ;;
  restore)
    # Independent security review #401 LOW-2 (ADR 0012 section 7, M6-S2): restore writes the first line of the state
    # file into kernel.core_pattern as root, and a pipe pattern there is a command that root runs
    # on the next crash. So restore trusts only a state file that the caller names explicitly and
    # that nobody else could have replaced or edited, and only a saved value of a known shape.
    # Every refusal prints "REFUSED", writes nothing and exits 1.
    if (( $# < 2 )) || [[ -z "$2" ]]; then
      echo "coredump-guard: restore: REFUSED: an explicit STATEFILE is required (no default); nothing done" >&2
      echo "usage: ci-coredump-guard.sh start|report [STATEFILE] | restore STATEFILE | selftest" >&2
      exit 2
    fi
    refuse() { echo "coredump-guard: restore: REFUSED: $1; nothing done" >&2; exit 1; }
    # -L is checked first, because -f and stat follow a symbolic link to its target.
    if [[ -L "$state" ]]; then refuse "state file $state is a symbolic link"; fi
    if [[ ! -e "$state" ]]; then refuse "no state file $state"; fi
    if [[ ! -f "$state" ]]; then refuse "state file $state is not a regular file"; fi
    # %u = owner uid, %a = permission bits in octal (for example 600 or 644).
    meta="$(stat -c '%u %a' -- "$state" 2>/dev/null)" || refuse "cannot stat state file $state"
    owner="${meta%% *}"; mode="${meta##* }"
    if [[ "$owner" != "$EUID" ]]; then
      refuse "state file $state is owned by uid $owner, not by the effective user (uid $EUID)"
    fi
    # 8#$mode reads the octal bits; 8#022 = group-write (020) plus other-write (002).
    if (( (8#$mode & 8#022) != 0 )); then
      refuse "state file $state is group- or world-writable (mode $mode)"
    fi
    if [[ ! -r "$state" ]]; then refuse "state file $state is not readable"; fi
    orig=""
    IFS= read -r orig <"$state" || true
    if [[ -z "$orig" || "$orig" == "?" ]]; then refuse "no saved pattern in state file $state"; fi
    # The saved value must be one of two shapes:
    #   * not a pipe: a file name or absolute path made of letters, digits and . _ - + % only
    #     (every %x is a kernel placeholder such as %p or %e), for example "core" or
    #     "/tmp/core.%e.%p.%t";
    #   * a pipe to a known crash reporter, apport or systemd-coredump, under /usr/share/apport/,
    #     /usr/lib/systemd/ or /lib/systemd/, optionally with space-separated arguments made of
    #     the same characters.
    # Anything else (another pipe program, shell metacharacters, spaces in a file name) is refused.
    # The leading "|" is written [|]: a backslash-escaped "\|" inside single quotes keeps both
    # characters, and in a bash ERE "\" is a literal backslash, so the "|" would become
    # alternation and the pattern would no longer be anchored at the start.
    plain_re='^/?[A-Za-z0-9._%+-]+(/[A-Za-z0-9._%+-]+)*$'
    pipe_re='^[|]/(usr/share/apport/apport|usr/lib/systemd/systemd-coredump|lib/systemd/systemd-coredump)( [A-Za-z0-9._%+:-]+)*$'
    if [[ "$orig" == "|"* ]]; then
      [[ "$orig" =~ $pipe_re ]] || refuse "saved pattern is a pipe that is not a known crash reporter (apport or systemd-coredump)"
    else
      [[ "$orig" =~ $plain_re ]] || refuse "saved pattern is not a plain core_pattern file name or path"
    fi
    if write_pattern "$orig"; then
      echo "coredump-guard: RESTORED kernel.core_pattern = $(readv "$cp_file")"
    else
      echo "coredump-guard: restore not written (dry run, no root or read-only); core_pattern = $(readv "$cp_file")"
    fi
    exit 0
    ;;
  *)
    echo "usage: ci-coredump-guard.sh start|report [STATEFILE] | restore STATEFILE | selftest" >&2
    ;;
esac
exit 0
