#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Credential scope and expiry preflight for the push credential (issue #294, item 5).

WHY
  Landing needs a credential that can read AND write Actions (the 2026-12-12 push credential lacked the
  Actions write scope, which cost a land attempt) and that is not about to expire. Rotation itself is
  the owner's action; this tool only tells the operator, before a land, whether the credential is fit
  and whether leftover credential variables are still in the environment.

WHAT IT CHECKS (the token is read from one environment variable, default CDX_GH_TOKEN_ORG)
  1. Presence: the variable is set and non-empty. Nothing else runs if it is not (exit 2).
  2. Read probe: GET /repos/{repo}/actions/runs?per_page=1 must return 200 (Actions: read).
  3. Write probe: POST /repos/{repo}/actions/runs/0/cancel. Run id 0 never exists, so a credential that
     is allowed to write Actions gets 404 and nothing is cancelled; one that is not allowed gets 403
     "Resource not accessible"; a dead credential gets 401. The probe changes nothing.
  4. Expiry: the response header github-authentication-token-expiration (for example
     "2026-12-31 12:00:00 UTC") gives the days left. FAIL under 3 days, WARN under 7, WARN when the
     header is missing (cannot be proven), OK otherwise.
  5. Dead variables: with --expect NAME[,NAME] every other environment variable whose name starts with
     CDX_GH is listed BY NAME ONLY as "unexpected: remove if dead". Values are never read into any
     output.

OUTPUT RULES
  Nothing derived from the token is ever printed: no value, no prefix, no length, no hash. Header
  values other than the expiry timestamp are not printed. The expiry date IS printed.

USAGE
  python3 -I -B tooling/cred_preflight.py --repo OWNER/NAME [--token-env NAME] [--expect A,B] [--warn-days 7] [--min-days 3]
  Exit 0 all OK.  10 at least one WARN.  11 at least one FAIL.  2 usage error or token variable unset.
"""

from __future__ import annotations

import datetime
import os
import re
import sys
import urllib.error
import urllib.request
from typing import Any

EXIT_OK = 0
EXIT_USAGE = 2
EXIT_WARN = 10
EXIT_FAIL = 11

DEFAULT_TOKEN_ENV = "CDX_GH_TOKEN_ORG"
DEFAULT_WARN_DAYS = 7.0
DEFAULT_MIN_DAYS = 3.0
EXPIRY_HEADER = "github-authentication-token-expiration"
REPO_RE = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")
NAME_RE = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")


def real_transport(token: str) -> Any:
    """Return transport(method, path) -> (status, lower-cased headers). The token stays inside."""

    def transport(method: str, path: str) -> tuple[int, dict[str, str]]:
        req = urllib.request.Request("https://api.github.com" + path, method=method, data=(b"" if method == "POST" else None))
        req.add_header("Authorization", "Bearer " + token)
        req.add_header("Accept", "application/vnd.github+json")
        req.add_header("X-GitHub-Api-Version", "2022-11-28")
        req.add_header("User-Agent", "cdx-cred-preflight")
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                return resp.status, {k.lower(): v for k, v in resp.headers.items()}
        except urllib.error.HTTPError as err:
            return err.code, {k.lower(): v for k, v in err.headers.items()}

    return transport


def parse_expiry(value: str | None) -> datetime.datetime | None:
    """Parse "2026-12-31 12:00:00 UTC" (GitHub's format); None when absent or malformed."""
    if not value:
        return None
    try:
        return datetime.datetime.strptime(value.strip().replace(" UTC", ""), "%Y-%m-%d %H:%M:%S").replace(
            tzinfo=datetime.timezone.utc
        )
    except ValueError:
        return None


def check_expiry(headers: dict[str, str], now: datetime.datetime, warn_days: float, min_days: float) -> tuple[str, str]:
    expiry = parse_expiry(headers.get(EXPIRY_HEADER))
    if expiry is None:
        return "WARN", "no expiry header: expiry cannot be proven (classic token without an expiry, or a non-expiring one)"
    days = (expiry - now).total_seconds() / 86400.0
    text = "expires " + expiry.strftime("%Y-%m-%d %H:%M UTC") + " (" + format(days, ".1f") + " days left)"
    if days < min_days:
        return "FAIL", text + ": under " + format(min_days, "g") + " days"
    if days < warn_days:
        return "WARN", text + ": under " + format(warn_days, "g") + " days"
    return "OK", text


def unexpected_names(environ: Any, expected: set[str]) -> list[str]:
    """Names (never values) of CDX_GH* variables that are not expected."""
    return sorted(k for k in environ if k.startswith("CDX_GH") and k not in expected)


def run_checks(
    repo: str,
    transport: Any,
    now: datetime.datetime,
    environ: Any,
    expected: set[str],
    warn_days: float = DEFAULT_WARN_DAYS,
    min_days: float = DEFAULT_MIN_DAYS,
) -> tuple[int, list[str]]:
    """Run every check and return (exit code, report lines). transport is injectable for tests."""
    results: list[tuple[str, str]] = []
    status, headers = transport("GET", "/repos/" + repo + "/actions/runs?per_page=1")
    if status == 200:
        results.append(("OK", "Actions read probe: HTTP 200"))
    elif status == 401:
        results.append(("FAIL", "credential rejected (HTTP 401): expired, revoked or wrong"))
    else:
        results.append(("FAIL", "Actions read probe: HTTP " + str(status) + " (needs Actions: read)"))
    wstatus, wheaders = transport("POST", "/repos/" + repo + "/actions/runs/0/cancel")
    if wstatus == 404:
        results.append(("OK", "Actions write probe: HTTP 404 on run 0 (write allowed; nothing was changed)"))
    elif wstatus == 403:
        results.append(("FAIL", "Actions write probe: HTTP 403 (the credential lacks Actions: read and write)"))
    elif wstatus == 401:
        results.append(("FAIL", "Actions write probe: HTTP 401 (credential rejected)"))
    else:
        results.append(("FAIL", "Actions write probe: unexpected HTTP " + str(wstatus)))
    results.append(check_expiry({**wheaders, **headers}, now, warn_days, min_days))
    for name in unexpected_names(environ, expected) if expected else []:
        results.append(("WARN", "unexpected credential variable " + name + ": remove it if it is dead"))
    lines = [level + ": " + text for level, text in results]
    levels = {level for level, _ in results}
    code = EXIT_FAIL if "FAIL" in levels else EXIT_WARN if "WARN" in levels else EXIT_OK
    return code, lines


def main(argv: list[str], environ: Any = None, transport: Any = None, now: Any = None, out: Any = None) -> int:
    env = os.environ if environ is None else environ
    out = out if out is not None else sys.stdout
    args = list(argv)
    repo, token_env, expect = "", DEFAULT_TOKEN_ENV, set()
    warn_days, min_days = DEFAULT_WARN_DAYS, DEFAULT_MIN_DAYS
    try:
        while args:
            flag, value = args[0], args[1]
            args = args[2:]
            if flag == "--repo":
                repo = value
            elif flag == "--token-env":
                token_env = value
            elif flag == "--expect":
                expect = {n for n in value.split(",") if n}
            elif flag == "--warn-days":
                warn_days = float(value)
            elif flag == "--min-days":
                min_days = float(value)
            else:
                raise ValueError("unknown flag " + flag)
        if not REPO_RE.fullmatch(repo) or not NAME_RE.fullmatch(token_env) or not 0 <= min_days <= warn_days:
            raise ValueError("bad --repo, --token-env or day thresholds")
    except (IndexError, ValueError) as err:
        print("cred_preflight: usage error: " + str(err), file=sys.stderr)
        return EXIT_USAGE
    token = env.get(token_env, "")
    if not token:
        print("cred_preflight: " + token_env + " is not set or is empty", file=sys.stderr)
        return EXIT_USAGE
    if transport is None:
        transport = real_transport(token)
    if now is None:
        now = datetime.datetime.now(datetime.timezone.utc)
    code, lines = run_checks(repo, transport, now, env, (expect | {token_env}) if expect else set(), warn_days, min_days)
    for line in lines:
        print(line, file=out)
    return code


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
