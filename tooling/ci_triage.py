#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Classify the jobs of a finished (or stuck) GitHub Actions run as "infrastructure suspect" or not.

WHY THIS EXISTS (issue #294, item 2)
  On 2026-12-10 and 2026-12-11 whole CI runs failed within 2 to 4 seconds with no runner
  assigned (every job had runner_id 0 and an empty steps list), first on pull request #276 and then
  on the nightly schedule (run 48900185259). Nothing in the repository was wrong: the account's
  Actions spending limit had been reached. A failure like that must not be debugged as a code
  failure, and it must not be "fixed" by pushing code. This module turns the signature into one
  fixed hint line so every tool that reports CI status can print the same advice.

THE RULE (data only; no network, no token, no side effects)
  A job is "infra-suspect" when EITHER
    * it is completed with conclusion failure or cancelled, runner_id is exactly 0 and its steps
      list is present and empty (it never got a runner), OR
    * it is still queued (status queued, waiting or pending) and its created_at is more than
      QUEUE_LIMIT_SECONDS (600 s = 10 minutes) before "now".
  A skipped job (runner_id null, conclusion skipped) is never suspect: skipping is a workflow
  decision (for example the depcheck job on a push event), not an infrastructure fault.

USAGE
  python3 -I -B tooling/ci_triage.py [--now 2026-12-12T18:00:00Z] JOBS.json|-
    JOBS.json is the body of GET /repos/{owner}/{repo}/actions/runs/{run_id}/jobs, or a bare list
    of job objects. "-" reads standard input.
  Prints one line per job, then the HINT line when any job is suspect.
  Exit 0: nothing suspect.  3: at least one job is suspect.  2: unreadable input.
"""

from __future__ import annotations

import datetime
import json
import sys
from typing import Any

# The one fixed sentence every status tool prints. Do not reword it: the independent security reviewer and the land
# preflight match on this exact text.
HINT = "runner_id 0 or queued >10 min = check Actions spending limit first"

# A queued job older than this many seconds is suspect (10 minutes, as the council asked).
QUEUE_LIMIT_SECONDS = 600

# Job statuses that mean "waiting for a runner".
_WAITING = {"queued", "waiting", "pending", "requested"}

EXIT_OK = 0
EXIT_BAD_INPUT = 2
EXIT_SUSPECT = 3


def parse_time(text: Any) -> datetime.datetime | None:
    """Parse a GitHub timestamp such as 2026-12-12T17:45:40Z; None when absent or malformed."""
    if not isinstance(text, str) or not text:
        return None
    try:
        parsed = datetime.datetime.fromisoformat(text.replace("Z", "+00:00"))
    except ValueError:
        return None
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=datetime.timezone.utc)
    return parsed


def classify_job(job: dict[str, Any], now: datetime.datetime) -> tuple[str, str]:
    """Return (verdict, reason) for one job object. verdict is "infra-suspect" or "ok"."""
    status = job.get("status")
    conclusion = job.get("conclusion")
    steps = job.get("steps")
    # bool is a subclass of int in Python: reject True/False so "runner_id": false is not 0.
    runner_id = job.get("runner_id")
    if (
        status == "completed"
        and conclusion in ("failure", "cancelled")
        and isinstance(runner_id, int)
        and not isinstance(runner_id, bool)
        and runner_id == 0
        and isinstance(steps, list)
        and len(steps) == 0
    ):
        return "infra-suspect", "completed " + str(conclusion) + " with runner_id 0 and no steps (never got a runner)"
    if status in _WAITING:
        created = parse_time(job.get("created_at")) or parse_time(job.get("started_at"))
        if created is not None:
            waited = (now - created).total_seconds()
            if waited > QUEUE_LIMIT_SECONDS:
                return "infra-suspect", "queued " + str(int(waited // 60)) + " min with no runner"
    return "ok", ""


def triage(jobs: list[dict[str, Any]], now: datetime.datetime) -> list[tuple[str, str, str]]:
    """Return [(job name, verdict, reason)] in input order."""
    out = []
    for job in jobs:
        if not isinstance(job, dict):
            continue
        verdict, reason = classify_job(job, now)
        out.append((str(job.get("name", "?")), verdict, reason))
    return out


def any_suspect(rows: list[tuple[str, str, str]]) -> bool:
    return any(verdict == "infra-suspect" for _, verdict, _ in rows)


def load_jobs(text: str) -> list[dict[str, Any]]:
    """Accept the API envelope {"jobs": [...]} or a bare list. Raise ValueError otherwise."""
    data = json.loads(text)
    if isinstance(data, dict) and isinstance(data.get("jobs"), list):
        return data["jobs"]
    if isinstance(data, list):
        return data
    raise ValueError("expected an object with a jobs list, or a list of jobs")


def main(argv: list[str], stdin: Any = None, stdout: Any = None) -> int:
    stdin = stdin if stdin is not None else sys.stdin
    stdout = stdout if stdout is not None else sys.stdout
    args = list(argv)
    now = datetime.datetime.now(datetime.timezone.utc)
    if len(args) >= 2 and args[0] == "--now":
        parsed = parse_time(args[1])
        if parsed is None:
            print("ci_triage: --now needs an ISO timestamp", file=sys.stderr)
            return EXIT_BAD_INPUT
        now = parsed
        args = args[2:]
    if len(args) != 1:
        print("usage: ci_triage.py [--now ISO] JOBS.json|-", file=sys.stderr)
        return EXIT_BAD_INPUT
    try:
        text = stdin.read() if args[0] == "-" else open(args[0], encoding="utf-8").read()
        jobs = load_jobs(text)
    except (OSError, ValueError) as err:
        print("ci_triage: cannot read jobs: " + str(err), file=sys.stderr)
        return EXIT_BAD_INPUT
    rows = triage(jobs, now)
    for name, verdict, reason in rows:
        print(verdict + "  " + name + ("  (" + reason + ")" if reason else ""), file=stdout)
    if any_suspect(rows):
        print("HINT: " + HINT, file=stdout)
        return EXIT_SUSPECT
    return EXIT_OK


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
