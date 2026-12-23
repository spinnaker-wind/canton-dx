#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Alert when the last COMPLETED govulncheck scan of main is too old (issue #294, item 3).

WHY THIS EXISTS
  The nightly schedule of ci.yml is the backstop scan, but GitHub fires scheduled runs late or not at
  all (the 2026-12-12 06:20Z slot never ran), and the 2026-12-11 23:43Z run failed in 4 seconds
  with no runner (runner_id 0, an Actions spending-limit signature; see docs/ci-process-hardening.md).
  Watching "did the cron wake?" therefore proves nothing. This tool looks at the thing that matters:
  when did a scan of main last COMPLETE with success, and how old is that now.

WHAT COUNTS AS A COMPLETED SCAN
  A ci.yml run that is completed, has conclusion success, ran on branch main, and was triggered by
  push, schedule or workflow_dispatch. Such a run executed the go job, whose last step is
  ./ci.sh vuln (the pinned govulncheck), to success. Pull request runs do not count (they scan a
  branch, not main). Runs still in progress, cancelled, or failed do not count either: a failed
  run is reported on its own line so an operator can see the latest failure next to the age.
  Scan time is the run's updated_at (when it finished), not created_at (the cron wake).

THRESHOLDS (hours, strictly greater than)
  warn 26 (one nightly slot plus slack), stale 36 (a whole missed night). Both are flags.

USAGE
  python3 -I -B tooling/vuln_staleness.py [--now ISO] [--warn-hours 26] [--stale-hours 36] RUNS.json|-
    RUNS.json is the body of GET /repos/{owner}/{repo}/actions/workflows/ci.yml/runs?branch=main
    (envelope with workflow_runs) or a bare list. No network access, no token.
  Exit 0 fresh.  10 warn.  11 stale or no completed scan found.  2 unreadable input or bad flags.
"""

from __future__ import annotations

import datetime
import json
import sys
from typing import Any

EXIT_FRESH = 0
EXIT_BAD_INPUT = 2
EXIT_WARN = 10
EXIT_STALE = 11

DEFAULT_WARN_HOURS = 26.0
DEFAULT_STALE_HOURS = 36.0

# Events whose run scans the head of main. A pull_request run is deliberately absent.
SCAN_EVENTS = ("push", "schedule", "workflow_dispatch")


def parse_time(text: Any) -> datetime.datetime | None:
    """Parse an ISO timestamp (trailing Z allowed); None when absent or malformed."""
    if not isinstance(text, str) or not text:
        return None
    try:
        parsed = datetime.datetime.fromisoformat(text.replace("Z", "+00:00"))
    except ValueError:
        return None
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=datetime.timezone.utc)
    return parsed


def is_completed_scan(run: dict[str, Any]) -> bool:
    return (
        run.get("status") == "completed"
        and run.get("conclusion") == "success"
        and run.get("head_branch") == "main"
        and run.get("event") in SCAN_EVENTS
        and parse_time(run.get("updated_at")) is not None
    )


def last_scan(runs: list[dict[str, Any]]) -> dict[str, Any] | None:
    """The completed scan with the latest finish time, or None."""
    best = None
    best_time = None
    for run in runs:
        if isinstance(run, dict) and is_completed_scan(run):
            finished = parse_time(run.get("updated_at"))
            if best_time is None or finished > best_time:
                best, best_time = run, finished
    return best


def latest_failure(runs: list[dict[str, Any]]) -> dict[str, Any] | None:
    """The most recently finished main run (scan events) that completed with failure, or None."""
    best = None
    best_time = None
    for run in runs:
        if (
            isinstance(run, dict)
            and run.get("status") == "completed"
            and run.get("conclusion") == "failure"
            and run.get("head_branch") == "main"
            and run.get("event") in SCAN_EVENTS
        ):
            finished = parse_time(run.get("updated_at"))
            if finished is not None and (best_time is None or finished > best_time):
                best, best_time = run, finished
    return best


def evaluate(
    runs: list[dict[str, Any]],
    now: datetime.datetime,
    warn_hours: float = DEFAULT_WARN_HOURS,
    stale_hours: float = DEFAULT_STALE_HOURS,
) -> tuple[int, list[str]]:
    """Return (exit code, report lines)."""
    lines: list[str] = []
    scan = last_scan(runs)
    failure = latest_failure(runs)
    if failure is not None:
        lines.append(
            "latest failed main run: id " + str(failure.get("id")) + " event " + str(failure.get("event"))
            + " finished " + str(failure.get("updated_at"))
            + " (a run that failed in seconds with runner_id 0 is an Actions-limit signature: see tooling/ci_triage.py)"
        )
    if scan is None:
        lines.append("STALE: no completed successful scan of main in the supplied runs")
        return EXIT_STALE, lines
    age_hours = (now - parse_time(scan["updated_at"])).total_seconds() / 3600.0
    lines.append(
        "last completed scan: run " + str(scan.get("id")) + " event " + str(scan.get("event"))
        + " finished " + str(scan.get("updated_at")) + " age " + format(age_hours, ".1f") + " h"
    )
    if age_hours > stale_hours:
        lines.append("STALE: older than " + format(stale_hours, "g") + " h")
        return EXIT_STALE, lines
    if age_hours > warn_hours:
        lines.append("WARN: older than " + format(warn_hours, "g") + " h")
        return EXIT_WARN, lines
    lines.append("OK: within " + format(warn_hours, "g") + " h")
    return EXIT_FRESH, lines


def load_runs(text: str) -> list[dict[str, Any]]:
    data = json.loads(text)
    if isinstance(data, dict) and isinstance(data.get("workflow_runs"), list):
        return data["workflow_runs"]
    if isinstance(data, list):
        return data
    raise ValueError("expected an object with a workflow_runs list, or a list of runs")


def main(argv: list[str], stdin: Any = None, stdout: Any = None) -> int:
    stdin = stdin if stdin is not None else sys.stdin
    stdout = stdout if stdout is not None else sys.stdout
    args = list(argv)
    now = datetime.datetime.now(datetime.timezone.utc)
    warn, stale = DEFAULT_WARN_HOURS, DEFAULT_STALE_HOURS
    try:
        while args and args[0].startswith("--"):
            flag, value = args[0], args[1]
            args = args[2:]
            if flag == "--now":
                parsed = parse_time(value)
                if parsed is None:
                    raise ValueError("--now needs an ISO timestamp")
                now = parsed
            elif flag == "--warn-hours":
                warn = float(value)
            elif flag == "--stale-hours":
                stale = float(value)
            else:
                raise ValueError("unknown flag " + flag)
        if len(args) != 1 or not 0 < warn <= stale:
            raise ValueError("usage: vuln_staleness.py [flags] RUNS.json|-  (0 < warn <= stale)")
        text = stdin.read() if args[0] == "-" else open(args[0], encoding="utf-8").read()
        runs = load_runs(text)
    except (IndexError, OSError, ValueError) as err:
        print("vuln_staleness: " + str(err), file=sys.stderr)
        return EXIT_BAD_INPUT
    code, lines = evaluate(runs, now, warn, stale)
    for line in lines:
        print(line, file=stdout)
    return code


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
