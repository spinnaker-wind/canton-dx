#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Post an idempotent "ci completed" comment on a pull request, keyed by the exact head SHA
(issue #294, item 4). Replaces one-off wake-ups; it is not a return of a 30-minute watch.

WHY
  Handing a green or red CI result to the reviewer used to depend on a scheduled wake that could
  be missed for hours. A workflow_run-triggered job (.github/workflows/ci-handoff.yml) runs the
  moment a "ci" run completes and leaves a comment carrying a machine-readable marker:

      <!-- cdx-ci-handoff:v1 sha=<40 hex> run=<run id> attempt=<n> -->

  A reviewer (or a startup reconcile) looks for the marker of the SHA it cares about. The comment
  is an INFORMATION signal only. It never replaces the exact-SHA independent security review CLEAR gate, and nothing
  in this repository treats it as an approval.

MODES (python3 -I -B tooling/ci_handoff.py MODE)
  event      read the workflow_run payload at $GITHUB_EVENT_PATH and post for that run.
  reconcile  for every open same-repository pull request, find the newest COMPLETED ci run for its
             head SHA and post if no trusted comment with that marker exists yet. This is the
             "reconcile completed-but-unhandled runs on startup" half, and the idempotent backstop poll.
  Environment: GITHUB_REPOSITORY (owner/name), GH_TOKEN (never printed), GITHUB_API_URL (optional,
  default https://api.github.com), GITHUB_EVENT_PATH (event mode).

SECURITY RULES (each has a test in tooling/ci_handoff_test.py)
  * This job runs in a workflow_run context, which has a write token. It therefore never checks out
    or executes pull-request code, and it posts only fixed fields: a SHA that matches ^[0-9a-f]{40}$,
    integer ids, a conclusion from a fixed vocabulary, and job names reduced to a safe character set.
    Branch names, PR titles and commit messages are never copied into the comment.
  * The run must belong to this repository: head_repository.full_name must equal GITHUB_REPOSITORY,
    else the payload is refused (exit 2).
  * Idempotency counts only comments written by a TRUSTED author (default github-actions[bot]), so a
    person cannot suppress the signal by pasting the marker into their own comment.
  * The token is read from the environment only and is never written to output.

Exit codes: 0 done (posted or nothing to do), 1 API failure, 2 refused or bad input.
"""

from __future__ import annotations

import importlib.util
import json
import os
import pathlib
import re
import sys
import urllib.error
import urllib.request
from typing import Any

EXIT_OK = 0
EXIT_API = 1
EXIT_REFUSED = 2

SHA_RE = re.compile(r"^[0-9a-f]{40}$")
REPO_RE = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")
MARKER_FORMAT = "<!-- cdx-ci-handoff:v1 sha={sha} run={run} attempt={attempt} -->"

# The only conclusions copied into a comment. Anything else is written as "unknown".
CONCLUSIONS = ("success", "failure", "cancelled", "skipped", "timed_out", "neutral", "action_required", "stale")

# The four branch-ruleset check names; a job name's first word identifies it.
REQUIRED = ("dco", "depcheck", "go", "sdk")

DEFAULT_TRUSTED_AUTHORS = ("github-actions[bot]",)
MAX_COMMENT_PAGES = 5


def _load_sibling(filename: str, modname: str) -> Any:
    """Load a sibling tooling file by path (python3 -I leaves the script directory off sys.path)."""
    path = pathlib.Path(__file__).resolve().parent / filename
    spec = importlib.util.spec_from_file_location(modname, path)
    mod = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(mod)
    return mod


triage = _load_sibling("ci_triage.py", "ci_triage")


class GitHubApi:
    """Minimal GitHub REST client. The token is held privately and never printed or logged."""

    def __init__(self, base: str, token: str) -> None:
        self._base = base.rstrip("/")
        self._token = token

    def request(self, method: str, path: str, body: Any = None) -> tuple[int, Any]:
        """Return (status, parsed JSON or None). Network errors raise OSError."""
        data = None if body is None else json.dumps(body).encode("utf-8")
        req = urllib.request.Request(self._base + path, data=data, method=method)
        req.add_header("Authorization", "Bearer " + self._token)
        req.add_header("Accept", "application/vnd.github+json")
        req.add_header("X-GitHub-Api-Version", "2022-11-28")
        req.add_header("User-Agent", "cdx-ci-handoff")
        if data is not None:
            req.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                raw = resp.read().decode("utf-8")
                return resp.status, (json.loads(raw) if raw else None)
        except urllib.error.HTTPError as err:
            raw = err.read().decode("utf-8", "replace")
            try:
                return err.code, json.loads(raw)
            except ValueError:
                return err.code, None


def marker(sha: str, run_id: int, attempt: int) -> str:
    return MARKER_FORMAT.format(sha=sha, run=run_id, attempt=attempt)


def safe_name(name: Any) -> str:
    """Reduce a job name to a safe character set and 80 characters for use in a table cell."""
    return re.sub(r"[^A-Za-z0-9 ,().+_/:-]", "?", str(name))[:80]


def safe_conclusion(value: Any) -> str:
    return value if value in CONCLUSIONS else "unknown"


def required_green(jobs: list[dict[str, Any]]) -> bool:
    """True when each required check name has a job whose first word matches and that succeeded."""
    seen = {}
    for job in jobs:
        words = str(job.get("name", "")).split()
        if words and words[0] in REQUIRED:
            seen[words[0]] = job.get("conclusion")
    return all(seen.get(name) == "success" for name in REQUIRED)


def build_body(sha: str, run_id: int, attempt: int, conclusion: Any, jobs: list[dict[str, Any]], now: Any) -> str:
    """The full comment text. Only validated or sanitized fields are used."""
    lines = [
        marker(sha, run_id, attempt),
        "ci run " + str(run_id) + " (attempt " + str(attempt) + ") completed on `" + sha + "`: **"
        + safe_conclusion(conclusion) + "**",
        "",
        "| job | conclusion |",
        "|---|---|",
    ]
    for job in jobs:
        lines.append("| " + safe_name(job.get("name", "?")) + " | " + safe_conclusion(job.get("conclusion")) + " |")
    lines.append("")
    lines.append("required checks (" + ", ".join(REQUIRED) + ") all success: " + ("yes" if required_green(jobs) else "no"))
    if triage.any_suspect(triage.triage(jobs, now)):
        lines.append("")
        lines.append("HINT: " + triage.HINT)
    lines.append("")
    lines.append(
        "Automatic completion signal from ci-handoff.yml. It is information only: the exact-SHA "
        "reviewer CLEAR gate is unchanged."
    )
    return "\n".join(lines)


def has_trusted_marker(api: Any, repo: str, pr: int, mark: str, trusted: tuple[str, ...]) -> bool:
    """True when a comment by a trusted author already carries exactly this marker line."""
    for page in range(1, MAX_COMMENT_PAGES + 1):
        status, body = api.request("GET", "/repos/" + repo + "/issues/" + str(pr) + "/comments?per_page=100&page=" + str(page))
        if status != 200 or not isinstance(body, list):
            raise OSError("cannot list comments on #" + str(pr) + " (HTTP " + str(status) + ")")
        for comment in body:
            author = (comment.get("user") or {}).get("login")
            first_line = str(comment.get("body", "")).split("\n", 1)[0].strip()
            if author in trusted and first_line == mark:
                return True
        if len(body) < 100:
            return False
    return False


def post_for_run(api: Any, repo: str, pr: int, run: dict[str, Any], now: Any, trusted: tuple[str, ...]) -> str:
    """Post the signal for one completed run unless it is already there. Return "posted" or "exists"."""
    sha = run["head_sha"]
    run_id = run["id"]
    attempt = run.get("run_attempt", 1)
    mark = marker(sha, run_id, attempt)
    if has_trusted_marker(api, repo, pr, mark, trusted):
        return "exists"
    status, body = api.request("GET", "/repos/" + repo + "/actions/runs/" + str(run_id) + "/attempts/" + str(attempt) + "/jobs?per_page=100")
    if status != 200 or not isinstance(body, dict) or not isinstance(body.get("jobs"), list):
        raise OSError("cannot list jobs of run " + str(run_id) + " (HTTP " + str(status) + ")")
    text = build_body(sha, run_id, attempt, run.get("conclusion"), body["jobs"], now)
    status, _ = api.request("POST", "/repos/" + repo + "/issues/" + str(pr) + "/comments", {"body": text})
    if status != 201:
        raise OSError("cannot post comment on #" + str(pr) + " (HTTP " + str(status) + ")")
    return "posted"


def validate_run(run: Any, repo: str) -> str | None:
    """Return None when the run payload is acceptable, else the refusal reason."""
    if not isinstance(run, dict):
        return "workflow_run is not an object"
    if run.get("status") != "completed":
        return "run is not completed"
    sha = run.get("head_sha")
    if not isinstance(sha, str) or not SHA_RE.fullmatch(sha):
        return "head_sha is not 40 lowercase hex characters"
    for key in ("id", "run_attempt"):
        value = run.get(key)
        if not isinstance(value, int) or isinstance(value, bool) or value < 1:
            return key + " is not a positive integer"
    head_repo = (run.get("head_repository") or {}).get("full_name")
    if not isinstance(head_repo, str) or head_repo.lower() != repo.lower():
        return "run is from a different repository"
    return None


def handle_event(api: Any, repo: str, event: Any, now: Any, trusted: tuple[str, ...], out: Any) -> int:
    run = event.get("workflow_run") if isinstance(event, dict) else None
    reason = validate_run(run, repo)
    if reason is not None:
        print("ci_handoff: refused: " + reason, file=sys.stderr)
        return EXIT_REFUSED
    prs = [p.get("number") for p in (run.get("pull_requests") or []) if isinstance(p, dict)]
    prs = [n for n in prs if isinstance(n, int) and not isinstance(n, bool) and n > 0]
    if not prs:
        print("ci_handoff: run " + str(run["id"]) + " has no pull request; nothing to post", file=out)
        return EXIT_OK
    for pr in prs:
        print("ci_handoff: #" + str(pr) + ": " + post_for_run(api, repo, pr, run, now, trusted), file=out)
    return EXIT_OK


def handle_reconcile(api: Any, repo: str, now: Any, trusted: tuple[str, ...], out: Any) -> int:
    status, pulls = api.request("GET", "/repos/" + repo + "/pulls?state=open&per_page=100")
    if status != 200 or not isinstance(pulls, list):
        raise OSError("cannot list open pull requests (HTTP " + str(status) + ")")
    for pull in pulls:
        number = pull.get("number")
        head = pull.get("head") or {}
        sha = head.get("sha")
        head_repo = (head.get("repo") or {}).get("full_name")
        if not isinstance(sha, str) or not SHA_RE.fullmatch(sha) or not isinstance(head_repo, str) or head_repo.lower() != repo.lower():
            print("ci_handoff: #" + str(number) + ": skipped (not a same-repository head)", file=out)
            continue
        status, body = api.request("GET", "/repos/" + repo + "/actions/workflows/ci.yml/runs?head_sha=" + sha + "&status=completed&per_page=5")
        runs = body.get("workflow_runs") if status == 200 and isinstance(body, dict) else None
        if not isinstance(runs, list):
            raise OSError("cannot list ci runs for " + sha + " (HTTP " + str(status) + ")")
        runs = [r for r in runs if isinstance(r, dict) and r.get("head_sha") == sha and validate_run(r, repo) is None]
        if not runs:
            print("ci_handoff: #" + str(number) + ": no completed ci run for " + sha, file=out)
            continue
        print("ci_handoff: #" + str(number) + ": " + post_for_run(api, repo, number, runs[0], now, trusted), file=out)
    return EXIT_OK


def main(argv: list[str], environ: dict[str, str] | None = None, api: Any = None, out: Any = None) -> int:
    import datetime

    env = os.environ if environ is None else environ
    out = out if out is not None else sys.stdout
    if len(argv) != 1 or argv[0] not in ("event", "reconcile"):
        print("usage: ci_handoff.py event|reconcile", file=sys.stderr)
        return EXIT_REFUSED
    repo = env.get("GITHUB_REPOSITORY", "")
    if not REPO_RE.fullmatch(repo):
        print("ci_handoff: GITHUB_REPOSITORY is missing or malformed", file=sys.stderr)
        return EXIT_REFUSED
    if api is None:
        token = env.get("GH_TOKEN", "")
        if not token:
            print("ci_handoff: GH_TOKEN is not set", file=sys.stderr)
            return EXIT_REFUSED
        api = GitHubApi(env.get("GITHUB_API_URL", "https://api.github.com"), token)
    now = datetime.datetime.now(datetime.timezone.utc)
    trusted = DEFAULT_TRUSTED_AUTHORS
    try:
        if argv[0] == "event":
            path = env.get("GITHUB_EVENT_PATH", "")
            try:
                event = json.loads(pathlib.Path(path).read_text(encoding="utf-8"))
            except (OSError, ValueError):
                print("ci_handoff: cannot read the event payload", file=sys.stderr)
                return EXIT_REFUSED
            return handle_event(api, repo, event, now, trusted, out)
        return handle_reconcile(api, repo, now, trusted, out)
    except OSError as err:
        print("ci_handoff: " + str(err), file=sys.stderr)
        return EXIT_API


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
