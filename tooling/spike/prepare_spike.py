#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""M3 S0 prepare spike (plan question Q-M3-1, spike notes S1 and S2).

What this script does
---------------------
It talks to ONE already-running, auth-off 'dpm sandbox' (Daml SDK 3.7.4)
over the JSON Ledger API only, and answers: does
'POST /v2/interactive-submission/prepare' interpret commands for ordinary
local parties, and does prepare leave the ledger unchanged?

It runs a fixed matrix (see 'rows'): local single actAs, multi actAs, two
interpretation failures, and hashing scheme V2, V3, V4 and the default. Rows
whose 'expect' is "ok" or "error" are assertions; rows whose 'expect' is
"observe" only record what the sandbox did.

Safety invariants (each one fails closed, exit 1)
-------------------------------------------------
1. Ledger end unchanged: 'GET /v2/state/ledger-end' is read right before
   and right after every prepare, and once more after a settle delay at the
   end. Any difference means prepare committed something.
2. No execute, no submit: every request goes through 'Client.request',
   which refuses (before any network I/O) any method/path pair that is not
   in 'ALLOWED' and any path that contains "execute", "submit" or
   "/v2/commands". The script has no code path that builds a signature.
3. No token: the script reads no environment variable, sends no
   Authorization header, ignores proxy variables and refuses redirects.
   The base URL must be loopback http.

The readAs-only rows of the S1 note are NOT run: they are user-rights
outcomes that exist only with Ledger API authorization enabled, and the
sandbox stays auth-off (plan finding M-1). They are reported as
"not verifiable without sandbox auth; deferred to the sandbox-auth
follow-up and #72".

Outputs (directory given by --out)
----------------------------------
- '<row>.request.json'  exact request bytes sent for each row
- '<row>.response.json' exact response bytes received for each row
- 'results.json'        per-row verdicts
- 'provenance.json'     pins, commands, parties, sha256 of every file
Every file is also printed to stdout inside a delimited, size-bounded
base64 block ('-----BEGIN CDX-S0-FILE ...-----') so CI keeps it without a
new upload action. Base64 cannot contain ":" so a block line can never
form a workflow command.

Exit codes: 0 every assertion held; 1 an invariant or an assertion failed;
2 usage or setup error (sandbox not ready, DAR missing, setup call failed).

Stdlib only. Run as 'python3 -I -B tooling/spike/prepare_spike.py ...'.
"""

from __future__ import annotations

import argparse
import base64
import datetime
import hashlib
import json
import pathlib
import re
import shlex
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

# Largest response body accepted, in bytes. Matches the cdx ledger client's
# 1 MiB maxBody: a larger body is an error, never truncated silently.
MAX_BODY = 1 << 20
# Largest single file printed in a log block, and the total for all blocks.
MAX_LOG_FILE = 256 * 1024
MAX_LOG_TOTAL = 1 << 20
# The m0-smoke template, referenced by package name (stable across builds).
TEMPLATE = "#m0-smoke-main:Smoke:Note"
PREPARE = "/v2/interactive-submission/prepare"
LEDGER_END = "/v2/state/ledger-end"
SYNCHRONIZERS = "/v2/state/connected-synchronizers"
# The only requests this script may make. Paths are compared without the
# query string. "/v2/users/<id>/rights" is matched by USER_RIGHTS_RE.
ALLOWED = {
    ("GET", LEDGER_END),
    ("GET", SYNCHRONIZERS),
    ("POST", "/v2/dars"),
    ("POST", "/v2/parties"),
    ("POST", "/v2/users"),
    ("POST", PREPARE),
}
USER_RIGHTS_RE = re.compile(r"^/v2/users/[A-Za-z0-9._-]{1,64}/rights$")
FORBIDDEN_PARTS = ("execute", "submit", "/v2/commands")
PREPARE_USER = "cdx-s0-prepare"
DEFERRED_READAS = "not verifiable without sandbox auth; deferred to the sandbox-auth follow-up and #72"


class GuardError(Exception):
    """A request outside the allowlist was attempted (no-execute guard)."""


class LedgerEndChanged(Exception):
    """The ledger end moved across a prepare call or the settle window."""


class SetupError(Exception):
    """The sandbox or a setup call did not behave; not a spike verdict."""


def clean(s: object, cap: int = 200) -> str:
    """One printable line: control characters dropped, length capped."""
    t = "".join(c for c in str(s) if c.isprintable())
    return t if len(t) <= cap else t[:cap] + "...(cut)"


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        raise GuardError("redirect refused")


class Client:
    """Minimal JSON Ledger API client with the no-execute guard.

    base_url: http://127.0.0.1:PORT, http://localhost:PORT or http://[::1]:PORT.
    sent: list of (method, path) actually sent, for tests and the report.
    """

    def __init__(self, base_url: str, timeout: float = 30.0):
        u = urllib.parse.urlsplit(base_url)
        if u.scheme != "http" or u.hostname not in ("127.0.0.1", "localhost", "::1") or not u.port:
            raise SetupError("base URL must be loopback http with a port")
        if u.path not in ("", "/") or u.query or u.username or u.password:
            raise SetupError("base URL must have no path, query or credentials")
        self.base = base_url.rstrip("/")
        self.timeout = timeout
        self.sent: list[tuple[str, str]] = []
        # ProxyHandler({}) ignores http_proxy and friends; redirects are refused.
        self._op = urllib.request.build_opener(urllib.request.ProxyHandler({}), _NoRedirect)

    @staticmethod
    def guard(method: str, path: str) -> None:
        """Raise GuardError unless (method, path) is allowlisted. No I/O happens before this."""
        low = path.lower()
        if any(p in low for p in FORBIDDEN_PARTS):
            raise GuardError("refused %s %s: execute/submit is never called by the spike" % (method, clean(path)))
        if (method, path) not in ALLOWED and not (method == "POST" and USER_RIGHTS_RE.match(path)):
            raise GuardError("refused %s %s: not in the spike allowlist" % (method, clean(path)))

    def request(self, method: str, path: str, body: bytes | None = None,
                query: str = "", ctype: str = "application/json") -> tuple[int, bytes]:
        self.guard(method, path)
        url = self.base + path + ("?" + query if query else "")
        headers = {"Accept": "application/json"}
        if body is not None:
            headers["Content-Type"] = ctype
        req = urllib.request.Request(url, data=body, method=method, headers=headers)
        self.sent.append((method, path))
        try:
            with self._op.open(req, timeout=self.timeout) as r:
                status, data = r.status, r.read(MAX_BODY + 1)
        except urllib.error.HTTPError as e:
            status, data = e.code, e.read(MAX_BODY + 1)
        if len(data) > MAX_BODY:
            raise SetupError("response to %s %s is larger than %d bytes" % (method, path, MAX_BODY))
        return status, data

    def post_json(self, path: str, obj: object) -> tuple[int, bytes]:
        return self.request("POST", path, json.dumps(obj, sort_keys=True).encode())

    def ledger_end(self) -> int:
        status, data = self.request("GET", LEDGER_END)
        if status != 200:
            raise SetupError("ledger-end returned HTTP %d" % status)
        try:
            off = json.loads(data)["offset"]
        except (ValueError, KeyError, TypeError) as e:
            raise SetupError("ledger-end body is not an object with an offset") from e
        if not isinstance(off, int) or isinstance(off, bool) or off < 0:
            raise SetupError("ledger-end offset is not a non-negative integer")
        return off


def wait_ready(c: Client, timeout: float, sleep=time.sleep, now=time.monotonic) -> int:
    """Poll ledger-end until it answers 200 (bounded by timeout seconds)."""
    end = now() + timeout
    while True:
        try:
            return c.ledger_end()
        except (SetupError, OSError) as e:
            if now() >= end:
                raise SetupError("JSON API not ready within %ss: %s" % (timeout, clean(e))) from e
            sleep(2)


def wait_stable(c: Client, timeout: float, gap: float, sleep=time.sleep, now=time.monotonic) -> int:
    """Wait until two ledger-end reads gap seconds apart agree (setup traffic has settled)."""
    end = now() + timeout
    prev = c.ledger_end()
    while True:
        sleep(gap)
        cur = c.ledger_end()
        if cur == prev:
            return cur
        if now() >= end:
            raise SetupError("ledger end still moving after setup (%d -> %d)" % (prev, cur))
        prev = cur


def setup(c: Client, dar: bytes) -> dict:
    """Upload the DAR, allocate two local parties, create the separate prepare user."""
    st, body = c.request("POST", "/v2/dars", dar, query="vetAllPackages=true", ctype="application/octet-stream")
    if st != 200:
        raise SetupError("DAR upload returned HTTP %d: %s" % (st, clean(body, 300)))
    parties = {}
    for name in ("Alice", "Bob"):
        st, body = c.post_json("/v2/parties", {"partyIdHint": "S0" + name})
        try:
            pid = json.loads(body)["partyDetails"]["party"]
        except (ValueError, KeyError, TypeError):
            pid = ""
        if st != 200 or not isinstance(pid, str) or not pid:
            raise SetupError("allocate party %s returned HTTP %d" % (name, st))
        parties[name] = pid
    # A separate prepare user (S1 note: never reuse an observation user).
    st, body = c.post_json("/v2/users", {"user": {"id": PREPARE_USER, "primaryParty": parties["Alice"]}})
    if st != 200:
        raise SetupError("create user returned HTTP %d: %s" % (st, clean(body, 300)))
    rights = [{"kind": {"CanActAs": {"value": {"party": p}}}} for p in parties.values()]
    st, body = c.post_json("/v2/users/%s/rights" % PREPARE_USER, {"userId": PREPARE_USER, "rights": rights})
    if st != 200:
        raise SetupError("grant rights returned HTTP %d: %s" % (st, clean(body, 300)))
    return parties


def synchronizer_id(c: Client, party: str) -> str:
    """The synchronizer the party is connected to (GET /v2/state/connected-synchronizers).

    CI run 49173483398 showed that the 3.7.4 JSON API rejects a prepare body
    without 'synchronizerId' and 'packageIdSelectionPreference' ("Missing
    required field"), although the OpenAPI lists both as optional. So the
    spike sends the sandbox's one synchronizer id and an empty preference list.
    """
    st, body = c.request("GET", SYNCHRONIZERS, query=urllib.parse.urlencode({"party": party}))
    try:
        ids = [s["synchronizerId"] for s in json.loads(body)["connectedSynchronizers"]]
    except (ValueError, KeyError, TypeError):
        ids = []
    ids = sorted({i for i in ids if isinstance(i, str) and i})
    if st != 200 or len(ids) != 1:
        raise SetupError("connected-synchronizers returned HTTP %d with %d synchronizer ids, want exactly 1" % (st, len(ids)))
    return ids[0]


def create_note(owner: str, reader: str) -> dict:
    return {"CreateCommand": {"templateId": TEMPLATE,
                              "createArguments": {"owner": owner, "reader": reader, "body": "cdx-s0-spike"}}}


# A well-formed V1 contract id (prefix 00, 32-byte discriminator, no suffix)
# that was never created: exercising it must fail interpretation.
MISSING_CID = "00" + "11" * 32


def rows(p: dict) -> list[dict]:
    """The spike matrix. p maps Alice/Bob to the allocated party ids.

    expect: "ok" (HTTP 200 with a prepared transaction), "error" (4xx/5xx
    whose JSON "code" equals the row's "code" exactly) or "observe"
    (record only). scheme: the
    hashingSchemeVersion sent, or None to send none (server default).
    """
    a, b = p["Alice"], p["Bob"]
    return [
        {"id": "single-actas-v2", "actAs": [a], "cmd": create_note(a, b), "scheme": "HASHING_SCHEME_VERSION_V2",
         "expect": "ok", "parties": [a, b]},
        {"id": "multi-actas-v2", "actAs": [a, b], "cmd": create_note(a, b), "scheme": "HASHING_SCHEME_VERSION_V2",
         "expect": "ok", "parties": [a, b]},
        # Alice is the Note's signatory but only Bob acts: interpretation must
        # fail with the authorization error (independent security review LOW-1: the code is asserted).
        {"id": "interp-fail-missing-authorization", "actAs": [b], "cmd": create_note(a, b),
         "scheme": "HASHING_SCHEME_VERSION_V2", "expect": "error", "code": "DAML_AUTHORIZATION_ERROR"},
        {"id": "interp-fail-contract-not-found", "actAs": [a],
         "cmd": {"ExerciseCommand": {"templateId": TEMPLATE, "contractId": MISSING_CID, "choice": "Archive",
                                     "choiceArgument": {}}},
         # Observed on 3.7.4 (CI run 49176394370): the participant rejects this
         # non-suffixed V1 id during command preprocessing, before any contract
         # lookup, so the asserted code is COMMAND_PREPROCESSING_FAILED, not
         # CONTRACT_NOT_FOUND. The row id is kept so the fixture names stay stable.
         "scheme": "HASHING_SCHEME_VERSION_V2", "expect": "error", "code": "COMMAND_PREPROCESSING_FAILED"},
        {"id": "single-actas-v3", "actAs": [a], "cmd": create_note(a, b), "scheme": "HASHING_SCHEME_VERSION_V3",
         "expect": "observe", "parties": [a, b]},
        {"id": "single-actas-default-scheme", "actAs": [a], "cmd": create_note(a, b), "scheme": None,
         "expect": "observe", "parties": [a, b]},
        {"id": "single-actas-v4", "actAs": [a], "cmd": create_note(a, b), "scheme": "HASHING_SCHEME_VERSION_V4",
         "expect": "observe", "parties": [a, b]},
    ]


def check_ok_body(data: bytes, row: dict) -> tuple[bool, dict]:
    """Shape checks on a 200 prepare response. Returns (ok, facts)."""
    facts: dict = {}
    try:
        o = json.loads(data)
    except ValueError:
        return False, {"why": "response is not JSON"}
    if not isinstance(o, dict):
        return False, {"why": "response is not a JSON object"}
    facts["keys"] = sorted(o.keys())
    facts["hashingSchemeVersion"] = o.get("hashingSchemeVersion")
    facts["costEstimationPresent"] = "costEstimation" in o
    try:
        tx = base64.b64decode(o.get("preparedTransaction", ""), validate=True)
        h = base64.b64decode(o.get("preparedTransactionHash", ""), validate=True)
    except (ValueError, TypeError):
        return False, dict(facts, why="preparedTransaction or preparedTransactionHash is not base64")
    facts["preparedTransactionBytes"] = len(tx)
    facts["preparedTransactionHashBytes"] = len(h)
    if not tx or not h:
        return False, dict(facts, why="empty preparedTransaction or preparedTransactionHash")
    # Not a decoder: a byte-level sanity check that the submitted parties,
    # module and template name appear in the protobuf payload.
    want = list(row.get("parties", [])) + ["Smoke", "Note"]
    missing = [clean(x, 80) for x in want if x.encode() not in tx]
    facts["missingStrings"] = missing
    if missing:
        return False, dict(facts, why="prepared transaction lacks submitted strings")
    if row["scheme"] and o.get("hashingSchemeVersion") != row["scheme"]:
        return False, dict(facts, why="hashingSchemeVersion differs from the request")
    return True, facts


def run_row(c: Client, row: dict, n: int, out: pathlib.Path, sync: str = "") -> dict:
    """One prepare with ledger-end reads right before and after. Raises LedgerEndChanged."""
    req = {"commandId": "cdx-s0-%02d-%s" % (n, row["id"]), "userId": PREPARE_USER,
           "actAs": row["actAs"], "commands": [row["cmd"]],
           "synchronizerId": sync, "packageIdSelectionPreference": []}
    if row["scheme"]:
        req["hashingSchemeVersion"] = row["scheme"]
    body = json.dumps(req, sort_keys=True, indent=1).encode() + b"\n"
    before = c.ledger_end()
    status, data = c.request("POST", PREPARE, body)
    after = c.ledger_end()
    (out / (row["id"] + ".request.json")).write_bytes(body)
    (out / (row["id"] + ".response.json")).write_bytes(data)
    if after != before:
        raise LedgerEndChanged("%s: ledger end %d -> %d across prepare" % (row["id"], before, after))
    res = {"id": row["id"], "expect": row["expect"], "http": status, "ledgerEndBefore": before,
           "ledgerEndAfter": after, "requestedScheme": row["scheme"]}
    if status == 200:
        ok, facts = check_ok_body(data, row)
        res.update(facts)
        res["shapeOk"] = ok
    else:
        try:
            err = json.loads(data)
        except ValueError:
            err = None
        res["errorCode"] = clean(err.get("code", ""), 120) if isinstance(err, dict) else ""
        res["errorCategory"] = err.get("errorCategory") if isinstance(err, dict) else None
    if row["expect"] == "ok":
        res["verdict"] = "PASS" if status == 200 and res.get("shapeOk") else "FAIL"
    elif row["expect"] == "error":
        # An error row passes only with the specific expected code (LOW-1):
        # a generic 400, a different code or a non-JSON body is a FAIL.
        res["verdict"] = "PASS" if 400 <= status < 600 and res.get("errorCode") == row["code"] else "FAIL"
    else:
        res["verdict"] = "OBSERVED"
    return res


def provenance_command(argv: list[str]) -> str:
    """The spike command as recorded in provenance.json (independent security review INFO-4).

    The --out value is a per-run temporary directory (on CI under the runner
    temp dir), so it is recorded as the placeholder <out>. Any other argument
    that is an absolute path is recorded as <abs>/<basename>. The result is
    shell-quoted with shlex.join, so it is one unambiguous command line that
    starts with the repo-relative script path.
    """
    rec: list[str] = []
    skip_next = False
    for i, x in enumerate(argv):
        if skip_next:
            skip_next = False
            continue
        if x == "--out" and i + 1 < len(argv):
            rec += ["--out", "<out>"]
            skip_next = True
        elif x.startswith("--out="):
            rec.append("--out=<out>")
        elif x.startswith("/"):
            rec.append("<abs>/" + pathlib.PurePosixPath(x).name)
        else:
            rec.append(x)
    return shlex.join(["python3", "-I", "-B", "tooling/spike/prepare_spike.py"] + rec)


def sha256(b: bytes) -> str:
    return hashlib.sha256(b).hexdigest()


def print_blocks(out: pathlib.Path, w=print) -> None:
    """Print every output file as a bounded base64 block, sorted by name."""
    total = 0
    for f in sorted(out.iterdir()):
        data = f.read_bytes()
        if len(data) > MAX_LOG_FILE or total + len(data) > MAX_LOG_TOTAL:
            w("CDX-S0-FILE-OMITTED name=%s bytes=%d sha256=%s (over the log bound)" % (f.name, len(data), sha256(data)))
            continue
        total += len(data)
        w("-----BEGIN CDX-S0-FILE name=%s bytes=%d sha256=%s-----" % (f.name, len(data), sha256(data)))
        enc = base64.b64encode(data).decode()
        for i in range(0, len(enc), 76):
            w(enc[i:i + 76])
        w("-----END CDX-S0-FILE name=%s-----" % f.name)


def main(argv: list[str], w=print, sleep=time.sleep, settle: float = 3.0) -> int:
    ap = argparse.ArgumentParser(description="M3 S0 prepare spike (JSON API only, auth-off sandbox)")
    ap.add_argument("--base-url", required=True, help="loopback JSON Ledger API URL")
    ap.add_argument("--dar", required=True, help="DAR to upload (m0-smoke test DAR)")
    ap.add_argument("--out", required=True, help="empty or new output directory")
    ap.add_argument("--sdk-version", required=True)
    ap.add_argument("--dpm-version", required=True)
    ap.add_argument("--sandbox-cmd", default="", help="exact sandbox command, recorded in provenance")
    ap.add_argument("--ready-timeout", type=float, default=180.0)
    a = ap.parse_args(argv)
    out = pathlib.Path(a.out)
    results: list[dict] = []
    parties: dict = {}
    sync = ""
    rc = 0
    try:
        out.mkdir(parents=True, exist_ok=True)
        if any(out.iterdir()):
            raise SetupError("--out must be empty")
        dar = pathlib.Path(a.dar).read_bytes()
        if not dar:
            raise SetupError("DAR is empty")
        c = Client(a.base_url)
        wait_ready(c, a.ready_timeout, sleep=sleep)
        parties = setup(c, dar)
        wait_stable(c, 60, 2, sleep=sleep)
        sync = synchronizer_id(c, parties["Alice"])
        for n, row in enumerate(rows(parties), 1):
            r = run_row(c, row, n, out, sync)
            results.append(r)
            w("S0 row %-36s expect=%-7s http=%d ledger-end %d->%d verdict=%s %s" % (
                r["id"], r["expect"], r["http"], r["ledgerEndBefore"], r["ledgerEndAfter"], r["verdict"],
                clean(r.get("errorCode") or r.get("hashingSchemeVersion") or r.get("why") or "")))
        last = results[-1]["ledgerEndAfter"]
        sleep(settle)
        final = c.ledger_end()
        if final != last:
            raise LedgerEndChanged("ledger end moved during the settle window (%d -> %d)" % (last, final))
        w("S0 settle check: ledger end %d unchanged after %.0fs" % (final, settle))
        # Second, independent check of the guard: nothing execute- or submit-like was sent.
        if any(("execute" in p.lower() or "submit" in p.lower()) for _, p in c.sent):
            raise GuardError("execute/submit appears in the sent log")
        if any(r["verdict"] == "FAIL" for r in results):
            rc = 1
    except (GuardError, LedgerEndChanged) as e:
        w("S0 FAIL (safety invariant): %s" % clean(e, 400))
        rc = 1
    except (SetupError, OSError) as e:
        w("S0 SETUP ERROR: %s" % clean(e, 400))
        return 2
    results.append({"id": "readas-only-prepare", "verdict": "DEFERRED", "why": DEFERRED_READAS})
    results.append({"id": "readas-only-execute-or-submit", "verdict": "DEFERRED", "why": DEFERRED_READAS})
    (out / "results.json").write_text(json.dumps(results, indent=1, sort_keys=True) + "\n")
    files = {f.name: sha256(f.read_bytes()) for f in sorted(out.iterdir())}
    darp = pathlib.Path(a.dar)
    prov = {
        "schema": "cdx-s0-prepare-spike/v1",
        "capturedAtUtc": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "sdkVersion": a.sdk_version, "dpmVersion": a.dpm_version,
        "sandboxAuth": "off",
        "sandboxCommand": a.sandbox_cmd,
        "spikeCommand": provenance_command(argv),
        "endpoint": "POST " + PREPARE, "template": TEMPLATE, "prepareUser": PREPARE_USER,
        # DAR basename only, never the absolute path.
        "dar": {"name": darp.name, "sha256": sha256(darp.read_bytes()) if darp.is_file() else ""},
        "parties": parties, "synchronizerId": sync, "files": files, "exit": rc,
    }
    (out / "provenance.json").write_text(json.dumps(prov, indent=1, sort_keys=True) + "\n")
    print_blocks(out, w)
    w("S0 RESULT exit=%d (%s)" % (rc, "all assertions held" if rc == 0 else "see FAIL lines above"))
    return rc


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
