#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
# Fail-closed licence and go.mod/go.sum change checker for canton-dx.
# Standard-library Python 3 only. No network. See tooling/depcheck.md.
"""Compare two sides of a Go module graph and enforce tooling/deps-policy.txt."""

from __future__ import annotations

import argparse
import calendar
import os
import re
import subprocess
import sys
from typing import Iterable

# Permitted SPDX identifiers. Names must match the policy file exactly.
# MPL-2.0 is allowed only on an exact-version row (never a range), only
# when the module is unmodified and not vendored, and only when no
# replace directive names it. The checker then prints a visible
# "MPL-2.0 REVIEW FLAG" in the CI log.
LICENCE_PERMISSIVE = frozenset(
    {
        "Apache-2.0",
        "MIT",
        "BSD-2-Clause",
        "BSD-3-Clause",
        "ISC",
    }
)
LICENCE_FLAGGED_REVIEW = frozenset({"MPL-2.0"})

# A local-path replace (`=> ./foo`) is a failure unless a policy row for
# the replaced module uses this exact version-spec token.
LOCAL_REPLACE_SPEC = "local-replace-reviewed"

# Release-only dotted semver: vX.Y.Z with no pre-release and no +build
# or +incompatible suffix. Range endpoints and range candidates must
# match this. Pseudo-versions, pre-releases and +incompatible versions
# may appear only on exact-version rows.
_RELEASE_RE = re.compile(
    r"^v(?P<major>0|[1-9]\d*)\.(?P<minor>0|[1-9]\d*)\.(?P<patch>0|[1-9]\d*)$"
)

# A Go module path is conservative: no spaces, no backslash, at least one
# path element. We do not try to implement the full spec; a path that
# fails this is a parse error (fail-closed).
_MODULE_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._~/-]*[A-Za-z0-9]$")

# YYYY-MM-DD with a real calendar day (checked later with calendar).
_DATE_RE = re.compile(r"^(\d{4})-(\d{2})-(\d{2})$")

# Maximum length of any single policy field or module path we will
# accept, so a huge paste cannot balloon the output.
_MAX_FIELD = 256

# Paths git-show may fetch in git mode. Anything else is refused so a
# caller cannot use this program as a general git-show wrapper.
_GIT_SHOW_PATHS = frozenset({"go.mod", "go.sum", "tooling/deps-policy.txt"})


class DepcheckError(Exception):
    """A single fail-closed finding. The message is already safe to print."""


class Replace:
    """One go.mod replace directive, local or remote."""

    def __init__(
        self,
        old_path: str,
        old_ver: str,
        new_path: str,
        new_ver: str,
        is_local: bool,
    ) -> None:
        self.old_path = old_path
        self.old_ver = old_ver
        self.new_path = new_path
        self.new_ver = new_ver
        self.is_local = is_local

    def local_key(self) -> tuple[str, str, str]:
        """Identity of a local replace for base-vs-head comparison."""
        return (self.old_path, self.old_ver, self.new_path)


class GoMod:
    """Parsed go.mod: downloadable versions plus every replace directive."""

    def __init__(self) -> None:
        self.versions: dict[str, set[str]] = {}
        self.replaces: list[Replace] = []


# ---------------------------------------------------------------------------
# go.mod / go.sum parsers
# ---------------------------------------------------------------------------


def _strip_gomod_comment(line: str) -> str:
    """Drop a // comment from a go.mod line, respecting that // starts a comment."""
    # go.mod comments are // to end of line. Strings in go.mod are rare
    # (module paths are bare tokens). We do not parse quoted strings.
    pos = line.find("//")
    if pos == -1:
        return line
    return line[:pos]


def parse_gomod(text: str, *, label: str) -> GoMod:
    """Parse a go.mod into requires (and remote replace targets) plus replaces.

    A local replace (`=> ./foo`, `../foo`, or `/abs`) is recorded on
    GoMod.replaces with is_local True and is not added to versions.
    Raises DepcheckError if the file cannot be parsed.
    """
    if "\x00" in text:
        raise DepcheckError(f"{label}: go.mod contains a NUL byte; refusing to parse")
    parsed = GoMod()
    # Track a require ( or replace ( block. Value is the directive name.
    block: str | None = None
    lines = text.split("\n")
    for lineno, raw in enumerate(lines, start=1):
        # Keep CR out of tokens: a stray \\r is a parse error, not a
        # silent trim, so a crafted file cannot hide a token.
        if "\r" in raw:
            raise DepcheckError(f"{label}:{lineno}: carriage return in go.mod line")
        line = _strip_gomod_comment(raw).strip()
        if not line:
            continue
        if block is None:
            if line in ("require (", "replace ("):
                block = line.split()[0]
                continue
            if line.startswith("require ") or line.startswith("replace "):
                _parse_gomod_directive(line, parsed, label, lineno)
                continue
            # Other top-level directives (module, go, toolchain, exclude,
            # retract, godebug, ignore) are accepted without being stored.
            first = line.split()[0]
            if first in {
                "module",
                "go",
                "toolchain",
                "exclude",
                "retract",
                "godebug",
                "ignore",
                "tool",
            }:
                if line.endswith("(") and first in {"exclude", "retract", "tool", "godebug", "ignore"}:
                    block = "skip"
                continue
            if line == ")":
                raise DepcheckError(f"{label}:{lineno}: unexpected ')'")
            raise DepcheckError(
                f"{label}:{lineno}: unparseable go.mod line: {line!r}"
            )
        # Inside a block.
        if line == ")":
            block = None
            continue
        if block == "skip":
            continue
        if block == "require":
            _parse_require_spec(line, parsed, label, lineno)
            continue
        if block == "replace":
            _parse_replace_spec(line, parsed, label, lineno)
            continue
        raise DepcheckError(f"{label}:{lineno}: internal parser error")
    if block is not None:
        raise DepcheckError(f"{label}: unclosed {block} block in go.mod")
    return parsed


def _parse_gomod_directive(line: str, parsed: GoMod, label: str, lineno: int) -> None:
    """Parse a single-line require or replace directive."""
    if line.startswith("require "):
        _parse_require_spec(line[len("require ") :].strip(), parsed, label, lineno)
        return
    if line.startswith("replace "):
        _parse_replace_spec(line[len("replace ") :].strip(), parsed, label, lineno)
        return
    raise DepcheckError(f"{label}:{lineno}: not a require/replace directive")


def _add_mod(parsed: GoMod, path: str, version: str) -> None:
    """Record a downloadable module path and version."""
    parsed.versions.setdefault(path, set()).add(version)


def _parse_require_spec(spec: str, parsed: GoMod, label: str, lineno: int) -> None:
    """Parse 'path version' from a require line. Fails if the shape is wrong."""
    parts = spec.split()
    if len(parts) != 2:
        raise DepcheckError(
            f"{label}:{lineno}: require needs 'path version', got {spec!r}"
        )
    path, version = parts
    if not _MODULE_RE.match(path):
        raise DepcheckError(f"{label}:{lineno}: bad module path {path!r}")
    if not version or len(version) > _MAX_FIELD:
        raise DepcheckError(f"{label}:{lineno}: bad module version {version!r}")
    if version.startswith("./") or version.startswith("../") or version.startswith("/"):
        raise DepcheckError(f"{label}:{lineno}: require version looks like a path")
    _add_mod(parsed, path, version)


def _parse_replace_spec(spec: str, parsed: GoMod, label: str, lineno: int) -> None:
    """Parse a replace directive, record it, and add a remote target version.

    Forms:
      old [oldver] => new [newver]
      old [oldver] => ./local   (local; no downloadable version recorded)
    A remote target module@version is in play as a dependency.
    """
    if "=>" not in spec:
        raise DepcheckError(f"{label}:{lineno}: replace without '=>': {spec!r}")
    left, right = spec.split("=>", 1)
    left_parts = left.split()
    right_parts = right.split()
    if not left_parts or len(left_parts) > 2:
        raise DepcheckError(f"{label}:{lineno}: bad replace left-hand side")
    if not right_parts or len(right_parts) > 2:
        raise DepcheckError(f"{label}:{lineno}: bad replace right-hand side")
    old_path = left_parts[0]
    if not _MODULE_RE.match(old_path):
        raise DepcheckError(f"{label}:{lineno}: bad replace source path {old_path!r}")
    old_ver = left_parts[1] if len(left_parts) == 2 else ""
    new_path = right_parts[0]
    is_local = (
        new_path.startswith("./")
        or new_path.startswith("../")
        or new_path.startswith("/")
    )
    if is_local:
        if len(new_path) > _MAX_FIELD:
            raise DepcheckError(f"{label}:{lineno}: replace local path too long")
        parsed.replaces.append(Replace(old_path, old_ver, new_path, "", True))
        return
    if not _MODULE_RE.match(new_path):
        raise DepcheckError(f"{label}:{lineno}: bad replace target path {new_path!r}")
    new_ver = right_parts[1] if len(right_parts) == 2 else ""
    if not new_ver:
        raise DepcheckError(
            f"{label}:{lineno}: replace target {new_path} has no version "
            "(local path replaces are written with ./ or /)"
        )
    if len(new_ver) > _MAX_FIELD:
        raise DepcheckError(f"{label}:{lineno}: replace target version too long")
    parsed.replaces.append(Replace(old_path, old_ver, new_path, new_ver, False))
    _add_mod(parsed, new_path, new_ver)


def parse_gosum(text: str, *, label: str) -> dict[tuple[str, str], set[str]]:
    """Return {(path, version): {hash-line, ...}} from a go.sum file.

    The version here is the module version *without* the /go.mod suffix;
    both the code checksum and the go.mod checksum are stored under the
    same (path, version) key so we can detect a checksum mutation.
    An empty file or a missing file (caller passes "") is valid.
    A version that appears *only* as a `version/go.mod` line is still a
    (path, version) in play and needs a policy row if it is new.
    """
    if "\x00" in text:
        raise DepcheckError(f"{label}: go.sum contains a NUL byte; refusing to parse")
    out: dict[tuple[str, str], set[str]] = {}
    for lineno, raw in enumerate(text.split("\n"), start=1):
        if "\r" in raw:
            raise DepcheckError(f"{label}:{lineno}: carriage return in go.sum line")
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        parts = line.split()
        # go.sum: path version hash   (exactly 3 fields)
        if len(parts) != 3:
            raise DepcheckError(
                f"{label}:{lineno}: go.sum line must be 'path version hash'"
            )
        path, version_field, digest = parts
        if not _MODULE_RE.match(path):
            raise DepcheckError(f"{label}:{lineno}: bad module path {path!r}")
        if not digest.startswith("h1:") or len(digest) > _MAX_FIELD:
            raise DepcheckError(f"{label}:{lineno}: bad go.sum digest {digest!r}")
        if version_field.endswith("/go.mod"):
            version = version_field[: -len("/go.mod")]
        else:
            version = version_field
        if not version or len(version) > _MAX_FIELD:
            raise DepcheckError(f"{label}:{lineno}: bad go.sum version")
        key = (path, version)
        out.setdefault(key, set()).add(f"{version_field} {digest}")
    return out


# ---------------------------------------------------------------------------
# Policy file
# ---------------------------------------------------------------------------


class PolicyRow:
    """One reviewed allowlist row. Fields are already validated."""

    def __init__(
        self,
        module: str,
        version_spec: str,
        spdx: str,
        reviewed_by: str,
        reviewed_date: str,
        lineno: int,
    ) -> None:
        self.module = module
        self.version_spec = version_spec
        self.spdx = spdx
        self.reviewed_by = reviewed_by
        self.reviewed_date = reviewed_date
        self.lineno = lineno

    @property
    def is_range(self) -> bool:
        return ":" in self.version_spec

    @property
    def is_local_replace(self) -> bool:
        return self.version_spec == LOCAL_REPLACE_SPEC


def parse_policy(text: str, *, label: str) -> list[PolicyRow]:
    """Parse tooling/deps-policy.txt. Any malformed line is a failure."""
    if "\x00" in text:
        raise DepcheckError(f"{label}: policy contains a NUL byte; refusing to parse")
    rows: list[PolicyRow] = []
    for lineno, raw in enumerate(text.split("\n"), start=1):
        if "\r" in raw:
            raise DepcheckError(f"{label}:{lineno}: carriage return in policy line")
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        fields = [part.strip() for part in line.split("|")]
        if len(fields) != 5:
            raise DepcheckError(
                f"{label}:{lineno}: expected 5 '|' fields (module, version, "
                f"SPDX, reviewed-by, date), got {len(fields)}"
            )
        module, version_spec, spdx, reviewed_by, reviewed_date = fields
        for name, value in (
            ("module", module),
            ("version", version_spec),
            ("SPDX", spdx),
            ("reviewed-by", reviewed_by),
            ("date", reviewed_date),
        ):
            if not value:
                raise DepcheckError(f"{label}:{lineno}: empty {name} field")
            if len(value) > _MAX_FIELD:
                raise DepcheckError(f"{label}:{lineno}: {name} field longer than {_MAX_FIELD}")
            # Printable ASCII only: no control characters, no non-ASCII.
            if any(ord(ch) < 0x20 or ord(ch) > 0x7E for ch in value):
                raise DepcheckError(
                    f"{label}:{lineno}: {name} field is not printable ASCII"
                )
        if not _MODULE_RE.match(module):
            raise DepcheckError(f"{label}:{lineno}: bad module path {module!r}")
        if not _valid_version_spec(version_spec):
            raise DepcheckError(
                f"{label}:{lineno}: bad version or range {version_spec!r}"
            )
        if spdx not in LICENCE_PERMISSIVE and spdx not in LICENCE_FLAGGED_REVIEW:
            raise DepcheckError(
                f"{label}:{lineno}: licence {spdx!r} is not in the permissive "
                "allowlist (Apache-2.0, MIT, BSD-2-Clause, BSD-3-Clause, "
                "ISC) or the flagged-review set (MPL-2.0)"
            )
        if spdx in LICENCE_FLAGGED_REVIEW and ":" in version_spec:
            raise DepcheckError(
                f"{label}:{lineno}: MPL-2.0 is allowed only on an exact-version "
                "row, not a range (pseudo-versions, pre-releases and "
                "+incompatible also need exact rows)"
            )
        if spdx in LICENCE_FLAGGED_REVIEW and version_spec == LOCAL_REPLACE_SPEC:
            raise DepcheckError(
                f"{label}:{lineno}: MPL-2.0 cannot be paired with "
                f"{LOCAL_REPLACE_SPEC}; a replace of an MPL-2.0 module is a failure"
            )
        if not _valid_date(reviewed_date):
            raise DepcheckError(
                f"{label}:{lineno}: date must be a real YYYY-MM-DD, got {reviewed_date!r}"
            )
        rows.append(
            PolicyRow(module, version_spec, spdx, reviewed_by, reviewed_date, lineno)
        )
    _reject_disagreeing_overlaps(rows, label=label)
    return rows


def _reject_disagreeing_overlaps(rows: list[PolicyRow], *, label: str) -> None:
    """Fail if two rows cover the same module/version with different SPDX."""
    for i, a in enumerate(rows):
        for b in rows[i + 1 :]:
            if a.spdx == b.spdx:
                continue
            if not _rows_overlap(a, b):
                continue
            raise DepcheckError(
                f"{label}: rows {a.lineno} and {b.lineno} both cover "
                f"{a.module} but disagree on licence ({a.spdx} vs {b.spdx})"
            )


def _rows_overlap(a: PolicyRow, b: PolicyRow) -> bool:
    """True if two rows can cover the same module version (or the same local replace)."""
    if a.module != b.module:
        return False
    if a.is_local_replace or b.is_local_replace:
        return a.is_local_replace and b.is_local_replace
    if not a.is_range and not b.is_range:
        return a.version_spec == b.version_spec
    if not a.is_range:
        return version_matches_spec(a.version_spec, b.version_spec)
    if not b.is_range:
        return version_matches_spec(b.version_spec, a.version_spec)
    a_lo, _, a_hi = a.version_spec.partition(":")
    b_lo, _, b_hi = b.version_spec.partition(":")
    lo_a, hi_a = _semver_tuple(a_lo), _semver_tuple(a_hi)
    lo_b, hi_b = _semver_tuple(b_lo), _semver_tuple(b_hi)
    if None in (lo_a, hi_a, lo_b, hi_b):
        return False
    return lo_a <= hi_b and lo_b <= hi_a


def _valid_date(value: str) -> bool:
    """True if value is a real Gregorian calendar date in YYYY-MM-DD."""
    m = _DATE_RE.match(value)
    if not m:
        return False
    year, month, day = int(m.group(1)), int(m.group(2)), int(m.group(3))
    if month < 1 or month > 12:
        return False
    last = calendar.monthrange(year, month)[1]
    return 1 <= day <= last


def _valid_version_spec(spec: str) -> bool:
    """True if spec is an exact token, a release-only range, or local-replace-reviewed."""
    if spec == LOCAL_REPLACE_SPEC:
        return True
    if ":" in spec:
        left, sep, right = spec.partition(":")
        if not sep or not left or not right:
            return False
        # Range endpoints must be release versions (no pre, no +build).
        return _RELEASE_RE.match(left) is not None and _RELEASE_RE.match(right) is not None
    # Exact: non-empty, no spaces, typical Go version token (v... or a
    # pseudo-version, including +incompatible). Fail closed on whitespace
    # or path-like values.
    if not spec or any(ch.isspace() for ch in spec):
        return False
    if spec.startswith("./") or spec.startswith("../") or spec.startswith("/"):
        return False
    return True


def _semver_tuple(version: str) -> tuple[int, int, int] | None:
    """Return a comparable (major, minor, patch), or None if not a release."""
    m = _RELEASE_RE.match(version)
    if not m:
        return None
    return (int(m.group("major")), int(m.group("minor")), int(m.group("patch")))


def version_matches_spec(version: str, spec: str) -> bool:
    """True if version is allowed by an exact spec or an inclusive release range.

    A range matches only a release version (vX.Y.Z). Pseudo-versions
    (for example v0.1.1-0.20260102150405-abcdefabcdef), pre-releases
    (v0.2.0-rc1) and +incompatible / +build versions do not match a
    range; they need their own exact-version row. A local-replace-reviewed
    spec never matches a module version.
    """
    if spec == LOCAL_REPLACE_SPEC:
        return False
    if ":" not in spec:
        return version == spec
    if _semver_tuple(version) is None:
        return False
    left, _, right = spec.partition(":")
    got = _semver_tuple(version)
    lo = _semver_tuple(left)
    hi = _semver_tuple(right)
    if got is None or lo is None or hi is None:
        return False
    return lo <= got <= hi


def find_policy_rows(
    rows: Iterable[PolicyRow], module: str, version: str
) -> list[PolicyRow]:
    """Return every policy row that covers this module version."""
    return [
        row
        for row in rows
        if row.module == module and version_matches_spec(version, row.version_spec)
    ]


def find_local_replace_row(rows: Iterable[PolicyRow], module: str) -> PolicyRow | None:
    """Return the local-replace-reviewed row for a module, or None."""
    for row in rows:
        if row.module == module and row.is_local_replace:
            return row
    return None


# ---------------------------------------------------------------------------
# Diff of the two sides
# ---------------------------------------------------------------------------


def in_play_versions(
    gomod: GoMod, gosum: dict[tuple[str, str], set[str]]
) -> set[tuple[str, str]]:
    """Module versions that count as dependencies on one side of the diff.

    Includes require versions, remote replace *targets*, and every go.sum
    (path, version), including versions that appear only as a
    `version/go.mod` checksum line. Empty versions are dropped.
    """
    out: set[tuple[str, str]] = set()
    for path, vers in gomod.versions.items():
        for ver in vers:
            if ver:
                out.add((path, ver))
    for path, ver in gosum:
        out.add((path, ver))
    return out


def checksum_mutations(
    base_sum: dict[tuple[str, str], set[str]],
    head_sum: dict[tuple[str, str], set[str]],
) -> list[tuple[str, str]]:
    """(path, version) pairs whose go.sum hash *set* changed, not merely grew.

    Completing a sum (head has a superset of the same hash lines, e.g.
    adding the /go.mod line) is not a mutation. Replacing or dropping a
    previously recorded hash is a mutation and is always a failure.
    """
    mutated: list[tuple[str, str]] = []
    for key, base_hashes in base_sum.items():
        head_hashes = head_sum.get(key)
        if head_hashes is None:
            # A version dropped from go.sum is not a *new* dep; we do
            # not fail just because a sum line was removed (the module
            # may have been dropped from go.mod too). New/changed check
            # covers additions; this function covers tampering with an
            # existing recorded checksum.
            continue
        if not base_hashes.issubset(head_hashes):
            mutated.append(key)
    return sorted(mutated)


def module_is_vendored(module: str, vendor_paths: Iterable[str]) -> bool:
    """True if vendor/ contains this module path as a directory prefix.

    `vendor/example.com/mpl` and `vendor/example.com/mpl/file.go` match
    `example.com/mpl`. `vendor/example.com/mpl-extra` does not.
    """
    prefix = f"vendor/{module}"
    for path in vendor_paths:
        if path == prefix or path.startswith(prefix + "/"):
            return True
    return False


class CheckResult:
    """Outcome of the policy comparison. ok is True only when findings is empty."""

    def __init__(self) -> None:
        self.findings: list[str] = []
        self.flags: list[str] = []  # MPL-2.0 review flags, not failures
        self.added: list[tuple[str, str]] = []

    @property
    def ok(self) -> bool:
        return not self.findings


def check_policy(
    *,
    base_mod_text: str,
    base_sum_text: str,
    head_mod_text: str,
    head_sum_text: str,
    policy_text: str,
    policy_label: str = "deps-policy.txt",
    vendor_paths: Iterable[str] | None = None,
) -> CheckResult:
    """Compare base vs head and enforce the allowlist. Never raises on findings.

    Parse errors are recorded as findings (fail-closed) rather than
    crashing, except for unexpected exceptions which still propagate.
    vendor_paths is the list of paths under the head tree (typically
    from `git ls-tree`); used to reject vendored MPL-2.0 modules.
    """
    result = CheckResult()
    try:
        base_mod = parse_gomod(base_mod_text, label="base go.mod")
        head_mod = parse_gomod(head_mod_text, label="head go.mod")
        base_sum = parse_gosum(base_sum_text, label="base go.sum")
        head_sum = parse_gosum(head_sum_text, label="head go.sum")
        rows = parse_policy(policy_text, label=policy_label)
    except DepcheckError as exc:
        result.findings.append(str(exc))
        return result

    vendor_paths = list(vendor_paths or [])

    mutated = checksum_mutations(base_sum, head_sum)
    for path, ver in mutated:
        result.findings.append(
            f"go.sum checksum mutation for {path} {ver}: "
            "an existing hash line was replaced or dropped (fail-closed)"
        )

    base_play = in_play_versions(base_mod, base_sum)
    head_play = in_play_versions(head_mod, head_sum)
    added = sorted(head_play - base_play)
    result.added = added

    for path, ver in added:
        covering = find_policy_rows(rows, path, ver)
        if not covering:
            result.findings.append(
                f"new or changed module {path} {ver} is not in the reviewed "
                "allowlist (tooling/deps-policy.txt, read from the PR base)"
            )
            continue
        licences = {row.spdx for row in covering}
        if len(licences) > 1:
            result.findings.append(
                f"{path} {ver} is covered by policy rows that disagree on "
                f"licence ({', '.join(sorted(licences))})"
            )
            continue
        row = covering[0]
        if row.spdx in LICENCE_FLAGGED_REVIEW:
            _apply_mpl_constraints(
                result,
                path,
                ver,
                row,
                head_replaces=head_mod.replaces,
                vendor_paths=vendor_paths,
                flag=True,
            )

    # An already-allowed MPL-2.0 module that this PR vendors or replaces
    # must fail even if the version itself is not new.
    for path, ver in sorted(head_play):
        if (path, ver) in added:
            continue
        covering = find_policy_rows(rows, path, ver)
        for row in covering:
            if row.spdx in LICENCE_FLAGGED_REVIEW:
                _apply_mpl_constraints(
                    result,
                    path,
                    ver,
                    row,
                    head_replaces=head_mod.replaces,
                    vendor_paths=vendor_paths,
                    flag=False,
                )

    base_local = {r.local_key() for r in base_mod.replaces if r.is_local}
    head_local = [r for r in head_mod.replaces if r.is_local]
    for rep in head_local:
        if rep.local_key() in base_local:
            continue
        row = find_local_replace_row(rows, rep.old_path)
        if row is None:
            result.findings.append(
                f"local-path replace {rep.old_path} => {rep.new_path} is not "
                f"covered by a {LOCAL_REPLACE_SPEC} policy row (fail-closed; "
                "copied in-tree code gets no silent licence pass)"
            )

    return result


def _apply_mpl_constraints(
    result: CheckResult,
    path: str,
    ver: str,
    row: PolicyRow,
    *,
    head_replaces: list[Replace],
    vendor_paths: list[str],
    flag: bool,
) -> None:
    """Fail if an MPL-2.0 module is vendored or replaced; otherwise maybe flag."""
    if module_is_vendored(path, vendor_paths):
        result.findings.append(
            f"MPL-2.0 module {path} {ver} is present under vendor/ "
            "(only unmodified, non-vendored MPL-2.0 modules may be flagged)"
        )
        return
    for rep in head_replaces:
        if rep.old_path == path or (not rep.is_local and rep.new_path == path):
            target = f"{rep.old_path} => {rep.new_path}"
            result.findings.append(
                f"MPL-2.0 module {path} {ver} is named in a replace directive "
                f"({target}); patched or replaced MPL-2.0 is a failure"
            )
            return
    if flag:
        result.flags.append(
            "MPL-2.0 REVIEW FLAG: "
            f"{path} {ver} listed in exact policy row line {row.lineno} "
            f"by {row.reviewed_by} on {row.reviewed_date}; unmodified and "
            "not vendored. File-level copyleft: changing MPL files obliges "
            "publishing those files' source."
        )


# ---------------------------------------------------------------------------
# git helpers and CLI
# ---------------------------------------------------------------------------


def _git_commit_exists(root: str, sha: str) -> bool:
    """True if sha names a commit object in the repository at root."""
    proc = subprocess.run(
        ["git", "-C", root, "cat-file", "-e", f"{sha}^{{commit}}"],
        check=False,
        capture_output=True,
    )
    return proc.returncode == 0


def _require_commit(root: str, sha: str, which: str) -> None:
    """Validate a SHA and require it to be a present commit. Clear errors only."""
    if not re.fullmatch(r"[0-9a-fA-F]{40,64}", sha):
        raise DepcheckError(f"{which} SHA is not a hex object id: {sha!r}")
    if not _git_commit_exists(root, sha):
        raise DepcheckError(
            f"{which} commit {sha} is not in this repository "
            "(need fetch-depth: 0, or the SHA is wrong)"
        )


def _git_show(root: str, sha: str, path: str) -> str | None:
    """Return the file contents at sha:path, or None if the file does not exist.

    The commit is assumed to already have been checked with _require_commit.
    A missing path is valid for go.sum on a stdlib-only tree. Any other
    git error is a DepcheckError (fail-closed).
    """
    if path not in _GIT_SHOW_PATHS:
        raise DepcheckError(f"refusing to git-show unexpected path {path!r}")
    proc = subprocess.run(
        ["git", "-C", root, "show", f"{sha}:{path}"],
        check=False,
        capture_output=True,
    )
    if proc.returncode == 0:
        try:
            return proc.stdout.decode("utf-8")
        except UnicodeDecodeError as exc:
            raise DepcheckError(f"{sha}:{path} is not valid UTF-8: {exc}") from exc
    err = proc.stderr.decode("utf-8", errors="replace")
    # git show prints "exists on disk, but not in '<sha>'" or
    # "fatal: path 'go.sum' does not exist in '<sha>'"
    if proc.returncode == 128 and (
        "does not exist" in err or "exists on disk, but not in" in err
    ):
        return None
    raise DepcheckError(
        f"git show {sha}:{path} failed (exit {proc.returncode}): {err.strip() or 'no stderr'}"
    )


def _git_vendor_paths(root: str, sha: str) -> list[str]:
    """Return vendor/ paths at sha (empty if vendor/ is absent)."""
    proc = subprocess.run(
        ["git", "-C", root, "ls-tree", "-r", "--name-only", sha, "--", "vendor"],
        check=False,
        capture_output=True,
    )
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="replace").strip()
        raise DepcheckError(
            f"git ls-tree {sha} vendor/ failed (exit {proc.returncode}): {err or 'no stderr'}"
        )
    try:
        text = proc.stdout.decode("utf-8")
    except UnicodeDecodeError as exc:
        raise DepcheckError(f"{sha} vendor/ listing is not valid UTF-8: {exc}") from exc
    return [line for line in text.split("\n") if line]


def extract_base_tool(root: str, base_sha: str, dest_path: str) -> None:
    """Write tooling/depcheck.py from base_sha to dest_path (R1 helper).

    Used by tests and documented for ci.sh, which does the same extract
    with `git show`. A missing file is a clear failure, not 'has no go.mod'.
    """
    _require_commit(root, base_sha, "base")
    proc = subprocess.run(
        ["git", "-C", root, "show", f"{base_sha}:tooling/depcheck.py"],
        check=False,
        capture_output=True,
    )
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="replace").strip()
        if proc.returncode == 128 and (
            "does not exist" in err or "exists on disk, but not in" in err
        ):
            raise DepcheckError(
                f"base commit {base_sha} has no tooling/depcheck.py "
                "(the checker is always taken from the PR base, not the head)"
            )
        raise DepcheckError(
            f"git show {base_sha}:tooling/depcheck.py failed "
            f"(exit {proc.returncode}): {err or 'no stderr'}"
        )
    try:
        text = proc.stdout.decode("utf-8")
    except UnicodeDecodeError as exc:
        raise DepcheckError(
            f"{base_sha}:tooling/depcheck.py is not valid UTF-8: {exc}"
        ) from exc
    parent = os.path.dirname(dest_path)
    if parent:
        os.makedirs(parent, exist_ok=True)
    with open(dest_path, "w", encoding="utf-8") as fh:
        fh.write(text)


def _read_file(path: str, *, missing_ok: bool) -> str:
    """Read a UTF-8 text file. missing_ok returns "" when the path is absent."""
    try:
        with open(path, "r", encoding="utf-8") as fh:
            return fh.read()
    except FileNotFoundError:
        if missing_ok:
            return ""
        raise DepcheckError(f"required file is missing: {path}") from None
    except OSError as exc:
        raise DepcheckError(f"cannot read {path}: {exc}") from exc
    except UnicodeDecodeError as exc:
        raise DepcheckError(f"{path} is not valid UTF-8: {exc}") from exc


def run_from_git(root: str, base_sha: str, head_sha: str) -> CheckResult:
    """Load go.mod/go.sum at two commits and the policy file from the *base*.

    The allowlist is always `git show BASE:tooling/deps-policy.txt`. A
    policy file in the work tree or on the head commit is ignored, so a
    PR cannot approve its own new dependency in the same change. The
    checker program itself is extracted from the base by ci.sh (see
    extract_base_tool); this function does not run a head copy.
    """
    if not os.path.isdir(root):
        raise DepcheckError(f"repo root does not exist: {root}")
    _require_commit(root, base_sha, "base")
    _require_commit(root, head_sha, "head")
    base_mod = _git_show(root, base_sha, "go.mod")
    head_mod = _git_show(root, head_sha, "go.mod")
    if base_mod is None:
        raise DepcheckError(f"base commit {base_sha} has no go.mod (fail-closed)")
    if head_mod is None:
        raise DepcheckError(f"head commit {head_sha} has no go.mod (fail-closed)")
    base_sum = _git_show(root, base_sha, "go.sum") or ""
    head_sum = _git_show(root, head_sha, "go.sum") or ""
    policy_text = _git_show(root, base_sha, "tooling/deps-policy.txt")
    if policy_text is None:
        raise DepcheckError(
            f"base commit {base_sha} has no tooling/deps-policy.txt "
            "(the allowlist is always read from the PR base, not the head)"
        )
    vendor_paths = _git_vendor_paths(root, head_sha)
    return check_policy(
        base_mod_text=base_mod,
        base_sum_text=base_sum,
        head_mod_text=head_mod,
        head_sum_text=head_sum,
        policy_text=policy_text,
        policy_label=f"{base_sha}:tooling/deps-policy.txt",
        vendor_paths=vendor_paths,
    )


def run_from_files(
    *,
    base_mod: str,
    head_mod: str,
    base_sum: str,
    head_sum: str,
    policy_path: str,
    vendor_paths: Iterable[str] | None = None,
) -> CheckResult:
    """Load both sides from paths. go.sum paths may be missing (treated as empty)."""
    return check_policy(
        base_mod_text=_read_file(base_mod, missing_ok=False),
        base_sum_text=_read_file(base_sum, missing_ok=True),
        head_mod_text=_read_file(head_mod, missing_ok=False),
        head_sum_text=_read_file(head_sum, missing_ok=True),
        policy_text=_read_file(policy_path, missing_ok=False),
        policy_label=policy_path,
        vendor_paths=vendor_paths,
    )


def _format_report(result: CheckResult) -> tuple[str, str]:
    """Return (stdout_text, stderr_body).

    MPL-2.0 flags are written on both streams so they are visible in
    the GitHub Actions log even if a runner captures only one stream.
    """
    lines: list[str] = []
    if result.added:
        lines.append("new or changed module versions:")
        for path, ver in result.added:
            lines.append(f"  {path} {ver}")
    else:
        lines.append("no new or changed module versions")
    for flag in result.flags:
        lines.append(flag)
    if result.findings:
        lines.append("FAILURES:")
        for finding in result.findings:
            lines.append(f"  {finding}")
        summary = f"depcheck: FAIL ({len(result.findings)} finding(s))"
    else:
        summary = "depcheck: PASS"
    # Flags follow the one-line summary on stdout so a green job still
    # prints the MPL review line in the log.
    stdout_bits = [summary, *result.flags]
    return "\n".join(stdout_bits) + "\n", "\n".join(lines) + "\n"


def main(argv: list[str] | None = None) -> int:
    """CLI entry point. Returns the process exit code (0 or 1)."""
    parser = argparse.ArgumentParser(
        description="Fail-closed licence policy check for go.mod / go.sum changes."
    )
    parser.add_argument(
        "--root",
        default=".",
        help="git repository root (used with --base / --head)",
    )
    parser.add_argument("--base", help="base commit SHA (40+ hex chars)")
    parser.add_argument("--head", help="head commit SHA (40+ hex chars)")
    parser.add_argument("--base-mod", dest="base_mod", help="path to base go.mod")
    parser.add_argument("--head-mod", dest="head_mod", help="path to head go.mod")
    parser.add_argument("--base-sum", dest="base_sum", help="path to base go.sum")
    parser.add_argument("--head-sum", dest="head_sum", help="path to head go.sum")
    parser.add_argument(
        "--policy",
        default="tooling/deps-policy.txt",
        help="allowlist path for --base-mod/--head-mod mode only; "
        "git mode always reads tooling/deps-policy.txt from --base",
    )
    parser.add_argument(
        "--vendor-path",
        action="append",
        default=[],
        dest="vendor_paths",
        help="a path in the head tree under vendor/ (file mode; repeatable). "
        "git mode lists vendor/ from the head commit",
    )
    args = parser.parse_args(argv)

    git_mode = bool(args.base or args.head)
    file_mode = bool(args.base_mod or args.head_mod)
    try:
        if git_mode and file_mode:
            raise DepcheckError("use either --base/--head or --base-mod/--head-mod, not both")
        if git_mode:
            if not args.base or not args.head:
                raise DepcheckError("--base and --head must be given together")
            result = run_from_git(args.root, args.base, args.head)
        elif file_mode:
            if not args.base_mod or not args.head_mod:
                raise DepcheckError("--base-mod and --head-mod must be given together")
            # go.sum paths default to sibling go.sum of the given go.mod,
            # and may be absent (empty).
            base_sum = args.base_sum or os.path.join(os.path.dirname(args.base_mod) or ".", "go.sum")
            head_sum = args.head_sum or os.path.join(os.path.dirname(args.head_mod) or ".", "go.sum")
            result = run_from_files(
                base_mod=args.base_mod,
                head_mod=args.head_mod,
                base_sum=base_sum,
                head_sum=head_sum,
                policy_path=args.policy,
                vendor_paths=args.vendor_paths,
            )
        else:
            raise DepcheckError("provide --base/--head or --base-mod/--head-mod")
    except DepcheckError as exc:
        sys.stderr.write(f"depcheck: {exc}\n")
        sys.stdout.write("depcheck: FAIL (1 finding(s))\n")
        return 1

    summary, body = _format_report(result)
    sys.stderr.write(body)
    sys.stdout.write(summary)
    return 0 if result.ok else 1


if __name__ == "__main__":
    sys.exit(main())
