#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Tests for tooling/ci_triage.py. Stdlib only; no network. Rows T1..T9 of docs/design/m2-294-ci-process-hardening.md.

Failing twins: T1 (a run that SHOULD be flagged) and T3 (a queued job that SHOULD be flagged) fail if the
rule is made a no-op; T2/T4/T5 (healthy or skipped jobs) fail if the rule flags everything.
"""

from __future__ import annotations

import datetime
import importlib.util
import io
import json
import pathlib
import unittest

_SRC = pathlib.Path(__file__).resolve().parent / "ci_triage.py"
_spec = importlib.util.spec_from_file_location("ci_triage", _SRC)
ci_triage = importlib.util.module_from_spec(_spec)
assert _spec.loader is not None
_spec.loader.exec_module(ci_triage)

NOW = datetime.datetime(2026, 12, 12, 18, 0, 0, tzinfo=datetime.timezone.utc)


def job(**kw):
    base = {"name": "go", "status": "completed", "conclusion": "success", "runner_id": 1000001564, "steps": [{"name": "x"}]}
    base.update(kw)
    return base


class ClassifyTests(unittest.TestCase):
    def test_t1_failed_without_runner_is_suspect(self) -> None:
        # Shape of the real run 48900185259 job: failure, runner_id 0, steps [].
        v, _ = ci_triage.classify_job(job(conclusion="failure", runner_id=0, steps=[]), NOW)
        self.assertEqual(v, "infra-suspect")

    def test_t2_real_failure_with_runner_is_not_suspect(self) -> None:
        # Shape of the real run 48668895424 go job: failed in govulncheck on a real runner.
        v, _ = ci_triage.classify_job(job(conclusion="failure"), NOW)
        self.assertEqual(v, "ok")

    def test_t2b_runner_zero_but_steps_present_is_not_suspect(self) -> None:
        v, _ = ci_triage.classify_job(job(conclusion="failure", runner_id=0, steps=[{"name": "x"}]), NOW)
        self.assertEqual(v, "ok")

    def test_t2c_boolean_false_is_not_runner_zero(self) -> None:
        v, _ = ci_triage.classify_job(job(conclusion="failure", runner_id=False, steps=[]), NOW)
        self.assertEqual(v, "ok")

    def test_t3_queued_over_ten_minutes_is_suspect(self) -> None:
        j = job(status="queued", conclusion=None, runner_id=None, steps=[], created_at="2026-12-12T17:48:00Z")
        self.assertEqual(ci_triage.classify_job(j, NOW)[0], "infra-suspect")

    def test_t4_queued_two_minutes_is_not_suspect(self) -> None:
        j = job(status="queued", conclusion=None, runner_id=None, steps=[], created_at="2026-12-12T17:58:00Z")
        self.assertEqual(ci_triage.classify_job(j, NOW)[0], "ok")

    def test_t4b_boundary_exactly_ten_minutes_is_not_suspect(self) -> None:
        j = job(status="queued", conclusion=None, runner_id=None, steps=[], created_at="2026-12-12T17:50:00Z")
        self.assertEqual(ci_triage.classify_job(j, NOW)[0], "ok")

    def test_t5_skipped_job_is_not_suspect(self) -> None:
        j = job(name="depcheck", conclusion="skipped", runner_id=None, steps=[])
        self.assertEqual(ci_triage.classify_job(j, NOW)[0], "ok")

    def test_t6_success_is_ok(self) -> None:
        self.assertEqual(ci_triage.classify_job(job(), NOW)[0], "ok")


class MainTests(unittest.TestCase):
    def run_main(self, payload, extra=()):
        out = io.StringIO()
        rc = ci_triage.main([*extra, "-"], stdin=io.StringIO(json.dumps(payload)), stdout=out)
        return rc, out.getvalue()

    def test_t7_mixed_run_prints_hint_and_exits_3(self) -> None:
        jobs = {"jobs": [job(name="dco", conclusion="failure", runner_id=0, steps=[]), job(name="go")]}
        rc, text = self.run_main(jobs)
        self.assertEqual(rc, 3)
        self.assertIn("HINT: " + ci_triage.HINT, text)
        self.assertIn("infra-suspect  dco", text)

    def test_t8_healthy_run_exits_0_without_hint(self) -> None:
        rc, text = self.run_main([job(name="dco"), job(name="go")])
        self.assertEqual(rc, 0)
        self.assertNotIn("HINT", text)

    def test_t9_malformed_input_exits_2(self) -> None:
        out = io.StringIO()
        self.assertEqual(ci_triage.main(["-"], stdin=io.StringIO("{not json"), stdout=out), 2)
        self.assertEqual(ci_triage.main(["-"], stdin=io.StringIO('{"jobs": 3}'), stdout=out), 2)
        self.assertEqual(ci_triage.main([], stdout=out), 2)

    def test_hint_text_is_the_council_sentence(self) -> None:
        self.assertEqual(ci_triage.HINT, "runner_id 0 or queued >10 min = check Actions spending limit first")


if __name__ == "__main__":
    unittest.main()
