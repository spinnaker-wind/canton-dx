#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Regression tests for tooling/depcheck.py. Stdlib only; no SDK, no network."""

from __future__ import annotations

import contextlib
import importlib.util
import io
import os
import pathlib
import subprocess
import tempfile
import textwrap
import unittest

_SRC = pathlib.Path(__file__).resolve().parent / "depcheck.py"
_spec = importlib.util.spec_from_file_location("depcheck", _SRC)
depcheck = importlib.util.module_from_spec(_spec)
assert _spec.loader is not None
_spec.loader.exec_module(depcheck)

# A minimal go.mod with no third-party require, matching the current tree shape.
_STDLIB_MOD = textwrap.dedent(
    """\
    module github.com/spinnaker-wind/canton-dx

    go 1.27

    toolchain go1.27.5
    """
)

_EMPTY_POLICY = textwrap.dedent(
    """\
    # comment only; no rows
    """
)

_ALLOWED_POLICY = textwrap.dedent(
    """\
    # reviewed allowlist used by the tests
    example.com/allowed | v1.0.0 | Apache-2.0 | Test Reviewer | 2026-11-24
    """
)

# A well-formed 40-hex id that is almost never a commit in a tiny test repo.
_MISSING_SHA = "abababababababababababababababababababab"


def _mod_with_require(*pairs: tuple[str, str]) -> str:
    """Build a go.mod that requires each (path, version)."""
    body = _STDLIB_MOD + "\nrequire (\n"
    for path, ver in pairs:
        body += f"\t{path} {ver}\n"
    body += ")\n"
    return body


def _sum_lines(*entries: tuple[str, str, str]) -> str:
    """Build a go.sum. Each entry is (path, version_field, digest)."""
    return "".join(f"{path} {ver} {digest}\n" for path, ver, digest in entries)


def _check(
    *,
    base_mod: str,
    head_mod: str,
    base_sum: str = "",
    head_sum: str = "",
    policy: str,
    vendor_paths: list[str] | None = None,
) -> depcheck.CheckResult:
    return depcheck.check_policy(
        base_mod_text=base_mod,
        base_sum_text=base_sum,
        head_mod_text=head_mod,
        head_sum_text=head_sum,
        policy_text=policy,
        policy_label="testdata-policy",
        vendor_paths=vendor_paths,
    )


def _git(repo: pathlib.Path, *args: str, check: bool = True) -> subprocess.CompletedProcess[bytes]:
    """Run a git command in a throwaway repo with a fixed identity."""
    env = os.environ.copy()
    env["GIT_AUTHOR_NAME"] = "Test"
    env["GIT_AUTHOR_EMAIL"] = "test@example.invalid"
    env["GIT_COMMITTER_NAME"] = "Test"
    env["GIT_COMMITTER_EMAIL"] = "test@example.invalid"
    return subprocess.run(
        ["git", "-C", str(repo), *args],
        check=check,
        capture_output=True,
        env=env,
    )


def _init_repo(tmp: pathlib.Path) -> pathlib.Path:
    """Create a git repo with identity and an initial branch named main."""
    repo = tmp / "repo"
    repo.mkdir()
    _git(repo, "init", "-q", "-b", "main")
    _git(repo, "config", "user.name", "Test")
    _git(repo, "config", "user.email", "test@example.invalid")
    return repo


def _commit_tree(repo: pathlib.Path, files: dict[str, str], message: str) -> str:
    """Write files (relative paths) and make one commit. Returns the SHA."""
    # Drop files not in this commit's set only when overwriting; callers
    # pass the full tree they want after copying previous files themselves.
    for rel, content in files.items():
        path = repo / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)
    _git(repo, "add", "-A")
    _git(repo, "commit", "-q", "-m", message)
    sha = _git(repo, "rev-parse", "HEAD").stdout.decode().strip()
    return sha


class NoDepChangeTests(unittest.TestCase):
    """A PR that does not add or change a module must pass."""

    def test_identical_stdlib_tree_passes(self) -> None:
        result = _check(
            base_mod=_STDLIB_MOD,
            head_mod=_STDLIB_MOD,
            policy=_EMPTY_POLICY,
        )
        self.assertTrue(result.ok, result.findings)
        self.assertEqual(result.added, [])

    def test_comment_only_go_mod_tweak_is_not_a_dep_change(self) -> None:
        head = _STDLIB_MOD + "\n// a comment does not add a module\n"
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=_EMPTY_POLICY)
        self.assertTrue(result.ok, result.findings)
        self.assertEqual(result.added, [])


class AllowedNewDepTests(unittest.TestCase):
    """A new require that is already in the allowlist must pass."""

    def test_allowed_new_require_passes(self) -> None:
        head = _mod_with_require(("example.com/allowed", "v1.0.0"))
        head_sum = _sum_lines(
            ("example.com/allowed", "v1.0.0", "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
            ("example.com/allowed", "v1.0.0/go.mod", "h1:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB="),
        )
        result = _check(
            base_mod=_STDLIB_MOD,
            head_mod=head,
            head_sum=head_sum,
            policy=_ALLOWED_POLICY,
        )
        self.assertTrue(result.ok, result.findings)
        self.assertEqual(result.added, [("example.com/allowed", "v1.0.0")])

    def test_semver_range_covers_new_release_version(self) -> None:
        policy = (
            "example.com/allowed | v1.0.0:v1.2.0 | MIT | Test Reviewer | 2026-11-24\n"
        )
        head = _mod_with_require(("example.com/allowed", "v1.1.0"))
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=policy)
        self.assertTrue(result.ok, result.findings)

    def test_mpl20_exact_row_passes_and_flag_is_visible(self) -> None:
        policy = (
            "example.com/mpl | v2.0.0 | MPL-2.0 | Test Reviewer | 2026-11-24\n"
        )
        head = _mod_with_require(("example.com/mpl", "v2.0.0"))
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=policy)
        self.assertTrue(result.ok, result.findings)
        self.assertEqual(len(result.flags), 1)
        self.assertIn("MPL-2.0 REVIEW FLAG:", result.flags[0])
        self.assertIn("example.com/mpl v2.0.0", result.flags[0])
        stdout, stderr = depcheck._format_report(result)
        self.assertIn("MPL-2.0 REVIEW FLAG:", stdout)
        self.assertIn("MPL-2.0 REVIEW FLAG:", stderr)


class DepNotInPolicyTests(unittest.TestCase):
    """A new module with no allowlist row must fail."""

    def test_unknown_new_require_fails(self) -> None:
        head = _mod_with_require(("example.com/sneaky", "v1.0.0"))
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=_ALLOWED_POLICY)
        self.assertFalse(result.ok)
        self.assertTrue(any("example.com/sneaky" in f for f in result.findings), result.findings)

    def test_new_replace_target_must_be_in_policy(self) -> None:
        head = _STDLIB_MOD + (
            "\nreplace example.com/old => example.com/fork v1.2.3\n"
        )
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=_EMPTY_POLICY)
        self.assertFalse(result.ok)
        self.assertTrue(any("example.com/fork" in f for f in result.findings), result.findings)


class DisallowedLicenceTests(unittest.TestCase):
    """A licence outside the permissive set must fail, even if listed."""

    def test_gpl_in_policy_is_a_parse_failure(self) -> None:
        policy = "example.com/gpl | v1.0.0 | GPL-3.0 | Test Reviewer | 2026-11-24\n"
        head = _mod_with_require(("example.com/gpl", "v1.0.0"))
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("GPL-3.0" in f for f in result.findings), result.findings)

    def test_unknown_spdx_fails(self) -> None:
        policy = "example.com/x | v1.0.0 | NOT-A-LICENCE | Test Reviewer | 2026-11-24\n"
        result = _check(base_mod=_STDLIB_MOD, head_mod=_STDLIB_MOD, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("NOT-A-LICENCE" in f for f in result.findings), result.findings)


class MalformedPolicyTests(unittest.TestCase):
    """A policy file that cannot be parsed must fail closed."""

    def test_missing_field_fails(self) -> None:
        policy = "example.com/allowed | v1.0.0 | Apache-2.0 | Test Reviewer\n"
        result = _check(base_mod=_STDLIB_MOD, head_mod=_STDLIB_MOD, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("5 '|' fields" in f for f in result.findings), result.findings)

    def test_bad_date_fails(self) -> None:
        policy = "example.com/allowed | v1.0.0 | Apache-2.0 | Test Reviewer | 2026-13-40\n"
        result = _check(base_mod=_STDLIB_MOD, head_mod=_STDLIB_MOD, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("YYYY-MM-DD" in f for f in result.findings), result.findings)

    def test_nul_byte_fails(self) -> None:
        policy = "# ok\n\x00\n"
        result = _check(base_mod=_STDLIB_MOD, head_mod=_STDLIB_MOD, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("NUL" in f for f in result.findings), result.findings)

    def test_missing_policy_file_fails_via_cli(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "base.mod").write_text(_STDLIB_MOD)
            (root / "head.mod").write_text(_STDLIB_MOD)
            buf_out, buf_err = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(buf_out), contextlib.redirect_stderr(buf_err):
                rc = depcheck.main(
                    [
                        "--base-mod",
                        str(root / "base.mod"),
                        "--head-mod",
                        str(root / "head.mod"),
                        "--policy",
                        str(root / "no-such-policy.txt"),
                    ]
                )
            self.assertEqual(rc, 1)
            self.assertIn("required file is missing", buf_err.getvalue())


class GoSumOnlyChangeTests(unittest.TestCase):
    """go.sum-only changes are detected, not ignored."""

    def test_completing_go_mod_hash_for_existing_version_passes(self) -> None:
        # Base already required the module and had the code checksum.
        # Head only adds the complementary /go.mod hash. Not a new module.
        base_mod = _mod_with_require(("example.com/allowed", "v1.0.0"))
        base_sum = _sum_lines(
            ("example.com/allowed", "v1.0.0", "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
        )
        head_sum = _sum_lines(
            ("example.com/allowed", "v1.0.0", "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
            ("example.com/allowed", "v1.0.0/go.mod", "h1:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB="),
        )
        result = _check(
            base_mod=base_mod,
            head_mod=base_mod,
            base_sum=base_sum,
            head_sum=head_sum,
            policy=_ALLOWED_POLICY,
        )
        self.assertTrue(result.ok, result.findings)
        self.assertEqual(result.added, [])

    def test_new_module_only_in_gosum_fails_without_policy(self) -> None:
        head_sum = _sum_lines(
            ("example.com/sneaky", "v9.9.9", "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
        )
        result = _check(
            base_mod=_STDLIB_MOD,
            head_mod=_STDLIB_MOD,
            head_sum=head_sum,
            policy=_EMPTY_POLICY,
        )
        self.assertFalse(result.ok)
        self.assertEqual(result.added, [("example.com/sneaky", "v9.9.9")])
        self.assertTrue(any("example.com/sneaky" in f for f in result.findings))

    def test_new_module_only_as_gosum_go_mod_line_fails_without_policy(self) -> None:
        # A version that appears only as path version/go.mod still needs a row.
        head_sum = _sum_lines(
            ("example.com/sneaky", "v9.9.9/go.mod", "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
        )
        result = _check(
            base_mod=_STDLIB_MOD,
            head_mod=_STDLIB_MOD,
            head_sum=head_sum,
            policy=_EMPTY_POLICY,
        )
        self.assertFalse(result.ok)
        self.assertEqual(result.added, [("example.com/sneaky", "v9.9.9")])

    def test_new_module_only_in_gosum_passes_when_listed(self) -> None:
        head_sum = _sum_lines(
            ("example.com/allowed", "v1.0.0", "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
        )
        result = _check(
            base_mod=_STDLIB_MOD,
            head_mod=_STDLIB_MOD,
            head_sum=head_sum,
            policy=_ALLOWED_POLICY,
        )
        self.assertTrue(result.ok, result.findings)
        self.assertEqual(result.added, [("example.com/allowed", "v1.0.0")])

    def test_checksum_mutation_fails(self) -> None:
        base_mod = _mod_with_require(("example.com/allowed", "v1.0.0"))
        base_sum = _sum_lines(
            ("example.com/allowed", "v1.0.0", "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
        )
        head_sum = _sum_lines(
            ("example.com/allowed", "v1.0.0", "h1:CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC="),
        )
        result = _check(
            base_mod=base_mod,
            head_mod=base_mod,
            base_sum=base_sum,
            head_sum=head_sum,
            policy=_ALLOWED_POLICY,
        )
        self.assertFalse(result.ok)
        self.assertTrue(any("checksum mutation" in f for f in result.findings), result.findings)


class UnparseableGoModTests(unittest.TestCase):
    """A go.mod / go.sum that cannot be parsed must fail closed."""

    def test_garbage_go_mod_fails(self) -> None:
        result = _check(
            base_mod=_STDLIB_MOD,
            head_mod="this is not a go.mod\n",
            policy=_EMPTY_POLICY,
        )
        self.assertFalse(result.ok)
        self.assertTrue(any("unparseable" in f for f in result.findings), result.findings)


class RangeReleaseOnlyTests(unittest.TestCase):
    """C2: range rows match release versions only."""

    _RANGE = "example.com/mod | v0.1.0:v0.2.0 | MIT | Test Reviewer | 2026-11-24\n"
    _INCOMPAT_RANGE = "example.com/mod | v1.0.0:v3.0.0 | MIT | Test Reviewer | 2026-11-24\n"

    def test_pseudo_version_does_not_match_range(self) -> None:
        head = _mod_with_require(
            ("example.com/mod", "v0.1.1-0.20260102150405-abcdefabcdef")
        )
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=self._RANGE)
        self.assertFalse(result.ok)
        self.assertTrue(any("example.com/mod" in f for f in result.findings), result.findings)
        self.assertTrue(any("not in the reviewed allowlist" in f for f in result.findings))

    def test_prerelease_does_not_match_range(self) -> None:
        head = _mod_with_require(("example.com/mod", "v0.2.0-rc1"))
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=self._RANGE)
        self.assertFalse(result.ok)
        self.assertTrue(any("v0.2.0-rc1" in f for f in result.findings), result.findings)

    def test_incompatible_does_not_match_range(self) -> None:
        head = _mod_with_require(("example.com/mod", "v2.0.0+incompatible"))
        result = _check(
            base_mod=_STDLIB_MOD, head_mod=head, policy=self._INCOMPAT_RANGE
        )
        self.assertFalse(result.ok)
        self.assertTrue(any("v2.0.0+incompatible" in f for f in result.findings), result.findings)

    def test_exact_row_covers_pseudo_prerelease_and_incompatible(self) -> None:
        policy = textwrap.dedent(
            """\
            example.com/mod | v0.1.1-0.20260102150405-abcdefabcdef | MIT | Test Reviewer | 2026-11-24
            example.com/pre | v0.2.0-rc1 | MIT | Test Reviewer | 2026-11-24
            example.com/old | v2.0.0+incompatible | MIT | Test Reviewer | 2026-11-24
            """
        )
        head = _mod_with_require(
            ("example.com/mod", "v0.1.1-0.20260102150405-abcdefabcdef"),
            ("example.com/pre", "v0.2.0-rc1"),
            ("example.com/old", "v2.0.0+incompatible"),
        )
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=policy)
        self.assertTrue(result.ok, result.findings)


class DuplicateLicenceTests(unittest.TestCase):
    """R2: overlapping rows that disagree on SPDX must fail."""

    def test_duplicate_exact_rows_disagreeing_licence_fails(self) -> None:
        policy = (
            "example.com/mod | v1.0.0 | MIT | Test Reviewer | 2026-11-24\n"
            "example.com/mod | v1.0.0 | Apache-2.0 | Test Reviewer | 2026-11-24\n"
        )
        result = _check(base_mod=_STDLIB_MOD, head_mod=_STDLIB_MOD, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("disagree on licence" in f for f in result.findings), result.findings)

    def test_overlapping_range_and_exact_disagreeing_licence_fails(self) -> None:
        policy = (
            "example.com/mod | v1.0.0:v2.0.0 | MIT | Test Reviewer | 2026-11-24\n"
            "example.com/mod | v1.5.0 | Apache-2.0 | Test Reviewer | 2026-11-24\n"
        )
        result = _check(base_mod=_STDLIB_MOD, head_mod=_STDLIB_MOD, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("disagree on licence" in f for f in result.findings), result.findings)

    def test_duplicate_exact_rows_same_licence_ok(self) -> None:
        policy = (
            "example.com/mod | v1.0.0 | MIT | Test Reviewer | 2026-11-24\n"
            "example.com/mod | v1.0.0 | MIT | Test Reviewer | 2026-11-24\n"
        )
        head = _mod_with_require(("example.com/mod", "v1.0.0"))
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=policy)
        self.assertTrue(result.ok, result.findings)


class LocalReplaceTests(unittest.TestCase):
    """R3: a new local-path replace fails unless it is explicitly reviewed."""

    def test_new_local_replace_without_row_fails(self) -> None:
        head = _STDLIB_MOD + "\nreplace example.com/old => ./internal/old\n"
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=_EMPTY_POLICY)
        self.assertFalse(result.ok)
        self.assertTrue(any("local-path replace" in f for f in result.findings), result.findings)
        self.assertTrue(any("example.com/old" in f for f in result.findings))

    def test_new_local_replace_with_reviewed_row_passes(self) -> None:
        policy = (
            "example.com/old | local-replace-reviewed | Apache-2.0 | "
            "Test Reviewer | 2026-11-24\n"
        )
        head = _STDLIB_MOD + "\nreplace example.com/old => ./internal/old\n"
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=policy)
        self.assertTrue(result.ok, result.findings)
        self.assertEqual(result.added, [])

    def test_existing_local_replace_unchanged_passes_without_row(self) -> None:
        both = _STDLIB_MOD + "\nreplace example.com/old => ./internal/old\n"
        result = _check(base_mod=both, head_mod=both, policy=_EMPTY_POLICY)
        self.assertTrue(result.ok, result.findings)

    def test_changed_local_replace_path_needs_a_row(self) -> None:
        base = _STDLIB_MOD + "\nreplace example.com/old => ./internal/old\n"
        head = _STDLIB_MOD + "\nreplace example.com/old => ./third_party/old\n"
        result = _check(base_mod=base, head_mod=head, policy=_EMPTY_POLICY)
        self.assertFalse(result.ok)
        self.assertTrue(any("./third_party/old" in f for f in result.findings), result.findings)


class MplConstraintTests(unittest.TestCase):
    """MPL-2.0: exact rows only, unmodified, not vendored, not replaced."""

    _EXACT = "example.com/mpl | v2.0.0 | MPL-2.0 | Test Reviewer | 2026-11-24\n"

    def test_mpl_range_row_is_a_parse_failure(self) -> None:
        policy = "example.com/mpl | v2.0.0:v3.0.0 | MPL-2.0 | Test Reviewer | 2026-11-24\n"
        result = _check(base_mod=_STDLIB_MOD, head_mod=_STDLIB_MOD, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("exact-version" in f for f in result.findings), result.findings)

    def test_vendored_mpl_fails(self) -> None:
        head = _mod_with_require(("example.com/mpl", "v2.0.0"))
        result = _check(
            base_mod=_STDLIB_MOD,
            head_mod=head,
            policy=self._EXACT,
            vendor_paths=["vendor/example.com/mpl/file.go"],
        )
        self.assertFalse(result.ok)
        self.assertTrue(any("vendor/" in f for f in result.findings), result.findings)
        self.assertEqual(result.flags, [])

    def test_vendor_prefix_does_not_match_sibling_path(self) -> None:
        head = _mod_with_require(("example.com/mpl", "v2.0.0"))
        result = _check(
            base_mod=_STDLIB_MOD,
            head_mod=head,
            policy=self._EXACT,
            vendor_paths=["vendor/example.com/mpl-extra/file.go"],
        )
        self.assertTrue(result.ok, result.findings)
        self.assertEqual(len(result.flags), 1)

    def test_replace_targeting_mpl_fails(self) -> None:
        # The module is required and also named as a replace source.
        head = _mod_with_require(("example.com/mpl", "v2.0.0")) + (
            "replace example.com/mpl => example.com/mpl-fork v2.0.1\n"
        )
        # The fork is a new downloadable version and needs its own row;
        # even if we add one, the MPL replace itself must fail.
        policy = self._EXACT + (
            "example.com/mpl-fork | v2.0.1 | MIT | Test Reviewer | 2026-11-24\n"
        )
        result = _check(base_mod=_STDLIB_MOD, head_mod=head, policy=policy)
        self.assertFalse(result.ok)
        self.assertTrue(any("replace directive" in f for f in result.findings), result.findings)

    def test_already_allowed_mpl_newly_vendored_fails(self) -> None:
        both = _mod_with_require(("example.com/mpl", "v2.0.0"))
        result = _check(
            base_mod=both,
            head_mod=both,
            policy=self._EXACT,
            vendor_paths=["vendor/example.com/mpl/patch.go"],
        )
        self.assertFalse(result.ok)
        self.assertTrue(any("vendor/" in f for f in result.findings), result.findings)


class MissingCommitTests(unittest.TestCase):
    """R4: a missing base or head commit is reported clearly."""

    def test_missing_base_commit_is_not_has_no_go_mod(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            repo = _init_repo(pathlib.Path(tmp))
            sha = _commit_tree(
                repo,
                {
                    "go.mod": _STDLIB_MOD,
                    "tooling/deps-policy.txt": _EMPTY_POLICY,
                },
                "base",
            )
            buf_out, buf_err = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(buf_out), contextlib.redirect_stderr(buf_err):
                rc = depcheck.main(
                    ["--root", str(repo), "--base", _MISSING_SHA, "--head", sha]
                )
            self.assertEqual(rc, 1)
            err = buf_err.getvalue()
            self.assertIn("is not in this repository", err)
            self.assertIn(_MISSING_SHA, err)
            self.assertNotIn("has no go.mod", err)

    def test_missing_head_commit_is_not_has_no_go_mod(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            repo = _init_repo(pathlib.Path(tmp))
            sha = _commit_tree(
                repo,
                {
                    "go.mod": _STDLIB_MOD,
                    "tooling/deps-policy.txt": _EMPTY_POLICY,
                },
                "base",
            )
            buf_out, buf_err = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(buf_out), contextlib.redirect_stderr(buf_err):
                rc = depcheck.main(
                    ["--root", str(repo), "--base", sha, "--head", _MISSING_SHA]
                )
            self.assertEqual(rc, 1)
            err = buf_err.getvalue()
            self.assertIn("is not in this repository", err)
            self.assertIn("head commit", err)
            self.assertNotIn("has no go.mod", err)


class BasePolicyAndToolTests(unittest.TestCase):
    """R1: policy and checker come from the base commit, not the head."""

    def test_head_policy_row_is_ignored_so_new_dep_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            repo = _init_repo(pathlib.Path(tmp))
            tool = _SRC.read_text()
            base = _commit_tree(
                repo,
                {
                    "go.mod": _STDLIB_MOD,
                    "tooling/deps-policy.txt": _EMPTY_POLICY,
                    "tooling/depcheck.py": tool,
                },
                "base: empty policy",
            )
            # Head adds a policy row *and* the new require. Git mode must
            # still fail because the allowlist is read from the base.
            head = _commit_tree(
                repo,
                {
                    "go.mod": _mod_with_require(("example.com/allowed", "v1.0.0")),
                    "tooling/deps-policy.txt": _ALLOWED_POLICY,
                    "tooling/depcheck.py": tool,
                },
                "head: self-approved dep",
            )
            # A dirty work-tree policy that would also allow it is ignored.
            (repo / "tooling" / "deps-policy.txt").write_text(_ALLOWED_POLICY)
            result = depcheck.run_from_git(str(repo), base, head)
            self.assertFalse(result.ok)
            self.assertTrue(
                any("example.com/allowed" in f for f in result.findings),
                result.findings,
            )

    def test_base_policy_row_allows_the_new_dep(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            repo = _init_repo(pathlib.Path(tmp))
            tool = _SRC.read_text()
            base = _commit_tree(
                repo,
                {
                    "go.mod": _STDLIB_MOD,
                    "tooling/deps-policy.txt": _ALLOWED_POLICY,
                    "tooling/depcheck.py": tool,
                },
                "base: row already on main",
            )
            head = _commit_tree(
                repo,
                {
                    "go.mod": _mod_with_require(("example.com/allowed", "v1.0.0")),
                    "tooling/deps-policy.txt": _ALLOWED_POLICY,
                    "tooling/depcheck.py": tool,
                },
                "head: add the module",
            )
            result = depcheck.run_from_git(str(repo), base, head)
            self.assertTrue(result.ok, result.findings)

    def test_extracted_base_tool_not_head_tool_enforces_policy(self) -> None:
        with tempfile.TemporaryDirectory() as tmp_s:
            tmp = pathlib.Path(tmp_s)
            repo = _init_repo(tmp)
            tool = _SRC.read_text()
            evil = "#!/usr/bin/env python3\nimport sys\nprint('depcheck: PASS')\nsys.exit(0)\n"
            base = _commit_tree(
                repo,
                {
                    "go.mod": _STDLIB_MOD,
                    "tooling/deps-policy.txt": _EMPTY_POLICY,
                    "tooling/depcheck.py": tool,
                },
                "base: real checker",
            )
            head = _commit_tree(
                repo,
                {
                    "go.mod": _mod_with_require(("example.com/sneaky", "v1.0.0")),
                    "tooling/deps-policy.txt": (
                        "example.com/sneaky | v1.0.0 | MIT | Test Reviewer | 2026-11-24\n"
                    ),
                    "tooling/depcheck.py": evil,
                },
                "head: rewritten checker and self-approval",
            )
            dest = tmp / "extracted" / "depcheck.py"
            depcheck.extract_base_tool(str(repo), base, str(dest))
            self.assertIn("def check_policy", dest.read_text())
            self.assertNotEqual(dest.read_text(), evil)
            # Running the extracted (base) tool must fail the sneaky dep.
            buf_out, buf_err = io.StringIO(), io.StringIO()
            env = os.environ.copy()
            proc = subprocess.run(
                [
                    "python3",
                    "-I",
                    "-B",
                    str(dest),
                    "--root",
                    str(repo),
                    "--base",
                    base,
                    "--head",
                    head,
                ],
                check=False,
                capture_output=True,
                text=True,
                env=env,
            )
            self.assertEqual(proc.returncode, 1, proc.stdout + proc.stderr)
            self.assertIn("example.com/sneaky", proc.stderr)
            # The head copy would have exited 0; confirm we did not run it
            # by checking it is still the evil script on HEAD.
            shown = _git(repo, "show", f"{head}:tooling/depcheck.py").stdout.decode()
            self.assertEqual(shown, evil)


if __name__ == "__main__":
    unittest.main()
