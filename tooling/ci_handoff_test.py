#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Tests for tooling/ci_handoff.py with a fake GitHub API. Stdlib only; no network, no token.

Rows H1..H12 of the #294 design note. Failing twins: H2 (a trusted duplicate must NOT post again) and H3 (a
spoofed marker from an untrusted author must NOT suppress the post), H4/H5 (bad sha, foreign repository must be
refused with exit 2 and zero API writes), H9 (injection text must not reach the comment).
"""

from __future__ import annotations

import datetime
import importlib.util
import io
import json
import pathlib
import tempfile
import unittest

_SRC = pathlib.Path(__file__).resolve().parent / "ci_handoff.py"
_spec = importlib.util.spec_from_file_location("ci_handoff", _SRC)
ci_handoff = importlib.util.module_from_spec(_spec)
assert _spec.loader is not None
_spec.loader.exec_module(ci_handoff)

REPO = "spinnaker-wind/canton-dx"
SHA = "a" * 40
NOW = datetime.datetime(2026, 12, 12, 18, 0, 0, tzinfo=datetime.timezone.utc)


def jobs_ok():
    return [
        {"name": "dco", "conclusion": "success", "status": "completed", "runner_id": 5, "steps": [1]},
        {"name": "go (fmt, vet, test, build, lint, vuln)", "conclusion": "success", "status": "completed", "runner_id": 5, "steps": [1]},
        {"name": "sdk (temurin, dpm, daml sdk, sandbox smoke, e5 hook)", "conclusion": "success", "status": "completed", "runner_id": 5, "steps": [1]},
        {"name": "depcheck (policy + govulncheck)", "conclusion": "success", "status": "completed", "runner_id": 5, "steps": [1]},
    ]


def run_payload(**kw):
    r = {
        "id": 49003144588, "run_attempt": 1, "status": "completed", "conclusion": "success", "head_sha": SHA,
        "head_repository": {"full_name": REPO}, "pull_requests": [{"number": 297}],
    }
    r.update(kw)
    return r


class FakeApi:
    """Records every request. comments: list of comment dicts already on the PR."""

    def __init__(self, comments=None, jobs=None, pulls=None, runs=None):
        self.comments = comments or []
        self.jobs = jobs if jobs is not None else jobs_ok()
        self.pulls = pulls or []
        self.runs = runs or []
        self.writes = []

    def request(self, method, path, body=None):
        if method == "POST":
            self.writes.append((path, body))
            return 201, {}
        if "/comments" in path:
            return 200, self.comments
        if "/jobs" in path:
            return 200, {"jobs": self.jobs}
        if "/pulls?" in path:
            return 200, self.pulls
        if "/actions/workflows/ci.yml/runs" in path:
            return 200, {"workflow_runs": self.runs}
        return 404, None


def bot_comment(mark):
    return {"user": {"login": "github-actions[bot]"}, "body": mark + "\nrest"}


class EventTests(unittest.TestCase):
    def call(self, api, event):
        out = io.StringIO()
        rc = ci_handoff.handle_event(api, REPO, event, NOW, ci_handoff.DEFAULT_TRUSTED_AUTHORS, out)
        return rc, out.getvalue()

    def test_h1_valid_event_posts_one_keyed_comment(self) -> None:
        api = FakeApi()
        rc, _ = self.call(api, {"workflow_run": run_payload()})
        self.assertEqual(rc, 0)
        self.assertEqual(len(api.writes), 1)
        path, body = api.writes[0]
        self.assertEqual(path, "/repos/" + REPO + "/issues/297/comments")
        self.assertTrue(body["body"].startswith(ci_handoff.marker(SHA, 49003144588, 1)))
        self.assertIn("all success: yes", body["body"])
        self.assertNotIn("HINT", body["body"])

    def test_h2_trusted_duplicate_is_idempotent(self) -> None:
        mark = ci_handoff.marker(SHA, 49003144588, 1)
        api = FakeApi(comments=[bot_comment(mark)])
        rc, text = self.call(api, {"workflow_run": run_payload()})
        self.assertEqual(rc, 0)
        self.assertEqual(api.writes, [])
        self.assertIn("exists", text)

    def test_h2b_a_new_attempt_posts_again(self) -> None:
        api = FakeApi(comments=[bot_comment(ci_handoff.marker(SHA, 49003144588, 1))])
        self.call(api, {"workflow_run": run_payload(run_attempt=2)})
        self.assertEqual(len(api.writes), 1)

    def test_h3_spoofed_marker_from_a_person_does_not_suppress(self) -> None:
        spoof = {"user": {"login": "someone"}, "body": ci_handoff.marker(SHA, 49003144588, 1)}
        api = FakeApi(comments=[spoof])
        self.call(api, {"workflow_run": run_payload()})
        self.assertEqual(len(api.writes), 1)

    def test_h4_bad_sha_is_refused(self) -> None:
        for bad in ("A" * 40, "a" * 39, "a" * 40 + "\n", "main", None, 7):
            api = FakeApi()
            rc, _ = self.call(api, {"workflow_run": run_payload(head_sha=bad)})
            self.assertEqual(rc, 2, repr(bad))
            self.assertEqual(api.writes, [])

    def test_h5_foreign_repository_is_refused(self) -> None:
        api = FakeApi()
        rc, _ = self.call(api, {"workflow_run": run_payload(head_repository={"full_name": "evil/canton-dx"})})
        self.assertEqual(rc, 2)
        self.assertEqual(api.writes, [])

    def test_h6_no_pull_request_posts_nothing(self) -> None:
        api = FakeApi()
        rc, text = self.call(api, {"workflow_run": run_payload(pull_requests=[])})
        self.assertEqual((rc, api.writes), (0, []))
        self.assertIn("nothing to post", text)

    def test_h7_incomplete_run_is_refused(self) -> None:
        api = FakeApi()
        rc, _ = self.call(api, {"workflow_run": run_payload(status="in_progress")})
        self.assertEqual((rc, api.writes), (2, []))

    def test_h8_failed_required_job_and_infra_hint(self) -> None:
        jobs = jobs_ok()
        jobs[0].update(conclusion="failure", runner_id=0, steps=[])
        api = FakeApi(jobs=jobs)
        self.call(api, {"workflow_run": run_payload(conclusion="failure")})
        text = api.writes[0][1]["body"]
        self.assertIn("**failure**", text)
        self.assertIn("all success: no", text)
        self.assertIn("HINT: " + ci_handoff.triage.HINT, text)

    def test_h9_untrusted_text_never_reaches_the_comment(self) -> None:
        jobs = jobs_ok()
        jobs[0]["name"] = "dco |<script>@everyone\n# injected"
        run = run_payload(conclusion="<img src=x>", head_branch="evil-branch-name", display_title="TITLE-INJECTION")
        api = FakeApi(jobs=jobs)
        self.call(api, {"workflow_run": run})
        text = api.writes[0][1]["body"]
        for needle in ("<script>", "\n# injected", "<img", "evil-branch-name", "TITLE-INJECTION", "@everyone"):
            self.assertNotIn(needle, text)
        self.assertIn("**unknown**", text)


class ReconcileTests(unittest.TestCase):
    def pull(self, number=297, sha=SHA, repo=REPO):
        return {"number": number, "head": {"sha": sha, "repo": {"full_name": repo}}}

    def call(self, api):
        out = io.StringIO()
        rc = ci_handoff.handle_reconcile(api, REPO, NOW, ci_handoff.DEFAULT_TRUSTED_AUTHORS, out)
        return rc, out.getvalue()

    def test_h10_missing_signal_is_posted(self) -> None:
        api = FakeApi(pulls=[self.pull()], runs=[run_payload()])
        rc, _ = self.call(api)
        self.assertEqual((rc, len(api.writes)), (0, 1))

    def test_h11_present_signal_is_not_reposted(self) -> None:
        mark = ci_handoff.marker(SHA, 49003144588, 1)
        api = FakeApi(pulls=[self.pull()], runs=[run_payload()], comments=[bot_comment(mark)])
        self.call(api)
        self.assertEqual(api.writes, [])

    def test_h12_foreign_head_and_run_for_other_sha_are_skipped(self) -> None:
        api = FakeApi(pulls=[self.pull(repo="evil/canton-dx"), self.pull(number=3)], runs=[run_payload(head_sha="b" * 40)])
        self.call(api)
        self.assertEqual(api.writes, [])


class MainTests(unittest.TestCase):
    def test_main_refuses_without_token_or_repo(self) -> None:
        self.assertEqual(ci_handoff.main(["event"], environ={"GITHUB_REPOSITORY": REPO}), 2)
        self.assertEqual(ci_handoff.main(["event"], environ={"GH_TOKEN": "x"}), 2)
        self.assertEqual(ci_handoff.main(["bogus"], environ={}), 2)

    def test_main_event_reads_payload_file_and_never_prints_the_token(self) -> None:
        secret = "ghs_SECRET_VALUE_FOR_TEST"
        with tempfile.TemporaryDirectory() as d:
            p = pathlib.Path(d) / "event.json"
            p.write_text(json.dumps({"workflow_run": run_payload()}))
            api = FakeApi()
            out = io.StringIO()
            rc = ci_handoff.main(["event"], environ={"GITHUB_REPOSITORY": REPO, "GH_TOKEN": secret, "GITHUB_EVENT_PATH": str(p)}, api=api, out=out)
        self.assertEqual((rc, len(api.writes)), (0, 1))
        self.assertNotIn(secret, out.getvalue())
        self.assertNotIn(secret, json.dumps(api.writes))

    def test_main_unreadable_event_is_refused(self) -> None:
        env = {"GITHUB_REPOSITORY": REPO, "GH_TOKEN": "x", "GITHUB_EVENT_PATH": "/nonexistent/event.json"}
        self.assertEqual(ci_handoff.main(["event"], environ=env, api=FakeApi()), 2)


if __name__ == "__main__":
    unittest.main()
