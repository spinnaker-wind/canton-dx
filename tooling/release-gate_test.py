#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Tests for tooling/release-gate.py. Standard library only; no network.

Each check is shown to pass on a good input and to fail on a bad input:
wrong Go version in a binary, differing release builds, a prior-version
match outside the allowlist, a missing built site, and a review matrix with
an open item or the wrong commit.
"""

import hashlib
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
GATE = HERE / "release-gate.py"
ROOT = HERE.parent
COMMIT = "a" * 40


def gate(*args, env=None):
    return subprocess.run([sys.executable, "-I", "-B", str(GATE), *map(str, args)],
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, env=env)


def sums(d):
    lines = []
    for p in sorted(Path(d).iterdir()):
        if p.name != "SHA256SUMS":
            lines.append(hashlib.sha256(p.read_bytes()).hexdigest() + "  " + p.name)
    (Path(d) / "SHA256SUMS").write_text("\n".join(lines) + "\n")


class GateTests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="release-gate-test."))

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    # ---------------------------------------------------------- go-version
    def test_go_version_matches_pin(self):
        binary = ROOT / "tooling" / "release-gate.py"  # not a Go binary
        r = gate("go-version", "--binary", binary, "--versions-env", ROOT / "tooling" / "versions.env")
        self.assertNotEqual(r.returncode, 0, r.stdout)

    def test_go_version_good_and_bad_binary(self):
        env = dict(os.environ, GOTOOLCHAIN="local", GOFLAGS="-mod=readonly")
        src = self.tmp / "src"
        src.mkdir()
        (src / "go.mod").write_text("module example.com/gate\n\ngo 1.21\n")
        (src / "main.go").write_text("package main\n\nfunc main() {}\n")
        good = self.tmp / "good"
        r = subprocess.run(["go", "build", "-o", str(good), "."], cwd=src, env=env, capture_output=True, text=True)
        if r.returncode != 0:
            self.skipTest("go build unavailable: " + r.stderr)
        pin = self.tmp / "versions.env"
        built = subprocess.run(["go", "env", "GOVERSION"], env=env, capture_output=True, text=True).stdout.strip()
        pin.write_text("GO_VERSION=" + built[2:] + "\n")
        r = gate("go-version", "--binary", good, "--versions-env", pin)
        self.assertEqual(r.returncode, 0, r.stdout)
        pin.write_text("GO_VERSION=1.0.0\n")
        r = gate("go-version", "--binary", good, "--versions-env", pin)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn("pinned GO_VERSION is 1.0.0", r.stdout)

    # ---------------------------------------------------------- compare
    def make_release(self, name, content=b"archive"):
        d = self.tmp / name
        d.mkdir()
        (d / "cdx_0.3.0_linux_amd64.tar.gz").write_bytes(content)
        (d / "cdx_0.3.0_darwin_arm64.tar.gz").write_bytes(b"darwin")
        sums(d)
        return d

    def test_compare_identical(self):
        a, b = self.make_release("a"), self.make_release("b")
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertEqual(r.returncode, 0, r.stdout)

    def test_compare_different_bytes(self):
        a, b = self.make_release("a"), self.make_release("b", b"changed")
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn("differs", r.stdout)

    def test_compare_missing_file(self):
        a, b = self.make_release("a"), self.make_release("b")
        (b / "cdx_0.3.0_darwin_arm64.tar.gz").unlink()
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertNotEqual(r.returncode, 0, r.stdout)

    def test_compare_bad_checksums(self):
        a, b = self.make_release("a"), self.make_release("b")
        (b / "SHA256SUMS").write_text("0" * 64 + "  cdx_0.3.0_linux_amd64.tar.gz\n")
        (a / "SHA256SUMS").write_text((b / "SHA256SUMS").read_text())
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn("SHA256SUMS does not verify", r.stdout)

    def test_compare_modules_metadata_ignores_only_binary_path(self):
        # The unshipped "go version -m" metadata records where each build
        # staged its binary. Only that path may differ.
        body = "\tpath\tgithub.com/spinnaker-wind/canton-dx/cmd/cdx\n\tdep\texample.com/dep\tv1.0.0\th1:abc=\n"
        pairs = []
        for name in ("linux_amd64", "darwin_arm64"):
            pairs.append("modules_%s.txt" % name)

        def releases(label, second_first="/b/stage/cdx: go1.27.5", second_body=body,
                     filename=None):
            a, b = self.make_release(label + "-a"), self.make_release(label + "-b")
            for f in pairs:
                (a / f).write_text("/a/stage/cdx: go1.27.5\n" + body)
                (b / f).write_text("/b/stage/cdx: go1.27.5\n" + body)
            target = filename or pairs[0]
            if filename is None:
                (b / target).write_text(second_first + "\n" + second_body)
            for d in (a, b):
                lines = [hashlib.sha256(p.read_bytes()).hexdigest() + "  " + p.name
                         for p in sorted(d.iterdir())
                         if p.name != "SHA256SUMS" and not p.name.startswith("modules_")]
                (d / "SHA256SUMS").write_text("\n".join(lines) + "\n")
            return a, b

        a, b = releases("meta-ok")
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertEqual(r.returncode, 0, r.stdout)

        # A different Go version on the same first line must fail.
        a, b = releases("meta-go", second_first="/b/stage/cdx: go1.27.4")
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertNotEqual(r.returncode, 0, r.stdout)

        # A changed dependency, or a path appearing on a later line, must fail.
        for label, changed in (("meta-dep", body.replace("v1.0.0", "v1.0.1")),
                               ("meta-later", body + "/b/stage/cdx: go1.27.5\n")):
            a, b = releases(label, second_body=changed)
            r = gate("compare", "--dir-a", a, "--dir-b", b)
            self.assertNotEqual(r.returncode, 0, r.stdout)

        # A malformed first line is not normalized.
        a, b = releases("meta-malformed", second_first="unexpected go1.27.5")
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertNotEqual(r.returncode, 0, r.stdout)

        # Metadata listed as a released, checksummed file must be identical.
        a, b = releases("meta-checksummed")
        sums(a)
        sums(b)
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertNotEqual(r.returncode, 0, r.stdout)

        # The same kind of difference in a shipped archive must fail.
        a, b = self.make_release("shipped-a", b"/a/stage/cdx: go1.27.5\n"), \
            self.make_release("shipped-b", b"/b/stage/cdx: go1.27.5\n")
        r = gate("compare", "--dir-a", a, "--dir-b", b)
        self.assertNotEqual(r.returncode, 0, r.stdout)

    # ---------------------------------------------------------- sweep
    def make_repo(self, files):
        repo = self.tmp / "repo"
        repo.mkdir()
        subprocess.run(["git", "init", "-q", str(repo)], check=True)
        for name, text in files.items():
            p = repo / name
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text(text)
        subprocess.run(["git", "-C", str(repo), "add", "-A"], check=True)
        return repo

    def test_sweep_allowlisted_passes_and_unlisted_fails(self):
        repo = self.make_repo({"CHANGELOG.md": "## [0.2.1]\n", "docs/faq.md": "current v0.3.0\n"})
        allow = self.tmp / "allow.txt"
        allow.write_text("tree:CHANGELOG.md | .* | history\n")
        site = self.tmp / "site"
        site.mkdir()
        (site / "index.html").write_text("<p>v0.3.0</p>")
        r = gate("sweep", "--root", repo, "--version", "0.3.0", "--allowlist", allow, "--site-dir", site)
        self.assertEqual(r.returncode, 0, r.stdout)
        (repo / "docs" / "faq.md").write_text("see the v0.2.0 release\n")
        r = gate("sweep", "--root", repo, "--version", "0.3.0", "--allowlist", allow, "--site-dir", site)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn("docs/faq.md", r.stdout)

    def test_sweep_site_and_binary(self):
        repo = self.make_repo({"README.md": "ok\n"})
        allow = self.tmp / "allow.txt"
        allow.write_text("binary:* | ^0\\.1\\.0$ | example Daml package version\n")
        site = self.tmp / "site"
        site.mkdir()
        (site / "index.html").write_text("<a href='/blob/v0.1.0/x'>old</a>")
        r = gate("sweep", "--root", repo, "--version", "0.3.0", "--allowlist", allow, "--site-dir", site)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn("site:index.html", r.stdout)
        (site / "index.html").write_text("<a href='/blob/v0.3.0/x'>new</a>")
        binary = self.tmp / "cdx"
        binary.write_bytes(b"\x00\x01demo-0.1.0.dar\x00 and v0.2.1 text\x00")
        r = gate("sweep", "--root", repo, "--version", "0.3.0", "--allowlist", allow, "--site-dir", site, "--binary", binary)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn("v0.2.1", r.stdout)

    def test_sweep_missing_site_fails(self):
        repo = self.make_repo({"README.md": "ok\n"})
        allow = self.tmp / "allow.txt"
        allow.write_text("")
        r = gate("sweep", "--root", repo, "--version", "0.3.0", "--allowlist", allow)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        r = gate("sweep", "--root", repo, "--version", "0.3.0", "--allowlist", allow, "--skip-site")
        self.assertEqual(r.returncode, 0, r.stdout)

    def test_sweep_anchor_form(self):
        repo = self.make_repo({"docs/x.md": "[old](installation.md#install-from-the-v020-release)\n"})
        allow = self.tmp / "allow.txt"
        allow.write_text("")
        r = gate("sweep", "--root", repo, "--version", "0.3.0", "--allowlist", allow, "--skip-site")
        self.assertNotEqual(r.returncode, 0, r.stdout)

    # ---------------------------------------------------------- matrix
    def write_matrix(self, status, commit=COMMIT):
        m = self.tmp / "MATRIX.md"
        m.write_text("# Matrix\n\nCandidate " + commit + "\n\n| # | Item | Status | Evidence |\n|---|---|---|---|\n"
                     "| 1 | first | LANDED | x |\n| 2 | second | " + status + " | y |\n")
        return m

    def test_matrix_closed(self):
        r = gate("matrix", "--matrix", self.write_matrix("LANDED"), "--commit", COMMIT)
        self.assertEqual(r.returncode, 0, r.stdout)

    def test_matrix_open_item(self):
        r = gate("matrix", "--matrix", self.write_matrix("PENDING"), "--commit", COMMIT)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn("not closed", r.stdout)

    def test_matrix_wrong_commit(self):
        r = gate("matrix", "--matrix", self.write_matrix("LANDED", "b" * 40), "--commit", COMMIT)
        self.assertNotEqual(r.returncode, 0, r.stdout)

    def test_matrix_missing(self):
        r = gate("matrix", "--matrix", self.tmp / "missing.md", "--commit", COMMIT)
        self.assertNotEqual(r.returncode, 0, r.stdout)


if __name__ == "__main__":
    unittest.main(verbosity=2)
