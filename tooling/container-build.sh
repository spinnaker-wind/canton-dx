#!/usr/bin/env bash
# tooling/container-build.sh: build the canton-dx container image (linux/amd64 or linux/arm64)
# (Option B: cdx, Eclipse Temurin JDK 21 and dpm 1.1.3; no Daml SDK) and export
# it as a docker image tar, or verify such a tar.
#
# This script never logs in to a registry, never pushes, and never changes
# package visibility. It only builds and exports a file.
#
# Usage:
#   bash tooling/container-build.sh --version VERSION --revision SHA --created TIME \
#        --output type=docker,dest=PATH [--release-dir DIR] [--tag NAME]
#   bash tooling/container-build.sh --verify PATH
#
# Build mode:
#   VERSION   release version without the leading "v", for example 0.2.0.
#   SHA       full 40-hex commit the release was built from (OCI revision label).
#   TIME      commit time in ISO 8601 (OCI created label); also SOURCE_DATE_EPOCH.
#   --no-cache  optional. Pass --no-cache to buildx so a cached layer cannot hide a difference.
#   PATH      destination of the exported docker image tar.
#   DIR       directory holding cdx_VERSION_linux_<arch>.tar.gz and SHA256SUMS.
#             Default: $RUNNER_TEMP/cdx-release-build when RUNNER_TEMP is set,
#             otherwise ./release if it already holds both files.
#   NAME      local image name written into the tar. Default: canton-dx:VERSION.
#             It is a local name only; the push job retags it.
#
# Prerequisite for build mode: a buildx builder whose driver supports the
# docker exporter with a destination file, for example the
# "docker-container" driver. The default "docker" driver cannot write
# "--output type=docker,dest=PATH" and fails with "Docker exporter is not
# supported for the docker driver". Create and select such a builder once:
#   docker buildx create --name cdx-builder --driver docker-container --use
# Verify mode needs only "docker load" and "docker run".
#
# Pins: tooling/container-base.env (base digest, apt snapshots, apt versions)
# and tooling/versions.env (Temurin and dpm URLs and sha256). Both are parsed
# as plain KEY=VALUE and never sourced.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

die() { printf 'container-build: %s\n' "$*" >&2; exit 1; }
log() { printf '==> %s\n' "$*" >&2; }

# Read KEY=VALUE lines from a pin file into the associative array PINS.
declare -A PINS=()
read_pins() {
  local file="$1" line
  [[ -f "$file" && ! -L "$file" ]] || die "pin file missing or a symlink: $file"
  while IFS= read -r line || [[ -n "$line" ]]; do
    [[ -z "$line" || "$line" == \#* ]] && continue
    [[ "$line" =~ ^([A-Z0-9_]+)=([^[:space:]]*)$ ]] || die "bad line in $file: $line"
    PINS["${BASH_REMATCH[1]}"]="${BASH_REMATCH[2]}"
  done < "$file"
}
pin() { [[ -n "${PINS[$1]:-}" ]] || die "missing $1 in the pin files"; printf '%s' "${PINS[$1]}"; }

need_docker() {
  command -v docker >/dev/null 2>&1 || die "docker is not installed"
  docker buildx version >/dev/null 2>&1 || die "docker buildx is not available"
}

# Stage the verified linux release archive for PLATFORM_ARCH and SHA256SUMS into release/.
stage_release() {
  local version="$1" src="$2" f
  local archive="cdx_${version}_linux_${PLATFORM_ARCH}.tar.gz"
  [[ -n "$src" ]] || die "no release directory: pass --release-dir or set RUNNER_TEMP"
  [[ -d "$src" && ! -L "$src" ]] || die "release directory missing or a symlink: $src"
  if [[ "$(cd "$src" && pwd)" != "$ROOT/release" ]]; then
    rm -rf -- release
    mkdir -p -- release
    for f in "$archive" SHA256SUMS; do
      [[ -f "$src/$f" && ! -L "$src/$f" ]] || die "missing $f in $src"
      cp -- "$src/$f" "release/$f"
    done
  fi
  for f in "$archive" SHA256SUMS; do
    [[ -f "release/$f" && ! -L "release/$f" ]] || die "missing release/$f"
  done
  (cd release && sha256sum -c --ignore-missing SHA256SUMS) || die "release archive checksum mismatch"
}

build() {
  local version="$1" revision="$2" created="$3" output="$4" release_dir="$5" tag="$6"
  local -a nocache=()
  if [[ "${NO_CACHE:-0}" == 1 ]]; then nocache=(--no-cache); fi
  [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "--version must look like 0.2.0"
  [[ "$revision" =~ ^[0-9a-f]{40}$ ]] || die "--revision must be a full 40-hex commit SHA"
  [[ "$created" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(Z|[+-][0-9]{2}:[0-9]{2})$ ]] \
    || die "--created must be an ISO 8601 time"
  [[ "$output" == type=docker,dest=* ]] || die "--output must be type=docker,dest=PATH"
  local dest="${output#type=docker,dest=}"
  [[ -n "$dest" && "$dest" != *","* ]] || die "bad --output destination"
  [[ -n "$tag" ]] || tag="canton-dx:${version}"
  [[ "$tag" =~ ^[a-z0-9][a-z0-9._/-]*:[A-Za-z0-9._-]+$ ]] || die "bad --tag"

  need_docker
  read_pins tooling/container-base.env
  read_pins tooling/versions.env
  stage_release "$version" "$release_dir"

  local epoch
  epoch="$(date -u -d "$created" +%s)" || die "cannot parse --created"

  log "building $tag for linux/${PLATFORM_ARCH}"
  # rewrite-timestamp=true makes BuildKit rewrite file timestamps inside the
  # exported image to SOURCE_DATE_EPOCH. Without it, SOURCE_DATE_EPOCH only
  # fixes the image config created time, and checkout and build times stay
  # in the layer file metadata.
  SOURCE_DATE_EPOCH="$epoch" docker buildx build \
    ${nocache[@]+"${nocache[@]}"} \
    --platform "linux/${PLATFORM_ARCH}" \
    --provenance=false \
    --build-arg "BASE_IMAGE=$(pin BASE_IMAGE)" \
    --build-arg "BASE_IMAGE_INDEX_DIGEST=$(pin BASE_IMAGE_INDEX_DIGEST)" \
    --build-arg "DEBIAN_SNAPSHOT_DEBIAN=$(pin DEBIAN_SNAPSHOT_DEBIAN)" \
    --build-arg "DEBIAN_SNAPSHOT_SECURITY=$(pin DEBIAN_SNAPSHOT_SECURITY)" \
    --build-arg "APT_CA_CERTIFICATES_VERSION=$(pin APT_CA_CERTIFICATES_VERSION)" \
    --build-arg "APT_CURL_VERSION=$(pin APT_CURL_VERSION)" \
    --build-arg "APT_PYTHON3_VERSION=$(pin APT_PYTHON3_VERSION)" \
    --build-arg "APT_PYTHON3_11_VERSION=$(pin APT_PYTHON3_11_VERSION)" \
    --build-arg "TEMURIN_LINUX_X64_URL=$(pin TEMURIN_LINUX_X64_URL)" \
    --build-arg "TEMURIN_LINUX_X64_SHA256=$(pin TEMURIN_LINUX_X64_SHA256)" \
    --build-arg "DPM_LINUX_AMD64_URL=$(pin DPM_LINUX_AMD64_URL)" \
    --build-arg "DPM_LINUX_AMD64_SHA256=$(pin DPM_LINUX_AMD64_SHA256)" \
    --build-arg "TEMURIN_LINUX_AARCH64_URL=$(pin TEMURIN_LINUX_AARCH64_URL)" \
    --build-arg "TEMURIN_LINUX_AARCH64_SHA256=$(pin TEMURIN_LINUX_AARCH64_SHA256)" \
    --build-arg "DPM_LINUX_ARM64_URL=$(pin DPM_LINUX_ARM64_URL)" \
    --build-arg "DPM_LINUX_ARM64_SHA256=$(pin DPM_LINUX_ARM64_SHA256)" \
    --build-arg "VERSION=$version" \
    --build-arg "REVISION=$revision" \
    --build-arg "CREATED=$created" \
    --tag "$tag" \
    --output "${output},rewrite-timestamp=true" \
    --file Dockerfile \
    .
  [[ -f "$dest" ]] || die "image tar was not written: $dest"
  log "wrote $dest"
  sha256sum "$dest"
}

# Verify the contents of an exported image tar (GHCR-02, 03, 04, 10, 17, 18).
# Loads the tar into the local docker engine only.
verify() {
  local tar="$1" loaded image
  [[ -f "$tar" && ! -L "$tar" ]] || die "image tar missing or a symlink: $tar"
  need_docker
  read_pins tooling/container-base.env
  read_pins tooling/versions.env
  loaded="$(docker load -i "$tar" | sed -n 's/^Loaded image: //p' | head -n1)"
  [[ -n "$loaded" ]] || die "docker load did not report a loaded image"
  image="$loaded"
  log "loaded $image"

  local fail=0
  check() { # check DESCRIPTION EXPECTED ACTUAL
    if [[ "$2" == "$3" ]]; then printf 'OK   %s: %s\n' "$1" "$3"
    else printf 'FAIL %s: got %s, want %s\n' "$1" "$3" "$2"; fail=1; fi
  }
  run() { docker run --rm --network none "$@"; }

  local got_platform
  got_platform="$(docker image inspect "$image" --format '{{.Os}}/{{.Architecture}}')"
  # Callers that omit --platform still require linux/amd64, as before.
  check "platform" "${VERIFY_PLATFORM:-linux/amd64}" "$got_platform"
  check "user" "10001:10001" "$(docker image inspect "$image" --format '{{.Config.User}}')"
  check "id" "uid=10001 gid=10001" "$(run --entrypoint id "$image" -u | sed 's/^/uid=/') $(run --entrypoint id "$image" -g | sed 's/^/gid=/')"
  check "label licenses" "Apache-2.0" "$(docker image inspect "$image" --format '{{index .Config.Labels "org.opencontainers.image.licenses"}}')"
  check "label source" "https://github.com/spinnaker-wind/canton-dx" "$(docker image inspect "$image" --format '{{index .Config.Labels "org.opencontainers.image.source"}}')"

  local envout
  envout="$(run --entrypoint env "$image")"
  for want in "DPM_HOME=/var/lib/cdx/.dpm" "DPM_AUTO_INSTALL=false" \
              "JAVA_HOME=/opt/java/temurin-21.0.13.1+2" "JAVA_TOOL_OPTIONS=-XX:-UseBASE64Intrinsics" \
              "CDX_TOOLS_DIR=/opt/canton-dx/tools" "HOME=/var/lib/cdx"; do
    if grep -Fxq -- "$want" <<< "$envout"; then printf 'OK   env %s\n' "$want"; else printf 'FAIL env missing %s\n' "$want"; fail=1; fi
  done
  local pathval
  pathval="$(sed -n 's/^PATH=//p' <<< "$envout")"
  if [[ ":$pathval:" == *":/opt/canton-dx/tools/dpm-1.1.3:"* ]]; then printf 'OK   PATH has the pinned dpm directory\n'; else printf 'FAIL PATH lacks /opt/canton-dx/tools/dpm-1.1.3: %s\n' "$pathval"; fail=1; fi
  check "command -v dpm" "/opt/canton-dx/tools/dpm-1.1.3/dpm" "$(run --entrypoint bash "$image" -c 'command -v dpm')"

  check "home modes" $'10001:10001 711\n10001:10001 700' "$(run --entrypoint stat "$image" -c '%u:%g %a' /var/lib/cdx /var/lib/cdx/.dpm)"
  check "setuid/setgid files" "" "$(run --user 0:0 --entrypoint find "$image" / -xdev -perm /6000 -print)"
  check "sudo, go, git absent" "" "$(run --entrypoint bash "$image" -c 'for c in sudo go git; do command -v "$c" || true; done')"
  check ".git absent" "" "$(run --entrypoint bash "$image" -c 'find / -xdev -name .git -print')"

  local pkg want
  for pkg in ca-certificates curl python3 python3.11; do
    case "$pkg" in
      ca-certificates) want="$(pin APT_CA_CERTIFICATES_VERSION)" ;;
      curl) want="$(pin APT_CURL_VERSION)" ;;
      python3) want="$(pin APT_PYTHON3_VERSION)" ;;
      python3.11) want="$(pin APT_PYTHON3_11_VERSION)" ;;
    esac
    check "apt $pkg" "$want" "$(run --entrypoint dpkg-query "$image" -W -f '${Version}' "$pkg")"
  done

  local javaout dpmout
  javaout="$(run --entrypoint java "$image" -version 2>&1)"
  grep -Fq -- "$(pin JAVA_VERSION)" <<< "$javaout" && printf 'OK   java %s\n' "$(pin JAVA_VERSION)" || { printf 'FAIL java version:\n%s\n' "$javaout"; fail=1; }
  grep -Fq -- "Picked up JAVA_TOOL_OPTIONS: -XX:-UseBASE64Intrinsics" <<< "$javaout" && printf 'OK   JAVA_TOOL_OPTIONS picked up\n' || { printf 'FAIL JAVA_TOOL_OPTIONS not picked up\n'; fail=1; }
  dpmout="$(run --entrypoint dpm "$image" --version 2>&1)"
  grep -Eq "^version: \"?$(pin DPM_VERSION)\"?$" <<< "$dpmout" && printf 'OK   dpm %s\n' "$(pin DPM_VERSION)" || { printf 'FAIL dpm version:\n%s\n' "$dpmout"; fail=1; }
  check "baked dpm hash" "$(run --entrypoint cat "$image" /opt/canton-dx/dpm.sha256)" "$(run --entrypoint sha256sum "$image" /opt/canton-dx/tools/dpm-1.1.3/dpm | cut -d' ' -f1)"

  # Fail closed unless the image's cdx reports exactly the release version
  # recorded in the image label org.opencontainers.image.version and the SDK
  # and dpm pins from tooling/versions.env (GHCR specification section 3.5).
  # A non-zero exit, extra output, or any disagreement is a verification failure.
  local cdxout cdxrc=0 labelver wantcdx
  labelver="$(docker image inspect "$image" --format '{{index .Config.Labels "org.opencontainers.image.version"}}')"
  cdxout="$(run "$image" version 2>&1)" || cdxrc=$?
  printf 'cdx version output: %s\n' "$cdxout"
  if [[ ! "$labelver" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    printf 'FAIL cdx version: image label org.opencontainers.image.version is missing or not a version: %s\n' "$labelver"
    fail=1
  else
    wantcdx="cdx ${labelver} (sdk pin $(pin SDK_VERSION), dpm pin $(pin DPM_VERSION))"
    if [[ "$cdxrc" -ne 0 ]]; then
      printf 'FAIL cdx version: cdx version exited %s\n' "$cdxrc"; fail=1
    elif [[ "$cdxout" == "$wantcdx" ]]; then
      printf 'OK   cdx version: %s\n' "$cdxout"
    else
      printf 'FAIL cdx version: got %s, want %s\n' "$cdxout" "$wantcdx"; fail=1
    fi
  fi

  local lic
  for lic in /opt/canton-dx/licenses/canton-dx/LICENSE /opt/canton-dx/licenses/canton-dx/NOTICE \
             /opt/canton-dx/licenses/canton-dx/THIRD_PARTY_LICENSES /opt/canton-dx/licenses/dpm/LICENSE \
             /opt/canton-dx/licenses/temurin/TEMURIN-SOURCE.txt /opt/java/temurin-21.0.13.1+2/legal \
             /opt/java/temurin-21.0.13.1+2/NOTICE /opt/canton-dx/ci.sh /opt/canton-dx/tooling/versions.env \
             /opt/canton-dx/tooling/daml-sdk.digests /usr/local/bin/canton-dx-sdk-setup; do
    if run --entrypoint test "$image" -e "$lic"; then printf 'OK   present %s\n' "$lic"; else printf 'FAIL missing %s\n' "$lic"; fail=1; fi
  done
  check "no SDK in image" "" "$(run --entrypoint bash "$image" -c 'ls -A /var/lib/cdx/.dpm; find / -xdev \( -name "canton-open-source*" -o -name "daml-shell*" -o -name "damlc*" \) -print 2>/dev/null')"

  [[ "$fail" -eq 0 ]] || die "image verification failed"
  log "image verification passed"
}

# PLATFORM_ARCH is amd64 unless --platform linux/arm64 is given.
# Existing callers that omit --platform keep building linux/amd64.
PLATFORM_ARCH=amd64
VERIFY_PLATFORM=""

main() {
  local version="" revision="" created="" output="" release_dir="" tag="" verify_tar=""
  NO_CACHE=0
  if [[ "${1:-}" == --verify ]]; then
    shift
    [[ $# -ge 1 ]] || die "usage: --verify PATH [--platform linux/amd64|linux/arm64]"
    verify_tar="$1"
    shift
    while [[ $# -gt 0 ]]; do
      case "$1" in
        --platform)
          [[ "${2:-}" == linux/amd64 || "${2:-}" == linux/arm64 ]] || die "--platform must be linux/amd64 or linux/arm64"
          VERIFY_PLATFORM="${2:-}"
          shift 2
          ;;
        *) die "unexpected argument: $1" ;;
      esac
    done
    verify "$verify_tar"
    return
  fi
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --version) version="${2:-}"; shift 2 ;;
      --revision) revision="${2:-}"; shift 2 ;;
      --created) created="${2:-}"; shift 2 ;;
      --output) output="${2:-}"; shift 2 ;;
      --release-dir) release_dir="${2:-}"; shift 2 ;;
      --tag) tag="${2:-}"; shift 2 ;;
      --no-cache) NO_CACHE=1; shift ;;
      --platform)
        [[ "${2:-}" == linux/amd64 || "${2:-}" == linux/arm64 ]] || die "--platform must be linux/amd64 or linux/arm64"
        PLATFORM_ARCH="${2#linux/}"
        shift 2
        ;;
      *) die "unexpected argument: $1" ;;
    esac
  done
  if [[ -z "$release_dir" ]]; then
    if [[ -n "${RUNNER_TEMP:-}" ]]; then release_dir="$RUNNER_TEMP/cdx-release-build"
    elif [[ -d release ]]; then release_dir="$ROOT/release"
    fi
  fi
  build "$version" "$revision" "$created" "$output" "$release_dir" "$tag"
}

main "$@"
