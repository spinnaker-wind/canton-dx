#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Tests for tooling/ci-change-scope.py. Standard library only."""

import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
SCRIPT = HERE / "ci-change-scope.py"


def scope_paths(paths):
    with tempfile.NamedTemporaryFile("w", delete=False) as f:
        f.write("\n".join(paths) + "\n")
    try:
        r = subprocess.run([sys.executable, "-I", "-B", str(SCRIPT), "--paths-from", f.name],
                           stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    finally:
        os.unlink(f.name)
    assert r.returncode == 0, r.stderr
    return r.stdout.strip()


def scope_env(**env):
    e = {k: v for k, v in os.environ.items() if not k.startswith("CDX_")}
    e.update(env)
    r = subprocess.run([sys.executable, "-I", "-B", str(SCRIPT)], stdout=subprocess.PIPE,
                       stderr=subprocess.PIPE, text=True, env=e, cwd=HERE.parent)
    assert r.returncode == 0, r.stderr
    return r.stdout.strip()


class ScopeTests(unittest.TestCase):
    def test_docs_only(self):
        self.assertEqual(scope_paths(["docs/faq.md", "docs/troubleshooting.md"]), "docs")

    def test_website_only(self):
        self.assertEqual(scope_paths(["website/src/styles/custom.css", "website/public/favicon.svg",
                                      "website/astro.config.mjs"]), "docs")

    def test_full_for_code_and_ci_inputs(self):
        for p in ["cmd/cdx/main.go", "go.mod", "go.sum", "daml.yaml", "corpus/c01/x.daml",
                  "Dockerfile", "container/x", "tooling/versions.env", "ci.sh",
                  ".github/workflows/ci.yml", "action.yml", "actions/cdx/run.sh",
                  "website/package.json", "website/package-lock.json",
                  "website/scripts/sync-content.mjs", "examples/README.md"]:
            self.assertEqual(scope_paths(["docs/faq.md", p]), "full", p)

    def test_full_for_docs_ci_executes_or_tests_read(self):
        for p in ["docs/installation.md", "docs/quickstart.md", "docs/README.md", "README.md",
                  "CHANGELOG.md", "llms.txt", "SECURITY.md", "docs/reference/cli.md",
                  "docs/internal/README.md", "docs/new-page.md"]:
            self.assertEqual(scope_paths([p]), "full", p)

    def test_full_for_empty_unknown_and_traversal(self):
        self.assertEqual(scope_paths([]), "full")
        self.assertEqual(scope_paths(["docs/faq.md", "unknown/file"]), "full")
        self.assertEqual(scope_paths(["website/src/../../go.mod"]), "full")
        self.assertEqual(scope_paths(["docs/faq.md.bak"]), "full")

    def test_events(self):
        self.assertEqual(scope_env(CDX_EVENT="schedule"), "full")
        self.assertEqual(scope_env(CDX_EVENT="workflow_dispatch"), "full")
        self.assertEqual(scope_env(), "full")
        self.assertEqual(scope_env(CDX_EVENT="push", CDX_REF="refs/heads/other",
                                   CDX_BASE="a" * 40, CDX_HEAD="b" * 40), "full")

    def test_bad_or_missing_commits_fail_closed(self):
        self.assertEqual(scope_env(CDX_EVENT="pull_request", CDX_BASE="", CDX_HEAD=""), "full")
        self.assertEqual(scope_env(CDX_EVENT="push", CDX_REF="refs/heads/main",
                                   CDX_BASE="0" * 40, CDX_HEAD="b" * 40), "full")
        self.assertEqual(scope_env(CDX_EVENT="pull_request", CDX_BASE="1" * 40, CDX_HEAD="2" * 40), "full")

    def test_real_git_diff(self):
        with tempfile.TemporaryDirectory() as td:
            repo = Path(td)
            def git(*a):
                subprocess.run(["git", "-C", td, *a], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            git("init", "-q")
            git("config", "user.email", "t@example.com")
            git("config", "user.name", "t")
            (repo / "docs").mkdir()
            (repo / "docs" / "faq.md").write_text("a\n")
            (repo / "main.go").write_text("package main\n")
            git("add", "-A")
            git("commit", "-q", "-m", "base")
            base = subprocess.check_output(["git", "-C", td, "rev-parse", "HEAD"], text=True).strip()
            (repo / "docs" / "faq.md").write_text("b\n")
            git("commit", "-q", "-am", "docs")
            docs = subprocess.check_output(["git", "-C", td, "rev-parse", "HEAD"], text=True).strip()
            (repo / "main.go").write_text("package main // x\n")
            git("commit", "-q", "-am", "code")
            code = subprocess.check_output(["git", "-C", td, "rev-parse", "HEAD"], text=True).strip()
            env = {k: v for k, v in os.environ.items() if not k.startswith("CDX_")}
            def run(b, h):
                e = dict(env, CDX_EVENT="pull_request", CDX_BASE=b, CDX_HEAD=h)
                return subprocess.run([sys.executable, "-I", "-B", str(SCRIPT)], cwd=td, env=e,
                                      stdout=subprocess.PIPE, text=True).stdout.strip()
            self.assertEqual(run(base, docs), "docs")
            self.assertEqual(run(base, code), "full")
            self.assertEqual(run(docs, docs), "full")


if __name__ == "__main__":
    unittest.main(verbosity=2)
