#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Pre-publish release verification gate for a candidate commit, before tagging.

Uses only the Python standard library plus git, tar and the Go toolchain that
is already required to build a release. It publishes nothing and writes only
to the evidence directory, which must lie outside the repository.

Checks, in order (every check runs, and the gate fails if any check fails):

  commit          HEAD is the candidate commit, and the tree is clean.
  toolchain       "go env GOVERSION" equals go<GO_VERSION> from
                  tooling/versions.env, and GOTOOLCHAIN is "local" so the go
                  command cannot silently switch to another toolchain.
  reproducibility Two independent builds of the release archives: each runs
                  tooling/release-dry-run.sh in its own fresh clone of the
                  candidate commit, with its own GOCACHE, GOTMPDIR and TMPDIR.
                  The two output directories must be byte-identical, and
                  SHA256SUMS must verify in both. The only exception is the
                  first line of the unshipped modules_<os>_<arch>.txt metadata:
                  the path of the staged binary is ignored there, while the
                  Go version and every following line must still match.
  go-version      "go version -m" of the cdx binary in every release archive
                  reports go<GO_VERSION> on its first line.
  version-sweep   Tracked files, the built website and the extracted release
                  binaries are searched for earlier canton-dx versions (0.1.0
                  up to, but excluding, the release version), including
                  underscore and legacy anchor forms. Every match must be
                  covered by an entry in the allowlist file; anything else
                  fails. A missing built site fails unless --skip-site is given.
  review-matrix   An external Markdown review matrix (kept outside the
                  repository) must name the candidate commit, and every row of
                  its review-item table (the table whose header has a "Status"
                  column) must have a closed status: LANDED, DONE, FIXED,
                  PASS, VERIFIED, CLOSED or NOT APPLICABLE.

Usage:
  python3 tooling/release-gate.py --commit <40-hex> --version <X.Y.Z> \
      --evidence-dir <dir outside the repository> \
      --sweep-allowlist <file> --review-matrix <file outside the repository> \
      [--site-dir <built website>] [--skip-site] [--repo <dir>]

  Individual checks, which the tests use to exercise bad inputs:
  python3 tooling/release-gate.py go-version --binary <cdx> --versions-env <file>
  python3 tooling/release-gate.py compare --dir-a <dir> --dir-b <dir>
  python3 tooling/release-gate.py sweep --root <dir> --version <X.Y.Z> \
      --allowlist <file> [--site-dir <dir>] [--binary <file>]...
  python3 tooling/release-gate.py matrix --matrix <file> --commit <40-hex>

Exit status: 0 when every selected check passes, 1 otherwise.
"""

import argparse
import fnmatch
import hashlib
import json
import os
import re
import subprocess
import sys
import tarfile
from pathlib import Path

CLOSED_STATUSES = {"LANDED", "DONE", "FIXED", "PASS", "VERIFIED", "CLOSED", "NOT APPLICABLE", "N/A"}
TEXT_SUFFIXES = {".html", ".txt", ".js", ".json", ".xml", ".css", ".mjs", ".svg"}


class CheckFailed(Exception):
    """Raised when a gate check fails. The message explains why."""


def log(msg):
    print("release-gate: " + msg, file=sys.stderr, flush=True)


def run(cmd, cwd=None, env=None, check=True):
    res = subprocess.run(cmd, cwd=cwd, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    if check and res.returncode != 0:
        raise CheckFailed("command failed (%d): %s\n%s" % (res.returncode, " ".join(map(str, cmd)), res.stdout[-4000:]))
    return res


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def read_go_pin(versions_env):
    pins = {}
    for line in Path(versions_env).read_text().splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        pins[k.strip()] = v.strip()
    pin = pins.get("GO_VERSION", "")
    if not re.fullmatch(r"\d+\.\d+(\.\d+)?", pin):
        raise CheckFailed("GO_VERSION missing or malformed in %s: %r" % (versions_env, pin))
    return pin


def check_commit(repo, commit):
    if not re.fullmatch(r"[0-9a-f]{40}", commit or ""):
        raise CheckFailed("--commit must be a full 40-character lowercase commit SHA")
    head = run(["git", "-C", str(repo), "rev-parse", "HEAD"]).stdout.strip()
    if head != commit:
        raise CheckFailed("HEAD is %s, not the candidate commit %s" % (head, commit))
    dirty = run(["git", "-C", str(repo), "status", "--porcelain", "--untracked-files=all"]).stdout.strip()
    if dirty:
        raise CheckFailed("working tree is not clean:\n" + dirty)
    return {"head": head}


def check_toolchain(expected_pin):
    if os.environ.get("GOTOOLCHAIN", "") != "local":
        raise CheckFailed("GOTOOLCHAIN must be 'local' (got %r)" % os.environ.get("GOTOOLCHAIN"))
    got = run(["go", "env", "GOVERSION"]).stdout.strip()
    if got != "go" + expected_pin:
        raise CheckFailed("go toolchain is %s, pinned GO_VERSION is %s" % (got, expected_pin))
    return {"go_version": got}


def list_files(d):
    d = Path(d)
    out = {}
    for p in sorted(d.rglob("*")):
        if p.is_symlink():
            raise CheckFailed("symlink in release directory: %s" % p)
        if p.is_file():
            out[str(p.relative_to(d))] = sha256_file(p)
    return out


# tooling/release-dry-run.sh saves "go version -m" output next to the release
# files as modules_<os>_<arch>.txt. These files are local build metadata: they
# are not inside the archives, not listed in SHA256SUMS and not uploaded as
# release assets. The first line is "<path of staged binary>: <go version>".
# Each independent build stages its binary in a different temporary directory,
# so only that path is expected to differ between two identical builds.
MODULES_METADATA_FILE = re.compile(r"modules_(?:linux_amd64|linux_arm64|darwin_arm64)\.txt")
MODULES_FIRST_LINE = re.compile(rb"(?P<path>/[^\n]*/cdx): (?P<go>go[^\s]+)")


def normalized_modules_metadata(path):
    """Return metadata bytes with only the first line's binary path replaced.

    The Go version, the line ending and every later byte (package path,
    modules, dependencies and build settings) are preserved exactly. A file
    whose first line does not have the expected form is returned unchanged,
    so it is compared byte for byte. If the directory's SHA256SUMS lists this
    metadata file, it is treated as a release asset and also left unchanged.
    """
    path = Path(path)
    data = path.read_bytes()
    sums = path.parent / "SHA256SUMS"
    if sums.is_file():
        for line in sums.read_text(errors="replace").splitlines():
            parts = line.split(maxsplit=1)
            if len(parts) == 2 and parts[1].lstrip("*").removeprefix("./") == path.name:
                return data
    first, sep, rest = data.partition(b"\n")
    m = MODULES_FIRST_LINE.fullmatch(first)
    if not m:
        return data
    return b"<binary path>: " + m.group("go") + sep + rest


def compare_release_dirs(a, b):
    fa, fb = list_files(a), list_files(b)
    if not fa:
        raise CheckFailed("release directory is empty: %s" % a)
    problems = []
    normalized = []
    for name in sorted(set(fa) | set(fb)):
        if name not in fa:
            problems.append("only in second build: " + name)
        elif name not in fb:
            problems.append("only in first build: " + name)
        elif fa[name] != fb[name]:
            # Compare unshipped module metadata again after removing only the
            # staged binary path. All other files must be strictly identical.
            if MODULES_METADATA_FILE.fullmatch(name):
                na = normalized_modules_metadata(Path(a) / name)
                nb = normalized_modules_metadata(Path(b) / name)
                if na == nb:
                    normalized.append(name)
                    continue
            problems.append("differs: %s (%s vs %s)" % (name, fa[name], fb[name]))
    for d in (a, b):
        sums = Path(d) / "SHA256SUMS"
        if not sums.is_file():
            problems.append("missing SHA256SUMS in %s" % d)
            continue
        res = run(["sha256sum", "-c", "--quiet", "SHA256SUMS"], cwd=str(d), check=False)
        if res.returncode != 0:
            problems.append("SHA256SUMS does not verify in %s: %s" % (d, res.stdout.strip()))
    if problems:
        raise CheckFailed("release builds are not identical:\n  " + "\n  ".join(problems))
    return {"files": fa, "normalized_binary_path_in": normalized}


def build_twice(repo, commit, version, evidence):
    tool = os.environ.get("CDX_CYCLONEDX_GOMOD", "")
    if not tool or not os.path.isabs(tool) or not os.access(tool, os.X_OK):
        raise CheckFailed("CDX_CYCLONEDX_GOMOD must name the absolute path of the pinned cyclonedx-gomod binary")
    outs = {}
    for n in ("A", "B"):
        src = Path(evidence) / ("src-" + n)
        if src.exists():
            raise CheckFailed("evidence path already exists: %s" % src)
        run(["git", "clone", "-q", "--no-hardlinks", "--no-checkout", str(repo), str(src)])
        run(["git", "-C", str(src), "checkout", "-q", "--detach", commit])
        head = run(["git", "-C", str(src), "rev-parse", "HEAD"]).stdout.strip()
        if head != commit:
            raise CheckFailed("clone %s is at %s, not %s" % (n, head, commit))
        out = Path(evidence) / ("release-" + n)
        env = dict(os.environ)
        for var, sub in (("GOCACHE", "gocache-"), ("GOTMPDIR", "gotmp-"), ("TMPDIR", "tmp-")):
            p = Path(evidence) / (sub + n)
            p.mkdir(parents=True, exist_ok=True)
            env[var] = str(p)
        env["GOTOOLCHAIN"] = "local"
        log("independent build %s of %s" % (n, commit))
        res = run(["bash", "tooling/release-dry-run.sh", "--version", version, "--out-dir", str(out)], cwd=str(src), env=env, check=False)
        (Path(evidence) / ("build-%s.log" % n)).write_text(res.stdout)
        if res.returncode != 0:
            raise CheckFailed("release build %s failed; see build-%s.log" % (n, n))
        outs[n] = out
    result = compare_release_dirs(outs["A"], outs["B"])
    result["release_dirs"] = {k: str(v) for k, v in outs.items()}
    return result


def check_binary_go_version(binary, expected_pin):
    res = run(["go", "version", "-m", str(binary)], check=False)
    if res.returncode != 0:
        raise CheckFailed("go version -m failed for %s: %s" % (binary, res.stdout.strip()))
    first = (res.stdout.splitlines() or [""])[0]
    got = first.split()[-1] if first.split() else ""
    if got != "go" + expected_pin:
        raise CheckFailed("%s was built with %s, pinned GO_VERSION is %s" % (binary, got or "unknown", expected_pin))
    return {"binary": str(binary), "go_version": got}


def extract_binaries(release_dir, version, dest):
    dest = Path(dest)
    found = {}
    for target in ("linux_amd64", "linux_arm64", "darwin_arm64"):
        archive = Path(release_dir) / ("cdx_%s_%s.tar.gz" % (version, target))
        if not archive.is_file():
            raise CheckFailed("missing release archive %s" % archive)
        out = dest / target
        out.mkdir(parents=True, exist_ok=True)
        with tarfile.open(archive, "r:gz") as t:
            for m in t.getmembers():
                if m.name.startswith("/") or ".." in Path(m.name).parts or not (m.isfile() or m.isdir()):
                    raise CheckFailed("unexpected member in %s: %s" % (archive, m.name))
            t.extractall(out)
        bins = [p for p in out.rglob("cdx") if p.is_file()]
        if len(bins) != 1:
            raise CheckFailed("expected one cdx binary in %s, found %d" % (archive, len(bins)))
        found[target] = bins[0]
    return found


def version_pattern(version):
    m = re.fullmatch(r"(\d+)\.(\d+)\.(\d+)", version)
    if not m:
        raise CheckFailed("--version must look like X.Y.Z")
    major, minor, patch = map(int, m.groups())
    if major != 0:
        raise CheckFailed("the prior-version sweep supports 0.x releases only")
    alts = []
    for mi in range(1, minor):  # 0.0.x strings are Daml package versions, not releases
        alts.append(r"0[._]%d[._]\d+" % mi)
    if patch > 0:
        alts.append(r"0[._]%d[._](?:%s)" % (minor, "|".join(str(p) for p in range(patch))))
    if not alts:
        raise CheckFailed("no earlier versions exist before %s" % version)
    body = "(?:" + "|".join(alts) + ")"
    # Also legacy installation anchors such as install-from-the-v020-release,
    # reported in the same dotted form (v0.2.0) so one allowlist regex covers both.
    anchors = []
    for mi in range(1, minor):
        anchors += ["0%d%d" % (mi, pa) for pa in range(10)]
    anchors += ["0%d%d" % (minor, pa) for pa in range(patch)]
    anchor = r"(?<=install-from-the-v)(?:" + "|".join(sorted(set(anchors))) + r")(?=-release)"
    return re.compile(r"(?<![0-9A-Za-z.])v?" + body + r"(?![0-9]|\.[0-9])" + "|" + anchor)


def load_allowlist(path):
    entries = []
    for n, raw in enumerate(Path(path).read_text().splitlines(), 1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        parts = [p.strip() for p in line.split("|", 2)]
        if len(parts) != 3 or not parts[0] or not parts[1] or not parts[2]:
            raise CheckFailed("allowlist line %d must be 'area:path-glob | match-regex | reason': %s" % (n, raw))
        try:
            rx = re.compile(parts[1])
        except re.error as e:
            raise CheckFailed("allowlist line %d has an invalid regex: %s" % (n, e))
        entries.append({"area": parts[0], "regex": rx, "reason": parts[2], "line": n, "used": 0})
    return entries


def dotted(match):
    if re.fullmatch(r"\d{3}", match):
        return "v" + ".".join(match)
    return match


def scan_text(text, pat):
    hits = []
    for n, line in enumerate(text.splitlines(), 1):
        for m in pat.finditer(line):
            hits.append({"line": n, "match": dotted(m.group(0)), "context": line[max(0, m.start() - 60):m.end() + 60].strip()})
    return hits


def scan_binary(data, pat):
    hits = []
    for run_bytes in re.findall(rb"[\x20-\x7e]{4,}", data):
        s = run_bytes.decode("ascii")
        for m in pat.finditer(s):
            hits.append({"line": 0, "match": dotted(m.group(0)), "context": s[max(0, m.start() - 60):m.end() + 60]})
    return hits


def sweep(repo, version, allowlist, site_dir=None, binaries=None, skip_site=False):
    pat = version_pattern(version)
    entries = load_allowlist(allowlist)
    findings = []

    tracked = run(["git", "-C", str(repo), "ls-files", "-z"]).stdout.split("\0")
    for name in filter(None, tracked):
        p = Path(repo) / name
        if p.is_file() and not p.is_symlink():
            for h in scan_text(p.read_bytes().decode("utf-8", errors="replace"), pat):
                findings.append(("tree:" + name, h))

    site_scanned = False
    if site_dir:
        sd = Path(site_dir)
        if not sd.is_dir():
            raise CheckFailed("built website directory not found: %s" % sd)
        for p in sorted(sd.rglob("*")):
            if p.is_file() and p.suffix in TEXT_SUFFIXES:
                site_scanned = True
                for h in scan_text(p.read_bytes().decode("utf-8", errors="replace"), pat):
                    findings.append(("site:" + str(p.relative_to(sd)), h))
        if not site_scanned:
            raise CheckFailed("built website directory has no text files: %s" % sd)
    elif not skip_site:
        raise CheckFailed("no built website given (--site-dir); pass --skip-site only when the site is checked separately")

    for label, b in (binaries or {}).items():
        for h in scan_binary(Path(b).read_bytes(), pat):
            findings.append(("binary:" + label, h))

    unexplained = []
    allowed = []
    for where, h in findings:
        ok = None
        for e in entries:
            if fnmatch.fnmatchcase(where, e["area"]) and e["regex"].search(h["match"]):
                ok = e
                break
        if ok:
            ok["used"] += 1
            allowed.append({"where": where, **h, "allowlist_line": ok["line"]})
        else:
            unexplained.append({"where": where, **h})
    report = {
        "version": version,
        "site_scanned": site_scanned,
        "matches": len(findings),
        "allowed": allowed,
        "unexplained": unexplained,
        "unused_allowlist_lines": [e["line"] for e in entries if e["used"] == 0],
    }
    if unexplained:
        lines = ["%s:%s: %s | %s" % (u["where"], u["line"], u["match"], u["context"]) for u in unexplained[:50]]
        raise CheckFailed("prior-version sweep found %d match(es) not in the allowlist:\n  " % len(unexplained) + "\n  ".join(lines))
    return report


def split_row(line):
    s = line.strip()
    if s.startswith("|"):
        s = s[1:]
    if s.endswith("|"):
        s = s[:-1]
    return [c.strip() for c in s.split("|")]


def check_matrix(matrix, commit):
    p = Path(matrix)
    if not p.is_file():
        raise CheckFailed("review matrix not found: %s" % matrix)
    text = p.read_text()
    if commit not in text:
        raise CheckFailed("review matrix does not name the candidate commit %s" % commit)
    lines = text.splitlines()
    rows = []
    i = 0
    tables = 0
    while i < len(lines):
        if lines[i].lstrip().startswith("|") and i + 1 < len(lines) and re.match(r"^\s*\|?\s*:?-{3,}", lines[i + 1]):
            header = [c.lower() for c in split_row(lines[i])]
            if "status" in header:
                tables += 1
                col = header.index("status")
                j = i + 2
                while j < len(lines) and lines[j].lstrip().startswith("|"):
                    cells = split_row(lines[j])
                    status = cells[col] if col < len(cells) else ""
                    status = status.replace("*", "").replace(chr(96), "").strip().upper()
                    rows.append({"line": j + 1, "item": cells[1] if len(cells) > 1 else "", "status": status})
                    j += 1
                i = j
                continue
        i += 1
    if tables == 0 or not rows:
        raise CheckFailed("review matrix has no review-item table with a Status column")
    open_rows = [r for r in rows if r["status"] not in CLOSED_STATUSES]
    if open_rows:
        raise CheckFailed("review matrix has %d item(s) that are not closed:\n  " % len(open_rows) +
                          "\n  ".join("line %d: %s [%s]" % (r["line"], r["item"], r["status"] or "empty") for r in open_rows))
    return {"tables": tables, "rows": len(rows)}


def inside(child, parent):
    child, parent = Path(child).resolve(), Path(parent).resolve()
    return child == parent or parent in child.parents


def cmd_all(a):
    repo = Path(a.repo).resolve()
    evidence = Path(a.evidence_dir).resolve()
    if inside(evidence, repo):
        raise CheckFailed("--evidence-dir must lie outside the repository")
    if inside(a.review_matrix, repo):
        raise CheckFailed("--review-matrix must lie outside the repository")
    evidence.mkdir(parents=True, exist_ok=True)
    results = {}
    failures = []

    def step(name, fn):
        try:
            results[name] = {"status": "PASS", "detail": fn()}
            log("%s: PASS" % name)
        except CheckFailed as e:
            results[name] = {"status": "FAIL", "detail": str(e)}
            failures.append(name)
            log("%s: FAIL: %s" % (name, e))

    step("commit", lambda: check_commit(repo, a.commit))
    pin = None
    try:
        pin = read_go_pin(repo / "tooling" / "versions.env")
    except CheckFailed as e:
        results["versions-env"] = {"status": "FAIL", "detail": str(e)}
        failures.append("versions-env")
    if pin:
        step("toolchain", lambda: check_toolchain(pin))
    if results["commit"]["status"] == "PASS" and pin:
        step("reproducibility", lambda: build_twice(repo, a.commit, a.version, evidence))
    else:
        results["reproducibility"] = {"status": "SKIP", "detail": "commit or versions.env check failed"}
        failures.append("reproducibility")

    binaries = {}
    # Extract from build A whenever its output exists, even if the two builds
    # differ, so the Go version and binary sweep still report independently.
    if results.get("reproducibility", {}).get("status") == "PASS" or (
        results["commit"]["status"] == "PASS"
        and (evidence / "release-A" / "SHA256SUMS").is_file()
        and all((evidence / ("build-%s.log" % n)).is_file() for n in ("A", "B"))
    ):
        try:
            binaries = extract_binaries(evidence / "release-A", a.version, evidence / "binaries")
        except CheckFailed as e:
            results["extract"] = {"status": "FAIL", "detail": str(e)}
            failures.append("extract")

    def go_versions():
        if not binaries:
            raise CheckFailed("no release binaries available")
        return {k: check_binary_go_version(v, pin) for k, v in binaries.items()}
    if pin:
        step("go-version", go_versions)

    site_dir = a.site_dir
    if not site_dir and not a.skip_site:
        cand = repo / "website" / "dist"
        site_dir = str(cand) if cand.is_dir() else None
    step("version-sweep", lambda: sweep(repo, a.version, a.sweep_allowlist, site_dir, binaries, a.skip_site))
    step("review-matrix", lambda: check_matrix(a.review_matrix, a.commit))

    summary = {"commit": a.commit, "version": a.version, "checks": results, "failed": failures}
    (evidence / "release-gate-summary.json").write_text(json.dumps(summary, indent=2, default=str) + "\n")
    if failures:
        log("GATE FAIL: " + ", ".join(failures))
        return 1
    log("GATE PASS for %s (version %s)" % (a.commit, a.version))
    return 0


def main(argv=None):
    ap = argparse.ArgumentParser(description="Pre-publish release verification gate")
    sub = ap.add_subparsers(dest="cmd")
    g = sub.add_parser("go-version")
    g.add_argument("--binary", required=True)
    g.add_argument("--versions-env", required=True)
    c = sub.add_parser("compare")
    c.add_argument("--dir-a", required=True)
    c.add_argument("--dir-b", required=True)
    s = sub.add_parser("sweep")
    s.add_argument("--root", required=True)
    s.add_argument("--version", required=True)
    s.add_argument("--allowlist", required=True)
    s.add_argument("--site-dir")
    s.add_argument("--skip-site", action="store_true")
    s.add_argument("--binary", action="append", default=[])
    m = sub.add_parser("matrix")
    m.add_argument("--matrix", required=True)
    m.add_argument("--commit", required=True)
    ap.add_argument("--repo", default=".")
    ap.add_argument("--commit")
    ap.add_argument("--version")
    ap.add_argument("--evidence-dir")
    ap.add_argument("--sweep-allowlist")
    ap.add_argument("--review-matrix")
    ap.add_argument("--site-dir")
    ap.add_argument("--skip-site", action="store_true")
    a = ap.parse_args(argv)
    try:
        if a.cmd == "go-version":
            print(json.dumps(check_binary_go_version(a.binary, read_go_pin(a.versions_env))))
        elif a.cmd == "compare":
            print(json.dumps(compare_release_dirs(a.dir_a, a.dir_b)))
        elif a.cmd == "sweep":
            bins = {"binary%d" % i: b for i, b in enumerate(a.binary)}
            print(json.dumps(sweep(a.root, a.version, a.allowlist, a.site_dir, bins, a.skip_site), indent=2))
        elif a.cmd == "matrix":
            print(json.dumps(check_matrix(a.matrix, a.commit)))
        else:
            missing = [n for n in ("commit", "version", "evidence_dir", "sweep_allowlist", "review_matrix") if not getattr(a, n)]
            if missing:
                ap.error("missing required arguments: " + ", ".join("--" + n.replace("_", "-") for n in missing))
            return cmd_all(a)
    except CheckFailed as e:
        log("FAIL: %s" % e)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
