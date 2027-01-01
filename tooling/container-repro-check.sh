#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# tooling/container-repro-check.sh: build the canton-dx container image twice
# and compare the image config digest and the layer digests.
#
# This script never logs in to a registry, never pushes, and never installs
# software. It calls tooling/container-build.sh, which exports a docker image
# tar and does not push.
#
# Usage:
#   bash tooling/container-repro-check.sh --version VERSION --release-dir DIR \
#        [--platform linux/amd64|linux/arm64] [--out-dir DIR]
#
# VERSION      release version without the leading "v", for example 0.3.0.
# DIR          directory holding cdx_VERSION_linux_<arch>.tar.gz and SHA256SUMS.
# --platform   default linux/amd64.
# --out-dir    directory for the two exported tars and the comparison files.
#              Default: a new directory under TMPDIR, left in place.
#
# The revision and the created time come from HEAD, the same way the container
# workflows pass them: git rev-parse HEAD and git show -s --format=%cI HEAD.
#
# Each build uses --no-cache. Before each build, the files that the Dockerfile
# copies from the build context get a different modification time, so a build
# that kept checkout times would not match.
#
# Comparison target: the config digest and the ordered layer digests inside
# the exported tar. The sha256 of the outer tar is printed but is not the
# pass condition, because the tar headers around the image can differ even
# when the image does not.
#
# Exit status: 0 when the config digest and every layer digest match,
# 1 when they differ or a build fails, 2 when docker or buildx is missing.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

die() { printf 'container-repro-check: %s\n' "$*" >&2; exit 1; }
log() { printf '==> %s\n' "$*" >&2; }

version=""
release_dir=""
platform="linux/amd64"
out_dir=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) version="${2:-}"; shift 2 ;;
    --release-dir) release_dir="${2:-}"; shift 2 ;;
    --platform)
      [[ "${2:-}" == linux/amd64 || "${2:-}" == linux/arm64 ]] || die "--platform must be linux/amd64 or linux/arm64"
      platform="$2"
      shift 2
      ;;
    --out-dir) out_dir="${2:-}"; shift 2 ;;
    *) die "unexpected argument: $1" ;;
  esac
done

[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "--version must look like 0.3.0"
[[ -n "$release_dir" && -d "$release_dir" ]] || die "--release-dir must be an existing directory"

if ! command -v docker >/dev/null 2>&1 || ! docker buildx version >/dev/null 2>&1; then
  printf 'container-repro-check: docker or docker buildx is not available; nothing was built\n' >&2
  exit 2
fi

revision="$(git rev-parse HEAD)"
created="$(git show -s --format=%cI HEAD)"

if [[ -z "$out_dir" ]]; then
  out_dir="$(mktemp -d "${TMPDIR:-/tmp}/cdx-container-repro.XXXXXX")"
else
  mkdir -p -- "$out_dir"
fi
log "output directory $out_dir"

build_one() { # build_one DEST
  bash tooling/container-build.sh \
    --platform "$platform" \
    --version "$version" \
    --revision "$revision" \
    --created "$created" \
    --release-dir "$release_dir" \
    --output "type=docker,dest=$1" \
    --no-cache
}

# Change modification times of context files the Dockerfile copies, plus the
# release archive directory used as the staging source.
touch_context() {
  local stamp="$1" f
  for f in Dockerfile ci.sh tooling/versions.env tooling/daml-sdk.digests \
           tooling/canton-dx-sdk-setup container/TEMURIN-SOURCE.txt LICENSE NOTICE; do
    [[ -e "$f" ]] && touch -h -d "$stamp" -- "$f"
  done
  if [[ -d "$release_dir" ]]; then
    find "$release_dir" -exec touch -h -d "$stamp" -- {} +
  fi
}

log "build 1"
touch_context "2001-01-01 00:00:00 UTC"
build_one "$out_dir/image-1.tar"

log "build 2"
touch_context "2002-02-02 00:00:00 UTC"
build_one "$out_dir/image-2.tar"

log "outer tar sha256, not the pass condition"
sha256sum "$out_dir/image-1.tar" "$out_dir/image-2.tar" || true

python3 - "$out_dir/image-1.tar" "$out_dir/image-2.tar" "$out_dir" << 'PY'
import gzip
import hashlib
import io
import json
import sys
import tarfile
from pathlib import Path

def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()

def read_member(tf: tarfile.TarFile, name: str) -> bytes:
    extracted = tf.extractfile(tf.getmember(name))
    if extracted is None:
        raise SystemExit(f"cannot read {name}")
    return extracted.read()

def image_parts(path: str):
    with tarfile.open(path, "r:*") as tf:
        names = set(tf.getnames())
        if "manifest.json" not in names:
            raise SystemExit(f"{path}: no manifest.json; not a docker image tar")
        manifest = json.loads(read_member(tf, "manifest.json"))
        if not isinstance(manifest, list) or len(manifest) != 1:
            raise SystemExit(f"{path}: expected one image in manifest.json")
        entry = manifest[0]
        config = read_member(tf, entry["Config"])
        layers = [read_member(tf, name) for name in entry["Layers"]]
    return {
        "config_digest": sha256_bytes(config),
        "layer_digests": [sha256_bytes(layer) for layer in layers],
        "layers": layers,
    }

def layer_listing(blob: bytes):
    raw = gzip.decompress(blob) if blob[:2] == b"\x1f\x8b" else blob
    listing = {}
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:") as tf:
        for member in tf.getmembers():
            digest = ""
            if member.isfile():
                extracted = tf.extractfile(member)
                digest = sha256_bytes(extracted.read() if extracted else b"")
            kind = member.type.decode() if isinstance(member.type, bytes) else str(member.type)
            listing[member.name] = {
                "type": kind,
                "mode": oct(member.mode),
                "uid": member.uid,
                "gid": member.gid,
                "size": member.size,
                "mtime": member.mtime,
                "sha256": digest,
                "link": member.linkname,
            }
    return listing

first_path, second_path, out_dir = sys.argv[1], sys.argv[2], Path(sys.argv[3])
a = image_parts(first_path)
b = image_parts(second_path)

report = []
report.append(f"config 1 sha256:{a['config_digest']}")
report.append(f"config 2 sha256:{b['config_digest']}")
report.append(f"layers 1 {len(a['layer_digests'])}")
report.append(f"layers 2 {len(b['layer_digests'])}")
for i, digest in enumerate(a["layer_digests"]):
    report.append(f"layer 1.{i} sha256:{digest}")
for i, digest in enumerate(b["layer_digests"]):
    report.append(f"layer 2.{i} sha256:{digest}")

same = a["config_digest"] == b["config_digest"] and a["layer_digests"] == b["layer_digests"]
if same:
    report.append("PASS: config digest and layer digests match")
else:
    report.append("FAIL: config digest or layer digests differ")
    count = max(len(a["layers"]), len(b["layers"]))
    for i in range(count):
        if i >= len(a["layers"]) or i >= len(b["layers"]):
            report.append(f"layer {i}: present in only one image")
            continue
        if a["layer_digests"][i] == b["layer_digests"][i]:
            continue
        left = layer_listing(a["layers"][i])
        right = layer_listing(b["layers"][i])
        report.append(f"layer {i} file differences:")
        for name in sorted(set(left) | set(right)):
            if name not in left:
                report.append(f"  only in build 2: {name}")
            elif name not in right:
                report.append(f"  only in build 1: {name}")
            elif left[name] != right[name]:
                report.append(f"  differs: {name}")
                for key in ("type", "mode", "uid", "gid", "size", "mtime", "sha256", "link"):
                    if left[name][key] != right[name][key]:
                        report.append(f"    {key}: {left[name][key]} != {right[name][key]}")

text = "\n".join(report) + "\n"
(out_dir / "comparison.txt").write_text(text)
sys.stdout.write(text)
sys.exit(0 if same else 1)
PY
