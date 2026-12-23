#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Tests for tooling/cred_preflight.py with a fake transport. Stdlib only; no network, no real token.

Rows P1..P9 of the #294 design note. Failing twins: P2..P6 must NOT exit 0; if the tool always said OK they fail.
"""

from __future__ import annotations

import datetime
import importlib.util
import io
import pathlib
import unittest

_SRC = pathlib.Path(__file__).resolve().parent / "cred_preflight.py"
_spec = importlib.util.spec_from_file_location("cred_preflight", _SRC)
cred_preflight = importlib.util.module_from_spec(_spec)
assert _spec.loader is not None
_spec.loader.exec_module(cred_preflight)

NOW = datetime.datetime(2026, 12, 12, 18, 0, 0, tzinfo=datetime.timezone.utc)
REPO = "spinnaker-wind/canton-dx"
SECRET = "github_pat_SECRET_VALUE_FOR_TEST_ONLY"


def transport(read=200, write=404, expiry="2026-12-31 12:00:00 UTC"):
    headers = {"github-authentication-token-expiration": expiry} if expiry else {}

    def call(method, path):
        return (read, headers) if method == "GET" else (write, headers)

    return call


def run(t, environ=None, expect=None, argv_extra=()):
    env = {"CDX_GH_TOKEN_ORG": SECRET}
    env.update(environ or {})
    out = io.StringIO()
    argv = ["--repo", REPO, *argv_extra]
    if expect is not None:
        argv += ["--expect", expect]
    rc = cred_preflight.main(argv, environ=env, transport=t, now=NOW, out=out)
    return rc, out.getvalue()


class PreflightTests(unittest.TestCase):
    def test_p1_good_credential_is_ok(self) -> None:
        rc, text = run(transport())
        self.assertEqual(rc, 0)
        self.assertIn("write allowed", text)

    def test_p2_expiring_in_two_days_fails(self) -> None:
        rc, text = run(transport(expiry="2026-12-14 18:00:00 UTC"))
        self.assertEqual(rc, 11)
        self.assertIn("FAIL", text)

    def test_p3_expiring_in_five_days_warns(self) -> None:
        self.assertEqual(run(transport(expiry="2026-12-17 18:00:00 UTC"))[0], 10)

    def test_p4_missing_expiry_header_warns(self) -> None:
        self.assertEqual(run(transport(expiry=None))[0], 10)

    def test_p5_no_actions_write_fails(self) -> None:
        rc, text = run(transport(write=403))
        self.assertEqual(rc, 11)
        self.assertIn("lacks Actions: read and write", text)

    def test_p6_rejected_credential_fails(self) -> None:
        self.assertEqual(run(transport(read=401, write=401))[0], 11)

    def test_p6b_no_actions_read_fails(self) -> None:
        self.assertEqual(run(transport(read=403))[0], 11)

    def test_p7_dead_variables_listed_by_name_only(self) -> None:
        env = {"CDX_GH_ADMIN_RULES": "github_pat_OTHER_SECRET", "CDX_GH_OLD": "zzz"}
        rc, text = run(transport(), environ=env, expect="CDX_GH_TOKEN_ORG")
        self.assertEqual(rc, 10)
        self.assertIn("CDX_GH_ADMIN_RULES", text)
        self.assertIn("CDX_GH_OLD", text)
        self.assertNotIn("OTHER_SECRET", text)
        self.assertNotIn("zzz", text)

    def test_p7b_no_unexpected_variables_when_all_expected(self) -> None:
        env = {"CDX_GH_ADMIN_RULES": "v"}
        rc, _ = run(transport(), environ=env, expect="CDX_GH_TOKEN_ORG,CDX_GH_ADMIN_RULES")
        self.assertEqual(rc, 0)

    def test_p8_unset_token_exits_2_and_probes_nothing(self) -> None:
        calls = []
        out = io.StringIO()
        rc = cred_preflight.main(["--repo", REPO], environ={}, transport=lambda m, p: calls.append(p), now=NOW, out=out)
        self.assertEqual((rc, calls, out.getvalue()), (2, [], ""))

    def test_p9_token_never_appears_in_output(self) -> None:
        for t in (transport(), transport(write=403), transport(read=401, write=401), transport(expiry=None)):
            _, text = run(t, environ={"CDX_GH_X": "v"}, expect="CDX_GH_TOKEN_ORG")
            self.assertNotIn(SECRET, text)
            self.assertNotIn("SECRET_VALUE", text)

    def test_bad_flags_exit_2(self) -> None:
        env = {"CDX_GH_TOKEN_ORG": SECRET}
        for argv in (["--repo", "nope"], ["--repo", REPO, "--bogus", "1"], ["--repo", REPO, "--min-days", "9", "--warn-days", "2"], ["--repo"]):
            self.assertEqual(cred_preflight.main(argv, environ=env, transport=transport(), now=NOW, out=io.StringIO()), 2, argv)


if __name__ == "__main__":
    unittest.main()
