#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# Composite GitHub Action entrypoint for spinnaker-wind/canton-dx.
# Uses host-user mode (--user "$(id -u):$(id -g)", runner-owned 0700
# SDK directory under $RUNNER_TEMP, -e HOME=/tmp for cdx test) so
# container-created .daml/dist/ and mode-0600 reports are owned by the
# runner user and readable by subsequent upload steps without chown or
# world-writable directories.
#
# All inputs arrive via environment variables (never interpolated into
# shell text from GitHub expressions).

set -euo pipefail

# Refuse running as root (UID 0).
uid="$(id -u)"
gid="$(id -g)"
if [[ "$uid" -eq 0 ]]; then
  echo "::error::refusing to run cdx container as root (UID 0); run as a non-root runner user" >&2
  exit 4
fi

DEFAULT_IMAGE="ghcr.io/spinnaker-wind/canton-dx:v0.3.0"
EXPECTED_VERSION="${CDX_EXPECTED_VERSION:-0.3.0}"

image="${CDX_IMAGE:-$DEFAULT_IMAGE}"
digest="${CDX_DIGEST:-}"
scenario="${CDX_SCENARIO:-}"
workdir="${CDX_WORKDIR:-.}"
sdk_dir="${CDX_SDK_DIR:-${RUNNER_TEMP:-/tmp}/canton-dx-dpm}"
report="${CDX_REPORT:-}"
junit="${CDX_JUNIT:-}"
sarif="${CDX_SARIF:-}"
golden="${CDX_GOLDEN:-}"
gh_annotations="${CDX_GH_ANNOTATIONS:-true}"

if [[ -z "$scenario" ]]; then
  echo "::error::inputs.scenario must not be empty" >&2
  exit 4
fi

# Reject mutable :latest or non-official registries; allow pinned version tag
# (ghcr.io/spinnaker-wind/canton-dx:vX.Y.Z) or sha256 digest pin.
if [[ "$image" == *":latest"* ]]; then
  echo "::error::inputs.image must not use the mutable :latest tag (got: $image)" >&2
  exit 4
fi
if [[ ! "$image" =~ ^ghcr\.io/spinnaker-wind/canton-dx(:v[0-9]+\.[0-9]+\.[0-9]+)?(@sha256:[0-9a-f]{64})?$ ]] || [[ "$image" == "ghcr.io/spinnaker-wind/canton-dx" ]]; then
  echo "::error::inputs.image must reference ghcr.io/spinnaker-wind/canton-dx with a version tag (:vX.Y.Z) and/or @sha256 digest (got: $image)" >&2
  exit 4
fi

# Optional explicit digest override.
if [[ -n "$digest" ]]; then
  if [[ ! "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]; then
    echo "::error::inputs.digest must match sha256:<64 lowercase hex chars> (got: $digest)" >&2
    exit 4
  fi
  image="${image%%@sha256:*}@${digest}"
fi

abs_workdir="$(cd "$workdir" && pwd -P)"

# Validate a workspace-relative path: reject absolute paths, ".." segments,
# trailing slashes, and symlink escapes outside abs_workdir.
check_rel_path() {
  local label="$1" p="$2"
  if [[ "$p" == /* ]]; then
    echo "::error::${label} must be a relative path inside working-directory (got: ${p})" >&2
    exit 4
  fi
  if [[ "$p" == */ ]]; then
    echo "::error::${label} must name a file, not a directory (got: ${p})" >&2
    exit 4
  fi
  local IFS='/'
  local -a segs
  read -r -a segs <<< "$p"
  for seg in "${segs[@]}"; do
    if [[ "$seg" == ".." ]]; then
      echo "::error::${label} must not contain '..' (got: ${p})" >&2
      exit 4
    fi
  done
  # Walk existing ancestor components to verify no symlink escapes abs_workdir.
  local parent="$abs_workdir/$(dirname "$p")"
  local probe="$parent"
  while [[ ! -e "$probe" && "$probe" != "/" ]]; do
    probe="$(dirname "$probe")"
  done
  local resolved_probe
  resolved_probe="$(cd "$probe" && pwd -P)"
  if [[ "$resolved_probe" != "$abs_workdir" && "$resolved_probe" != "$abs_workdir/"* ]]; then
    echo "::error::${label} escapes working-directory via symlink (got: ${p})" >&2
    exit 4
  fi
  if [[ -L "$abs_workdir/$p" ]]; then
    echo "::error::${label} must not be a symbolic link (got: ${p})" >&2
    exit 4
  fi
}

check_rel_path "inputs.scenario" "$scenario"
[[ -n "$report" ]] && check_rel_path "inputs.report" "$report"
[[ -n "$junit" ]]  && check_rel_path "inputs.junit" "$junit"
[[ -n "$sarif" ]]  && check_rel_path "inputs.sarif" "$sarif"
[[ -n "$golden" ]] && check_rel_path "inputs.golden" "$golden"

# Pull the image and verify cdx version inside it matches EXPECTED_VERSION
# exactly (not merely as a prefix).
docker pull "$image"
got_version_out="$(docker run --rm --user "${uid}:${gid}" --network none "$image" version)"
# Extract the second whitespace-separated token from "cdx <ver> (...)".
got_ver="$(awk 'NR==1 && $1=="cdx" {print $2}' <<< "$got_version_out")"
if [[ "$got_ver" != "$EXPECTED_VERSION" ]]; then
  echo "::error::container image version mismatch: expected exact cdx ${EXPECTED_VERSION}, got: ${got_version_out}" >&2
  exit 2
fi

# Prepare a runner-owned private host directory for the pinned Daml SDK
# (matching docs/how-to/run-in-a-container.md "Optional host-user mode").
# A directory created here gets mode 0700. An existing directory is never
# chmodded: it is used only if it is a real directory (not a symbolic link),
# owned by the runner user, and has no group or other permission bits.
# Anything else is refused with exit 4.
if [[ -e "$sdk_dir" || -L "$sdk_dir" ]]; then
  if [[ -L "$sdk_dir" || ! -d "$sdk_dir" ]]; then
    echo "::error::SDK directory must be a real directory, not a symbolic link or file: $sdk_dir" >&2
    exit 4
  fi
  sdk_owner="$(stat -c %u "$sdk_dir")"
  sdk_mode="$(stat -c %a "$sdk_dir")"
  if [[ "$sdk_owner" != "$uid" ]]; then
    echo "::error::existing SDK directory is not owned by the runner user (uid $uid): $sdk_dir" >&2
    exit 4
  fi
  if (( (8#$sdk_mode & 8#077) != 0 )); then
    echo "::error::existing SDK directory must be private (no group or other permissions, for example mode 0700); got mode $sdk_mode: $sdk_dir" >&2
    exit 4
  fi
else
  mkdir -p -m 700 "$sdk_dir"
fi
abs_sdk_dir="$(cd "$sdk_dir" && pwd -P)"

docker run --rm   --user "${uid}:${gid}"   -v "$abs_sdk_dir":/var/lib/cdx/.dpm   --entrypoint /usr/local/bin/canton-dx-sdk-setup   "$image"

# Assemble cdx test arguments safely in an array (no eval, no word-splitting).
args=(test)
if [[ -n "$report" ]]; then
  mkdir -p "$abs_workdir/$(dirname "$report")"
  args+=(--report "$report")
fi
if [[ -n "$junit" ]]; then
  mkdir -p "$abs_workdir/$(dirname "$junit")"
  args+=(--junit "$junit")
fi
if [[ -n "$sarif" ]]; then
  mkdir -p "$abs_workdir/$(dirname "$sarif")"
  args+=(--sarif "$sarif")
fi
if [[ -n "$golden" ]]; then
  args+=(--golden "$golden")
fi
if [[ "$gh_annotations" == "true" ]]; then
  args+=(--github-annotations)
fi
args+=("$scenario")

# Run cdx test in host-user mode with -e HOME=/tmp and --network none.
set +e
docker run --rm   --user "${uid}:${gid}"   -e HOME=/tmp   --network none   -v "$abs_sdk_dir":/var/lib/cdx/.dpm   -v "$abs_workdir":/work   -w /work   "$image"   "${args[@]}"
rc=$?
set -e

if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  echo "exit-code=$rc" >> "$GITHUB_OUTPUT"
fi
exit "$rc"
