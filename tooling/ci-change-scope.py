#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Classify a change as docs/website-only or full. Fails closed to "full".

Used by .github/workflows/ci.yml and .github/workflows/quickstart-verify.yml
to choose a faster path for changes that touch only documentation and website
files. The faster path never skips a job: the same jobs run and report the
same names, and only the expensive Daml, sandbox and release steps inside
them are replaced by documentation and website checks. Anything uncertain
selects the full checks.

Prints exactly one word on stdout: "docs" or "full". Diagnostics go to stderr.
The exit status is always 0, so a classifier error cannot hide a failure and
cannot skip checks: it selects "full".

Inputs (environment):
  CDX_EVENT   github.event_name. Only "pull_request" and "push" can be docs-only.
              schedule, workflow_dispatch and anything else select "full".
  CDX_BASE    base commit: pull_request.base.sha, or the push "before" SHA.
  CDX_HEAD    head commit: pull_request.head.sha, or the pushed commit.
  CDX_REF     github.ref. For push events only refs/heads/main can be docs-only.

Usage with an explicit file list (tests):
  python3 tooling/ci-change-scope.py --paths-from <file with one path per line>
"""

import os
import subprocess
import sys

# Strict allowlist. A path is docs/website-only only if it matches one entry.
# Everything else gets full checks, including Go, Daml, release, workflow,
# tooling and CI files, dependency manifests, and every doc that CI executes
# (docs/installation.md, docs/quickstart.md) or that tests read by name.
EXACT = frozenset({
    "docs/cdx-matrix.md",
    "docs/concepts/README.md",
    "docs/faq.md",
    "docs/how-to/README.md",
    "docs/how-to/coming-from-evm-foundry.md",
    "docs/how-to/github-action.md",
    "docs/how-to/mcp-client.md",
    "docs/how-to/run-in-a-container.md",
    "docs/how-to/run-in-ci.md",
    "docs/how-to/test-daml-contract-visibility.md",
    "docs/reference/README.md",
    "docs/reference/cheat-sheet.md",
    "docs/reference/glossary.md",
    "docs/troubleshooting.md",
    "docs/tutorials/03-debug-a-failing-run.md",
    "docs/tutorials/README.md",
    "website/astro.config.mjs",
})
# Website presentation files. website/scripts, website/package.json and
# website/package-lock.json are deliberately not included.
PREFIX_SUFFIX = (
    ("website/src/", (".astro", ".css", ".svg", ".mdx", ".ts")),
    ("website/public/", (".svg", ".png", ".ico", ".webp", ".txt")),
)


def is_docs_only_path(path):
    if not path or path.startswith("/") or ".." in path.split("/"):
        return False
    if path in EXACT:
        return True
    for prefix, suffixes in PREFIX_SUFFIX:
        if path.startswith(prefix) and path.endswith(suffixes) and len(path) > len(prefix):
            return True
    return False


def classify_paths(paths):
    paths = [p for p in paths if p != ""]
    if not paths:
        return "full", "empty change list"
    bad = [p for p in paths if not is_docs_only_path(p)]
    if bad:
        return "full", "paths outside the docs/website allowlist: " + ", ".join(sorted(bad)[:20])
    return "docs", "%d docs/website path(s)" % len(paths)


def git(args):
    return subprocess.run(["git"] + args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)


def changed_paths(base, head):
    """Return changed paths between base and head, or None on any problem."""
    import re
    if not re.fullmatch(r"[0-9a-f]{40}", base or "") or not re.fullmatch(r"[0-9a-f]{40}", head or ""):
        return None, "base or head is not a full commit SHA"
    if set(base) == {"0"}:
        return None, "base is the zero SHA (new branch or unknown previous commit)"
    for sha in (base, head):
        if git(["cat-file", "-e", sha + "^{commit}"]).returncode != 0:
            return None, "commit %s is not available (shallow checkout?)" % sha
    # --no-renames lists both the old and the new path of a rename, so moving a
    # file into or out of the allowlist is judged on both paths.
    res = git(["diff", "--no-renames", "--name-only", "-z", base, head, "--"])
    if res.returncode != 0:
        return None, "git diff failed: " + res.stderr.strip()
    return res.stdout.split("\0"), "ok"


def main(argv):
    try:
        if len(argv) == 2 and argv[0] == "--paths-from":
            with open(argv[1], encoding="utf-8") as f:
                paths = f.read().split("\n")
            scope, why = classify_paths([p.strip() for p in paths])
        elif argv:
            scope, why = "full", "unknown arguments"
        else:
            event = os.environ.get("CDX_EVENT", "")
            if event not in ("pull_request", "push"):
                scope, why = "full", "event %r always runs full checks" % event
            elif event == "push" and os.environ.get("CDX_REF", "") != "refs/heads/main":
                scope, why = "full", "push to a ref other than refs/heads/main"
            else:
                paths, why = changed_paths(os.environ.get("CDX_BASE", ""), os.environ.get("CDX_HEAD", ""))
                if paths is None:
                    scope = "full"
                else:
                    scope, why = classify_paths(paths)
    except Exception as e:  # fail closed
        scope, why = "full", "classifier error: %r" % (e,)
    print("ci-change-scope: %s (%s)" % (scope, why), file=sys.stderr)
    print(scope)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
