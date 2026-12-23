#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Offline selftest for tooling/spike/prepare_spike.py (M3 S0).

A fake JSON Ledger API runs on a loopback port in a thread. No dpm, no
Java, no network beyond 127.0.0.1, no token. The failing twins prove the
two safety checks fail closed:

- ledger end moves on a prepare        -> exit 1 (LedgerEndChanged)
- ledger end moves in the settle window -> exit 1
- an execute or submit request          -> GuardError before any I/O
- a forbidden row smuggled into the matrix -> exit 1 and the fake server
  never sees the request
plus: honest run exits 0 with fixtures and matching sha256, the log blocks
decode back to the exact bytes, a prepare refused for local parties exits
1, setup failures exit 2, redirects and non-loopback URLs are refused, and
the script reads no environment variable and sends no Authorization header.
"""

from __future__ import annotations

import base64
import hashlib
import http.server
import importlib.util
import json
import pathlib
import re
import shlex
import tempfile
import threading
import unittest

_SRC = pathlib.Path(__file__).resolve().parent / "prepare_spike.py"
_spec = importlib.util.spec_from_file_location("prepare_spike", _SRC)
ps = importlib.util.module_from_spec(_spec)
assert _spec.loader is not None
_spec.loader.exec_module(ps)


class Fake:
    """State of the fake sandbox. mode selects a planted misbehaviour."""

    def __init__(self, mode: str = "honest"):
        self.mode = mode
        self.offset = 5
        self.paths: list[str] = []
        self.auth_headers = 0
        self.reads_after_last_prepare = 0
        self.prepares = 0


def make_handler(fake: Fake):
    class H(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def _send(self, code: int, obj) -> None:
            data = json.dumps(obj).encode()
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def _common(self) -> str:
            if self.headers.get("Authorization"):
                fake.auth_headers += 1
            path = self.path.split("?")[0]
            fake.paths.append(self.command + " " + path)
            return path

        def do_GET(self):
            path = self._common()
            if path == "/v2/state/ledger-end":
                fake.reads_after_last_prepare += 1
                if fake.mode == "late-commit" and fake.prepares == 7 and fake.reads_after_last_prepare == 2:
                    fake.offset += 1
                return self._send(200, {"offset": fake.offset})
            if path == "/v2/state/connected-synchronizers":
                return self._send(200, {"connectedSynchronizers": [{"synchronizerAlias": "local", "synchronizerId": "sync::1220ef"}]})
            self._send(404, {"code": "NOT_FOUND"})

        def do_POST(self):
            path = self._common()
            n = int(self.headers.get("Content-Length") or 0)
            body = self.rfile.read(n)
            if path == "/v2/dars":
                if fake.mode == "dar-fails":
                    return self._send(400, {"code": "BAD_DAR"})
                return self._send(200, {})
            if path == "/v2/parties":
                hint = json.loads(body)["partyIdHint"]
                return self._send(200, {"partyDetails": {"party": hint + "::1220abcd"}})
            if path == "/v2/users":
                return self._send(200, {"user": {"id": ps.PREPARE_USER}})
            if re.match(r"^/v2/users/[^/]+/rights$", path):
                return self._send(200, {"newlyGrantedRights": []})
            if path == "/v2/interactive-submission/prepare":
                fake.prepares += 1
                fake.reads_after_last_prepare = 0
                req = json.loads(body)
                # Real 3.7.4 behaviour (CI run 49173483398): both fields are required.
                if req.get("synchronizerId") != "sync::1220ef" or req.get("packageIdSelectionPreference") != []:
                    self.send_response(400)
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                if fake.mode == "commit-on-prepare" and fake.prepares == 2:
                    fake.offset += 1
                if fake.mode == "redirect":
                    self.send_response(302)
                    self.send_header("Location", "http://127.0.0.1:1/elsewhere")
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                if fake.mode == "refuse-local" or req["actAs"] == [req["commands"][0].get("CreateCommand", {}).get("createArguments", {}).get("reader")]:
                    return self._send(400, {"code": "DAML_AUTHORIZATION_ERROR", "errorCategory": 8})
                if "ExerciseCommand" in req["commands"][0]:
                    code = "INVALID_ARGUMENT" if fake.mode == "wrong-code" else "COMMAND_PREPROCESSING_FAILED"
                    return self._send(400, {"code": code, "errorCategory": 8})
                args = req["commands"][0]["CreateCommand"]["createArguments"]
                payload = ("Smoke Note " + args["owner"] + " " + args["reader"]).encode()
                scheme = req.get("hashingSchemeVersion", "HASHING_SCHEME_VERSION_V2")
                return self._send(200, {"preparedTransaction": base64.b64encode(payload).decode(),
                                        "preparedTransactionHash": base64.b64encode(b"h" * 32).decode(),
                                        "hashingSchemeVersion": scheme, "costEstimation": {}})
            if "execute" in path or "submit" in path:
                return self._send(200, {"executed": True})
            self._send(404, {"code": "NOT_FOUND"})

    return H


class SpikeTest(unittest.TestCase):
    def start(self, mode="honest"):
        fake = Fake(mode)
        srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), make_handler(fake))
        th = threading.Thread(target=srv.serve_forever, daemon=True)
        th.start()
        self.addCleanup(srv.server_close)
        self.addCleanup(srv.shutdown)
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        d = pathlib.Path(tmp.name)
        dar = d / "x.dar"
        dar.write_bytes(b"PK-fake-dar")
        return fake, "http://127.0.0.1:%d" % srv.server_address[1], dar, d / "out"

    def run_spike(self, mode="honest"):
        fake, url, dar, out = self.start(mode)
        lines: list[str] = []
        rc = ps.main(["--base-url", url, "--dar", str(dar), "--out", str(out), "--sdk-version", "3.7.4",
                      "--dpm-version", "1.1.3", "--ready-timeout", "5"],
                     w=lines.append, sleep=lambda s: None, settle=0)
        return rc, fake, out, lines

    def test_honest_run_passes_and_captures(self):
        rc, fake, out, lines = self.run_spike()
        self.assertEqual(rc, 0, "\n".join(lines[:40]))
        res = {r["id"]: r for r in json.loads((out / "results.json").read_text())}
        self.assertEqual(res["single-actas-v2"]["verdict"], "PASS")
        self.assertEqual(res["multi-actas-v2"]["verdict"], "PASS")
        self.assertEqual(res["interp-fail-missing-authorization"]["errorCode"], "DAML_AUTHORIZATION_ERROR")
        self.assertEqual(res["interp-fail-contract-not-found"]["verdict"], "PASS")
        self.assertEqual(res["single-actas-v3"]["hashingSchemeVersion"], "HASHING_SCHEME_VERSION_V3")
        self.assertEqual(res["readas-only-prepare"]["why"], ps.DEFERRED_READAS)
        prov = json.loads((out / "provenance.json").read_text())
        for name, h in prov["files"].items():
            self.assertEqual(hashlib.sha256((out / name).read_bytes()).hexdigest(), h, name)
        self.assertIn("single-actas-v2.response.json", prov["files"])
        self.assertEqual(fake.auth_headers, 0)
        self.assertFalse([p for p in fake.paths if "execute" in p or "submit" in p])
        # The log blocks decode back to the exact file bytes.
        blocks = decode_blocks(lines)
        self.assertEqual(blocks["single-actas-v2.response.json"], (out / "single-actas-v2.response.json").read_bytes())
        self.assertEqual(blocks["provenance.json"], (out / "provenance.json").read_bytes())
        for ln in lines:
            self.assertFalse(ln.startswith("::"), ln)

    def test_twin_error_row_with_other_code_fails(self):
        # LOW-1 twin: a 400 with a different code must not pass the error row.
        rc, _, out, _ = self.run_spike("wrong-code")
        self.assertEqual(rc, 1)
        res = {r["id"]: r for r in json.loads((out / "results.json").read_text())}
        self.assertEqual(res["interp-fail-contract-not-found"]["verdict"], "FAIL")
        self.assertEqual(res["interp-fail-missing-authorization"]["verdict"], "PASS")

    def test_provenance_has_no_absolute_paths(self):
        # INFO-4: the test run passes absolute --dar and --out paths on purpose.
        rc, _, out, _ = self.run_spike()
        self.assertEqual(rc, 0)
        prov = json.loads((out / "provenance.json").read_text())
        self.assertTrue(prov["spikeCommand"].startswith("python3 -I -B tooling/spike/prepare_spike.py "))
        self.assertIn("--out '<out>'", prov["spikeCommand"])
        self.assertIn("<abs>/x.dar", prov["spikeCommand"])
        assert_no_abs_paths(self, prov)

    def test_provenance_command_redaction(self):
        self.assertEqual(ps.provenance_command(["--out", "/home/runner/work/_temp/x/out", "--dar", "rel/a.dar",
                                                "--sandbox-cmd", "dpm sandbox --canton-port-file <tmp>"]),
                         "python3 -I -B tooling/spike/prepare_spike.py --out '<out>' --dar rel/a.dar "
                         "--sandbox-cmd 'dpm sandbox --canton-port-file <tmp>'")
        self.assertEqual(ps.provenance_command(["--out=/tmp/o", "--dar", "/abs/p/m.dar"]),
                         "python3 -I -B tooling/spike/prepare_spike.py '--out=<out>' --dar '<abs>/m.dar'")

    def test_twin_commit_on_prepare_fails_closed(self):
        rc, _, _, lines = self.run_spike("commit-on-prepare")
        self.assertEqual(rc, 1)
        self.assertTrue(any("safety invariant" in ln and "ledger end" in ln for ln in lines), lines[-5:])

    def test_twin_late_commit_caught_by_settle_check(self):
        rc, _, _, lines = self.run_spike("late-commit")
        self.assertEqual(rc, 1)
        self.assertTrue(any("settle window" in ln for ln in lines), lines[-5:])

    def test_twin_guard_refuses_execute_and_submit_before_io(self):
        fake, url, _, _ = self.start()
        c = ps.Client(url)
        for path in ("/v2/interactive-submission/execute", "/v2/interactive-submission/executeAndWait",
                     "/v2/commands/submit-and-wait", "/v2/commands/submit-and-wait-for-transaction",
                     "/v2/Interactive-Submission/EXECUTE", "/v2/state/active-contracts"):
            with self.assertRaises(ps.GuardError):
                c.request("POST", path, b"{}")
        self.assertEqual(fake.paths, [])
        self.assertEqual(c.sent, [])

    def test_twin_forbidden_row_fails_run(self):
        orig = ps.run_row

        def rogue(c, row, n, out, sync=""):
            if n == 2:
                c.request("POST", "/v2/interactive-submission/execute", b"{}")
            return orig(c, row, n, out, sync)

        ps.run_row = rogue
        try:
            rc, fake, _, lines = self.run_spike()
        finally:
            ps.run_row = orig
        self.assertEqual(rc, 1)
        self.assertFalse([p for p in fake.paths if "execute" in p])
        self.assertTrue(any("execute/submit is never called" in ln for ln in lines))

    def test_local_parties_refused_is_a_failure(self):
        rc, _, out, _ = self.run_spike("refuse-local")
        self.assertEqual(rc, 1)
        res = {r["id"]: r for r in json.loads((out / "results.json").read_text())}
        self.assertEqual(res["single-actas-v2"]["verdict"], "FAIL")

    def test_setup_failure_exits_2(self):
        rc, _, _, lines = self.run_spike("dar-fails")
        self.assertEqual(rc, 2)
        self.assertTrue(any("SETUP ERROR" in ln for ln in lines))

    def test_redirect_refused(self):
        rc, _, _, lines = self.run_spike("redirect")
        self.assertEqual(rc, 1)
        self.assertTrue(any("redirect refused" in ln for ln in lines))

    def test_non_loopback_url_refused(self):
        for u in ("https://127.0.0.1:1", "http://10.0.0.1:80", "http://example.com:80", "http://127.0.0.1",
                  "http://u:p@127.0.0.1:1", "http://127.0.0.1:1/x"):
            with self.assertRaises(ps.SetupError):
                ps.Client(u)

    def test_shape_check_rejects_missing_strings_and_wrong_scheme(self):
        row = {"parties": ["A::1"], "scheme": "HASHING_SCHEME_VERSION_V2"}
        good = {"preparedTransaction": base64.b64encode(b"Smoke Note A::1").decode(),
                "preparedTransactionHash": base64.b64encode(b"h").decode(),
                "hashingSchemeVersion": "HASHING_SCHEME_VERSION_V2"}
        self.assertTrue(ps.check_ok_body(json.dumps(good).encode(), row)[0])
        for bad in (dict(good, preparedTransaction=base64.b64encode(b"Smoke Note").decode()),
                    dict(good, hashingSchemeVersion="HASHING_SCHEME_VERSION_V3"),
                    dict(good, preparedTransaction="!!notbase64"),
                    dict(good, preparedTransactionHash="")):
            self.assertFalse(ps.check_ok_body(json.dumps(bad).encode(), row)[0], bad)

    def test_source_reads_no_environment(self):
        src = _SRC.read_text()
        # Code-level needles (the docstring may mention the words in prose).
        for needle in ("os.environ", "getenv", "import os", "'Authorization'", '"Authorization"',
                       "subprocess", "os.system"):
            self.assertFalse(needle in src, "prepare_spike.py contains " + needle)


def assert_no_abs_paths(tc: unittest.TestCase, obj) -> None:
    """No string anywhere in obj may contain an absolute filesystem path."""
    def walk(o):
        if isinstance(o, dict):
            for v in o.values():
                walk(v)
        elif isinstance(o, list):
            for v in o:
                walk(v)
        elif isinstance(o, str):
            tc.assertIsNone(re.search(r"(^|[\s'\"=])/(home|tmp|var|usr|opt|root|workspace|runner|github)\b", o), o)
            tc.assertNotIn("_temp", o)
    walk(obj)


def decode_blocks(lines: list[str]) -> dict:
    out, name, buf = {}, None, []
    for ln in lines:
        m = re.match(r"^-----BEGIN CDX-S0-FILE name=(\S+) bytes=\d+ sha256=[0-9a-f]{64}-----$", ln)
        if m:
            name, buf = m.group(1), []
        elif name and ln == "-----END CDX-S0-FILE name=%s-----" % name:
            out[name] = base64.b64decode("".join(buf))
            name = None
        elif name:
            buf.append(ln)
    return out


FIXTURES = pathlib.Path(__file__).resolve().parents[2] / "internal" / "prepared" / "testdata" / "real" / "sdk-3.7.4"


class RealFixtureTest(unittest.TestCase):
    """Integrity of the committed S0 fixtures against provenance.json and expected.json.

    expected.json is hand-written from the submitted commands; these checks
    compare it with the captured bytes without a protobuf decoder (the S5
    decoder will check the decoded.* fields).
    """

    def setUp(self):
        self.prov = json.loads((FIXTURES / "provenance.json").read_text())
        self.exp = json.loads((FIXTURES / "expected.json").read_text())

    def party(self, name: str) -> str:
        return self.prov["parties"][name]

    def test_file_set_and_sha256(self):
        names = {f.name for f in FIXTURES.iterdir()}
        self.assertEqual(names, set(self.prov["files"]) | {"provenance.json", "expected.json", "README.md"})
        for name, h in self.prov["files"].items():
            self.assertEqual(hashlib.sha256((FIXTURES / name).read_bytes()).hexdigest(), h, name)

    def test_provenance_pins_and_no_absolute_paths(self):
        p = self.prov
        self.assertEqual((p["sdkVersion"], p["dpmVersion"], p["sandboxAuth"], p["exit"]), ("3.7.4", "1.1.3", "off", 0))
        self.assertEqual(p["endpoint"], "POST /v2/interactive-submission/prepare")
        assert_no_abs_paths(self, p)
        # The recorded command is a fixed point of the fixed script's redaction.
        args = shlex.split(p["spikeCommand"])
        self.assertEqual(args[:4], ["python3", "-I", "-B", "tooling/spike/prepare_spike.py"])
        self.assertEqual(ps.provenance_command(args[4:]), p["spikeCommand"])
        self.assertEqual(args[args.index("--out") + 1], "<out>")

    def test_rows_match_the_hand_written_oracle(self):
        results = {r["id"]: r for r in json.loads((FIXTURES / "results.json").read_text())}
        self.assertEqual(set(self.exp["rows"]), {k for k in results if not k.startswith("readas-only")})
        for rid, e in self.exp["rows"].items():
            with self.subTest(row=rid):
                req = json.loads((FIXTURES / (rid + ".request.json")).read_text())
                resp = json.loads((FIXTURES / (rid + ".response.json")).read_text())
                self.assertEqual(req["commandId"], e["commandId"])
                self.assertEqual(req["actAs"], [self.party(n) for n in e["actAs"]])
                self.assertEqual(req.get("hashingSchemeVersion"), e["requestedHashingScheme"])
                self.assertEqual(req["synchronizerId"], self.prov["synchronizerId"])
                self.assertEqual(req["packageIdSelectionPreference"], [])
                self.assertEqual(results[rid]["http"], e["expectHttp"])
                self.assertEqual(results[rid]["verdict"], e["verdict"])
                if e["expectHttp"] != 200:
                    self.assertEqual(resp["code"], e["expectedErrorCode"])
                    continue
                c = e["command"]
                body = req["commands"][0]["CreateCommand"]
                self.assertEqual(body["templateId"], c["templateRef"])
                self.assertEqual(body["createArguments"],
                                 {"owner": self.party("Alice"), "reader": self.party("Bob"), "body": "cdx-s0-spike"})
                self.assertEqual(resp["hashingSchemeVersion"], e["expectedHashingScheme"])
                self.assertEqual(len(base64.b64decode(resp["preparedTransactionHash"], validate=True)), 32)
                tx = base64.b64decode(resp["preparedTransaction"], validate=True)
                node = e["decoded"]["nodes"][0]
                want = [node["packageName"], node["module"], node["entity"], node["arguments"]["body"],
                        e["commandId"], self.prov["synchronizerId"]]
                want += [self.party(n) for n in node["signatories"] + node["stakeholders"] + e["actAs"]]
                for w in want:
                    self.assertIn(w.encode(), tx, w)
        self.assertEqual(results["readas-only-prepare"]["verdict"], "DEFERRED")
        self.assertEqual(results["readas-only-execute-or-submit"]["verdict"], "DEFERRED")


if __name__ == "__main__":
    unittest.main(verbosity=1)
