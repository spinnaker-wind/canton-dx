#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Tests for tooling/vuln_staleness.py. Stdlib only; no network. Rows S1..S9 of the #294 design note.

Failing twins: S3, S4 and S6 must exit non-zero; if the tool always said "fresh" they would fail.
"""

from __future__ import annotations

import datetime
import importlib.util
import io
import json
import pathlib
import unittest

_SRC = pathlib.Path(__file__).resolve().parent / "vuln_staleness.py"
_spec = importlib.util.spec_from_file_location("vuln_staleness", _SRC)
vuln_staleness = importlib.util.module_from_spec(_spec)
assert _spec.loader is not None
_spec.loader.exec_module(vuln_staleness)

NOW = datetime.datetime(2026, 12, 12, 18, 0, 0, tzinfo=datetime.timezone.utc)


def run(finished_hours_ago, **kw):
    t = NOW - datetime.timedelta(hours=finished_hours_ago)
    base = {
        "id": 1, "event": "schedule", "status": "completed", "conclusion": "success", "head_branch": "main",
        "created_at": t.strftime("%Y-%m-%dT%H:%M:%SZ"), "updated_at": t.strftime("%Y-%m-%dT%H:%M:%SZ"),
    }
    base.update(kw)
    return base


class EvaluateTests(unittest.TestCase):
    def code(self, runs):
        return vuln_staleness.evaluate(runs, NOW)[0]

    def test_s1_fresh_scan_is_ok(self) -> None:
        self.assertEqual(self.code([run(10)]), 0)

    def test_s2_between_26_and_36_hours_warns(self) -> None:
        self.assertEqual(self.code([run(30)]), 10)

    def test_s3_over_36_hours_is_stale(self) -> None:
        self.assertEqual(self.code([run(40)]), 11)

    def test_s4_no_completed_scan_is_stale(self) -> None:
        self.assertEqual(self.code([]), 11)

    def test_s5_boundaries_are_strictly_greater(self) -> None:
        self.assertEqual(self.code([run(26)]), 0)
        self.assertEqual(self.code([run(36)]), 10)

    def test_s6_only_failed_and_pr_and_running_runs_is_stale(self) -> None:
        runs = [
            run(2, conclusion="failure"),
            run(3, event="pull_request"),
            run(4, status="in_progress", conclusion=None),
            run(5, head_branch="a/other"),
            run(6, conclusion="cancelled"),
        ]
        self.assertEqual(self.code(runs), 11)

    def test_s7_newest_success_wins_and_old_failure_is_reported(self) -> None:
        runs = [run(50, id=7), run(8, id=9, event="push"), run(20, id=11, conclusion="failure")]
        code, lines = vuln_staleness.evaluate(runs, NOW)
        self.assertEqual(code, 0)
        self.assertTrue(any("run 9" in line for line in lines))
        self.assertTrue(any("latest failed main run: id 11" in line for line in lines))

    def test_s8_scan_time_is_finish_not_cron_wake(self) -> None:
        # Created 40 h ago (a very late wake) but finished 5 h ago: fresh.
        r = run(5)
        r["created_at"] = (NOW - datetime.timedelta(hours=40)).strftime("%Y-%m-%dT%H:%M:%SZ")
        self.assertEqual(self.code([r]), 0)


class MainTests(unittest.TestCase):
    def test_s9_cli_exit_codes_and_bad_input(self) -> None:
        out = io.StringIO()
        payload = json.dumps({"workflow_runs": [run(40)]})
        self.assertEqual(vuln_staleness.main(["--now", "2026-12-12T18:00:00Z", "-"], stdin=io.StringIO(payload), stdout=out), 11)
        self.assertIn("STALE", out.getvalue())
        self.assertEqual(vuln_staleness.main(["--now", "bad", "-"], stdin=io.StringIO(payload), stdout=out), 2)
        self.assertEqual(vuln_staleness.main(["-"], stdin=io.StringIO("[1"), stdout=out), 2)
        self.assertEqual(vuln_staleness.main(["--warn-hours", "40", "--stale-hours", "30", "-"], stdin=io.StringIO("[]"), stdout=out), 2)


if __name__ == "__main__":
    unittest.main()
