#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# Offline, reproducible release dry-run for cdx (ADR 0011: M5-X8, M5-X9, M5-X10).
# Builds darwin/arm64, linux/amd64 and linux/arm64 archives twice into distinct directories
# outside the repository, bundles third-party module licenses from the local
# Go module cache, generates and checks SHA256SUMS, verifies archive contents
# against a strict allowlist, checks "cdx version" and "go version -m", and
# proves byte-identical reproducibility with zero network, tag, or upload steps.
#
# SBOM (ADR 0012 B2, slice M6-S7): every target archive gets a companion
# CycloneDX 1.6 JSON SBOM named cdx_<version>_<os>_<arch>.cdx.json, generated
# from the staged binary <stage>/cdx by the pinned cyclonedx-gomod binary.
# ci.sh downloads and hash-verifies that tool BEFORE this offline script runs
# and passes its absolute path in CDX_CYCLONEDX_GOMOD; this script re-checks
# the tool's sha256 against tooling/versions.env and never downloads anything.
# The SBOMs are listed in SHA256SUMS, compared byte for byte across the two
# builds, and each SBOM's components[] (name, version) set must equal the
# "dep" lines of "go version -m" of the binary inside the matching archive.
#
# Usage:
#   tooling/release-dry-run.sh [--version <v>] [--out-dir <dir>] [--keep-out]
#   tooling/release-dry-run.sh --verify-dir <dir> [--version <v>]
#   tooling/release-dry-run.sh --compare-dirs <dir1> <dir2> [--version <v>]

set -euo pipefail

export LC_ALL=C
export TZ=UTC
export GOPROXY=off
export GOTOOLCHAIN=local
export GOWORK=off
export CGO_ENABLED=0

# Release targets, in build order. linux/arm64 was added after v0.3.0; the
# published v0.3.0 release does not contain a linux/arm64 archive.
readonly TARGETS=("darwin/arm64" "linux/amd64" "linux/arm64")

die() {
  printf 'release-dry-run: ERROR: %s\n' "$*" >&2
  exit 1
}

log() {
  printf 'release-dry-run: %s\n' "$*" >&2
}

usage() {
  cat <<'EOF'
Usage:
  tooling/release-dry-run.sh [--version <v>] [--out-dir <dir>] [--keep-out]
  tooling/release-dry-run.sh --verify-dir <dir> [--version <v>]
  tooling/release-dry-run.sh --compare-dirs <dir1> <dir2> [--version <v>]
EOF
}

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd -P)"

validate_version() {
  local v="$1"
  [[ -n "$v" ]] || die "version must not be empty"
  [[ "$v" =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] || die "invalid version string: ${v}"
  [[ "$v" != *".."* ]] || die "version must not contain '..': ${v}"
}

# Resolve a path (which may not exist yet) to its canonical physical path
# without creating any directories, and refuse anything inside REPO_ROOT.
assert_outside_repo() {
  local raw="$1"
  [[ -n "$raw" ]] || die "output directory must not be empty"
  case "/${raw}/" in
    *"/../"*) die "output directory must not contain '..': ${raw}" ;;
  esac

  local cur="$raw"
  local suffix=""
  if [[ "$cur" != /* ]]; then
    cur="$(pwd -P)/${cur}"
  fi
  while [[ ! -e "$cur" ]]; do
    local parent base
    parent="$(dirname "$cur")"
    base="$(basename "$cur")"
    if [[ "$parent" == "$cur" ]]; then
      break
    fi
    if [[ -n "$suffix" ]]; then
      suffix="${base}/${suffix}"
    else
      suffix="${base}"
    fi
    cur="$parent"
  done

  local real_base resolved
  real_base="$(cd "$cur" && pwd -P)"
  if [[ -n "$suffix" ]]; then
    resolved="${real_base%/}/${suffix}"
  else
    resolved="${real_base}"
  fi

  if [[ "$resolved" == "$REPO_ROOT" || "$resolved" == "${REPO_ROOT}/"* ]]; then
    die "output directory must be outside repository root (${REPO_ROOT}): ${resolved}"
  fi
}

load_module_ground_truth() {
  MOD_PATH="$(cd "$REPO_ROOT" && go list -m -f '{{.Path}}')"
  [[ -n "$MOD_PATH" ]] || die "failed to read main module path from go.mod"
  GOMOD_DEPS_FILE="${WORK_ROOT}/gomod-deps.txt"
  # Why not 'go list -m ... all': 'all' walks the whole module graph, which
  # includes the go.mod files of modules that are never linked into the
  # binary. A normal 'go build' or 'go test' never downloads those modules,
  # so in a fresh (cold) module cache with GOPROXY=off the lookup fails with
  # "module lookup disabled by GOPROXY=off". Instead, read the module paths
  # of the Require block of go.mod ('go mod edit -json' reads only the local
  # go.mod and never consults the module graph or the network) and pass
  # exactly those paths to 'go list -m', which resolves them from the cache.
  # The awk below reads only entries inside the top-level "Require": [ ... ]
  # array, so "Path" keys of Replace, Exclude or Retract entries are ignored.
  local -a reqs=()
  mapfile -t reqs < <(
    cd "$REPO_ROOT" && go mod edit -json | awk '
      /^\t"Require": \[/ { in_require = 1; next }
      in_require && /^\t\]/ { in_require = 0; next }
      in_require && /"Path": "/ {
        path = $0
        sub(/^.*"Path": "/, "", path)
        sub(/".*$/, "", path)
        print path
      }
    '
  )
  (( ${#reqs[@]} > 0 )) || die "no required modules found in go.mod"
  (cd "$REPO_ROOT" && go list -m -f '{{if not .Main}}{{.Path}} {{.Version}}{{end}}' "${reqs[@]}") \
    | awk 'NF == 2 { print $1, $2 }' \
    | sort -u > "$GOMOD_DEPS_FILE"
}

# ---------------------------------------------------------------------------
# SBOM support (ADR 0012 B2, slice M6-S7)
# ---------------------------------------------------------------------------

# Read one KEY=VALUE pin from tooling/versions.env (parsed, never sourced).
versions_env_pin() {
  local key="$1"
  local val
  val="$(awk -F= -v k="$key" '$1 == k { print substr($0, length(k) + 2); exit }' "${REPO_ROOT}/tooling/versions.env")"
  [[ -n "$val" ]] || die "missing ${key} in tooling/versions.env"
  printf '%s' "$val"
}

# sha256_of FILE: print the lowercase hex sha256 of a regular file.
sha256_of() {
  sha256sum -- "$1" | awk '{ print $1 }'
}

# Locate and verify the pinned cyclonedx-gomod binary. ci.sh installs it before
# the offline dry-run and exports its absolute path as CDX_CYCLONEDX_GOMOD.
# The binary hash is re-checked here on every run, so a swapped or corrupted
# tool fails closed before any SBOM is generated. The tool's own file name is
# irrelevant: metadata.tools[].hashes records the executable's content hash.
SBOM_TOOL=""
SBOM_TOOL_SHA256=""
load_sbom_tool() {
  local tool="${CDX_CYCLONEDX_GOMOD:-}"
  [[ -n "$tool" ]] \
    || die "CDX_CYCLONEDX_GOMOD is not set: run the release dry-run through ./ci.sh release-dry-run, which installs the pinned cyclonedx-gomod first"
  [[ "$tool" == /* ]] || die "CDX_CYCLONEDX_GOMOD must be an absolute path: ${tool}"
  [[ -f "$tool" && ! -L "$tool" && -x "$tool" ]] \
    || die "CDX_CYCLONEDX_GOMOD is not a regular executable file: ${tool}"
  command -v python3 >/dev/null 2>&1 || die "python3 is required for the SBOM parity check"
  # The pinned cyclonedx-gomod binary differs per host architecture. Select the
  # pin for the host that runs this script: linux/amd64 (the release build host)
  # or linux/arm64. Other hosts fail closed.
  local sbom_host_arch
  case "$(uname -m)" in
    x86_64|amd64) sbom_host_arch="AMD64" ;;
    aarch64|arm64) sbom_host_arch="ARM64" ;;
    *) die "unsupported host architecture for the SBOM tool: $(uname -m)" ;;
  esac
  SBOM_TOOL_SHA256="$(versions_env_pin "CYCLONEDX_GOMOD_LINUX_${sbom_host_arch}_BIN_SHA256")"
  [[ "$SBOM_TOOL_SHA256" =~ ^[0-9a-f]{64}$ ]] || die "bad CYCLONEDX_GOMOD_LINUX_${sbom_host_arch}_BIN_SHA256 in tooling/versions.env"
  local got
  got="$(sha256_of "$tool")"
  [[ "$got" == "$SBOM_TOOL_SHA256" ]] \
    || die "cyclonedx-gomod binary sha256 mismatch: got ${got}, want ${SBOM_TOOL_SHA256} (${tool})"
  SBOM_TOOL="$tool"
}

# generate_sbom BIN OUT VERSION
# Write the CycloneDX 1.6 JSON SBOM of the staged binary BIN (which must be
# named "cdx", because the SBOM records the input's base name) to OUT.
# Flags are fixed by the intake conditions:
#   -json            JSON output (CycloneDX JSON)
#   -noserial        omit the random serialNumber
#   -notimestamp     omit metadata.timestamp (wall-clock time)
#   -short-purls     write pkg:golang/<module>@<version> without running "go env"
#   -output-version  CycloneDX specification version 1.6
#   -version         the release version, the same for every target and run
# Never pass -licenses or -assert-licenses (they run "go mod download", which
# needs the network) and never -std (it adds a "std" component that is not a
# dep line of "go version -m"). The environment is the fixed offline one set
# at the top of this script.
generate_sbom() {
  local bin="$1"
  local out="$2"
  local version="$3"
  [[ "$(basename "$bin")" == "cdx" ]] || die "SBOM input must be named cdx: ${bin}"
  [[ -f "$bin" && ! -L "$bin" ]] || die "SBOM input is not a regular file: ${bin}"
  rm -f -- "$out"
  "$SBOM_TOOL" bin -json -noserial -notimestamp -short-purls -output-version 1.6 \
    -version "$version" -output "$out" "$bin" \
    || die "cyclonedx-gomod failed for ${bin}"
  [[ -f "$out" && -s "$out" ]] || die "cyclonedx-gomod produced no SBOM: ${out}"
  chmod 0644 "$out"
}

# check_sbom SBOM META_FILE LABEL VERSION
# Validate one SBOM against the "go version -m" output in META_FILE:
#   - CycloneDX JSON, specVersion 1.6
#   - no serialNumber and no metadata.timestamp
#   - metadata.tools names cyclonedx-gomod at the pinned version, and its
#     SHA-256 tool hash equals the pinned binary hash
#   - metadata.component version equals the release version
#   - the components[] (name, version) multiset equals the "dep" (module,
#     version) lines of META_FILE exactly (no missing, no extra component)
check_sbom() {
  local sbom="$1"
  local meta_file="$2"
  local label="$3"
  local version="$4"
  [[ -f "$sbom" && ! -L "$sbom" ]] || die "missing SBOM for ${label}: ${sbom}"
  [[ -f "$meta_file" ]] || die "missing go version -m output for ${label}: ${meta_file}"
  local tool_version
  tool_version="$(versions_env_pin CYCLONEDX_GOMOD_VERSION)"
  python3 -I -B - "$sbom" "$meta_file" "$label" "$version" "$tool_version" "$SBOM_TOOL_SHA256" <<'PY' || die "SBOM check failed for ${label}: ${sbom}"
import json
import sys

sbom_path, meta_path, label, version, tool_version, tool_sha = sys.argv[1:7]


def fail(msg):
    print("release-dry-run: ERROR: SBOM %s: %s" % (label, msg), file=sys.stderr)
    sys.exit(1)


try:
    with open(sbom_path, "r", encoding="utf-8") as fh:
        bom = json.load(fh)
except (OSError, ValueError) as exc:
    fail("cannot parse JSON: %s" % exc)
if not isinstance(bom, dict):
    fail("top-level JSON value is not an object")
if bom.get("bomFormat") != "CycloneDX":
    fail("bomFormat is %r, want 'CycloneDX'" % bom.get("bomFormat"))
if bom.get("specVersion") != "1.6":
    fail("specVersion is %r, want '1.6'" % bom.get("specVersion"))
if "serialNumber" in bom:
    fail("serialNumber is present (expected -noserial)")
md = bom.get("metadata")
if not isinstance(md, dict):
    fail("metadata is missing")
if "timestamp" in md:
    fail("metadata.timestamp is present (expected -notimestamp)")

# Tool identity: same official binary everywhere, so the recorded hash is stable.
tools = md.get("tools")
entries = tools if isinstance(tools, list) else (tools.get("components", []) if isinstance(tools, dict) else [])
tool = next((t for t in entries if isinstance(t, dict) and t.get("name") == "cyclonedx-gomod"), None)
if tool is None:
    fail("metadata.tools does not name cyclonedx-gomod")
if tool.get("version") != "v" + tool_version:
    fail("metadata.tools cyclonedx-gomod version is %r, want %r" % (tool.get("version"), "v" + tool_version))
hashes = {h.get("alg"): h.get("content") for h in tool.get("hashes", []) if isinstance(h, dict)}
if hashes.get("SHA-256") != tool_sha:
    fail("metadata.tools SHA-256 is %r, want the pinned binary %s" % (hashes.get("SHA-256"), tool_sha))

root = md.get("component")
if not isinstance(root, dict) or root.get("version") != version:
    fail("metadata.component version is %r, want %r" % (root.get("version") if isinstance(root, dict) else None, version))

comps = bom.get("components", [])
if not isinstance(comps, list):
    fail("components is not a list")
sbom_set = []
for c in comps:
    if not isinstance(c, dict) or not isinstance(c.get("name"), str):
        fail("component without a name")
    sbom_set.append((c["name"], c.get("version", "")))

deps = []
with open(meta_path, "r", encoding="utf-8") as fh:
    for line in fh:
        parts = line.rstrip("\n").split("\t")
        if len(parts) >= 4 and parts[1] == "dep":
            deps.append((parts[2], parts[3]))
if not deps:
    fail("no dep lines in go version -m output")

sbom_sorted = sorted(sbom_set)
deps_sorted = sorted(deps)
if sbom_sorted != deps_sorted:
    missing = [d for d in deps_sorted if d not in sbom_sorted]
    extra = [c for c in sbom_sorted if c not in deps_sorted]
    fail("SBOM module parity mismatch against go version -m: missing=%s extra=%s"
         % (["%s %s" % d for d in missing], ["%s %s" % c for c in extra]))
print("release-dry-run: SBOM parity OK for %s: %d components match go version -m" % (label, len(deps_sorted)), file=sys.stderr)
PY
}

check_binary_metadata() {
  local bin="$1"
  local target_os="$2"
  local target_arch="$3"
  local meta_out="$4"

  go version -m "$bin" > "$meta_out"

  local expected_go got_go
  expected_go="go$(versions_env_pin GO_VERSION)"
  got_go="$(awk 'NR == 1 { print $NF; exit }' "$meta_out")"
  [[ "$got_go" == "$expected_go" ]] || die "binary Go version mismatch for ${target_os}/${target_arch}: got '${got_go}', want '${expected_go}' (pinned in tooling/versions.env)"

  local mod_line
  mod_line="$(awk '$1 == "mod" { print $2; exit }' "$meta_out")"
  [[ "$mod_line" == "$MOD_PATH" ]] || die "binary module mismatch for ${target_os}/${target_arch}: got '${mod_line}', want '${MOD_PATH}'"

  if awk '$1 == "=>" { found = 1 } END { exit !found }' "$meta_out"; then
    die "unexpected replace directive in go version -m for ${target_os}/${target_arch}"
  fi

  if awk '$1 == "build" && $2 ~ /^vcs\./ { found = 1 } END { exit !found }' "$meta_out"; then
    die "unexpected VCS metadata in binary for ${target_os}/${target_arch} (expected -buildvcs=false)"
  fi

  grep -qE $'^\tbuild\t-trimpath=true$' "$meta_out" \
    || die "missing -trimpath=true in binary metadata for ${target_os}/${target_arch}"
  grep -qE $'^\tbuild\tCGO_ENABLED=0$' "$meta_out" \
    || die "missing CGO_ENABLED=0 in binary metadata for ${target_os}/${target_arch}"
  grep -qE $'^\tbuild\tGOOS='"${target_os}"'$' "$meta_out" \
    || die "missing GOOS=${target_os} in binary metadata"
  grep -qE $'^\tbuild\tGOARCH='"${target_arch}"'$' "$meta_out" \
    || die "missing GOARCH=${target_arch} in binary metadata"

  local dep_count=0
  while read -r mod ver; do
    [[ -n "$mod" ]] || continue
    dep_count=$((dep_count + 1))
    if ! grep -qxF "${mod} ${ver}" "$GOMOD_DEPS_FILE"; then
      die "binary dep not in go.mod at expected version: ${mod} ${ver}"
    fi
  done < <(awk '$1 == "dep" { print $2, $3 }' "$meta_out")

  (( dep_count > 0 )) || die "no third-party dep lines found in go version -m for ${target_os}/${target_arch}"
}

collect_third_party_licenses() {
  local meta_file="$1"
  local lic_root="$2"
  local manifest="${lic_root}/MANIFEST.txt"

  : > "$manifest"

  while read -r mod ver; do
    [[ -n "$mod" ]] || continue
    local mod_dir
    mod_dir="$(cd "$REPO_ROOT" && go list -m -f '{{.Dir}}' "$mod")"
    [[ -n "$mod_dir" && -d "$mod_dir" ]] \
      || die "module cache directory missing for ${mod}@${ver} (offline build requires warm module cache)"

    local dest_dir="${lic_root}/${mod}@${ver}"
    mkdir -p "$dest_dir"

    local primary_count=0
    local copied_any=0
    local f base
    while IFS= read -r f; do
      [[ -n "$f" ]] || continue
      base="$(basename "$f")"
      cp "$f" "${dest_dir}/${base}"
      chmod 0644 "${dest_dir}/${base}"
      printf '%s\t%s\tTHIRD_PARTY_LICENSES/%s@%s/%s\n' "$mod" "$ver" "$mod" "$ver" "$base" >> "$manifest"
      copied_any=$((copied_any + 1))
      case "${base^^}" in
        LICENSE*|LICENCE*|COPYING*)
          primary_count=$((primary_count + 1))
          ;;
      esac
    done < <(find "$mod_dir" -maxdepth 1 -type f \
      \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' -o -iname 'PATENTS*' \) \
      | sort)

    (( primary_count > 0 && copied_any > 0 )) \
      || die "missing primary license file for linked module ${mod}@${ver} in ${mod_dir}"
  done < <(awk '$1 == "dep" { print $2, $3 }' "$meta_file" | sort -u)

  chmod 0644 "$manifest"
}

build_once() {
  local dest_dir="$1"
  local version="$2"
  local stage_root="${dest_dir}/.stage"

  mkdir -p "$dest_dir" "$stage_root"

  local archives=()
  local sboms=()
  local target target_os target_arch prefix stage meta_file archive_name
  for target in "${TARGETS[@]}"; do
    target_os="${target%/*}"
    target_arch="${target#*/}"
    prefix="cdx_${version}_${target_os}_${target_arch}"
    stage="${stage_root}/${prefix}"
    meta_file="${dest_dir}/modules_${target_os}_${target_arch}.txt"
    archive_name="${prefix}.tar.gz"

    mkdir -p "${stage}/THIRD_PARTY_LICENSES"

    (
      cd "$REPO_ROOT"
      GOOS="$target_os" GOARCH="$target_arch" CGO_ENABLED=0 \
        go build -mod=readonly -trimpath -buildvcs=false \
        -ldflags="-s -w -buildid= -X ${MOD_PATH}/internal/version.Version=${version}" \
        -o "${stage}/cdx" ./cmd/cdx
    )
    chmod 0755 "${stage}/cdx"

    check_binary_metadata "${stage}/cdx" "$target_os" "$target_arch" "$meta_file"

    # Companion CycloneDX SBOM of the staged binary, written next to the
    # archive (not inside it) and later listed in SHA256SUMS.
    generate_sbom "${stage}/cdx" "${dest_dir}/${prefix}.cdx.json" "$version"

    cp "${REPO_ROOT}/LICENSE" "${stage}/LICENSE"
    cp "${REPO_ROOT}/NOTICE" "${stage}/NOTICE"
    cp "${REPO_ROOT}/tooling/versions.env" "${stage}/versions.env"
    chmod 0644 "${stage}/LICENSE" "${stage}/NOTICE" "${stage}/versions.env"

    collect_third_party_licenses "$meta_file" "${stage}/THIRD_PARTY_LICENSES"

    find "$stage" -type d -exec chmod 0755 {} +

    tar \
      --sort=name \
      --mtime='UTC 1970-01-01 00:00:00' \
      --owner=0 \
      --group=0 \
      --numeric-owner \
      --format=gnu \
      -cf - -C "$stage_root" "$prefix" \
      | gzip -n -9 > "${dest_dir}/${archive_name}"

    archives+=("$archive_name")
    sboms+=("${prefix}.cdx.json")
  done

  (
    cd "$dest_dir"
    sha256sum "${archives[@]}" "${sboms[@]}" > SHA256SUMS
  )

  rm -rf -- "$stage_root"
}

verify_archive_allowlist() {
  local archive="$1"
  local prefix="$2"

  local listing="${WORK_ROOT}/tar-v.txt"
  tar -tvzf "$archive" > "$listing"

  # Allow only regular files (-) and directories (d); reject symlinks, hardlinks, devices.
  if awk '$1 !~ /^[-d]/ { print; bad = 1 } END { exit !bad }' "$listing"; then
    die "archive ${archive} contains non-regular/non-directory entry"
  fi

  local entries="${WORK_ROOT}/tar-list.txt"
  tar -tzf "$archive" > "$entries"

  local required=(
    "${prefix}/cdx"
    "${prefix}/LICENSE"
    "${prefix}/NOTICE"
    "${prefix}/versions.env"
    "${prefix}/THIRD_PARTY_LICENSES/MANIFEST.txt"
  )
  local req
  for req in "${required[@]}"; do
    grep -qxF "$req" "$entries" || die "archive ${archive} missing required file: ${req}"
  done

  local entry rel
  while IFS= read -r entry; do
    [[ -n "$entry" ]] || continue
    case "$entry" in
      "${prefix}/"|"${prefix}/cdx"|"${prefix}/LICENSE"|"${prefix}/NOTICE"|"${prefix}/versions.env"|"${prefix}/THIRD_PARTY_LICENSES/"|"${prefix}/THIRD_PARTY_LICENSES/MANIFEST.txt")
        continue
        ;;
      "${prefix}/THIRD_PARTY_LICENSES/"*/)
        rel="${entry#"${prefix}/THIRD_PARTY_LICENSES/"}"
        case "/${rel}" in
          *"/."*) die "archive ${archive} contains hidden directory entry: ${entry}" ;;
        esac
        continue
        ;;
      "${prefix}/THIRD_PARTY_LICENSES/"*)
        rel="${entry#"${prefix}/THIRD_PARTY_LICENSES/"}"
        local base
        base="$(basename "$rel")"
        case "${base^^}" in
          LICENSE*|LICENCE*|COPYING*|NOTICE*|PATENTS*)
            case "/${rel}" in
              *"/."*) die "archive ${archive} contains hidden path entry: ${entry}" ;;
            esac
            continue
            ;;
          *)
            die "archive ${archive} contains disallowed file under THIRD_PARTY_LICENSES: ${entry}"
            ;;
        esac
        ;;
      *)
        die "archive ${archive} contains disallowed entry outside allowlist: ${entry}"
        ;;
    esac
  done < "$entries"
}

verify_release_dir() {
  local dir="$1"
  local version="$2"

  [[ -d "$dir" ]] || die "release directory does not exist: ${dir}"
  [[ -f "${dir}/SHA256SUMS" ]] || die "missing SHA256SUMS in ${dir}"

  local expected_sums_files="${WORK_ROOT}/expected-archives.txt"
  local actual_sums_files="${WORK_ROOT}/actual-archives.txt"
  : > "$expected_sums_files"
  local target target_os target_arch
  for target in "${TARGETS[@]}"; do
    target_os="${target%/*}"
    target_arch="${target#*/}"
    printf 'cdx_%s_%s_%s.tar.gz\n' "$version" "$target_os" "$target_arch" >> "$expected_sums_files"
    printf 'cdx_%s_%s_%s.cdx.json\n' "$version" "$target_os" "$target_arch" >> "$expected_sums_files"
  done
  sort "$expected_sums_files" -o "$expected_sums_files"

  awk '{ print $2 }' "${dir}/SHA256SUMS" | sort > "$actual_sums_files"
  if ! cmp -s "$expected_sums_files" "$actual_sums_files"; then
    die "SHA256SUMS file list does not match expected archives and SBOMs in ${dir}"
  fi

  (cd "$dir" && sha256sum -c SHA256SUMS >/dev/null) \
    || die "SHA256SUMS verification failed in ${dir}"

  local host_os host_arch
  host_os="$(go env GOOS)"
  host_arch="$(go env GOARCH)"

  for target in "${TARGETS[@]}"; do
    target_os="${target%/*}"
    target_arch="${target#*/}"
    local prefix="cdx_${version}_${target_os}_${target_arch}"
    local archive="${dir}/${prefix}.tar.gz"
    [[ -f "$archive" ]] || die "missing archive: ${archive}"

    verify_archive_allowlist "$archive" "$prefix"

    local unpack="${WORK_ROOT}/unpack_${target_os}_${target_arch}"
    rm -rf -- "$unpack"
    mkdir -p "$unpack"
    tar -xzf "$archive" -C "$unpack"

    local bin="${unpack}/${prefix}/cdx"
    [[ -x "$bin" ]] || die "unpacked binary is not executable: ${bin}"

    local meta_check="${WORK_ROOT}/verify_meta_${target_os}_${target_arch}.txt"
    check_binary_metadata "$bin" "$target_os" "$target_arch" "$meta_check"

    # Verify every linked third-party module has at least one non-empty primary license file.
    local lic_root="${unpack}/${prefix}/THIRD_PARTY_LICENSES"
    local mod ver mod_lic_dir primary_ok f
    while read -r mod ver; do
      [[ -n "$mod" ]] || continue
      mod_lic_dir="${lic_root}/${mod}@${ver}"
      [[ -d "$mod_lic_dir" ]] || die "archive ${archive} missing license dir for ${mod}@${ver}"
      primary_ok=0
      while IFS= read -r f; do
        [[ -n "$f" && -s "$f" ]] || continue
        primary_ok=$((primary_ok + 1))
      done < <(find "$mod_lic_dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' \))
      (( primary_ok > 0 )) || die "archive ${archive} missing non-empty primary license for ${mod}@${ver}"
    done < <(awk '$1 == "dep" { print $2, $3 }' "$meta_check" | sort -u)

    if [[ "$target_os" == "$host_os" && "$target_arch" == "$host_arch" ]]; then
      local ver_text ver_json
      ver_text="$("$bin" version)"
      case "$ver_text" in
        "cdx ${version} ("*) ;;
        *) die "cdx version mismatch for ${prefix}: got '${ver_text}', want prefix 'cdx ${version} ('" ;;
      esac
      ver_json="$("$bin" version --format json)"
      grep -qF "\"cdx\": \"${version}\"" <<< "$ver_json" \
        || die "cdx version --format json mismatch for ${prefix}: ${ver_json}"
    fi
  done

  # Companion SBOMs, checked after every archive and version check above so
  # that an archive or version fault is still reported by its own check first.
  for target in "${TARGETS[@]}"; do
    target_os="${target%/*}"
    target_arch="${target#*/}"
    local prefix="cdx_${version}_${target_os}_${target_arch}"
    local unpack="${WORK_ROOT}/unpack_${target_os}_${target_arch}"
    local meta_check="${WORK_ROOT}/verify_meta_${target_os}_${target_arch}.txt"
    # Re-read the embedded binary metadata so the parity input is exactly the
    # "go version -m" output of the binary inside this archive.
    check_binary_metadata "${unpack}/${prefix}/cdx" "$target_os" "$target_arch" "$meta_check"
    # The SBOM must be a regular file, and its components[] (name, version)
    # set must equal the dep lines of that metadata.
    local sbom="${dir}/${prefix}.cdx.json"
    [[ -f "$sbom" && ! -L "$sbom" ]] || die "missing SBOM for ${prefix}: ${sbom}"
    check_sbom "$sbom" "$meta_check" "$prefix" "$version"
  done
}

compare_release_dirs() {
  local dir1="$1"
  local dir2="$2"
  local version="$3"

  [[ -f "${dir1}/SHA256SUMS" && -f "${dir2}/SHA256SUMS" ]] \
    || die "both directories must contain SHA256SUMS"

  if ! cmp -s "${dir1}/SHA256SUMS" "${dir2}/SHA256SUMS"; then
    log "SHA256SUMS differ between ${dir1} and ${dir2}:"
    diff -u "${dir1}/SHA256SUMS" "${dir2}/SHA256SUMS" >&2 || true
    die "reproducibility check failed: SHA256SUMS mismatch"
  fi

  local target target_os target_arch archive
  for target in "${TARGETS[@]}"; do
    target_os="${target%/*}"
    target_arch="${target#*/}"
    archive="cdx_${version}_${target_os}_${target_arch}.tar.gz"
    if ! cmp -s "${dir1}/${archive}" "${dir2}/${archive}"; then
      log "archive differs: ${archive}"
      sha256sum "${dir1}/${archive}" "${dir2}/${archive}" >&2 || true
      die "reproducibility check failed: ${archive} is not byte-identical across builds"
    fi
    local sbom="cdx_${version}_${target_os}_${target_arch}.cdx.json"
    [[ -f "${dir1}/${sbom}" && -f "${dir2}/${sbom}" ]] \
      || die "missing SBOM ${sbom} in ${dir1} or ${dir2}"
    if ! cmp -s "${dir1}/${sbom}" "${dir2}/${sbom}"; then
      log "SBOM differs: ${sbom}"
      sha256sum "${dir1}/${sbom}" "${dir2}/${sbom}" >&2 || true
      die "reproducibility check failed: SBOM ${sbom} is not byte-identical across builds"
    fi
  done
}

snapshot_git_state() {
  local status_file="$1"
  local tags_file="$2"
  if (cd "$REPO_ROOT" && git rev-parse --is-inside-work-tree >/dev/null 2>&1); then
    (cd "$REPO_ROOT" && git status --porcelain) > "$status_file"
    (cd "$REPO_ROOT" && git for-each-ref refs/tags) > "$tags_file"
  else
    : > "$status_file"
    : > "$tags_file"
  fi
}

main() {
  local version="0.0.0-dryrun"
  local out_dir=""
  local keep_out=0
  local verify_dir=""
  local compare_dir1=""
  local compare_dir2=""

  while [[ $# -gt 0 ]]; do
    case "$1" in
      --version)
        [[ $# -ge 2 ]] || die "--version requires a value"
        version="$2"
        shift 2
        ;;
      --out-dir)
        [[ $# -ge 2 ]] || die "--out-dir requires a value"
        out_dir="$2"
        shift 2
        ;;
      --keep-out)
        keep_out=1
        shift
        ;;
      --verify-dir)
        [[ $# -ge 2 ]] || die "--verify-dir requires a value"
        verify_dir="$2"
        shift 2
        ;;
      --compare-dirs)
        [[ $# -ge 3 ]] || die "--compare-dirs requires two directories"
        compare_dir1="$2"
        compare_dir2="$3"
        shift 3
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        die "unknown argument: $1"
        ;;
    esac
  done

  validate_version "$version"

  WORK_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/cdx-release-dry-run.XXXXXX")"
  KEEP_WORK=0
  cleanup() {
    if [[ "${KEEP_WORK:-0}" -eq 0 && -n "${WORK_ROOT:-}" && -d "$WORK_ROOT" ]]; then
      rm -rf -- "$WORK_ROOT"
    fi
  }
  trap cleanup EXIT

  if [[ -n "$compare_dir1" ]]; then
    compare_release_dirs "$compare_dir1" "$compare_dir2" "$version"
    log "COMPARE PASS: ${compare_dir1} and ${compare_dir2} are byte-identical"
    exit 0
  fi

  load_module_ground_truth
  load_sbom_tool

  if [[ -n "$verify_dir" ]]; then
    verify_release_dir "$verify_dir" "$version"
    log "VERIFY PASS: ${verify_dir} (version=${version})"
    exit 0
  fi

  if [[ -n "$out_dir" ]]; then
    assert_outside_repo "$out_dir"
    mkdir -p "$out_dir"
  fi

  local git_status_before="${WORK_ROOT}/git-status-before.txt"
  local git_tags_before="${WORK_ROOT}/git-tags-before.txt"
  local git_status_after="${WORK_ROOT}/git-status-after.txt"
  local git_tags_after="${WORK_ROOT}/git-tags-after.txt"
  snapshot_git_state "$git_status_before" "$git_tags_before"

  local run1="${WORK_ROOT}/build-a/run1"
  local run2="${WORK_ROOT}/build-b/nested/run2"

  log "building run 1 (version=${version}, targets=${TARGETS[*]})"
  build_once "$run1" "$version"
  log "building run 2 in distinct directory for reproducibility check"
  build_once "$run2" "$version"

  compare_release_dirs "$run1" "$run2" "$version"
  verify_release_dir "$run1" "$version"

  local final_dir=""
  if [[ -n "$out_dir" ]]; then
    final_dir="$out_dir"
    cp "${run1}/SHA256SUMS" "${final_dir}/SHA256SUMS"
    cp "${run1}"/cdx_"${version}"_*.tar.gz "${final_dir}/"
    cp "${run1}"/cdx_"${version}"_*.cdx.json "${final_dir}/"
    cp "${run1}"/modules_*.txt "${final_dir}/"
    (cd "$final_dir" && sha256sum -c SHA256SUMS >/dev/null) \
      || die "SHA256SUMS verification failed in final output dir ${final_dir}"
  elif [[ "$keep_out" -eq 1 ]]; then
    KEEP_WORK=1
    final_dir="$run1"
  fi

  snapshot_git_state "$git_status_after" "$git_tags_after"
  cmp -s "$git_status_before" "$git_status_after" \
    || die "repository working tree changed during release dry-run"
  cmp -s "$git_tags_before" "$git_tags_after" \
    || die "repository tags changed during release dry-run"

  log "PASS: reproducible release dry-run verified (version=${version})"
  while IFS= read -r line; do
    log "  ${line}"
  done < "${run1}/SHA256SUMS"
  if [[ -n "$final_dir" ]]; then
    log "artifacts written to: ${final_dir}"
  fi
}

main "$@"
