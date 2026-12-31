#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Checks for the container smoke workflow. Uses only the Python standard library.

Commands:
  snapshot ROOT FILE
      Record the owner, group and mode of every path in the checkout ROOT,
      excluding the top-level .git directory, as JSON in FILE.
  sarif FILE pass|fail [runner]
      Check that FILE is a SARIF 2.1.0 report with no results (pass) or the
      expected privacy error (fail). With "runner", also require ownership by
      the current user and mode 0600.
  checkout ROOT EVIDENCE
      Compare ROOT with EVIDENCE/checkout-before.json, require new paths to be
      owned by the current user and not world-writable, and copy the GitHub
      Action reports into EVIDENCE.
"""

import json
import os
import shutil
import stat
import sys


def inventory(root):
    """Return a mapping from relative path to [uid, gid, mode] without following symlinks."""
    state = {}

    def record(path):
        st = os.lstat(path)
        state[os.path.relpath(path, root)] = [st.st_uid, st.st_gid, st.st_mode]

    record(root)
    for current, dirs, files in os.walk(root):
        if current == root:
            dirs[:] = [d for d in dirs if d != ".git"]
        for name in dirs + files:
            record(os.path.join(current, name))
    return state


def check_sarif(path, kind, runner=False):
    """Fail unless the named SARIF report matches the expected test outcome."""
    if kind not in ("pass", "fail"):
        raise SystemExit(f"unknown expected result: {kind}")
    st = os.lstat(path)
    if not stat.S_ISREG(st.st_mode):
        raise SystemExit(f"{path} is not a regular file")
    if runner:
        if (st.st_uid, st.st_gid) != (os.getuid(), os.getgid()):
            raise SystemExit(f"{path} is not owned by the runner")
        if stat.S_IMODE(st.st_mode) != 0o600:
            raise SystemExit(f"{path} does not have mode 0600")
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
    if doc.get("version") != "2.1.0" or len(doc.get("runs", [])) != 1:
        raise SystemExit(f"{path} is not a single-run SARIF 2.1.0 report")
    results = doc["runs"][0].get("results")
    if not isinstance(results, list):
        raise SystemExit(f"{path} has no SARIF results array")
    if kind == "pass" and results:
        raise SystemExit(f"{path}: expected no findings, got {len(results)}")
    if kind == "fail" and not any(
        r.get("ruleId") == "cdx/OBSERVED-PRESENT" and r.get("level") == "error"
        for r in results
    ):
        raise SystemExit(f"{path}: expected cdx/OBSERVED-PRESENT error is missing")
    print(f"OK {path}: SARIF 2.1.0, {kind}, {len(results)} result(s)")


def check_checkout(root, evidence):
    """Verify ownership and modes, then collect the Action's six report files."""
    with open(os.path.join(evidence, "checkout-before.json"), encoding="utf-8") as f:
        before = json.load(f)
    after = inventory(root)
    errors = []
    for rel, original in before.items():
        if after.get(rel) != original:
            errors.append(f"path removed or ownership/mode changed: {rel}: {original} -> {after.get(rel)}")
    user = (os.getuid(), os.getgid())
    for rel, now in after.items():
        if rel not in before:
            if (now[0], now[1]) != user:
                errors.append(f"new path not owned by runner: {rel}")
            if not stat.S_ISLNK(now[2]) and now[2] & 0o002:
                errors.append(f"new world-writable path: {rel}")
    for kind in ("pass", "fail"):
        for name in ("report.json", "junit.xml", "results.sarif"):
            src = os.path.join(root, "examples/vault-starter-privacy/out", kind, name)
            if not os.path.isfile(src) or os.path.islink(src) or os.path.getsize(src) == 0:
                errors.append(f"missing or invalid report: {src}")
                continue
            st = os.stat(src)
            if (st.st_uid, st.st_gid) != user:
                errors.append(f"report not owned by runner: {src}")
            dest = os.path.join(evidence, "action-" + kind)
            os.makedirs(dest, exist_ok=True)
            shutil.copyfile(src, os.path.join(dest, name))
    if errors:
        raise SystemExit("\n".join(errors))
    print("Checkout ownership and modes are unchanged; reports belong to the runner.")


def main(args):
    """Dispatch the command-line arguments described in the module docstring."""
    if len(args) == 3 and args[0] == "snapshot":
        with open(args[2], "w", encoding="utf-8") as f:
            json.dump(inventory(args[1]), f, sort_keys=True)
        print(f"Recorded checkout ownership; current user {os.getuid()}:{os.getgid()}")
    elif len(args) in (3, 4) and args[0] == "sarif" and (len(args) == 3 or args[3] == "runner"):
        check_sarif(args[1], args[2], len(args) == 4)
    elif len(args) == 3 and args[0] == "checkout":
        check_checkout(args[1], args[2])
    else:
        raise SystemExit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
