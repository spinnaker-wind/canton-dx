#!/usr/bin/env bash
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# Single CI entry point. Usage: ./ci.sh <step> [<step>...]
#   go-install   install Go from the pinned go.dev tarball (sha256-checked) onto $GITHUB_PATH
#   go-assert    assert the active Go toolchain is exactly GO_VERSION
#   fmt vet test build
#   lint         install golangci-lint from its pinned release (sha256-checked) and run it
#   vuln         install govulncheck@GOVULNCHECK_VERSION, check its module hash, and run it
#   depcheck     fail-closed licence policy on go.mod/go.sum changes vs DEPCHECK_BASE..DEPCHECK_HEAD;
#                the checker and tooling/deps-policy.txt are taken from DEPCHECK_BASE (not the head),
#                then the same pinned govulncheck as the vuln step (no new tool)
#   dco          check DCO sign-off for commits DCO_BASE..DCO_HEAD (env)
#   java-assert  assert the JDK build and the JVM hardening flag
#   dpm-cli      install dpm from its pinned release (sha256-checked) and assert its version
#   sdk-precheck resolve every pinned SDK tag in the registry and fail on any digest mismatch
#   sdk-install  dpm install SDK_VERSION with the verified CLI, then re-assert the CLI version
#   sdk-postcheck (after sdk-install + a fresh sdk-precheck) re-hash dpm's oci-layout blobs,
#                require each pinned linux/amd64 manifest as a blob, assert the active SDK
#   daml-build   build daml/m0-smoke (template + Daml Script) with the verified dpm and pinned SDK
#   sandbox-smoke start `dpm sandbox` on loopback, wait (bounded), check TCP, UDP and raw
#                sockets are loopback (retry a flaky sample once; never allowlist port 53),
#                run the smoke script (create + per-party reads), stop it, check ports freed
#   sandbox-s4   CI-only S4 experiment: two sandboxes with disjoint explicit ports, loopback
#                TCP/UDP/raw check, process-group teardown, leftover-process and port-release assertions
#   sandbox-s4-selftest  no-SDK stand-in for S4 teardown (two loopback listeners + process groups)
#                        plus a regression for unverified-pgid (pid-only, bounded) cleanup
#                        and a UDP/raw loopback check (retry-once, no port-53 allowlist)
#   e5-hook      after sandbox-smoke and sandbox-s4: reuse the already-pinned Go
#                tarball (go-install, no new pin) and run TestLiveSandboxRunner
#                against one sandbox with the pinned dpm and the M0 smoke DAR
#   corpus-test  #89: dpm build and dpm test in every corpus/<case>/ package (all five
#                required), with the pinned dpm and SDK. Fails on any build or test failure.
#   corpus-golden  Criterion M1-E1/E2: for each of the five corpus cases run
#                cdx test --golden twice (fresh sandbox each), fail on any non-zero exit,
#                on a golden mismatch, or when the two normalized reports differ; then
#                orphan-check
#   orphan-check  fail if a dpm, canton or java process (or its listener) exists that
#                was not there at the start of the same ci.sh invocation
#   corpus-selftest  no-sandbox tests of corpus-golden and the orphan check
#   scenario1-golden-twice  Criterion M1-E2: run C-01 twice (two fresh
#                sandboxes), write a normalized report each time, and cmp the
#                two files. Fails if either run fails or the files differ.
#                If cdx test is not a command, C-01 or its golden is missing,
#                or cdx test --help does not list --report, prints SKIP and
#                exits 2 (never a pass). DPM_AUTO_INSTALL=false. Not #89
#                corpus-test. Override paths with CDX_E2_SCENARIO,
#                CDX_E2_GOLDEN, CDX_BIN, CDX_E2_WORKDIR (env only).
#   scenario1-golden-twice-ready  exit 0 if the twice-run target can run
#                for real; otherwise print the reason and exit 1
#   scenario1-golden-twice-selftest  no-sandbox tests of the skip path
#                (exit 2), cmp of identical fixtures (pass), and cmp of
#                mutated fixtures (fail)
#   reap-selftest  no-sandbox test of the reap check (#294): planted unreaped child and planted
#                leftover zombie must be detected; also asserts quickstart-verify.yml keeps
#                its container option --init. corpus-golden and scenario1-golden-twice run every
#                cdx test through reap_run, which fails on a defunct child of cdx.
#   scaffold-check  M3 S2 (sdk job only): in one fresh mktemp -d directory (removed on exit), run
#                cdx new for every template (basic, multi-party), then dpm build, dpm test (at
#                least one passed test) and cdx test on each generated project, with the pinned
#                dpm, DPM_AUTO_INSTALL=false and the inherited JAVA_TOOL_OPTIONS (the Java4Shell
#                flag is required). A planted twin (a generated basic scenario with one false
#                authorizer assertion) must make cdx test exit exactly 1.
#   scaffold-selftest  no-dpm, no-java test of scaffold-check: bash -n, shellcheck on the block when
#                installed, the ci.yml wiring, and a stub-dpm run of the harness with planted
#                failures (a twin that exits 0 or 4, a failing build, no passed test, a failing
#                cdx test, a missing J4S flag, a leftover temporary directory)
#   prepare-spike  M3 S0 (sdk job only): one auth-off dpm sandbox on ports 18901-18906, then
#                tooling/spike/prepare_spike.py over the JSON Ledger API only: prepare for local
#                single actAs, multi actAs, two interpretation failures, hashing V2/V3/V4/default.
#                Never calls execute or submit, asserts the ledger end is unchanged after every
#                prepare, reads no token, prints captured responses as bounded base64 blocks.
#   prepare-spike-selftest  no-dpm fake-sandbox test of the spike script (ledger-end and
#                no-execute twins must fail closed), bash -n, and the ci.yml wiring
#   proto-gen    M3 S5 (#68/#69): regenerate internal/prepared/pb with the pinned buf and a locally built
#                protoc-gen-go inside a digest-pinned ubuntu:24.04 container with --network none (probe
#                proven, control twin), then diff -r against the checked-in tree; see the proto-gen block
#   proto-gen-selftest  no-docker, no-network failing twins for proto-gen (static gate, drift, header,
#                probe verdicts, docker args, buf bad hash, ci.yml wiring)
#   dry-run-check  M3 S9 (sdk job only): for the basic and multi-party templates, cdx new, dpm build, then
#                cdx dry-run SCENARIO --step ID twice on fresh sandboxes (--expect-success --format json): each
#                document must be cdx-dry-run/v0, interpretable, with the exact required authorizers and
#                ledgerEnd.before == ledgerEnd.after; the two normalized views must be equal. One ad-hoc
#                exercise of a non-suffixed V1 contract id must be rejected with COMMAND_PREPROCESSING_FAILED
#                (HTTP 400, ledger end unchanged). Then orphan-check, and a failing twin: planted ledger-end,
#                outcome, party-id and authorizer faults must each be rejected. DPM_AUTO_INSTALL=false and the
#                inherited J4S JAVA_TOOL_OPTIONS (required), no network of its own, no token.
#   dry-run-selftest  no-dpm, no-java test of dry-run-check: bash -n, shellcheck on the block when installed,
#                the ci.yml wiring, the assertion program on hand-written documents, and a stub-dpm, stub
#                "cdx dry-run" run of the harness with planted failures (ledger end moved, second run differs,
#                exit 3, wrong authorizer, schema, party id leak, empty tree, wrong rejection code, wrong
#                outcome, failing build, missing J4S flag, and an assertion program that cannot fail)
#   example-check  M3 S11-ci (sdk job only): the examples/vault-starter-privacy example, run live on a temporary
#                copy: dpm build, dpm test (at least one passed test), cdx test of the main scenario (exit 0, every
#                assertion pass, the twelve listed ids present, among them invariants[0].never and invariants[1].never),
#                of the divulged nested-node scenario (exit 0, four ids pass, derived witness / observed present), the
#                mutation twin made by mutate.sh (exit EXACTLY 1, the one failing assertion is invariants[1].never with
#                OBSERVED-PRESENT; exit 2 is a build error and does not count) and the divulgence twin (exit exactly 1,
#                invariants[0].never). Then orphan-check, and a failing twin of the assertion program: planted report
#                faults must each be refused. DPM_AUTO_INSTALL=false and the inherited J4S JAVA_TOOL_OPTIONS (required),
#                no network of its own, no token.
#   example-selftest  no-dpm, no-java test of example-check: bash -n, shellcheck on the block when installed, the
#                ci.yml wiring, the assertion program on hand-written reports, and a stub-dpm, stub "cdx test" run of
#                the harness on the real example files with planted failures (failing build, no passed test, main exit
#                1 or 6, missing id, no witness evidence, mutant exit 0 or 2, wrong or extra failing id, wrong reason,
#                twin exit 0, missing J4S flag, and an assertion program that cannot fail)
#   mcp-check    M4 S8: build cdx offline, then run the MCP security suites: the S7
#                process-level suite and canaries, the S10 process and kernel confinement
#                tests, the S9 documentation reference test (cmd/cdx), guards G1 to G5
#                (internal/mcpserver) and internal/confine. Every skipped test is printed
#                as SKIPPED and counted; the result is PASS only with 0 skipped, otherwise
#                SKIPPED (exit 0, not a pass). Any failure exits 1. Offline, no sandbox.
#   mcp-check-selftest  M4 S8: proves mcp-check can fail: a planted marker file (a canary
#                ran), a planted stray stdout byte and a planted write each turn mcp-check
#                red; with namespaces unavailable it prints SKIPPED, never PASS.
#   release-dry-run  M5 S6 (ADR 0011 M5-X8..X10): static check on tooling/release-dry-run.sh
#                (bash -n, shellcheck when installed, no network/tag/upload commands), then
#                offline reproducible double-build of linux/amd64, linux/arm64 and darwin/arm64 archives
#                into temp directories outside the repo, checking SHA256SUMS, archive content
#                allowlist, cdx version, go version -m, third-party licenses, and byte-identical
#                reproducibility.
#   release-dry-run-selftest  M5 S6 (ADR 0011 M5-X8..X10): runs release-dry-run and planted
#                failing twins proving every check fails closed (extra unlisted archive file,
#                version mismatch, SHA256SUMS tamper, in-repo --out-dir, timestamp drift across
#                builds, missing third-party license file, and static check rejection of planted
#                curl and git tag lines). M6-S7 adds the pinned cyclonedx-gomod
#                install (tarball sha256 before extraction, binary sha256 after)
#                before the offline dry-run, the SBOM flags guard, and planted
#                SBOM twins (extra/missing component, timestamp, serialNumber,
#                absent SBOM, SBOM drift, bad binary hash, bad tarball hash,
#                forbidden flags, missing -short-purls).
#   all-go       go-assert fmt vet test build scenario1-golden-twice-selftest
#                corpus-selftest matrix-selftest reap-selftest scaffold-selftest
#                prepare-spike-selftest proto-gen-selftest dry-run-selftest example-selftest
#                mcp-check mcp-check-selftest kill-guard-selftest quickstart-signal-selftest
#                release-dry-run-selftest lint vuln
#
# Values from versions.env and the environment are treated as data: no eval, always quoted.
set -euo pipefail
IFS=$'\n\t'
# mcp_selftest_scope is a plain shell variable used only between
# step_mcp_check_selftest and the step_mcp_check calls it makes in subshells.
# It is never exported, and any value inherited from the environment is dropped
# here, so no caller can narrow a normal "./ci.sh mcp-check" from outside.
unset mcp_selftest_scope 2>/dev/null || true

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"
TOOLS_DIR="${CDX_TOOLS_DIR:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cdx-tools}"
mkdir -p "$TOOLS_DIR/bin"

die() { printf 'ci.sh: %s\n' "$*" >&2; exit 1; }
log() { printf '==> %s\n' "$*" >&2; }

# Java4Shell (CVE-2026-114938): disable Base64 intrinsics before any
# dpm or JVM is launched. Append to an existing JAVA_TOOL_OPTIONS
# rather than overwriting it (same approach as mandate-canton's
# tooling/java4shell.sh).
_cdx_j4s='-XX:-UseBASE64Intrinsics'
case " ${JAVA_TOOL_OPTIONS-} " in
  *" ${_cdx_j4s} "*) ;;
  *)
    if [[ -n "${JAVA_TOOL_OPTIONS:-}" ]]; then
      export JAVA_TOOL_OPTIONS="${JAVA_TOOL_OPTIONS} ${_cdx_j4s}"
    else
      export JAVA_TOOL_OPTIONS="${_cdx_j4s}"
    fi
    ;;
esac
unset _cdx_j4s

# Load tooling/versions.env as plain KEY=VALUE data (never sourced).
declare -A PIN=()
while IFS= read -r line || [[ -n "$line" ]]; do
  [[ -z "$line" || "$line" == \#* ]] && continue
  [[ "$line" =~ ^([A-Z0-9_]+)=([^[:space:]]*)$ ]] || die "bad line in versions.env: $line"
  PIN["${BASH_REMATCH[1]}"]="${BASH_REMATCH[2]}"
done < tooling/versions.env
pin() { [[ -n "${PIN[$1]:-}" ]] || die "missing $1 in versions.env"; printf '%s' "${PIN[$1]}"; }

# Download $1 to $2 and check it against the hard-coded sha256 $3.
fetch_verified() {
  local url="$1" out="$2" sha="$3"
  [[ "$sha" =~ ^[0-9a-f]{64}$ ]] || die "bad sha256 for $url"
  curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL --retry 3 -o "$out" "$url"
  printf '%s  %s\n' "$sha" "$out" | sha256sum -c - >&2
}

# Host CPU architecture, as Go names it: "amd64" on x86-64 hosts and "arm64" on
# AArch64 hosts. ci.sh selects the pinned toolchain download for this architecture
# (tooling/versions.env keys *_LINUX_AMD64_* or *_LINUX_ARM64_*). Any other machine
# fails closed, because no pin exists for it. On x86-64 every selected key, file
# name and check is exactly the amd64 one used before arm64 support was added.
host_linux_arch() {
  local m; m="$(uname -m)"
  case "$m" in
    x86_64|amd64) printf 'amd64' ;;
    aarch64|arm64) printf 'arm64' ;;
    *) die "unsupported host architecture: $m (ci.sh supports x86-64 and AArch64 Linux)" ;;
  esac
}

# Fetch the pinned Go tarball from go.dev, sha256-check it, unpack to $RUNNER_TEMP/go
# and put its bin on $GITHUB_PATH for later steps (no setup-go, no toolcache).
step_go_install() {
  local base="${RUNNER_TEMP:-$TOOLS_DIR}" tgz arch key
  arch="$(host_linux_arch)"
  key="GO_LINUX_${arch^^}"
  [[ "$(pin "${key}_URL")" == https://go.dev/dl/* ]] || die "${key}_URL must be on https://go.dev/dl/"
  tgz="$TOOLS_DIR/go.linux-${arch}.tar.gz"
  fetch_verified "$(pin "${key}_URL")" "$tgz" "$(pin "${key}_SHA256")"
  rm -rf "${base}/go"
  tar -xzf "$tgz" -C "$base"
  [[ -x "${base}/go/bin/go" ]] || die "go binary not found after extract"
  if [[ -n "${GITHUB_PATH:-}" ]]; then
    printf '%s\n' "${base}/go/bin" >> "$GITHUB_PATH"
  fi
  PATH="${base}/go/bin:${PATH}" step_go_assert
}

step_go_assert() {
  local want; want="go$(pin GO_VERSION)"
  [[ "${GOTOOLCHAIN:-}" == "local" ]] || die "GOTOOLCHAIN must be 'local' (got '${GOTOOLCHAIN:-}')"
  local got; got="$(go env GOVERSION)"
  [[ "$got" == "$want" ]] || die "Go toolchain is $got, want $want"
  log "Go toolchain $got (GOTOOLCHAIN=local)"
}

# Prior-art X3: Canton 3.7 removed the JSON tree endpoints and
# deprecated GET /v2/state/active-contracts-page (while POST
# /v2/state/active-contracts-page remains supported). Fail if any of
# those paths reappear. Only ci.sh itself and ADR 0007 (which list
# them as forbidden) are excluded (L-11). git grep exit > 1 (for
# example, running outside a git tree) is a failure; it is not
# swallowed.
step_legacy_json_guard() {
  local patterns=(
    '/v2/updates/trees'
    '/v2/updates/flats'
    'transaction-tree-by-id'
    'transaction-tree-by-offset'
    'transaction-by-id'
    'transaction-by-offset'
    'submit-and-wait-for-transaction-tree'
    'GET /v2/package-vetting'
    'GET /v2/state/active-contracts-page'
  )
  local args=() p hits rc
  for p in "${patterns[@]}"; do
    args+=(-e "$p")
  done
  set +e
  hits="$(git grep -n -I -F --untracked "${args[@]}" -- . ':!ci.sh' ':!docs/internal/adr/0007-sandbox-backend.md' 2>&1)"
  rc=$?
  set -e
  if [[ "$rc" -gt 1 ]]; then
    printf '%s\n' "$hits" >&2
    die "legacy JSON guard: git grep failed (exit ${rc}); must run inside the git work tree"
  fi
  if [[ "$rc" -eq 0 ]]; then
    printf '%s\n' "$hits" >&2
    die "legacy JSON API path found (prior-art X3)"
  fi
}

# L-11: plant a forbidden path under docs/ (not ADR 0007), prove the
# guard catches it, and prove the guard fails outside a git tree.
# Always removes the planted file.
step_legacy_json_guard_selftest() {
  local plant="$ROOT/docs/legacy-json-guard-selftest.tmp" tmp rc prev_exit
  # Drop a leftover plant from an interrupted run, and again on EXIT
  # if this selftest dies mid-way. Save and restore any earlier EXIT
  # trap so this does not replace later (or earlier) handlers.
  rm -f "$plant"
  prev_exit="$(trap -p EXIT || true)"
  trap 'rm -f "$ROOT/docs/legacy-json-guard-selftest.tmp"' EXIT
  log "legacy JSON guard selftest: planting a path under docs/"
  printf '%s\n' '/v2/updates/trees' > "$plant"
  set +e
  ( step_legacy_json_guard )
  rc=$?
  set -e
  rm -f "$plant"
  if [[ "$rc" -eq 0 ]]; then
    die "legacy JSON guard missed a planted path under docs/"
  fi
  printf '%s\n' 'GET /v2/state/active-contracts-page' > "$plant"
  set +e
  ( step_legacy_json_guard )
  rc=$?
  set -e
  rm -f "$plant"
  if [[ "$rc" -eq 0 ]]; then
    die "legacy JSON guard missed deprecated GET paged-ACS path under docs/"
  fi
  printf '%s\n' 'POST /v2/state/active-contracts-page' > "$plant"
  set +e
  ( step_legacy_json_guard )
  rc=$?
  set -e
  rm -f "$plant"
  if [[ "$rc" -ne 0 ]]; then
    die "legacy JSON guard blocked supported POST paged-ACS path under docs/"
  fi
  tmp="$(mktemp -d)"
  set +e
  ( cd "$tmp" && step_legacy_json_guard )
  rc=$?
  set -e
  rmdir "$tmp"
  if [[ "$rc" -eq 0 ]]; then
    die "legacy JSON guard passed outside a git tree"
  fi
  rm -f "$plant"
  if [[ -n "$prev_exit" ]]; then
    eval "$prev_exit"
  else
    trap - EXIT
  fi
  log "legacy JSON guard selftest PASS"
}

step_fmt() {
  local out; out="$(gofmt -l .)"
  [[ -z "$out" ]] || die "gofmt needed on: $out"
}
step_vet()   { go vet ./...; }
step_test()  {
  step_legacy_json_guard
  step_legacy_json_guard_selftest
  go test -race -count=1 ./...
  python3 -I -B tooling/sandbox-log-filter_test.py
  python3 -I -B tooling/depcheck_test.py
  python3 -I -B tooling/ci_triage_test.py
  python3 -I -B tooling/vuln_staleness_test.py
  python3 -I -B tooling/ci_handoff_test.py
  python3 -I -B tooling/cred_preflight_test.py
  step_sandbox_s4_selftest
}
step_build() {
  go build -trimpath -o "$TOOLS_DIR/cdx" ./cmd/cdx
  "$TOOLS_DIR/cdx" version
  "$TOOLS_DIR/cdx" version --format json >/dev/null
}

step_lint() {
  local v; v="$(pin GOLANGCI_LINT_VERSION)"
  local arch key; arch="$(host_linux_arch)"; key="GOLANGCI_LINT_LINUX_${arch^^}"
  local tgz="$TOOLS_DIR/golangci-lint.tar.gz"
  fetch_verified "$(pin "${key}_URL")" "$tgz" "$(pin "${key}_SHA256")"
  tar -xzf "$tgz" -C "$TOOLS_DIR" "golangci-lint-${v}-linux-${arch}/golangci-lint"
  install -m 0755 "$TOOLS_DIR/golangci-lint-${v}-linux-${arch}/golangci-lint" "$TOOLS_DIR/bin/golangci-lint"
  "$TOOLS_DIR/bin/golangci-lint" version | grep -F "version ${v} " >/dev/null || die "golangci-lint is not ${v}"
  "$TOOLS_DIR/bin/golangci-lint" run ./...
}

step_vuln() {
  local v h1; v="$(pin GOVULNCHECK_VERSION)"; h1="$(pin GOVULNCHECK_MODULE_H1)"
  GOBIN="$TOOLS_DIR/bin" go install "golang.org/x/vuln/cmd/govulncheck@${v}"
  # The module line must carry the exact checksum-DB hash recorded in versions.env.
  go version -m "$TOOLS_DIR/bin/govulncheck" \
    | awk -v v="$v" -v h="$h1" '$1=="mod" && $2=="golang.org/x/vuln" && $3==v && $4==h {ok=1} END {exit !ok}' \
    || die "govulncheck module hash does not match ${v} ${h1}"
  "$TOOLS_DIR/bin/govulncheck" ./...
}

# Fail-closed local replacement for the GitHub dependency-review API (unavailable
# on a private repository without paid Code Security). Compares go.mod/go.sum at
# DEPCHECK_BASE and DEPCHECK_HEAD against the base copy of tooling/deps-policy.txt,
# then reuses step_vuln (same pin, same install path, same hash check). The
# checker program itself is also extracted from DEPCHECK_BASE, so a PR cannot
# rewrite the tool that judges it. No new tool.
step_depcheck() {
  local base="${DEPCHECK_BASE:-}" head="${DEPCHECK_HEAD:-}"
  [[ "$base" =~ ^[0-9a-f]{40}$ ]] || die "DEPCHECK_BASE must be a full commit SHA"
  [[ "$head" =~ ^[0-9a-f]{40}$ ]] || die "DEPCHECK_HEAD must be a full commit SHA"
  git cat-file -e "${base}^{commit}" || die "DEPCHECK_BASE ${base} is not in this repository (need fetch-depth: 0, or the SHA is wrong)"
  git cat-file -e "${head}^{commit}" || die "DEPCHECK_HEAD ${head} is not in this repository (need fetch-depth: 0, or the SHA is wrong)"
  git cat-file -e "${base}:tooling/depcheck.py" || die "DEPCHECK_BASE ${base} has no tooling/depcheck.py (the checker is always taken from the PR base, not the head)"
  (
    set -euo pipefail
    tmp="$(mktemp -d "${TMPDIR:-/tmp}/cdx-depcheck.XXXXXX")"
    trap 'rm -rf "$tmp"' EXIT
    git show "${base}:tooling/depcheck.py" > "$tmp/depcheck.py"
    python3 -I -B "$tmp/depcheck.py" \
      --root "$ROOT" \
      --base "$base" \
      --head "$head"
  ) || die "depcheck policy check failed"
  step_vuln
}

# DCO: every commit in the range has a Signed-off-by trailer for its author's email,
# and no Co-authored-by trailers at all (stricter than "no agent trailers").
step_dco() {
  local head="${DCO_HEAD:-}" base="${DCO_BASE:-}" range
  [[ "$head" =~ ^[0-9a-f]{40}$ ]] || die "DCO_HEAD must be a full commit SHA"
  git cat-file -e "${head}^{commit}" || die "DCO_HEAD not found"
  if [[ -z "$base" || "$base" =~ ^0{40}$ ]]; then
    range="$head"                      # new branch / first push: check full history
  else
    [[ "$base" =~ ^[0-9a-f]{40}$ ]] || die "DCO_BASE must be a full commit SHA"
    git cat-file -e "${base}^{commit}" || die "DCO_BASE not found (need fetch-depth: 0)"
    range="${base}..${head}"
  fi
  local commits; commits="$(git rev-list "$range")" || die "cannot list commits in range"
  local fail=0 n=0 c ae sob coauth line ok
  for c in $commits; do
    n=$((n + 1))
    ae="$(git log -1 --format='%ae' "$c")"
    sob="$(git log -1 --format='%(trailers:key=Signed-off-by,valueonly,unfold)' "$c")"
    coauth="$(git log -1 --format='%(trailers:key=Co-authored-by,valueonly,unfold)' "$c")"
    ok=0
    while IFS= read -r line; do
      [[ "$line" == *"<${ae}>" ]] && ok=1
    done <<< "$sob"
    if [[ "$ok" -ne 1 ]]; then
      printf 'DCO: %s has no Signed-off-by for its author email\n' "$c" >&2; fail=1
    fi
    if [[ -n "${coauth//[[:space:]]/}" ]]; then
      printf 'DCO: %s has a Co-authored-by trailer (not allowed)\n' "$c" >&2; fail=1
    fi
  done
  [[ "$fail" -eq 0 ]] || die "DCO check failed"
  log "DCO ok for ${n} commit(s)"
}

step_java_assert() {
  local want; want="$(pin JAVA_VERSION)"
  local out; out="$(java -version 2>&1)"
  printf '%s\n' "$out" >&2
  grep -F -- "${want}" <<< "$out" >/dev/null || die "JDK is not ${want}"
  # Proof the hardening flag reached the JVM: the launcher echoes JAVA_TOOL_OPTIONS ...
  grep -F -- "Picked up JAVA_TOOL_OPTIONS: -XX:-UseBASE64Intrinsics" <<< "$out" >/dev/null \
    || die "JAVA_TOOL_OPTIONS with -XX:-UseBASE64Intrinsics was not picked up"
  # ... and the effective flag value is false.
  java -XX:+PrintFlagsFinal -version 2>/dev/null \
    | awk '$2=="UseBASE64Intrinsics" {v=$4} END {exit !(v=="false")}' \
    || die "UseBASE64Intrinsics is not false in the running JVM"
  log "JDK ${want}; UseBASE64Intrinsics=false"
}

dpm_bin() { printf '%s' "$TOOLS_DIR/dpm-$(pin DPM_VERSION)/dpm"; }

assert_dpm_cli() {
  local failfn="${1:-die}"
  local want; want="$(pin DPM_VERSION)"
  case " ${JAVA_TOOL_OPTIONS-} " in
    *" -XX:-UseBASE64Intrinsics "*) ;;
    *) "$failfn" "JAVA_TOOL_OPTIONS is missing -XX:-UseBASE64Intrinsics" ;;
  esac
  # `dpm --version` prints YAML (version / build / buildDate); compare the version line only.
  # Capture first so a failing pipe under pipefail goes through failfn
  # ("S4 FAIL:" when called as assert_dpm_cli s4_fail) rather than a bare set -e exit.
  local got ver_out="" ver_rc=0
  ver_out="$("$(dpm_bin)" --version 2>&1)" || ver_rc=$?
  if [[ "$ver_rc" -ne 0 ]]; then
    "$failfn" "dpm --version failed (exit ${ver_rc})"
  fi
  got="$(awk '$1=="version:" && !n++ {gsub(/"/, "", $2); print $2}' <<< "$ver_out")"
  [[ "$got" == "$want" ]] || "$failfn" "dpm CLI reports '${got}', want '${want}'"
  # The SDK bundle may link an older assistant into DPM_HOME/bin; it must not be on PATH.
  if command -v dpm >/dev/null 2>&1 && [[ "$(command -v dpm)" != "$(dpm_bin)" ]]; then
    "$failfn" "another dpm is on PATH: $(command -v dpm)"
  fi
  log "dpm CLI ${got} at $(dpm_bin)"
}

step_dpm_cli() {
  local dir; dir="$(dirname "$(dpm_bin)")"
  mkdir -p "$dir"
  local tgz="$TOOLS_DIR/dpm.tar.gz"
  local dpm_arch dpm_key; dpm_arch="$(host_linux_arch)"; dpm_key="DPM_LINUX_${dpm_arch^^}"
  fetch_verified "$(pin "${dpm_key}_URL")" "$tgz" "$(pin "${dpm_key}_SHA256")"
  tar -xzf "$tgz" -C "$dir"
  [[ -x "$(dpm_bin)" ]] || die "dpm binary not found in release tarball"
  assert_dpm_cli
}

check_registry_env() {
  # Only an unset (or empty) DPM_REGISTRY gets the pinned registry; any other
  # value must still equal the pin, so this cannot point dpm elsewhere.
  if [[ -z "${DPM_REGISTRY:-}" ]]; then
    DPM_REGISTRY="$(pin SDK_OCI_REGISTRY)"
    export DPM_REGISTRY
    log "DPM_REGISTRY was unset; using the pinned $(pin SDK_OCI_REGISTRY)"
  fi
  [[ "${DPM_REGISTRY:-}" == "$(pin SDK_OCI_REGISTRY)" ]] || die "DPM_REGISTRY must be $(pin SDK_OCI_REGISTRY)"
  [[ -z "${DPM_INSECURE_REGISTRY:-}" ]] || die "DPM_INSECURE_REGISTRY must not be set"
}

# Read pinned "<repo>:<tag> <digest>" lines.
read_digests() { grep -Ev '^[[:space:]]*(#|$)' tooling/daml-sdk.digests; }
# Verified manifest bodies from the latest sdk-precheck, one file per pinned ref.
MANIFEST_DIR="$TOOLS_DIR/sdk-manifests"
manifest_file() { printf '%s.json' "${1//[\/:]/_}"; }

step_sdk_precheck() {
  check_registry_env
  local reg host prefix; reg="$(pin SDK_OCI_REGISTRY)"; host="${reg%%/*}"; prefix="${reg#*/}"
  local accept='application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json'
  local fail=0 ref want repo tag url body hdrs token got realm service scope code authf
  rm -rf "$MANIFEST_DIR"; mkdir -p "$MANIFEST_DIR"
  body="$(mktemp)"; hdrs="$(mktemp)"; authf="$(mktemp)"; chmod 600 "$authf"
  while IFS=' ' read -r ref want; do
    [[ "$want" =~ ^sha256:[0-9a-f]{64}$ ]] || die "bad digest line for $ref"
    repo="${ref%:*}"; tag="${ref##*:}"
    url="https://${host}/v2/${prefix}/${repo}/manifests/${tag}"
    token=""
    # Anonymous pull: on 401, take a token from the registry's own challenge.
    code="$(curl --proto '=https' --proto-redir '=https' --tlsv1.2 -sS -o /dev/null -D "$hdrs" -w '%{http_code}' -H "Accept: ${accept}" "$url")"
    if [[ "$code" == "401" ]]; then
      realm="$(grep -i '^www-authenticate:' "$hdrs" | sed -n 's/.*realm="\([^"]*\)".*/\1/p')"; realm="${realm%%$'\n'*}"
      service="$(grep -i '^www-authenticate:' "$hdrs" | sed -n 's/.*service="\([^"]*\)".*/\1/p')"; service="${service%%$'\n'*}"
      scope="repository:${prefix}/${repo}:pull"
      [[ "$realm" == https://* ]] || die "no anonymous auth challenge for ${ref}"
      token="$(curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsS -G "$realm" --data-urlencode "service=${service}" --data-urlencode "scope=${scope}" \
        | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d.get("token") or d.get("access_token") or "")')"
      [[ -n "$token" ]] || die "anonymous token request failed for ${ref}"
    elif [[ "$code" != "200" ]]; then
      die "registry returned HTTP ${code} for ${ref}"
    fi
    if [[ -n "$token" ]]; then
      # Anonymous, short-lived pull token; passed via a header file, never on argv.
      printf 'Authorization: Bearer %s\n' "$token" > "$authf"
      curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsS -o "$body" -H "Accept: ${accept}" -H "@${authf}" "$url"
    else
      curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsS -o "$body" -H "Accept: ${accept}" "$url"
    fi
    # Content-addressed: hash the manifest bytes ourselves rather than trusting a header.
    got="sha256:$(sha256sum "$body" | cut -d' ' -f1)"
    if [[ "$got" == "$want" ]]; then
      printf 'OK   %s %s\n' "$ref" "$got" >&2
      cp "$body" "$MANIFEST_DIR/$(manifest_file "$ref")"
    else
      printf 'FAIL %s pinned %s registry %s\n' "$ref" "$want" "$got" >&2; fail=1
    fi
  done < <(read_digests)
  rm -f "$body" "$hdrs" "$authf"
  [[ "$fail" -eq 0 ]] || die "SDK digest mismatch: stop and report before any install"
}

step_sdk_install() {
  check_registry_env
  assert_dpm_cli
  "$(dpm_bin)" install "$(pin SDK_VERSION)"
  assert_dpm_cli
}

# Run after sdk-install AND a fresh sdk-precheck (which closes the tag re-resolve race
# and refreshes $MANIFEST_DIR). dpm 1.1.3 leaves cache/index.json empty for SDK
# components, so the proof is content-addressed blobs instead.
step_sdk_postcheck() {
  local home="${DPM_HOME:-$HOME/.dpm}" blobs ref want n=0 bad=0 f name
  # Host architecture for the manifest lookup below. On x86-64 it is "amd64",
  # which selects the same linux/amd64 manifest as before.
  local sdk_host_arch; sdk_host_arch="$(host_linux_arch)"
  blobs="${home}/cache/oci-layout/blobs/sha256"
  [[ -d "$blobs" ]] || die "dpm oci-layout blob store not found at ${blobs}"
  # (1) Every blob must hash to its own filename.
  while IFS= read -r -d '' f; do
    name="$(basename "$f")"
    n=$((n + 1))
    if [[ ! "$name" =~ ^[0-9a-f]{64}$ || "$(sha256sum "$f" | cut -d' ' -f1)" != "$name" ]]; then
      printf 'FAIL blob %s does not hash to its name\n' "$name" >&2; bad=1
    fi
  done < <(find "$blobs" -mindepth 1 -maxdepth 1 -print0)
  [[ "$n" -gt 0 ]] || die "no blobs under ${blobs}"
  [[ "$bad" -eq 0 ]] || die "oci-layout blob hash mismatch"
  log "${n} oci-layout blob(s) hash to their names"
  # (2) Each pinned ref's linux/amd64 manifest (or the pinned manifest itself, if it
  #     is not a multi-platform index) must be present as a blob.
  while IFS=' ' read -r ref want; do
    f="$MANIFEST_DIR/$(manifest_file "$ref")"
    [[ -f "$f" ]] || die "no verified manifest for ${ref}: run sdk-precheck after sdk-install"
    python3 - "$f" "$want" "$blobs" "$ref" "$sdk_host_arch" <<'PY' || bad=1
import json, os, sys
path, pinned, blobs, ref = sys.argv[1:5]
doc = json.load(open(path))
entries = doc.get("manifests")
if entries is None:
    target = pinned                      # single-platform manifest: the pin itself
else:
    # argv[5] is the host architecture (linux/<arch>); absent means amd64, the
    # historical behaviour. On linux/arm64 the arm64 manifest is required.
    want_arch = sys.argv[5] if len(sys.argv) > 5 else "amd64"
    amd = [m for m in entries
           if (m.get("platform") or {}).get("os") == "linux"
           and (m.get("platform") or {}).get("architecture") == want_arch]
    if len(amd) == 1:
        target = amd[0]["digest"]
    elif len(entries) == 1:
        target = entries[0]["digest"]    # platform-independent component
    else:
        print("FAIL %s: no unique linux/%s manifest in index" % (ref, want_arch), file=sys.stderr)
        sys.exit(1)
hexd = target.split(":", 1)[1] if target.startswith("sha256:") else ""
if len(hexd) != 64 or not os.path.isfile(os.path.join(blobs, hexd)):
    print("FAIL %s: manifest %s not in oci-layout" % (ref, target), file=sys.stderr)
    sys.exit(1)
print("OK   %s -> %s present" % (ref, target), file=sys.stderr)
PY
  done < <(read_digests)
  [[ "$bad" -eq 0 ]] || die "pinned SDK manifests missing from dpm oci-layout"
  local active; active="$("$(dpm_bin)" version --active)"
  [[ "$active" == "$(pin SDK_VERSION)" ]] || die "active SDK is '${active}', want $(pin SDK_VERSION)"
  log "SDK $(pin SDK_VERSION) installed from pinned digests"
}

# ---- M0 sandbox smoke test (daml/m0-smoke) --------------------------------
SMOKE_DIR="daml/m0-smoke"
SMOKE_DAR="${SMOKE_DIR}/test/.daml/dist/m0-smoke-test-0.0.1.dar"
SANDBOX_READY_TIMEOUT=240                               # seconds (constant, not env; start budget, unchanged)
# Stop budget matches the Go backend (prior-art X1): 4 s SIGINT grace
# (this variable; keep it configurable) + 2 s S4_WAIT_BOUND + 1 s
# leftover settle, inside the 10 s cap. See DefaultStopTimeout in
# internal/backend/sandbox/sandbox_linux.go (4+2+1+1+1 = 9 s).
SANDBOX_STOP_TIMEOUT=4                                  # seconds
SANDBOX_PORTS=(6864 6865 6866 6867 6868 6869)           # sandbox defaults (+ JSON API)

# Refs: CI-RUNNER-KILLS. ci.sh process-group signals ("kill -- -<pgid>") are only safe for a
# process group whose leader ci.sh started itself with setsid and verified (pgid == pid).
# "kill -- -1" signals every process the caller may signal, "kill -- -0" signals the caller's
# own process group, and signalling ci.sh's own process group kills ci.sh and the step or job
# around it. Every group signal therefore goes through kill_group, which refuses (and logs) a
# pgid that is empty, not a decimal number, <= 1, ci.sh's own process group, or not a verified
# setsid leader this ci.sh started. CI_OWN_PGID is read once, here, before any child is started.
CI_OWN_PGID="$(ps -o pgid= -p "$$" 2>/dev/null | tr -d '[:space:]' || true)"
# Newline-separated "<pid> <starttime>" of the verified setsid leaders this ci.sh started.
# starttime (field 22 of /proc/<pid>/stat, clock ticks since boot) pins the pid, so a later
# process that reuses the pid is not mistaken for the leader we started.
CI_SPAWNED_LEADERS=""

# proc_starttime PID: print the start time of PID, or nothing if it cannot be read.
proc_starttime() {
  local st
  st="$(cat "/proc/${1}/stat" 2>/dev/null || true)"
  [[ -n "$st" ]] || return 0
  st="${st##*) }"          # drop "pid (comm) "; comm may contain spaces or ')'
  # The remaining fields start at field 3 (state); starttime is field 22.
  local -a f
  IFS=' ' read -r -a f <<<"$st"   # ci.sh sets IFS to newline and tab, so split on spaces explicitly
  printf '%s' "${f[19]:-}"
}

# spawned_leader_register PID: bounded retry (as s4_assert_pgid does) until PID is a setsid
# group leader (pgid == pid), then remember it with its start time. Returns 0 when registered,
# 1 otherwise (PID gone, or never seen as a leader). Never signals anything.
spawned_leader_register() {
  local pid="${1:-}" pgid="" st i
  [[ "$pid" =~ ^[1-9][0-9]*$ ]] || return 1
  for ((i = 0; i < 20; i++)); do
    pgid="$(ps -o pgid= -p "$pid" 2>/dev/null | tr -d '[:space:]' || true)"
    if [[ -n "$pgid" && "$pgid" == "$pid" ]]; then
      spawned_leader_known "$pid" && return 0
      st="$(proc_starttime "$pid")"
      CI_SPAWNED_LEADERS+="${pid} ${st}"$'\n'
      return 0
    fi
    [[ -n "$pgid" ]] || return 1   # gone: nothing to register
    sleep 0.05
  done
  return 1
}

# spawned_leader_known PGID: true if PGID was registered and, while /proc still lists it, its
# start time is the one recorded.
spawned_leader_known() {
  local g="${1:-}" pid st now
  [[ -n "$g" && -n "$CI_SPAWNED_LEADERS" ]] || return 1
  while IFS=' ' read -r pid st; do   # entries are "<pid> <starttime>"; ci.sh IFS has no space
    [[ "$pid" == "$g" ]] || continue
    now="$(proc_starttime "$pid")"
    if [[ -z "$now" || -z "$st" || "$now" == "$st" ]]; then return 0; fi
  done <<<"$CI_SPAWNED_LEADERS"
  return 1
}

# kill_group_refusal PGID: print why process group PGID must not be signalled; return 0 if
# refused, 1 if PGID may be signalled.
kill_group_refusal() {
  local g="${1:-}" own now
  if [[ -z "$g" ]]; then printf 'it is empty'; return 0; fi
  if [[ ! "$g" =~ ^[0-9]+$ ]]; then printf 'it is not a decimal number'; return 0; fi
  if (( ${#g} > 10 )); then printf 'it is too long to be a pid'; return 0; fi
  # Defensive: <= 1 is not on any known failing path.
  if (( 10#$g <= 1 )); then printf 'it is <= 1 (kill -- -1 would signal every process, kill -- -0 this process group)'; return 0; fi
  own="${CI_OWN_PGID:-}"
  now="$(ps -o pgid= -p "$$" 2>/dev/null | tr -d '[:space:]' || true)"
  if ! { [[ "$own" =~ ^[0-9]+$ ]] || [[ "$now" =~ ^[0-9]+$ ]]; }; then
    printf 'the process group of ci.sh itself could not be read'; return 0
  fi
  if [[ "$own" =~ ^[0-9]+$ ]] && (( 10#$g == 10#$own )); then printf 'it is the process group of ci.sh itself'; return 0; fi
  if [[ "$now" =~ ^[0-9]+$ ]] && (( 10#$g == 10#$now )); then printf 'it is the process group of ci.sh itself'; return 0; fi
  if ! spawned_leader_known "$((10#$g))"; then printf 'it is not a verified setsid leader started by this ci.sh'; return 0; fi
  return 1
}

# kill_group SIGNAL PGID LABEL: send SIGNAL to process group PGID, unless kill_group_refusal
# refuses PGID. A refusal is logged and nothing is signalled. Always returns 0, like the
# "kill ... || true" calls it replaces.
kill_group() {
  local sig="$1" g="${2:-}" label="${3:-ci.sh}" why
  if why="$(kill_group_refusal "$g")"; then
    printf 'ci.sh: REFUSED to signal process group %q with SIG%s (%s): %s\n' "$g" "$sig" "$label" "$why" >&2
    return 0
  fi
  kill -"$sig" -- "-${g}" 2>/dev/null || true
  return 0
}

# Globals (not locals) so the EXIT trap can always see them.
SANDBOX_PGID=""
SANDBOX_LOG=""
# True if the pid exists and is not a zombie (an unreaped child still answers kill -0).
proc_alive() { local st; st="$(ps -o stat= -p "$1" 2>/dev/null || true)"; [[ -n "$st" && "$st" != Z* ]]; }

# group_live_members PGID: print "<pid> <name>" for every member of process
# group PGID that is still alive, one per line, and print nothing when the
# group is empty or holds only dead members. Always returns 0, so it is
# safe under set -euo pipefail even when pgrep finds nothing (pgrep exits 1).
#
# Why not plain "pgrep -g PGID"? pgrep lists zombies too. A zombie is a
# process that has exited but whose exit status has not been collected by
# its parent; ps shows it as "<defunct>" and its state starts with Z.
# When a killed child is orphaned it is re-parented to PID 1. A normal
# init (systemd, tini, docker --init) collects adopted zombies at once, so
# they vanish. A bare container without an init, such as the ubuntu:24.04
# job container of quickstart-verify, usually has a PID 1 that never
# collects adopted children, so the zombie stays in the process table and
# in its old process group for the rest of the job. Plain pgrep -g then
# reports a dead process as a surviving group member. That is what failed
# quickstart-verify run 48964654681: "15503 [python3] <defunct>" followed
# by "S4 FAIL: s4-int-kill-leftover: process group 15496 still has members
# after stop".
#
# Liveness uses the same rule as proc_alive (state must exist and not
# start with Z), and also treats the dead states X and x as not alive.
group_live_members() {
  local pid st
  for pid in $(pgrep -g "$1" 2>/dev/null || true); do
    st="$(ps -o stat= -p "$pid" 2>/dev/null | tr -d '[:space:]' || true)"
    [[ -n "$st" && "$st" != Z* && "$st" != X* && "$st" != x* ]] || continue
    printf '%s %s\n' "$pid" "$(ps -o comm= -p "$pid" 2>/dev/null | tr -d '\n' || true)"
  done
  return 0
}

# group_has_live_members PGID: true if group_live_members lists anyone.
group_has_live_members() { [[ -n "$(group_live_members "$1")" ]]; }

# SIGINT the whole sandbox process group, wait up to SANDBOX_STOP_TIMEOUT for the
# leader, SIGKILL the group if needed, reap the leader, then SIGKILL anything still
# left in the group. Always prints the log tail.
sandbox_stop() {
  [[ -n "$SANDBOX_PGID" ]] || return 0
  local g="$SANDBOX_PGID" i
  SANDBOX_PGID=""
  kill_group INT "$g" sandbox_stop
  for ((i = 0; i < SANDBOX_STOP_TIMEOUT; i++)); do
    proc_alive "$g" || break
    sleep 1
  done
  if proc_alive "$g"; then
    # Info only: smoke does not set S4_VERIFIED_INT_KILL or fail the job.
    printf 'sandbox did not stop in %ss; sending SIGKILL\n' "$SANDBOX_STOP_TIMEOUT" >&2
    kill_group KILL "$g" sandbox_stop
  fi
  wait "$g" 2>/dev/null || true   # reap the leader
  # Live members only: an unreaped zombie is not a leftover process.
  if group_has_live_members "$g"; then
    # Info only: same as the leader-timeout path above; not an S4 assert.
    printf 'sandbox processes left after stop; sending SIGKILL\n' >&2
    kill_group KILL "$g" sandbox_stop
    sleep 1
  fi
  if [[ -n "$SANDBOX_LOG" && -f "$SANDBOX_LOG" ]]; then
    printf -- '---- sandbox log (tail) ----\n' >&2
    # Strip C0 (except tab/newline), DEL, C1 (U+0080–U+009F) and U+FFFD
    # as Unicode code points (UTF-8 errors='replace', then drop U+FFFD).
    # Raw 0x80–0x9F bytes are not deleted; they are UTF-8 continuations.
    # The CI workflow wraps this tail in ::stop-commands::. Log content
    # is not written to GITHUB_ENV, GITHUB_OUTPUT or the step summary.
    tail -n 60 "$SANDBOX_LOG" | python3 -I -B "$ROOT/tooling/sandbox-log-filter.py" >&2 || true
  fi
}

# Build both packages with the verified dpm CLI. DPM_AUTO_INSTALL=false makes a
# missing or different SDK fail instead of pulling anything unpinned.
step_daml_build() {
  assert_dpm_cli
  (cd "$SMOKE_DIR" && DPM_AUTO_INSTALL=false "$(dpm_bin)" build --all)
  [[ -f "$SMOKE_DAR" ]] || die "expected DAR not built: ${SMOKE_DAR}"
  log "built ${SMOKE_DAR}"
}

# Print the first integer "ledgerApi" value found anywhere in a canton port file
# (JSON); fail if the file is missing, partial, or has none.
ledger_port_from() {
  [[ -s "$1" ]] || return 1
  python3 - "$1" <<'PY' 2>/dev/null
import json, sys
def find(o):
    if isinstance(o, dict):
        for k, v in o.items():
            if k == "ledgerApi" and isinstance(v, int) and not isinstance(v, bool):
                return v
            r = find(v)
            if r is not None:
                return r
    elif isinstance(o, list):
        for v in o:
            r = find(v)
            if r is not None:
                return r
    return None
p = find(json.load(open(sys.argv[1])))
sys.exit(1) if p is None else print(p)
PY
}

# Every TCP, UDP and raw socket owned by the sandbox process group must be
# loopback-only (evidence of no egress from the JVM). Datagram remotes may
# also be unspecified. Port 53 is not allowlisted. A transient non-loopback
# DNS lookup can appear in one sample, so a Bad result is retried once.
is_loopback() {
  case "$1" in
    127.*:*|\[::1\]:*|\[::ffff:127.*\]:*) return 0 ;;
    *) return 1 ;;
  esac
}
is_unspecified() {
  case "$1" in
    0.0.0.0:*|\*:*|\[::\]:*|\[::ffff:0.0.0.0\]:*) return 0 ;;
    *) return 1 ;;
  esac
}
sandbox_check_sockets() {
  local when="$1" pgid="${2:-$SANDBOX_PGID}" rc=0
  # The && form keeps set -e from aborting on a failing sample.
  sandbox_check_sockets_once "$when" "$pgid" && return 0
  rc=$?
  # 2 = no processes or no listeners (not a flaky DNS sample).
  if [[ "$rc" -eq 2 ]]; then
    return 1
  fi
  printf 'socket check (%s): retrying sample once (no port-53 allowlist)\n' "$when" >&2
  sandbox_check_sockets_once "$when" "$pgid" && return 0
  return 1
}
sandbox_check_sockets_once() {
  local when="$1" pgid="${2:-$SANDBOX_PGID}" pids line local_addr peer n=0 e=0 d=0 bad=0
  # Live members only: a zombie holds no sockets, and a group that holds
  # only zombies must be reported as "no processes found", not sampled.
  pids="$(group_live_members "$pgid" | awk '{print $1}' | paste -sd'|' - || true)"
  if [[ -z "$pids" ]]; then
    printf 'no processes found in sandbox process group (%s)\n' "$when" >&2
    return 2
  fi
  while IFS= read -r line; do
    [[ "$line" =~ pid=(${pids}), ]] || continue
    local_addr="$(awk '{print $4}' <<< "$line")"
    n=$((n + 1))
    if is_loopback "$local_addr"; then printf 'listen OK  %s (%s)\n' "$local_addr" "$when" >&2
    else printf 'listen BAD %s (%s)\n' "$local_addr" "$when" >&2; bad=1; fi
  done < <(ss -ltnpH)
  if [[ "$n" -eq 0 ]]; then
    printf 'found no sandbox listeners (%s; ss -p could not attribute sockets)\n' "$when" >&2
    return 2
  fi
  while IFS= read -r line; do
    [[ "$line" =~ pid=(${pids}), ]] || continue
    local_addr="$(awk '{print $3}' <<< "$line")"; peer="$(awk '{print $4}' <<< "$line")"
    e=$((e + 1))
    if is_loopback "$local_addr" && is_loopback "$peer"; then printf 'estab OK  %s -> %s (%s)\n' "$local_addr" "$peer" "$when" >&2
    else printf 'estab BAD %s -> %s (%s)\n' "$local_addr" "$peer" "$when" >&2; bad=1; fi
  done < <(ss -tnpH state established)
  # UDP and raw (I-B). ss -a includes unconnected (UNCONN) sockets;
  # columns are state, recv-q, send-q, local, peer, users.
  # ss does not list ICMP ping sockets (I-F); the Go CheckLoopback
  # path covers ICMP as well as UDP and raw.
  while IFS= read -r line; do
    [[ "$line" =~ pid=(${pids}), ]] || continue
    local_addr="$(awk '{print $4}' <<< "$line")"
    peer="$(awk '{print $5}' <<< "$line")"
    d=$((d + 1))
    if is_loopback "$local_addr" && { is_loopback "$peer" || is_unspecified "$peer"; }; then
      printf 'dgram OK   %s -> %s (%s)\n' "$local_addr" "$peer" "$when" >&2
    else
      printf 'dgram BAD  %s -> %s (%s)\n' "$local_addr" "$peer" "$when" >&2
      bad=1
    fi
  done < <(ss -aunpH; ss -awnpH)
  printf 'sockets %s: %d listeners, %d established, %d datagram\n' "$when" "$n" "$e" "$d" >&2
  if [[ "$bad" -ne 0 ]]; then
    printf 'sandbox has a non-loopback socket (%s)\n' "$when" >&2
    return 1
  fi
}

# Start `dpm sandbox` in its own process group, wait for readiness (bounded),
# check every listener is loopback-only, run the Daml Script, then stop it.
step_sandbox_smoke() {
  assert_dpm_cli
  [[ -f "$SMOKE_DAR" ]] || die "run daml-build first"
  local p busy
  for p in "${SANDBOX_PORTS[@]}"; do
    busy="$(ss -ltnH "sport = :${p}")"
    [[ -z "$busy" ]] || die "port ${p} already in use before sandbox start"
  done

  local work portfile
  work="$(mktemp -d "${TOOLS_DIR}/sandbox.XXXXXX")"
  SANDBOX_LOG="${work}/sandbox.log"; portfile="${work}/canton-ports.json"
  trap sandbox_stop EXIT

  # Canton refuses to pick a protocol version when CI is set unless this is set
  # (same as the official dpm-assembly 3.7.4 integration test).
  (cd "${SMOKE_DIR}/test" && CANTON_AUTOMATIC_PROTOCOL_VERSION=1 DPM_AUTO_INSTALL=false \
    exec setsid "$(dpm_bin)" sandbox --canton-port-file "$portfile" </dev/null >"$SANDBOX_LOG" 2>&1) &
  # Non-interactive bash: the background job is not a group leader, so setsid does
  # not fork; the process becomes leader of a new session/group (pgid == pid).
  SANDBOX_PGID=$!
  spawned_leader_register "$SANDBOX_PGID" || true   # Refs: CI-RUNNER-KILLS: kill_group only signals registered leaders

  # dpm 1.1.3 has no --port-file; --canton-port-file writes JSON with the
  # participant ports. Ready = the file parses and names a ledgerApi port.
  local waited=0 port=""
  until port="$(ledger_port_from "$portfile")"; do
    proc_alive "$SANDBOX_PGID" || die "sandbox exited before it became ready"
    (( waited < SANDBOX_READY_TIMEOUT )) || die "sandbox not ready within ${SANDBOX_READY_TIMEOUT}s"
    sleep 2; waited=$((waited + 2))
  done
  printf 'canton port file: %s\n' "$(tr -d '\n' < "$portfile")" >&2
  [[ "$port" == "6865" ]] || die "unexpected ledger API port '${port}'"
  log "sandbox ready on 127.0.0.1:${port} after ~${waited}s"

  # The sandbox JVM must have inherited the hardening flag.
  grep -F -- "Picked up JAVA_TOOL_OPTIONS: -XX:-UseBASE64Intrinsics" "$SANDBOX_LOG" >/dev/null \
    || die "sandbox JVM did not pick up JAVA_TOOL_OPTIONS"

  sandbox_check_sockets "after start" || die "sandbox socket check failed (after start)"

  DPM_AUTO_INSTALL=false timeout 300 "$(dpm_bin)" script \
    --dar "$SMOKE_DAR" --ledger-host 127.0.0.1 --ledger-port "$port" --all --upload-dar=yes \
    || die "Daml Script smoke test failed against the sandbox"
  log "Daml Script smoke test passed (create + per-party reads)"

  # R-1: re-check after the script ran, including established connections.
  sandbox_check_sockets "after script" || die "sandbox socket check failed (after script)"

  sandbox_stop
  trap - EXIT
  for p in "${SANDBOX_PORTS[@]}"; do
    busy="$(ss -ltnH "sport = :${p}")"
    [[ -z "$busy" ]] || die "port ${p} still in use after sandbox stop"
  done
  log "sandbox stopped; ports released"
}

# ---- S4: two sandboxes, dynamic (explicit disjoint) ports, teardown ----------
# Port blocks chosen away from the default 6864-6869 range so this can run
# after sandbox-smoke in the same job. Flags are the names from
# `dpm sandbox --help` on dpm 1.1.3 / Canton 3.7.4. The unversioned docs
# listed `--port`; that flag exists only under `sandbox-console`. The
# sandbox (and sandbox-interactive) command uses --ledger-api-port and
# the five other port flags plus --canton-port-file.
S4_PORT_A=(18701 18702 18703 18704 18705 18706)  # ledger, admin, seq-pub, seq-adm, med-adm, json
S4_PORT_B=(18801 18802 18803 18804 18805 18806)
S4_PGIDS=()
S4_LOGS=()
S4_PORTFILES=()
S4_NAMES=()
S4_TEMPS=()
S4_VERIFIED=()          # 1 after s4_assert_pgid confirms pgid==pid; else 0
S4_UNVERIFIED_GRACE=2   # seconds of SIGTERM before SIGKILL for an unverified child
S4_WAIT_BOUND=2         # seconds; never wait(2) without a bound (matches DefaultWaitBound)
S4_VERIFIED_INT_KILL=0  # 1 if a verified group needed SIGKILL after SIGINT (grace or leftovers)

s4_fail() { printf 'S4 FAIL: %s\n' "$*" >&2; exit 1; }

# Fail the sdk-job S4 path if a verified group needed SIGKILL after
# SIGINT: the leader outlived SANDBOX_STOP_TIMEOUT, or members were
# still in the group after the leader exited (L-13).
s4_assert_no_verified_int_kill() {
  if [[ "$S4_VERIFIED_INT_KILL" != "0" ]]; then
    s4_fail "verified group did not stop in ${SANDBOX_STOP_TIMEOUT}s; sending SIGKILL"
  fi
}

sandbox_print_log_tail() {
  local logf="$1" label="${2:-sandbox}"
  [[ -n "$logf" && -f "$logf" ]] || return 0
  printf -- '---- %s log (tail) ----\n' "$label" >&2
  tail -n 60 "$logf" | python3 -I -B "$ROOT/tooling/sandbox-log-filter.py" >&2 || true
}

ports_in_use() {
  local p busy
  for p in "$@"; do
    busy="$(ss -ltnH "sport = :${p}" || true)"
    [[ -z "$busy" ]] || printf '%s\n' "$p"
  done
}

# L-1: only kill a process group when the id is a positive integer.
s4_pgid_ok() { [[ "${1:-}" =~ ^[1-9][0-9]*$ ]]; }

s4_assert_pgid() {
  local pid="$1" name="$2" pgid="" i
  s4_pgid_ok "$pid" || s4_fail "${name}: pid '${pid}' is not a positive integer"
  # After setsid in a non-interactive background job, the process is the
  # session/group leader, so pgid must equal pid. Retry briefly in case
  # procfs has not caught up; still fail closed after the retries.
  for ((i = 0; i < 5; i++)); do
    pgid="$(ps -o pgid= -p "$pid" 2>/dev/null | tr -d '[:space:]')"
    if s4_pgid_ok "$pgid" && [[ "$pgid" == "$pid" ]]; then
      spawned_leader_register "$pid" || true   # Refs: CI-RUNNER-KILLS
      return 0
    fi
    sleep 0.1
  done
  s4_pgid_ok "$pgid" || s4_fail "${name}: pgid '${pgid}' for pid ${pid} is not a positive integer after retries"
  s4_fail "${name}: pgid ${pgid} != pid ${pid} (expected setsid group leader)"
}

# Reap $1 if it has already exited, but never block longer than $2 seconds.
s4_wait_bounded() {
  local pid="$1" bound="$2" i
  s4_pgid_ok "$pid" || return 0
  for ((i = 0; i < bound * 10; i++)); do
    if ! proc_alive "$pid"; then
      wait "$pid" 2>/dev/null || true
      return 0
    fi
    sleep 0.1
  done
  return 1
}

s4_rm_temps() {
  local d
  for d in "${S4_TEMPS[@]+"${S4_TEMPS[@]}"}"; do
    case "$d" in
      "${TOOLS_DIR}"/*) rm -rf "$d" ;;
    esac
  done
  S4_TEMPS=()
}

s4_on_exit() {
  s4_stop_all || true
  s4_rm_temps
}

s4_stop_one() {
  # $4 is the verified flag: 1 means s4_assert_pgid confirmed this pid
  # is a setsid group leader, so a process-group signal is safe. 0 (or
  # omitted) means the check never passed: signal this exact pid only,
  # never `kill -- -$pid` (L-A / I-A). wait is always bounded.
  local g="$1" logf="${2:-}" label="${3:-sandbox}" verified="${4:-0}" i
  if [[ -z "$g" ]]; then
    return 0
  fi
  if ! s4_pgid_ok "$g"; then
    printf 'S4 FAIL: refusing to kill non-numeric pgid %q (%s)\n' "$g" "$label" >&2
    sandbox_print_log_tail "$logf" "$label"
    return 1
  fi
  # Refs: CI-RUNNER-KILLS (defensive): s4_pgid_ok accepts 1, and "kill -- -1" would signal every
  # process. Refuse 1 and ci.sh's own process group before any signal, group or pid-only.
  local why
  if why="$(kill_group_refusal "$g")" && [[ "$why" != "it is not a verified setsid leader started by this ci.sh" ]]; then
    printf 'S4 FAIL: refusing to kill pid/pgid %q (%s): %s\n' "$g" "$label" "$why" >&2
    sandbox_print_log_tail "$logf" "$label"
    return 1
  fi
  if [[ "$verified" == "1" ]]; then
    kill_group INT "$g" "$label"
    for ((i = 0; i < SANDBOX_STOP_TIMEOUT; i++)); do
      proc_alive "$g" || break
      sleep 1
    done
    if proc_alive "$g"; then
      printf '%s did not stop in %ss; sending SIGKILL\n' "$label" "$SANDBOX_STOP_TIMEOUT" >&2
      S4_VERIFIED_INT_KILL=1
      kill_group KILL "$g" "$label"
    fi
    s4_wait_bounded "$g" "$S4_WAIT_BOUND" || true
    # Live members only: an unreaped zombie is not a lingering child.
    if group_has_live_members "$g"; then
      # L-13: dpm/leader may have exited on SIGINT while a child (the
      # JVM) lingered. This is the same assert as the grace-timeout
      # branch above.
      printf '%s processes left after stop; sending SIGKILL\n' "$label" >&2
      S4_VERIFIED_INT_KILL=1
      kill_group KILL "$g" "$label"
      sleep 1
    fi
  else
    kill -TERM -- "$g" 2>/dev/null || true
    for ((i = 0; i < S4_UNVERIFIED_GRACE; i++)); do
      proc_alive "$g" || break
      sleep 1
    done
    if proc_alive "$g"; then
      printf '%s (unverified pgid) did not stop in %ss; sending SIGKILL to pid %s\n' "$label" "$S4_UNVERIFIED_GRACE" "$g" >&2
      kill -KILL -- "$g" 2>/dev/null || true
    fi
    s4_wait_bounded "$g" "$S4_WAIT_BOUND" || true
  fi
  sandbox_print_log_tail "$logf" "$label"
}

s4_stop_all() {
  local i rc=0
  for ((i = ${#S4_PGIDS[@]} - 1; i >= 0; i--)); do
    s4_stop_one "${S4_PGIDS[$i]}" "${S4_LOGS[$i]:-}" "${S4_NAMES[$i]:-sandbox-$i}" "${S4_VERIFIED[$i]:-0}" || rc=1
  done
  S4_PGIDS=()
  S4_VERIFIED=()
  return "$rc"
}

s4_assert_group_gone() {
  local g="$1" label="$2"
  s4_pgid_ok "$g" || s4_fail "${label}: pgid '${g}' is not a positive integer"
  # Live members only: in a bare container without an init reaper a
  # killed member can stay a zombie (<defunct>) in the group. It is dead,
  # so it is not a survivor. If a truly live member exists it is listed
  # below and the check still fails.
  local live
  live="$(group_live_members "$g")"
  if [[ -n "$live" ]]; then
    printf '%s\n' "$live" >&2
    s4_fail "${label}: process group ${g} still has members after stop"
  fi
}

s4_portfile_ledger() { ledger_port_from "$1"; }

s4_portfile_ints() {
  python3 -I -B - "$1" <<'PY'
import json, sys
def walk(o, out):
    if isinstance(o, dict):
        for v in o.values():
            walk(v, out)
    elif isinstance(o, list):
        for v in o:
            walk(v, out)
    elif isinstance(o, int) and not isinstance(o, bool) and 1 <= o <= 65535:
        out.append(o)
vals = []
walk(json.load(open(sys.argv[1])), vals)
print(" ".join(str(p) for p in vals))
PY
}

s4_start_sandbox() {
  local name="$1" ledger="$2" admin="$3" seqpub="$4" seqadm="$5" medadm="$6" jsonapi="$7"
  local work portfile logf pid
  work="$(mktemp -d "${TOOLS_DIR}/s4-${name}.XXXXXX")" || s4_fail "${name}: mktemp failed"
  S4_TEMPS+=("$work")
  portfile="${work}/canton-ports.json"
  logf="${work}/sandbox.log"
  (cd "${SMOKE_DIR}/test" && CANTON_AUTOMATIC_PROTOCOL_VERSION=1 DPM_AUTO_INSTALL=false \
    exec setsid "$(dpm_bin)" sandbox \
      --ledger-api-port "$ledger" \
      --admin-api-port "$admin" \
      --sequencer-public-port "$seqpub" \
      --sequencer-admin-port "$seqadm" \
      --mediator-admin-port "$medadm" \
      --json-api-port "$jsonapi" \
      --canton-port-file "$portfile" \
      </dev/null >"$logf" 2>&1) &
  pid="$!"
  S4_PGIDS+=("$pid")
  S4_VERIFIED+=(0)
  S4_LOGS+=("$logf")
  S4_PORTFILES+=("$portfile")
  S4_NAMES+=("$name")
  s4_assert_pgid "$pid" "$name"
  S4_VERIFIED[$((${#S4_PGIDS[@]} - 1))]=1
  printf 's4 %s: started pid=%s ledger=%s port-file=%s\n' "$name" "$pid" "$ledger" "$portfile" >&2
}

# Capture `dpm sandbox --help` once into the caller-supplied file (created
# with mktemp). CI #10 showed 129 lines and exit 0. A non-zero help exit
# is not a failure if the required flags are in the captured text; do not
# let set -e/pipefail kill the step before S4 FAIL can be printed.
s4_capture_sandbox_help() {
  local helpf="$1" help_rc=0 flag missing=()
  log "S4: dpm sandbox --help"
  DPM_AUTO_INSTALL=false "$(dpm_bin)" sandbox --help >"$helpf" 2>&1 || help_rc=$?
  if [[ ! -s "$helpf" ]]; then
    s4_fail "dpm sandbox --help produced no output (exit ${help_rc})"
  fi
  log "S4: dpm sandbox --help captured once ($(wc -l < "$helpf" | tr -d ' ') lines, exit ${help_rc})"
  cat "$helpf" >&2
  for flag in \
      --ledger-api-port \
      --admin-api-port \
      --json-api-port \
      --sequencer-public-port \
      --sequencer-admin-port \
      --mediator-admin-port \
      --canton-port-file; do
    grep -F -- "$flag" "$helpf" >/dev/null || missing+=("$flag")
  done
  if (( ${#missing[@]} > 0 )); then
    s4_fail "dpm sandbox --help is missing required flags: ${missing[*]}"
  fi
  log "S4: required flags present (six port flags plus --canton-port-file)"
}

# CI-only: requires dpm and the pinned SDK. Starts two sandboxes at once
# with disjoint explicit port sets, checks loopback bind, tears both down,
# then asserts process groups, java leftovers and ports are gone.
step_sandbox_s4() {
  assert_dpm_cli s4_fail
  local busy start now waited port_a port_b ints_a ints_b all_ports pgid_a pgid_b helpf dump_a dump_b

  all_ports=("${S4_PORT_A[@]}" "${S4_PORT_B[@]}")
  busy="$(ports_in_use "${all_ports[@]}")"
  [[ -z "$busy" ]] || s4_fail "S4 ports already in use: ${busy}"

  helpf="$(mktemp "${TOOLS_DIR}/s4-sandbox-help.XXXXXX")" || s4_fail "mktemp failed for dpm sandbox --help capture"
  S4_TEMPS+=("$helpf")
  trap s4_on_exit EXIT
  s4_capture_sandbox_help "$helpf"
  s4_start_sandbox s4-a "${S4_PORT_A[@]}"
  s4_start_sandbox s4-b "${S4_PORT_B[@]}"
  pgid_a="${S4_PGIDS[0]}"
  pgid_b="${S4_PGIDS[1]}"

  start="$(date +%s)"
  waited=0
  until port_a="$(s4_portfile_ledger "${S4_PORTFILES[0]}")" && port_b="$(s4_portfile_ledger "${S4_PORTFILES[1]}")"; do
    proc_alive "$pgid_a" || { sandbox_print_log_tail "${S4_LOGS[0]}" s4-a; s4_fail "s4-a exited before it became ready"; }
    proc_alive "$pgid_b" || { sandbox_print_log_tail "${S4_LOGS[1]}" s4-b; s4_fail "s4-b exited before it became ready"; }
    (( waited < SANDBOX_READY_TIMEOUT )) || s4_fail "S4 sandboxes not ready within ${SANDBOX_READY_TIMEOUT}s"
    sleep 2
    now="$(date +%s)"
    waited=$((now - start))
  done
  log "S4 both ready after ~${waited}s (s4-a ledger=${port_a}, s4-b ledger=${port_b})"
  dump_a="$(tr -d '\n' < "${S4_PORTFILES[0]}" || true)"
  dump_b="$(tr -d '\n' < "${S4_PORTFILES[1]}" || true)"
  [[ -n "$dump_a" ]] || s4_fail "s4-a canton-port-file was empty after ready"
  [[ -n "$dump_b" ]] || s4_fail "s4-b canton-port-file was empty after ready"
  printf 's4-a canton port file: %s\n' "$dump_a" >&2
  printf 's4-b canton port file: %s\n' "$dump_b" >&2

  [[ "$port_a" == "${S4_PORT_A[0]}" ]] || s4_fail "s4-a ledgerApi ${port_a}, want ${S4_PORT_A[0]}"
  [[ "$port_b" == "${S4_PORT_B[0]}" ]] || s4_fail "s4-b ledgerApi ${port_b}, want ${S4_PORT_B[0]}"
  [[ "$port_a" != "$port_b" ]] || s4_fail "s4-a and s4-b received the same ledger port"

  ints_a="$(s4_portfile_ints "${S4_PORTFILES[0]}")" || s4_fail "failed to parse ports from s4-a canton-port-file"
  ints_b="$(s4_portfile_ints "${S4_PORTFILES[1]}")" || s4_fail "failed to parse ports from s4-b canton-port-file"
  python3 -I -B - "$ints_a" "$ints_b" <<'PY' || s4_fail "canton-port-file port sets overlap or are empty"
import sys
a=set(map(int, sys.argv[1].split()))
b=set(map(int, sys.argv[2].split()))
overlap=sorted(a & b)
if overlap:
    print("overlapping ports in canton-port-files: " + " ".join(map(str, overlap)), file=sys.stderr)
    sys.exit(1)
if not a or not b:
    print("empty port list in a canton-port-file", file=sys.stderr)
    sys.exit(1)
print(f"s4 port sets disjoint: a={sorted(a)} b={sorted(b)}", file=sys.stderr)
PY

  grep -F -- "Picked up JAVA_TOOL_OPTIONS: -XX:-UseBASE64Intrinsics" "${S4_LOGS[0]}" >/dev/null \
    || s4_fail "s4-a JVM did not pick up JAVA_TOOL_OPTIONS"
  grep -F -- "Picked up JAVA_TOOL_OPTIONS: -XX:-UseBASE64Intrinsics" "${S4_LOGS[1]}" >/dev/null \
    || s4_fail "s4-b JVM did not pick up JAVA_TOOL_OPTIONS"

  # L-2: loopback check after start, then again after the sandboxes have
  # been up (S4 has no Daml script; this is the analogue of smoke's
  # after-script check) immediately before teardown.
  sandbox_check_sockets "s4-a after start" "$pgid_a" || s4_fail "s4-a socket check failed after start"
  sandbox_check_sockets "s4-b after start" "$pgid_b" || s4_fail "s4-b socket check failed after start"
  sandbox_check_sockets "s4-a before stop" "$pgid_a" || s4_fail "s4-a socket check failed before stop"
  sandbox_check_sockets "s4-b before stop" "$pgid_b" || s4_fail "s4-b socket check failed before stop"

  s4_stop_all || s4_fail "refused to kill a non-numeric process group"
  s4_assert_no_verified_int_kill

  s4_assert_group_gone "$pgid_a" "s4-a"
  s4_assert_group_gone "$pgid_b" "s4-b"
  busy="$(ports_in_use "${all_ports[@]}")"
  [[ -z "$busy" ]] || s4_fail "S4 ports still in use after stop: ${busy}"

  # The sdk job should have no JVM left once both groups are gone.
  # Live java processes only: a zombie java (<defunct>) is not running.
  local java_live="" jp jst
  for jp in $(pgrep -x java 2>/dev/null || true); do
    jst="$(ps -o stat= -p "$jp" 2>/dev/null | tr -d '[:space:]' || true)"
    [[ -n "$jst" && "$jst" != Z* && "$jst" != X* && "$jst" != x* ]] || continue
    java_live+="${jp} $(ps -o comm= -p "$jp" 2>/dev/null || true)"$'\n'
  done
  if [[ -n "$java_live" ]]; then
    printf '%s' "$java_live" >&2
    s4_fail "java process still running after S4 teardown"
  fi
  s4_rm_temps
  trap - EXIT
  log "S4 PASS: two sandboxes, disjoint ports, loopback only, groups gone, ports released, no leftover java"
}

# Local / unit-job stand-in: two loopback HTTP servers in separate process
# groups, same bind/teardown/port-release assertions. Does not start dpm,
# Java or a Daml SDK.
step_sandbox_s4_selftest() {
  local pa pb work_a work_b log_a log_b pgid_a pgid_b busy dir i
  pa="$(python3 -I -B -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
  pb="$(python3 -I -B -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
  [[ "$pa" != "$pb" && -n "$pa" && -n "$pb" ]] || s4_fail "selftest failed to allocate two ports"
  work_a="$(mktemp -d "${TOOLS_DIR}/s4-self-a.XXXXXX")" || s4_fail "selftest mktemp failed for work_a"
  S4_TEMPS+=("$work_a")
  trap s4_on_exit EXIT
  work_b="$(mktemp -d "${TOOLS_DIR}/s4-self-b.XXXXXX")" || s4_fail "selftest mktemp failed for work_b"
  dir="$(mktemp -d "${TOOLS_DIR}/s4-self-www.XXXXXX")" || s4_fail "selftest mktemp failed for www"
  S4_TEMPS+=("$work_b" "$dir")
  log_a="${work_a}/server.log"; log_b="${work_b}/server.log"

  S4_PGIDS=(); S4_VERIFIED=(); S4_LOGS=(); S4_NAMES=(); S4_PORTFILES=()
  # Each server also binds a loopback UDP socket so the I-B datagram
  # check has something to inspect.
  (cd "$dir" && exec setsid python3 -I -B -c 'import socket,sys
from http.server import HTTPServer,SimpleHTTPRequestHandler
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); u.bind(("127.0.0.1",0))
HTTPServer(("127.0.0.1",int(sys.argv[1])),SimpleHTTPRequestHandler).serve_forever()' "$pa" </dev/null >"$log_a" 2>&1) &
  pgid_a=$!
  (cd "$dir" && exec setsid python3 -I -B -c 'import socket,sys
from http.server import HTTPServer,SimpleHTTPRequestHandler
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); u.bind(("127.0.0.1",0))
HTTPServer(("127.0.0.1",int(sys.argv[1])),SimpleHTTPRequestHandler).serve_forever()' "$pb" </dev/null >"$log_b" 2>&1) &
  pgid_b=$!
  S4_PGIDS+=("$pgid_a" "$pgid_b")
  S4_VERIFIED+=(0 0)
  S4_LOGS+=("$log_a" "$log_b")
  S4_NAMES+=(s4-self-a s4-self-b)
  s4_assert_pgid "$pgid_a" "s4-self-a"
  S4_VERIFIED[0]=1
  s4_assert_pgid "$pgid_b" "s4-self-b"
  S4_VERIFIED[1]=1

  i=0
  until grep -q . <<<"$(ss -ltnH "sport = :${pa}")" && grep -q . <<<"$(ss -ltnH "sport = :${pb}")"; do
    proc_alive "$pgid_a" || s4_fail "selftest server A exited early"
    proc_alive "$pgid_b" || s4_fail "selftest server B exited early"
    (( i < 20 )) || s4_fail "selftest servers did not bind within 10s"
    sleep 0.5
    i=$((i + 1))
  done

  # L-2 analogue: loopback check after bind, then again immediately before stop.
  sandbox_check_sockets "s4-self-a after start" "$pgid_a" || s4_fail "s4-self-a socket check failed after start"
  sandbox_check_sockets "s4-self-b after start" "$pgid_b" || s4_fail "s4-self-b socket check failed after start"
  sandbox_check_sockets "s4-self-a before stop" "$pgid_a" || s4_fail "s4-self-a socket check failed before stop"
  sandbox_check_sockets "s4-self-b before stop" "$pgid_b" || s4_fail "s4-self-b socket check failed before stop"

  s4_stop_all || s4_fail "selftest refused to kill a non-numeric process group"
  s4_assert_group_gone "$pgid_a" "s4-self-a"
  s4_assert_group_gone "$pgid_b" "s4-self-b"
  busy="$(ports_in_use "$pa" "$pb")"
  [[ -z "$busy" ]] || s4_fail "selftest ports still in use: ${busy}"
  s4_rm_temps
  trap - EXIT
  log "S4 selftest PASS: two loopback servers, groups gone, ports released, temp dirs removed"
  step_sandbox_s4_datagram_check
  step_sandbox_s4_unverified_teardown
  step_sandbox_s4_verified_int_kill_selftest
}

# I-B: a process with a non-loopback UDP socket (including one whose
# peer is port 53) fails the sample; the check retries once and still
# fails. Port 53 is not allowlisted. A loopback UDP + TCP process
# passes. The stand-in lives under TOOLS_DIR (/tmp).
step_sandbox_s4_datagram_check() {
  local work dir logf pa pgid rc=0
  pa="$(python3 -I -B -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
  [[ -n "$pa" ]] || s4_fail "datagram check failed to allocate a port"
  work="$(mktemp -d "${TOOLS_DIR}/s4-dgram.XXXXXX")" || s4_fail "datagram check mktemp failed"
  S4_TEMPS+=("$work")
  trap s4_on_exit EXIT
  dir="$(mktemp -d "${TOOLS_DIR}/s4-dgram-www.XXXXXX")" || s4_fail "datagram check mktemp failed for www"
  S4_TEMPS+=("$dir")
  logf="${work}/server.log"

  # Negative: TCP loopback listener + UDP bound on 0.0.0.0, plus a
  # connected UDP to 1.1.1.1:53 so a port-53 allowlist would hide it.
  (cd "$dir" && exec setsid python3 -I -B -c 'import socket,time,sys
from http.server import HTTPServer,SimpleHTTPRequestHandler
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); u.bind(("0.0.0.0",0))
c=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); c.bind(("0.0.0.0",0))
try:
    c.connect(("1.1.1.1",53))
except OSError:
    pass
# Hold the sockets and serve (TCP loopback) so the check has a listener.
def _run():
    HTTPServer(("127.0.0.1",int(sys.argv[1])),SimpleHTTPRequestHandler).serve_forever()
_run()' "$pa" </dev/null >"$logf" 2>&1) &
  pgid=$!
  S4_PGIDS+=("$pgid")
  S4_VERIFIED+=(0)
  S4_LOGS+=("$logf")
  S4_NAMES+=(s4-dgram-bad)
  s4_assert_pgid "$pgid" "s4-dgram-bad"
  S4_VERIFIED[-1]=1
  local i=0
  until grep -q . <<<"$(ss -ltnH "sport = :${pa}")"; do
    proc_alive "$pgid" || s4_fail "datagram-bad server exited early"
    (( i < 20 )) || s4_fail "datagram-bad server did not bind within 10s"
    sleep 0.5
    i=$((i + 1))
  done
  set +e
  sandbox_check_sockets "s4-dgram-bad" "$pgid" >"${work}/check.out" 2>&1
  rc=$?
  set -e
  cat "${work}/check.out" >&2
  [[ "$rc" -ne 0 ]] || s4_fail "non-loopback UDP was accepted (port 53 must not be allowlisted)"
  grep -F "retrying sample once (no port-53 allowlist)" "${work}/check.out" >/dev/null     || s4_fail "Bad datagram sample was not retried once"
  grep -E "dgram BAD" "${work}/check.out" >/dev/null     || s4_fail "expected a dgram BAD line"
  s4_stop_all || s4_fail "datagram check refused to kill a non-numeric process group"
  s4_assert_group_gone "$pgid" "s4-dgram-bad"

  # Positive: TCP + UDP both on 127.0.0.1 must pass (no retry).
  pa="$(python3 -I -B -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
  logf="${work}/server-ok.log"
  (cd "$dir" && exec setsid python3 -I -B -c 'import socket,sys
from http.server import HTTPServer,SimpleHTTPRequestHandler
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); u.bind(("127.0.0.1",0))
HTTPServer(("127.0.0.1",int(sys.argv[1])),SimpleHTTPRequestHandler).serve_forever()' "$pa" </dev/null >"$logf" 2>&1) &
  pgid=$!
  S4_PGIDS+=("$pgid")
  S4_VERIFIED+=(0)
  S4_LOGS+=("$logf")
  S4_NAMES+=(s4-dgram-ok)
  s4_assert_pgid "$pgid" "s4-dgram-ok"
  S4_VERIFIED[-1]=1
  i=0
  until grep -q . <<<"$(ss -ltnH "sport = :${pa}")"; do
    proc_alive "$pgid" || s4_fail "datagram-ok server exited early"
    (( i < 20 )) || s4_fail "datagram-ok server did not bind within 10s"
    sleep 0.5
    i=$((i + 1))
  done
  set +e
  sandbox_check_sockets "s4-dgram-ok" "$pgid" >"${work}/check-ok.out" 2>&1
  rc=$?
  set -e
  cat "${work}/check-ok.out" >&2
  [[ "$rc" -eq 0 ]] || s4_fail "loopback UDP+TCP socket check failed"
  grep -F "retrying sample once" "${work}/check-ok.out" >/dev/null &&     s4_fail "loopback datagram check unexpectedly retried"
  grep -E "dgram OK" "${work}/check-ok.out" >/dev/null     || s4_fail "expected a dgram OK line"
  s4_stop_all || s4_fail "datagram-ok refused to kill a non-numeric process group"
  s4_assert_group_gone "$pgid" "s4-dgram-ok"
  s4_rm_temps
  trap - EXIT
  log "S4 datagram-check PASS: non-loopback UDP (incl. port 53) rejected after one retry; loopback UDP accepted"
}

# L-13: prove the sdk-job S4 assert fires when a verified group needs
# SIGKILL after SIGINT. Two no-dpm stand-ins: (1) the leader exits on
# SIGINT but a child ignores it (the leftover-member branch, the case
# where dpm exits and the JVM lingers); (2) the leader itself outlives
# the grace. SANDBOX_STOP_TIMEOUT is shortened so both cases stay
# cheap. The flag is reset before return so later steps are not
# poisoned. Does not start dpm, Java, or a Daml SDK.
step_sandbox_s4_verified_int_kill_selftest() {
  local work logf leader rc saved_timeout i ready
  saved_timeout="$SANDBOX_STOP_TIMEOUT"
  S4_VERIFIED_INT_KILL=0
  SANDBOX_STOP_TIMEOUT=1
  work="$(mktemp -d "${TOOLS_DIR}/s4-int-kill.XXXXXX")" || s4_fail "verified-int-kill selftest mktemp failed"
  S4_TEMPS+=("$work")
  trap s4_on_exit EXIT

  # --- leftover child: leader exits on SIGINT, child ignores it ---
  # Ready file is written after the child installs SIG_IGN, same
  # handshake as the leader-outlives case, so stop cannot race
  # the ignore.
  logf="${work}/leftover.log"
  ready="${work}/leftover.ready"
  rm -f "$ready"
  S4_PGIDS=(); S4_VERIFIED=(); S4_LOGS=(); S4_NAMES=(); S4_PORTFILES=()
  S4_VERIFIED_INT_KILL=0
  ( exec setsid python3 -I -B -c '
import os, signal, time, sys
if os.fork() == 0:
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    open(sys.argv[1], "w").close()
    time.sleep(30)
    os._exit(0)
while True:
    time.sleep(0.1)
' "$ready" </dev/null >"$logf" 2>&1) &
  leader=$!
  S4_PGIDS+=("$leader")
  S4_VERIFIED+=(0)
  S4_LOGS+=("$logf")
  S4_NAMES+=(s4-int-kill-leftover)
  s4_assert_pgid "$leader" "s4-int-kill-leftover"
  S4_VERIFIED[-1]=1
  i=0
  until [[ -f "$ready" ]]; do
    proc_alive "$leader" || s4_fail "leftover-child leader exited before the child was ready"
    (( i < 50 )) || s4_fail "leftover-child stand-in never wrote the ready file"
    sleep 0.1
    i=$((i + 1))
  done
  set +e
  s4_stop_all >"${work}/stop-leftover.out" 2>&1
  rc=$?
  set -e
  cat "${work}/stop-leftover.out" >&2
  [[ "$rc" -eq 0 ]] || s4_fail "leftover-child selftest refused to kill a non-numeric process group"
  grep -F "s4-int-kill-leftover processes left after stop; sending SIGKILL" "${work}/stop-leftover.out" >/dev/null \
    || s4_fail "leftover-child case did not take the leftover-member SIGKILL branch"
  if grep -F "did not stop in ${SANDBOX_STOP_TIMEOUT}s; sending SIGKILL" "${work}/stop-leftover.out" >/dev/null; then
    s4_fail "leftover-child case unexpectedly took the leader-still-alive SIGKILL branch"
  fi
  [[ "$S4_VERIFIED_INT_KILL" != "0" ]] || s4_fail "leftover-child case did not set S4_VERIFIED_INT_KILL"
  set +e
  ( trap - EXIT; s4_assert_no_verified_int_kill ) >"${work}/assert-leftover.out" 2>&1
  rc=$?
  set -e
  cat "${work}/assert-leftover.out" >&2
  [[ "$rc" -eq 1 ]] || s4_fail "leftover-child assert expected exit 1, got ${rc}"
  grep -F "S4 FAIL: verified group did not stop in ${SANDBOX_STOP_TIMEOUT}s; sending SIGKILL" "${work}/assert-leftover.out" >/dev/null \
    || s4_fail "leftover-child assert did not print the expected S4 FAIL message"
  s4_assert_group_gone "$leader" "s4-int-kill-leftover"
  S4_VERIFIED_INT_KILL=0

  # --- leader outlives the SIGINT grace ---
  # Wait for a ready file so SIGINT cannot land during "import signal",
  # before SIG_IGN is installed (observed under unshare -rn).
  logf="${work}/outlive.log"
  ready="${work}/outlive.ready"
  rm -f "$ready"
  S4_PGIDS=(); S4_VERIFIED=(); S4_LOGS=(); S4_NAMES=(); S4_PORTFILES=()
  ( exec setsid python3 -I -B -c '
import signal, time, sys
signal.signal(signal.SIGINT, signal.SIG_IGN)
open(sys.argv[1], "w").close()
time.sleep(30)
' "$ready" </dev/null >"$logf" 2>&1) &
  leader=$!
  S4_PGIDS+=("$leader")
  S4_VERIFIED+=(0)
  S4_LOGS+=("$logf")
  S4_NAMES+=(s4-int-kill-outlive)
  s4_assert_pgid "$leader" "s4-int-kill-outlive"
  S4_VERIFIED[-1]=1
  i=0
  until [[ -f "$ready" ]]; do
    proc_alive "$leader" || s4_fail "leader-outlives stand-in exited before it was ready"
    (( i < 50 )) || s4_fail "leader-outlives stand-in never wrote the ready file"
    sleep 0.1
    i=$((i + 1))
  done
  set +e
  s4_stop_all >"${work}/stop-outlive.out" 2>&1
  rc=$?
  set -e
  cat "${work}/stop-outlive.out" >&2
  [[ "$rc" -eq 0 ]] || s4_fail "leader-outlives selftest refused to kill a non-numeric process group"
  grep -F "s4-int-kill-outlive did not stop in ${SANDBOX_STOP_TIMEOUT}s; sending SIGKILL" "${work}/stop-outlive.out" >/dev/null \
    || s4_fail "leader-outlives case did not take the grace-timeout SIGKILL branch"
  [[ "$S4_VERIFIED_INT_KILL" != "0" ]] || s4_fail "leader-outlives case did not set S4_VERIFIED_INT_KILL"
  set +e
  ( trap - EXIT; s4_assert_no_verified_int_kill ) >"${work}/assert-outlive.out" 2>&1
  rc=$?
  set -e
  cat "${work}/assert-outlive.out" >&2
  [[ "$rc" -eq 1 ]] || s4_fail "leader-outlives assert expected exit 1, got ${rc}"
  grep -F "S4 FAIL: verified group did not stop in ${SANDBOX_STOP_TIMEOUT}s; sending SIGKILL" "${work}/assert-outlive.out" >/dev/null \
    || s4_fail "leader-outlives assert did not print the expected S4 FAIL message"
  s4_assert_group_gone "$leader" "s4-int-kill-outlive"

  S4_VERIFIED_INT_KILL=0
  SANDBOX_STOP_TIMEOUT="$saved_timeout"
  s4_rm_temps
  trap - EXIT
  log "S4 verified-int-kill selftest PASS: leftover child and leader-outlives-grace both tripped the assert"
}

# L-A / I-A regression: a child whose pgid was never confirmed must be
# signalled by exact pid (TERM, then KILL after a short grace), must
# never receive `kill -- -$pid`, and cleanup must finish quickly.
# Runs in a subshell so s4_assert_pgid's s4_fail + EXIT trap is the
# same path as a real failed start. The stand-in server lives under
# TOOLS_DIR (/tmp).
step_sandbox_s4_unverified_teardown() {
  local work dir logf pa start_ns end_ns elapsed_ms rc=0 pid pgid
  pa="$(python3 -I -B -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
  [[ -n "$pa" ]] || s4_fail "unverified teardown failed to allocate a port"
  work="$(mktemp -d "${TOOLS_DIR}/s4-unverified.XXXXXX")" || s4_fail "unverified teardown mktemp failed"
  S4_TEMPS+=("$work")
  dir="$(mktemp -d "${TOOLS_DIR}/s4-unverified-www.XXXXXX")" || s4_fail "unverified teardown mktemp failed for www"
  S4_TEMPS+=("$dir")
  logf="${work}/server.log"
  start_ns="$(date +%s%N)"
  (
    S4_PGIDS=(); S4_VERIFIED=(); S4_LOGS=(); S4_NAMES=(); S4_PORTFILES=(); S4_TEMPS=()
    trap s4_on_exit EXIT
    # Record any process-group kill (negative pid argument) for I-A.
    kill() {
      local a
      for a in "$@"; do
        if [[ "$a" =~ ^-[1-9][0-9]*$ ]]; then
          printf '%s\n' "$a" >> "${work}/group-kills"
        fi
      done
      command kill "$@"
    }
    # No setsid: in a non-interactive shell the child stays in this
    # subshell's group, so pgid != pid and s4_assert_pgid must fail.
    (cd "$dir" && exec python3 -I -B -m http.server "$pa" --bind 127.0.0.1 </dev/null >"$logf" 2>&1) &
    pid="$!"
    printf '%s\n' "$pid" > "${work}/pid"
    S4_PGIDS+=("$pid")
    S4_VERIFIED+=(0)
    S4_LOGS+=("$logf")
    S4_NAMES+=(s4-unverified)
    sleep 0.2
    pgid="$(ps -o pgid= -p "$pid" 2>/dev/null | tr -d '[:space:]')"
    if [[ "$pgid" == "$pid" ]]; then
      printf 'pgid-matched\n' > "${work}/unexpected"
      s4_fail "unverified teardown: expected pgid != pid without setsid (both ${pid})"
    fi
    printf 'assert-reached\n' > "${work}/assert-reached"
    s4_assert_pgid "$pid" "s4-unverified"
  ) >"${work}/subshell.out" 2>&1 || rc=$?
  end_ns="$(date +%s%N)"
  elapsed_ms=$(( (end_ns - start_ns) / 1000000 ))
  if [[ -s "${work}/subshell.out" ]]; then
    cat "${work}/subshell.out" >&2
  fi
  pid="$(cat "${work}/pid" 2>/dev/null || true)"
  if [[ -s "${work}/unexpected" ]]; then
    s4_fail "unverified teardown: child became a group leader without setsid"
  fi
  [[ -s "${work}/assert-reached" ]] || s4_fail "unverified teardown exited before s4_assert_pgid"
  [[ "$rc" -eq 1 ]] || s4_fail "unverified teardown expected exit 1 from s4_assert_pgid, got ${rc}"
  grep -F "S4 FAIL: s4-unverified: pgid " "${work}/subshell.out" >/dev/null \
    || s4_fail "unverified teardown did not print the expected S4 FAIL pgid message"
  [[ "$elapsed_ms" -lt 8000 ]] || s4_fail "unverified teardown took ${elapsed_ms}ms; expected a fast fail (under 8000ms)"
  if [[ -n "$pid" ]] && proc_alive "$pid"; then
    s4_fail "unverified child ${pid} still alive after teardown"
  fi
  if [[ -s "${work}/group-kills" ]]; then
    s4_fail "unverified teardown sent a process-group kill: $(tr '\n' ' ' < "${work}/group-kills")"
  fi
  s4_rm_temps
  log "S4 unverified-teardown PASS: failed pgid check, pid-only signals, no group kill, cleanup in ${elapsed_ms}ms"
}

# e5: run the live runner hook against one sandbox after S4 has
# already stopped. Reuses the already-pinned Go tarball via
# go-install (no new Action or pin) so this job can call go test.
# The go job itself skips TestLiveSandboxRunner when dpm is absent.
step_e5_hook() {
  local base="${RUNNER_TEMP:-$TOOLS_DIR}" dpm dar fixtures
  log "e5 hook: reuse pinned Go (existing go-install) and run TestLiveSandboxRunner"
  step_go_install
  export PATH="${base}/go/bin:${PATH}"
  step_go_assert
  dpm="$(dpm_bin)"
  dar="$ROOT/$SMOKE_DAR"
  [[ -x "$dpm" ]] || die "e5 hook: dpm is not executable"
  [[ -f "$dar" ]] || die "e5 hook: smoke DAR missing; run daml-build first"
  fixtures="${CDX_E5_FIXTURE_DIR:-$ROOT/internal/ledger/testdata/live}"
  mkdir -p "$fixtures"
  CDX_DPM="$dpm" CDX_SMOKE_DAR="$dar" CDX_E5_FIXTURE_DIR="$fixtures" \
    go test -count=1 -timeout 20m -run '^(TestLiveSandboxRunner|TestLiveRun)$' ./internal/runner/ ./internal/lifecycle/
  if compgen -G "$fixtures"/*.json >/dev/null; then
    log "e5 hook fixtures:"
    sha256sum "$fixtures"/*.json
  else
    log "e5 hook: no JSON fixtures written"
  fi
  log "e5 hook PASS"
}


# C-01 two-run normalized golden compare (Criterion M1-E2, issue #152).
# Paths are repo-relative or taken from the environment; nothing is
# hard-coded to a machine path, and no token is read from a file.

e2_c01_scenario() {
  printf '%s\n' "${CDX_E2_SCENARIO:-$ROOT/corpus/c01-create-observers/c01-create-observers.scenario.yaml}"
}

e2_c01_golden() {
  printf '%s\n' "${CDX_E2_GOLDEN:-$ROOT/corpus/c01-create-observers/c01-create-observers.normalized.golden.json}"
}

# e2_skip_reason prints a one-line reason when the twice-run target
# cannot run for real, or nothing when it can. It always returns 0.
e2_skip_reason() {
  local scenario golden bin out rc=0
  scenario="$(e2_c01_scenario)"
  golden="$(e2_c01_golden)"
  if [[ ! -f "$scenario" ]]; then
    printf 'C-01 scenario file is missing (%s)\n' "$scenario"
    return 0
  fi
  if [[ ! -f "$golden" ]]; then
    printf 'C-01 normalized golden is missing (%s)\n' "$golden"
    return 0
  fi
  if [[ -n "${CDX_BIN:-}" ]]; then
    bin="$CDX_BIN"
    if [[ ! -x "$bin" ]]; then
      printf 'CDX_BIN is not executable (%s)\n' "$bin"
      return 0
    fi
  else
    if ! command -v go >/dev/null; then
      printf 'go is not on PATH; cannot build cdx to probe the test command\n'
      return 0
    fi
    bin="$TOOLS_DIR/bin/cdx-e2"
    mkdir -p "$TOOLS_DIR/bin"
    if ! go build -o "$bin" ./cmd/cdx >&2; then
      printf 'go build ./cmd/cdx failed\n'
      return 0
    fi
  fi
  out="$("$bin" test --help 2>&1)" || rc=$?
  if grep -Fq 'unknown command "test"' <<<"$out"; then
    printf 'cdx test is not a registered command\n'
    return 0
  fi
  if ! grep -Eq -- '--report' <<<"$out"; then
    printf 'cdx test --help does not list --report\n'
    return 0
  fi
  return 0
}

e2_cdx_bin() {
  if [[ -n "${CDX_BIN:-}" ]]; then
    printf '%s\n' "$CDX_BIN"
    return 0
  fi
  printf '%s\n' "$TOOLS_DIR/bin/cdx-e2"
}

step_scenario1_golden_twice_ready() {
  local reason
  reason="$(e2_skip_reason)"
  if [[ -n "$reason" ]]; then
    log "scenario1-golden-twice not ready: $reason"
    exit 1
  fi
  log "scenario1-golden-twice ready"
}

# step_scenario1_golden_twice runs C-01 twice into two fresh sandboxes
# (each "cdx test" boots its own), then cmps the normalized reports.
# --report is required to write the same form as
# internal/artifact.WriteNormalized (the committed C-01 golden). When
# preconditions are missing, this prints SKIP and exits 2, never 0.
step_scenario1_golden_twice() {
  local reason bin scenario golden parent work r1 r2 rc dpm
  reason="$(e2_skip_reason)"
  if [[ -n "$reason" ]]; then
    log "SKIP: scenario1-golden-twice: $reason (a skip is not a pass)"
    exit 2
  fi
  export DPM_AUTO_INSTALL=false
  [[ "$DPM_AUTO_INSTALL" == false ]] || die "DPM_AUTO_INSTALL must be false"
  # Why CDX_DPM is set here. "cdx test" starts its own sandbox by
  # running dpm, and it finds dpm only through CDX_DPM or through PATH.
  # In CI the dpm that the dpm-cli step installed lives under
  # $TOOLS_DIR/dpm-<pinned version>/dpm and is NOT on PATH, so without
  # this the first "cdx test" run died with "dpm not found ... CDX_DPM
  # is not set" (exit 2) before any sandbox started. The e5 hook solves
  # the same problem the same way: it takes dpm_bin and passes it as
  # CDX_DPM. We do the same, and we always use the pinned dpm_bin, never
  # whatever CDX_DPM or PATH happens to hold, so both runs use the one
  # dpm that CI installed and verified. This is the only change: the
  # skip rules, the two runs, the cmp (E2-RUN2) and the report-only
  # E2-GOLD default are untouched.
  # This is not a skip. If the pinned dpm is missing or not executable
  # we stop with die (exit 1), loudly, before running anything, so the
  # job goes red. A target that cannot find dpm must never turn into a
  # pass or into a quiet skip (exit 2 is reserved for the "preconditions
  # missing" skip above, which the workflow's ready probe already makes
  # visible as a notice).
  dpm="$(dpm_bin)"
  [[ -x "$dpm" ]] || die "scenario1-golden-twice: the pinned dpm is not executable at ${dpm}; run dpm-cli first (this is a failure, not a skip)"
  export CDX_DPM="$dpm"
  log "scenario1-golden-twice: CDX_DPM=${CDX_DPM}"
  scenario="$(e2_c01_scenario)"
  golden="$(e2_c01_golden)"
  bin="$(e2_cdx_bin)"
  [[ -x "$bin" ]] || die "cdx binary is not executable (${bin})"
  parent="${CDX_E2_WORKDIR:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}}"
  mkdir -p "$parent"
  work="$(mktemp -d "$parent/cdx-e2-XXXXXX")"
  r1="$work/run1.normalized.json"
  r2="$work/run2.normalized.json"
  log "scenario1-golden-twice: reports under ${work}"
  log "scenario1-golden-twice: run 1 of 2 (fresh sandbox)"
  rc=0
  reap_run "scenario1 run 1" "$bin" test --report "$r1" "$scenario" || rc=$?
  [[ "$rc" -eq 0 ]] || die "C-01 run 1 failed (exit ${rc})"
  log "scenario1-golden-twice: run 2 of 2 (fresh sandbox)"
  rc=0
  reap_run "scenario1 run 2" "$bin" test --report "$r2" "$scenario" || rc=$?
  [[ "$rc" -eq 0 ]] || die "C-01 run 2 failed (exit ${rc})"
  [[ -s "$r1" ]] || die "C-01 run 1 wrote no report at ${r1}"
  [[ -s "$r2" ]] || die "C-01 run 2 wrote no report at ${r2}"
  if cmp -s "$r1" "$r2"; then
    log "scenario1-golden-twice: the two normalized reports are byte-identical (E2-RUN2 PASS)"
  else
    log "scenario1-golden-twice: the two normalized reports differ (E2-RUN2 FAIL)"
    cmp "$r1" "$r2" >&2 || true
    die "normalized reports from the two C-01 runs are not byte-identical"
  fi
  # E2-GOLD: the issue also asks to cmp one report to the committed
  # golden once C-01, cdx test, and the sandbox lifecycle are present.
  # The acceptance matrix says that row is expected to fail until
  # Normalize projects event bodies, and is not a pass bar yet. The
  # default is to report the result without failing. Set
  # CDX_E2_CMP_GOLDEN=1 to fail the target on a mismatch.
  if cmp -s "$r1" "$golden"; then
    log "scenario1-golden-twice: run 1 matches the committed C-01 golden (E2-GOLD)"
  else
    log "scenario1-golden-twice: run 1 does not match the committed C-01 golden (E2-GOLD). The matrix expects this until Normalize projects event bodies; it is not a pass bar. Set CDX_E2_CMP_GOLDEN=1 to fail the target on a mismatch."
    if [[ "${CDX_E2_CMP_GOLDEN:-0}" == 1 ]]; then
      cmp "$r1" "$golden" >&2 || true
      die "normalized report does not match the committed C-01 golden"
    fi
  fi
  log "scenario1-golden-twice PASS"
}

# step_scenario1_golden_twice_selftest covers the skip and cmp paths
# with fixtures and stub binaries. It does not start a sandbox and
# does not need the Daml SDK.
step_scenario1_golden_twice_selftest() {
  local work rc reason golden
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-e2-selftest-XXXXXX")"
  golden="$ROOT/corpus/c01-create-observers/c01-create-observers.normalized.golden.json"
  [[ -f "$golden" ]] || die "scenario1-golden-twice-selftest: committed C-01 golden is missing"
  cat >"$work/unknown-cdx" <<'EOF'
#!/usr/bin/env bash
printf 'cdx: unknown command "test"\n' >&2
exit 4
EOF
  chmod +x "$work/unknown-cdx"
  cat >"$work/ready-cdx" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" != test ]]; then
  printf 'cdx: unknown command "%s"\n' "${1:-}" >&2
  exit 4
fi
shift
report=""
scenario=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --help)
      printf 'usage: cdx test [--report PATH] SCENARIO\n'
      exit 0
      ;;
    --report)
      [[ $# -ge 2 ]] || exit 4
      report="$2"
      shift 2
      ;;
    --report=*)
      report="${1#--report=}"
      shift
      ;;
    *)
      scenario="$1"
      shift
      ;;
  esac
done
[[ -n "$report" && -n "$scenario" && -f "$scenario" ]] || exit 4
# CDX_E2_STUB_SRC is a trusted fixture path set by the selftest.
if [[ -z "${CDX_E2_STUB_SRC:-}" || ! -f "${CDX_E2_STUB_SRC}" ]]; then
  exit 4
fi
# Optional: record the CDX_DPM that the target passed to cdx.
if [[ -n "${CDX_E2_STUB_DPM_LOG:-}" ]]; then
  printf '%s\n' "${CDX_DPM-unset}" >>"${CDX_E2_STUB_DPM_LOG}"
fi
# Optional mutation file: when present, the second call copies it.
count_file="${CDX_E2_STUB_COUNT:-}"
n=1
if [[ -n "$count_file" ]]; then
  if [[ -f "$count_file" ]]; then
    n=2
  else
    printf '1\n' >"$count_file"
    n=1
  fi
fi
if [[ "$n" -eq 2 && -n "${CDX_E2_STUB_SRC2:-}" && -f "${CDX_E2_STUB_SRC2}" ]]; then
  cp -- "${CDX_E2_STUB_SRC2}" "$report"
else
  cp -- "${CDX_E2_STUB_SRC}" "$report"
fi
exit 0
EOF
  chmod +x "$work/ready-cdx"

  # The target now requires the pinned dpm (as the e5 hook does). The
  # selftest has no real dpm, so it gives the target a tools dir that
  # holds a stub at the exact dpm_bin path. The stub is never run: the
  # stub cdx binaries do not call it.
  local dpm_stub
  dpm_stub="$(TOOLS_DIR="$work/tools" dpm_bin)"
  mkdir -p "$(dirname "$dpm_stub")"
  printf '#!/usr/bin/env bash\nexit 0\n' >"$dpm_stub"
  chmod +x "$dpm_stub"

  # Missing scenario: skip, never a pass (exit 2).
  rc=0
  (
    export CDX_E2_SCENARIO="$work/missing.scenario.yaml"
    export CDX_E2_GOLDEN="$golden"
    export CDX_BIN="$work/unknown-cdx"
    step_scenario1_golden_twice
  ) && rc=0 || rc=$?
  [[ "$rc" -eq 2 ]] || die "scenario1-golden-twice-selftest: missing scenario: expected exit 2, got ${rc}"

  # cdx test not registered: skip, never a pass (exit 2).
  rc=0
  (
    export CDX_BIN="$work/unknown-cdx"
    unset CDX_E2_SCENARIO || true
    export CDX_E2_GOLDEN="$golden"
    step_scenario1_golden_twice
  ) && rc=0 || rc=$?
  [[ "$rc" -eq 2 ]] || die "scenario1-golden-twice-selftest: unknown command: expected exit 2, got ${rc}"

  # Ready probe: unknown command is not ready (exit 1).
  rc=0
  (
    export CDX_BIN="$work/unknown-cdx"
    step_scenario1_golden_twice_ready
  ) && rc=0 || rc=$?
  [[ "$rc" -eq 1 ]] || die "scenario1-golden-twice-selftest: ready vs unknown command: expected exit 1, got ${rc}"

  # Ready probe: stub that lists --report is ready (exit 0).
  rc=0
  (
    export CDX_BIN="$work/ready-cdx"
    step_scenario1_golden_twice_ready
  ) && rc=0 || rc=$?
  [[ "$rc" -eq 0 ]] || die "scenario1-golden-twice-selftest: ready vs stub --report: expected exit 0, got ${rc}"

  # Two identical fixture reports: pass (E2-RUN2). The fixture is not
  # required to match the committed golden; E2-GOLD is not a fail bar.
  rc=0
  (
    export CDX_BIN="$work/ready-cdx"
    export CDX_E2_STUB_SRC="$golden"
    export CDX_E2_WORKDIR="$work/ident"
    TOOLS_DIR="$work/tools"
    export CDX_E2_STUB_DPM_LOG="$work/dpm.log"
    unset CDX_DPM || true
    mkdir -p "$CDX_E2_WORKDIR"
    step_scenario1_golden_twice
  ) && rc=0 || rc=$?
  [[ "$rc" -eq 0 ]] || die "scenario1-golden-twice-selftest: identical fixtures: expected exit 0, got ${rc}"
  # Both runs must have received the pinned dpm as CDX_DPM.
  [[ "$(wc -l <"$work/dpm.log")" -eq 2 ]] || die "scenario1-golden-twice-selftest: expected two cdx runs to record CDX_DPM"
  [[ "$(sort -u "$work/dpm.log")" == "$dpm_stub" ]] || die "scenario1-golden-twice-selftest: cdx did not receive the pinned dpm as CDX_DPM"

  # No dpm at the pinned path: the target must FAIL (exit 1), loudly,
  # and must not skip (exit 2) or pass, and must not run cdx at all.
  rc=0
  (
    export CDX_BIN="$work/ready-cdx"
    export CDX_E2_STUB_SRC="$golden"
    export CDX_E2_WORKDIR="$work/nodpm"
    export CDX_E2_STUB_DPM_LOG="$work/nodpm.log"
    TOOLS_DIR="$work/no-tools"
    mkdir -p "$CDX_E2_WORKDIR"
    step_scenario1_golden_twice
  ) && rc=0 || rc=$?
  [[ "$rc" -eq 1 ]] || die "scenario1-golden-twice-selftest: missing dpm: expected exit 1, got ${rc}"
  [[ ! -e "$work/nodpm.log" ]] || die "scenario1-golden-twice-selftest: missing dpm: cdx must not have run"

  # Mutated second report: E2-RUN2 fails (exit 1 from die).
  printf 'this is not a normalized report\n' >"$work/mutated.json"
  rc=0
  (
    export CDX_BIN="$work/ready-cdx"
    export CDX_E2_STUB_SRC="$golden"
    export CDX_E2_STUB_SRC2="$work/mutated.json"
    export CDX_E2_STUB_COUNT="$work/count"
    export CDX_E2_WORKDIR="$work/diff"
    TOOLS_DIR="$work/tools"
    mkdir -p "$CDX_E2_WORKDIR"
    step_scenario1_golden_twice
  ) && rc=0 || rc=$?
  [[ "$rc" -eq 1 ]] || die "scenario1-golden-twice-selftest: mutated fixtures: expected exit 1, got ${rc}"

  # E2-GOLD fail bar, when requested, catches a report that is stable
  # across two runs but does not match the committed golden.
  printf '{ "schema": "cdx.report.v1", "not": "the-golden" }\n' >"$work/stable-not-golden.json"
  rc=0
  (
    export CDX_BIN="$work/ready-cdx"
    export CDX_E2_STUB_SRC="$work/stable-not-golden.json"
    export CDX_E2_WORKDIR="$work/gold"
    TOOLS_DIR="$work/tools"
    export CDX_E2_CMP_GOLDEN=1
    mkdir -p "$CDX_E2_WORKDIR"
    step_scenario1_golden_twice
  ) && rc=0 || rc=$?
  [[ "$rc" -eq 1 ]] || die "scenario1-golden-twice-selftest: E2-GOLD fail bar: expected exit 1, got ${rc}"

  rm -rf "$work"
  log "scenario1-golden-twice-selftest PASS"
}

# ---- corpus batch (#89, M1-E1/E2/E4) -------------------------------------

# The five corpus cases the batch must find. A missing directory, scenario
# file or golden is a failure, never a skip.
CORPUS_CASES=(c01-create-observers c02-choice-observers c03-nested-create c04-fetch-visibility c05-divulgence c09-multi-actas c10-propose-accept c11-mutation c12-any-party-reader)

# CORPUS_RUNS (issue #292 slice 3) lists every cdx test run corpus-golden
# makes, one "<case dir>|<scenario name>|<expected exit>|<plant party>"
# entry each. The expected exit codes are the oracle of
# docs/design/m2-test-runner-corpus.md section 3: 0 for a passing case,
# 1 for the C-11 mutant (its not_visible must FAIL, row C11-2), and 5
# for C-12 with a planted CanReadAsAnyParty reader (row C12-1, run with
# --plant-any-party-reader <plant party>, no report, OBSERVER-RIGHTS).
# A run with exit 0 or 1 must match its golden byte for byte, twice.
CORPUS_RUNS=(
  "c01-create-observers|c01-create-observers|0|"
  "c02-choice-observers|c02-choice-observers|0|"
  "c03-nested-create|c03-nested-create|0|"
  "c04-fetch-visibility|c04-fetch-visibility|0|"
  "c05-divulgence|c05-divulgence|0|"
  "c09-multi-actas|c09-multi-actas|0|"
  "c10-propose-accept|c10-propose-accept|0|"
  "c11-mutation|c11-mutation|0|"
  "c11-mutation|c11-mutation-mutant|1|"
  "c12-any-party-reader|c12-any-party-reader|0|"
  "c12-any-party-reader|c12-any-party-reader|5|Carol"
)

# check_reports runs evaluate.CheckReport (internal/evaluate/checkreport)
# on every report given: an unexplained CDX-W-DERIVED-MISMATCH or an
# invalid report fails. CDX_CHECKREPORT overrides the command (selftest).
check_reports() {
  if [[ -n "${CDX_CHECKREPORT:-}" ]]; then "$CDX_CHECKREPORT" "$@"; else go run ./internal/evaluate/checkreport "$@"; fi
}

# step_corpus_test runs dpm build and dpm test in every corpus package.
step_corpus_test() {
  local c dir dpm out n=0
  assert_dpm_cli
  dpm="$(dpm_bin)"
  [[ -x "$dpm" ]] || die "corpus-test: dpm is not executable at ${dpm}; run dpm-cli first"
  export DPM_AUTO_INSTALL=false
  for c in "${CORPUS_CASES[@]}"; do
    dir="$ROOT/corpus/$c"
    [[ -f "$dir/daml.yaml" ]] || die "corpus-test: ${dir}/daml.yaml is missing"
    log "corpus-test: $c: dpm build"
    (cd "$dir" && "$dpm" build) || die "corpus-test: dpm build failed in corpus/$c"
    log "corpus-test: $c: dpm test"
    out="$(cd "$dir" && "$dpm" test 2>&1)" || { printf '%s\n' "$out" >&2; die "corpus-test: dpm test failed in corpus/$c"; }
    printf '%s\n' "$out" >&2
    # dpm test can exit 0 with no test ran; require at least one passed test.
    grep -Eq '[1-9][0-9]* (test )?passed' <<< "$out" || die "corpus-test: dpm test in corpus/$c reported no passed test"
    n=$((n + 1))
  done
  [[ "$n" -eq "${#CORPUS_CASES[@]}" ]] || die "corpus-test: ran ${n} packages, want ${#CORPUS_CASES[@]}"
  log "corpus-test PASS (${n} packages)"
}

# orphan_snapshot prints "<pid> <comm>" for every process that looks like
# dpm, canton or java. The pattern is on the command line, and the output
# is sorted so two snapshots can be compared with comm(1).
orphan_snapshot() {
  # CDX_ORPHAN_PATTERN (an awk regex on the whole command line) replaces the
  # default match. Only the selftest sets it, so a busy host cannot disturb it.
  ps -eo pid=,args= | awk -v pat="${CDX_ORPHAN_PATTERN:-}" '
    $2 == "awk" { next }  # this awk: its own command line holds the patterns
    { pid=$1; a=$2; n=split(a, p, "/"); base=p[n] }
    pat != "" { if ($0 ~ pat) print pid, a; next }
    base == "dpm" || base == "java" || index($0, "canton-open-source") > 0 || index($0, "com.digitalasset.canton") > 0 { print pid, a }
  ' | sort
}

# orphan_listeners prints the listening TCP sockets owned by the given pids.
orphan_listeners() {
  command -v ss >/dev/null || { log "orphan-check: ss not found; listener check skipped (process check still applies)"; return 0; }
  local pid
  for pid in "$@"; do
    ss -H -ltnp 2>/dev/null | grep -F "pid=${pid}," || true
  done
}

# orphan_check BASELINE_FILE: fail if a dpm, canton or java process exists that
# is not in the baseline. Waits up to ORPHAN_WAIT seconds (default 10) for a
# slow shutdown, then reports every leftover with its listeners.
orphan_check() {
  local base="$1" wait="${ORPHAN_WAIT:-10}" i left pids
  for ((i = 0; i <= wait; i++)); do
    left="$(comm -13 <(cut -d' ' -f1 "$base" | sort) <(orphan_snapshot | cut -d' ' -f1 | sort) || true)"
    [[ -z "$left" ]] && break
    sleep 1
  done
  if [[ -n "$left" ]]; then
    printf 'orphan-check: leftover process(es) after the runs:\n' >&2
    for pids in $left; do ps -o pid=,args= -p "$pids" >&2 || true; done
    # shellcheck disable=SC2086
    orphan_listeners $left >&2
    die "orphan-check: ${left//$'\n'/ } still running"
  fi
  log "orphan-check PASS: no new dpm, canton or java process"
}

orphan_baseline() { local f; f="$(mktemp "${TMPDIR:-/tmp}/cdx-orphan-XXXXXX")"; orphan_snapshot >"$f"; printf '%s\n' "$f"; }

step_orphan_check() {
  # Stand-alone form: the baseline is the process list right now, so this
  # only proves the check runs. corpus-golden takes its baseline before the runs.
  local f; f="$(orphan_baseline)"
  orphan_check "$f"
  rm -f "$f"
}

# ---------------------------------------------------------------------------
# Reap check (issue #294 item 1): fail when cdx leaves a defunct (zombie) child.
#
# Background. group_live_members (above) deliberately treats a zombie as "not alive", because in a
# bare ubuntu:24.04 job container PID 1 never collects adopted children (PRs #280 and #281). That
# fix is right for the sandbox teardown assertions, but it must not hide the case where cdx itself
# fails to wait() for a child it started: a program that leaks zombies would pass every teardown
# assertion. The two scanners and the wrapper below check that case directly, in either
# environment:
#   * quickstart-verify.yml now runs its container with "options: --init" (tini is PID 1 and reaps
#     adopted orphans), so a leaked zombie is NOT left behind to be seen after cdx exits; therefore
#     reap_run also samples while cdx is still running and flags a zombie child of cdx that is
#     still there on two consecutive samples (a child that has just exited and is about to be
#     waited for is normal and is seen on one sample at most).
#   * On a runner or container WITHOUT an init reaper, a zombie that cdx leaves behind stays in
#     its process group after cdx exits, so reap_run also scans the group after the exit.
#
# reap_scan_children PPID: print "<pid> <comm>" for every zombie whose parent is PPID.
reap_scan_children() {
  ps -eo pid=,ppid=,stat=,comm= 2>/dev/null | awk -v p="$1" '$2 == p && $3 ~ /^Z/ { print $1 " " $4 }' || true
}
# reap_scan_group PGID: print "<pid> <comm>" for every zombie in process group PGID.
reap_scan_group() {
  ps -eo pid=,pgid=,stat=,comm= 2>/dev/null | awk -v g="$1" '$2 == g && $3 ~ /^Z/ { print $1 " " $4 }' || true
}

REAP_SAMPLE_SECS="${REAP_SAMPLE_SECS:-0.1}"   # seconds between samples while the command runs

# reap_run LABEL CMD [ARG...]: run CMD in its own session (so its process group id equals its
# pid), sample for persistent zombie children while it runs, scan its group after it exits, and
# die if either finds a defunct process. Otherwise return CMD's own exit status unchanged, so the
# caller's existing exit-code handling is untouched. Output and stdin pass through.
reap_run() {
  local label="$1" pid rc=0 cur prev="" bad="" z leftover pgid
  shift
  setsid "$@" <&0 &
  pid=$!
  # Refs: CI-RUNNER-KILLS. Right after "setsid ... &" the child may not be its own group leader
  # yet (it can still be in ci.sh's own process group), so retry with a bound, as s4_assert_pgid
  # does, until pgid == pid. The bound is explicit: at most 20 pgid reads, 0.05 s apart
  # (about 1 s in total), then reap_run gives up and takes the REAP_RACE path below.
  # The old code sampled once and, on a mismatch, ran
  # "kill -- -${pgid}" on the sampled group,
  # which could be ci.sh's own group: the CI step itself.
  # The sampled group is never signalled now.
  local tries=0 verified=0 ppid_of=""
  pgid=""
  while :; do
    pgid="$(ps -o pgid= -p "$pid" 2>/dev/null | tr -d '[:space:]' || true)"
    if [[ -z "$pgid" ]]; then break; fi                      # already exited: nothing to verify
    if [[ "$pgid" == "$pid" ]]; then verified=1; break; fi   # setsid leader
    tries=$((tries + 1))
    (( tries < 20 )) || break
    sleep 0.05
  done
  if (( verified )); then
    spawned_leader_register "$pid" || true
  elif [[ -n "$pgid" ]]; then
    # Still not a leader after the retries: fail closed, but clean up only the identified child.
    ppid_of="$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d '[:space:]' || true)"
    printf 'REAP_RACE pid=%s pgid=%s ppid=%s ci_pid=%s ci_pgid=%s label=%s: the command did not become its own process group leader; not signalling the sampled group\n' \
      "$pid" "$pgid" "${ppid_of:-?}" "$BASHPID" "$(ps -o pgid= -p "$$" 2>/dev/null | tr -d '[:space:]' || true)" "$label" >&2
    # The ps line leaves out args, so no command-line arguments (which could hold secrets) are
    # logged; comm is the executable name only (Refs: CI-RUNNER-KILLS).
    ps -o pid,ppid,pgid,sid,stat,comm -p "$pid" >&2 2>/dev/null || true
    # REAP_RACE always goes to stderr (above). REAP_RACE_LOG: optional path of a file that also
    # gets one "REAP_RACE pid=.. pgid=.. label=.." line per race, appended. Unset or empty: no file.
    if [[ -n "${REAP_RACE_LOG:-}" ]]; then
      printf 'REAP_RACE pid=%s pgid=%s label=%s\n' "$pid" "$pgid" "$label" >>"$REAP_RACE_LOG" 2>/dev/null || true
    fi
    # Signal only the pid, and only if it is still alive and is our child.
    # $BASHPID, not $$: reap_run often runs in a subshell "( reap_run ... )", where $$ is still the
    # top-level ci.sh but the child's parent is the subshell.
    if [[ "$ppid_of" == "$BASHPID" ]] && kill -0 "$pid" 2>/dev/null; then
      kill -TERM -- "$pid" 2>/dev/null || true
    fi
    die "reap-check: ${label}: could not give the command its own process group (pgid ${pgid} != pid ${pid})"
  fi
  while kill -0 "$pid" 2>/dev/null; do
    cur="$(reap_scan_children "$pid")"
    if [[ -n "$cur" && -n "$prev" ]]; then
      while IFS= read -r z; do
        [[ -n "$z" ]] || continue
        if grep -qxF -- "$z" <<<"$prev" && ! grep -qxF -- "$z" <<<"$bad"; then bad+="${z}"$'\n'; fi
      done <<<"$cur"
    fi
    prev="$cur"
    sleep "$REAP_SAMPLE_SECS"
  done
  wait "$pid" || rc=$?
  leftover="$(reap_scan_group "$pid")"
  if [[ -n "$bad" || -n "$leftover" ]]; then
    printf 'reap-check: %s: defunct child process(es) of the command:\n' "$label" >&2
    [[ -z "$bad" ]] || printf '  persisted while the command was running (pid comm):\n%s' "$bad" >&2
    [[ -z "$leftover" ]] || printf '  still in its process group after it exited (pid comm):\n%s\n' "$leftover" >&2
    die "reap-check: ${label}: the command did not wait for a child it started (exit status was ${rc})"
  fi
  return "$rc"
}

# ---------------------------------------------------------------------------
# Sandbox-log capture (M3 S11-ci, round 2). A red cdx test run says only "step failed" and the redacted
# HTTP status of the ledger error; the cause (for example a LEDGER_API_INTERNAL_ERROR) is in the
# sandbox's own log, and cdx deletes that log with the sandbox work directory when it stops. So
# slog_run points TMPDIR of the command at a private directory, copies the newest
# cdx-sandbox-*/sandbox.log every 0.2 s into a snapshot file while the command runs, and, when the
# exit status is not one the caller expects, prints the end of that snapshot (redacted). It never
# changes the exit status and never decides a verdict.
#
# slog_redact: stdin to stdout. Since the post-M3 housekeeping (independent security review of PR #332/#333 redaction
# LOW-1 and LOW-2) it is the Python 3 program SLOG_REDACT_PY below, which replaced a tr | sed pipeline.
# It strips control characters, neutralizes a leading "::" (a workflow command), and replaces anything
# token-like: Authorization/Bearer/Basic values, cookie headers, JWTs, GitHub token prefixes,
# "token/secret/password/pass/pwd/key/cookie/session/sig/auth/code = value" pairs (also JSON keys and
# query parameters), and any other run of 40 or more letters, digits, + = _ / or -. A request path such
# as /v2/commands/submit-and-wait-for-transaction starts with / and has / and - in it, so it survives,
# and so does a lower-case dashed name. A 64-hex string (a Daml package id, useful and not secret) is
# kept on purpose. A header line that ends with a bare "Authorization:" or "Cookie:" redacts the next
# line. Every rule is listed in the program header.
# Since the PR #339 fixes (independent security review MEDIUM-1, LOW-1, LOW-2) a line longer than 4000 characters is cut
# and marked " [TRUNCATED n chars]", a path is judged per "/" segment, and an "Authorization:" value
# is redacted to the end of the line.
# Since the PR #340 review (independent security review LOW-A to LOW-D): "exit code: N" stays readable only for a numeric N
# (anything after it on the line is redacted), a token cut by the 4000-character limit is dropped
# whole, base64 that starts with "/" is judged as a whole run, and the key test is linear (look-ahead).
# SLOG_REDACT_PY holds the redactor program (see its header for every rule).
SLOG_REDACT_PY="$(cat <<'SLOG_REDACT_PY_EOF'
# SLOG_REDACT_PY: the sandbox-log redactor (slog_redact), stdin to stdout. Python 3 standard library
# only. Post-M3 housekeeping of independent security review of PR #332/#333 redaction LOW-1 and LOW-2: it keeps every rule of
# the earlier sed redactor and adds cookies, the code/auth/sig query parameters, the pass/pwd/key/
# session/sig/auth key names, and tokens split by "-" or "/" into runs shorter than 40 characters.
# Revised for independent security review of PR #339 MEDIUM-1, LOW-1, LOW-2 (see the notes marked "PR #339" below), and
# for the independent security reviewer's PR #340 review LOW-A, LOW-B, LOW-C (see the notes marked "PR #340" below).
#
# Line based, except for one multi-line rule (6): a header line that ends with a bare
# "Authorization:", "Proxy-Authorization:", "Cookie:" or "Set-Cookie:" (optionally followed by
# "Bearer", "Basic" or another auth scheme word) makes the value on the NEXT line secret, and that
# next line is redacted whole. A trailing CR (CRLF line endings) is ignored for this test.
#
# Rules, in order, for every line:
#   0. PR #339 MEDIUM-1: a line longer than MAX_LINE (4000) characters is cut to its first MAX_LINE
#      characters and gets the marker " [TRUNCATED <n> chars]" (n = characters removed). The removed
#      tail is never printed, so truncation fails closed, and every regex below sees at most 4000
#      characters per line. The marker is appended after redaction, so it stays visible.
#      PR #340 LOW-B1: if the cut falls inside a run of token characters (letters, digits and
#      + = _ / . ~ -), that whole trailing run is dropped too (and counted in n), so the first part of
#      a token that straddles column 4000 is never shown. Only fewer characters are ever printed.
#   1. Control characters are removed, except tab and newline.
#   2. A line starting with "::" gets a leading space, so GitHub never reads it as a workflow command.
#   3. Cookie headers: everything after "Cookie:" or "Set-Cookie:" (also as a JSON key) is redacted.
#   4. "Bearer", "Basic" or another scheme word after "Authorization:" / "Proxy-Authorization:":
#      everything from the scheme word to the end of the line is redacted (PR #339 LOW-2: a
#      multi-word value or a Negotiate token is redacted whole).
#   5. "Bearer <value>" and "Basic <value>" elsewhere, any case.
#   6. JWTs (eyJ...) and GitHub tokens (ghp_, gho_, ghu_, ghs_, ghr_, github_pat_).
#   7. key=value and key: value pairs, also quoted JSON keys and escaped JSON (\"key\":\"value\"), any
#      case, where the key contains token, secret, pass, pwd, cookie, session, key, sig, auth or
#      credential, or is code, auth or sig as a whole key or after "_" / "-" (so errorCode stays
#      readable, PR #339 LOW-2). "exit code: N" also stays readable, but only when the value is just
#      digits (PR #340 LOW-A: "exit code: 1 password=x" is redacted like any other pair). The key
#      must start at a boundary (?<![A-Za-z0-9_-]), which also makes the rule linear (PR #339
#      MEDIUM-1); PR #340 LOW-C made the key test itself linear with a look-ahead (see KEY). The value is a
#      double- or single-quoted string, or the rest of the line up to a quote, comma, semicolon, "&"
#      or a closing brace or bracket, so a multi-word value is redacted whole. A value that was
#      already redacted by an earlier rule is left as it is.
#   8. Long runs: a run of 40 or more characters from letters, digits, + = _ / -. A run that does not
#      start with "/" or "./" follows the earlier whole-run rule (see long_run). A run that starts with
#      "/" or "./" is a request or file path and is judged per "/"-separated segment (PR #339 LOW-1),
#      so a token that is one segment of a request path, or base64 that starts with "/", is redacted.
#      A segment is kept when it is shorter than 40 characters, is a 64-hex Daml package id, or is
#      path-like: no upper-case letter, no "+", not starting with "=" (base64 padding), and no
#      "-"-separated piece that mixes letters and digits. Otherwise it becomes [REDACTED-LONG].
#      PR #340 LOW-B2: when every segment was kept only because it is short, but the whole run mixes
#      upper-case letters, lower-case letters and digits and has no "-", it is base64 that starts
#      with "/" (for example /Ab12...Mn34Op/Qr56...Cd78) and the whole run is redacted.
import re
import sys

MAX_LINE = 4000
CTRL = {c for c in range(0x20) if c not in (0x09, 0x0A)} | {0x7F}
# KEY matches one whole key identifier (letters, digits, "_", "-") that starts at a boundary and is
# sensitive. PR #340 LOW-C: the earlier form, [A-Za-z0-9_-]*(?:token|...)[A-Za-z0-9_-]*, backtracked
# over every occurrence of a keyword inside the identifier and then over the whole tail each time,
# which is quadratic (4000 characters of "key" repeated took 0.28 s per line). Now two look-aheads
# decide "this identifier is sensitive" once (a lazy scan for a keyword, or the code/auth/sig form),
# and [A-Za-z0-9_-]+ then consumes the identifier; the matched text is the same as before. The
# look-aheads only run at an identifier start (the look-behind), so the cost is linear per line.
KEY = (r"(?<![A-Za-z0-9_-])(?:(?=[A-Za-z0-9_-]*?(?:token|secret|pass|pwd|cookie|session|key|sig|auth|credential))"
       r"|(?=(?:[A-Za-z0-9]+[_-])*(?:code|auth|sig)))[A-Za-z0-9_-]+")
RE_COOKIE = re.compile(r'((?:set-)?cookie\\?"?[ \t]*:[ \t]*).+', re.I)
RE_AUTHZ = re.compile(r'((?:proxy-)?authorization\\?"?[ \t]*:[ \t]*)(\S.*)$', re.I)
RE_BEARER = re.compile(r"(Bearer|Basic)[ \t]+[A-Za-z0-9._~+/=-]+", re.I)
RE_JWT = re.compile(r"eyJ[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]+){0,2}")
RE_GH = re.compile(r"(?:gh[pousr]_|github_pat_)[A-Za-z0-9_]{10,}")
RE_KV = re.compile(r"(" + KEY + r"""(?:\\?["'])?[ \t]*[=:][ \t]*)(\\["'](?:\\.|[^"'\\])*?\\["']|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^"'\r\n,;&}\]]+)""", re.I)
RE_RUN = re.compile(r"[A-Za-z0-9+=_/-]{40,}")
RE_HEX64 = re.compile(r"[0-9a-fA-F]{64}")
# TOKEN_CHARS: the characters rstrip removes from the cut end of a truncated line (rule 0). rstrip is linear;
# an end-anchored regex such as [..]+$ would be quadratic on a long run followed by one other character.
TOKEN_CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+=_/.~-"
RE_BARE_HEADER = re.compile(r"^\s*\"?(?:proxy-)?(?:authorization|(?:set-)?cookie)\"?[ \t]*:[ \t]*(?:[A-Za-z]+[ \t]*)?$", re.I)


def keep_piece(p):
    # True when a "/"-separated piece of a long run may stay readable.
    if len(p) < 40 or RE_HEX64.fullmatch(p):
        return True
    if p.startswith("=") or re.search(r"[A-Z]", p) or "+" in p:
        return False
    return not any(re.search(r"[A-Za-z]", x) and re.search(r"[0-9]", x) for x in p.split("-"))


def long_run(m):
    s = m.group(0)
    if RE_HEX64.fullmatch(s):
        return s
    path_like = s[0] in "/."
    if not path_like and ("/" in s or "-" in s):
        # Not a path: the earlier whole-run rule. It is kept only when it has no upper-case letter and
        # no "=" or "+", AND none of its "/"- or "-"-separated pieces mixes letters with digits
        # (aaaa1111bbbb-2222ccccdddd-... is a split token, submit-and-wait-for-transaction is a name).
        pieces = re.split(r"[/-]", s)
        mixed = any(re.search(r"[A-Za-z]", x) and re.search(r"[0-9]", x) for x in pieces)
        if not re.search(r"[A-Z]", s) and "=" not in s and "+" not in s and not mixed:
            return s
        return "[REDACTED-LONG]"
    if not path_like:
        return "[REDACTED-LONG]"
    # PR #339 LOW-1: a run that starts with "/" or "./" is a request or file path, judged per
    # "/"-separated segment, so a 40+ character token inside the path is redacted while ordinary
    # segments stay readable.
    segs = s.split("/")
    out = [seg if keep_piece(seg) else "[REDACTED-LONG]" for seg in segs]
    # PR #340 LOW-B2: every segment was short enough to keep, yet the run as a whole looks like
    # base64 that starts with "/": upper-case, lower-case and digits all present and no "-" (a request
    # path or file name with a dash is ordinary; random base64 has no dashes). Judge the whole run.
    if (all(a == b for a, b in zip(out, segs)) and not RE_HEX64.search(s) and "-" not in s
            and re.search(r"[A-Z]", s) and re.search(r"[a-z]", s) and re.search(r"[0-9]", s)):
        return "[REDACTED-LONG]"
    return "/".join(out)


def kv(m):
    value = m.group(2)
    # PR #339 LOW-2: "exit code: N" is a diagnostic, not a secret; leave it readable. PR #340 LOW-A:
    # only when the value is just digits. The unquoted value runs to the end of the line, so
    # "exit code: 1 password=x" has the value "1 password=x", which is NOT numeric and is redacted.
    if (re.search(r"\bexit[ \t]+$", m.string[: m.start()], re.I)
            and re.fullmatch(r"code", m.group(1).split("=")[0].split(":")[0].strip(), re.I)
            and re.fullmatch(r"[ \t]*[0-9]+[ \t]*", value)):
        return m.group(0)
    # An earlier rule already redacted this value (for example "[REDACTED-JWT]"): leave it as it is.
    # PR #340 LOW-C: this used value[:3], which can never equal the 9-character "[REDACTED", so the
    # check was dead code and produced "[REDACTED]]". startswith is the intended test.
    if value.startswith("[REDACTED"):
        return m.group(0)
    stripped = value.rstrip()
    tail = value[len(stripped):]
    # Keep the quotes around a quoted value, so JSON stays readable.
    for q in ('\\"', "\\'", '"', "'"):
        if len(stripped) >= 2 * len(q) and stripped.startswith(q) and stripped.endswith(q):
            return m.group(1) + q + "[REDACTED]" + q + tail
    return m.group(1) + "[REDACTED]" + tail


def redact_line(line):
    line = "".join(ch for ch in line if ord(ch) not in CTRL)
    if line.startswith("::"):
        line = " " + line
    line = RE_COOKIE.sub(lambda m: m.group(1) + "[REDACTED]", line)
    line = RE_AUTHZ.sub(lambda m: m.group(0) if m.group(2).startswith("[REDACTED") else m.group(1) + "[REDACTED]", line)
    line = RE_BEARER.sub(lambda m: m.group(1) + " [REDACTED]", line)
    line = RE_JWT.sub("[REDACTED-JWT]", line)
    line = RE_GH.sub("[REDACTED-GH-TOKEN]", line)
    line = RE_KV.sub(kv, line)
    return RE_RUN.sub(long_run, line)


def cap(line):
    # Rule 0. A CR that ends a CRLF line is not counted as content and is dropped here (rule 1 drops it too).
    body = line[:-1] if line.endswith("\r") else line
    if len(body) <= MAX_LINE:
        return body, ""
    # PR #340 LOW-B1: do not cut through the middle of a token. Drop the run of token characters (and
    # "." / "~", which Bearer and JWT values use) that ends at the cut, so a token that straddles column
    # 4000 is removed whole instead of leaving its first 10 to 30 characters visible. The partial
    # token is not shown, and the count in the marker includes the dropped run.
    kept = body[:MAX_LINE].rstrip(TOKEN_CHARS)
    # The marker is kept apart from the text, so no redaction rule can swallow it.
    return kept, " [TRUNCATED %d chars]" % (len(body) - len(kept))


def main():
    # Bytes that are not UTF-8 become U+FFFD; they are never dropped silently into raw form.
    data = sys.stdin.buffer.read().decode("utf-8", "replace")
    out = []
    hide_next = False
    for raw in data.split("\n"):
        line, marker = cap(raw)
        if hide_next and line.strip():
            indent = line[: len(line) - len(line.lstrip())]
            mb = re.match(r"[ \t]*(Bearer|Basic)[ \t]+", line, re.I)
            out.append(indent + (mb.group(1) + " " if mb else "") + "[REDACTED]" + marker)
            hide_next = False
            continue
        out.append(redact_line(line) + marker)
        if line.strip():
            hide_next = bool(RE_BARE_HEADER.match(line))
    sys.stdout.write("\n".join(out))


main()
SLOG_REDACT_PY_EOF
)"

# slog_redact: stdin to stdout, through the program above (python3 -I -B, standard library only).
# Fail-closed: if python3 is missing or the program fails, the function returns non-zero, and its
# callers print the result only as captured output, never the raw snapshot.
slog_redact() {
  python3 -I -B -c "$SLOG_REDACT_PY"
}

# slog_snapshot DIR OUT: copy the last 2000 lines of the newest DIR/cdx-sandbox-*/sandbox.log to OUT
# (written aside and renamed, so OUT is never half written). Silent when there is no log (yet).
slog_snapshot() {
  local d="$1" out="$2" f
  f="$(ls -t "$d"/cdx-sandbox-*/sandbox.log 2>/dev/null || true)"; f="${f%%$'\n'*}"
  [[ -n "$f" ]] || return 0
  if tail -n 2000 "$f" >"$out.new" 2>/dev/null && [[ -s "$out.new" ]]; then mv -f "$out.new" "$out"; fi
  return 0
}

# slog_print LABEL FILE: the diagnostic: the last 200 lines of the snapshot, then every ERROR,
# exception, "Caused by", LEDGER_API_INTERNAL_ERROR and stack-frame line of it with 3 lines of context
# (at most 120 lines), all redacted.
slog_print() {
  local label="$1" f="$2"
  if [[ ! -s "$f" ]]; then
    printf '==> %s: no sandbox log was captured (the sandbox never started or wrote nothing)\n' "$label" >&2
    return 0
  fi
  {
    printf '==> %s: sandbox log tail (last 200 lines, redacted)\n' "$label"
    tail -n 200 "$f" | slog_redact
    printf '==> %s: ERROR / exception lines with 3 lines of context (last 120 lines, redacted)\n' "$label"
    { grep -n -i -E -B3 -A3 'ERROR|Exception|Caused by|LEDGER_API_INTERNAL_ERROR|^[[:space:]]+at ' "$f" || true; } | tail -n 120 | slog_redact
    printf '==> %s: end of sandbox log\n' "$label"
  } >&2
}

# slog_run ACCEPT LABEL COMMAND...: reap_run with the capture above. ACCEPT is a space-separated list
# of exit statuses that need no diagnosis (for example "0", or "1" for a run that must fail). Returns
# the command's own exit status.
slog_run() {
  local accept="$1" label="$2" cap t watcher rc=0
  shift 2
  cap="$(mktemp -d "${TMPDIR:-/tmp}/cdx-slog-XXXXXX")" || die "slog: could not create a capture directory"
  t="$cap/t"
  mkdir -m 700 "$t" || die "slog: could not create $t"
  # The watcher stops by itself when this script is gone, and holds none of its stdio, so a step
  # that dies cannot leave the CI step waiting on it.
  ( while kill -0 $$ 2>/dev/null; do slog_snapshot "$t" "$cap/last.log" || true; sleep 0.2; done ) </dev/null >/dev/null 2>&1 &
  watcher=$!
  TMPDIR="$t" reap_run "$label" "$@" || rc=$?
  slog_snapshot "$t" "$cap/last.log" || true
  kill "$watcher" 2>/dev/null || true
  wait "$watcher" 2>/dev/null || true
  [[ " $accept " == *" $rc "* ]] || slog_print "$label" "$cap/last.log"
  rm -rf "$cap"
  return "$rc"
}

# reap_init_option_ok FILE: true when the workflow file sets the job container option "--init".
reap_init_option_ok() { grep -Eq '^[[:space:]]+options:[[:space:]]+--init([[:space:]]|$)' "$1"; }

# step_reap_selftest: no sandbox, no SDK. Every check has a planted-failure twin: the planted
# commands start a child and then never wait for it ("exec sleep" replaces bash, which was the
# only process that could have reaped it), so a reap_run that is a no-op would fail this test.
step_reap_selftest() {
  local rc work p out
  # Clean command that waits for its child: passes, and its exit status is passed through.
  rc=0; (reap_run selftest-clean bash -c 'sleep 0.3 & wait') >/dev/null 2>&1 || rc=$?
  [[ "$rc" -eq 0 ]] || die "reap-selftest: a command that reaps its child must pass (got ${rc})"
  rc=0; (reap_run selftest-status bash -c 'exit 7') >/dev/null 2>&1 || rc=$?
  [[ "$rc" -eq 7 ]] || die "reap-selftest: the command's exit status must pass through (expected 7, got ${rc})"
  # Planted failure 1: a child exits at 0.1 s and its parent never waits, for 1.5 s.
  rc=0; (reap_run selftest-planted bash -c 'sleep 0.1 & exec sleep 1.5') >/dev/null 2>&1 || rc=$?
  [[ "$rc" -ne 0 ]] || die "reap-selftest: a planted unreaped child was not detected while the command ran"
  # Planted failure 2: a leftover zombie in the group after the exit (what a bare container keeps).
  # The group scan is replaced by a stub that reports one, inside this subshell only.
  rc=0; (reap_scan_group() { printf '99999 planted\n'; }; reap_run selftest-leftover bash -c 'exit 0') >/dev/null 2>&1 || rc=$?
  [[ "$rc" -ne 0 ]] || die "reap-selftest: a planted leftover zombie in the group was not detected"
  # The real scanners see a real zombie (the same planted command, sampled by hand).
  setsid bash -c 'sleep 0.1 & exec sleep 3' &
  p=$!
  sleep 1
  out="$(reap_scan_children "$p")"
  [[ -n "$out" ]] || { kill "$p" 2>/dev/null || true; die "reap-selftest: reap_scan_children did not see a real zombie child"; }
  out="$(reap_scan_group "$p")"
  kill "$p" 2>/dev/null || true
  wait "$p" 2>/dev/null || true
  [[ -n "$out" ]] || die "reap-selftest: reap_scan_group did not see a real zombie in the group"
  # The bare-container job must keep running under an init process. Twin: the same file without the option.
  reap_init_option_ok .github/workflows/quickstart-verify.yml || die "reap-selftest: .github/workflows/quickstart-verify.yml must set container options: --init"
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-reap-selftest-XXXXXX")"
  grep -v -E '^[[:space:]]+options:[[:space:]]+--init' .github/workflows/quickstart-verify.yml >"$work/no-init.yml" || true
  if reap_init_option_ok "$work/no-init.yml"; then rm -rf "$work"; die "reap-selftest: the --init check accepted a workflow without the option"; fi
  rm -rf "$work"
  log "reap-selftest PASS"
}

# step_corpus_golden: for every corpus case run cdx test --golden twice,
# each in a fresh sandbox, writing a normalized report each time. Fails on a
# non-zero exit (a golden mismatch is exit 1), on two reports that differ
# (E2-RUN2), or on a report that is not byte-equal to the golden. Then the
# orphan check. No case may be skipped.
step_corpus_golden() {
  local c d sc g bin dpm work r1 r2 rc base spec want plant name n=0 reports=()
  export DPM_AUTO_INSTALL=false
  dpm="$(dpm_bin)"
  [[ -x "$dpm" ]] || die "corpus-golden: the pinned dpm is not executable at ${dpm}; run dpm-cli first (a failure, not a skip)"
  export CDX_DPM="$dpm"
  bin="$(e2_cdx_bin)"
  if [[ -z "${CDX_BIN:-}" ]]; then
    command -v go >/dev/null || die "corpus-golden: go is not on PATH, cannot build cdx"
    mkdir -p "$TOOLS_DIR/bin"
    go build -o "$bin" ./cmd/cdx || die "corpus-golden: go build ./cmd/cdx failed"
  fi
  [[ -x "$bin" ]] || die "corpus-golden: cdx binary is not executable (${bin})"
  work="$(mktemp -d "${CDX_E2_WORKDIR:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}}/cdx-corpus-XXXXXX")"
  base="$(orphan_baseline)"
  for spec in "${CORPUS_RUNS[@]}"; do
    IFS='|' read -r c name want plant <<<"$spec"
    d="${CDX_CORPUS_DIR:-$ROOT/corpus}/$c"
    sc="$d/$name.scenario.yaml"
    [[ -f "$sc" ]] || die "corpus-golden: scenario file is missing (${sc})"
    if [[ "$want" == 5 ]]; then
      # C-12 (row C12-1): the planted any-party reader must be refused
      # with exit 5 and OBSERVER-RIGHTS, and no report may be written.
      r1="$work/$name.planted.json"
      log "corpus-golden: $name: planted any-party reader ${plant} (fresh sandbox, expect exit 5)"
      rc=0; slog_run "5" "corpus-golden $name planted" "$bin" test --plant-any-party-reader "$plant" --report "$r1" "$sc" 2>"$work/$name.planted.err" || rc=$?
      cat "$work/$name.planted.err" >&2
      [[ "$rc" -eq 5 ]] || die "corpus-golden: $name planted exited ${rc}, want 5 (OBSERVER-RIGHTS)"
      grep -q 'OBSERVER-RIGHTS: observer refused' "$work/$name.planted.err" || die "corpus-golden: $name planted: no OBSERVER-RIGHTS refusal line"
      [[ ! -e "$r1" ]] || die "corpus-golden: $name planted wrote a report; a refused run must not"
      log "corpus-golden: $name planted PASS (exit 5, OBSERVER-RIGHTS, no report)"
      n=$((n + 1)); continue
    fi
    g="$d/$name.normalized.golden.json"
    [[ -s "$g" ]] || die "corpus-golden: golden is missing or empty (${g})"
    r1="$work/$name.run1.json"
    r2="$work/$name.run2.json"
    log "corpus-golden: $name: run 1 of 2 (fresh sandbox, expect exit ${want})"
    rc=0; slog_run "$want" "corpus-golden $name run 1" "$bin" test --golden "$g" --report "$r1" "$sc" || rc=$?
    [[ "$rc" -eq "$want" ]] || die "corpus-golden: $name run 1 exited ${rc}, want ${want} (1 can also mean the report differs from the golden)"
    log "corpus-golden: $name: run 2 of 2 (fresh sandbox)"
    rc=0; slog_run "$want" "corpus-golden $name run 2" "$bin" test --golden "$g" --report "$r2" "$sc" || rc=$?
    [[ "$rc" -eq "$want" ]] || die "corpus-golden: $name run 2 exited ${rc}, want ${want}"
    [[ -s "$r1" && -s "$r2" ]] || die "corpus-golden: $name wrote no report"
    cmp -s "$r1" "$r2" || { cmp "$r1" "$r2" >&2 || true; die "corpus-golden: $name: the two normalized reports differ (E2-RUN2 FAIL)"; }
    cmp -s "$r1" "$g" || { cmp "$r1" "$g" >&2 || true; die "corpus-golden: $name: report does not match the golden"; }
    reports+=("$r1")
    log "corpus-golden: $name PASS (exit ${want}, run1 == run2 == golden)"
    n=$((n + 1))
  done
  [[ "$n" -eq "${#CORPUS_RUNS[@]}" ]] || die "corpus-golden: made ${n} runs, want ${#CORPUS_RUNS[@]}"
  # The M2 "zero unexplained mismatches" gate on every report.
  check_reports "${reports[@]}" || die "corpus-golden: CheckReport refused a corpus report (unexplained CDX-W-DERIVED-MISMATCH or invalid report)"
  log "corpus-golden: CheckReport PASS (${#reports[@]} reports)"
  orphan_check "$base"
  rm -f "$base"
  log "corpus-golden PASS (${n} runs)"
}

# step_corpus_selftest: stub cdx, no sandbox. Covers a pass, a golden
# mismatch, a flaky second run, a missing case, and the orphan check on a
# fake leftover process.
step_corpus_selftest() {
  local work rc fake cdir
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-corpus-selftest-XXXXXX")"
  cdir="$work/corpus"
  local c
  local spec name want plant
  for spec in "${CORPUS_RUNS[@]}"; do
    IFS='|' read -r c name want plant <<<"$spec"
    mkdir -p "$cdir/$c"
    printf 'name: %s\n' "$name" >"$cdir/$c/$name.scenario.yaml"
    [[ "$want" == 5 ]] && continue
    printf '{"schema":"cdx.report.v1","case":"%s"}\n' "$name" >"$cdir/$c/$name.normalized.golden.json"
    printf '%s\n' "$want" >"$cdir/$c/$name.normalized.golden.json.exit"
  done
  : >"$work/clean.json"
  # check_reports is stubbed for the corpus loop; the real gate is the
  # negative self-test at the end of this step.
  printf '#!/usr/bin/env bash\nexit 0\n' >"$work/ok-check"; chmod +x "$work/ok-check"
  # stub cdx: copies the golden to --report; STUB_MODE=bad appends a byte on any
  # run, STUB_MODE=flaky only on the second run of a case.
  cat >"$work/stub-cdx" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
shift
golden=""; report=""; sc=""; plant=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --golden) golden="$2"; shift 2 ;;
    --report) report="$2"; shift 2 ;;
    --plant-any-party-reader) plant="$2"; shift 2 ;;
    *) sc="$1"; shift ;;
  esac
done
if [[ -n "$plant" ]]; then
  case "${STUB_MODE:-ok}" in
    # wrong-exit answers the planted run like planted-ok (independent security review of PR #309
    # LOW-1), so that mode fails on the per-case exit comparison alone.
    planted-ok|wrong-exit) echo "cdx: test: OBSERVER-RIGHTS: observer refused: stub" >&2; exit 5 ;;
    *) cp -- "$STUB_DIR/clean.json" "$report"; exit 0 ;;
  esac
fi
cp -- "$golden" "$report"
want="$(cat "$golden.exit" 2>/dev/null || echo 0)"
[[ "${STUB_MODE:-ok}" == wrong-exit ]] && want=0
case "${STUB_MODE:-ok}" in ok|planted-ok|wrong-exit) exit "$want" ;; esac
case "${STUB_MODE:-ok}" in
  bad) printf 'x' >>"$report"; exit 1 ;;
  flaky) n="$STUB_DIR/$(basename "$sc").n"; if [[ -f "$n" ]]; then printf 'x' >>"$report"; else : >"$n"; fi ;;
esac
exit 0
EOF
  chmod +x "$work/stub-cdx"
  local dpm_stub; dpm_stub="$(TOOLS_DIR="$work/tools" dpm_bin)"
  mkdir -p "$(dirname "$dpm_stub")"; printf '#!/usr/bin/env bash\nexit 0\n' >"$dpm_stub"; chmod +x "$dpm_stub"
  run_corpus() { ( export CDX_BIN="$work/stub-cdx" CDX_CHECKREPORT="${CDX_CHECKREPORT_RUN:-$work/ok-check}" CDX_CORPUS_DIR="$cdir" CDX_E2_WORKDIR="$work" TOOLS_DIR="$work/tools" STUB_DIR="$work" ORPHAN_WAIT=1 STUB_MODE="$1" CDX_ORPHAN_PATTERN="canton-selftest-fake"; step_corpus_golden ) >"$work/last.log" 2>&1; }
  rc=0; run_corpus planted-ok || rc=$?
  [[ "$rc" -eq 0 ]] || { cat "$work/last.log" >&2; die "corpus-selftest: matching reports: expected 0, got ${rc}"; }
  # A planted C-12 run that is not refused (exit 0 with a report) must fail.
  rc=0; run_corpus ok || rc=$?
  [[ "$rc" -ne 0 ]] || die "corpus-selftest: a planted any-party reader that is not refused must fail"
  # A wrong exit code (the C-11 mutant exiting 0) must fail.
  rc=0; run_corpus wrong-exit || rc=$?
  [[ "$rc" -ne 0 ]] || die "corpus-selftest: a wrong per-case exit code must fail"
  # A CheckReport refusal (an unlisted mismatch) must fail the step.
  printf '#!/usr/bin/env bash\nexit 1\n' >"$work/bad-check"; chmod +x "$work/bad-check"
  rc=0; CDX_CHECKREPORT_RUN="$work/bad-check" run_corpus planted-ok || rc=$?
  [[ "$rc" -ne 0 ]] || die "corpus-selftest: a CheckReport refusal must fail corpus-golden"
  rc=0; run_corpus bad || rc=$?
  [[ "$rc" -ne 0 ]] || die "corpus-selftest: a golden mismatch must fail"
  rm -f "$work"/*.n
  rc=0; run_corpus flaky || rc=$?
  [[ "$rc" -ne 0 ]] || die "corpus-selftest: reports that differ between runs must fail (E2-RUN2)"
  rm -rf "$cdir/c10-propose-accept"
  rc=0; run_corpus planted-ok || rc=$?
  [[ "$rc" -ne 0 ]] || die "corpus-selftest: a missing case must fail, not skip"
  # orphan check: a leftover process whose command line says canton must fail.
  export CDX_ORPHAN_PATTERN="canton-selftest-fake"
  local base; base="$(orphan_baseline)"
  bash -c 'exec -a "java -jar canton-selftest-fake" sleep 60' &
  fake=$!
  sleep 0.3
  rc=0; (ORPHAN_WAIT=1 orphan_check "$base") >/dev/null 2>&1 || rc=$?
  [[ "$rc" -ne 0 ]] || { kill "$fake" 2>/dev/null || true; die "corpus-selftest: orphan check missed a leftover canton process"; }
  kill "$fake" 2>/dev/null || true; wait "$fake" 2>/dev/null || true
  rc=0; (ORPHAN_WAIT=3 orphan_check "$base") >/dev/null 2>&1 || rc=$?
  [[ "$rc" -eq 0 ]] || die "corpus-selftest: orphan check failed after the leftover process was killed"
  unset CDX_ORPHAN_PATTERN
  # Negative self-test of the real CheckReport gate (issue #292 slice 3):
  # the committed clean report passes, the planted unexplained mismatch
  # report must fail.
  check_reports "$ROOT/internal/evaluate/testdata/report-clean.json" >/dev/null || die "corpus-selftest: CheckReport refused the clean report"
  rc=0; check_reports "$ROOT/internal/evaluate/testdata/report-planted-mismatch.json" >/dev/null 2>&1 || rc=$?
  [[ "$rc" -ne 0 ]] || die "corpus-selftest: CheckReport passed a planted CDX-W-DERIVED-MISMATCH report"
  rm -rf "$work" "$base"
  log "corpus-selftest PASS"
}

# ---- cdx matrix (#293, M2-X7) ----------------------------------------------

# MATRIX_RUNS lists every live cdx matrix run of matrix-golden, one
# "<case dir>|<scenario name>|<golden suffix>|<expected exit>|<extra flags>"
# entry each. The goldens are corpus/<case>/<scenario>.<suffix>.golden.txt and
# were written from the oracle of docs/design/m2-cdx-matrix.md section 5 before
# any live run (spec-first). Exit 0 is agreement; the hidden-bob row is the live
# disagreement twin (--plant-hide-observed Bob drops Bob's observed events, so
# the derived witness disagrees: inconclusive (DERIVED-MISMATCH)*, exit 1).
MATRIX_RUNS=(
  "c01-create-observers|c01-create-observers|matrix|0|"
  "c01-create-observers|c01-create-observers|matrix-derived|0|--derived"
  "c01-create-observers|c01-create-observers|matrix-hidden-bob|1|--plant-hide-observed Bob"
  "c11-mutation|c11-mutation|matrix|0|"
  "c11-mutation|c11-mutation|matrix-derived|0|--derived"
  "c11-mutation|c11-mutation-mutant|matrix|0|"
)

# step_matrix_golden: run every MATRIX_RUNS entry once in a fresh sandbox,
# require the expected exit code and a byte-for-byte match of standard output
# with the spec-first golden. A missing golden is a failure, never a skip.
step_matrix_golden() {
  local c d sc g bin dpm work rc spec name suffix want extra out base n=0
  export DPM_AUTO_INSTALL=false
  bin="$(e2_cdx_bin)"
  if [[ -z "${CDX_BIN:-}" ]]; then
    dpm="$(dpm_bin)"
    [[ -x "$dpm" ]] || die "matrix-golden: the pinned dpm is not executable at ${dpm}; run dpm-cli first (a failure, not a skip)"
    export CDX_DPM="$dpm"
    command -v go >/dev/null || die "matrix-golden: go is not on PATH, cannot build cdx"
    mkdir -p "$TOOLS_DIR/bin"
    go build -o "$bin" ./cmd/cdx || die "matrix-golden: go build ./cmd/cdx failed"
  fi
  [[ -x "$bin" ]] || die "matrix-golden: cdx binary is not executable (${bin})"
  work="$(mktemp -d "${CDX_E2_WORKDIR:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}}/cdx-matrix-XXXXXX")"
  # Orphan baseline before the first matrix run (independent security review of PR #310 LOW-2):
  # corpus-golden checks for leftovers before matrix-golden starts, so a
  # process that escapes its process group during a matrix run (a
  # setsid-daemonized dpm, canton or java) needs this check of its own.
  base="$(orphan_baseline)"
  for spec in "${MATRIX_RUNS[@]}"; do
    IFS='|' read -r c name suffix want extra <<<"$spec"
    d="${CDX_CORPUS_DIR:-$ROOT/corpus}/$c"
    sc="$d/$name.scenario.yaml"
    g="$d/$name.$suffix.golden.txt"
    [[ -f "$sc" ]] || die "matrix-golden: scenario file is missing (${sc})"
    [[ -s "$g" ]] || die "matrix-golden: golden is missing or empty (${g})"
    out="$work/$name.$suffix.txt"
    log "matrix-golden: $name $suffix (fresh sandbox, expect exit ${want})"
    rc=0
    # flags is extra split on spaces into zero or more flag words (ci.sh may
    # run with a narrowed IFS, so the split is explicit).
    local -a flags=()
    IFS=' ' read -r -a flags <<<"$extra"
    reap_run "matrix-golden $name $suffix" "$bin" matrix "${flags[@]}" "$sc" >"$out" || rc=$?
    [[ "$rc" -eq "$want" ]] || { cat "$out" >&2; die "matrix-golden: $name $suffix exited ${rc}, want ${want}"; }
    cmp -s "$out" "$g" || { diff -u "$g" "$out" >&2 || true; die "matrix-golden: $name $suffix: output does not match the golden ${g}"; }
    log "matrix-golden: $name $suffix PASS (exit ${want}, output == golden)"
    n=$((n + 1))
  done
  [[ "$n" -eq "${#MATRIX_RUNS[@]}" ]] || die "matrix-golden: made ${n} runs, want ${#MATRIX_RUNS[@]}"
  orphan_check "$base"
  rm -f "$base"
  rm -rf "$work"
  log "matrix-golden PASS (${n} runs)"
}

# step_matrix_selftest: stub cdx, no sandbox. The gate must pass a stub that
# prints the golden with the right exit, and must fail on a golden mismatch, a
# wrong exit code, and a missing golden (negative self-tests, issue #293).
step_matrix_selftest() {
  local work cdir rc spec c name suffix want extra
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-matrix-selftest-XXXXXX")"
  cdir="$work/corpus"
  for spec in "${MATRIX_RUNS[@]}"; do
    IFS='|' read -r c name suffix want extra <<<"$spec"
    mkdir -p "$cdir/$c"
    printf 'name: %s\n' "$name" >"$cdir/$c/$name.scenario.yaml"
    printf 'matrix %s %s\n' "$name" "$suffix" >"$cdir/$c/$name.$suffix.golden.txt"
    # The stub prints this separate fixture, never the golden itself, so the
    # missing-golden case below fails only because of the gate's own
    # [[ -s "$g" ]] check (independent security review of PR #310 LOW-1).
    printf 'matrix %s %s\n' "$name" "$suffix" >"$cdir/$c/$name.$suffix.fixture.txt"
    printf '%s\n' "$want" >"$cdir/$c/$name.$suffix.exit"
  done
  # stub cdx: "matrix [flags] SCENARIO"; maps the flags to the golden suffix,
  # prints that suffix's fixture (byte-equal to the golden) and exits with its
  # exit code. STUB_MODE=bad appends a
  # byte; STUB_MODE=wrong-exit exits 0 on every run.
  cat >"$work/stub-cdx" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
shift
suffix=matrix; sc=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --derived) suffix=matrix-derived; shift ;;
    --plant-hide-observed) suffix=matrix-hidden-bob; shift 2 ;;
    *) sc="$1"; shift ;;
  esac
done
base="${sc%.scenario.yaml}"
# STUB_MODE=host-process (M3 S6a, independent security review of PR #311 LOW-2): once, start a detached process whose
# command line looks like a java/canton process to the default orphan pattern, AFTER the baseline
# was taken (this stub runs after it). The ok case must still pass, which proves it matches only
# CDX_ORPHAN_PATTERN="canton-selftest-fake" and does not depend on the host process list.
if [[ "${STUB_MODE:-ok}" == host-process && ! -e "${STUB_DIR:?}/host-process.pid" ]]; then
  setsid bash -c 'exec -a "java -jar canton-open-source-matrix-selftest-host" sleep 60' </dev/null >/dev/null 2>&1 &
  printf '%s\n' "$!" >"${STUB_DIR:?}/host-process.pid"
  sleep 0.3
fi
cat -- "$base.$suffix.fixture.txt"
[[ "${STUB_MODE:-ok}" == bad ]] && printf 'x'
[[ "${STUB_MODE:-ok}" == wrong-exit ]] && exit 0
exit "$(cat "$base.$suffix.exit")"
EOF
  chmod +x "$work/stub-cdx"
  # run_matrix MODE: one stub run of step_matrix_golden in a subshell. M3 S6a (independent security review of PR #311 LOW-1):
  # TMPDIR="$work" makes the orphan baseline that step_matrix_golden takes (orphan_baseline writes
  # "${TMPDIR:-/tmp}/cdx-orphan-XXXXXX") land inside this selftest's own work directory, and the EXIT
  # trap of the subshell removes every such baseline file when the run ends, also when the run dies
  # early (the three negative cases). Before, those baselines were left in the shared /tmp.
  # M3 S6a (independent security review of PR #311 LOW-2): CDX_ORPHAN_PATTERN and ORPHAN_WAIT are set as run_corpus does,
  # so the ok case only sees processes named "canton-selftest-fake" and a busy host cannot fail it.
  run_matrix() {
    ( export CDX_BIN="$work/stub-cdx" CDX_CORPUS_DIR="$cdir" CDX_E2_WORKDIR="$work" TOOLS_DIR="$work/tools" STUB_MODE="$1"
      export TMPDIR="$work" CDX_ORPHAN_PATTERN="canton-selftest-fake" ORPHAN_WAIT=1 STUB_DIR="$work"
      # The path is expanded now (printf %q), not when the trap runs: die exits from inside
      # step_matrix_golden, whose own local "work" would otherwise shadow this work directory.
      # shellcheck disable=SC2064
      trap "rm -f -- $(printf '%q' "$work")"/cdx-orphan-* EXIT
      step_matrix_golden ) >"$work/last.log" 2>&1
  }
  # matrix_no_baseline_left LABEL: the work directory must hold no cdx-orphan-* baseline after a run.
  # Only this private work directory is inspected, never the shared /tmp (which other runs touch).
  matrix_no_baseline_left() {
    local left
    left="$(find "$work" -maxdepth 1 -name 'cdx-orphan-*' -print)"
    [[ -z "$left" ]] || die "matrix-selftest: the $1 run left an orphan baseline in the work dir: ${left//$'\n'/ }"
  }
  rc=0; run_matrix ok || rc=$?
  [[ "$rc" -eq 0 ]] || { cat "$work/last.log" >&2; die "matrix-selftest: matching output: expected 0, got ${rc}"; }
  matrix_no_baseline_left ok
  # Host-process isolation (independent security review of PR #311 LOW-2): with a java/canton-looking process started
  # during the run, the ok case must still pass and must still report the orphan check passed.
  rc=0; run_matrix host-process || rc=$?
  if [[ -s "$work/host-process.pid" ]]; then kill "$(cat "$work/host-process.pid")" 2>/dev/null || true; else die "matrix-selftest: the stub did not start the host-process probe"; fi
  [[ "$rc" -eq 0 ]] || { cat "$work/last.log" >&2; die "matrix-selftest: a java/canton-looking process on the host made the ok case fail (exit ${rc}); the ok case must not read the host process list"; }
  grep -q 'orphan-check PASS' "$work/last.log" || { cat "$work/last.log" >&2; die "matrix-selftest: the host-process run did not reach the orphan check"; }
  matrix_no_baseline_left host-process
  rc=0; run_matrix bad || rc=$?
  [[ "$rc" -ne 0 ]] || die "matrix-selftest: a golden mismatch must fail"
  grep -q 'does not match the golden' "$work/last.log" || die "matrix-selftest: the mismatch failure did not name the golden"
  matrix_no_baseline_left mismatch
  rc=0; run_matrix wrong-exit || rc=$?
  [[ "$rc" -ne 0 ]] || die "matrix-selftest: a wrong exit code (the disagreement twin exiting 0) must fail"
  grep -q 'exited 0, want 1' "$work/last.log" || die "matrix-selftest: the wrong-exit failure was not the exit comparison"
  matrix_no_baseline_left wrong-exit
  rm -f "$cdir/c11-mutation/c11-mutation.matrix-derived.golden.txt"
  rc=0; run_matrix ok || rc=$?
  [[ "$rc" -ne 0 ]] || die "matrix-selftest: a missing golden must fail, not skip"
  grep -q 'golden is missing or empty' "$work/last.log" || { cat "$work/last.log" >&2; die "matrix-selftest: the missing-golden failure was not the empty-golden check"; }
  matrix_no_baseline_left missing-golden
  rm -rf "$work"
  log "matrix-selftest PASS"
}

# ---- scaffold check (M3 S2): projects made by cdx new must build and pass ----
#
# Why this exists. "cdx new" (M3 S1) writes a Daml project from an embedded template. Its Go tests
# prove the files are written; only the pinned dpm and the pinned SDK can prove that what it writes
# builds, that its Daml Script test passes, and that its scenario passes under "cdx test" in a real
# sandbox. scaffold-check does that for every template, in the existing sdk job (same JDK, same
# JAVA_TOOL_OPTIONS, same pinned dpm), and runs one planted failing twin: a generated project whose
# scenario was changed so that one assertion must fail. The twin has to make "cdx test" exit exactly
# 1 (assertion failed): not 0 (the check cannot fail), not 4 (invalid input) and not 2 or 10
# (environment or crash). scaffold-selftest proves the harness itself without dpm, java or a sandbox.
#
# Safety rules of this block: every project is generated inside one fresh mktemp -d directory that
# is removed by an EXIT trap (and its removal is checked); DPM_AUTO_INSTALL is forced to false;
# JAVA_TOOL_OPTIONS is read and never changed (the step fails closed without the J4S flag); there is
# no network access of its own and no token of any kind; the sandbox auth stays off (cdx test default).
# BEGIN scaffold-check

# SCAFFOLD_TEMPLATES lists every template "cdx new" offers (docs/cdx-new.md). A new template must
# be added here, or scaffold-selftest fails when it compares this list with "cdx new --help".
SCAFFOLD_TEMPLATES=(basic multi-party)

# scaffold_assert_env: force DPM_AUTO_INSTALL=false (dpm must never fetch an SDK during the check)
# and require the J4S hardening flag in the inherited JAVA_TOOL_OPTIONS (I-3). The variable is only
# read here: the sdk job's workflow-level value is what the JVMs started by dpm and cdx see.
scaffold_assert_env() {
  export DPM_AUTO_INSTALL=false
  case " ${JAVA_TOOL_OPTIONS-} " in
    *" -XX:-UseBASE64Intrinsics "*) ;;
    *) die "scaffold-check: JAVA_TOOL_OPTIONS is missing -XX:-UseBASE64Intrinsics (the Java4Shell flag must be inherited)" ;;
  esac
}

# scaffold_plant_failure SCENARIO: turn a generated basic scenario into the failing twin. The
# create step is signed by Alice, and its authorizers expectation names exactly Alice (the only
# unquoted "- Alice" at ten spaces of indent). The twin expects exactly Bob instead, so the
# assertion must fail. The count is checked before and after: a template change that moves the line
# fails here with a clear message, instead of leaving a twin that no longer plants anything.
scaffold_plant_failure() {
  local f="$1" n
  n="$(grep -c '^          - Alice$' "$f" || true)"
  [[ "$n" -eq 1 ]] || die "scaffold-check: the basic scenario has ${n} authorizer lines to change, want 1 (did the template change? update the planted twin)"
  sed 's/^          - Alice$/          - Bob/' "$f" >"$f.planted" || die "scaffold-check: could not write the planted scenario"
  mv -- "$f.planted" "$f"
  n="$(grep -c '^          - Bob$' "$f" || true)"
  [[ "$n" -eq 1 ]] || die "scaffold-check: the planted scenario has ${n} changed lines, want 1"
}

# scaffold_check_run BIN DPM WORK: the body of scaffold-check. BIN is the cdx binary, DPM the pinned
# dpm, WORK an empty directory that the caller removes. For each template: cdx new, dpm build,
# dpm test (at least one passed test, as in corpus-test) and cdx test of the generated scenario
# (through reap_run, which also fails on a defunct child). Then the planted twin must exit exactly 1.
# Every command is checked explicitly: the caller runs this in a subshell where set -e is not active.
scaffold_check_run() {
  local bin="$1" dpm="$2" work="$3" t proj out rc=0 twin="ci-twin"
  scaffold_assert_env
  for t in "${SCAFFOLD_TEMPLATES[@]}"; do
    proj="ci-${t}"
    log "scaffold-check: $t: cdx new"
    (cd "$work" && "$bin" new --template "$t" "$proj" >/dev/null) || die "scaffold-check: cdx new --template $t failed"
    [[ -f "$work/$proj/daml.yaml" && -f "$work/$proj/scenarios/main.scenario.yaml" ]] || die "scaffold-check: $t: the generated project lacks daml.yaml or scenarios/main.scenario.yaml"
    log "scaffold-check: $t: dpm build"
    (cd "$work/$proj" && "$dpm" build) || die "scaffold-check: dpm build failed in the generated $t project"
    log "scaffold-check: $t: dpm test"
    out="$(cd "$work/$proj" && "$dpm" test 2>&1)" || { printf '%s\n' "$out" >&2; die "scaffold-check: dpm test failed in the generated $t project"; }
    printf '%s\n' "$out" >&2
    # dpm test can exit 0 with no test run; require at least one passed test.
    grep -Eq '[1-9][0-9]* (test )?passed' <<<"$out" || die "scaffold-check: dpm test in the generated $t project reported no passed test"
    # M3-X2 (S12 follow-up): "cdx test" runs TWICE on the generated project, each time on its own
    # fresh sandbox, and each run writes its normalized report with --report. Both runs must exit 0,
    # both reports must be non-empty, and the two normalized reports must be byte-identical (cmp),
    # as corpus-golden already requires for the corpus cases. The reports live in WORK, outside the
    # generated project, so they cannot change what the project holds.
    r1="$work/$proj.run1.normalized.json"
    r2="$work/$proj.run2.normalized.json"
    log "scaffold-check: $t: cdx test, run 1 of 2"
    rc=0; (cd "$work/$proj" && reap_run "scaffold-check $t run 1" "$bin" test --report "$r1" scenarios/main.scenario.yaml) || rc=$?
    [[ "$rc" -eq 0 ]] || die "scaffold-check: cdx test failed on the generated $t project (run 1 exited ${rc})"
    log "scaffold-check: $t: cdx test, run 2 of 2 (fresh sandbox)"
    rc=0; (cd "$work/$proj" && reap_run "scaffold-check $t run 2" "$bin" test --report "$r2" scenarios/main.scenario.yaml) || rc=$?
    [[ "$rc" -eq 0 ]] || die "scaffold-check: cdx test failed on the generated $t project (run 2 exited ${rc})"
    [[ -s "$r1" && -s "$r2" ]] || die "scaffold-check: $t: cdx test wrote no normalized report"
    cmp -s "$r1" "$r2" || { cmp "$r1" "$r2" >&2 || true; die "scaffold-check: $t: the two normalized reports differ"; }
    log "scaffold-check: $t: the two normalized reports are byte-identical"
    rc=0
  done
  # Planted failing twin: a fresh basic project (which just passed unchanged above) with one
  # assertion made false. It runs without reap_run so that the exit status is cdx's own.
  log "scaffold-check: twin: cdx new, plant a failing assertion, cdx test (expect exit 1)"
  (cd "$work" && "$bin" new --template basic "$twin" >/dev/null) || die "scaffold-check: cdx new for the twin failed"
  scaffold_plant_failure "$work/$twin/scenarios/main.scenario.yaml"
  (cd "$work/$twin" && "$bin" test scenarios/main.scenario.yaml) || rc=$?
  [[ "$rc" -eq 1 ]] || die "scaffold-check: the planted failing scenario exited ${rc}, want exactly 1 (0 would mean the check cannot fail; 4 invalid input; 2 environment; 10 crash)"
  log "scaffold-check: twin PASS (exit 1)"
  return 0
}

# scaffold_with_workdir CMD [ARG...]: run "CMD ARG... WORK" with WORK a fresh mktemp -d directory
# under CDX_SCAFFOLD_WORKDIR, RUNNER_TEMP or TMPDIR. The command runs in a subshell whose EXIT trap
# removes WORK, however the command ends. Afterwards the directory must be gone, or this fails: that
# is the proof that the trap ran. The command's exit status is returned unchanged.
scaffold_with_workdir() {
  local work rc=0
  work="$(mktemp -d "${CDX_SCAFFOLD_WORKDIR:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}}/cdx-scaffold-XXXXXX")" || die "scaffold-check: mktemp -d failed"
  ( trap 'rm -rf -- "$work"' EXIT; "$@" "$work" ) || rc=$?
  if [[ -e "$work" ]]; then
    rm -rf -- "$work"
    die "scaffold-check: the temporary directory was not removed on exit"
  fi
  return "$rc"
}

# step_scaffold_check: the live check, run by the sdk job after dpm-cli and sdk-install.
step_scaffold_check() {
  local bin dpm rc=0
  scaffold_assert_env
  assert_dpm_cli
  dpm="$(dpm_bin)"
  [[ -x "$dpm" ]] || die "scaffold-check: the pinned dpm is not executable at ${dpm}; run dpm-cli first (a failure, not a skip)"
  # cdx test starts its own sandbox through dpm and finds the pinned dpm only through CDX_DPM.
  export CDX_DPM="$dpm"
  bin="$(e2_cdx_bin)"
  if [[ -z "${CDX_BIN:-}" ]]; then
    command -v go >/dev/null || die "scaffold-check: go is not on PATH, cannot build cdx"
    mkdir -p "$TOOLS_DIR/bin"
    go build -o "$bin" ./cmd/cdx || die "scaffold-check: go build ./cmd/cdx failed"
  fi
  [[ -x "$bin" ]] || die "scaffold-check: cdx binary is not executable (${bin})"
  scaffold_with_workdir scaffold_check_run "$bin" "$dpm" || rc=$?
  [[ "$rc" -eq 0 ]] || exit "$rc"
  log "scaffold-check PASS (${#SCAFFOLD_TEMPLATES[@]} templates and the failing twin)"
}

# scaffold_job_has FILE JOB STEP: true when the job JOB of the workflow FILE has a line that is
# "./ci.sh STEP" (a one-line run: or the last line of a multi-line run: block).
# Used only by scaffold-selftest, to prove the workflow wiring (and its absence in a copy).
# Since the PR #339 fix (independent security review LOW on #337): the awk output is captured into a variable first.
# Before, awk piped straight into "grep -Eq" under "set -o pipefail"; grep -q exits at its first
# match, awk could then be killed by SIGPIPE (exit 141), and pipefail turned that into a false
# "missing" result, which failed scaffold-selftest and the prepare-spike, proto-gen, dry-run and
# example selftests that use this helper. A here-string has no upstream process to kill.
scaffold_job_has() {
  local job_lines
  job_lines="$(awk -v job="  $2:" '
    $0 == job { f = 1; next }
    /^  [a-z][a-z0-9-]*:/ { f = 0 }
    f' "$1")"
  grep -Eq "(run: |^[[:space:]]+)[.]/ci[.]sh $3$" <<<"$job_lines"
}

# step_scaffold_selftest: no dpm, no java, no sandbox. It builds the real cdx (cdx new is offline),
# wraps it so that "cdx test" is a small stand-in, and drives scaffold_check_run with a stub dpm.
# Every failure mode has a planted twin that must be reported: a twin that does not fail, a twin
# that exits 4, a failing build, a test run with no passed test, a failing cdx test on a good
# project, a missing J4S flag, and a temporary directory that is left behind.
step_scaffold_selftest() {
  local work parent rc t log_file
  # 1. Script structure: syntax, and shellcheck on this block when shellcheck is installed.
  bash -n "$ROOT/ci.sh" || die "scaffold-selftest: bash -n ci.sh failed"
  if command -v shellcheck >/dev/null 2>&1; then
    work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-scaffold-selftest-XXXXXX")"
    { printf '#!/usr/bin/env bash\n'; sed -n '/^# BEGIN scaffold-check$/,/^# END scaffold-check$/p' "$ROOT/ci.sh"; } >"$work/block.sh"
    [[ "$(grep -c '^scaffold_check_run()' "$work/block.sh" || true)" -eq 1 ]] || { rm -rf "$work"; die "scaffold-selftest: could not extract the scaffold block for shellcheck"; }
    shellcheck -s bash -S warning -e SC2154 "$work/block.sh" || { rm -rf "$work"; die "scaffold-selftest: shellcheck found problems in the scaffold block"; }
    rm -rf "$work"
    log "scaffold-selftest: shellcheck clean on the scaffold block"
  else
    log "scaffold-selftest: shellcheck is not installed; skipped (bash -n passed)"
  fi
  # 2. Workflow wiring: the live step in the sdk job, the selftest in the go job, and no
  # pull_request_target anywhere. Twin: a copy without the step must be detected.
  scaffold_job_has .github/workflows/ci.yml sdk scaffold-check || die "scaffold-selftest: the sdk job of ci.yml does not run ./ci.sh scaffold-check"
  scaffold_job_has .github/workflows/ci.yml go scaffold-selftest || die "scaffold-selftest: the go job of ci.yml does not run ./ci.sh scaffold-selftest"
  if grep -Eq '^[[:space:]]*pull_request_target[[:space:]]*:' .github/workflows/ci.yml; then die "scaffold-selftest: ci.yml must not use pull_request_target"; fi
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-scaffold-selftest-XXXXXX")"
  # M3 S6a (independent security review of PR #317/#319 LOW-1): every die below exits the script, which used to leave this
  # work directory (with the built cdx) in /tmp. The EXIT trap removes it on every exit. The path is
  # expanded now with printf %q, so the trap does not depend on the local "work" still being set.
  # An EXIT trap already installed (none today) would be replaced; scaffold-selftest runs as its own step.
  # shellcheck disable=SC2064
  trap "rm -rf -- $(printf '%q' "$work")" EXIT
  grep -v 'ci.sh scaffold-check' .github/workflows/ci.yml >"$work/no-step.yml" || true
  if scaffold_job_has "$work/no-step.yml" sdk scaffold-check; then rm -rf "$work"; die "scaffold-selftest: the wiring check accepted a workflow without the step"; fi
  # 2b. Stress check for the SIGPIPE flake fixed above (independent security review LOW on #337): 2000 calls of
  # scaffold_job_has, alternating the present step (must be true) and the removed step (must be
  # false), while background CPU load runs. Any wrong answer counts as a failure; the count must be 0.
  local stress_fail=0 stress_i load_pids=() 
  for _ in 1 2 3 4; do ( while :; do :; done ) & load_pids+=("$!"); done
  for (( stress_i = 0; stress_i < 2000; stress_i++ )); do
    if (( stress_i % 2 == 0 )); then
      scaffold_job_has .github/workflows/ci.yml sdk scaffold-check || stress_fail=$((stress_fail + 1))
    else
      if scaffold_job_has "$work/no-step.yml" sdk scaffold-check; then stress_fail=$((stress_fail + 1)); fi
    fi
  done
  for lp in "${load_pids[@]}"; do kill "$lp" 2>/dev/null || true; done
  wait "${load_pids[@]}" 2>/dev/null || true
  [[ "$stress_fail" -eq 0 ]] || die "scaffold-selftest: scaffold_job_has gave ${stress_fail} wrong answers in 2000 calls (SIGPIPE flake)"
  log "scaffold-selftest: scaffold_job_has stress: 2000 calls under load, ${stress_fail} failures"
  # 2c. Deterministic twin of 2b (independent security review of PR #340 LOW-D: the stress above catches the old
  # "awk | grep -Eq" pipe in only about 1 run in 7). The job block here is about 2 MB, far over a pipe
  # buffer, with the wanted step on its first line. The old form needs awk to keep writing after
  # "grep -q" has already exited on that first line, so awk is killed by SIGPIPE and pipefail reports
  # "missing" every time. The fixed function must still say "present", and "absent" for a step that
  # is not there.
  {
    printf 'jobs:\n  sdk:\n    steps:\n      - run: ./ci.sh scaffold-check\n'
    for (( stress_i = 0; stress_i < 20000; stress_i++ )); do
      printf '      # padding line %05d keeps this job block far larger than a pipe buffer, abcdefghijklmnopqrstuvwxyz\n' "$stress_i"
    done
    printf '  other:\n    steps:\n      - run: ./ci.sh other\n'
  } >"$work/big.yml"
  scaffold_job_has "$work/big.yml" sdk scaffold-check || die "scaffold-selftest: scaffold_job_has said the step is missing on a 2 MB job block with the step first (SIGPIPE twin, PR #340 LOW-D)"
  if scaffold_job_has "$work/big.yml" sdk no-such-step; then die "scaffold-selftest: scaffold_job_has found a step that is not in the 2 MB job block"; fi
  # The twin must have teeth: the legacy pipe (awk straight into grep -q under pipefail) is expected
  # to fail on this exact file. Informational only, because the outcome depends on the platform's
  # grep and pipe sizes, and a platform where it does not fail must not break the build.
  if ( set -o pipefail; awk -v job="  sdk:" '$0 == job { f = 1; next } /^  [a-z][a-z0-9-]*:/ { f = 0 } f' "$work/big.yml" | grep -Eq "(run: |^[[:space:]]+)[.]/ci[.]sh scaffold-check$" ); then
    log "scaffold-selftest: note: the legacy awk | grep -q pipe did not fail on this platform for the 2 MB twin"
  else
    log "scaffold-selftest: SIGPIPE twin: the legacy pipe fails on the 2 MB block as expected, the fixed function passes"
  fi
  # 3. The harness, with the real cdx new and a stub dpm. The stub cdx test is a stand-in: it exits 1
  # when the first actAs party of a scenario is not the first party of its authorizers expectation
  # (what the planted change creates), otherwise 0.
  command -v go >/dev/null || { rm -rf "$work"; die "scaffold-selftest: go is not on PATH, cannot build cdx"; }
  go build -o "$work/cdx-real" ./cmd/cdx || { rm -rf "$work"; die "scaffold-selftest: go build ./cmd/cdx failed"; }
  for t in "${SCAFFOLD_TEMPLATES[@]}"; do
    local help_text; help_text="$("$work/cdx-real" new --help 2>&1)" || true
    grep -Fq -- "$t" <<<"$help_text" || { rm -rf "$work"; die "scaffold-selftest: cdx new --help does not name the template $t that SCAFFOLD_TEMPLATES lists"; }
  done
  cat >"$work/cdx-stub" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
case "${1:-}" in
  new) exec "$REAL_CDX" "$@" ;;
  test)
    # Arguments: "test [--report PATH] SCENARIO". The scenario is the last argument; PATH, when
    # given, receives a small normalized report. Calls are counted per project directory (the
    # current directory) so that run 1 and run 2 of the same project can be told apart.
    [[ "${STUB_MODE:-ok}" != cdx-test-fails ]] || exit 1
    shift
    report=""
    while [[ $# -gt 1 ]]; do
      if [[ "$1" == --report ]]; then report="$2"; shift 2; else shift; fi
    done
    scenario="${1:-}"
    n=1
    key="$STUB_DIR/count-$(basename "$PWD")"
    if [[ -f "$key" ]]; then n=2; fi
    : >"$key"
    if [[ -n "$report" && "${STUB_MODE:-ok}" != no-report ]]; then
      body='{"schema":"stub","steps":[]}'
      [[ "${STUB_MODE:-ok}" != second-run-differs || "$n" -ne 2 ]] || body='{"schema":"stub","steps":[{"changed":true}]}'
      printf '%s\n' "$body" >"$report"
    fi
    first_act="$(awk '/actAs:/ { getline; gsub(/[ -]/, ""); print; exit }' "$scenario")"
    first_auth="$(awk '/exactly:/ { getline; gsub(/[ -]/, ""); print; exit }' "$scenario")"
    if [[ "$first_act" == "$first_auth" ]]; then exit 0; fi
    case "${STUB_MODE:-ok}" in
      twin-passes) exit 0 ;;
      twin-exit-4) exit 4 ;;
      *) exit 1 ;;
    esac ;;
esac
exit 10
EOF
  cat >"$work/dpm-stub" <<'EOF'
#!/usr/bin/env bash
printf '%s|%s|%s\n' "$1" "${DPM_AUTO_INSTALL-unset}" "${JAVA_TOOL_OPTIONS-}" >>"$STUB_DIR/dpm.log"
case "$1:${STUB_MODE:-ok}" in
  build:build-fails) exit 1 ;;
  test:no-passed-test) echo "Test Summary: 0 tests"; exit 0 ;;
  test:*) echo "Test Summary: 1 test passed"; exit 0 ;;
  build:*) exit 0 ;;
esac
exit 3
EOF
  chmod +x "$work/cdx-stub" "$work/dpm-stub"
  parent="$work/parent"
  mkdir -p "$parent"
  log_file="$work/last.log"
  # run_scaffold MODE: one harness run with the stubs; the inherited DPM_AUTO_INSTALL is "true" on
  # purpose, to prove the harness forces false. Whatever happens, parent must be empty afterwards.
  run_scaffold() {
    : >"$work/dpm.log"
    # M3-X2: the stub cdx counts calls per project directory; start every mode with no counts,
    # so that "run 2" of a mode is really the second call of that mode.
    rm -f "$work"/count-*
    ( export CDX_SCAFFOLD_WORKDIR="$parent" STUB_MODE="$1" STUB_DIR="$work" REAL_CDX="$work/cdx-real" DPM_AUTO_INSTALL=true
      if [[ "$1" == no-java-flag ]]; then export JAVA_TOOL_OPTIONS="-Xmx64m"; else export JAVA_TOOL_OPTIONS="-XX:-UseBASE64Intrinsics"; fi
      scaffold_with_workdir scaffold_check_run "$work/cdx-stub" "$work/dpm-stub" ) >"$log_file" 2>&1
    local r=$?
    [[ -z "$(ls -A "$parent")" ]] || die "scaffold-selftest: mode $1 left a temporary directory behind"
    return "$r"
  }
  # expect_scaffold MODE WANT MESSAGE: WANT is 0 (must succeed) or fail (must not); MESSAGE must be in the log.
  expect_scaffold() {
    rc=0; run_scaffold "$1" || rc=$?
    if [[ "$2" == 0 ]]; then
      [[ "$rc" -eq 0 ]] || { cat "$log_file" >&2; die "scaffold-selftest: mode $1: expected success, got ${rc}"; }
    else
      [[ "$rc" -ne 0 ]] || die "scaffold-selftest: mode $1: a planted failure was not detected"
    fi
    grep -Fq -- "$3" "$log_file" || { cat "$log_file" >&2; die "scaffold-selftest: mode $1: the log lacks: $3"; }
  }
  expect_scaffold ok 0 "twin PASS (exit 1)"
  # M3-X2: the passing run compared two normalized reports for each of the two templates.
  [[ "$(grep -c 'the two normalized reports are byte-identical' "$log_file" || true)" -eq 2 ]] || die "scaffold-selftest: the passing run did not compare two normalized reports for both templates"
  # dpm ran build and test for both templates, always with auto-install off and the J4S flag inherited.
  [[ "$(wc -l <"$work/dpm.log")" -eq 4 ]] || die "scaffold-selftest: expected 4 dpm calls (build and test, two templates), got $(wc -l <"$work/dpm.log")"
  [[ -z "$(awk -F'|' '$2 != "false" || index($3, "-XX:-UseBASE64Intrinsics") == 0' "$work/dpm.log")" ]] || die "scaffold-selftest: dpm ran without DPM_AUTO_INSTALL=false or without the J4S flag"
  expect_scaffold twin-passes fail "exited 0, want exactly 1"
  expect_scaffold twin-exit-4 fail "exited 4, want exactly 1"
  expect_scaffold build-fails fail "dpm build failed"
  expect_scaffold no-passed-test fail "reported no passed test"
  expect_scaffold cdx-test-fails fail "cdx test failed on the generated"
  # M3-X2 twins: a second run whose normalized report differs, and a run that writes no report.
  expect_scaffold second-run-differs fail "the two normalized reports differ"
  expect_scaffold no-report fail "wrote no normalized report"
  expect_scaffold no-java-flag fail "JAVA_TOOL_OPTIONS is missing"
  # A harness that leaves its directory behind must fail (its trap is removed on purpose).
  scaffold_leaky() { trap - EXIT; return 0; }
  rc=0; ( export CDX_SCAFFOLD_WORKDIR="$parent"; scaffold_with_workdir scaffold_leaky ) >"$log_file" 2>&1 || rc=$?
  [[ "$rc" -ne 0 ]] || die "scaffold-selftest: a leftover temporary directory was not detected"
  grep -Fq "was not removed" "$log_file" || die "scaffold-selftest: the leftover directory failure was not the cleanup check"
  # The planted-twin helper must refuse a scenario it cannot change (a template that moved the line).
  printf 'version: "1"\n' >"$work/other.yaml"
  rc=0; ( scaffold_plant_failure "$work/other.yaml" ) >/dev/null 2>&1 || rc=$?
  [[ "$rc" -ne 0 ]] || die "scaffold-selftest: the twin helper accepted a scenario with no line to change"
  rm -rf "$work"
  trap - EXIT
  log "scaffold-selftest PASS"
}
# END scaffold-check


# ---- live sandbox checks for features added after v0.3.0 ----------------
# Live checks, each run by its own step in the sdk job of ci.yml and in
# the arm64 live job of arm64.yml, after the existing live steps:
#   contract-keys-check        fetch and exercise by key (C-07), with a planted twin
#   init-structured-check      cdx init with record, enum, variant, ContractId fields
#   interface-exercise-check   an interface choice exercised on the interface
#   rollback-check             rollback (C-08) verdicts on committed nodes only,
#                              for a non-effectful rollback (lookup by key in try)
# Each check copies its fixture under examples/ into a fresh temporary
# directory, builds it with the pinned dpm, runs cdx test, and asserts the
# expected exit code and verdict text. Any other result fails the step.
# live_check_setup LABEL: shared setup. Forces DPM_AUTO_INSTALL=false and the
# Java hardening flag (scaffold_assert_env), requires the pinned dpm, exports
# CDX_DPM so cdx test finds it, and builds cdx unless CDX_BIN names a binary.
# Sets LIVE_DPM and LIVE_BIN.
live_check_setup() {
  local label="$1"
  scaffold_assert_env
  assert_dpm_cli
  LIVE_DPM="$(dpm_bin)"
  [[ -x "$LIVE_DPM" ]] || die "${label}: the pinned dpm is not executable at ${LIVE_DPM}; run dpm-cli first (a failure, not a skip)"
  export CDX_DPM="$LIVE_DPM"
  LIVE_BIN="$(e2_cdx_bin)"
  if [[ -z "${CDX_BIN:-}" ]]; then
    command -v go >/dev/null || die "${label}: go is not on PATH, cannot build cdx"
    mkdir -p "$TOOLS_DIR/bin"
    go build -o "$LIVE_BIN" ./cmd/cdx || die "${label}: go build ./cmd/cdx failed"
  fi
  [[ -x "$LIVE_BIN" ]] || die "${label}: cdx binary is not executable (${LIVE_BIN})"
}

# live_check_fixture LABEL REL DARGLOB: copies ROOT/REL to LIVE_WORK/proj,
# builds it with the pinned dpm, and requires that the glob
# LIVE_WORK/proj/.daml/dist/DARGLOB matches exactly one regular file. The glob
# is collected into an array, so a match containing spaces stays one word and
# an unmatched glob (left literal) fails the regular-file test. Sets
# LIVE_WORK and LIVE_PROJ.
live_check_fixture() {
  local label="$1" rel="$2" glob="$3" dars
  [[ -d "$ROOT/$rel" ]] || die "${label}: fixture ${rel} is missing"
  LIVE_WORK="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cdx-${label}-XXXXXX")" || die "${label}: mktemp -d failed"
  cp -R "$ROOT/$rel" "$LIVE_WORK/proj" || die "${label}: could not copy fixture ${rel}"
  LIVE_PROJ="$LIVE_WORK/proj"
  log "${label}: dpm build ${rel}"
  (cd "$LIVE_PROJ" && "$LIVE_DPM" build) || die "${label}: dpm build failed in ${rel}"
  dars=("$LIVE_PROJ"/.daml/dist/$glob)
  if [[ ${#dars[@]} -ne 1 || ! -f "${dars[0]}" ]]; then
    die "${label}: expected exactly one built DAR matching ${glob}, found ${#dars[@]}"
  fi
  log "${label}: built DAR $(basename "${dars[0]}")"
}

# live_check_test LABEL OUTBASE DIR SCENARIO: runs cdx test --report
# OUTBASE.json on SCENARIO inside DIR through reap_run (which also fails on a
# defunct child), captures stdout and stderr in OUTBASE.out and OUTBASE.err,
# prints both to the job log, and sets LIVE_RC to cdx's own exit status.
live_check_test() {
  local label="$1" out="$2" dir="$3" scen="$4"
  LIVE_RC=0
  (cd "$dir" && reap_run "${label} ${scen}" "$LIVE_BIN" test --report "${out}.json" "$scen") >"${out}.out" 2>"${out}.err" || LIVE_RC=$?
  log "${label}: cdx test ${scen} exited ${LIVE_RC}"
  printf -- '----- %s: stdout of cdx test %s -----\n' "$label" "$scen" >&2
  cat "${out}.out" >&2 || true
  printf -- '----- %s: stderr of cdx test %s -----\n' "$label" "$scen" >&2
  cat "${out}.err" >&2 || true
}

# live_check_dump LABEL FILE...: prints each existing file (a report) to the
# job log, so a failed assertion can be reviewed from the log.
live_check_dump() {
  local label="$1" f
  shift
  for f in "$@"; do
    [[ -f "$f" ]] || continue
    printf -- '----- %s: %s -----\n' "$label" "$(basename "$f")" >&2
    cat "$f" >&2 || true
    printf '\n' >&2
  done
}

# live_check_cleanup: removes the temporary directory of the current check.
live_check_cleanup() {
  if [[ -n "${LIVE_WORK:-}" && -d "$LIVE_WORK" ]]; then rm -rf -- "$LIVE_WORK"; fi
  LIVE_WORK=""
  return 0
}

# live_assert_report LABEL REPORT WANT_JSON: checks a normalized report
# against WANT_JSON, an object with optional keys:
#   "assertions": {ID: [OUTCOME, REASON]}  each ID must appear exactly once
#                 with that outcome and reason ("" when absent)
#   "other_assertions_pass": true         every other assertion must pass
#   "meta": {KEY: VALUE}                  report meta fields must match
#   "steps": {ID: STATUS}                 each step must appear with STATUS
# Prints every mismatch and returns 1 if any was found.
live_assert_report() {
  python3 -I -B - "$@" <<'PY'
import json, sys

label, path, want_text = sys.argv[1], sys.argv[2], sys.argv[3]
want = json.loads(want_text)
try:
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
except Exception as e:  # unreadable or invalid JSON is a failure
    print("%s: cannot read report %s: %s" % (label, path, e), file=sys.stderr)
    sys.exit(1)

def malformed(why):
    # A structurally malformed report fails closed with one line on
    # stderr and no Python traceback. The exit code stays 1.
    print("%s: malformed report %s: %s" % (label, path, why), file=sys.stderr)
    sys.exit(1)

# The report must be a JSON object. A cdx report always has assertions
# and steps, so both must be present and must be lists of objects, and
# meta, when present, must be an object. A missing assertions or steps
# key is a malformed report, so an empty object or a wrapped report
# cannot pass, even when the caller only asks that other assertions pass.
if not isinstance(doc, dict):
    malformed("top level is %s, want an object" % type(doc).__name__)
for key in ("assertions", "steps"):
    if key not in doc:
        malformed("missing %s" % key)
    if key in doc:
        value = doc[key]
        if not isinstance(value, list):
            malformed("%s is %s, want a list" % (key, type(value).__name__))
        for i, item in enumerate(value):
            if not isinstance(item, dict):
                malformed("%s[%d] is %s, want an object" % (key, i, type(item).__name__))
if "meta" in doc and not isinstance(doc["meta"], dict):
    malformed("meta is %s, want an object" % type(doc["meta"]).__name__)
# An assertion id or step id must be usable as a lookup key. Lists and
# objects are not, and would otherwise fail partway through the checks.
for key in ("assertions", "steps"):
    for i, item in enumerate(doc.get(key, [])):
        try:
            hash(item.get("id"))
        except TypeError:
            malformed("%s[%d] id is %s, want a string" % (key, i, type(item.get("id")).__name__))
# Entry fields must have the types a cdx report writes: string ids,
# a string outcome and, when present, a string reason for assertions,
# and a string status for steps. Otherwise an extra malformed entry
# could be ignored by the checks below.
for i, item in enumerate(doc["assertions"]):
    if not isinstance(item.get("id"), str):
        malformed("assertions[%d] id is %s, want a string" % (i, type(item.get("id")).__name__))
    # cdx writes a non-empty, non-whitespace id for every assertion.
    if not item["id"].strip():
        malformed("assertions[%d] id is empty or whitespace-only, want a non-empty string" % i)
    if not isinstance(item.get("outcome"), str):
        malformed("assertions[%d] outcome is %s, want a string" % (i, type(item.get("outcome")).__name__))
    if "reason" in item and not isinstance(item["reason"], str):
        malformed("assertions[%d] reason is %s, want a string" % (i, type(item["reason"]).__name__))
for i, item in enumerate(doc["steps"]):
    if not isinstance(item.get("id"), str):
        malformed("steps[%d] id is %s, want a string" % (i, type(item.get("id")).__name__))
    # cdx writes a non-empty, non-whitespace id for every step.
    if not item["id"].strip():
        malformed("steps[%d] id is empty or whitespace-only, want a non-empty string" % i)
    if not isinstance(item.get("status"), str):
        malformed("steps[%d] status is %s, want a string" % (i, type(item.get("status")).__name__))

try:
    bad = False
    got = {}
    for a in doc.get("assertions", []):
        got.setdefault(a.get("id"), []).append([a.get("outcome"), a.get("reason", "")])
    expected = want.get("assertions", {})
    for aid, exp in expected.items():
        if got.get(aid) != [list(exp)]:
            print("%s: assertion %s: got %r, want %r" % (label, aid, got.get(aid), [list(exp)]), file=sys.stderr)
            bad = True
        else:
            print("%s: assertion %s: %s %s (as expected)" % (label, aid, exp[0], exp[1]), file=sys.stderr)
    if want.get("other_assertions_pass"):
        for aid, values in got.items():
            if aid in expected:
                continue
            for outcome, reason in values:
                if outcome != "pass":
                    print("%s: unexpected %s: %s %s" % (label, aid, outcome, reason), file=sys.stderr)
                    bad = True
    for key, value in want.get("meta", {}).items():
        actual = doc.get("meta", {}).get(key)
        if actual != value:
            print("%s: meta.%s: got %r, want %r" % (label, key, actual, value), file=sys.stderr)
            bad = True
    steps = {}
    for s in doc.get("steps", []):
        steps.setdefault(s.get("id"), []).append(s.get("status"))
    for sid, status in want.get("steps", {}).items():
        if steps.get(sid) != [status]:
            print("%s: step %s: got status %r, want %r" % (label, sid, steps.get(sid), [status]), file=sys.stderr)
            bad = True
    sys.exit(1 if bad else 0)
except Exception as e:
    print("%s: malformed report %s: %s" % (label, path, e), file=sys.stderr)
    sys.exit(1)
PY
}

# ---- 2. cdx init structured-fields live check ---------------------------
INIT_STRUCTURED_REL="examples/init-structured-fields"

# INIT_STRUCTURED_WORK is the temporary directory created for
# init-structured-check. INIT_STRUCTURED_SAVED_EXIT is the EXIT trap that was
# installed before that check started, as printed by "trap -p EXIT".
INIT_STRUCTURED_WORK=""
INIT_STRUCTURED_SAVED_EXIT=""

# init_structured_restore_exit: restore the EXIT trap saved by this check.
init_structured_restore_exit() {
  if [[ -n "$INIT_STRUCTURED_SAVED_EXIT" ]]; then
    eval "$INIT_STRUCTURED_SAVED_EXIT"
  else
    trap - EXIT
  fi
  INIT_STRUCTURED_SAVED_EXIT=""
}

# init_structured_exit: EXIT handler for init-structured-check. It removes the
# check's temporary directory after any failure or termination signal, then
# runs the previously installed EXIT handler and keeps the original status.
init_structured_exit() {
  local rc=$? previous
  previous="$INIT_STRUCTURED_SAVED_EXIT"
  trap - EXIT
  if [[ -n "$INIT_STRUCTURED_WORK" ]]; then
    rm -rf -- "$INIT_STRUCTURED_WORK" || true
    INIT_STRUCTURED_WORK=""
  fi
  if [[ -n "$previous" ]]; then
    # "trap -p" prints: trap -- ACTION EXIT. Parse it back into arguments.
    eval "set -- ${previous}"
    if [[ -n "${3-}" ]]; then
      # Suspend errexit so restoring the previous exit status does not stop
      # this handler before the previous handler runs.
      local flags=$-
      set +e
      (exit "$rc")
      eval "$3"
      [[ "$flags" != *e* ]] || set -e
    fi
  fi
  exit "$rc"
}

# init_structured_install_exit: install the cleanup handler before the
# temporary directory is created, preserving any existing EXIT handler.
init_structured_install_exit() {
  INIT_STRUCTURED_WORK=""
  INIT_STRUCTURED_SAVED_EXIT="$(trap -p EXIT)"
  trap init_structured_exit EXIT
}

# step_init_structured_check: builds the structured-fields fixture, runs
# cdx init on its DAR, checks that the generated scenario chose
# Structured:Order and holds the enum, record, variant and ContractId starter
# values, then runs cdx test on it twice. Both runs must exit 0 with every
# assertion passing, and the two normalized reports must be byte-identical.
step_init_structured_check() {
  local label="init-structured-check" sc dars dar missing="" rc1 rc2
  init_structured_install_exit
  live_check_setup "$label"
  live_check_fixture "$label" "$INIT_STRUCTURED_REL" 'init-structured-fields-*.dar'
  dars=("$LIVE_PROJ"/.daml/dist/init-structured-fields-*.dar)
  dar=".daml/dist/$(basename "${dars[0]}")"
  if ! (cd "$LIVE_PROJ" && "$LIVE_BIN" init --out generated.scenario.yaml "$dar") >"$LIVE_WORK/init.out" 2>"$LIVE_WORK/init.err"; then
    cat "$LIVE_WORK/init.out" "$LIVE_WORK/init.err" >&2 || true
    live_check_cleanup
    die "${label}: cdx init failed"
  fi
  cat "$LIVE_WORK/init.out" "$LIVE_WORK/init.err" >&2 || true
  sc="$LIVE_PROJ/generated.scenario.yaml"
  printf -- '----- %s: generated scenario -----\n' "$label" >&2
  cat "$sc" >&2 || true
  grep -qF 'side: "Buy"' "$sc" || missing="${missing} enum starter value;"
  grep -qE '^[[:space:]]+terms:$' "$sc" || missing="${missing} record starter value;"
  grep -qF 'tag: "Circle"' "$sc" || missing="${missing} variant starter value;"
  grep -qF '"$create-invoice.created[Structured:Invoice]"' "$sc" || missing="${missing} ContractId selector;"
  grep -qE '^[[:space:]]+- id: create-invoice$' "$sc" || missing="${missing} earlier create-invoice step;"
  grep -qF 'template: "#init-structured-fields:Structured:Order"' "$sc" || missing="${missing} chosen template Structured:Order;"
  if [[ -n "$missing" ]]; then
    live_check_cleanup
    die "${label}: generated scenario is missing:${missing}"
  fi
  live_check_test "$label" "$LIVE_WORK/r1" "$LIVE_PROJ" generated.scenario.yaml
  rc1="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/r2" "$LIVE_PROJ" generated.scenario.yaml
  rc2="$LIVE_RC"
  local bad=0
  [[ "$rc1" -eq 0 ]] || { log "${label}: cdx test run 1 exited ${rc1}, want 0"; bad=1; }
  [[ "$rc2" -eq 0 ]] || { log "${label}: cdx test run 2 exited ${rc2}, want 0"; bad=1; }
  live_assert_report "${label} run 1" "$LIVE_WORK/r1.json" '{"other_assertions_pass": true}' || bad=1
  if cmp -s "$LIVE_WORK/r1.json" "$LIVE_WORK/r2.json"; then
    log "${label}: the two normalized reports are byte-identical"
  else
    cmp "$LIVE_WORK/r1.json" "$LIVE_WORK/r2.json" >&2 || true
    log "${label}: normalized reports differ or are missing"; bad=1
  fi
  # Always print the first run's report. If the check failed and the second
  # run's report differs, also print the second report, because the diagnostic
  # may have printed a reason from it. Diagnostics and reports rely on cdx to
  # sanitize ledger output; this check uses a synthetic sandbox fixture.
  if [[ "$bad" -ne 0 ]] && ! cmp -s "$LIVE_WORK/r1.json" "$LIVE_WORK/r2.json"; then
    live_check_dump "$label" "$LIVE_WORK/r1.json" "$LIVE_WORK/r2.json"
  else
    live_check_dump "$label" "$LIVE_WORK/r1.json"
  fi
  if [[ "$bad" -ne 0 ]]; then
    live_check_cleanup
    die "${label}: unexpected live result (run 1 exit ${rc1}, run 2 exit ${rc2}); see above"
  fi
  log "${label}: default generated scenario ran twice, exit 0, identical normalized reports"

  # Explicit template selection. These checks reuse the fixture built above
  # and run only after the default generated scenario has passed.
  local tpl_bad=0
  local inv ord rc_inv rc_ord rc_missing rc_false

  if ! (cd "$LIVE_PROJ" && "$LIVE_BIN" init --template Structured:Invoice --out invoice.scenario.yaml "$dar") >"$LIVE_WORK/invoice-init.out" 2>"$LIVE_WORK/invoice-init.err"; then
    cat "$LIVE_WORK/invoice-init.out" "$LIVE_WORK/invoice-init.err" >&2 || true
    live_check_cleanup
    die "${label}: cdx init --template Structured:Invoice failed"
  fi
  cat "$LIVE_WORK/invoice-init.out" "$LIVE_WORK/invoice-init.err" >&2 || true
  inv="$LIVE_PROJ/invoice.scenario.yaml"
  printf -- '----- %s: Structured:Invoice scenario -----\n' "$label" >&2
  cat "$inv" >&2 || true
  missing=""
  [[ -f "$inv" ]] || missing="${missing} invoice.scenario.yaml;"
  grep -qF 'template: "#init-structured-fields:Structured:Invoice"' "$inv" || missing="${missing} create of Structured:Invoice;"
  if grep -qF 'Structured:Order' "$inv"; then missing="${missing} unexpected Structured:Order;"; fi
  grep -qE '^[[:space:]]+- Auditor$' "$inv" || missing="${missing} party Auditor;"
  grep -qE '^[[:space:]]+- Reviewer$' "$inv" || missing="${missing} party Reviewer;"
  grep -qF 'Auditor: ["Structured:Invoice"]' "$inv" || missing="${missing} Auditor visibility assertion;"
  grep -qF 'Outsider: ["Structured:Invoice"]' "$inv" || missing="${missing} Outsider visibility assertion;"
  if [[ -n "$missing" ]]; then
    live_check_cleanup
    die "${label}: Structured:Invoice scenario is missing or unexpected:$missing"
  fi
  log "${label}: --template Structured:Invoice wrote a scenario that creates only Structured:Invoice and names Auditor and Reviewer"

  live_check_test "$label" "$LIVE_WORK/invoice" "$LIVE_PROJ" invoice.scenario.yaml
  rc_inv="$LIVE_RC"
  [[ "$rc_inv" -eq 0 ]] || { log "${label}: cdx test invoice.scenario.yaml exited $rc_inv, want 0"; tpl_bad=1; }
  live_assert_report "${label} invoice" "$LIVE_WORK/invoice.json" '{"assertions": {"create-invoice.expect.visible[Auditor][Structured:Invoice]": ["pass", ""], "create-invoice.expect.not_visible[Outsider][Structured:Invoice]": ["pass", ""]}, "other_assertions_pass": true, "steps": {"create-invoice": "ok"}}' || tpl_bad=1
  live_check_dump "$label" "$LIVE_WORK/invoice.json"

  if ! (cd "$LIVE_PROJ" && "$LIVE_BIN" init --template Structured:Order --out order.scenario.yaml "$dar") >"$LIVE_WORK/order-init.out" 2>"$LIVE_WORK/order-init.err"; then
    cat "$LIVE_WORK/order-init.out" "$LIVE_WORK/order-init.err" >&2 || true
    live_check_cleanup
    die "${label}: cdx init --template Structured:Order failed"
  fi
  cat "$LIVE_WORK/order-init.out" "$LIVE_WORK/order-init.err" >&2 || true
  ord="$LIVE_PROJ/order.scenario.yaml"
  printf -- '----- %s: Structured:Order scenario -----\n' "$label" >&2
  cat "$ord" >&2 || true
  missing=""
  [[ -f "$ord" ]] || missing="${missing} order.scenario.yaml;"
  grep -qF 'side: "Buy"' "$ord" || missing="${missing} enum starter value;"
  grep -qE '^[[:space:]]+terms:$' "$ord" || missing="${missing} record starter value;"
  grep -qF 'tag: "Circle"' "$ord" || missing="${missing} variant starter value;"
  grep -qF '"$create-invoice.created[Structured:Invoice]"' "$ord" || missing="${missing} ContractId selector;"
  grep -qE '^[[:space:]]+- id: create-invoice$' "$ord" || missing="${missing} earlier create-invoice step;"
  grep -qF 'template: "#init-structured-fields:Structured:Order"' "$ord" || missing="${missing} chosen template Structured:Order;"
  if [[ -n "$missing" ]]; then
    live_check_cleanup
    die "${label}: Structured:Order scenario is missing:$missing"
  fi
  log "${label}: --template Structured:Order wrote the structured scenario with the earlier create-invoice step"

  live_check_test "$label" "$LIVE_WORK/order" "$LIVE_PROJ" order.scenario.yaml
  rc_ord="$LIVE_RC"
  [[ "$rc_ord" -eq 0 ]] || { log "${label}: cdx test order.scenario.yaml exited $rc_ord, want 0"; tpl_bad=1; }
  live_assert_report "${label} order" "$LIVE_WORK/order.json" '{"other_assertions_pass": true, "steps": {"create-invoice": "ok", "create-order": "ok"}}' || tpl_bad=1
  live_check_dump "$label" "$LIVE_WORK/order.json"

  rc_missing=0
  (cd "$LIVE_PROJ" && "$LIVE_BIN" init --template Structured:Missing --out missing.scenario.yaml "$dar") >"$LIVE_WORK/missing-init.out" 2>"$LIVE_WORK/missing-init.err" || rc_missing=$?
  cat "$LIVE_WORK/missing-init.out" "$LIVE_WORK/missing-init.err" >&2 || true
  if [[ "$rc_missing" -ne 4 ]]; then
    log "${label}: cdx init --template Structured:Missing exited $rc_missing, want 4"
    tpl_bad=1
  else
    log "${label}: cdx init --template Structured:Missing exited 4"
  fi
  # -L also detects a dangling symbolic link, which -e does not report.
  if [[ -e "$LIVE_PROJ/missing.scenario.yaml" || -L "$LIVE_PROJ/missing.scenario.yaml" ]]; then
    log "${label}: cdx init --template Structured:Missing wrote missing.scenario.yaml"
    tpl_bad=1
  else
    log "${label}: cdx init --template Structured:Missing wrote no file"
  fi
  if grep -qF 'template "Structured:Missing" was not found in the DAR' "$LIVE_WORK/missing-init.err"; then
    log "${label}: cdx init --template Structured:Missing reported the expected unknown-template error"
  else
    log "${label}: cdx init --template Structured:Missing did not report the expected unknown-template error"
    tpl_bad=1
  fi

  cp "$inv" "$LIVE_PROJ/invoice-false.scenario.yaml"
  python3 -I -B - "$LIVE_PROJ/invoice-false.scenario.yaml" <<'PY'
import sys
path = sys.argv[1]
text = open(path, encoding="utf-8").read()
old = """      visible:
        Auditor: [QStructured:InvoiceQ]
      not_visible:
        Outsider: [QStructured:InvoiceQ]"""
new = """      visible:
        Auditor: [QStructured:InvoiceQ]
        Outsider: [QStructured:InvoiceQ]"""
old = old.replace("Q", chr(34))
new = new.replace("Q", chr(34))
if text.count(old) != 1:
    print("invoice-false: expected one outsider not_visible block", file=sys.stderr)
    sys.exit(1)
open(path, "w", encoding="utf-8").write(text.replace(old, new, 1))
PY
  printf -- '----- %s: false-assertion Invoice scenario -----\n' "$label" >&2
  cat "$LIVE_PROJ/invoice-false.scenario.yaml" >&2 || true
  live_check_test "$label" "$LIVE_WORK/invoice-false" "$LIVE_PROJ" invoice-false.scenario.yaml
  rc_false="$LIVE_RC"
  if [[ "$rc_false" -ne 1 ]]; then
    log "${label}: false visibility assertion exited $rc_false, want 1"
    tpl_bad=1
  else
    log "${label}: false visibility assertion exited 1"
  fi
  live_assert_report "${label} false invoice" "$LIVE_WORK/invoice-false.json" '{"assertions": {"create-invoice.expect.visible[Outsider][Structured:Invoice]": ["fail", "OBSERVED-ABSENT"]}}' || tpl_bad=1
  live_check_dump "$label" "$LIVE_WORK/invoice-false.json"

  live_check_cleanup
  INIT_STRUCTURED_WORK=""
  init_structured_restore_exit
  [[ "$tpl_bad" -eq 0 ]] || die "${label}: unexpected --template live result; see above"
  log "${label} PASS (default scenario ran twice; --template Structured:Invoice and Structured:Order ran; unknown template exited 4 and wrote no file; false visibility assertion failed)"
}

# ---- 3. direct interface exercise live check ----------------------------
INTERFACE_EXERCISE_REL="examples/interface-exercise"

# step_interface_exercise_check: builds the interface fixture and runs
# direct.scenario.yaml, which exercises the interface choice Retire with
# interface: "#interface-exercise:Iface:Token". The scenario has no
# assertions, so a committed step exits 0; the report must show the
# retire-direct step with status ok. The same choice named on the
# implementing template (template-path.scenario.yaml) is run and its exit
# code and report are logged for comparison only, as the proposal says.
step_interface_exercise_check() {
  local label="interface-exercise-check" direct_rc template_rc c06_rc bad=0
  live_check_setup "$label"
  live_check_fixture "$label" "$INTERFACE_EXERCISE_REL" 'interface-exercise-*.dar'
  live_check_test "$label" "$LIVE_WORK/direct" "$LIVE_PROJ" direct.scenario.yaml
  direct_rc="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/template" "$LIVE_PROJ" template-path.scenario.yaml
  template_rc="$LIVE_RC"
  log "${label}: direct exit ${direct_rc}, template-path exit ${template_rc} (template path is for comparison only)"
  [[ "$direct_rc" -eq 0 ]] || { log "${label}: direct interface exercise exited ${direct_rc}, want 0"; bad=1; }
  live_assert_report "${label} direct" "$LIVE_WORK/direct.json" \
    '{"other_assertions_pass": true, "steps": {"create-coin": "ok", "retire-direct": "ok"}}' || bad=1
  # c06.scenario.yaml exercises the interface shapes checked live:
  # a non-consuming interface choice (Peek), a consuming interface choice
  # (Retire), a delegated non-consuming interface choice whose actor is
  # not a signatory (DelegatePeek), a create under a non-consuming
  # interface choice (MakeNote), an interface choice reached from a
  # template choice (CallInterfaceChoice), and fetches of an interface
  # contract id (FetchToken and UseInterfaceFetch). Each visibility
  # assertion must pass, and the report must not hold
  # UNVERIFIED-SEMANTICS:C-06.
  live_check_test "$label" "$LIVE_WORK/c06" "$LIVE_PROJ" c06.scenario.yaml
  c06_rc="$LIVE_RC"
  log "${label}: c06 exit ${c06_rc}"
  [[ "$c06_rc" -eq 0 ]] || { log "${label}: c06.scenario.yaml exited ${c06_rc}, want 0"; bad=1; }
  if [[ -f "$LIVE_WORK/c06.json" ]]; then
    if grep -q "UNVERIFIED-SEMANTICS:C-06" "$LIVE_WORK/c06.json"; then
      log "${label}: c06 report still holds UNVERIFIED-SEMANTICS:C-06"; bad=1
    fi
  else
    log "${label}: no report $LIVE_WORK/c06.json"; bad=1
  fi
  live_assert_report "${label} c06" "$LIVE_WORK/c06.json" '{"assertions": {
    "peek-interface.expect.visible[Alice][Probe:Coin]": ["pass", ""],
    "peek-interface.expect.visible[Carol][Probe:Coin]": ["pass", ""],
    "peek-interface.expect.not_visible[Bob][Probe:Coin]": ["pass", ""],
    "peek-interface.expect.not_visible[Dave][Probe:Coin]": ["pass", ""],
    "fetch-interface.expect.visible[Alice][Probe:Gate]": ["pass", ""],
    "fetch-interface.expect.not_visible[Bob][Probe:Coin]": ["pass", ""],
    "fetch-interface.expect.not_visible[Carol][Probe:Coin]": ["pass", ""],
    "fetch-interface.expect.not_visible[Dave][Probe:Coin]": ["pass", ""],
    "delegate-peek.expect.visible[Alice][Probe:Coin]": ["pass", ""],
    "delegate-peek.expect.visible[Carol][Probe:Coin]": ["pass", ""],
    "delegate-peek.expect.visible[Dave][Probe:Coin]": ["pass", ""],
    "delegate-peek.expect.not_visible[Bob][Probe:Coin]": ["pass", ""],
    "make-note.expect.visible[Alice][Probe:Note]": ["pass", ""],
    "make-note.expect.visible[Carol][Probe:Note]": ["pass", ""],
    "make-note.expect.not_visible[Bob][Probe:Note]": ["pass", ""],
    "make-note.expect.not_visible[Dave][Probe:Note]": ["pass", ""],
    "call-interface-choice.expect.visible[Alice][Probe:Coin]": ["pass", ""],
    "call-interface-choice.expect.visible[Carol][Probe:Coin]": ["pass", ""],
    "call-interface-choice.expect.not_visible[Bob][Probe:Coin]": ["pass", ""],
    "call-interface-choice.expect.not_visible[Dave][Probe:Coin]": ["pass", ""],
    "use-interface-fetch.expect.visible[Alice][Probe:Coin]": ["pass", ""],
    "use-interface-fetch.expect.not_visible[Bob][Probe:Coin]": ["pass", ""],
    "use-interface-fetch.expect.not_visible[Dave][Probe:Coin]": ["pass", ""],
    "retire-interface.expect.visible[Alice][Probe:Coin]": ["pass", ""],
    "retire-interface.expect.visible[Bob][Probe:Coin]": ["pass", ""],
    "retire-interface.expect.visible[Carol][Probe:Coin]": ["pass", ""],
    "retire-interface.expect.visible[Dave][Probe:Coin]": ["pass", ""]},
    "other_assertions_pass": true,
    "steps": {"create-coin": "ok", "create-gate": "ok", "peek-interface": "ok", "fetch-interface": "ok", "delegate-peek": "ok", "make-note": "ok", "call-interface-choice": "ok", "use-interface-fetch": "ok", "retire-interface": "ok"}}' || bad=1
  live_check_dump "$label" "$LIVE_WORK/direct.json" "$LIVE_WORK/template.json" "$LIVE_WORK/c06.json"
  live_check_cleanup
  [[ "$bad" -eq 0 ]] || die "${label}: unexpected live result (direct exit ${direct_rc}, template-path exit ${template_rc}, c06 exit ${c06_rc}); see the output and reports above"
  log "${label} PASS (direct interface exercise exit 0, retire-direct ok, c06 interface verdicts exit 0)"
}

# ---- 4. rollback (C-08) live check ---------------------------------------
ROLLBACK_REL="examples/rollback-committed"

# rollback_assert_derived LABEL REPORT STEP INFORMEES_JSON WITNESSES_JSON
# requires the report to hold exactly one step named STEP, and that step's
# derived.informees and derived.witnesses to equal the given JSON lists.
# derived.informees is the union of the informees of the root nodes only.
# derived.witnesses is the union of the witnesses of every node
# (internal/derive/derive.go, Result.ReportDerived). A nested create with an
# observer therefore adds that observer to witnesses but not to informees.
# A missing report, a missing or duplicate step, or a missing derived view
# fails.
# The two lists are compared after sorting, so a different order of the
# same parties still matches.
# This function does not check step status. Every caller also runs
# live_assert_report on the same report, which requires a string status.
rollback_assert_derived() {
  python3 -I -B - "$@" <<'PY'
import json, sys

label, path, sid, inf_text, wit_text = sys.argv[1:6]
want = {"informees": json.loads(inf_text), "witnesses": json.loads(wit_text)}
try:
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
except Exception as e:
    print("%s: cannot read report %s: %s" % (label, path, e), file=sys.stderr)
    sys.exit(1)

def malformed(why):
    # A structurally malformed report fails closed with one line on
    # stderr and no Python traceback. The exit code stays 1.
    print("%s: malformed report %s: %s" % (label, path, why), file=sys.stderr)
    sys.exit(1)

if not isinstance(doc, dict):
    malformed("top level is %s, want an object" % type(doc).__name__)
if "steps" in doc:
    if not isinstance(doc["steps"], list):
        malformed("steps is %s, want a list" % type(doc["steps"]).__name__)
    for i, item in enumerate(doc["steps"]):
        if not isinstance(item, dict):
            malformed("steps[%d] is %s, want an object" % (i, type(item).__name__))
        # Every step id must be a string, as in live_assert_report, so an
        # extra step with a non-string id cannot be silently ignored.
        if not isinstance(item.get("id"), str):
            malformed("steps[%d] id is %s, want a string" % (i, type(item.get("id")).__name__))
        # cdx writes a non-empty, non-whitespace id for every step.
        if not item["id"].strip():
            malformed("steps[%d] id is empty or whitespace-only, want a non-empty string" % i)

try:
    steps = [s for s in doc.get("steps", []) if s.get("id") == sid]
    if len(steps) != 1:
        print("%s: step %s: found %d steps, want 1" % (label, sid, len(steps)), file=sys.stderr)
        sys.exit(1)
    derived = steps[0].get("derived")
    if not isinstance(derived, dict):
        print("%s: step %s has no derived view" % (label, sid), file=sys.stderr)
        sys.exit(1)
    bad = False
    for key in ("informees", "witnesses"):
        got = derived.get(key)
        # Compare the two lists after sorting them, so the check does not
        # depend on the order in which derive lists parties. Duplicates are
        # kept, so the comparison is not a set comparison.
        # Only lists of strings are sorted; any other value is compared as
        # before, so a missing or wrongly typed list still fails.
        got_cmp, want_cmp = got, want[key]
        if isinstance(got, list) and all(isinstance(x, str) for x in got):
            got_cmp = sorted(got)
        if isinstance(want[key], list) and all(isinstance(x, str) for x in want[key]):
            want_cmp = sorted(want[key])
        if got_cmp != want_cmp:
            print("%s: step %s derived.%s: got %r, want %r" % (label, sid, key, got, want[key]), file=sys.stderr)
            bad = True
        else:
            print("%s: step %s derived.%s: %s (as expected)" % (label, sid, key, json.dumps(got)), file=sys.stderr)
    sys.exit(1 if bad else 0)
except Exception as e:
    print("%s: malformed report %s: %s" % (label, path, e), file=sys.stderr)
    sys.exit(1)
PY
}

# step_rollback_check: builds the rollback fixture and runs
# rollback.scenario.yaml. In step try-lookup-then-commit, Alice looks the
# Asset up by key inside a try block, throws, and catches the exception, so
# the rollback is non-effectful (a lookup, not a create) and the Canton
# ledger commits the step. The only committed effects are the exercise of
# Gate and the Receipt that Alice creates after the catch.
# Before nodes inside a rollback were left out of the ledger-model view,
# the rolled-back lookup marked the Asset with UNVERIFIED-SEMANTICS:C-08
# and UNVERIFIED-SEMANTICS:C-07, so the Asset assertions were inconclusive
# (exit 6). Now the verdicts are decided on committed nodes only.
# Expected:
#   exit 0; neither UNVERIFIED-SEMANTICS:C-08 nor UNVERIFIED-SEMANTICS:C-07
#   anywhere in the report;
#   try-lookup-then-commit.expect.visible[Alice][Rollback:Receipt] = pass;
#   not_visible Bob and Carol on Rollback:Receipt = pass;
#   not_visible Bob and Carol on Rollback:Asset = pass;
#   step try-lookup-then-commit = ok; every other assertion passes.
# The planted twin rollback-mutant.scenario.yaml must exit 1 with Bob's
# not_visible Rollback:Receipt failing OBSERVED-PRESENT, and Bob and Carol
# not_visible Rollback:Asset must pass in the twin as well.
# On failure the step prints the first error line of the report and of
# cdx's stderr, then the reports, stdout and stderr, so the cause can be
# reviewed. No assertion is loosened to get a pass.
step_rollback_check() {
  local label="rollback-check" rc twin_rc bad=0 report twin first
  live_check_setup "$label"
  live_check_fixture "$label" "$ROLLBACK_REL" 'rollback-committed-*.dar'
  live_check_test "$label" "$LIVE_WORK/rollback" "$LIVE_PROJ" rollback.scenario.yaml
  rc="$LIVE_RC"
  report="$LIVE_WORK/rollback.json"
  [[ "$rc" -eq 0 ]] || { log "${label}: cdx test exited ${rc}, want 0"; bad=1; }
  if [[ -f "$report" ]]; then
    for c in C-08 C-07; do
      if grep -q "UNVERIFIED-SEMANTICS:${c}" "$report"; then
        log "${label}: report still holds UNVERIFIED-SEMANTICS:${c}"; bad=1
      fi
    done
  else
    log "${label}: no report ${report}"; bad=1
  fi
  live_assert_report "${label}" "$report" '{"assertions": {
    "try-lookup-then-commit.expect.visible[Alice][Rollback:Receipt]": ["pass", ""],
    "try-lookup-then-commit.expect.not_visible[Bob][Rollback:Receipt]": ["pass", ""],
    "try-lookup-then-commit.expect.not_visible[Bob][Rollback:Asset]": ["pass", ""],
    "try-lookup-then-commit.expect.not_visible[Carol][Rollback:Receipt]": ["pass", ""],
    "try-lookup-then-commit.expect.not_visible[Carol][Rollback:Asset]": ["pass", ""]},
    "other_assertions_pass": true,
    "steps": {"create-asset": "ok", "create-gate": "ok", "try-lookup-then-commit": "ok"}}' || bad=1
  # The positive Receipt has no observers, so Alice is both the only root
  # informee and the only witness.
  rollback_assert_derived "${label}" "$report" try-lookup-then-commit '["Alice"]' '["Alice"]' || bad=1
  if [[ "$bad" -ne 0 ]]; then
    if [[ -f "$report" ]]; then
      first="$(grep -o '"reason": "[^"]*"' "$report" | grep -v 'STEP-NOT-RUN' | head -n 1 || true)"
      log "${label}: first error line in report: ${first:-none}"
    fi
    first="$(grep -m 1 -i 'error\|fail\|reject' "$LIVE_WORK/rollback.err" || true)"
    log "${label}: first error line on stderr: ${first:-none}"
    printf -- '----- %s: stderr of cdx test -----\n' "$label" >&2
    cat "$LIVE_WORK/rollback.err" >&2 || true
  fi
  # Planted failing twin: rollback-mutant.scenario.yaml runs the same
  # non-effectful rollback, then creates a Receipt that Bob observes.
  # Expected: exit 1; Bob's not_visible Rollback:Receipt fails
  # OBSERVED-PRESENT; Alice's visible and Carol's not_visible pass; the
  # step is ok. A twin that exits 0, or fails for another reason, fails
  # this CI step.
  live_check_test "$label" "$LIVE_WORK/rollback-mutant" "$LIVE_PROJ" rollback-mutant.scenario.yaml
  twin_rc="$LIVE_RC"
  twin="$LIVE_WORK/rollback-mutant.json"
  [[ "$twin_rc" -eq 1 ]] || { log "${label}: planted twin exited ${twin_rc}, want 1"; bad=1; }
  live_assert_report "${label} twin" "$twin" '{"assertions": {
    "try-lookup-then-share.expect.visible[Alice][Rollback:Receipt]": ["pass", ""],
    "try-lookup-then-share.expect.not_visible[Bob][Rollback:Receipt]": ["fail", "OBSERVED-PRESENT"],
    "try-lookup-then-share.expect.not_visible[Bob][Rollback:Asset]": ["pass", ""],
    "try-lookup-then-share.expect.not_visible[Carol][Rollback:Receipt]": ["pass", ""],
    "try-lookup-then-share.expect.not_visible[Carol][Rollback:Asset]": ["pass", ""]},
    "other_assertions_pass": true,
    "steps": {"create-asset": "ok", "create-gate": "ok", "try-lookup-then-share": "ok"}}' || bad=1
  # The twin's derived lists differ by design. The root node is the Gate
  # exercise by Alice, so Alice is the only informee listed in
  # derived.informees. Bob observes the Receipt that the choice creates, so
  # Bob witnesses that nested node and appears in derived.witnesses. The
  # ledger observation of Bob reading the Receipt decides his assertion above.
  rollback_assert_derived "${label} twin" "$twin" try-lookup-then-share '["Alice"]' '["Alice", "Bob"]' || bad=1
  if [[ "$bad" -ne 0 && -f "$twin" ]]; then
    first="$(grep -o '"reason": "[^"]*"' "$twin" | grep -v 'STEP-NOT-RUN' | grep -v 'OBSERVED-PRESENT' | head -n 1 || true)"
    log "${label}: first unexpected reason in twin report: ${first:-none}"
  fi
  live_check_dump "$label" "$report" "$twin"
  live_check_cleanup
  [[ "$bad" -eq 0 ]] || die "${label}: unexpected live result (exit ${rc}, twin exit ${twin_rc}); see the output and reports above"
  log "${label} PASS (exit 0, committed-only verdicts pass, no C-08 or C-07 in the report; planted twin exit 1 with Bob OBSERVED-PRESENT)"
}

# ---- contract-key (C-07) live check -------------------------------------
CONTRACT_KEYS_REL="examples/contract-key-flags"

# contract_keys_assert_report LABEL REPORT main|twin: require exactly the
# steps and assertions listed below, each with its exact outcome and reason.
# An inconclusive result is accepted only where the list names that exact
# inconclusive result; it is never counted as a pass. Every committed step
# must carry a derived view.
contract_keys_assert_report() {
  python3 -I -B - "$@" <<'PY'
import json, sys

label, path, mode = sys.argv[1:4]
main = json.loads(r"""{
  "steps": {
    "create-asset": "ok",
    "create-gate": "ok",
    "fetch-by-id": "ok",
    "rolled-back-fetch-by-key": "ok",
    "fetch-by-key": "ok",
    "exercise-by-key": "ok",
    "lookup-by-key-miss": "ok"
  },
  "assertions": {
    "create-asset.fails": ["pass", ""],
    "create-gate.fails": ["pass", ""],
    "fetch-by-id.fails": ["pass", ""],
    "rolled-back-fetch-by-key.fails": ["pass", ""],
    "fetch-by-key.fails": ["pass", ""],
    "exercise-by-key.fails": ["pass", ""],
    "lookup-by-key-miss.fails": ["pass", ""],
    "fetch-by-id.expect.visible[Alice][Keys:Gate]": ["pass", ""],
    "fetch-by-id.expect.not_visible[Carol][Keys:Asset]": ["pass", ""],
    "rolled-back-fetch-by-key.expect.visible[Alice][Keys:Gate]": ["pass", ""],
    "rolled-back-fetch-by-key.expect.not_visible[Carol][Keys:Asset]": ["pass", ""],
    "fetch-by-key.expect.visible[Alice][Keys:Gate]": ["pass", ""],
    "fetch-by-key.expect.not_visible[Bob][Keys:Asset]": ["pass", ""],
    "fetch-by-key.expect.not_visible[Carol][Keys:Asset]": ["pass", ""],
    "exercise-by-key.expect.visible[Alice][Keys:Gate]": ["pass", ""],
    "exercise-by-key.expect.visible[Alice][Keys:Asset]": ["pass", ""],
    "exercise-by-key.expect.not_visible[Bob][Keys:Asset]": ["pass", ""],
    "exercise-by-key.expect.not_visible[Carol][Keys:Asset]": ["pass", ""],
    "lookup-by-key-miss.expect.visible[Alice][Keys:Gate]": ["pass", ""],
    "lookup-by-key-miss.expect.not_visible[Bob][Keys:Asset]": ["pass", ""],
    "lookup-by-key-miss.expect.not_visible[Carol][Keys:Asset]": ["pass", ""]
  }
}""")
inc = json.loads(r"""{
  "steps": {
    "create-asset": "ok",
    "create-gate": "ok",
    "lookup-by-key-hit": "ok",
    "lookup-n2-hit": "ok"
  },
  "assertions": {
    "create-asset.fails": ["pass", ""],
    "create-gate.fails": ["pass", ""],
    "lookup-by-key-hit.fails": ["pass", ""],
    "lookup-by-key-hit.expect.visible[Alice][Keys:Gate]": ["pass", ""],
    "lookup-by-key-hit.expect.not_visible[Bob][Keys:Asset]": ["pass", ""],
    "lookup-by-key-hit.expect.not_visible[Carol][Keys:Asset]": ["pass", ""],
    "lookup-n2-hit.fails": ["pass", ""],
    "lookup-n2-hit.expect.visible[Alice][Keys:Gate]": ["pass", ""],
    "lookup-n2-hit.expect.not_visible[Bob][Keys:Asset]": ["pass", ""],
    "lookup-n2-hit.expect.not_visible[Carol][Keys:Asset]": ["pass", ""]
  }
}""")
fetch_informee = json.loads(r"""{
  "steps": {
    "create-asset": "ok",
    "create-gate": "ok",
    "fetch-by-id": "ok",
    "rolled-back-fetch-by-key": "ok",
    "fetch-by-key": "ok"
  },
  "assertions": {
    "create-asset.fails": ["pass", ""],
    "create-gate.fails": ["pass", ""],
    "fetch-by-id.fails": ["pass", ""],
    "rolled-back-fetch-by-key.fails": ["pass", ""],
    "fetch-by-key.fails": ["pass", ""],
    "fetch-by-id.expect.not_visible[Alice][Keys:Asset]": ["fail", "MODEL-PROVEN-PRESENT"],
    "fetch-by-id.expect.not_visible[Bob][Keys:Asset]": ["pass", ""],
    "fetch-by-id.expect.not_visible[Carol][Keys:Asset]": ["pass", ""],
    "rolled-back-fetch-by-key.expect.not_visible[Alice][Keys:Asset]": ["pass", ""],
    "fetch-by-key.expect.not_visible[Alice][Keys:Asset]": ["fail", "MODEL-PROVEN-PRESENT"],
    "fetch-by-key.expect.not_visible[Bob][Keys:Asset]": ["pass", ""],
    "fetch-by-key.expect.not_visible[Carol][Keys:Asset]": ["pass", ""]
  }
}""")
twin = json.loads(r"""{
  "steps": {
    "create-asset": "ok",
    "create-gate": "ok",
    "fetch-and-share": "ok",
    "exercise-and-share": "ok",
    "lookup-and-share": "ok"
  },
  "assertions": {
    "create-asset.fails": ["pass", ""],
    "create-gate.fails": ["pass", ""],
    "fetch-and-share.fails": ["pass", ""],
    "exercise-and-share.fails": ["pass", ""],
    "lookup-and-share.fails": ["pass", ""],
    "fetch-and-share.expect.not_visible[Carol][Keys:Asset]": ["fail", "OBSERVED-PRESENT"],
    "exercise-and-share.expect.not_visible[Carol][Keys:Asset]": ["fail", "OBSERVED-PRESENT"],
    "lookup-and-share.expect.not_visible[Carol][Keys:Asset]": ["fail", "OBSERVED-PRESENT"],
    "invariants[0].never": ["fail", "OBSERVED-PRESENT"]
  }
}""")
witnesses = json.loads(r"""{
  "steps": {
    "create-asset": "ok",
    "create-actor-holder": "ok",
    "actor-fetch": "ok",
    "create-ancestor-asset": "ok",
    "create-ancestor-holder": "ok",
    "ancestor-fetch": "ok"
  },
  "assertions": {
    "create-asset.fails": [
      "pass",
      ""
    ],
    "create-actor-holder.fails": [
      "pass",
      ""
    ],
    "actor-fetch.fails": [
      "pass",
      ""
    ],
    "create-ancestor-asset.fails": [
      "pass",
      ""
    ],
    "create-ancestor-holder.fails": [
      "pass",
      ""
    ],
    "ancestor-fetch.fails": [
      "pass",
      ""
    ],
    "actor-fetch.expect.not_visible[Alice][Keys:Asset]": [
      "pass",
      ""
    ],
    "actor-fetch.expect.not_visible[Bob][Keys:Asset]": [
      "pass",
      ""
    ],
    "actor-fetch.expect.not_visible[Carol][Keys:Asset]": [
      "pass",
      ""
    ],
    "ancestor-fetch.expect.not_visible[Alice][Keys:Asset]": [
      "pass",
      ""
    ],
    "ancestor-fetch.expect.not_visible[Bob][Keys:Asset]": [
      "pass",
      ""
    ],
    "ancestor-fetch.expect.not_visible[Carol][Keys:Asset]": [
      "pass",
      ""
    ]
  }
}""")
witness_twin = json.loads(r"""{
  "steps": {
    "create-asset": "ok",
    "create-actor-holder": "ok",
    "actor-fetch": "ok",
    "create-ancestor-asset": "ok",
    "create-ancestor-holder": "ok",
    "ancestor-fetch": "ok"
  },
  "assertions": {
    "create-asset.fails": [
      "pass",
      ""
    ],
    "create-actor-holder.fails": [
      "pass",
      ""
    ],
    "actor-fetch.fails": [
      "pass",
      ""
    ],
    "create-ancestor-asset.fails": [
      "pass",
      ""
    ],
    "create-ancestor-holder.fails": [
      "pass",
      ""
    ],
    "ancestor-fetch.fails": [
      "pass",
      ""
    ],
    "actor-fetch.expect.not_visible[Alice][Keys:Asset]": [
      "fail",
      "MODEL-PROVEN-PRESENT"
    ],
    "actor-fetch.expect.not_visible[Bob][Keys:Asset]": [
      "fail",
      "MODEL-PROVEN-PRESENT"
    ],
    "actor-fetch.expect.not_visible[Carol][Keys:Asset]": [
      "pass",
      ""
    ],
    "ancestor-fetch.expect.not_visible[Alice][Keys:Asset]": [
      "fail",
      "MODEL-PROVEN-PRESENT"
    ],
    "ancestor-fetch.expect.not_visible[Bob][Keys:Asset]": [
      "fail",
      "MODEL-PROVEN-PRESENT"
    ],
    "ancestor-fetch.expect.not_visible[Carol][Keys:Asset]": [
      "pass",
      ""
    ]
  }
}""")
want = {"main": main, "inc": inc, "fetch-informee": fetch_informee, "twin": twin, "witnesses": witnesses, "witness-twin": witness_twin}[mode]
try:
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
except Exception as e:
    print("%s: cannot read report %s: %s" % (label, path, e), file=sys.stderr)
    sys.exit(1)

errors = []

# Compare the complete set of entries: missing, duplicate and extra entries
# all fail, as does any difference in status, outcome or reason.
def compare(kind, entries, value, expected):
    got = {}
    for entry in entries:
        got.setdefault(entry.get("id"), []).append(value(entry))
    for key in sorted(set(got) | set(expected), key=str):
        if key not in expected:
            errors.append("unexpected %s %r: %r" % (kind, key, got[key]))
        elif got.get(key) != [expected[key]]:
            errors.append("%s %s: got %r, want %r" % (kind, key, got.get(key), [expected[key]]))
        else:
            print("%s: %s %s: %s (as expected)" % (label, kind, key, json.dumps(expected[key])), file=sys.stderr)

compare("step", doc.get("steps", []), lambda s: s.get("status"), want["steps"])
compare("assertion", doc.get("assertions", []),
        lambda a: [a.get("outcome"), a.get("reason", "")], want["assertions"])
for s in doc.get("steps", []):
    if not s.get("derived"):
        errors.append("step %s has no derived view" % s.get("id"))
for a in doc.get("assertions", []):
    if a.get("reason") == "UNVERIFIED-SEMANTICS:C-07":
        if a.get("evidence", {}).get("unverified") != ["C-07"]:
            errors.append("assertion %s does not list exactly C-07 as unverified" % a.get("id"))
backend = doc.get("meta", {}).get("backend")
if backend != "sandbox":
    errors.append("meta.backend: got %r, want sandbox" % (backend,))
for e in errors:
    print("%s: %s" % (label, e), file=sys.stderr)
sys.exit(1 if errors else 0)
PY
}

# contract_keys_assert_rollback REPORT: require that the dry run of the
# rolled-back step contains a decoded V3 fetch of Keys:Asset inside a
# rollback node, so the passing rollback step is not vacuous.
contract_keys_assert_rollback() {
  python3 -I -B - "$1" <<'PY'
import json, sys

try:
    with open(sys.argv[1], encoding="utf-8") as f:
        doc = json.load(f)
except Exception as e:
    print("contract-keys-check: cannot read rollback dry run: %s" % e, file=sys.stderr)
    sys.exit(1)

found = []

# Walk the prepared tree, remembering whether any ancestor is a rollback.
def walk(nodes, rolled):
    for n in nodes or []:
        inside = rolled or n.get("kind") == "rollback"
        if n.get("kind") == "fetch" and str(n.get("templateId", "")).endswith(":Keys:Asset"):
            found.append((inside, n.get("rolledBack") is True))
        walk(n.get("children"), inside)

walk(doc.get("tree"), False)
version = doc.get("normalized", {}).get("transactionVersion")
if doc.get("outcome") != "interpretable" or version != "2" or found != [(True, True)]:
    print("contract-keys-check: rollback dry run: outcome %r, version %r, Asset fetches %r; "
          "want interpretable V3 transaction version 2 with one rolled-back fetch"
          % (doc.get("outcome"), version, found), file=sys.stderr)
    sys.exit(1)
print("contract-keys-check: rollback dry run contains one rolled-back fetch of Keys:Asset", file=sys.stderr)
PY
}

# contract_keys_assert_witness_tree REPORT actor-fetch|ancestor-fetch:
# require that the prepared tree of the planted twin has the distinct
# witness shape that the live scenario claims to cover.
contract_keys_assert_witness_tree() {
  python3 -I -B - "$1" "$2" <<'PY'
import json, sys

label, path, step = "contract-keys-check", sys.argv[1], sys.argv[2]
try:
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
except Exception as e:
    print("%s: cannot read %s dry run: %s" % (label, step, e), file=sys.stderr)
    sys.exit(1)

tree = doc.get("tree") or []
root = tree[0] if len(tree) == 1 else {}
children = root.get("children") or []
child = children[0] if len(children) == 1 else {}
if step == "actor-fetch":
    want = (["Alice"], ["Bob"], ["Alice"], ["Alice", "Bob"])
else:
    want = (["Bob"], ["Alice"], ["Alice"], ["Alice"])
got = (root.get("signatories"), root.get("actingParties"),
       child.get("signatories"), child.get("actingParties"))
ok = (doc.get("outcome") == "interpretable"
      and root.get("kind") == "exercise"
      and str(root.get("templateId", "")).endswith(":Keys:WitnessHolder")
      and child.get("kind") == "fetch"
      and str(child.get("templateId", "")).endswith(":Keys:Asset")
      and got == want)
if step == "ancestor-fetch":
    ok = ok and "Bob" not in (child.get("stakeholders") or [])
if not ok:
    print("%s: %s dry run: unexpected tree; root signatories and actors, fetch signatories and actors = %r, want %r"
          % (label, step, got, want), file=sys.stderr)
    sys.exit(1)
print("%s: %s dry run has the expected fetch witnesses" % (label, step), file=sys.stderr)
PY
}

# step_contract_keys_check: build the contract-key fixture and run seven
# live checks.
#   1. keys.scenario.yaml must exit 0. Committed fetchByKey, non-consuming
#      exerciseByKey, and exhaustive negative lookupByKey pass alongside
#      the by-id fetch control and rolled-back fetchByKey.
#   2. keys-inconclusive.scenario.yaml must exit 0. A positive lookupByKey
#      (non-exhaustive, because lookupByKey asks for one contract) and an
#      exhaustive positive lookupNByKey pass not_visible for Bob, the
#      Asset observer, and Carol, a non-stakeholder.
#   3. keys-mutant.scenario.yaml must exit 1. Carol reads a Keys:Asset event
#      after fetchByKey, exerciseByKey, and negative lookupByKey, so all
#      three not_visible assertions and the never invariant fail
#      OBSERVED-PRESENT.
#   4. keys-fetch-informee.scenario.yaml must exit 1. Alice, a signatory
#      and acting party of the committed fetch by contract id and of the
#      committed fetch by key, gets fail MODEL-PROVEN-PRESENT for
#      not_visible Keys:Asset; Bob (contract observer only) and Carol
#      pass, and Alice passes after the rolled-back fetch by key.
#   5. A dry run confirms that the rolled-back step's prepared tree holds
#      the rolled-back fetch.
#   6. keys-fetch-witnesses.scenario.yaml must exit 0. Its fetches are
#      rolled back, and every not_visible assertion passes.
#   7. keys-fetch-witnesses-twin.scenario.yaml must exit 1. It commits the
#      same fetches. Bob is the acting party of actor-fetch and is not a
#      signatory of the Asset; in ancestor-fetch Bob witnesses the fetch only
#      through the ancestor exercise. Alice and Bob fail MODEL-PROVEN-PRESENT
#      in both steps, and Carol passes.
# Any other result fails the CI step.
step_contract_keys_check() {
  local label="contract-keys-check" main_rc inc_rc fi_rc twin_rc wit_rc wit_twin_rc dry_rc=0 bad=0
  live_check_setup "$label"
  live_check_fixture "$label" "$CONTRACT_KEYS_REL" 'contract-key-flags-*.dar'

  live_check_test "$label" "$LIVE_WORK/keys" "$LIVE_PROJ" keys.scenario.yaml
  main_rc="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/keys-inconclusive" "$LIVE_PROJ" keys-inconclusive.scenario.yaml
  inc_rc="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/keys-fetch-informee" "$LIVE_PROJ" keys-fetch-informee.scenario.yaml
  fi_rc="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/keys-mutant" "$LIVE_PROJ" keys-mutant.scenario.yaml
  twin_rc="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/keys-fetch-witnesses" "$LIVE_PROJ" keys-fetch-witnesses.scenario.yaml
  wit_rc="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/keys-fetch-witnesses-twin" "$LIVE_PROJ" keys-fetch-witnesses-twin.scenario.yaml
  wit_twin_rc="$LIVE_RC"

  [[ "$main_rc" -eq 0 ]] || { log "$label: keys.scenario.yaml exited $main_rc, want 0 (pass)"; bad=1; }
  contract_keys_assert_report "$label main" "$LIVE_WORK/keys.json" main || bad=1
  [[ "$inc_rc" -eq 0 ]] || { log "$label: keys-inconclusive.scenario.yaml exited $inc_rc, want 0 (positive lookups decided)"; bad=1; }
  contract_keys_assert_report "$label inc" "$LIVE_WORK/keys-inconclusive.json" inc || bad=1
  [[ "$fi_rc" -eq 1 ]] || { log "$label: keys-fetch-informee.scenario.yaml exited $fi_rc, want 1 (fail)"; bad=1; }
  contract_keys_assert_report "$label fetch-informee" "$LIVE_WORK/keys-fetch-informee.json" fetch-informee || bad=1
  [[ "$twin_rc" -eq 1 ]] || { log "$label: planted failing twin exited $twin_rc, want 1"; bad=1; }
  contract_keys_assert_report "$label twin" "$LIVE_WORK/keys-mutant.json" twin || bad=1
  [[ "$wit_rc" -eq 0 ]] || { log "$label: keys-fetch-witnesses.scenario.yaml exited $wit_rc, want 0 (pass)"; bad=1; }
  contract_keys_assert_report "$label witnesses" "$LIVE_WORK/keys-fetch-witnesses.json" witnesses || bad=1
  [[ "$wit_twin_rc" -eq 1 ]] || { log "$label: keys-fetch-witnesses-twin.scenario.yaml exited $wit_twin_rc, want 1"; bad=1; }
  contract_keys_assert_report "$label witness-twin" "$LIVE_WORK/keys-fetch-witnesses-twin.json" witness-twin || bad=1

  (cd "$LIVE_PROJ" && reap_run "$label rollback dry run" "$LIVE_BIN" dry-run keys.scenario.yaml \
      --step rolled-back-fetch-by-key --format json) >"$LIVE_WORK/rollback-dry.json" 2>"$LIVE_WORK/rollback-dry.err" || dry_rc=$?
  [[ "$dry_rc" -eq 0 ]] || { log "$label: rollback dry run exited $dry_rc, want 0"; bad=1; }
  cat "$LIVE_WORK/rollback-dry.err" >&2 || true
  contract_keys_assert_rollback "$LIVE_WORK/rollback-dry.json" || bad=1

  local wit_step wit_dry_rc
  for wit_step in actor-fetch ancestor-fetch; do
    wit_dry_rc=0
    (cd "$LIVE_PROJ" && reap_run "$label $wit_step dry run" "$LIVE_BIN" dry-run keys-fetch-witnesses-twin.scenario.yaml \
        --step "$wit_step" --format json) >"$LIVE_WORK/$wit_step-dry.json" 2>"$LIVE_WORK/$wit_step-dry.err" || wit_dry_rc=$?
    [[ "$wit_dry_rc" -eq 0 ]] || { log "$label: $wit_step dry run exited $wit_dry_rc, want 0"; bad=1; }
    if [[ "$wit_dry_rc" -ne 0 ]]; then cat "$LIVE_WORK/$wit_step-dry.err" >&2 || true; fi
    contract_keys_assert_witness_tree "$LIVE_WORK/$wit_step-dry.json" "$wit_step" || bad=1
  done

  live_check_dump "$label" "$LIVE_WORK/keys.json" "$LIVE_WORK/keys-inconclusive.json" "$LIVE_WORK/keys-fetch-informee.json" "$LIVE_WORK/keys-mutant.json" "$LIVE_WORK/keys-fetch-witnesses.json" "$LIVE_WORK/keys-fetch-witnesses-twin.json" "$LIVE_WORK/rollback-dry.json"
  live_check_cleanup
  [[ "$bad" -eq 0 ]] || die "$label: unexpected live result (main exit $main_rc, inc exit $inc_rc, fetch-informee exit $fi_rc, twin exit $twin_rc, witnesses exit $wit_rc, witness twin exit $wit_twin_rc, dry-run exit $dry_rc); see the reports above"
  log "$label PASS (main exit 0 with decided C-07 verdicts; positive lookup exit 0; fetch informee exit 1 MODEL-PROVEN-PRESENT; planted twin exit 1 with OBSERVED-PRESENT; witness control exit 0; witness twin exit 1 MODEL-PROVEN-PRESENT)"
}

# BEGIN prepare-spike (M3 S0-ci, plan question Q-M3-1)
# One auth-off dpm sandbox on its own explicit port block, then
# tooling/spike/prepare_spike.py against its JSON Ledger API only
# (POST /v2/interactive-submission/prepare). All spike logic lives in the
# Python script; this block only starts and stops the sandbox around it.
# The script never calls execute or submit, checks that the ledger end is
# unchanged after every prepare, reads no token and prints its captured
# files as bounded base64 blocks. No secret, no new tool, no new pin.
S0_PORTS=(18901 18902 18903 18904 18905 18906)  # ledger, admin, seq-pub, seq-adm, med-adm, json
S0_WORK=""

# EXIT trap of step_prepare_spike: stop the sandbox group (sandbox_stop also
# prints the filtered log tail), then remove the work directory.
s0_on_exit() {
  sandbox_stop
  if [[ -n "$S0_WORK" ]]; then rm -rf -- "$S0_WORK"; fi
  S0_WORK=""
}

step_prepare_spike() {
  assert_dpm_cli
  [[ -f "$SMOKE_DAR" ]] || die "prepare-spike: run daml-build first (missing ${SMOKE_DAR})"
  local p busy portfile out rc=0 waited=0 port="" pgid
  for p in "${S0_PORTS[@]}"; do
    busy="$(ss -ltnH "sport = :${p}")"
    [[ -z "$busy" ]] || die "prepare-spike: port ${p} already in use before sandbox start"
  done
  S0_WORK="$(mktemp -d "${TOOLS_DIR}/s0-spike.XXXXXX")" || die "prepare-spike: mktemp failed"
  SANDBOX_LOG="${S0_WORK}/sandbox.log"; portfile="${S0_WORK}/canton-ports.json"; out="${S0_WORK}/out"
  trap s0_on_exit EXIT
  # Same start as the S4 sandboxes (explicit ports, own process group, auth off).
  (cd "${SMOKE_DIR}/test" && CANTON_AUTOMATIC_PROTOCOL_VERSION=1 DPM_AUTO_INSTALL=false \
    exec setsid "$(dpm_bin)" sandbox \
      --ledger-api-port "${S0_PORTS[0]}" --admin-api-port "${S0_PORTS[1]}" \
      --sequencer-public-port "${S0_PORTS[2]}" --sequencer-admin-port "${S0_PORTS[3]}" \
      --mediator-admin-port "${S0_PORTS[4]}" --json-api-port "${S0_PORTS[5]}" \
      --canton-port-file "$portfile" </dev/null >"$SANDBOX_LOG" 2>&1) &
  SANDBOX_PGID=$!
  spawned_leader_register "$SANDBOX_PGID" || true   # Refs: CI-RUNNER-KILLS: kill_group only signals registered leaders
  pgid="$(ps -o pgid= -p "$SANDBOX_PGID" 2>/dev/null | tr -d ' ' || true)"
  [[ "$pgid" == "$SANDBOX_PGID" ]] || die "prepare-spike: sandbox is not its own process group leader (pid ${SANDBOX_PGID}, pgid '${pgid}')"
  until port="$(ledger_port_from "$portfile")"; do
    proc_alive "$SANDBOX_PGID" || die "prepare-spike: sandbox exited before it became ready"
    (( waited < SANDBOX_READY_TIMEOUT )) || die "prepare-spike: sandbox not ready within ${SANDBOX_READY_TIMEOUT}s"
    sleep 2; waited=$((waited + 2))
  done
  [[ "$port" == "${S0_PORTS[0]}" ]] || die "prepare-spike: unexpected ledger API port '${port}'"
  grep -F -- "Picked up JAVA_TOOL_OPTIONS: -XX:-UseBASE64Intrinsics" "$SANDBOX_LOG" >/dev/null \
    || die "prepare-spike: sandbox JVM did not pick up JAVA_TOOL_OPTIONS"
  log "prepare-spike: sandbox ready (ledger ${port}, json ${S0_PORTS[5]}) after ~${waited}s"
  sandbox_check_sockets "prepare-spike after start" || die "prepare-spike: socket check failed (after start)"
  python3 -I -B tooling/spike/prepare_spike.py \
    --base-url "http://127.0.0.1:${S0_PORTS[5]}" --dar "$SMOKE_DAR" --out "$out" \
    --sdk-version "$(pin SDK_VERSION)" --dpm-version "$(pin DPM_VERSION)" \
    --sandbox-cmd "CANTON_AUTOMATIC_PROTOCOL_VERSION=1 DPM_AUTO_INSTALL=false dpm sandbox --ledger-api-port ${S0_PORTS[0]} --admin-api-port ${S0_PORTS[1]} --sequencer-public-port ${S0_PORTS[2]} --sequencer-admin-port ${S0_PORTS[3]} --mediator-admin-port ${S0_PORTS[4]} --json-api-port ${S0_PORTS[5]} --canton-port-file <tmp> (cwd ${SMOKE_DIR}/test, dpm $(pin DPM_VERSION), sdk $(pin SDK_VERSION), auth off)" \
    || rc=$?
  sandbox_check_sockets "prepare-spike after spike" || die "prepare-spike: socket check failed (after spike)"
  s0_on_exit
  trap - EXIT
  for p in "${S0_PORTS[@]}"; do
    busy="$(ss -ltnH "sport = :${p}")"
    [[ -z "$busy" ]] || die "prepare-spike: port ${p} still in use after sandbox stop"
  done
  [[ "$rc" -eq 0 ]] || die "prepare-spike: spike exited ${rc} (1 = a safety invariant or an expected row failed, 2 = setup error)"
  log "prepare-spike PASS"
}

# step_prepare_spike_selftest: no dpm, no java. Offline fake-sandbox tests of
# the spike script (ledger-end and no-execute twins must fail closed), bash -n
# of ci.sh, and the workflow wiring (sdk job runs prepare-spike, go job runs
# this selftest), with a failing twin for the wiring check.
step_prepare_spike_selftest() {
  bash -n "$ROOT/ci.sh" || die "prepare-spike-selftest: bash -n ci.sh failed"
  python3 -I -B tooling/spike/prepare_spike_test.py || die "prepare-spike-selftest: tooling/spike/prepare_spike_test.py failed"
  scaffold_job_has .github/workflows/ci.yml sdk prepare-spike || die "prepare-spike-selftest: the sdk job does not run ./ci.sh prepare-spike"
  scaffold_job_has .github/workflows/ci.yml go prepare-spike-selftest || die "prepare-spike-selftest: the go job does not run ./ci.sh prepare-spike-selftest"
  local tmp; tmp="$(mktemp "${TMPDIR:-/tmp}/cdx-s0-ciyml-XXXXXX")"
  grep -v -- '\./ci\.sh prepare-spike$' .github/workflows/ci.yml >"$tmp" || true
  if scaffold_job_has "$tmp" sdk prepare-spike; then rm -f -- "$tmp"; die "prepare-spike-selftest: wiring check passed on a copy with no prepare-spike step"; fi
  rm -f -- "$tmp"
  log "prepare-spike-selftest PASS"
}
# END prepare-spike

# BEGIN proto-gen
# M3 S5 (#68) with the #69 regen check pulled forward (independent security review B-5 intake, conditions C-1..C-12).
# proto-gen: regenerate internal/prepared/pb offline and compare it with the checked-in tree.
#   1. Static gate on internal/prepared/buf.yaml and buf.gen.yaml (local plugin only, no BSR) (C-5).
#   2. buf from its versions.env pin through fetch_verified; sha256 checked before chmod/exec (C-2, C-3).
#   3. protoc-gen-go built from the go.mod/go.sum-pinned google.golang.org/protobuf: a
#      go.sum-verified go mod download, then an offline GOPROXY=off CGO_ENABLED=0 go build, and
#      the binary's module line must carry the exact go.sum h1 hash (C-4). No versions.env row:
#      the plugin pin is go.mod/go.sum.
#   4. One digest-pinned ubuntu:24.04 container (the image quickstart-verify already uses) with
#      --network none and the hardening flags; read-only mounts of the two tools and a staged copy
#      of the protos and buf config, one empty writable output directory; no repo root, no .git, no
#      docker.sock, no environment beyond HOME/PATH/BUF_CACHE_DIR (C-6, C-9). Inside it, a TCP
#      connect to 1.1.1.1:443 and a DNS lookup of buf.build must both fail before buf generate runs.
#      A control container with the default bridge network runs the same probe and must reach both,
#      otherwise the probe proves nothing and the step fails (C-6).
#   5. Every generated file must carry the protoc-gen-go v<go.sum version> header line; the step adds
#      a "buf v<BUF_VERSION>" line under it (protoc-gen-go cannot know the driver version), and fails on
#      any grpc or genproto text (C-10). Then a full diff -r against internal/prepared/pb (stale, extra
#      and missing files all fail) (C-7). When there is no checked-in tree yet, or on drift, the
#      generated files are printed as bounded, sha256-tagged base64 blocks
#      (-----BEGIN CDX-PROTOGEN-FILE name=... bytes=N sha256=H-----) and the step fails.
# proto-gen-selftest: no docker, no network. Failing twins for the static gate (each forbidden form),
#   the drift check (stale, extra, missing), the header stamp and import gate, the probe verdicts,
#   the docker argument set, the buf bad-hash path (C-8) and the ci.yml wiring.
# CI-IMAGE-MIRROR: the proto-gen image is pulled from mirror.gcr.io (Google's public pull-through cache of
# Docker Hub) instead of Docker Hub itself. Since about 2026-12-16 20:28Z Docker Hub refused anonymous
# pulls from GitHub's shared runner IPs ("toomanyrequests: too many failed login attempts" /
# "unauthorized: incorrect username or password"; no docker login exists in this repository). The digest
# is unchanged, and the same digest means the same bytes: the image is still the Docker Hub official
# image ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391.
PROTO_GEN_IMAGE='mirror.gcr.io/library/ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391'
PROTO_GEN_DIR='internal/prepared'
PROTO_GEN_PB='internal/prepared/pb'
PROTO_GEN_MAX_FILES=32
PROTO_GEN_MAX_FILE_BYTES=1048576
PROTO_GEN_MAX_TOTAL_BYTES=4194304

# proto_gen_static_gate FILE...: fail on any BSR, remote or non-local plugin/input form.
proto_gen_static_gate() {
  local f bad
  for f in "$@"; do
    [[ -f "$f" ]] || { printf 'proto-gen: missing %s\n' "$f" >&2; return 1; }
    bad="$(grep -nE 'remote:|buf\.build/|deps:|protoc_builtin|git_repo|tarball|zip_archive|module:|://' "$f" || true)"
    if [[ -n "$bad" ]]; then printf 'proto-gen: forbidden form in %s: %s\n' "$f" "$bad" >&2; return 1; fi
    bad="$(grep -nE '^[[:space:]-]*local:' "$f" | grep -vE '^[0-9]+:[[:space:]-]*local:[[:space:]]*protoc-gen-go[[:space:]]*$' || true)"
    if [[ -n "$bad" ]]; then printf 'proto-gen: only "local: protoc-gen-go" is allowed in %s: %s\n' "$f" "$bad" >&2; return 1; fi
  done
  grep -qE '^[[:space:]-]*local:[[:space:]]*protoc-gen-go[[:space:]]*$' "${@: -1}" || { printf 'proto-gen: no local protoc-gen-go plugin in %s\n' "${@: -1}" >&2; return 1; }
}

# proto_gen_protobuf_pin: print "<version> <h1>" of the google.golang.org/protobuf zip line in go.sum
# (exactly one), and check go.mod requires the same version.
proto_gen_protobuf_pin() {
  local lines v h
  lines="$(awk '$1=="google.golang.org/protobuf" && $2 !~ /\/go\.mod$/ {print $2" "$3}' go.sum)"
  [[ "$(printf '%s\n' "$lines" | grep -c .)" -eq 1 ]] || die "proto-gen: go.sum must have exactly one google.golang.org/protobuf zip line"
  v="${lines%% *}"; h="${lines#* }"
  [[ "$v" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ && "$h" =~ ^h1:[A-Za-z0-9+/=]+$ ]] || die "proto-gen: bad protobuf go.sum line"
  awk -v v="$v" '($1=="google.golang.org/protobuf" && $2==v) || ($1=="require" && $2=="google.golang.org/protobuf" && $3==v) {ok=1} END {exit !ok}' go.mod || die "proto-gen: go.mod does not require google.golang.org/protobuf ${v}"
  printf '%s %s\n' "$v" "$h"
}

# proto_gen_install_buf DIR: fetch the pinned buf into DIR/buf. The download is hash-checked by
# fetch_verified before it is made executable; nothing runs it on the host.
proto_gen_install_buf() {
  local dir="$1" v url sha dl
  v="$(pin BUF_VERSION)"; url="$(pin BUF_LINUX_AMD64_URL)"; sha="$(pin BUF_LINUX_AMD64_SHA256)"
  [[ "$url" == "https://github.com/bufbuild/buf/releases/download/v${v}/buf-Linux-x86_64" ]] || die "proto-gen: BUF_LINUX_AMD64_URL is not the v${v} buf-Linux-x86_64 release asset"
  dl="${dir}/buf.download"
  rm -f -- "$dl" "${dir}/buf"
  fetch_verified "$url" "$dl" "$sha" || { rm -f -- "$dl"; die "proto-gen: buf download failed its sha256 check"; }
  install -m 0755 "$dl" "${dir}/buf"
  rm -f -- "$dl"
  log "proto-gen: buf ${v} sha256 ${sha} ($(file -b "${dir}/buf" 2>/dev/null || echo 'file(1) unavailable'))"
}

# proto_gen_build_plugin DIR: build protoc-gen-go into DIR from the go.sum-pinned protobuf module.
proto_gen_build_plugin() {
  local dir="$1" pinline v h
  pinline="$(proto_gen_protobuf_pin)"; v="${pinline%% *}"; h="${pinline#* }"
  GOFLAGS=-mod=readonly go mod download google.golang.org/protobuf || die "proto-gen: go mod download google.golang.org/protobuf failed"
  GOPROXY=off GOFLAGS=-mod=readonly GOTOOLCHAIN=local CGO_ENABLED=0 \
    go build -trimpath -o "${dir}/protoc-gen-go" google.golang.org/protobuf/cmd/protoc-gen-go || die "proto-gen: offline build of protoc-gen-go failed"
  go version -m "${dir}/protoc-gen-go" \
    | awk -v v="$v" -v h="$h" '$1=="mod" && $2=="google.golang.org/protobuf" && $3==v && $4==h {ok=1} END {exit !ok}' \
    || die "proto-gen: protoc-gen-go module line is not google.golang.org/protobuf ${v} ${h}"
  log "proto-gen: protoc-gen-go ${v} ${h} sha256 $(sha256sum "${dir}/protoc-gen-go" | cut -d' ' -f1)"
}

# proto_gen_docker_args NETWORK TOOLS SRC OUT: print the docker run arguments, one per line.
proto_gen_docker_args() {
  printf '%s\n' run --rm --network "$1" --read-only --tmpfs /tmp:rw,noexec,nosuid,size=256m \
    --user "$(id -u):$(id -g)" --cap-drop=ALL --security-opt no-new-privileges \
    --pids-limit 256 --memory 1g \
    -e HOME=/tmp -e BUF_CACHE_DIR=/tmp/buf-cache -e PATH=/tools:/usr/bin:/bin \
    -v "$2:/tools:ro" -v "$3:/src:ro" -v "$4:/out:rw" -w /src "$PROTO_GEN_IMAGE"
}

# Probe run inside a container: prints tcp:<reachable|unreachable> and dns:<reachable|unreachable>.
PROTO_GEN_PROBE='if timeout 5 bash -c "exec 3<>/dev/tcp/1.1.1.1/443" 2>/dev/null; then echo tcp:reachable; else echo tcp:unreachable; fi; if timeout 5 getent hosts buf.build >/dev/null 2>&1; then echo dns:reachable; else echo dns:unreachable; fi'

# proto_gen_check_probe MODE OUTPUT: MODE offline needs both unreachable; control needs both reachable.
proto_gen_check_probe() {
  local mode="$1" out="$2" want
  if [[ "$mode" == offline ]]; then want=unreachable; else want=reachable; fi
  grep -qx "tcp:${want}" <<<"$out" && grep -qx "dns:${want}" <<<"$out" && return 0
  if [[ "$mode" == offline ]]; then
    printf 'proto-gen: the --network none container reached the network (%s)\n' "$(tr '\n' ' ' <<<"$out")" >&2
  else
    printf 'proto-gen: inconclusive, the control container with the default network could not reach the probe targets (%s)\n' "$(tr '\n' ' ' <<<"$out")" >&2
  fi
  return 1
}

# proto_gen_stamp DIR PGG_VERSION BUF_VERSION: header check, buf stamp and import gate on DIR/**/*.pb.go.
proto_gen_stamp() {
  local dir="$1" pv="$2" bv="$3" f n tmp
  n="$(find "$dir" -type f -name '*.pb.go' | wc -l)"
  [[ "$n" -ge 1 ]] || { printf 'proto-gen: no generated .pb.go files\n' >&2; return 1; }
  [[ -z "$(find "$dir" -type f ! -name '*.pb.go')" ]] || { printf 'proto-gen: unexpected non-.pb.go output\n' >&2; return 1; }
  while IFS= read -r f; do
    [[ "$(grep -cxF "// 	protoc-gen-go ${pv}" "$f")" -eq 1 ]] || { printf 'proto-gen: %s lacks the "protoc-gen-go %s" header line\n' "$f" "$pv" >&2; return 1; }
    if grep -nE 'grpc|genproto' "$f" >&2; then printf 'proto-gen: grpc or genproto in %s\n' "$f" >&2; return 1; fi
    tmp="${f}.stamp"
    awk -v pv="$pv" -v bv="$bv" '{print} $0 == "// \tprotoc-gen-go " pv {print "// \tbuf           v" bv}' "$f" >"$tmp" && mv -- "$tmp" "$f"
  done < <(find "$dir" -type f -name '*.pb.go' | LC_ALL=C sort)
}

# proto_gen_print_blocks DIR: print each file under DIR as a bounded base64 block.
proto_gen_print_blocks() {
  local dir="$1" f rel bytes total=0 count=0
  while IFS= read -r f; do
    rel="${f#"$dir"/}"
    [[ "$rel" =~ ^[A-Za-z0-9._/-]+$ && "$rel" != *..* ]] || { printf 'proto-gen: refusing to print odd name %q\n' "$rel" >&2; return 1; }
    bytes="$(stat -c %s "$f")"; total=$((total + bytes)); count=$((count + 1))
    (( count <= PROTO_GEN_MAX_FILES && bytes <= PROTO_GEN_MAX_FILE_BYTES && total <= PROTO_GEN_MAX_TOTAL_BYTES )) || { printf 'proto-gen: output exceeds the print bounds\n' >&2; return 1; }
    printf -- '-----BEGIN CDX-PROTOGEN-FILE name=%s bytes=%s sha256=%s-----\n' "$rel" "$bytes" "$(sha256sum "$f" | cut -d' ' -f1)"
    base64 -w 76 "$f"
    printf -- '-----END CDX-PROTOGEN-FILE name=%s-----\n' "$rel"
  done < <(find "$dir" -type f | LC_ALL=C sort)
}

# proto_gen_compare GENERATED CHECKED_IN: 0 when the trees are identical (diff -r), else print and fail.
proto_gen_compare() {
  local gen="$1" chk="$2"
  if [[ ! -d "$chk" ]]; then
    printf 'proto-gen: no checked-in tree at %s; generated files follow\n' "$chk" >&2
    proto_gen_print_blocks "$gen"; return 1
  fi
  if diff -r "$gen" "$chk" >&2; then return 0; fi
  printf 'proto-gen: checked-in %s differs from the regenerated tree; generated files follow\n' "$chk" >&2
  proto_gen_print_blocks "$gen"; return 1
}

step_proto_gen() {
  local work tools src out pinline pv control offline rc=0
  proto_gen_static_gate "${PROTO_GEN_DIR}/buf.yaml" "${PROTO_GEN_DIR}/buf.gen.yaml" || die "proto-gen: static gate failed"
  command -v docker >/dev/null || die "proto-gen: docker is not available (a failure, not a skip)"
  pinline="$(proto_gen_protobuf_pin)"; pv="${pinline%% *}"
  work="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cdx-protogen-XXXXXX")" || die "proto-gen: mktemp failed"
  # shellcheck disable=SC2064
  trap "rm -rf -- $(printf '%q' "$work")" EXIT
  tools="${work}/tools"; src="${work}/src"; out="${work}/out"
  mkdir -p "$tools" "$src" "$out"
  proto_gen_install_buf "$tools"
  proto_gen_build_plugin "$tools"
  cp -- "${PROTO_GEN_DIR}/buf.yaml" "${PROTO_GEN_DIR}/buf.gen.yaml" "$src/"
  cp -R -- "${PROTO_GEN_DIR}/proto" "$src/proto"
  rm -f -- "$src/proto/MANIFEST"
  chmod -R a+rX "$tools" "$src"; chmod 0777 "$out"
  docker pull -q "$PROTO_GEN_IMAGE" >/dev/null || die "proto-gen: docker pull of the pinned image failed"
  local -a args
  mapfile -t args < <(proto_gen_docker_args bridge "$tools" "$src" "$out")
  control="$(docker "${args[@]}" /bin/bash -c "$PROTO_GEN_PROBE")" || die "proto-gen: control container failed to run"
  log "proto-gen: control probe (default network): $(tr '\n' ' ' <<<"$control")"
  proto_gen_check_probe control "$control" || die "proto-gen: control probe inconclusive"
  mapfile -t args < <(proto_gen_docker_args none "$tools" "$src" "$out")
  offline="$(docker "${args[@]}" /bin/bash -c "$PROTO_GEN_PROBE")" || die "proto-gen: offline container failed to run"
  log "proto-gen: offline probe (--network none): $(tr '\n' ' ' <<<"$offline")"
  proto_gen_check_probe offline "$offline" || die "proto-gen: offline boundary not proven"
  # The generation run repeats the probe in the same container before buf generate.
  docker "${args[@]}" /bin/bash -c "set -euo pipefail; p=\"\$($PROTO_GEN_PROBE)\"; printf '%s\n' \"\$p\" >&2; grep -qx tcp:unreachable <<<\"\$p\"; grep -qx dns:unreachable <<<\"\$p\"; ldd /tools/buf >&2 || true; buf --version >&2; buf generate --output /out" \
    || die "proto-gen: buf generate in the --network none container failed"
  proto_gen_stamp "$out" "$pv" "$(pin BUF_VERSION)" || die "proto-gen: header or import gate failed"
  proto_gen_compare "${out}/${PROTO_GEN_PB}" "$PROTO_GEN_PB" || rc=$?
  rm -rf -- "$work"; trap - EXIT
  [[ "$rc" -eq 0 ]] || die "proto-gen: ${PROTO_GEN_PB} is missing or stale (see the blocks above)"
  log "proto-gen PASS (regenerated offline, identical to ${PROTO_GEN_PB})"
}

step_proto_gen_selftest() {
  local work rc f
  bash -n "$ROOT/ci.sh" || die "proto-gen-selftest: bash -n ci.sh failed"
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-protogen-selftest-XXXXXX")" || die "proto-gen-selftest: mktemp failed"
  # shellcheck disable=SC2064
  trap "rm -rf -- $(printf '%q' "$work")" EXIT
  if command -v shellcheck >/dev/null 2>&1; then
    { printf '#!/usr/bin/env bash\n'; sed -n '/^# BEGIN proto-gen$/,/^# END proto-gen$/p' "$ROOT/ci.sh"; } >"$work/block.sh"
    shellcheck -s bash -S warning -e SC2154 "$work/block.sh" || die "proto-gen-selftest: shellcheck found problems in the proto-gen block"
  else
    log "proto-gen-selftest: shellcheck is not installed; skipped (bash -n passed)"
  fi
  # 1. Static gate: the checked-in config passes; each forbidden form planted in a copy fails.
  proto_gen_static_gate "${PROTO_GEN_DIR}/buf.yaml" "${PROTO_GEN_DIR}/buf.gen.yaml" 2>/dev/null || die "proto-gen-selftest: the checked-in buf config fails the static gate"
  local forms=('  - remote: buf.build/protocolbuffers/go' 'deps:' '  - buf.build/googleapis/googleapis' '  - protoc_builtin: go' '  - local: /tmp/evil-plugin' '  - git_repo: https://example.invalid/x.git' '  - module: example.invalid/x' '  - tarball: x.tar.gz')
  for f in "${forms[@]}"; do
    cp -- "${PROTO_GEN_DIR}/buf.gen.yaml" "$work/buf.gen.yaml"; printf '%s\n' "$f" >>"$work/buf.gen.yaml"
    if proto_gen_static_gate "${PROTO_GEN_DIR}/buf.yaml" "$work/buf.gen.yaml" 2>/dev/null; then die "proto-gen-selftest: static gate accepted: $f"; fi
    cp -- "${PROTO_GEN_DIR}/buf.yaml" "$work/buf.yaml"; printf '%s\n' "$f" >>"$work/buf.yaml"
    if proto_gen_static_gate "$work/buf.yaml" "${PROTO_GEN_DIR}/buf.gen.yaml" 2>/dev/null; then die "proto-gen-selftest: static gate accepted in buf.yaml: $f"; fi
  done
  grep -v 'local:' "${PROTO_GEN_DIR}/buf.gen.yaml" >"$work/buf.gen.yaml" || true
  if proto_gen_static_gate "${PROTO_GEN_DIR}/buf.yaml" "$work/buf.gen.yaml" 2>/dev/null; then die "proto-gen-selftest: static gate accepted a config with no local plugin"; fi
  # 2. Drift check: identical passes; stale line, extra file, missing file and no tree fail.
  mkdir -p "$work/gen/a" "$work/chk"
  printf 'package a\n// one\n' >"$work/gen/a/x.pb.go"; printf 'package a\n' >"$work/gen/a/y.pb.go"
  cp -R -- "$work/gen/a" "$work/chk/a"
  proto_gen_compare "$work/gen" "$work/chk" >/dev/null 2>&1 || die "proto-gen-selftest: identical trees reported as drift"
  printf 'package a\n// two\n' >"$work/chk/a/x.pb.go"
  rc=0; proto_gen_compare "$work/gen" "$work/chk" >"$work/blocks.txt" 2>/dev/null || rc=$?
  [[ "$rc" -ne 0 ]] || die "proto-gen-selftest: a stale file was not detected"
  grep -q '^-----BEGIN CDX-PROTOGEN-FILE name=a/x.pb.go bytes=17 sha256=' "$work/blocks.txt" || die "proto-gen-selftest: drift did not print the generated blocks"
  cp -- "$work/gen/a/x.pb.go" "$work/chk/a/x.pb.go"; printf 'package a\n' >"$work/chk/a/z.pb.go"
  if proto_gen_compare "$work/gen" "$work/chk" >/dev/null 2>&1; then die "proto-gen-selftest: an extra checked-in file was not detected"; fi
  rm -f -- "$work/chk/a/z.pb.go" "$work/chk/a/y.pb.go"
  if proto_gen_compare "$work/gen" "$work/chk" >/dev/null 2>&1; then die "proto-gen-selftest: a missing checked-in file was not detected"; fi
  if proto_gen_compare "$work/gen" "$work/none" >/dev/null 2>&1; then die "proto-gen-selftest: a missing checked-in tree was not detected"; fi
  # Blocks round-trip: decode the printed base64 and compare bytes.
  sed -n '/^-----BEGIN CDX-PROTOGEN-FILE name=a\/x.pb.go /,/^-----END/p' "$work/blocks.txt" | sed '1d;$d' | base64 -d >"$work/rt" || die "proto-gen-selftest: block base64 did not decode"
  cmp -s "$work/rt" "$work/gen/a/x.pb.go" || die "proto-gen-selftest: block round-trip differs"
  # 3. Header stamp and import gate.
  mkdir -p "$work/st"
  printf '// Code generated by protoc-gen-go. DO NOT EDIT.\n// versions:\n// \tprotoc-gen-go v1.36.12\n// \tprotoc        (unknown)\npackage a\n' >"$work/st/a.pb.go"
  proto_gen_stamp "$work/st" v1.36.12 1.75.0 2>/dev/null || die "proto-gen-selftest: stamp failed on a good header"
  grep -qxF "// 	buf           v1.75.0" "$work/st/a.pb.go" || die "proto-gen-selftest: stamp did not add the buf line"
  if proto_gen_stamp "$work/st" v1.36.11 1.75.0 2>/dev/null; then die "proto-gen-selftest: a wrong protoc-gen-go version was accepted"; fi
  printf 'package a\nimport _ "google.golang.org/genproto/x"\n// \tprotoc-gen-go v1.36.12\n' >"$work/st/a.pb.go"
  if proto_gen_stamp "$work/st" v1.36.12 1.75.0 2>/dev/null; then die "proto-gen-selftest: a planted genproto import was accepted"; fi
  printf 'package a\nimport _ "google.golang.org/grpc"\n// \tprotoc-gen-go v1.36.12\n' >"$work/st/a.pb.go"
  if proto_gen_stamp "$work/st" v1.36.12 1.75.0 2>/dev/null; then die "proto-gen-selftest: a planted grpc import was accepted"; fi
  # 4. Probe verdicts.
  proto_gen_check_probe offline $'tcp:unreachable\ndns:unreachable' 2>/dev/null || die "proto-gen-selftest: a clean offline probe failed"
  if proto_gen_check_probe offline $'tcp:reachable\ndns:unreachable' 2>/dev/null; then die "proto-gen-selftest: offline probe accepted a TCP connect"; fi
  if proto_gen_check_probe offline $'tcp:unreachable\ndns:reachable' 2>/dev/null; then die "proto-gen-selftest: offline probe accepted a DNS answer"; fi
  proto_gen_check_probe control $'tcp:reachable\ndns:reachable' 2>/dev/null || die "proto-gen-selftest: a good control probe failed"
  if proto_gen_check_probe control $'tcp:unreachable\ndns:reachable' 2>/dev/null; then die "proto-gen-selftest: an inconclusive control probe was accepted"; fi
  # 5. Docker argument set: every hardening flag present, nothing forbidden.
  local a; a="$(proto_gen_docker_args none /t /s /o)"
  for f in '--network' 'none' '--read-only' '--cap-drop=ALL' '--security-opt' 'no-new-privileges' '--pids-limit' '--memory' '/t:/tools:ro' '/s:/src:ro' '/o:/out:rw' "$PROTO_GEN_IMAGE"; do
    grep -qxF -- "$f" <<<"$a" || die "proto-gen-selftest: docker args lack $f"
  done
  if grep -qE 'docker\.sock|GITHUB|env-file|privileged|--net(work)?=host|\.git' <<<"$a"; then die "proto-gen-selftest: docker args contain a forbidden item"; fi
  [[ "$PROTO_GEN_IMAGE" == "$(pin_img="$(grep -oE 'mirror\.gcr\.io/library/ubuntu:24\.04@sha256:[0-9a-f]{64}' .github/workflows/quickstart-verify.yml)"; printf '%s' "${pin_img%%$'\n'*}")" ]] || die "proto-gen-selftest: image is not the digest quickstart-verify pins"
  # 6. buf bad-hash twin (C-8): a wrong pinned sha256 aborts before chmod and nothing executable is left.
  rc=0
  # PIN is read by pin() inside proto_gen_install_buf in this subshell.
  # shellcheck disable=SC2034
  ( PIN[BUF_LINUX_AMD64_SHA256]="0000000000000000000000000000000000000000000000000000000000000000"
    curl() { local o=""; while [[ $# -gt 0 ]]; do if [[ "$1" == -o ]]; then o="$2"; shift; fi; shift; done; printf 'not buf\n' >"$o"; }
    proto_gen_install_buf "$work" ) >/dev/null 2>&1 || rc=$?
  [[ "$rc" -ne 0 ]] || die "proto-gen-selftest: a wrong buf sha256 was accepted"
  [[ ! -e "$work/buf" ]] || die "proto-gen-selftest: buf exists after a failed hash check"
  if [[ -e "$work/buf.download" ]]; then die "proto-gen-selftest: the unverified download was left behind"; fi
  # 7. Pins and wiring.
  [[ "$(pin BUF_VERSION)" == 1.75.0 && "$(pin BUF_LINUX_AMD64_SHA256)" == fad1e38d6909bbb583a4da81d8c02a01046e2cd663bde7e337dd24277393764b ]] || die "proto-gen-selftest: buf pin is not the approved v1.75.0 hash"
  proto_gen_protobuf_pin >/dev/null || die "proto-gen-selftest: protobuf pin check failed"
  scaffold_job_has .github/workflows/ci.yml go proto-gen || die "proto-gen-selftest: the go job does not run ./ci.sh proto-gen"
  scaffold_job_has .github/workflows/ci.yml go proto-gen-selftest || die "proto-gen-selftest: the go job does not run ./ci.sh proto-gen-selftest"
  grep -v -- '\./ci\.sh proto-gen$' .github/workflows/ci.yml >"$work/ci.yml" || true
  if scaffold_job_has "$work/ci.yml" go proto-gen; then die "proto-gen-selftest: wiring check passed on a copy with no proto-gen step"; fi
  rm -rf -- "$work"; trap - EXIT
  log "proto-gen-selftest PASS"
}
# END proto-gen

# BEGIN dry-run-check
# M3 S9 (flagged protected-path slice: ci.sh and .github): a LIVE "cdx dry-run" check in the existing
# sdk job, and its no-dpm selftest in the go job (and inside all-go).
#
# Why this exists. "cdx dry-run" (M3 S8, #74) prepares one command on a throw-away loopback sandbox and
# decodes the prepared transaction. Its Go tests use fake ledgers and the real S0 fixtures; only the
# pinned dpm, the pinned SDK and a real sandbox can prove that the participant accepts the request
# cdx builds, that the default user "cdx" may prepare on the auth-off sandbox, that the ledger end
# really does not move, and that two real runs give equal normalized trees. dry-run-check proves that.
#
# What dry-run-check does, in one fresh mktemp -d directory (removed by an EXIT trap, removal checked):
#   1. For each entry of DRYRUN_TARGETS (template:step:authorizers): cdx new, dpm build, then
#      cdx dry-run SCENARIO --step STEP --expect-success --format json TWICE (each run boots its own
#      fresh sandbox). Each JSON document must pass "check": schema cdx-dry-run/v0, outcome
#      interpretable, a non-empty tree, the exact required authorizers, ledgerEnd.before equal to
#      ledgerEnd.after (the ledger end is unchanged across the prepare), and a normalized view with no
#      ledger party id ("::") and no contract id. The two normalized views must then be EQUAL
#      ("equal": canonical JSON, sorted keys).
#   2. One ad-hoc run (cdx new, dpm build, cdx dry-run --exercise <non-suffixed V1 contract id>) must be
#      answered with a REJECTION whose code is COMMAND_PREPROCESSING_FAILED (HTTP 400): the same row that
#      slice S0 captured on the real 3.7.4 sandbox. It proves the rejection path (S8 LOW-1 closed list)
#      against the real participant, again with an unchanged ledger end.
#   3. orphan-check: no dpm, canton or java process may be left over compared with a baseline taken
#      before the first run, and every run goes through reap_run (no defunct child of cdx).
#   4. Failing twin, run in the live step against the REAL first-target documents: copies with a planted
#      ledger-end move, a planted wrong outcome and a planted ledger party id must each be REJECTED by
#      "check", and a copy with a planted extra authorizer must be REJECTED by "equal" against the
#      other run. If any planted copy is accepted the step fails: the check could not fail.
#
# Safety rules of this block: no network access of its own (the sandbox is loopback, and the socket
# checks of lifecycle.Run stay in force); no token or secret of any kind; DPM_AUTO_INSTALL is forced to
# false; JAVA_TOOL_OPTIONS is only READ, never set, and must carry the Java4Shell flag (the sdk job
# value reaches the JVMs that dpm and cdx start, I-3); every temporary file lives in the one work
# directory. dry-run-selftest proves the harness itself without dpm, java or a sandbox.

# DRYRUN_TARGETS: "template:step:required-authorizers". The multi-party target runs the scenario form
# with an earlier committing step (create-proposal) before the prepared step (accept), which exercises
# a contract id the runner substitutes. Authorizers are the symbolic names, comma separated.
DRYRUN_TARGETS=("basic:create-note:Alice" "multi-party:accept:Bob")
# DRYRUN_ADHOC_CODE: the code the real sandbox answers for a non-suffixed V1 contract id (slice S0).
DRYRUN_ADHOC_CODE="COMMAND_PREPROCESSING_FAILED"

# DRYRUN_PY: the assertion program (Python 3 standard library only), run as python3 -I -B -c. Modes:
#   check FILE OUTCOME EXTRA   assert one cdx-dry-run/v0 document (see the block header); for
#                              "interpretable" EXTRA is the comma separated required authorizers,
#                              for "rejected" it is the rejection code
#   equal FILE_A FILE_B        the two normalized views are equal as canonical JSON
#   plant MODE SRC DST         write a copy of SRC with one planted fault, MODE one of
#                              ledger-end, outcome, party-leak, authorizers
# Exit 0 = assertion held, 1 = assertion failed (message on stderr), 2 = usage error.
DRYRUN_PY="$(cat <<'PY'
import json, re, sys

def fail(msg):
    print("dry-run-check: " + msg, file=sys.stderr)
    sys.exit(1)

def no_dups(pairs):
    d = {}
    for k, v in pairs:
        if k in d:
            fail("duplicate JSON key " + repr(k))
        d[k] = v
    return d

def load(path):
    try:
        with open(path, "rb") as f:
            return json.loads(f.read().decode("utf-8"), object_pairs_hook=no_dups)
    except (OSError, ValueError) as e:
        fail("cannot read %s as JSON: %s" % (path, e))

def is_int(v):
    return isinstance(v, int) and not isinstance(v, bool)

def check(path, outcome, extra):
    doc = load(path)
    if not isinstance(doc, dict):
        fail("%s: not a JSON object" % path)
    if doc.get("schema") != "cdx-dry-run/v0":
        fail("%s: schema is %r, want cdx-dry-run/v0" % (path, doc.get("schema")))
    status = doc.get("status")
    if not (isinstance(status, str) and status.startswith("decoded")):
        fail("%s: status is %r, want the decoded-hash-not-verified text" % (path, status))
    if doc.get("outcome") != outcome:
        fail("%s: outcome is %r, want %r" % (path, doc.get("outcome"), outcome))
    le = doc.get("ledgerEnd")
    if not isinstance(le, dict) or not is_int(le.get("before")) or not is_int(le.get("after")) or le["before"] < 0:
        fail("%s: ledgerEnd is not two non-negative integers: %r" % (path, le))
    if le["before"] != le["after"]:
        fail("%s: the ledger end moved across the prepare (%d before, %d after)" % (path, le["before"], le["after"]))
    norm = doc.get("normalized")
    if not isinstance(norm, dict) or norm.get("outcome") != outcome or norm.get("mode") != doc.get("mode"):
        fail("%s: normalized view missing or inconsistent with the document" % path)
    dumped = json.dumps(norm, sort_keys=True)
    if "::" in dumped:
        fail("%s: the normalized view holds a ledger party id (a string with '::')" % path)
    if re.search(r"0[01][0-9a-f]{64}", dumped):
        fail("%s: the normalized view holds a raw contract id" % path)
    if outcome == "interpretable":
        want = [a for a in extra.split(",") if a]
        if doc.get("rejection") is not None:
            fail("%s: an interpretable answer carries a rejection" % path)
        if not isinstance(doc.get("tree"), list) or not doc["tree"] or not norm.get("tree"):
            fail("%s: the interpreted tree is empty" % path)
        if not re.fullmatch(r"[0-9a-f]{64}", str(doc.get("preparedTransactionHash", ""))):
            fail("%s: preparedTransactionHash is not 64 hex characters" % path)
        if doc.get("requiredAuthorizers") != want or norm.get("requiredAuthorizers") != want:
            fail("%s: required authorizers are %r (normalized %r), want %r" % (path, doc.get("requiredAuthorizers"), norm.get("requiredAuthorizers"), want))
        # M3-X7 (S12 follow-up): the participant's cost estimation must be PRESENT. Only presence
        # and shape are checked, never a value: the object holds a timestamp and traffic figures
        # that differ between runs. "Non-empty" means a JSON object with at least one key; absent,
        # null, a non-object and {} are all refused.
        cost = doc.get("costEstimation")
        if not isinstance(cost, dict) or not cost:
            fail("%s: costEstimation is not a non-empty object: %r" % (path, cost))
    elif outcome == "rejected":
        rej = doc.get("rejection")
        if not isinstance(rej, dict) or rej.get("code") != extra or rej.get("httpStatus") != 400:
            fail("%s: rejection is %r, want code %s with HTTP 400" % (path, rej, extra))
        if norm.get("rejection") != rej or doc.get("tree"):
            fail("%s: a rejection must carry the same rejection in the normalized view and no tree" % path)
    else:
        fail("unknown outcome " + repr(outcome))

def equal(a, b):
    na, nb = load(a).get("normalized"), load(b).get("normalized")
    if not isinstance(na, dict) or not isinstance(nb, dict) or not na or not nb:
        fail("a normalized view is missing")
    ja, jb = json.dumps(na, sort_keys=True), json.dumps(nb, sort_keys=True)
    if ja != jb:
        fail("two-run normalized equality failed:\n  %s\n  %s" % (ja[:600], jb[:600]))

def plant(mode, src, dst):
    doc = load(src)
    if mode == "ledger-end":
        doc["ledgerEnd"]["after"] = doc["ledgerEnd"]["before"] + 1
    elif mode == "outcome":
        doc["outcome"] = "rejected"
    elif mode == "party-leak":
        doc["normalized"]["actAs"][0] = "Alice::1220abcdef"
    elif mode == "cost-missing":
        doc.pop("costEstimation", None)
    elif mode == "cost-empty":
        doc["costEstimation"] = {}
    elif mode == "authorizers":
        doc["normalized"]["requiredAuthorizers"] = doc["normalized"]["requiredAuthorizers"] + ["Mallory"]
    else:
        fail("unknown plant mode " + repr(mode))
    with open(dst, "w", encoding="utf-8") as f:
        json.dump(doc, f)

argv = sys.argv[1:]
if len(argv) == 4 and argv[0] == "check":
    check(argv[1], argv[2], argv[3])
elif len(argv) == 3 and argv[0] == "equal":
    equal(argv[1], argv[2])
elif len(argv) == 4 and argv[0] == "plant":
    plant(argv[1], argv[2], argv[3])
else:
    print("usage: check FILE OUTCOME EXTRA | equal A B | plant MODE SRC DST", file=sys.stderr)
    sys.exit(2)
PY
)"

# dryrun_py ARGS...: run the assertion program (isolated mode, no bytecode files).
dryrun_py() { python3 -I -B -c "$DRYRUN_PY" "$@"; }

# dryrun_assert_env: force DPM_AUTO_INSTALL=false and require the J4S flag in the inherited
# JAVA_TOOL_OPTIONS (I-3). The value is only read.
dryrun_assert_env() {
  export DPM_AUTO_INSTALL=false
  case " ${JAVA_TOOL_OPTIONS-} " in
    *" -XX:-UseBASE64Intrinsics "*) ;;
    *) die "dry-run-check: JAVA_TOOL_OPTIONS is missing -XX:-UseBASE64Intrinsics (the Java4Shell flag must be inherited)" ;;
  esac
}

# dryrun_exec BIN LABEL OUT ARGS...: run "cdx dry-run ARGS... --format json" through reap_run in the
# current directory, standard output to the file OUT (standard error stays in the log: it is cdx's
# own progress and error text). The exit status must be 0.
dryrun_exec() {
  local bin="$1" label="$2" out="$3" rc=0
  shift 3
  reap_run "dry-run-check ${label}" "$bin" dry-run "$@" --format json >"$out" || rc=$?
  [[ "$rc" -eq 0 ]] || die "dry-run-check: ${label}: cdx dry-run exited ${rc}, want 0"
}

# dry_run_check_run BIN DPM WORK: the body of dry-run-check. BIN is cdx, DPM the pinned dpm, WORK an
# empty directory that the caller removes. Runs in a subshell of the caller (it changes directory).
dry_run_check_run() {
  local bin="$1" dpm="$2" work="$3" spec tpl step auth proj a b p mode base
  local first_a="" first_b="" first_auth=""
  dryrun_assert_env
  # The orphan baseline lives in WORK (S6a lesson: nothing of this step stays in the shared /tmp).
  base="$(TMPDIR="$work" orphan_baseline)"
  for spec in "${DRYRUN_TARGETS[@]}"; do
    IFS=: read -r tpl step auth <<<"$spec"
    proj="ci-dry-${tpl}"
    log "dry-run-check: ${tpl}: cdx new, dpm build"
    (cd "$work" && "$bin" new --template "$tpl" "$proj" >/dev/null) || die "dry-run-check: cdx new --template ${tpl} failed"
    (cd "$work/$proj" && "$dpm" build) || die "dry-run-check: dpm build failed in the generated ${tpl} project"
    cd "$work/$proj" || die "dry-run-check: cannot enter ${work}/${proj}"
    a="$work/${proj}-run1.json"
    b="$work/${proj}-run2.json"
    log "dry-run-check: ${tpl}: cdx dry-run --step ${step}, run 1 of 2"
    dryrun_exec "$bin" "${tpl} run 1" "$a" scenarios/main.scenario.yaml --step "$step" --expect-success
    log "dry-run-check: ${tpl}: cdx dry-run --step ${step}, run 2 of 2 (fresh sandbox)"
    dryrun_exec "$bin" "${tpl} run 2" "$b" scenarios/main.scenario.yaml --step "$step" --expect-success
    dryrun_py check "$a" interpretable "$auth" || die "dry-run-check: ${tpl}: run 1 failed the document check"
    dryrun_py check "$b" interpretable "$auth" || die "dry-run-check: ${tpl}: run 2 failed the document check"
    dryrun_py equal "$a" "$b" || die "dry-run-check: ${tpl}: the two normalized views differ"
    log "dry-run-check: ${tpl}: PASS (ledger end unchanged in both runs, normalized views equal)"
    if [[ -z "$first_a" ]]; then first_a="$a"; first_b="$b"; first_auth="$auth"; fi
  done
  # Ad-hoc rejection against the real participant (the S0 contract-id row).
  proj="ci-dry-adhoc"
  log "dry-run-check: ad-hoc: cdx new, dpm build, exercise a non-suffixed V1 contract id"
  (cd "$work" && "$bin" new --template basic "$proj" >/dev/null) || die "dry-run-check: cdx new for the ad-hoc project failed"
  (cd "$work/$proj" && "$dpm" build) || die "dry-run-check: dpm build failed in the ad-hoc project"
  cd "$work/$proj" || die "dry-run-check: cannot enter ${work}/${proj}"
  a="$work/${proj}.json"
  dryrun_exec "$bin" "ad-hoc rejection" "$a" --dar ".daml/dist/${proj}-0.0.1.dar" --act-as Alice \
    --exercise "00$(printf '11%.0s' {1..32})" --choice Archive --template "#${proj}:Main:Note"
  dryrun_py check "$a" rejected "$DRYRUN_ADHOC_CODE" || die "dry-run-check: the ad-hoc rejection failed the document check"
  log "dry-run-check: ad-hoc: PASS (rejected with ${DRYRUN_ADHOC_CODE}, ledger end unchanged)"
  orphan_check "$base"
  # Failing twin against the real first-target documents: each planted fault must be rejected.
  # M3-X7: two more planted faults, a missing and an empty costEstimation, must also be refused.
  for mode in ledger-end outcome party-leak cost-missing cost-empty; do
    p="$work/planted-${mode}.json"
    dryrun_py plant "$mode" "$first_a" "$p" || die "dry-run-check: twin: could not plant ${mode}"
    if dryrun_py check "$p" interpretable "$first_auth" 2>/dev/null; then die "dry-run-check: twin: the check ACCEPTED a planted ${mode} fault, so it cannot fail"; fi
  done
  p="$work/planted-authorizers.json"
  dryrun_py plant authorizers "$first_a" "$p" || die "dry-run-check: twin: could not plant authorizers"
  if dryrun_py equal "$first_b" "$p" 2>/dev/null; then die "dry-run-check: twin: the equality check ACCEPTED a planted difference, so it cannot fail"; fi
  log "dry-run-check: twin PASS (6 planted faults all rejected)"
  return 0
}

# step_dry_run_check: the live check, run by the sdk job after dpm-cli and sdk-install.
step_dry_run_check() {
  local bin dpm rc=0
  dryrun_assert_env
  assert_dpm_cli
  dpm="$(dpm_bin)"
  [[ -x "$dpm" ]] || die "dry-run-check: the pinned dpm is not executable at ${dpm}; run dpm-cli first (a failure, not a skip)"
  # cdx finds the pinned dpm only through CDX_DPM.
  export CDX_DPM="$dpm"
  bin="$(e2_cdx_bin)"
  if [[ -z "${CDX_BIN:-}" ]]; then
    command -v go >/dev/null || die "dry-run-check: go is not on PATH, cannot build cdx"
    mkdir -p "$TOOLS_DIR/bin"
    go build -o "$bin" ./cmd/cdx || die "dry-run-check: go build ./cmd/cdx failed"
  fi
  [[ -x "$bin" ]] || die "dry-run-check: cdx binary is not executable (${bin})"
  scaffold_with_workdir dry_run_check_run "$bin" "$dpm" || rc=$?
  [[ "$rc" -eq 0 ]] || exit "$rc"
  log "dry-run-check PASS (${#DRYRUN_TARGETS[@]} scenario targets twice, one ad-hoc rejection, the failing twin)"
}

# dry_selftest_py WORK: the assertion program on hand-written documents. A good interpretable
# document and a good rejection must pass; every plant mode must be rejected; equal must accept
# identical views and reject a difference; unreadable, duplicate-key and wrong-type input must fail.
dry_selftest_py() {
  local w="$1" good="$1/good.json" rej="$1/rej.json" p mode rc
  cat >"$good" <<'EOF'
{"schema":"cdx-dry-run/v0","status":"decoded, hash not verified","mode":"scenario","step":"s","outcome":"interpretable","actAs":["Alice"],"requiredAuthorizers":["Alice"],"tree":[{"id":"0","kind":"create"}],"preparedTransactionHash":"0000000000000000000000000000000000000000000000000000000000000000","costEstimation":{"estimationTimestamp":"2026-01-01T00:00:00Z","totalTrafficCostEstimation":0},"ledgerEnd":{"before":3,"after":3},"normalized":{"mode":"scenario","step":"s","outcome":"interpretable","actAs":["Alice"],"requiredAuthorizers":["Alice"],"tree":[{"id":"0","kind":"create"}]}}
EOF
  cat >"$rej" <<'EOF'
{"schema":"cdx-dry-run/v0","status":"decoded, hash not verified","mode":"exercise","outcome":"rejected","rejection":{"code":"COMMAND_PREPROCESSING_FAILED","httpStatus":400},"actAs":["Alice"],"requiredAuthorizers":[],"ledgerEnd":{"before":0,"after":0},"normalized":{"mode":"exercise","outcome":"rejected","rejection":{"code":"COMMAND_PREPROCESSING_FAILED","httpStatus":400},"actAs":["Alice"],"requiredAuthorizers":[]}}
EOF
  dryrun_py check "$good" interpretable Alice || { echo "dry-run-selftest: a good document was refused" >&2; return 1; }
  dryrun_py check "$rej" rejected COMMAND_PREPROCESSING_FAILED || { echo "dry-run-selftest: a good rejection was refused" >&2; return 1; }
  dryrun_py equal "$good" "$good" || { echo "dry-run-selftest: identical views were refused" >&2; return 1; }
  for mode in ledger-end outcome party-leak cost-missing cost-empty; do
    p="$w/p-$mode.json"
    dryrun_py plant "$mode" "$good" "$p" || return 1
    if dryrun_py check "$p" interpretable Alice 2>/dev/null; then echo "dry-run-selftest: planted ${mode} was accepted" >&2; return 1; fi
  done
  dryrun_py plant authorizers "$good" "$w/p-auth.json" || return 1
  if dryrun_py equal "$good" "$w/p-auth.json" 2>/dev/null; then echo "dry-run-selftest: a planted difference passed the equality check" >&2; return 1; fi
  if dryrun_py check "$rej" interpretable Alice 2>/dev/null; then echo "dry-run-selftest: a rejection passed as interpretable" >&2; return 1; fi
  if dryrun_py check "$good" interpretable Bob 2>/dev/null; then echo "dry-run-selftest: wrong authorizers were accepted" >&2; return 1; fi
  if dryrun_py check "$rej" rejected INVALID_ARGUMENT 2>/dev/null; then echo "dry-run-selftest: a wrong rejection code was accepted" >&2; return 1; fi
  printf '{"schema":"cdx-dry-run/v0","schema":"cdx-dry-run/v0"}' >"$w/dup.json"
  printf 'not json' >"$w/bad.json"
  for p in "$w/dup.json" "$w/bad.json" "$w/missing.json"; do
    rc=0; dryrun_py check "$p" interpretable Alice 2>/dev/null || rc=$?
    [[ "$rc" -eq 1 ]] || { echo "dry-run-selftest: ${p##*/} was not refused with exit 1 (got ${rc})" >&2; return 1; }
  done
  rc=0; dryrun_py bogus 2>/dev/null || rc=$?
  [[ "$rc" -eq 2 ]] || { echo "dry-run-selftest: a usage error did not exit 2 (got ${rc})" >&2; return 1; }
  return 0
}

# step_dry_run_selftest: no dpm, no java, no sandbox. It builds the real cdx (cdx new is offline) and
# drives dry_run_check_run with a stub dpm and a stub "cdx dry-run" that prints canned documents.
# Every failure mode has a planted twin that must be reported: a ledger end that moves, a second run
# that differs, a cdx dry-run that exits 3, a wrong outcome or rejection code or authorizer, a wrong
# schema, a leaked party id, a failing build, a missing J4S flag, and a check that cannot fail.
  # 2c. Corpus and dars path checks (K-18, post-M3 housekeeping). The corpus steps of the sdk job find
  # their cases by path (CORPUS_CASES, CORPUS_RUNS), and cdx resolves each scenario's dars entries
  # relative to the scenario's project directory (the directory of the nearest daml.yaml). A renamed or
  # moved case, a scenario that names a case directory that does not exist, or a dars entry written
  # relative to the repository root (the C-01 defect fixed in 1ef4d25) would only show up in the live
  # sdk job, late and with a confusing error. This cheap offline check, run in the go job, catches
  # them early. For the repository root $1 it requires:
  #   - corpus/ is a directory, and every case named in CORPUS_CASES is a directory under corpus/;
  #   - every CORPUS_RUNS entry names a case directory that exists and a scenario file
  #     corpus/<case>/<scenario>.scenario.yaml that exists;
  #   - every examples/* directory that holds scenarios/ has a daml.yaml;
  #   - every *.scenario.yaml under corpus/ and examples/ has a daml.yaml in its own directory or the
  #     parent directory (its project), and a non-empty dars list;
  #   - every dars entry is relative, has no ".." segment, no backslash and no drive prefix, ends in
  #     ".dar", and names "<project name>-<version>.dar" from that project's daml.yaml name and version
  #     (the archive itself is a dpm build output and is not committed, so its existence is not checked).
  # Prints one line per problem and returns 1 if there is any.
  dryrun_corpus_paths_check() {
    python3 -I -B - "$1" <<'PYEOF'
import os, re, sys
root = sys.argv[1]
problems = []

def cish_array(name):
    # Reads a bash array assignment NAME=( "a" "b" ... ) from ci.sh; entries may span several lines.
    src = open(os.path.join(root, "ci.sh"), encoding="utf-8").read()
    m = re.search(r"^" + name + r"=\((.*?)\)", src, re.S | re.M)
    if not m:
        problems.append("ci.sh has no %s array" % name)
        return []
    return re.findall(r'"([^"]*)"|(\S+)', m.group(1))

def entries(name):
    return [a or b for a, b in cish_array(name)]

def daml_project(d):
    # Returns (name, version) from d/daml.yaml, or None.
    f = os.path.join(d, "daml.yaml")
    if not os.path.isfile(f):
        return None
    name = version = None
    for line in open(f, encoding="utf-8"):
        m = re.match(r"name:\s*(\S+)", line)
        if m: name = m.group(1)
        m = re.match(r"version:\s*(\S+)", line)
        if m: version = m.group(1)
    return (name, version)

corpus = os.path.join(root, "corpus")
if not os.path.isdir(corpus):
    problems.append("corpus/ is missing")
for case in entries("CORPUS_CASES"):
    if not os.path.isdir(os.path.join(corpus, case)):
        problems.append("CORPUS_CASES names corpus/%s, which is not a directory" % case)
for run in entries("CORPUS_RUNS"):
    parts = run.split("|")
    case, scen = parts[0], parts[1] if len(parts) > 1 else ""
    if not os.path.isdir(os.path.join(corpus, case)):
        problems.append("CORPUS_RUNS names corpus/%s, which is not a directory" % case)
    if not os.path.isfile(os.path.join(corpus, case, scen + ".scenario.yaml")):
        problems.append("CORPUS_RUNS names corpus/%s/%s.scenario.yaml, which is missing" % (case, scen))

ex = os.path.join(root, "examples")
if os.path.isdir(ex):
    for d in sorted(os.listdir(ex)):
        full = os.path.join(ex, d)
        if os.path.isdir(os.path.join(full, "scenarios")) and daml_project(full) is None:
            problems.append("examples/%s has scenarios but no daml.yaml" % d)

scenarios = []
for top in ("corpus", "examples"):
    for dirpath, dirnames, filenames in os.walk(os.path.join(root, top)):
        dirnames.sort()
        for fn in sorted(filenames):
            if fn.endswith(".scenario.yaml"):
                scenarios.append(os.path.join(dirpath, fn))
for sc in scenarios:
    rel = os.path.relpath(sc, root)
    here = os.path.dirname(sc)
    proj_dir = here if daml_project(here) is not None else os.path.dirname(here)
    proj = daml_project(proj_dir)
    if proj is None:
        problems.append("%s: no daml.yaml in its directory or its parent" % rel)
        continue
    lines = open(sc, encoding="utf-8").read().split("\n")
    dars, in_list = [], False
    for line in lines:
        if re.match(r"^dars:\s*$", line):
            in_list = True
            continue
        if in_list:
            m = re.match(r"^\s+-\s+(.*?)\s*$", line)
            if m:
                dars.append(m.group(1).strip("'\""))
                continue
            if line.strip() == "" or line.lstrip().startswith("#"):
                continue
            in_list = False
    if not dars:
        problems.append("%s: no dars entries" % rel)
    for d in dars:
        if d.startswith("/") or ".." in d.split("/") or "\\" in d or re.match(r"^[A-Za-z]:", d):
            problems.append("%s: dars entry %s is not a safe project-relative path" % (rel, d))
            continue
        if not d.endswith(".dar"):
            problems.append("%s: dars entry %s does not end in .dar" % (rel, d))
            continue
        want = ".daml/dist/%s-%s.dar" % proj
        if d != want:
            problems.append("%s: dars entry %s does not name the project's build output %s" % (rel, d, want))
if problems:
    for p in problems:
        print("corpus-paths: " + p, file=sys.stderr)
    sys.exit(1)
print("corpus-paths: %d scenario files checked" % len(scenarios))
PYEOF
  }

step_dry_run_selftest() {
  local work parent rc log_file
  # 1. Script structure: syntax, and shellcheck on this block when shellcheck is installed.
  bash -n "$ROOT/ci.sh" || die "dry-run-selftest: bash -n ci.sh failed"
  if command -v shellcheck >/dev/null 2>&1; then
    work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-dryrun-selftest-XXXXXX")"
    { printf '#!/usr/bin/env bash\n'; sed -n '/^# BEGIN dry-run-check$/,/^# END dry-run-check$/p' "$ROOT/ci.sh"; } >"$work/block.sh"
    [[ "$(grep -c '^dry_run_check_run()' "$work/block.sh" || true)" -eq 1 ]] || { rm -rf "$work"; die "dry-run-selftest: could not extract the dry-run block for shellcheck"; }
    shellcheck -s bash -S warning -e SC2154 "$work/block.sh" || { rm -rf "$work"; die "dry-run-selftest: shellcheck found problems in the dry-run block"; }
    rm -rf "$work"
    log "dry-run-selftest: shellcheck clean on the dry-run block"
  else
    log "dry-run-selftest: shellcheck is not installed; skipped (bash -n passed)"
  fi
  # 2. Workflow wiring: the live step in the sdk job, the selftest in the go job. Twin: a copy
  # without the step must be detected.
  scaffold_job_has .github/workflows/ci.yml sdk dry-run-check || die "dry-run-selftest: the sdk job of ci.yml does not run ./ci.sh dry-run-check"
  scaffold_job_has .github/workflows/ci.yml go dry-run-selftest || die "dry-run-selftest: the go job of ci.yml does not run ./ci.sh dry-run-selftest"
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-dryrun-selftest-XXXXXX")"
  # Every die below exits the script; the EXIT trap removes the work directory (with the built cdx) on
  # every path. The path is expanded now with printf %q, as in scaffold-selftest.
  # shellcheck disable=SC2064
  trap "rm -rf -- $(printf '%q' "$work")" EXIT
  grep -v 'ci.sh dry-run-check' .github/workflows/ci.yml >"$work/no-step.yml" || true
  if scaffold_job_has "$work/no-step.yml" sdk dry-run-check; then die "dry-run-selftest: the wiring check accepted a workflow without the step"; fi
  # 2b. YAML parse (S9 fix commit): the wiring checks above only grep lines, and a workflow whose YAML does
  # not parse makes GitHub start a run with zero jobs (seen on the first push of this branch: a bare newline
  # inside a quoted string of the new sdk step). Parse ci.yml with the repository's own YAML library
  # (go.yaml.in/yaml/v3, already in go.mod; no new tool) through a small program written into the work
  # directory and run with "go run" from the repository root, so the module resolves the library from the
  # module cache. Then plant the same kind of break (a quoted string split by a newline) in a copy, and
  # require the parser to refuse it: the check must be able to fail.
  command -v go >/dev/null || die "dry-run-selftest: go is not on PATH, cannot parse ci.yml as YAML"
  dryrun_yaml_check() {
    mkdir -p "$work/yamlcheck"
    cat >"$work/yamlcheck/main.go" <<'EOF'
// Reads one GitHub workflow file and exits 0 only if it is valid YAML whose top level is a mapping with
// a "jobs" mapping in which every job has a "steps" sequence. Prints the parser's error otherwise.
package main

import (
	"fmt"
	"os"

	"go.yaml.in/yaml/v3"
)

func main() {
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "yaml-check:", err)
		os.Exit(1)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		fmt.Fprintln(os.Stderr, "yaml-check:", err)
		os.Exit(1)
	}
	jobs, ok := doc["jobs"].(map[string]any)
	if !ok || len(jobs) == 0 {
		fmt.Fprintln(os.Stderr, "yaml-check: no jobs mapping")
		os.Exit(1)
	}
	for name, job := range jobs {
		m, ok := job.(map[string]any)
		if !ok {
			fmt.Fprintf(os.Stderr, "yaml-check: job %s is not a mapping\n", name)
			os.Exit(1)
		}
		if _, ok := m["steps"].([]any); !ok {
			fmt.Fprintf(os.Stderr, "yaml-check: job %s has no steps sequence\n", name)
			os.Exit(1)
		}
	}
}
EOF
    go run "$work/yamlcheck/main.go" "$1"
  }
  dryrun_yaml_check "$ROOT/.github/workflows/ci.yml" >"$work/yaml.log" 2>&1 || { cat "$work/yaml.log" >&2; die "dry-run-selftest: .github/workflows/ci.yml does not parse as YAML"; }
  # Twin: the exact fault that broke the first push, planted in a copy of ci.yml (a quoted string split by a
  # newline): the two characters backslash and n inside the quoted tr argument become a real newline.
  python3 -I -B - "$work/broken-ci.yml" <<'PYEOF'
import sys
src = open(".github/workflows/ci.yml", encoding="utf-8").read()
old = "tr -d ' " + chr(92) + "n')"      # the text: tr -d ' \\n')
new = "tr -d ' " + chr(10) + "')"        # the same with a real newline in the quoted string
if old not in src:
    sys.exit("plant: the tr -d line was not found")
open(sys.argv[1], "w", encoding="utf-8").write(src.replace(old, new, 1))
PYEOF
  rc=$?
  [[ "$rc" -eq 0 ]] || die "dry-run-selftest: could not plant the YAML break"
  ! cmp -s .github/workflows/ci.yml "$work/broken-ci.yml" || die "dry-run-selftest: could not plant the YAML break (the tr -d line was not found)"
  if dryrun_yaml_check "$work/broken-ci.yml" >/dev/null 2>&1; then die "dry-run-selftest: the YAML check accepted a workflow with a broken quoted string"; fi
  log "dry-run-selftest: ci.yml parses as YAML (planted break refused)"

  # 2c. Corpus and dars path checks (K-18), see dryrun_corpus_paths_check above. The real repository
  # must pass. Twins, each planted in a temporary copy of corpus/, examples/ and ci.sh: a CORPUS_CASES
  # case directory removed, a CORPUS_RUNS scenario file removed, and a dars entry made repository-root
  # relative (corpus/<case>/...). Each planted copy must be refused.
  dryrun_corpus_paths_check "$ROOT" >"$work/paths.log" 2>&1 || { cat "$work/paths.log" >&2; die "dry-run-selftest: corpus/dars path check failed"; }
  cat "$work/paths.log"
  pcopy="$work/paths-copy"
  plant_paths_twin() {
    # Fresh copy of the inputs; the caller then plants one fault, and the check must refuse the copy.
    rm -rf "$pcopy"; mkdir -p "$pcopy"
    cp -R "$ROOT/corpus" "$ROOT/examples" "$ROOT/ci.sh" "$pcopy/"
  }
  plant_paths_twin
  victim="$(sed -n 's/^CORPUS_CASES=(\([^ ]*\) .*/\1/p' ci.sh)"
  [[ -n "$victim" && -d "$pcopy/corpus/$victim" ]] || die "dry-run-selftest: could not find a corpus case for the path twin"
  rm -rf "$pcopy/corpus/$victim"
  if dryrun_corpus_paths_check "$pcopy" >/dev/null 2>&1; then die "dry-run-selftest: the corpus path check accepted a copy with corpus/$victim removed"; fi
  plant_paths_twin
  rm -f "$pcopy/corpus/$victim/$victim.scenario.yaml"
  if dryrun_corpus_paths_check "$pcopy" >/dev/null 2>&1; then die "dry-run-selftest: the corpus path check accepted a copy with a missing scenario file"; fi
  plant_paths_twin
  sed -i "s#- .daml/dist/$victim#- corpus/$victim/.daml/dist/$victim#" "$pcopy/corpus/$victim/$victim.scenario.yaml"
  grep -Fq -- "- corpus/$victim/.daml/dist/$victim" "$pcopy/corpus/$victim/$victim.scenario.yaml" || die "dry-run-selftest: could not plant the repository-root-relative dars entry"
  if dryrun_corpus_paths_check "$pcopy" >/dev/null 2>&1; then die "dry-run-selftest: the corpus path check accepted a repository-root-relative dars entry"; fi
  rm -rf "$pcopy"
  log "dry-run-selftest: corpus and dars paths exist and are project-relative (3 planted faults refused)"
  # 3. The assertion program on hand-written documents (no cdx at all).
  dry_selftest_py "$work" || die "dry-run-selftest: the assertion program selftest failed"
  # 4. The harness, with the real cdx new and stub dpm and "cdx dry-run".
  command -v go >/dev/null || die "dry-run-selftest: go is not on PATH, cannot build cdx"
  go build -o "$work/cdx-real" ./cmd/cdx || die "dry-run-selftest: go build ./cmd/cdx failed"
  cat >"$work/cdx-stub" <<'EOF'
#!/usr/bin/env bash
# Stand-in for cdx: "new" is the real thing; "dry-run" prints a canned cdx-dry-run/v0 document that
# the STUB_MODE can corrupt. Calls are counted per target in $STUB_DIR to tell run 1 from run 2.
set -euo pipefail
case "${1:-}" in
  new) exec "$REAL_CDX" "$@" ;;
  dry-run) ;;
  *) exit 10 ;;
esac
printf '%s|%s\n' "${DPM_AUTO_INSTALL-unset}" "${JAVA_TOOL_OPTIONS-}" >>"$STUB_DIR/cdx.log"
mode="${STUB_MODE:-ok}"
[[ "$mode" != dry-run-exit-3 ]] || exit 3
step="" adhoc=no prev=""
for a in "$@"; do
  [[ "$prev" == --step ]] && step="$a"
  [[ "$a" == --exercise ]] && adhoc=yes
  prev="$a"
done
n=1
if [[ -f "$STUB_DIR/count-$step-$adhoc" ]]; then n=2; fi
: >"$STUB_DIR/count-$step-$adhoc"
before=7 after=7
[[ "$mode" != ledger-moved ]] || after=8
schema="cdx-dry-run/v0"
[[ "$mode" != bad-schema ]] || schema="cdx-dry-run/v1"
if [[ "$adhoc" == yes ]]; then
  outcome=rejected code=COMMAND_PREPROCESSING_FAILED
  [[ "$mode" != adhoc-wrong-code ]] || code=INVALID_ARGUMENT
  [[ "$mode" != adhoc-interpretable ]] || outcome=interpretable
  if [[ "$outcome" == interpretable ]]; then
    printf '{"schema":"%s","status":"decoded, hash not verified","mode":"exercise","outcome":"interpretable","actAs":["Alice"],"requiredAuthorizers":["Alice"],"tree":[{"id":"0","kind":"exercise"}],"preparedTransactionHash":"%064d","costEstimation":{"estimationTimestamp":"2026-01-01T00:00:00Z","totalTrafficCostEstimation":0},"ledgerEnd":{"before":%d,"after":%d},"normalized":{"mode":"exercise","outcome":"interpretable","actAs":["Alice"],"requiredAuthorizers":["Alice"],"tree":[{"id":"0","kind":"exercise"}]}}\n' "$schema" 0 "$before" "$after"
  else
    printf '{"schema":"%s","status":"decoded, hash not verified","mode":"exercise","outcome":"rejected","rejection":{"code":"%s","httpStatus":400},"actAs":["Alice"],"requiredAuthorizers":[],"ledgerEnd":{"before":%d,"after":%d},"normalized":{"mode":"exercise","outcome":"rejected","rejection":{"code":"%s","httpStatus":400},"actAs":["Alice"],"requiredAuthorizers":[]}}\n' "$schema" "$code" "$before" "$after" "$code"
  fi
  exit 0
fi
case "$step" in
  create-note) auth='"Alice"' ;;
  accept) auth='"Bob"' ;;
  *) exit 10 ;;
esac
nauth="$auth" actas='"Alice"' tree='[{"id":"0","kind":"create"}]'
[[ "$mode" != wrong-authorizer ]] || { auth='"Mallory"'; nauth='"Mallory"'; }
nextra=""
[[ "$mode" != second-run-differs || "$n" -ne 2 ]] || nextra=',"transactionVersion":"2.2"'
[[ "$mode" != party-leak ]] || actas='"Alice::1220abcdef"'
ntree="$tree"
[[ "$mode" != empty-tree ]] || { tree='[]'; ntree='[]'; }
printf '{"schema":"%s","status":"decoded, hash not verified","mode":"scenario","step":"%s","outcome":"interpretable","actAs":[%s],"requiredAuthorizers":[%s],"tree":%s,"preparedTransactionHash":"%064d","costEstimation":{"estimationTimestamp":"2026-01-01T00:00:00Z","totalTrafficCostEstimation":0},"ledgerEnd":{"before":%d,"after":%d},"normalized":{"mode":"scenario","step":"%s","outcome":"interpretable","actAs":[%s],"requiredAuthorizers":[%s],"tree":%s%s}}\n' \
  "$schema" "$step" "$actas" "$auth" "$tree" 0 "$before" "$after" "$step" "$actas" "$nauth" "$ntree" "$nextra"
EOF
  cat >"$work/dpm-stub" <<'EOF'
#!/usr/bin/env bash
printf '%s|%s\n' "$1" "${DPM_AUTO_INSTALL-unset}" >>"$STUB_DIR/dpm.log"
[[ "$1" == build && "${STUB_MODE:-ok}" != build-fails ]] || exit 1
exit 0
EOF
  chmod +x "$work/cdx-stub" "$work/dpm-stub"
  parent="$work/parent"
  mkdir -p "$parent"
  log_file="$work/last.log"
  # run_dry MODE: one harness run with the stubs. The inherited DPM_AUTO_INSTALL is "true" on purpose,
  # to prove the harness forces false. The orphan check is told to look for a pattern no real process
  # has, so the host's own process list cannot change the verdict (as in corpus-selftest). Whatever
  # happens, parent must be empty afterwards (the work directory was removed).
  run_dry() {
    : >"$work/dpm.log"; : >"$work/cdx.log"; rm -f "$work"/count-*
    ( export CDX_SCAFFOLD_WORKDIR="$parent" STUB_MODE="$1" STUB_DIR="$work" REAL_CDX="$work/cdx-real" DPM_AUTO_INSTALL=true
      export CDX_ORPHAN_PATTERN="canton-selftest-fake" ORPHAN_WAIT=1
      if [[ "$1" == no-java-flag ]]; then export JAVA_TOOL_OPTIONS="-Xmx64m"; else export JAVA_TOOL_OPTIONS="-XX:-UseBASE64Intrinsics"; fi
      if [[ "$1" == check-cannot-fail ]]; then DRYRUN_PY='import sys; sys.exit(0)'; fi
      scaffold_with_workdir dry_run_check_run "$work/cdx-stub" "$work/dpm-stub" ) >"$log_file" 2>&1
    local r=$?
    [[ -z "$(ls -A "$parent")" ]] || die "dry-run-selftest: mode $1 left a temporary directory behind"
    return "$r"
  }
  # expect_dry MODE WANT MESSAGE: WANT is 0 (must succeed) or fail (must not); MESSAGE must be in the log.
  expect_dry() {
    rc=0; run_dry "$1" || rc=$?
    if [[ "$2" == 0 ]]; then
      [[ "$rc" -eq 0 ]] || { cat "$log_file" >&2; die "dry-run-selftest: mode $1: expected success, got ${rc}"; }
    else
      [[ "$rc" -ne 0 ]] || die "dry-run-selftest: mode $1: a planted failure was not detected"
    fi
    grep -Fq -- "$3" "$log_file" || { cat "$log_file" >&2; die "dry-run-selftest: mode $1: the log lacks: $3"; }
  }
  expect_dry ok 0 "twin PASS (6 planted faults all rejected)"
  # 5 cdx dry-run calls (two targets twice, one ad-hoc), 3 dpm builds; auto-install off and the J4S flag everywhere.
  [[ "$(wc -l <"$work/cdx.log")" -eq 5 ]] || die "dry-run-selftest: expected 5 cdx dry-run calls, got $(wc -l <"$work/cdx.log")"
  [[ "$(wc -l <"$work/dpm.log")" -eq 3 ]] || die "dry-run-selftest: expected 3 dpm builds, got $(wc -l <"$work/dpm.log")"
  [[ -z "$(awk -F'|' '$1 != "false" || index($2, "-XX:-UseBASE64Intrinsics") == 0' "$work/cdx.log")" ]] || die "dry-run-selftest: cdx ran without DPM_AUTO_INSTALL=false or without the J4S flag"
  [[ -z "$(awk -F'|' '$2 != "false"' "$work/dpm.log")" ]] || die "dry-run-selftest: dpm ran without DPM_AUTO_INSTALL=false"
  expect_dry ledger-moved fail "the ledger end moved across the prepare"
  expect_dry second-run-differs fail "the two normalized views differ"
  expect_dry dry-run-exit-3 fail "cdx dry-run exited 3, want 0"
  expect_dry wrong-authorizer fail "required authorizers are"
  expect_dry bad-schema fail "schema is"
  expect_dry party-leak fail "holds a ledger party id"
  expect_dry empty-tree fail "the interpreted tree is empty"
  expect_dry adhoc-wrong-code fail "rejection is"
  expect_dry adhoc-interpretable fail "outcome is"
  expect_dry build-fails fail "dpm build failed"
  expect_dry no-java-flag fail "JAVA_TOOL_OPTIONS is missing"
  # A check that cannot fail (an assertion program that always exits 0) must be caught by the live twin.
  expect_dry check-cannot-fail fail "so it cannot fail"
  rm -rf "$work"
  trap - EXIT
  log "dry-run-selftest PASS"
}
# END dry-run-check

# ---- example check (M3 S11-ci): the vault-starter-privacy example, run live ----
#
# Why this exists. examples/vault-starter-privacy (M3 slice S11) was written with no dpm and no JDK, so
# its Go tests (run by all-go) only prove that its files agree with each other. Whether the Daml builds,
# whether its Daml Script tests pass, and whether the scenarios give the results that the design note
# (docs/internal/design/m3-s11-vault-starter-privacy.md, section 3) wrote down before any run, can only be shown
# by the pinned dpm and a real sandbox. example-check does that, in the existing sdk job (same JDK, same
# JAVA_TOOL_OPTIONS, same pinned dpm), on a COPY of the example in one fresh mktemp -d directory.
#
# What example-check does:
#   1. dpm build and dpm test on the copy (at least one passed test).
#   2. cdx test scenarios/main.scenario.yaml must exit 0, and its report must say that every assertion
#      passed and must hold the twelve assertion ids the design note lists (EXAMPLE_MAIN_IDS), including
#      invariants[0].never and invariants[1].never.
#   3. cdx test scenarios/divulgence.scenario.yaml must exit 0 with its four listed ids passing, and the
#      divulged nested-node assertion must carry the evidence "derived: witness, observed: present"
#      (the funder is informed of a consuming exercise, so it witnesses the nested create without being a
#      stakeholder: the case the independent security reviewer recorded as INFO-7 on PR #311, finding N-1).
#   4. The mutation twin: mutate.sh makes a temporary mutated copy (BorrowPosition gains the line
#      "observer funders"). cdx test of the mutated main scenario must exit EXACTLY 1 (not 0: the check
#      cannot fail; not 2: the mutant did not build, which proves nothing), exactly one assertion must
#      fail, it must be invariants[1].never with the reason OBSERVED-PRESENT, and invariants[0].never must
#      still pass. The unmutated example passed in step 2 of this same run.
#   5. The divulgence twin, scenarios/divulgence-never-twin.scenario.yaml, asserts the opposite of the
#      divulged case and must exit exactly 1, failing only invariants[0].never with OBSERVED-PRESENT.
#   6. orphan-check against a baseline taken before the runs (the baseline file lives in the work
#      directory), then a failing twin of the assertion program itself: planted faults in copies of the
#      real reports (a missing id, an inconclusive assertion, a failing assertion, a mutant report whose
#      failing assertion was turned into a pass) must each be refused. If one is accepted the step fails
#      with "so it cannot fail".
#
# Safety rules of this block (the same as scaffold-check and dry-run-check): the example is only read
# from the checkout and every build output lives in the work directory that an EXIT trap removes (the
# removal is checked); DPM_AUTO_INSTALL is forced to false; JAVA_TOOL_OPTIONS is only READ and must
# carry the Java4Shell flag; no network access of its own and no token or secret of any kind; the sandbox
# authorization stays off (the cdx test default). example-selftest proves the harness itself without
# dpm, java or a sandbox, with planted failures for every check above.
# BEGIN example-check

# EXAMPLE_REL is the example directory, relative to the repository root.
EXAMPLE_REL="examples/vault-starter-privacy"

# The report assertion ids each scenario must produce, by stable id (README of the example, design note
# section 3). A step's own "<step>.fails" assertion is not listed: the check requires EVERY assertion of
# the report to pass, listed or not, and the listed ids to be present. The Go test
# TestCIAssertionIDsMatchScenarios (examples/vault-starter-privacy/example_test.go) rebuilds these lists
# from the scenario files with the strict loader and fails if they drift apart.
# BEGIN example-ids main
EXAMPLE_MAIN_IDS=(
  "create-market.expect.visible[Funder][Main:Market]"
  "create-market.expect.visible[Borrower][Main:Market]"
  "create-market.expect.authorizers"
  "deposit.expect.visible[Funder][Main:FunderDeposit]"
  "deposit.expect.visible[Operator][Main:FunderDeposit]"
  "deposit.expect.authorizers"
  "borrow.expect.visible[Borrower][Main:BorrowPosition]"
  "borrow.expect.visible[Operator][Main:BorrowPosition]"
  "borrow.expect.authorizers"
  "repay.expect.authorizers"
  "invariants[0].never"
  "invariants[1].never"
)
# END example-ids main
# BEGIN example-ids divulgence
EXAMPLE_DIV_IDS=(
  "create-consuming-market.expect.visible[Funder][Divulgence:ConsumingMarket]"
  "consuming-borrow.expect.visible[Borrower][Divulgence:DivulgedPosition]"
  "consuming-borrow.expect.visible[Funder][Divulgence:DivulgedPosition]"
  "consuming-borrow.expect.authorizers"
)
# END example-ids divulgence
# BEGIN example-ids twin
EXAMPLE_TWIN_IDS=(
  "invariants[0].never"
)
# END example-ids twin
# EXAMPLE_DIV_WITNESS_ID is the divulged nested-node assertion: it must pass with derived "witness".
EXAMPLE_DIV_WITNESS_ID="consuming-borrow.expect.visible[Funder][Divulgence:DivulgedPosition]"

# EXAMPLE_PY: the assertion program (Python 3 standard library only), run as python3 -I -B -c. It reads
# one cdx report (the --report file of "cdx test": schema cdx.report.v1, an "assertions" list of objects
# with id, outcome, optional reason and evidence). Modes:
#   pass REPORT ID...                every assertion of REPORT has outcome "pass", and every ID is present
#   fail REPORT FAILID REASON ID...  exactly one assertion is not "pass"; it is FAILID with outcome "fail"
#                                    and reason REASON; every ID (other than FAILID) is present and passes
#   evidence REPORT ID KEY=VALUE...  assertion ID is present and its evidence object has each KEY equal VALUE
#   dump REPORT                      diagnostic only (always exit 0): step statuses and every non-pass assertion with its reason
#   plant drop SRC DST ID            write a copy of SRC without assertion ID
#   plant outcome SRC DST ID VALUE   write a copy of SRC with the outcome of assertion ID set to VALUE
# Duplicate JSON keys, duplicate assertion ids, unreadable or non-report input are refused (exit 1).
# Exit 0 = the assertion held, 1 = it did not (message on stderr), 2 = usage error.
EXAMPLE_PY="$(cat <<'PY'
import json, sys

def fail(msg):
    print("example-check: " + msg, file=sys.stderr)
    sys.exit(1)

def pairs(items):
    # json object_pairs_hook: refuse a duplicate key (a second "outcome" must not hide the first).
    d = {}
    for k, v in items:
        if k in d:
            fail("duplicate JSON key %r" % k)
        d[k] = v
    return d

def load(path):
    try:
        with open(path, encoding="utf-8") as f:
            doc = json.load(f, object_pairs_hook=pairs)
    except (OSError, ValueError) as e:
        fail("cannot read %s as JSON: %s" % (path, e))
    if not isinstance(doc, dict) or doc.get("schema") != "cdx.report.v1":
        fail("%s is not a cdx.report.v1 document" % path)
    return doc

def index(doc, path):
    lst = doc.get("assertions")
    if not isinstance(lst, list) or not lst:
        fail("%s has no assertions (a run that checked nothing proves nothing)" % path)
    by = {}
    for a in lst:
        if not isinstance(a, dict) or not isinstance(a.get("id"), str) or not isinstance(a.get("outcome"), str):
            fail("%s holds a malformed assertion: %r" % (path, a))
        if a["id"] in by:
            fail("%s holds the assertion id %r twice" % (path, a["id"]))
        by[a["id"]] = a
    return by

def usage():
    print("usage: pass R ID... | fail R FAILID REASON ID... | evidence R ID K=V... | dump R | plant drop|outcome SRC DST ID [VALUE]", file=sys.stderr)
    sys.exit(2)

def main(argv):
    if len(argv) < 3:
        usage()
    mode, path = argv[1], argv[2]
    if mode == "pass":
        by = index(load(path), path)
        bad = sorted(i for i, a in by.items() if a["outcome"] != "pass")
        if bad:
            fail("%s: assertion(s) not pass: %s" % (path, ", ".join("%s=%s" % (i, by[i]["outcome"]) for i in bad)))
        for i in argv[3:]:
            if i not in by:
                fail("%s: the expected assertion id is missing: %s" % (path, i))
    elif mode == "fail":
        if len(argv) < 5:
            usage()
        fid, reason, want = argv[3], argv[4], argv[5:]
        by = index(load(path), path)
        bad = sorted(i for i, a in by.items() if a["outcome"] != "pass")
        if bad != [fid]:
            fail("%s: the failing assertion(s) are %s, want exactly [%s]" % (path, bad, fid))
        a = by[fid]
        if a["outcome"] != "fail":
            fail("%s: %s has outcome %s, want fail (inconclusive is not a failure)" % (path, fid, a["outcome"]))
        if a.get("reason") != reason:
            fail("%s: %s has reason %r, want %r" % (path, fid, a.get("reason"), reason))
        for i in want:
            if i != fid and (i not in by or by[i]["outcome"] != "pass"):
                fail("%s: the assertion %s must be present and pass" % (path, i))
    elif mode == "evidence":
        if len(argv) < 5:
            usage()
        by = index(load(path), path)
        a = by.get(argv[3])
        if a is None:
            fail("%s: the assertion id is missing: %s" % (path, argv[3]))
        ev = a.get("evidence")
        if not isinstance(ev, dict):
            fail("%s: %s has no evidence object" % (path, argv[3]))
        for kv in argv[4:]:
            k, sep, v = kv.partition("=")
            if not sep or ev.get(k) != v:
                fail("%s: %s evidence %s is %r, want %r" % (path, argv[3], k, ev.get(k), v))
    elif mode == "dump":
        # Diagnostic only, never a verdict (always exit 0): print the step statuses and every assertion that
        # is not "pass" with its reason, so a red run says WHY (cdx test itself prints only a step count).
        # Each reason is cut at 700 characters and at most 40 assertions are shown.
        try:
            with open(path, encoding="utf-8") as f:
                doc = json.load(f)
            steps = doc.get("steps") or []
            lst = doc.get("assertions") or []
        except (OSError, ValueError, AttributeError) as e:
            print("example-check: report %s is unreadable: %s" % (path, e), file=sys.stderr)
            sys.exit(0)
        print("example-check: report: steps: " + ", ".join("%s=%s" % (x.get("id"), x.get("status")) for x in steps if isinstance(x, dict)), file=sys.stderr)
        shown = 0
        for a in lst:
            if isinstance(a, dict) and a.get("outcome") != "pass" and shown < 40:
                print("example-check: report: %s %s %s" % (a.get("id"), a.get("outcome"), str(a.get("reason", ""))[:700]), file=sys.stderr)
                shown += 1
        print("example-check: report: %d assertion(s), %d not pass shown" % (len(lst), shown), file=sys.stderr)
    elif mode == "plant":
        if len(argv) < 6 or argv[2] not in ("drop", "outcome"):
            usage()
        sub, src, dst, aid = argv[2], argv[3], argv[4], argv[5]
        doc = load(src)
        by = index(doc, src)
        if aid not in by:
            fail("plant: %s is not in %s" % (aid, src))
        if sub == "drop":
            doc["assertions"] = [a for a in doc["assertions"] if a["id"] != aid]
        else:
            if len(argv) != 7:
                usage()
            by[aid]["outcome"] = argv[6]
        with open(dst, "w", encoding="utf-8") as f:
            json.dump(doc, f)
    else:
        usage()

main(sys.argv)
PY
)"

# example_py ARGS...: run the assertion program (isolated mode, no bytecode files).
example_py() { python3 -I -B -c "$EXAMPLE_PY" "$@"; }

# example_assert_env: force DPM_AUTO_INSTALL=false and require the J4S hardening flag in the inherited
# JAVA_TOOL_OPTIONS (I-3). The variable is only read.
example_assert_env() {
  export DPM_AUTO_INSTALL=false
  case " ${JAVA_TOOL_OPTIONS-} " in
    *" -XX:-UseBASE64Intrinsics "*) ;;
    *) die "example-check: JAVA_TOOL_OPTIONS is missing -XX:-UseBASE64Intrinsics (the Java4Shell flag must be inherited)" ;;
  esac
}

# example_cdx_test BIN LABEL DIR SCENARIO REPORT [ACCEPT]: run "cdx test --report REPORT SCENARIO" with DIR as the
# working directory (a Daml project), through reap_run (a defunct child of cdx fails the step), and print
# cdx's own exit status on standard output. The caller decides what that status must be. The report path
# must not exist yet. cdx's own output goes to standard error, so standard output carries only the status.
example_cdx_test() {
  local bin="$1" label="$2" dir="$3" sc="$4" report="$5" accept="${6:-0}" rc=0
  [[ ! -e "$report" ]] || die "example-check: ${label}: the report path already exists: ${report}"
  (cd "$dir" && slog_run "$accept" "example-check ${label}" "$bin" test --report "$report" "$sc" >&2) || rc=$?
  # Always show the step statuses and non-pass assertions of the report (diagnostic only, never a verdict).
  [[ ! -f "$report" ]] || example_py dump "$report" >&2 || true
  printf '%s\n' "$rc"
}

# example_check_run BIN DPM WORK: the body of example-check. BIN is the cdx binary, DPM the pinned dpm,
# WORK an empty directory that the caller removes. Runs in a subshell of the caller. Every command is
# checked explicitly: set -e is not active in that subshell.
example_check_run() {
  local bin="$1" dpm="$2" work="$3" ex out rc base mut p
  local main_rep div_rep mut_rep twin_rep
  example_assert_env
  [[ -d "$ROOT/$EXAMPLE_REL" ]] || die "example-check: ${EXAMPLE_REL} is missing from the checkout"
  # The orphan baseline lives in WORK (S6a lesson: nothing of this step stays in the shared /tmp).
  base="$(TMPDIR="$work" orphan_baseline)"
  # Work on a copy: dpm build writes .daml/ and cdx test writes .cdx/ into the project directory.
  ex="$work/example"
  cp -R "$ROOT/$EXAMPLE_REL" "$ex" || die "example-check: could not copy the example"
  log "example-check: dpm build"
  (cd "$ex" && "$dpm" build) || die "example-check: dpm build failed in the example"
  log "example-check: dpm test"
  out="$(cd "$ex" && "$dpm" test 2>&1)" || { printf '%s\n' "$out" >&2; die "example-check: dpm test failed in the example"; }
  printf '%s\n' "$out" >&2
  # dpm test can exit 0 with no test run; require at least one passed test, as scaffold-check does.
  grep -Eq '[1-9][0-9]* (test )?passed' <<<"$out" || die "example-check: dpm test in the example reported no passed test"
  # 2. The unmutated main scenario: exit 0, every assertion pass, the twelve ids present.
  main_rep="$work/main.report.json"
  log "example-check: cdx test main scenario (expect exit 0, all assertions pass)"
  rc="$(example_cdx_test "$bin" main "$ex" scenarios/main.scenario.yaml "$main_rep")"
  [[ "$rc" -eq 0 ]] || die "example-check: cdx test on the main scenario exited ${rc}, want 0"
  example_py pass "$main_rep" "${EXAMPLE_MAIN_IDS[@]}" || die "example-check: the main scenario report failed the assertion check"
  # 3. The divulged nested-node case: exit 0, four ids pass, and the witness evidence.
  div_rep="$work/divulgence.report.json"
  log "example-check: cdx test divulgence scenario (expect exit 0, derived witness / observed present)"
  rc="$(example_cdx_test "$bin" divulgence "$ex" scenarios/divulgence.scenario.yaml "$div_rep")"
  [[ "$rc" -eq 0 ]] || die "example-check: cdx test on the divulgence scenario exited ${rc}, want 0"
  example_py pass "$div_rep" "${EXAMPLE_DIV_IDS[@]}" || die "example-check: the divulgence report failed the assertion check"
  example_py evidence "$div_rep" "$EXAMPLE_DIV_WITNESS_ID" derived=witness observed=present || die "example-check: the divulged nested-node assertion lacks the witness evidence"
  # 4. The mutation twin, on a temporary mutated copy made by the example's own script.
  mut="$work/mutant"
  log "example-check: mutate.sh, cdx test of the mutant (expect exit exactly 1 naming invariants[1].never)"
  bash "$ex/mutate.sh" "$mut" || die "example-check: mutate.sh failed"
  [[ "$(grep -c '^ *observer funders$' "$mut/daml/Main.daml" || true)" -eq 1 ]] || die "example-check: the mutant does not hold exactly one 'observer funders' line"
  mut_rep="$work/mutant.report.json"
  rc="$(example_cdx_test "$bin" mutant "$mut" scenarios/main.scenario.yaml "$mut_rep" 1)"
  [[ "$rc" -eq 1 ]] || die "example-check: the mutant exited ${rc}, want exactly 1 (0 would mean the check cannot fail; 2 a mutant that does not build, which proves nothing; 4 invalid input; 6 inconclusive; 10 crash)"
  example_py fail "$mut_rep" "invariants[1].never" OBSERVED-PRESENT "invariants[0].never" || die "example-check: the mutant report does not name invariants[1].never as the one failure"
  # 5. The divulgence twin.
  twin_rep="$work/twin.report.json"
  log "example-check: cdx test divulgence twin (expect exit exactly 1 naming invariants[0].never)"
  rc="$(example_cdx_test "$bin" twin "$ex" scenarios/divulgence-never-twin.scenario.yaml "$twin_rep" 1)"
  [[ "$rc" -eq 1 ]] || die "example-check: the divulgence twin exited ${rc}, want exactly 1"
  example_py fail "$twin_rep" "invariants[0].never" OBSERVED-PRESENT || die "example-check: the divulgence twin report does not name invariants[0].never as the one failure"
  orphan_check "$base"
  # 6. Failing twin of the assertion program, on copies of the real reports: each fault must be refused.
  p="$work/planted.json"
  example_py plant drop "$main_rep" "$p" "invariants[1].never" || die "example-check: twin: could not plant a dropped id"
  if example_py pass "$p" "${EXAMPLE_MAIN_IDS[@]}" 2>/dev/null; then die "example-check: twin: a report with a missing id was ACCEPTED, so it cannot fail"; fi
  example_py plant outcome "$main_rep" "$p" "invariants[0].never" inconclusive || die "example-check: twin: could not plant an inconclusive outcome"
  if example_py pass "$p" "${EXAMPLE_MAIN_IDS[@]}" 2>/dev/null; then die "example-check: twin: an inconclusive assertion was ACCEPTED, so it cannot fail"; fi
  example_py plant outcome "$main_rep" "$p" "deposit.expect.authorizers" fail || die "example-check: twin: could not plant a failing outcome"
  if example_py pass "$p" "${EXAMPLE_MAIN_IDS[@]}" 2>/dev/null; then die "example-check: twin: a failing assertion was ACCEPTED, so it cannot fail"; fi
  example_py plant outcome "$mut_rep" "$p" "invariants[1].never" pass || die "example-check: twin: could not plant a passing mutant"
  if example_py fail "$p" "invariants[1].never" OBSERVED-PRESENT 2>/dev/null; then die "example-check: twin: a mutant report with no failure was ACCEPTED, so it cannot fail"; fi
  example_py plant outcome "$div_rep" "$p" "$EXAMPLE_DIV_WITNESS_ID" fail || die "example-check: twin: could not plant a failing divulgence outcome"
  if example_py pass "$p" "${EXAMPLE_DIV_IDS[@]}" 2>/dev/null; then die "example-check: twin: a failing divulgence assertion was ACCEPTED, so it cannot fail"; fi
  log "example-check: twin PASS (5 planted report faults all refused)"
  return 0
}

# step_example_check: the live check, run by the sdk job after dpm-cli and sdk-install.
step_example_check() {
  local bin dpm rc=0
  example_assert_env
  assert_dpm_cli
  dpm="$(dpm_bin)"
  [[ -x "$dpm" ]] || die "example-check: the pinned dpm is not executable at ${dpm}; run dpm-cli first (a failure, not a skip)"
  # cdx test starts its own sandbox through dpm and finds the pinned dpm only through CDX_DPM.
  export CDX_DPM="$dpm"
  bin="$(e2_cdx_bin)"
  if [[ -z "${CDX_BIN:-}" ]]; then
    command -v go >/dev/null || die "example-check: go is not on PATH, cannot build cdx"
    mkdir -p "$TOOLS_DIR/bin"
    go build -o "$bin" ./cmd/cdx || die "example-check: go build ./cmd/cdx failed"
  fi
  [[ -x "$bin" ]] || die "example-check: cdx binary is not executable (${bin})"
  scaffold_with_workdir example_check_run "$bin" "$dpm" || rc=$?
  [[ "$rc" -eq 0 ]] || exit "$rc"
  log "example-check PASS (main, divulgence, mutant exit 1 naming invariants[1].never, divulgence twin, assertion twin)"
}

# step_example_selftest: no dpm, no java, no sandbox. It drives example_check_run with a stub dpm and a
# stub cdx whose "test" writes a canned report for the scenario it is given (STUB_MODE can corrupt it),
# on the real example files and the real mutate.sh. Every failure mode has a planted twin that must be
# reported, each asserted by its message: a failing build, no passed test, a main scenario that exits 1,
# a report missing an id, an inconclusive assertion, no witness evidence, a mutant that exits 0 or 2, a
# mutant that fails the wrong assertion or two, a wrong reason, a twin that exits 0 or fails the wrong
# id, a missing J4S flag, a leftover temporary directory, and an assertion program that cannot fail.
step_example_selftest() {
  local work parent rc log_file p
  # 1. Script structure: syntax, and shellcheck on this block when shellcheck is installed.
  bash -n "$ROOT/ci.sh" || die "example-selftest: bash -n ci.sh failed"
  if command -v shellcheck >/dev/null 2>&1; then
    work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-example-selftest-XXXXXX")"
    { printf '#!/usr/bin/env bash\n'; sed -n '/^# BEGIN example-check$/,/^# END example-check$/p' "$ROOT/ci.sh"; } >"$work/block.sh"
    [[ "$(grep -c '^example_check_run()' "$work/block.sh" || true)" -eq 1 ]] || { rm -rf "$work"; die "example-selftest: could not extract the example block for shellcheck"; }
    shellcheck -s bash -S warning -e SC2154 "$work/block.sh" || { rm -rf "$work"; die "example-selftest: shellcheck found problems in the example block"; }
    rm -rf "$work"
    log "example-selftest: shellcheck clean on the example block"
  else
    log "example-selftest: shellcheck is not installed; skipped (bash -n passed)"
  fi
  # 2. Workflow wiring: the live step in the sdk job, the selftest in the go job. Twin: a copy without
  # the step must be detected. (dry-run-selftest parses the whole ci.yml as YAML.)
  scaffold_job_has .github/workflows/ci.yml sdk example-check || die "example-selftest: the sdk job of ci.yml does not run ./ci.sh example-check"
  scaffold_job_has .github/workflows/ci.yml go example-selftest || die "example-selftest: the go job of ci.yml does not run ./ci.sh example-selftest"
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-example-selftest-XXXXXX")"
  # Every die below exits the script; the EXIT trap removes the work directory on every path (expanded
  # now with printf %q, as in scaffold-selftest).
  # shellcheck disable=SC2064
  trap "rm -rf -- $(printf '%q' "$work")" EXIT
  grep -v 'ci.sh example-check' .github/workflows/ci.yml >"$work/no-step.yml" || true
  if scaffold_job_has "$work/no-step.yml" sdk example-check; then die "example-selftest: the wiring check accepted a workflow without the step"; fi
  # 3. The assertion program on hand-written reports (no cdx at all).
  cat >"$work/good.json" <<'EOF'
{"schema":"cdx.report.v1","assertions":[{"id":"a","outcome":"pass"},{"id":"b","outcome":"pass","evidence":{"derived":"witness","observed":"present"}}]}
EOF
  cat >"$work/bad.json" <<'EOF'
{"schema":"cdx.report.v1","assertions":[{"id":"a","outcome":"pass"},{"id":"b","outcome":"fail","reason":"OBSERVED-PRESENT"}]}
EOF
  example_py pass "$work/good.json" a b || die "example-selftest: a good report was refused"
  example_py fail "$work/bad.json" b OBSERVED-PRESENT a || die "example-selftest: a good failing report was refused"
  example_py evidence "$work/good.json" b derived=witness observed=present || die "example-selftest: good evidence was refused"
  if example_py pass "$work/bad.json" a 2>/dev/null; then die "example-selftest: a failing report passed the pass check"; fi
  if example_py pass "$work/good.json" a missing 2>/dev/null; then die "example-selftest: a missing id was accepted"; fi
  if example_py fail "$work/bad.json" a OBSERVED-PRESENT 2>/dev/null; then die "example-selftest: the wrong failing id was accepted"; fi
  if example_py fail "$work/bad.json" b OTHER 2>/dev/null; then die "example-selftest: the wrong reason was accepted"; fi
  if example_py fail "$work/good.json" b OBSERVED-PRESENT 2>/dev/null; then die "example-selftest: a report with no failure was accepted by the fail check"; fi
  if example_py evidence "$work/good.json" b derived=non-witness 2>/dev/null; then die "example-selftest: wrong evidence was accepted"; fi
  printf '{"schema":"cdx.report.v1","assertions":[{"id":"a","outcome":"fail","outcome":"pass"}]}' >"$work/dupkey.json"
  printf '{"schema":"cdx.report.v1","assertions":[{"id":"a","outcome":"pass"},{"id":"a","outcome":"pass"}]}' >"$work/dupid.json"
  printf '{"schema":"cdx.report.v1","assertions":[]}' >"$work/empty.json"
  printf '{"schema":"other","assertions":[{"id":"a","outcome":"pass"}]}' >"$work/schema.json"
  printf 'not json' >"$work/notjson.json"
  rc=0; example_py dump "$work/bad.json" 2>"$work/dump.out" || rc=$?
  { [[ "$rc" -eq 0 ]] && grep -Fq "report: b fail OBSERVED-PRESENT" "$work/dump.out"; } || die "example-selftest: dump did not print the failing assertion with its reason"
  rc=0; example_py dump "$work/notjson.json" 2>/dev/null || rc=$?
  [[ "$rc" -eq 0 ]] || die "example-selftest: dump must never fail (got ${rc})"
  for p in dupkey dupid empty schema notjson missing; do
    rc=0; example_py pass "$work/$p.json" 2>/dev/null || rc=$?
    [[ "$rc" -eq 1 ]] || die "example-selftest: ${p} input was not refused with exit 1 (got ${rc})"
  done
  rc=0; example_py bogus "$work/good.json" 2>/dev/null || rc=$?
  [[ "$rc" -eq 2 ]] || die "example-selftest: a usage error did not exit 2 (got ${rc})"
  # 4. The harness, with stub dpm and stub cdx test, on the real example files and mutate.sh.
  cat >"$work/cdx-stub" <<'EOF'
#!/usr/bin/env bash
# Stand-in for cdx: "test --report REPORT SCENARIO" writes a canned cdx.report.v1 for the scenario and
# exits with the status the real cdx would give. A project whose daml/Main.daml has the mutation line
# behaves as the mutant. STUB_MODE corrupts one behaviour. Ids come from STUB_MAIN_IDS, STUB_DIV_IDS
# and STUB_TWIN_IDS (newline separated).
set -euo pipefail
[[ "${1:-}" == test ]] || exit 10
shift
report="" sc=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --report) report="$2"; shift 2 ;;
    *) sc="$1"; shift ;;
  esac
done
printf '%s|%s\n' "${DPM_AUTO_INSTALL-unset}" "${JAVA_TOOL_OPTIONS-}" >>"$STUB_DIR/cdx.log"
mode="${STUB_MODE:-ok}"
if [[ "$mode" == main-inconclusive ]]; then
  # Like the real sandbox: a log under TMPDIR that is deleted when the run ends.
  sdir="$(mktemp -d "${TMPDIR:-/tmp}/cdx-sandbox-stub-XXXXXX")"
  printf 'ERROR LEDGER_API_INTERNAL_ERROR stub: a planted sandbox error\n' >"$sdir/sandbox.log"
  sleep 1
  trap 'rm -rf "$sdir"' EXIT
fi
mutant=no
grep -q '^ *observer funders$' daml/Main.daml && mutant=yes
case "$sc" in
  scenarios/main.scenario.yaml) if [[ "$mutant" == yes ]]; then kind=mutant; else kind=main; fi ;;
  scenarios/divulgence.scenario.yaml) kind=div ;;
  scenarios/divulgence-never-twin.scenario.yaml) kind=twin ;;
  *) exit 10 ;;
esac
export KIND="$kind" MODE="$mode" REPORT="$report"
python3 -I -B - <<'PY'
import json, os, sys
kind, mode = os.environ["KIND"], os.environ["MODE"]
ids = {"main": "STUB_MAIN_IDS", "mutant": "STUB_MAIN_IDS", "div": "STUB_DIV_IDS", "twin": "STUB_TWIN_IDS"}[kind]
names = [i for i in os.environ[ids].split("\n") if i]
# A step's own "<step>.fails" assertions exist in real reports and must be tolerated.
names.append("stepx.fails")
a = {i: {"id": i, "outcome": "pass"} for i in names}
rc = 0
if kind == "div":
    a["consuming-borrow.expect.visible[Funder][Divulgence:DivulgedPosition]"]["evidence"] = {
        "derived": "non-witness" if mode == "div-no-witness" else "witness", "observed": "present"}
fid = {"mutant": "invariants[1].never", "twin": "invariants[0].never"}.get(kind)
if fid:
    a[fid].update(outcome="fail", reason="OBSERVED-PRESENT")
    rc = 1
if kind == "main" and mode == "main-exit-1":
    rc = 1
if kind == "main" and mode == "main-missing-id":
    del a["invariants[0].never"]
if kind == "main" and mode == "main-inconclusive":
    a["deposit.expect.authorizers"]["outcome"] = "inconclusive"; rc = 6
if kind == "div" and mode == "div-exit-1":
    rc = 1
if kind == "mutant" and mode == "mutant-passes":
    a[fid].update(outcome="pass"); a[fid].pop("reason"); rc = 0
if kind == "mutant" and mode == "mutant-exit-2":
    rc = 2
if kind == "mutant" and mode == "mutant-wrong-id":
    a[fid].update(outcome="pass"); a[fid].pop("reason")
    a["invariants[0].never"].update(outcome="fail", reason="OBSERVED-PRESENT")
if kind == "mutant" and mode == "mutant-two-fails":
    a["invariants[0].never"].update(outcome="fail", reason="OBSERVED-PRESENT")
if kind == "mutant" and mode == "mutant-wrong-reason":
    a[fid]["reason"] = "OBSERVED-ABSENT"
if kind == "mutant" and mode == "mutant-inconclusive":
    a[fid].update(outcome="inconclusive", reason="DERIVED-MISMATCH")
if kind == "twin" and mode == "twin-passes":
    a[fid].update(outcome="pass"); a[fid].pop("reason"); rc = 0
if kind == "twin" and mode == "twin-wrong-id":
    a[fid].update(outcome="pass"); a[fid].pop("reason")
    a["stepx.fails"].update(outcome="fail", reason="OBSERVED-PRESENT")
with open(os.environ["REPORT"], "w") as f:
    json.dump({"schema": "cdx.report.v1", "assertions": list(a.values())}, f)
sys.exit(rc)
PY
EOF
  cat >"$work/dpm-stub" <<'EOF'
#!/usr/bin/env bash
printf '%s|%s\n' "$1" "${DPM_AUTO_INSTALL-unset}" >>"$STUB_DIR/dpm.log"
case "$1:${STUB_MODE:-ok}" in
  build:build-fails) exit 1 ;;
  test:no-passed-test) echo "Test Summary: 0 tests"; exit 0 ;;
  test:*) echo "Test Summary: 1 test passed"; exit 0 ;;
  build:*) exit 0 ;;
esac
exit 3
EOF
  chmod +x "$work/cdx-stub" "$work/dpm-stub"
  parent="$work/parent"
  mkdir -p "$parent"
  log_file="$work/last.log"
  # run_example MODE: one harness run with the stubs. The inherited DPM_AUTO_INSTALL is "true" on purpose,
  # to prove the harness forces false. The orphan check is told to look for a pattern no real process
  # has, so the host's process list cannot change the verdict. Whatever happens, parent must be empty
  # afterwards (the work directory was removed).
  run_example() {
    : >"$work/dpm.log"; : >"$work/cdx.log"
    ( export CDX_SCAFFOLD_WORKDIR="$parent" STUB_MODE="$1" STUB_DIR="$work" DPM_AUTO_INSTALL=true
      STUB_MAIN_IDS="$(printf '%s\n' "${EXAMPLE_MAIN_IDS[@]}")" STUB_DIV_IDS="$(printf '%s\n' "${EXAMPLE_DIV_IDS[@]}")" STUB_TWIN_IDS="$(printf '%s\n' "${EXAMPLE_TWIN_IDS[@]}")"
      export STUB_MAIN_IDS STUB_DIV_IDS STUB_TWIN_IDS CDX_ORPHAN_PATTERN="canton-selftest-fake" ORPHAN_WAIT=1
      if [[ "$1" == no-java-flag ]]; then export JAVA_TOOL_OPTIONS="-Xmx64m"; else export JAVA_TOOL_OPTIONS="-XX:-UseBASE64Intrinsics"; fi
      if [[ "$1" == check-cannot-fail ]]; then EXAMPLE_PY='import sys; sys.exit(0)'; fi
      scaffold_with_workdir example_check_run "$work/cdx-stub" "$work/dpm-stub" ) >"$log_file" 2>&1
    local r=$?
    [[ -z "$(ls -A "$parent")" ]] || die "example-selftest: mode $1 left a temporary directory behind"
    return "$r"
  }
  # expect_example MODE WANT MESSAGE: WANT is 0 (must succeed) or fail (must not); MESSAGE must be in the log.
  expect_example() {
    rc=0; run_example "$1" || rc=$?
    if [[ "$2" == 0 ]]; then
      [[ "$rc" -eq 0 ]] || { cat "$log_file" >&2; die "example-selftest: mode $1: expected success, got ${rc}"; }
    else
      [[ "$rc" -ne 0 ]] || die "example-selftest: mode $1: a planted failure was not detected"
    fi
    grep -Fq -- "$3" "$log_file" || { cat "$log_file" >&2; die "example-selftest: mode $1: the log lacks: $3"; }
  }
  expect_example ok 0 "twin PASS (5 planted report faults all refused)"
  # 1 dpm build and 1 dpm test; 4 cdx test runs (main, divulgence, mutant, twin); auto-install off and J4S everywhere.
  [[ "$(wc -l <"$work/dpm.log")" -eq 2 ]] || die "example-selftest: expected 2 dpm calls (build, test), got $(wc -l <"$work/dpm.log")"
  [[ "$(wc -l <"$work/cdx.log")" -eq 4 ]] || die "example-selftest: expected 4 cdx test calls, got $(wc -l <"$work/cdx.log")"
  [[ -z "$(awk -F'|' '$1 != "false" || index($2, "-XX:-UseBASE64Intrinsics") == 0' "$work/cdx.log")" ]] || die "example-selftest: cdx ran without DPM_AUTO_INSTALL=false or without the J4S flag"
  [[ -z "$(awk -F'|' '$2 != "false"' "$work/dpm.log")" ]] || die "example-selftest: dpm ran without DPM_AUTO_INSTALL=false"
  expect_example build-fails fail "dpm build failed"
  expect_example no-passed-test fail "reported no passed test"
  expect_example main-exit-1 fail "main scenario exited 1, want 0"
  expect_example main-missing-id fail "the expected assertion id is missing: invariants[0].never"
  expect_example main-inconclusive fail "main scenario exited 6, want 0"
  # The diagnostic dump names the non-pass assertion and its outcome, so a red CI log says why.
  grep -Fq "example-check: report: deposit.expect.authorizers inconclusive" "$log_file" || { cat "$log_file" >&2; die "example-selftest: the report dump did not name the inconclusive assertion"; }
  expect_example div-exit-1 fail "divulgence scenario exited 1, want 0"
  expect_example div-no-witness fail "lacks the witness evidence"
  expect_example mutant-passes fail "the mutant exited 0, want exactly 1"
  expect_example mutant-exit-2 fail "the mutant exited 2, want exactly 1"
  expect_example mutant-wrong-id fail "the failing assertion(s) are ['invariants[0].never'], want exactly [invariants[1].never]"
  expect_example mutant-two-fails fail "want exactly [invariants[1].never]"
  expect_example mutant-wrong-reason fail "has reason 'OBSERVED-ABSENT', want 'OBSERVED-PRESENT'"
  expect_example mutant-inconclusive fail "has outcome inconclusive, want fail"
  expect_example twin-passes fail "the divulgence twin exited 0, want exactly 1"
  expect_example twin-wrong-id fail "want exactly [invariants[0].never]"
  expect_example no-java-flag fail "JAVA_TOOL_OPTIONS is missing"
  # A check that cannot fail (an assertion program that always exits 0) must be caught by the live twin.
  expect_example check-cannot-fail fail "so it cannot fail"
  # A harness that leaves its directory behind must fail (its trap is removed on purpose).
  scaffold_leaky() { trap - EXIT; return 0; }
  rc=0; ( export CDX_SCAFFOLD_WORKDIR="$parent"; scaffold_with_workdir scaffold_leaky ) >"$log_file" 2>&1 || rc=$?
  [[ "$rc" -ne 0 ]] || die "example-selftest: a leftover temporary directory was not detected"
  # 5. Sandbox-log capture and redaction (slog_run, slog_redact). The stub writes a sandbox log under
  # its TMPDIR and deletes it on exit, as the real sandbox does, so only the watcher can have kept it.
  cat >"$work/slog-stub" <<'EOF'
#!/usr/bin/env bash
d="$(mktemp -d "$TMPDIR/cdx-sandbox-stub-XXXXXX")"
for ((i = 1; i <= 300; i++)); do printf 'INFO line %d\n' "$i" >>"$d/sandbox.log"; done
printf 'ERROR LEDGER_API_INTERNAL_ERROR stub failure token=hunter2hunter2 ghp_0123456789abcdefghijABCDEFGHIJ\n' >>"$d/sandbox.log"
printf '    at com.example.Stub.fail(Stub.java:1)\n' >>"$d/sandbox.log"
sleep 1
rm -rf "$d"
exit "${STUB_RC:-6}"
EOF
  chmod +x "$work/slog-stub"
  mkdir -p "$work/slogtmp"
  # 5a. Unexpected status: the tail and the error section are printed, redacted, and the status is passed on.
  rc=0; ( export TMPDIR="$work/slogtmp"; slog_run "0" "stub run" "$work/slog-stub" ) >"$log_file" 2>&1 || rc=$?
  [[ "$rc" -eq 6 ]] || { cat "$log_file" >&2; die "example-selftest: slog_run changed the exit status (got ${rc}, want 6)"; }
  for p in "sandbox log tail (last 200 lines, redacted)" "INFO line 300" "INFO line 150" "ERROR LEDGER_API_INTERNAL_ERROR stub failure" "Stub.fail(Stub.java:1)" "ERROR / exception lines with 3 lines of context"; do
    grep -Fq -- "$p" "$log_file" || { cat "$log_file" >&2; die "example-selftest: slog_run output lacks: $p"; }
  done
  # Lines older than the last 200 are not in the tail, and no secret-looking value survives.
  ! grep -Fq -- "INFO line 50" "$log_file" || die "example-selftest: slog_run printed more than the last 200 lines"
  for p in hunter2hunter2 ghp_0123456789; do
    ! grep -Fq -- "$p" "$log_file" || { cat "$log_file" >&2; die "example-selftest: slog_run printed an unredacted secret-looking value (${p})"; }
  done
  [[ -z "$(ls -A "$work/slogtmp")" ]] || die "example-selftest: slog_run left its capture directory behind"
  # 5b. Expected status: nothing is printed.
  rc=0; ( export TMPDIR="$work/slogtmp" STUB_RC=1; slog_run "1" "stub run" "$work/slog-stub" ) >"$log_file" 2>&1 || rc=$?
  [[ "$rc" -eq 1 ]] || die "example-selftest: slog_run changed the exit status (got ${rc}, want 1)"
  ! grep -Fq "sandbox log tail" "$log_file" || die "example-selftest: slog_run printed a diagnostic for an expected exit status"
  # 5c. No sandbox log at all (a command that never starts one) is said so, not silently skipped.
  rc=0; ( export TMPDIR="$work/slogtmp"; slog_run "0" "no log" bash -c 'exit 4' ) >"$log_file" 2>&1 || rc=$?
  { [[ "$rc" -eq 4 ]] && grep -Fq "no sandbox log was captured" "$log_file"; } || { cat "$log_file" >&2; die "example-selftest: slog_run did not report a missing sandbox log"; }
  # 5d. The redaction rules, each on one line, plus the two things that must survive: a 64-hex package id and ordinary text.
  p="$(printf '%s\n' \
    'Authorization: Bearer abc.def.ghi-123' \
    'jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcDEF123_-x' \
    'pat github_pat_11ABCDEFG0abcdefghij_klmnopqrstuvwxyz' \
    'password = "correct horse battery"' \
    'blob QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVowMTIzNDU2Nzg5YWJjZGVm' \
    '::set-output name=x::y' \
    'Request POST /v2/commands/submit-and-wait-for-transaction by http:/127.0.0.1:1: 500' \
    'package 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef is fine' | slog_redact)"
  for rc in "abc.def.ghi-123" "eyJhbGciOiJIUzI1NiJ9" "github_pat_11ABCDEFG0" "correct horse" "QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVowMTIz"; do
    ! grep -Fq -- "$rc" <<<"$p" || die "example-selftest: slog_redact left a secret-looking value: ${rc}"
  done
  grep -Fq "package 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef is fine" <<<"$p" || die "example-selftest: slog_redact mangled a 64-hex package id"
  grep -Fq "POST /v2/commands/submit-and-wait-for-transaction by" <<<"$p" || die "example-selftest: slog_redact mangled a request path"
  ! grep -q '^::' <<<"$p" || die "example-selftest: slog_redact let a line start with ::"
  # 5d-2. Redaction coverage added in post-M3 housekeeping (independent security review of PR #332/#333 redaction LOW-1 and
  # LOW-2). Every value below is synthetic. Each case names the secret-looking text that must NOT
  # survive, and the text that must survive is checked afterwards. The cases cover: case variants of
  # key names (the earlier selftest had none, so a case-sensitive key rule survived review), cookie
  # and set-cookie headers, the code/auth/sig query parameters, the private_key, *_PASS and pwd keys,
  # JSON-embedded keys, a value on the line after a bare header (multi-line), Basic auth, and tokens
  # split by "-" or "/".
  p="$(printf '%s\n' \
    'PASSWORD=CaseUpper1' \
    'Secret: CaseMixed2' \
    'API_KEY=CaseUpper3' \
    'Cookie: session=CookieVal4; theme=dark' \
    'Set-Cookie: JSESSIONID=CookieVal5; Path=/' \
    'GET /callback?code=QueryCode6&state=ok' \
    'GET /callback?auth=QueryAuth7&sig=QuerySig8' \
    'private_key=PrivKey9' \
    'DB_PASS=DbPass10' \
    'pwd=PwdVal11' \
    '{"password": "JsonPw12", "client_cookie": "JsonCk13"}' \
    'Authorization: Basic QmFzaWNVc2VyMTQ6cHc=' \
    'split tokAAAA1111bbbb-2222ccccCCCCdddd-3333eeeeEEEEffff end' \
    'slash tokAAAA1111bbbb/2222ccccCCCCdddd/3333eeeeEEEEffff end' \
    'Authorization:' \
    'MultiLineVal15' \
    'Cookie:' \
    'sid=MultiLineCookie16' \
    'ordinary line after the multi-line values' \
    'GET /v2/packages/abcdef/status and /v2/state/connected-synchronizers' | slog_redact)"
  for rc in CaseUpper1 CaseMixed2 CaseUpper3 CookieVal4 CookieVal5 QueryCode6 QueryAuth7 QuerySig8 PrivKey9 DbPass10 PwdVal11 JsonPw12 JsonCk13 QmFzaWNVc2VyMTQ6cHc MultiLineVal15 MultiLineCookie16 tokAAAA1111bbbb; do
    ! grep -Fq -- "$rc" <<<"$p" || { printf '%s\n' "$p" >&2; die "example-selftest: slog_redact left a secret-looking value (LOW-1/LOW-2 cases): $rc"; }
  done
  for rc in 'state=ok' 'ordinary line after the multi-line values' 'GET /v2/packages/abcdef/status and /v2/state/connected-synchronizers'; do
    grep -Fq -- "$rc" <<<"$p" || { printf '%s\n' "$p" >&2; die "example-selftest: slog_redact mangled ordinary text: $rc"; }
  done
  # 5d-3. Independent security review of PR #339 fixes. Every value is synthetic.
  # MEDIUM-1: lines of 20,000 and 200,000 characters (letters only, and a JSON line with base64-like
  # values) must finish well under 2 seconds, come back truncated with the marker, and never print
  # the removed tail. LOW-1: a 40+ character token that is one segment of a "/" path, and base64 that
  # starts with "/", must be redacted, while ordinary path segments stay readable. LOW-2: a bare
  # "Authorization:" ending in CR (CRLF), multi-word and Negotiate authorization values, escaped JSON,
  # and the diagnostics errorCode= and "exit code:", which must stay readable. LOW-3: a cookie whose
  # second pair ("theme=ThemeVal23") only the cookie rule redacts, and a split token with no
  # upper-case letter.
  local long20 long200 t0 t1
  export -f slog_redact; export SLOG_REDACT_PY  # timeout runs a separate process, which needs the function and its program text exported
  long20="$(printf 'a%.0s' $(seq 1 19980); printf 'TailSecret20k')"
  long200="$(printf 'b%.0s' $(seq 1 199980); printf 'TailSecret200k')"
  t0="$(date +%s%N)"
  p="$( { printf '%s\n' "$long20"; printf '%s' '{"payload":"'; printf 'QUJDREVGR0hJ%.0s' $(seq 1 1700); printf '"}\n'; printf '%s\n' "$long200"; } | timeout 20 bash -c 'slog_redact')"
  t1="$(date +%s%N)"
  (( (t1 - t0) < 2000000000 )) || die "example-selftest: slog_redact took $(( (t1 - t0) / 1000000 )) ms on 20k/200k character lines (limit 2000 ms, PR #339 MEDIUM-1)"
  log "example-selftest: slog_redact redacted 20k/200k character lines in $(( (t1 - t0) / 1000000 )) ms"
  for rc in TailSecret20k TailSecret200k aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb QUJDREVGR0hJQUJDREVGR0hJQUJDREVGR0hJQUJDREVGR0hJ; do
    ! grep -Fq -- "$rc" <<<"$p" || die "example-selftest: slog_redact left a long line unredacted (PR #339 MEDIUM-1): ${rc:0:20}"
  done
  [[ "$(grep -c ' \[TRUNCATED [0-9]* chars\]$' <<<"$p")" -eq 3 ]] || { printf '%s\n' "$p" | cut -c1-200 >&2; die "example-selftest: slog_redact did not mark all 3 long lines as truncated (PR #339 MEDIUM-1)"; }
  p="$(printf '%s\r\n' \
    'GET /v1/session/AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcd HTTP/1.1' \
    'GET /hooks/services/T0000/B0000/XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX' \
    'base64 /AbCdEfGhIjKlMnOpQrStUvWxYz0123456789+abcdEFGH== end' \
    'GET /v2/packages/abcdef/status and /v2/state/connected-synchronizers and ./some/relative/path-with-dashes' \
    'Cookie: sid=CookieSid22; theme=ThemeVal23' \
    'split abcd1234efgh-5678ijklmnop/9012qrstuvwx-3456yzabcdef end' \
    'Authorization: Negotiate YIIabcdefSpnego20' \
    'password='"'"'single quoted phrase18'"'"'' \
    'password: two words19 tail' \
    'msg="{\"password\":\"EscJson17\"}"' \
    'Basic QmFzaWNPbmx5MzM=' \
    'upper split ABCDEFGHIJKLMNOPQRST-UVWXYZABCDEFGHIJKLMNOPQ end' \
    'ordinary line with errorCode=LEDGER_API_INTERNAL_ERROR and exit code: 42' \
    'Authorization:' \
    'CrlfSecret31' | slog_redact)"
  for rc in AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcd XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX abcdEFGH ThemeVal23 abcd1234efgh 9012qrstuvwx YIIabcdefSpnego20 phrase18 words19 EscJson17 CrlfSecret31 QmFzaWNPbmx5MzM ABCDEFGHIJKLMNOPQRST-UVWXYZ; do
    ! grep -Fq -- "$rc" <<<"$p" || { printf '%s\n' "$p" >&2; die "example-selftest: slog_redact left a secret-looking value (PR #339 cases): $rc"; }
  done
  for rc in 'GET /v1/session/[REDACTED-LONG] HTTP/1.1' 'GET /v2/packages/abcdef/status and /v2/state/connected-synchronizers and ./some/relative/path-with-dashes' 'errorCode=LEDGER_API_INTERNAL_ERROR and exit code: 42'; do
    grep -Fq -- "$rc" <<<"$p" || { printf '%s\n' "$p" >&2; die "example-selftest: slog_redact mangled ordinary text (PR #339 cases): $rc"; }
  done
  # 5d-4. The independent security reviewer's PR #340 review (LOW-A to LOW-D). Every value is synthetic.
  # LOW-A: the "exit code" exemption covers a numeric-only value; anything else after it is redacted.
  # LOW-B1: a token that straddles column 4000 of a long line must not show its first characters
  # (a 44-character token starts at column 3971, and a 40-character one at column 3962, so only 39 of
  # its characters are inside the cut). LOW-B2: base64 that starts with "/" and whose segments are all
  # shorter than 40 characters. LOW-C: the key rule is linear (a line of "key" repeated used to cost
  # 0.2 s each), and no doubled bracket is printed where an earlier rule already redacted the value.
  # LOW-D: the rules the PR #340 mutation run found untested: session, credential and bare cookie
  # keys, a two-line "Authorization: Negotiate", short GitHub tokens (10 to 39 characters), the "+"
  # check and the letters-with-digits check for "/" paths (a lower-case split token, a 40-hex sha).
  local tokA tokB adv
  tokA='STRADDLEAbCdEfGhIjKlMnOpQrStUvWxYz0123456789'
  tokB='WXYZsplitTokenQrStUvWxYz0123456789abcdef'
  adv="$(printf 'key%.0s' $(seq 1 1333))"
  p="$( { printf '%3970s%s\n' '' "$tokA"; printf '%3961s%s\n' '' "$tokB"; } | slog_redact)"
  for rc in STRADDLEAb WXYZsplitT "$tokA" "${tokB:0:39}"; do
    ! grep -Fq -- "$rc" <<<"$p" || die "example-selftest: slog_redact showed the start of a token that straddles column 4000 (PR #340 LOW-B1): ${rc:0:12}"
  done
  [[ "$(grep -c ' \[TRUNCATED [0-9]* chars\]$' <<<"$p")" -eq 2 ]] || die "example-selftest: slog_redact did not mark both straddle lines as truncated (PR #340 LOW-B1)"
  t0="$(date +%s%N)"
  p="$(for ((t = 0; t < 100; t++)); do printf '%s\n' "$adv"; done | timeout 20 bash -c 'slog_redact')"
  t1="$(date +%s%N)"
  (( (t1 - t0) < 3000000000 )) || die "example-selftest: slog_redact took $(( (t1 - t0) / 1000000 )) ms on 100 lines of 3999 characters of key repeated (limit 3000 ms, PR #340 LOW-C)"
  log "example-selftest: slog_redact redacted 100 adversarial 3999-character lines in $(( (t1 - t0) / 1000000 )) ms"
  p="$(printf '%s\n' \
    'exit code: 1 password=ExitPw40' \
    'exit code=2 secret=ExitSecret41' \
    'exit code: 3 token=ExitTok42' \
    'exit code: 42' \
    'exit code=7' \
    'base64 /Ab12Cd34Ef56Gh78Ij90Kl12Mn34Op/Qr56St78Uv90Wx12Yz34Ab56Cd78 end' \
    'x-api-key=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcDEF123' \
    'session_id=SessVal34' \
    'credential=CredVal35' \
    'cookie=CookBare36' \
    'Authorization: Negotiate' \
    'YIISpnego37Line' \
    'tokens ghp_ShortTok1234 and gho_AbCdEf1234567890 and github_pat_11ABcd5678efGH' \
    'GET /objects/abcdefghijklmnopqrstuvwxyz+abcdefghijklmnopqrstuvwxyz ok' \
    'GET /api/abcd1234efgh-5678ijklmnop-9012qrstuvwx-3456yzabcdef end' \
    'GET /commit/0123456789abcdef0123456789abcdef01234567 end' \
    'path /home/runner/work/canton-dx/canton-dx/internal/lifecycle/build.go ok' | slog_redact)"
  for rc in ExitPw40 ExitSecret41 ExitTok42 'Ab12Cd34Ef56Gh78Ij90Kl12Mn34Op' eyJhbGciOiJIUzI1NiJ9 SessVal34 CredVal35 CookBare36 YIISpnego37Line ShortTok1234 AbCdEf1234567890 11ABcd5678efGH 'abcdefghijklmnopqrstuvwxyz+abcdefghijklmnopqrstuvwxyz' abcd1234efgh 0123456789abcdef0123456789abcdef01234567; do
    ! grep -Fq -- "$rc" <<<"$p" || { printf '%s\n' "$p" >&2; die "example-selftest: slog_redact left a secret-looking value (PR #340 cases): $rc"; }
  done
  for rc in 'exit code: 42' 'exit code=7' 'x-api-key=[REDACTED-JWT]' 'path /home/runner/work/canton-dx/canton-dx/internal/lifecycle/build.go ok'; do
    grep -Fq -- "$rc" <<<"$p" || { printf '%s\n' "$p" >&2; die "example-selftest: slog_redact mangled ordinary text (PR #340 cases): $rc"; }
  done
  ! grep -Fq ']]' <<<"$p" || { printf '%s\n' "$p" >&2; die "example-selftest: slog_redact printed a doubled bracket where a value was already redacted (PR #340 LOW-C)"; }
  # 5e. Through the real harness: the stub cdx of mode main-inconclusive exits 6, and the harness log shows the sandbox log.
  expect_example main-inconclusive fail "sandbox log tail (last 200 lines, redacted)"
  grep -Fq "ERROR LEDGER_API_INTERNAL_ERROR stub: a planted sandbox error" "$log_file" || { cat "$log_file" >&2; die "example-selftest: the harness did not show the sandbox log error"; }
  rm -rf "$work"
  trap - EXIT
  log "example-selftest PASS"
}
# END example-check


# BEGIN mcp-check
# =============================================================================
# M4 slice S8: the "mcp-check" step and its selftest "mcp-check-selftest".
#
# WHY THIS STEP EXISTS
#   The read-only MCP server "cdx mcp" has a process-level security suite
#   (slice S7: cmd/cdx/mcpsec_*_test.go), source guards G1 to G5
#   (internal/mcpserver/guard_*_test.go), kernel confinement tests (slice S10:
#   internal/confine) and a documentation reference test (slice S9:
#   cmd/cdx/mcpdocs_reference_test.go). "go test ./..." in the "test" step
#   already runs them, but it reports a skipped test only in verbose mode and
#   it does not say how many checks were skipped. This step runs exactly those
#   suites again, as one named CI step, and applies the M4 SKIPPED rules:
#   a check that could not run is printed as SKIPPED, counted as skipped, and
#   never reported as PASS.
#
# WHERE IT RUNS
#   It is part of "all-go" (see the dispatch table at the end of this file), so
#   it runs wherever "all-go" runs: on a developer machine that follows
#   CONTRIBUTING.md, and in the quickstart-verify workflow, which runs
#   "./ci.sh all-go" literally inside a bare ubuntu:24.04 container.
#   No workflow file changes: milestone M4 does not touch .github/.
#
# WHAT IT NEEDS
#   The Go toolchain and python3 (to read "go test -json"). It is offline:
#   every Go command runs with GOPROXY=off, GOFLAGS=-mod=readonly,
#   GOTOOLCHAIN=local, GOWORK=off and CGO_ENABLED=0, so a missing module is an
#   error and never a download. It needs no dpm, no Java, no Docker and no
#   sandbox.
#
# VARIABLE (environment, read but never required)
#   CDX_MCP_CHECK_PLANT
#       Used ONLY by mcp-check-selftest. Empty in a normal run. When it is
#       "marker", "stdout" or "write", the step builds the server "cdx"
#       from a patched copy of internal/mcpserver/tools.go (see
#       mcp_plant_setup). The patch adds a few statements at the start of
#       the cdx_get_schema handler, which the sweeps call:
#         marker  the planted server writes the marker file of the "dpm"
#                 PATH canary itself (a canary ran);
#         stdout  the planted server prints one stray line "stray" to
#                 standard output (a stray stdout byte);
#         write   the planted server creates a file in its working
#                 directory, the workspace (a planted write).
#       The suites must then fail, so the step must turn red. Any other
#       non-empty value is refused.
#
# INTERNAL SELFTEST SCOPE (not an environment variable)
#   mcp-check-selftest runs mcp-check five more times. On the hosted
#   quickstart-verify runner those repeats became slow (run 49936303497:
#   43 min for the selftest, 29 min 54 s in the namespaces case alone), and
#   the job came within 73 s of its 90 min timeout. Each selftest case only
#   needs the checks it is about, so the selftest sets the shell variable
#   mcp_selftest_scope before it calls step_mcp_check in a subshell:
#     marker     cmd/cdx: TestSecPathCanaries only
#     stdout     cmd/cdx: TestSecGoldenTranscripts only
#     write      cmd/cdx: TestSecReadOnlyTreeHash only
#     nounshare  cmd/cdx: TestSecBindMountCanaries, TestSecBindMountCanaryTwin,
#                TestSecNoSocketFDNetNamespace (the three namespace checks)
#   In a scoped run internal/mcpserver runs TestMcpfsExportsPinned and
#   internal/confine runs TestDecide, so every suite still runs at least one
#   test. The build, the classifier, the SKIPPED reporting, the verdict and
#   the exit codes are the same code as in a normal run. A scoped run can
#   never print PASS: if nothing failed and nothing was skipped, it prints
#   "mcp-check SELFTEST SCOPE ..." and exits 1.
#   The variable is not read from the environment (it is unset when ci.sh
#   starts), so "./ci.sh mcp-check" on its own always runs every suite in full.
#
# RESULT LINES (the last line of the step, written to standard error)
#   "==> mcp-check PASS (...)"     every selected test ran and passed, 0 skipped
#   "==> mcp-check SKIPPED: N ..." no test failed, but N tests were skipped;
#                                  the step exits 0, and this is NOT a PASS
#   "ci.sh: mcp-check: ..."        a failure; the step exits 1 (fail closed)
# =============================================================================

# mcp_die MESSAGE...: print a failure of mcp-check and exit 1.
mcp_die() { printf 'ci.sh: mcp-check: %s\n' "$*" >&2; exit 1; }

# mcp_classify JSON_DIR SUMMARY
#   Reads the "go test -json" output of the three suites, one file per suite in
#   JSON_DIR (cmd-cdx.json, mcpserver.json, confine.json), and the exit status
#   of each "go test" in JSON_DIR/<suite>.rc. It writes SUMMARY with:
#     line 1: "<passed> <failed> <skipped> <excluded>"
#     then one line per skipped test:  "SKIPPED<TAB><suite>.<test><TAB><reason>"
#     then one line per failed test:   "FAILED<TAB><suite>.<test>"
#   Rules:
#     - Only top-level tests are counted. A subtest name contains "/", and a
#       skipped subtest does not make its parent skip, so subtests are left out.
#     - A test that "-skip" left out is reported by "go test" with the action
#       "skip" but WITHOUT any output. Such a test was not selected, so it is
#       counted as "excluded", not as skipped.
#     - A skipped test's reason is its last output line, without the file:line
#       prefix.
#     - A suite whose "go test" exited non-zero without a failed test (a build
#       error, a panic, a timeout) counts as one failure.
#     - A suite that ran no selected test at all counts as one failure, so a
#       renamed suite cannot silently stop being checked.
mcp_classify() {
  python3 -I -B - "$1" "$2" <<'PY'
import json, os, sys
json_dir, summary = sys.argv[1], sys.argv[2]
passed = failed = skipped = excluded = 0
skip_lines, fail_lines = [], []
for suite in ("cmd-cdx", "mcpserver", "confine"):
    path = os.path.join(json_dir, suite + ".json")
    try:
        rc = int(open(os.path.join(json_dir, suite + ".rc")).read().strip())
    except Exception:
        rc = 1
    outputs = {}
    results = {}
    package_failed = False
    try:
        lines = open(path, encoding="utf-8", errors="replace").read().splitlines()
    except OSError:
        lines = []
    for line in lines:
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        test = ev.get("Test")
        action = ev.get("Action")
        if test is None:
            if action == "fail":
                package_failed = True
            continue
        if "/" in test:
            continue
        if action == "output":
            outputs.setdefault(test, []).append(ev.get("Output", ""))
        elif action in ("pass", "fail", "skip"):
            results[test] = action
    suite_failed_tests = 0
    selected = 0
    for test, action in sorted(results.items()):
        name = suite + "." + test
        if action == "pass":
            passed += 1
            selected += 1
        elif action == "fail":
            failed += 1
            selected += 1
            suite_failed_tests += 1
            fail_lines.append("FAILED\t" + name)
        elif action == "skip":
            text = [o.rstrip("\n") for o in outputs.get(test, []) if o.strip()]
            if not text:
                excluded += 1
                continue
            selected += 1
            skipped += 1
            # The reason is the test's own "SKIPPED: ..." line. The last output
            # line is go test's "--- SKIP: <test>" line, which says nothing new.
            reason = text[-1].strip()
            for t in text:
                if "SKIPPED" in t:
                    reason = t.strip()
                    break
            if ".go:" in reason:
                reason = reason.split(": ", 1)[-1]
            skip_lines.append("SKIPPED\t" + name + "\t" + reason)
    if (rc != 0 or package_failed) and suite_failed_tests == 0:
        failed += 1
        fail_lines.append("FAILED\t" + suite + " (go test exited %d without a named failing test; build error, panic or timeout)" % rc)
    if selected == 0:
        failed += 1
        fail_lines.append("FAILED\t" + suite + " (no selected test ran)")
with open(summary, "w", encoding="utf-8") as f:
    f.write("%d %d %d %d\n" % (passed, failed, skipped, excluded))
    for l in skip_lines + fail_lines:
        f.write(l + "\n")
PY
}

# mcp_plant_setup WORK PLANT
#   Prepares the selftest plant described under CDX_MCP_CHECK_PLANT.
#
#   Why not a wrapper named "go" first on PATH: "go test" puts its own
#   GOROOT/bin directory FIRST on the PATH of the programs it starts, so the
#   "go build" that the process tests use to build "cdx" would find the real
#   Go toolchain and never the wrapper.
#
#   What is done instead: a private copy of the toolchain layout, WORK/goroot,
#   whose entries are symbolic links to the real GOROOT, except bin/go, which is
#   a small wrapper script. The wrapper calls the real Go toolchain. When the
#   command is "go build ... -o PATH/cdx ." (the build of the server binary),
#   it adds "-overlay FILE", so the server is built from a patched copy of
#   internal/mcpserver/tools.go. The patch adds a few statements at the start
#   of the cdx_get_schema handler, which the sweeps call:
#     marker  reads the "dpm" file in each PATH directory; if it is a PATH
#             canary script ("#!/bin/sh" then ": > MARKER"), it writes MARKER
#             itself, without starting a program (a canary "ran");
#     stdout  prints one stray line "stray" to standard output;
#     write   creates the file planted-write-by-mcp-check-selftest in the
#             server's working directory, which is the workspace.
#   The caller then exports GOROOT=WORK/goroot, so every "go" started by the
#   tests is the wrapper.
mcp_plant_setup() {
  local work="$1" plant="$2" goroot real f patched overlay
  goroot="$(go env GOROOT)" || mcp_die "go env GOROOT failed"
  real="$goroot/bin/go"
  [[ -x "$real" ]] || mcp_die "no Go binary at $real"
  mkdir -p "$work/goroot/bin" "$work/plant" || mcp_die "mkdir for the plant failed"
  for f in "$goroot"/*; do
    [[ "$(basename "$f")" == bin ]] || ln -s "$f" "$work/goroot/"
  done
  for f in "$goroot"/bin/*; do
    [[ "$(basename "$f")" == go ]] || ln -s "$f" "$work/goroot/bin/"
  done
  patched="$work/plant/tools.go"
  overlay="$work/plant/overlay.json"
  python3 -I -B - "$ROOT/internal/mcpserver/tools.go" "$patched" "$overlay" "$plant" <<'PY' || mcp_die "could not write the planted overlay"
import json, os, sys
src_path, patched, overlay, plant = sys.argv[1:5]
src = open(src_path, encoding="utf-8").read()
anchor = "func runSchema(_ *mcpfs.Workspace, args json.RawMessage) ([]byte, *mcptools.ToolError) {\n"
if src.count(anchor) != 1 or src.count("import (\n") < 1:
    sys.exit("mcp-check plant: anchor not found exactly once in tools.go")
marker = (
    '\tfor _, dir := range filepath.SplitList(os.Getenv("PATH")) {\n'
    '\t\tb, err := os.ReadFile(filepath.Join(dir, "dpm"))\n'
    '\t\tif err == nil && strings.HasPrefix(string(b), "#!/bin/sh\\n: > ") {\n'
    '\t\t\tm := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(string(b), "\\n", 3)[1], ": > "))\n'
    '\t\t\t_ = os.WriteFile(m, nil, 0o600)\n'
    '\t\t\tbreak\n'
    '\t\t}\n'
    '\t}\n')
imports, stmt = {
    "stdout": (["fmt"], '\tfmt.Println("stray")\n'),
    "write": (["os"], '\t_ = os.WriteFile("planted-write-by-mcp-check-selftest", nil, 0o600)\n'),
    "marker": (["os", "path/filepath", "strings"], marker),
}[plant]
src = src.replace("import (\n", "import (\n" + "".join('\t"%s"\n' % i for i in imports), 1)
src = src.replace(anchor, anchor + stmt, 1)
open(patched, "w", encoding="utf-8").write(src)
json.dump({"Replace": {os.path.abspath(src_path): os.path.abspath(patched)}}, open(overlay, "w"))
PY
  {
    printf '#!/usr/bin/env bash\n'
    printf '# Written by ci.sh mcp-check-selftest: builds cdx with the planted overlay (%s).\n' "$plant"
    printf 'real=%q\noverlay=%q\n' "$real" "$overlay"
    cat <<'WRAP'
if [[ "${1:-}" == build ]]; then
  out=""
  prev=""
  for a in "$@"; do
    [[ "$prev" == "-o" ]] && out="$a"
    prev="$a"
  done
  if [[ -n "$out" && "$(basename "$out")" == cdx ]]; then
    exec "$real" build -overlay "$overlay" "${@:2}"
  fi
fi
exec "$real" "$@"
WRAP
  } >"$work/goroot/bin/go"
  chmod 755 "$work/goroot/bin/go"
}

# step_mcp_check: the step itself. See the block comment above.
step_mcp_check() {
  local work plant start passed failed skipped excluded rc suite pkg run skip
  command -v go >/dev/null 2>&1 || mcp_die "go is not on PATH"
  command -v python3 >/dev/null 2>&1 || mcp_die "python3 is not on PATH (needed to read go test -json)"
  # Internal selftest scope (see the block comment). Empty in a normal run.
  local scope="${mcp_selftest_scope:-}"
  case "$scope" in
    ""|marker|stdout|write|nounshare) ;;
    *) mcp_die "unknown internal selftest scope '$scope'" ;;
  esac
  plant="${CDX_MCP_CHECK_PLANT:-}"
  case "$plant" in
    ""|marker|stdout|write) ;;
    *) mcp_die "CDX_MCP_CHECK_PLANT must be empty, marker, stdout or write (got '$plant')" ;;
  esac
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-mcp-check-XXXXXX")" || mcp_die "mktemp failed"
  # Remove the temporary directory on every exit, including a failure.
  # shellcheck disable=SC2064
  trap "rm -rf -- $(printf '%q' "$work")" EXIT
  start=$SECONDS

  # 1. Selftest plant, if asked for.
  if [[ -n "$plant" ]]; then
    log "mcp-check: SELFTEST PLANT '$plant' is active (only mcp-check-selftest sets this)"
    mcp_plant_setup "$work" "$plant"
    export GOROOT="$work/goroot"
  fi

  # 2. Build cdx, offline.
  log "mcp-check: building cdx (offline)"
  env GOPROXY=off GOFLAGS=-mod=readonly GOTOOLCHAIN=local GOWORK=off CGO_ENABLED=0 \
    go build -trimpath -o "$work/cdx" ./cmd/cdx >"$work/build.log" 2>&1 \
    || { cat "$work/build.log" >&2; mcp_die "go build ./cmd/cdx failed"; }

  # 3. Run the three suites with "go test -json".
  #    cmd/cdx: the S7 process-level suite (TestSec*: transcripts, injection,
  #      read-only tree hash and barrier, canaries, socket descriptors, caps,
  #      environment secrets, stream discipline), the S10 process confinement
  #      tests (TestMcpProcess*) and the S9 documentation reference test
  #      (TestMcpDocs*).
  #    internal/mcpserver: guards G1 to G5 and the pinned mcpfs exports.
  #    internal/confine: the S10 kernel confinement tests, except TestKernelSoak,
  #      which is an opt-in soak (it runs only when CDX_CONFINE_SOAK_SECONDS is
  #      set) and would otherwise be skipped on every run.
  #    TestMcpProcessConfined is selected again: PR #370 (on main before this
  #      slice) made it compare the server's Seccomp_filters count with the test
  #      process's own baseline plus 1, so it passes inside a container whose
  #      runtime installed a filter of its own. cmd-cdx therefore skips nothing.
  local -a suites=(cmd-cdx mcpserver confine)
  for suite in "${suites[@]}"; do
    case "$suite" in
      cmd-cdx)    pkg=./cmd/cdx;            run='^(TestSec|TestMcpDocs|TestMcpProcess)'; skip='^$' ;;
      mcpserver)  pkg=./internal/mcpserver; run='^(TestG[1-5]|TestMcpfsExports)';      skip='^$' ;;
      confine)    pkg=./internal/confine;   run='.';                                   skip='^TestKernelSoak$' ;;
    esac
    # Selftest scope: narrow -run to the checks of this selftest case.
    if [[ -n "$scope" ]]; then
      case "$suite" in
        cmd-cdx)
          case "$scope" in
            marker)    run='^TestSecPathCanaries$' ;;
            stdout)    run='^TestSecGoldenTranscripts$' ;;
            write)     run='^TestSecReadOnlyTreeHash$' ;;
            nounshare) run='^(TestSecBindMountCanaries|TestSecBindMountCanaryTwin|TestSecNoSocketFDNetNamespace)$' ;;
          esac ;;
        mcpserver) run='^TestMcpfsExportsPinned$' ;;
        confine)   run='^TestDecide$'; skip='^$' ;;
      esac
    fi
    rc=0
    env GOPROXY=off GOFLAGS=-mod=readonly GOTOOLCHAIN=local GOWORK=off CGO_ENABLED=0 \
      go test -json -count=1 "$pkg" -run "$run" -skip "$skip" >"$work/$suite.json" 2>"$work/$suite.err" || rc=$?
    printf '%s\n' "$rc" >"$work/$suite.rc"
    # Keep the human-readable output of the suite for a failure report.
    python3 -I -B -c 'import json,sys
for l in open(sys.argv[1], encoding="utf-8", errors="replace"):
    try: e = json.loads(l)
    except ValueError: sys.stdout.write(l); continue
    if e.get("Action") == "output": sys.stdout.write(e.get("Output", ""))' "$work/$suite.json" >"$work/$suite.txt"
  done

  # 4. Classify.
  mcp_classify "$work" "$work/summary" || mcp_die "could not classify the test results"
  # IFS is newline and tab in this script, so split the counts on spaces explicitly.
  IFS=' ' read -r passed failed skipped excluded <"$work/summary"

  # 5. Report every skipped test as SKIPPED, with its reason.
  if (( skipped > 0 )); then
    awk -F'\t' '$1 == "SKIPPED" { printf "==> mcp-check: SKIPPED %s: %s\n", $2, $3 }' "$work/summary" >&2
  fi
  log "mcp-check: $passed passed, $failed failed, $skipped skipped, $excluded not selected; $(( SECONDS - start )) s"
  if [[ -n "$scope" ]]; then
    log "mcp-check: selftest scope '$scope' was active (narrowed -run; only mcp-check-selftest sets it)"
  fi

  # 6. Decide. Failures win over skips. A skip is never a pass.
  if (( failed > 0 )); then
    for suite in "${suites[@]}"; do
      if grep -Eq 'FAIL|panic:' "$work/$suite.txt" "$work/$suite.err" 2>/dev/null; then
        printf -- '--- mcp-check: output of %s ---\n' "$suite" >&2
        cat "$work/$suite.txt" "$work/$suite.err" >&2
      fi
    done
    awk -F'\t' '$1 == "FAILED" { printf "ci.sh: mcp-check: FAILED %s\n", $2 }' "$work/summary" >&2
    mcp_die "$failed failed, $skipped skipped"
  fi
  if (( skipped > 0 )); then
    log "mcp-check SKIPPED: $skipped skipped, $passed passed, 0 failed (a skip is not a pass)"
  elif [[ -n "$scope" ]]; then
    # A narrowed run proves nothing about the checks it did not run.
    log "mcp-check SELFTEST SCOPE '$scope': $passed selected passed, 0 failed, 0 skipped; a narrowed selftest run is never a PASS"
    exit 1
  else
    log "mcp-check PASS ($passed passed, 0 failed, 0 skipped)"
  fi
  rm -rf -- "$work"
  trap - EXIT
}

# step_mcp_check_selftest: proves that mcp-check can fail and that it reports
# SKIPPED, not PASS. Fast, offline, no dpm, no Java, no sandbox.
#   1. bash -n ci.sh.
#   2. Wiring: the all-go line of ci.sh runs mcp-check and mcp-check-selftest.
#      Twin: a copy of ci.sh without mcp-check in all-go must be detected.
#   3. The classifier on hand-written go test -json: passes, a skip with a
#      SKIPPED reason, a test left out by -skip, a failure, a build failure and
#      a suite with no tests.
#   4. The real step with each planted fault (marker, stdout, write): each
#      must exit non-zero and name the suite test that caught it.
#   5. The real step where namespaces are unavailable (a fake "unshare" that
#      always fails, first on PATH): the namespace checks must be printed as
#      SKIPPED, the result line must be SKIPPED and not PASS, exit 0.
#   6. An unknown plant value is refused.
# mcp_self_kill_tree PID SIGNAL: send SIGNAL to PID and all its descendants.
mcp_self_kill_tree() {
  local child
  for child in $(ps -o pid= --ppid "$1" 2>/dev/null); do
    mcp_self_kill_tree "$child" "$2"
  done
  kill -"$2" "$1" 2>/dev/null || true
}

# mcp_self_bounded SECONDS LOGFILE COMMAND...: run COMMAND in a background
# subshell with its output in LOGFILE, for at most SECONDS seconds. Returns
# the command's exit status, or 124 when the bound was exceeded (the command
# and its descendants are then killed, SIGTERM first, SIGKILL 5 s later).
# A background subshell keeps the caller's shell variables, so the inner run
# sees mcp_selftest_scope without exporting it.
mcp_self_bounded() {
  local limit="$1" logfile="$2" pid waited=0 rc=0 state
  shift 2
  ( "$@" ) >"$logfile" 2>&1 &
  pid=$!
  while kill -0 "$pid" 2>/dev/null; do
    state="$(ps -o stat= -p "$pid" 2>/dev/null || true)"
    [[ "$state" == Z* ]] && break
    if (( waited >= limit )); then
      mcp_self_kill_tree "$pid" TERM
      sleep 5
      mcp_self_kill_tree "$pid" KILL
      wait "$pid" 2>/dev/null || true
      return 124
    fi
    sleep 1
    waited=$(( waited + 1 ))
  done
  wait "$pid" || rc=$?
  return "$rc"
}

step_mcp_check_selftest() {
  local work rc out line
  # Bound for each inner mcp-check run of cases 4 to 6, in seconds.
  local case_limit=600
  mcp_self_die() { printf 'ci.sh: mcp-check-selftest: %s\n' "$*" >&2; exit 1; }
  bash -n "$ROOT/ci.sh" || mcp_self_die "bash -n ci.sh failed"

  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-mcp-selftest-XXXXXX")" || mcp_self_die "mktemp failed"
  # shellcheck disable=SC2064
  trap "rm -rf -- $(printf '%q' "$work")" EXIT

  # 2. Wiring.
  mcp_allgo_wired() {
    local l
    l="$(grep -E '^[[:space:]]*all-go\)' "$1" || true)"
    [[ "$(grep -c . <<<"$l" || true)" -eq 1 ]] || return 1
    [[ " $l " == *" step_mcp_check;"* && " $l " == *" step_mcp_check_selftest;"* ]]
  }
  mcp_allgo_wired "$ROOT/ci.sh" || mcp_self_die "the all-go line of ci.sh does not run mcp-check and mcp-check-selftest"
  sed 's/ step_mcp_check;//' "$ROOT/ci.sh" >"$work/no-mcp.sh"
  if mcp_allgo_wired "$work/no-mcp.sh"; then mcp_self_die "the wiring check accepted an all-go line without mcp-check"; fi
  log "mcp-check-selftest: all-go runs mcp-check and mcp-check-selftest (a copy without mcp-check is detected)"

  # 3. Classifier cases.
  local c="$work/classify" s
  mkdir -p "$c"
  mcp_ev() { printf '{"Action":"%s","Package":"p"%s}\n' "$1" "$2"; }
  # 3a. in each suite: one pass, one real skip, one test excluded by -skip.
  for s in cmd-cdx mcpserver confine; do
    {
      mcp_ev pass ',"Test":"TestA"'
      mcp_ev output ',"Test":"TestB","Output":"    x_test.go:1: SKIPPED: unshare -rm does not work\n"'
      mcp_ev skip ',"Test":"TestB"'
      mcp_ev skip ',"Test":"TestC"'
      mcp_ev pass ''
    } >"$c/$s.json"
    echo 0 >"$c/$s.rc"
  done
  mcp_classify "$c" "$c/sum"
  line="$(head -n1 "$c/sum")"
  [[ "$line" == "3 0 3 3" ]] || { cat "$c/sum" >&2; mcp_self_die "classifier case pass/skip/excluded: got '$line', want '3 0 3 3'"; }
  grep -Fq $'SKIPPED\tcmd-cdx.TestB\tSKIPPED: unshare -rm does not work' "$c/sum" || { cat "$c/sum" >&2; mcp_self_die "classifier lost the skip reason"; }
  # 3b. a failing test.
  mcp_ev fail ',"Test":"TestA"' >"$c/cmd-cdx.json"; echo 1 >"$c/cmd-cdx.rc"
  mcp_classify "$c" "$c/sum"
  # cmd-cdx now has one failing test and nothing else: passed 2, failed 1, skipped 2, excluded 2.
  [[ "$(head -n1 "$c/sum")" == "2 1 2 2" ]] || { cat "$c/sum" >&2; mcp_self_die "classifier did not count a failing test"; }
  # 3c. a build failure: non-zero exit, no test result.
  : >"$c/cmd-cdx.json"; echo 1 >"$c/cmd-cdx.rc"
  mcp_classify "$c" "$c/sum"
  # cmd-cdx counts twice: once for the unnamed failure, once for "no selected test ran".
  [[ "$(head -n1 "$c/sum")" == "2 2 2 2" ]] || { cat "$c/sum" >&2; mcp_self_die "classifier did not count a build failure"; }
  # 3d. a suite with no selected test.
  mcp_ev pass '' >"$c/cmd-cdx.json"; echo 0 >"$c/cmd-cdx.rc"
  mcp_classify "$c" "$c/sum"
  grep -Fq "no selected test ran" "$c/sum" || { cat "$c/sum" >&2; mcp_self_die "classifier accepted a suite with no selected test"; }
  log "mcp-check-selftest: classifier cases passed (skip, excluded, failure, build failure, empty suite)"

  # 4. Planted faults through the real step.
  mcp_expect_red() {
    local plant="$1" want="$2"
    rc=0
    log "mcp-check-selftest: $(date -u +%Y-%m-%dT%H:%M:%SZ) case 4: start planted $plant (bound ${case_limit} s)"
    mcp_selftest_scope="$plant"
    mcp_self_bounded "$case_limit" "$work/$plant.log" mcp_inner_plant "$plant" || rc=$?
    mcp_selftest_scope=""
    if [[ "$rc" -eq 124 ]]; then tail -n 40 "$work/$plant.log" >&2; mcp_self_die "case 4 planted $plant: inner mcp-check did not finish within ${case_limit} s"; fi
    [[ "$rc" -ne 0 ]] || { cat "$work/$plant.log" >&2; mcp_self_die "planted $plant did not turn mcp-check red"; }
    grep -Fq -- "$want" "$work/$plant.log" || { cat "$work/$plant.log" >&2; mcp_self_die "planted $plant turned mcp-check red, but not through $want"; }
    if grep -Fq "mcp-check PASS" "$work/$plant.log"; then cat "$work/$plant.log" >&2; mcp_self_die "planted $plant printed PASS"; fi
    log "mcp-check-selftest: planted $plant turned mcp-check red (exit $rc, caught by $want)"
  }
  # The inner runs call step_mcp_check directly (in a subshell), not a new
  # ./ci.sh process, so the scope reaches it as a shell variable only.
  mcp_inner_plant() { CDX_MCP_CHECK_PLANT="$1" step_mcp_check; }
  mcp_inner_nounshare() { PATH="$work/no-unshare:$PATH" step_mcp_check; }
  mcp_inner_bogus() { CDX_MCP_CHECK_PLANT=bogus step_mcp_check; }

  mcp_expect_red marker "FAILED cmd-cdx.TestSecPathCanaries"
  mcp_expect_red stdout "FAILED cmd-cdx.TestSecGoldenTranscripts"
  mcp_expect_red write "FAILED cmd-cdx.TestSecReadOnlyTreeHash"

  # 5. Namespaces unavailable.
  mkdir -p "$work/no-unshare"
  printf '#!/bin/sh\necho "unshare: fake: namespaces disabled by mcp-check-selftest" >&2\nexit 1\n' >"$work/no-unshare/unshare"
  chmod 755 "$work/no-unshare/unshare"
  rc=0
  log "mcp-check-selftest: $(date -u +%Y-%m-%dT%H:%M:%SZ) case 5: start namespaces unavailable (bound ${case_limit} s)"
  mcp_selftest_scope=nounshare
  mcp_self_bounded "$case_limit" "$work/skip.log" mcp_inner_nounshare || rc=$?
  mcp_selftest_scope=""
  if [[ "$rc" -eq 124 ]]; then tail -n 40 "$work/skip.log" >&2; mcp_self_die "case 5 namespaces unavailable: inner mcp-check did not finish within ${case_limit} s"; fi
  out="$(cat "$work/skip.log")"
  [[ "$rc" -eq 0 ]] || { printf '%s\n' "$out" >&2; mcp_self_die "mcp-check failed (exit $rc) where namespaces are unavailable; it should report SKIPPED"; }
  grep -Fq "mcp-check: SKIPPED cmd-cdx.TestSecBindMountCanaries" <<<"$out" || { printf '%s\n' "$out" >&2; mcp_self_die "the bind-mount namespace check was not printed as SKIPPED"; }
  grep -Eq '^==> mcp-check SKIPPED: [1-9][0-9]* skipped' <<<"$out" || { printf '%s\n' "$out" >&2; mcp_self_die "the result line is not SKIPPED where namespaces are unavailable"; }
  if grep -Fq "mcp-check PASS" <<<"$out"; then printf '%s\n' "$out" >&2; mcp_self_die "mcp-check printed PASS where namespaces are unavailable"; fi
  log "mcp-check-selftest: with namespaces unavailable the step prints SKIPPED, not PASS (exit 0)"

  # 6. Unknown plant value.
  rc=0
  log "mcp-check-selftest: $(date -u +%Y-%m-%dT%H:%M:%SZ) case 6: start unknown plant value (bound ${case_limit} s)"
  mcp_self_bounded "$case_limit" "$work/bogus.log" mcp_inner_bogus || rc=$?
  if [[ "$rc" -eq 124 ]]; then tail -n 40 "$work/bogus.log" >&2; mcp_self_die "case 6 unknown plant value: inner mcp-check did not finish within ${case_limit} s"; fi
  [[ "$rc" -ne 0 ]] || mcp_self_die "an unknown CDX_MCP_CHECK_PLANT value was accepted"

  rm -rf -- "$work"
  trap - EXIT
  log "mcp-check-selftest PASS"
}
# END mcp-check

# step_kill_guard_selftest: no sandbox, no SDK (Refs: CI-RUNNER-KILLS). Checks the reap_run
# start-up fix and the guarded group-kill helper kill_group:
#   - reap_run never signals a sampled process group, even when the pgid it reads is ci.sh's own
#     process group (the race case): it logs REAP_RACE and signals only the child pid;
#   - kill_group refuses an empty, non-numeric, 0, 1, own-process-group or unregistered pgid at
#     every group-signal site (sandbox_stop, s4_stop_one, reap_run's helper), and still signals a
#     valid, verified setsid leader that this ci.sh started.
#
# Safety: every call runs in a subshell where "kill" is a stub that only records its arguments,
# and the ci.sh functions run in a nested "bash ci.sh kill-guard-probe" process that inherits the
# stub through an exported function. No real signal is sent to any process group by this
# selftest, whatever the guard does. The selftest's own children are stopped by pid.
kill_guard_rec_tokens() { awk '{ for (i = 1; i <= NF; i++) print $i }' "$1"; }

kill_guard_twins_check() {
  # $1 = recorded stub calls, $2 = label, $3 = own pgid, $4 = valid pgid, $5 = unregistered pgid
  local rec="$1" label="$2" own="$3" valid="$4" unreg="$5" bad toks t
  toks="$(kill_guard_rec_tokens "$rec")"
  for bad in '-' '-0' '-1' "-${own}" "-${unreg}"; do
    if grep -qxF -- "$bad" <<<"$toks"; then
      die "kill-guard-selftest: ${label}: stubbed kill received a group signal for ${bad}: $(tr '\n' '|' < "$rec")"
    fi
  done
  if grep -qE -- '(^| )-0+( |$)|(^| )-0*1( |$)' "$rec"; then
    die "kill-guard-selftest: ${label}: stubbed kill received a group signal for 0 or 1: $(tr '\n' '|' < "$rec")"
  fi
  # Every recorded group signal ("-N") must be for the valid group.
  while IFS= read -r t; do
    [[ "$t" =~ ^-[0-9]+$ && "$t" != -"$valid" ]] && die "kill-guard-selftest: ${label}: unexpected group signal ${t}: $(tr '\n' '|' < "$rec")"
  done <<<"$toks"
  # sandbox_stop and s4_stop_one verified signal the group ("-${valid}"); s4_stop_one unverified
  # signals the pid only ("${valid}", never a group). Either proves the valid id still gets through.
  if [[ "$label" == s4_stop_one_unverified ]]; then
    grep -qxF -- "${valid}" <<<"$toks" \
      || die "kill-guard-selftest: ${label}: the valid pid ${valid} was not signalled: $(tr '\n' '|' < "$rec")"
  else
    grep -qxF -- "-${valid}" <<<"$toks" \
      || die "kill-guard-selftest: ${label}: the valid process group ${valid} was not signalled: $(tr '\n' '|' < "$rec")"
  fi
  return 0
}

step_kill_guard_selftest() {
  local work own valid unreg rc n site
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-kill-guard-XXXXXX")" || die "kill-guard-selftest: mktemp failed"
  own="$(ps -o pgid= -p "$$" 2>/dev/null | tr -d '[:space:]')"
  [[ "$own" =~ ^[0-9]+$ ]] || die "kill-guard-selftest: cannot read own process group"

  # 1. The refusal rule itself.
  local g
  for g in '' 0 1 00 01 abc -1 '1 2' "$own" 4242; do
    ( kill_group_refusal "$g" >/dev/null ) || die "kill-guard-selftest: pgid '${g}' must be refused"
  done

  # A valid group: a child of this selftest in its own session (setsid), stopped by pid at the end.
  # An unregistered group: another setsid child that is never registered as a leader.
  setsid sleep 60 </dev/null >/dev/null 2>&1 &
  valid=$!
  setsid sleep 60 </dev/null >/dev/null 2>&1 &
  unreg=$!
  sleep 0.3
  spawned_leader_register "$valid" || die "kill-guard-selftest: could not register the valid leader"
  ( kill_group_refusal "$valid" >/dev/null ) && die "kill-guard-selftest: a registered leader must be accepted"
  ( kill_group_refusal "$unreg" >/dev/null ) || die "kill-guard-selftest: an unregistered group must be refused"

  # 2. sandbox_stop and s4_stop_one, with kill stubbed.
  for site in sandbox_stop s4_stop_one_verified s4_stop_one_unverified; do
    : >"${work}/${site}.rec"
    rc=0
    KILL_GUARD_REC="${work}/${site}.rec" bash -c '
      kill() { printf "%s\n" "$*" >> "$KILL_GUARD_REC"; return 0; }
      export -f kill
      export KILL_GUARD_REC
      export KILL_GUARD_SITE="$2" KILL_GUARD_OWN="$3" KILL_GUARD_VALID="$4" KILL_GUARD_UNREG="$5"
      exec bash "$1" kill-guard-probe
    ' _ "$ROOT/ci.sh" "$site" "$own" "$valid" "$unreg" >"${work}/${site}.out" 2>"${work}/${site}.err" || rc=$?
    kill_guard_twins_check "${work}/${site}.rec" "$site" "$own" "$valid" "$unreg"
    n="$(grep -c 'REFUSED to signal process group\|refusing to kill' "${work}/${site}.err" || true)"
    [[ "$n" -ge 4 ]] || { cat "${work}/${site}.err" >&2; die "kill-guard-selftest: ${site}: expected refusal lines (got ${n})"; }
  done

  # 3. reap_run race case: ps reports this probe's own process group for the background pid, which
  #    is what reap_run reads when the child has not become its own leader yet. Old reap_run then
  #    ran "kill -- -<own pgid>".
  : >"${work}/reap.rec"
  KILL_GUARD_REC="${work}/reap.rec" bash -c '
    kill() { local a; for a in "$@"; do if [[ "$a" == -0 ]]; then command kill "$@"; return $?; fi; done; printf "%s\n" "$*" >> "$KILL_GUARD_REC"; return 0; }
    export -f kill
    export KILL_GUARD_REC
    export KILL_GUARD_SITE=reap_run KILL_GUARD_OWN="$2" KILL_GUARD_VALID="$3" KILL_GUARD_UNREG="$4"
    exec bash "$1" kill-guard-probe
  ' _ "$ROOT/ci.sh" "$own" "$valid" "$unreg" >"${work}/reap.out" 2>"${work}/reap.err" || true
  kill_guard_twins_check "${work}/reap.rec" reap_run "$own" "$valid" "$unreg"
  grep -qF -- "REAP_RACE pid=" "${work}/reap.err" \
    || { cat "${work}/reap.err" >&2; die "kill-guard-selftest: reap_run: the race case did not log REAP_RACE"; }
  if grep -qE -- "(^| )-${own}( |$)" "${work}/reap.rec"; then
    die "kill-guard-selftest: reap_run: the race case signalled ci.sh's own process group"
  fi
  # The planted child must have been stopped by pid (pid-only TERM), not left running.
  grep -qxF -- "-TERM" "${work}/reap.rec" \
    || { cat "${work}/reap.rec" >&2; die "kill-guard-selftest: reap_run: the race case did not stop the child by pid"; }

  kill "$valid" 2>/dev/null || true
  kill "$unreg" 2>/dev/null || true
  wait "$valid" 2>/dev/null || true
  wait "$unreg" 2>/dev/null || true
  rm -rf -- "$work"
  log "kill-guard-selftest PASS: reap_run race (own pgid sampled) not signalled as a group; empty, 0, 1, own pgid, non-numeric and unregistered groups refused; valid verified group still signalled"
}

# kill-guard-probe: internal, used by kill-guard-selftest only. Runs one site with the planted
# ids. Expects "kill" to be the recording stub.
kill_guard_probe() {
  local site="${KILL_GUARD_SITE:-}" own="${KILL_GUARD_OWN:-}" valid="${KILL_GUARD_VALID:-}" unreg="${KILL_GUARD_UNREG:-}" g
  SANDBOX_STOP_TIMEOUT=0
  # Register the valid leader in this nested ci.sh, as a real start would.
  spawned_leader_register "$valid" || true
  case "$site" in
    sandbox_stop)
      for g in '' 0 1 "$own" abc "$unreg" "$valid"; do
        SANDBOX_PGID="$g"; SANDBOX_LOG=""
        sandbox_stop
      done ;;
    s4_stop_one_verified|s4_stop_one_unverified)
      local v=1; [[ "$site" == s4_stop_one_unverified ]] && v=0
      S4_UNVERIFIED_GRACE=0; S4_WAIT_BOUND=0
      for g in '' 0 1 "$own" abc "$unreg" "$valid"; do
        s4_stop_one "$g" "" "probe" "$v" || true
      done ;;
    reap_run)
      # Plant the pgid reap_run reads in the race: ps reports this probe's own process group for
      # the background pid. Only that one query is answered; every other ps call is the real ps.
      ps() {
        # ci.sh sets IFS to newline and tab, so compare the arguments one by one, not "$*".
        if [[ $# -eq 4 && "$1" == -o && "$2" == 'pgid=' && "$3" == -p && -n "${probe_bg:-}" && "$4" == "$probe_bg" ]]; then
          printf '%s\n' "$own"; return 0
        fi
        command ps "$@"
      }
      eval "$(declare -f reap_run | sed 's/pid=\$!/pid=\$!; probe_bg=\$pid/')"
      # die exits, so run it in a subshell; the kill stub records to a file, which survives.
      ( reap_run probe-planted-own-pgid sleep 5 ) || true
      # The same planted ids as the other sites, through kill_group, which is the only way a
      # process group is signalled.
      for g in '' 0 1 abc "$unreg" "$valid"; do
        kill_group TERM "$g" "reap-check: probe"
      done ;;
  esac
}

# step_quickstart_signal_selftest: SIGTERM/SIGINT injection into tooling/quickstart-run.sh at
# each phase (Refs: CI-RUNNER-KILLS; independent security review outage-logging assessment item 3.5).
#
# Safety: this sends real signals, so it runs ONLY on a GitHub-hosted runner
# (GITHUB_ACTIONS=true and RUNNER_ENVIRONMENT=github-hosted); anywhere else, including a
# shared machine, it prints SKIPPED and returns 0 without starting or signalling anything.
# It signals only the pid of the quickstart-run.sh child it started itself, after checking
# that the pid is numeric, > 1, and still a direct child of this shell. It never signals a
# process group, and never -1, 0 or 1.
#
# Each run is a dry run (QS_SIGNAL_TEST_DRY=1): the doc blocks and ci.sh are not executed and
# failing checks do not stop the script, so every phase is reached in seconds. The script
# waits at the chosen phase (QS_SIGNAL_TEST_HOLD), the selftest sends the signal to the
# script's pid, and the run must end with exit 143 (TERM) or 130 (INT) and a verdict line
# other than PASS. A dry run without a signal must not print PASS either.
step_quickstart_signal_selftest() {
  if [[ "${GITHUB_ACTIONS:-}" != "true" || "${RUNNER_ENVIRONMENT:-}" != "github-hosted" ]]; then
    log "quickstart-signal-selftest SKIPPED: it sends real signals, so it runs only on a GitHub-hosted runner (GITHUB_ACTIONS=${GITHUB_ACTIONS:-unset}, RUNNER_ENVIRONMENT=${RUNNER_ENVIRONMENT:-unset})"
    return 0
  fi
  local work phases phase sig want child i rc out verdict bad=0
  local -a phase_list=()
  work="$(mktemp -d)"
  phases="before-step-1 step-1 step-2 step-3 step-4 step-5 step-6 step-7 step-8 corpus matrix all-go after-all-pass cleanup"
  # This script sets IFS to newline and tab (see the top), so `for phase in $phases` would
  # run once with the whole string. Split on spaces explicitly; the global IFS is unchanged.
  IFS=' ' read -r -a phase_list <<< "$phases"
  qs_inject_one() {  # PHASE SIGNAL(TERM|INT|none)
    local phase="$1" sig="$2" want child i rc out
    out="${work}/${phase}-${sig}.log"
    # Start the child so that SIGINT can reach it. A background job (&) of a non-interactive
    # shell starts with SIGINT ignored, and bash cannot trap a signal that was ignored when
    # it started, so the INT cases would exit 0. python3 resets SIGINT to its default and
    # then execs bash, which can then trap INT. It replaces itself (exec), so $child is the
    # script's own pid, and it stays a direct child of this shell. The no-signal case uses a
    # short hold (5 s) instead of the default 600 s.
    local hold_secs=600
    [[ "$sig" == "none" ]] && hold_secs=5
    QS_SIGNAL_TEST_DRY=1 QS_SIGNAL_TEST_HOLD="$phase" QS_SIGNAL_TEST_HOLD_SECS="$hold_secs" \
      python3 -c 'import os, signal, sys; signal.signal(signal.SIGINT, signal.SIG_DFL); os.execvp("bash", ["bash"] + sys.argv[1:])' \
      "${ROOT}/tooling/quickstart-run.sh" >"$out" 2>&1 &
    child=$!
    for ((i = 0; i < 600; i++)); do
      grep -qF -- "QUICKSTART-PHASE ${phase}" "$out" && break
      kill -0 "$child" 2>/dev/null || break
      sleep 0.1
    done
    if ! grep -qF -- "QUICKSTART-PHASE ${phase}" "$out"; then
      tail -n 20 "$out" >&2
      die "quickstart-signal-selftest: ${phase}/${sig}: the script did not reach the phase"
    fi
    if [[ "$sig" != "none" ]]; then
      [[ "$child" =~ ^[0-9]+$ && "$child" -gt 1 ]] \
        || die "quickstart-signal-selftest: refusing to signal pid '$child'"
      [[ "$(ps -o ppid= -p "$child" 2>/dev/null | tr -d '[:space:]')" == "$BASHPID" ]] \
        || die "quickstart-signal-selftest: pid $child is not our child; not signalling"
      kill "-${sig}" -- "$child"   # the script's own pid only, never a group
    fi
    rc=0; wait "$child" || rc=$?
    verdict="$(grep -F 'QUICKSTART-VERIFY RESULT:' "$out" | tail -n 1 || true)"
    if [[ "$sig" == "none" ]]; then want=1; elif [[ "$sig" == "INT" ]]; then want=130; else want=143; fi
    if grep -qF 'QUICKSTART-VERIFY RESULT: PASS' "$out"; then
      bad=1; log "quickstart-signal-selftest FAIL: ${phase}/${sig}: printed PASS: ${verdict}"
    elif [[ "$sig" != "none" && "$rc" -ne "$want" ]]; then
      bad=1; log "quickstart-signal-selftest FAIL: ${phase}/${sig}: exit ${rc}, expected ${want}: ${verdict}"
    elif [[ "$sig" != "none" && "${verdict}" != *"KILLED/${sig}"* ]]; then
      bad=1; log "quickstart-signal-selftest FAIL: ${phase}/${sig}: verdict '${verdict}'"
    elif [[ "$sig" == "none" && "$rc" -eq 0 ]]; then
      bad=1; log "quickstart-signal-selftest FAIL: ${phase}/none: dry run exited 0"
    else
      log "quickstart-signal-selftest ok: ${phase}/${sig}: exit ${rc}: ${verdict#QUICKSTART-VERIFY }"
    fi
  }
  local ph
  for ph in "${phase_list[@]}"; do qs_inject_one "$ph" TERM; done
  qs_inject_one step-4 INT
  qs_inject_one cleanup INT
  qs_inject_one cleanup none

  # mcp-check skip rules (Refs: CI-RUNNER-KILLS). Two dry runs with no hold and no signal; a
  # fixture file stands in for the output of ./ci.sh all-go (QS_SIGNAL_TEST_MCP_FIXTURE):
  #   1. the 5 skips on the GitHub-hosted not-applicable list: RESULT: PASS ... N/A: <names>, exit 0
  #   2. the same 5 plus one unlisted skip: RESULT: INCOMPLETE, exit 1
  qs_mcp_case() {  # LABEL FIXTURE EXPECT(na|incomplete)
    local label="$1" fixture="$2" expect="$3" rc=0 out verdict
    out="${work}/mcp-${label}.log"
    QS_SIGNAL_TEST_DRY=1 QS_SIGNAL_TEST_HOLD=mcp-fixture QS_SIGNAL_TEST_MCP_FIXTURE="$fixture" \
      bash "${ROOT}/tooling/quickstart-run.sh" >"$out" 2>&1 || rc=$?
    verdict="$(grep -F 'QUICKSTART-VERIFY RESULT:' "$out" | tail -n 1 || true)"
    if [[ "$expect" == "na" ]]; then
      if [[ "$rc" -eq 0 && "$verdict" == *'RESULT: PASS'*' N/A: '* ]]; then
        log "quickstart-signal-selftest ok: mcp-${label}: exit ${rc}: ${verdict#QUICKSTART-VERIFY }"
      else
        bad=1; log "quickstart-signal-selftest FAIL: mcp-${label}: exit ${rc}, expected 0 and PASS with N/A: ${verdict}"
      fi
    else
      if [[ "$rc" -eq 1 && "$verdict" == *'RESULT: INCOMPLETE'* ]] && ! grep -qF 'QUICKSTART-VERIFY RESULT: PASS' "$out"; then
        log "quickstart-signal-selftest ok: mcp-${label}: exit ${rc}: ${verdict#QUICKSTART-VERIFY }"
      else
        bad=1; log "quickstart-signal-selftest FAIL: mcp-${label}: exit ${rc}, expected 1 and INCOMPLETE: ${verdict}"
      fi
    fi
  }
  {
    printf '%s\n' '==> mcp-check: SKIPPED cmd-cdx.TestSecBarrierSelfProofTwins: SKIPPED: this process can write into a read-only directory (for example uid 0), so the barrier cannot be proved'
    printf '%s\n' '==> mcp-check: SKIPPED cmd-cdx.TestSecBindMountCanaries: SKIPPED: unshare -rm does not work: unshare: unshare failed: Operation not permitted'
    printf '%s\n' '==> mcp-check: SKIPPED cmd-cdx.TestSecBindMountCanaryTwin: SKIPPED: unshare -rm does not work: unshare: unshare failed: Operation not permitted'
    printf '%s\n' '==> mcp-check: SKIPPED cmd-cdx.TestSecNoSocketFDNetNamespace: SKIPPED: unshare -rn does not work: unshare: unshare failed: Operation not permitted'
    printf '%s\n' '==> mcp-check: SKIPPED cmd-cdx.TestSecReadOnlyBarrier: SKIPPED: the read-only barrier could not be proved (a planted write into the read-only directory succeeded, for example as uid 0)'
  } > "${work}/mcp-five.txt"
  printf '%s\n' '==> mcp-check SKIPPED: 5 skipped, 88 passed, 0 failed (a skip is not a pass)' >> "${work}/mcp-five.txt"
  cat "${work}/mcp-five.txt" > "${work}/mcp-six.txt"
  printf '%s\n' '==> mcp-check: SKIPPED cmd-cdx.TestSomethingElse: SKIPPED: planted unlisted skip' >> "${work}/mcp-six.txt"
  printf '%s\n' '==> mcp-check SKIPPED: 6 skipped, 87 passed, 0 failed (a skip is not a pass)' >> "${work}/mcp-six.txt"
  qs_mcp_case five-listed "${work}/mcp-five.txt" na
  qs_mcp_case extra-unlisted "${work}/mcp-six.txt" incomplete
  # Refs: Fix5-qsv-orphans (independent security review post-land #401 MEDIUM-1). No hold sleep of the injection
  # runs may survive. Before the fix, each of the 16 signalled runs left its "sleep 600" behind
  # as an orphan of pid 1, and those sleeps kept the ci-all-go log pipes open, so the
  # quickstart-verify leak check failed with 18 survivors.
  # A hold sleep is a process named "sleep" whose environment holds QS_SIGNAL_TEST_HOLD (set only
  # by this selftest, for its own injection runs) and names one of the held phases. Only
  # processes of this user are readable. The check only reads /proc.
  qs_hold_sleeps_left() {  # prints "pid ppid" of each live hold sleep
    local d pid comm env kv held
    for d in /proc/[0-9]*; do
      pid="${d#/proc/}"
      comm="$(cat "$d/comm" 2>/dev/null)" || continue
      [[ "$comm" == "sleep" ]] || continue
      # Only this user's processes have a readable environ; for others the open fails, so the
      # whole group sends its stderr to /dev/null (a redirection error is printed by the shell).
      env="$( { tr '\0' '\n' < "$d/environ"; } 2>/dev/null)" || continue
      held=""
      while IFS= read -r kv; do
        [[ "$kv" == QS_SIGNAL_TEST_HOLD=* ]] && held="${kv#QS_SIGNAL_TEST_HOLD=}"
      done <<< "$env"
      [[ -n "$held" && " $phases " == *" $held "* ]] || continue
      printf '%s %s\n' "$pid" "$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d '[:space:]')"
    done
    return 0
  }
  # Planted twin: prove the check can see a hold sleep. Start one "sleep 600" with the marker
  # in its environment, require the check to list exactly that pid, then stop and reap only
  # that pid (numeric, > 1, our own direct child, named sleep).
  local twin_pid twin_seen=""
  QS_SIGNAL_TEST_HOLD=step-1 sleep 600 </dev/null >/dev/null 2>&1 &
  twin_pid=$!
  twin_seen="$(qs_hold_sleeps_left | awk -v p="$twin_pid" '$1 == p {print $1}')"
  if [[ "$twin_pid" =~ ^[0-9]+$ && "$twin_pid" -gt 1 && "$(ps -o ppid= -p "$twin_pid" 2>/dev/null | tr -d '[:space:]')" == "$BASHPID" && "$(cat "/proc/$twin_pid/comm" 2>/dev/null)" == "sleep" ]]; then
    kill -TERM -- "$twin_pid" 2>/dev/null || true
  fi
  wait "$twin_pid" 2>/dev/null || true
  if [[ "$twin_seen" == "$twin_pid" ]]; then
    log "quickstart-signal-selftest ok: hold-sleep check sees a planted hold sleep (pid ${twin_pid})"
  else
    bad=1; log "quickstart-signal-selftest FAIL: hold-sleep check did not see the planted hold sleep (pid ${twin_pid}, saw '${twin_seen}')"
  fi
  local left
  left="$(qs_hold_sleeps_left)"
  if [[ -z "$left" ]]; then
    log "quickstart-signal-selftest ok: no hold sleep survived the injection runs"
  else
    bad=1; log "quickstart-signal-selftest FAIL: hold sleep(s) survived the injection runs (pid ppid): ${left//$'\n'/; }"
  fi
  rm -rf -- "$work"
  (( bad == 0 )) || die "quickstart-signal-selftest: FAILED"
  log "quickstart-signal-selftest PASS: SIGTERM at each of the 14 phases and SIGINT at step-4 and cleanup: no PASS, exit 143/130; mcp-check: the 5 hosted not-applicable skips give PASS with N/A, an extra unlisted skip gives INCOMPLETE exit 1; no hold sleep survived (Refs: Fix5-qsv-orphans)"
}

release_dry_run_static_check() {
  local script="${1:-${ROOT}/tooling/release-dry-run.sh}"
  [[ -f "$script" && -r "$script" ]] || die "release-dry-run static check: missing script ${script}"

  bash -n "$script" || die "release-dry-run static check: bash -n failed on ${script}"
  if command -v shellcheck >/dev/null 2>&1; then
    shellcheck -S warning "$script" || die "release-dry-run static check: shellcheck failed on ${script}"
  fi

  # M5-X10: reject network, tag, release, or upload commands on non-comment lines.
  local hits=""
  hits="$(awk '!/^[[:space:]]*#/ && !/^[[:space:]]*$/ { printf "%d:%s\n", NR, $0 }' "$script" \
    | grep -E '(^|[^[:alnum:]_-])(curl|wget|nc|netcat|ncat|socat|ssh|scp|sftp|rsync|ftp|telnet)([^[:alnum:]_-]|$)|(^|[^[:alnum:]_-])gh[[:space:]]+(release|api|pr|repo|workflow|auth)([^[:alnum:]_-]|$)|(^|[^[:alnum:]_-])git[[:space:]]+(tag|push|fetch|pull|clone|remote)([^[:alnum:]_-]|$)|(^|[^[:alnum:]_-])docker[[:space:]]+(push|login|pull)([^[:alnum:]_-]|$)|(^|[^[:alnum:]_-])dpm[[:space:]]+(publish|install|login)([^[:alnum:]_-]|$)|(^|[^[:alnum:]_-])go[[:space:]]+(get|install)([^[:alnum:]_-]|$)|https?://' \
    || true)"
  if [[ -n "$hits" ]]; then
    printf '%s\n' "$hits" >&2
    die "release-dry-run static check: forbidden network/tag/upload command found in ${script}"
  fi

  release_dry_run_sbom_flags_check "$script"
}

# M6-S7 SBOM flags guard (ADR 0012 B2). Checks the cyclonedx-gomod invocation in
# the release dry-run script on non-comment lines:
#   - exactly one '"$SBOM_TOOL" bin ...' invocation exists;
#   - it carries every required flag: -json, -noserial, -notimestamp,
#     -short-purls and -output-version 1.6;
#   - it never carries -licenses, -assert-licenses (network: go mod download)
#     or -std (adds a std component that is not a go version -m dep line), and
#     no other non-comment line of the script mentions those flags either.
release_dry_run_sbom_flags_check() {
  local script="${1:-${ROOT}/tooling/release-dry-run.sh}"
  [[ -f "$script" && -r "$script" ]] || die "release-dry-run SBOM flags check: missing script ${script}"
  local code
  code="$(awk '!/^[[:space:]]*#/ && !/^[[:space:]]*$/ { print }' "$script")"

  local forbidden
  forbidden="$(printf '%s\n' "$code" | grep -E -- '(^|[[:space:]="])--?(assert-licenses|licenses|std)([[:space:]="\]|$)' || true)"
  if [[ -n "$forbidden" ]]; then
    printf '%s\n' "$forbidden" >&2
    die "release-dry-run SBOM flags check: forbidden cyclonedx-gomod flag (-licenses, -assert-licenses or -std) in ${script}"
  fi

  # Join continuation lines so the invocation can be inspected as one line.
  local joined invocations count
  joined="$(printf '%s\n' "$code" | awk '{ line = line $0; if (line ~ /\\$/) { sub(/\\$/, "", line); next } print line; line = "" } END { if (line != "") print line }')"
  invocations="$(printf '%s\n' "$joined" | grep -E '"\$SBOM_TOOL"[[:space:]]+bin([[:space:]]|$)' || true)"
  count="$(printf '%s' "$invocations" | grep -c . || true)"
  [[ "$count" == "1" ]] || die "release-dry-run SBOM flags check: expected exactly one cyclonedx-gomod invocation, found ${count} in ${script}"
  local flag
  for flag in -json -noserial -notimestamp -short-purls; do
    printf '%s\n' "$invocations" | grep -Eq -- "(^|[[:space:]])${flag}([[:space:]]|$)" || die "release-dry-run SBOM flags check: cyclonedx-gomod invocation lacks ${flag} in ${script}"
  done
  printf '%s\n' "$invocations" | grep -Eq -- '(^|[[:space:]])-output-version[[:space:]]+1\.6([[:space:]]|$)' || die "release-dry-run SBOM flags check: cyclonedx-gomod invocation lacks -output-version 1.6 in ${script}"
  printf '%s\n' "$invocations" | grep -Eq -- '(^|[[:space:]])-version[[:space:]]+"\$version"([[:space:]]|$)' || die "release-dry-run SBOM flags check: cyclonedx-gomod invocation lacks -version "\$version" in ${script}"
}

# M6-S7: verify one downloaded or cached file against an expected sha256.
# Returns non-zero (and prints the mismatch) on any difference; callers fail closed.
cyclonedx_gomod_check_sha256() {
  local file="$1" want="$2" label="$3"
  [[ "$want" =~ ^[0-9a-f]{64}$ ]] || die "cyclonedx-gomod: bad pinned sha256 for ${label}"
  [[ -f "$file" && ! -L "$file" ]] || { log "cyclonedx-gomod: ${label} missing or not a regular file: ${file}"; return 1; }
  printf '%s  %s\n' "$want" "$file" | sha256sum -c - >&2
}

# M6-S7: install the pinned cyclonedx-gomod v1.12.0 linux/amd64 release binary
# into $TOOLS_DIR/cyclonedx-gomod and export its absolute path as
# CDX_CYCLONEDX_GOMOD for tooling/release-dry-run.sh. Called by the
# release-dry-run steps BEFORE the offline dry-run starts, never inside it.
#   1. download the tarball with fetch_verified (sha256 checked before extraction);
#      a cached tarball is re-hashed and reused only if it still matches;
#   2. extract only the "cyclonedx-gomod" member;
#   3. check the extracted binary sha256 (fail closed, remove it on mismatch).
# Never uses go install, go run, @latest, a package manager or a container image.
CYCLONEDX_GOMOD_BIN=""
install_cyclonedx_gomod() {
  local v url tgz_sha bin_sha tgz bin tmp arch key
  v="$(pin CYCLONEDX_GOMOD_VERSION)"
  # The SBOM tool runs on the build host, so use the pinned build for this host architecture.
  arch="$(host_linux_arch)"; key="CYCLONEDX_GOMOD_LINUX_${arch^^}"
  url="$(pin "${key}_URL")"
  tgz_sha="$(pin "${key}_TARBALL_SHA256")"
  bin_sha="$(pin "${key}_BIN_SHA256")"
  [[ "$url" == "https://github.com/CycloneDX/cyclonedx-gomod/releases/download/v${v}/cyclonedx-gomod_${v}_linux_${arch}.tar.gz" ]] || die "cyclonedx-gomod: unexpected download URL for v${v}"
  tgz="$TOOLS_DIR/cyclonedx-gomod_${v}_linux_${arch}.tar.gz"
  bin="$TOOLS_DIR/cyclonedx-gomod"

  if [[ -e "$tgz" ]] && cyclonedx_gomod_check_sha256 "$tgz" "$tgz_sha" "cached tarball"; then
    log "cyclonedx-gomod: reusing cached tarball ${tgz}"
  else
    rm -f -- "$tgz"
    fetch_verified "$url" "$tgz" "$tgz_sha" || { rm -f -- "$tgz"; die "cyclonedx-gomod: tarball download failed its sha256 check"; }
  fi
  # Re-check the tarball right before extraction.
  cyclonedx_gomod_check_sha256 "$tgz" "$tgz_sha" "tarball" || { rm -f -- "$tgz"; die "cyclonedx-gomod: tarball sha256 mismatch before extraction"; }

  tmp="$(mktemp -d "$TOOLS_DIR/cyclonedx-gomod-extract.XXXXXX")"
  tar -xzf "$tgz" -C "$tmp" cyclonedx-gomod || { rm -rf -- "$tmp"; die "cyclonedx-gomod: extraction failed"; }
  if ! cyclonedx_gomod_check_sha256 "$tmp/cyclonedx-gomod" "$bin_sha" "extracted binary"; then
    rm -rf -- "$tmp"
    die "cyclonedx-gomod: extracted binary sha256 mismatch"
  fi
  install -m 0755 "$tmp/cyclonedx-gomod" "$bin"
  rm -rf -- "$tmp"
  cyclonedx_gomod_check_sha256 "$bin" "$bin_sha" "installed binary" || { rm -f -- "$bin"; die "cyclonedx-gomod: installed binary sha256 mismatch"; }
  CYCLONEDX_GOMOD_BIN="$(cd "$(dirname "$bin")" && pwd -P)/$(basename "$bin")"
  export CDX_CYCLONEDX_GOMOD="$CYCLONEDX_GOMOD_BIN"
  log "cyclonedx-gomod: ${v} verified (tarball ${tgz_sha}, binary ${bin_sha})"
}

step_release_dry_run() {
  local script="${ROOT}/tooling/release-dry-run.sh"
  [[ -x "$script" ]] || die "release-dry-run: ${script} is not executable"
  log "release-dry-run: static check on tooling/release-dry-run.sh"
  release_dry_run_static_check "$script"
  install_cyclonedx_gomod
  log "release-dry-run: running offline reproducible release dry-run"
  "$script" "$@"
}

step_release_dry_run_selftest() {
  local script="${ROOT}/tooling/release-dry-run.sh"
  local ver="0.0.0-dryrun"
  local work
  work="$(mktemp -d "${TMPDIR:-/tmp}/cdx-release-dry-run-selftest.XXXXXX")"

  local bad=0
  local good="${work}/good"
  local out_log="${work}/twin.log"

  # M6-S7: the baseline goes through step_release_dry_run, which installs and
  # verifies the pinned cyclonedx-gomod before the offline dry-run. Direct
  # script calls below (--verify-dir, --compare-dirs) inherit CDX_CYCLONEDX_GOMOD.
  log "release-dry-run-selftest: running baseline release-dry-run into ${good}"
  if ! step_release_dry_run --version "$ver" --out-dir "$good"; then
    rm -rf -- "$work"
    die "release-dry-run-selftest: baseline release-dry-run failed"
  fi

  # Positive control: --verify-dir must accept the unmodified baseline output.
  if ! "$script" --verify-dir "$good" --version "$ver" >"$out_log" 2>&1; then
    cat "$out_log" >&2
    rm -rf -- "$work"
    die "release-dry-run-selftest: positive control --verify-dir failed"
  fi

  # Helper: assert a command exits non-zero and prints an expected reason substring.
  _rdr_expect_fail() {
    local label="$1"
    local expect_substr="$2"
    shift 2
    local rc=0
    "$@" >"$out_log" 2>&1 || rc=$?
    if (( rc == 0 )); then
      log "release-dry-run-selftest FAIL (${label}): unexpectedly exited 0"
      bad=1
    elif ! grep -qF "$expect_substr" "$out_log"; then
      log "release-dry-run-selftest FAIL (${label}): exited ${rc} without expected message '${expect_substr}'"
      cat "$out_log" >&2
      bad=1
    else
      log "release-dry-run-selftest ok (${label}): rejected with expected error"
    fi
  }

  # Helper: deterministically repack a staging directory into a tar.gz with optional mtime.
  _rdr_repack() {
    local stage_root="$1"
    local top_dir="$2"
    local dest_tar="$3"
    local mtime="${4:-UTC 1970-01-01 00:00:00}"
    tar \
      --sort=name \
      --mtime="$mtime" \
      --owner=0 \
      --group=0 \
      --numeric-owner \
      --format=gnu \
      -cf - -C "$stage_root" "$top_dir" \
      | gzip -n -9 > "$dest_tar"
  }

  # Helper: regenerate SHA256SUMS over the archives and companion SBOMs of a twin.
  _rdr_sums() {
    local dir="$1" v="$2"
    (cd "$dir" && sha256sum "cdx_${v}_darwin_arm64.tar.gz" "cdx_${v}_linux_amd64.tar.gz" "cdx_${v}_linux_arm64.tar.gz" \
      "cdx_${v}_darwin_arm64.cdx.json" "cdx_${v}_linux_amd64.cdx.json" "cdx_${v}_linux_arm64.cdx.json" > SHA256SUMS)
  }

  # Helper: rewrite one SBOM JSON file with python3 and refresh SHA256SUMS, so a
  # planted SBOM fault reaches the SBOM check instead of the checksum check.
  _rdr_edit_sbom() {
    local file="$1" mode="$2"
    python3 -I -B - "$file" "$mode" <<'PY'
import json
import sys

path, mode = sys.argv[1], sys.argv[2]
with open(path, "r", encoding="utf-8") as fh:
    bom = json.load(fh)
if mode == "extra":
    bom.setdefault("components", []).append({"type": "library", "name": "example.invalid/planted-extra", "version": "v0.0.1"})
elif mode == "missing":
    bom["components"] = bom.get("components", [])[1:]
elif mode == "timestamp":
    bom.setdefault("metadata", {})["timestamp"] = "2026-01-01T00:00:00Z"
elif mode == "serial":
    bom["serialNumber"] = "urn:uuid:00000000-0000-4000-8000-000000000000"
else:
    sys.exit("unknown mode " + mode)
with open(path, "w", encoding="utf-8") as fh:
    json.dump(bom, fh, indent=2)
    fh.write("\n")
PY
  }

  # Twin 1 (M5-X8): extra unlisted file in tarball -> allowlist must reject.
  local t1="${work}/twin-extra-file"
  local t1_stage="${work}/twin-extra-file-stage"
  mkdir -p "$t1" "$t1_stage"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t1/"
  tar -xzf "${t1}/cdx_${ver}_linux_amd64.tar.gz" -C "$t1_stage"
  printf 'planted unlisted file\n' > "${t1_stage}/cdx_${ver}_linux_amd64/EXTRA_UNLISTED.txt"
  _rdr_repack "$t1_stage" "cdx_${ver}_linux_amd64" "${t1}/cdx_${ver}_linux_amd64.tar.gz"
  _rdr_sums "$t1" "$ver"
  _rdr_expect_fail "M5-X8 extra-file" "disallowed entry outside allowlist" \
    "$script" --verify-dir "$t1" --version "$ver"

  # Twin 2 (M5-X8): version mismatch -> cdx version check must reject.
  local t2="${work}/twin-version-mismatch"
  local t2_stage="${work}/twin-version-mismatch-stage"
  local wrong_ver="9.9.9-wrong"
  mkdir -p "$t2" "$t2_stage"
  local os_arch
  for os_arch in "darwin_arm64" "linux_amd64" "linux_arm64"; do
    rm -rf -- "$t2_stage"
    mkdir -p "$t2_stage"
    tar -xzf "${good}/cdx_${ver}_${os_arch}.tar.gz" -C "$t2_stage"
    mv "${t2_stage}/cdx_${ver}_${os_arch}" "${t2_stage}/cdx_${wrong_ver}_${os_arch}"
    _rdr_repack "$t2_stage" "cdx_${wrong_ver}_${os_arch}" "${t2}/cdx_${wrong_ver}_${os_arch}.tar.gz"
  done
  # Carry the companion SBOMs under the renamed version so the twin reaches the version check.
  for os_arch in "darwin_arm64" "linux_amd64" "linux_arm64"; do
    cp "${good}/cdx_${ver}_${os_arch}.cdx.json" "${t2}/cdx_${wrong_ver}_${os_arch}.cdx.json"
  done
  _rdr_sums "$t2" "$wrong_ver"
  _rdr_expect_fail "M5-X8 version-mismatch" "cdx version mismatch" \
    "$script" --verify-dir "$t2" --version "$wrong_ver"

  # Twin 3 (M5-X8): SHA256SUMS tamper -> checksum check must reject.
  local t3="${work}/twin-sha256-tamper"
  mkdir -p "$t3"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t3/"
  awk 'NR == 1 { c = substr($0, 1, 1); r = (c == "0" ? "1" : "0"); print r substr($0, 2); next } { print }' \
    "${good}/SHA256SUMS" > "${t3}/SHA256SUMS"
  _rdr_expect_fail "M5-X8 sha256sums-tamper" "SHA256SUMS verification failed" \
    "$script" --verify-dir "$t3" --version "$ver"

  # Twin 4 (M5-X8): in-repo --out-dir must be rejected without creating the directory.
  local in_repo_dir="${ROOT}/_planted_release_dry_run_out"
  rm -rf -- "$in_repo_dir"
  _rdr_expect_fail "M5-X8 in-repo-out-dir" "output directory must be outside repository root" \
    "$script" --out-dir "$in_repo_dir" --version "$ver"
  if [[ -e "$in_repo_dir" ]]; then
    log "release-dry-run-selftest FAIL (M5-X8 in-repo-out-dir): created ${in_repo_dir}"
    rm -rf -- "$in_repo_dir"
    bad=1
  fi

  # Twin 5 (M5-X9): non-deterministic / timestamp drift between two dirs -> --compare-dirs must reject.
  local t5a="${work}/twin-drift-a"
  local t5b="${work}/twin-drift-b"
  local t5_stage="${work}/twin-drift-stage"
  mkdir -p "$t5a" "$t5b" "$t5_stage"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t5a/"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t5b/"
  tar -xzf "${t5b}/cdx_${ver}_linux_amd64.tar.gz" -C "$t5_stage"
  _rdr_repack "$t5_stage" "cdx_${ver}_linux_amd64" "${t5b}/cdx_${ver}_linux_amd64.tar.gz" "UTC 2026-01-01 00:00:00"
  _rdr_sums "$t5b" "$ver"
  _rdr_expect_fail "M5-X9 timestamp-drift" "reproducibility check failed" \
    "$script" --compare-dirs "$t5a" "$t5b" --version "$ver"

  # Twin 6 (M5-X9): missing third-party license file -> license check must reject.
  local t6="${work}/twin-missing-license"
  local t6_stage="${work}/twin-missing-license-stage"
  mkdir -p "$t6" "$t6_stage"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t6/"
  tar -xzf "${t6}/cdx_${ver}_linux_amd64.tar.gz" -C "$t6_stage"
  local lic_file
  lic_file="$(find "${t6_stage}/cdx_${ver}_linux_amd64/THIRD_PARTY_LICENSES" -type f \
    \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' \) | sort | head -n 1)"
  if [[ -z "$lic_file" ]]; then
    log "release-dry-run-selftest FAIL (M5-X9 missing-license): no license file found to remove"
    bad=1
  else
    local lic_dir
    lic_dir="$(dirname "$lic_file")"
    find "$lic_dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' \) -delete
    _rdr_repack "$t6_stage" "cdx_${ver}_linux_amd64" "${t6}/cdx_${ver}_linux_amd64.tar.gz"
    _rdr_sums "$t6" "$ver"
    _rdr_expect_fail "M5-X9 missing-license" "missing non-empty primary license" \
      "$script" --verify-dir "$t6" --version "$ver"
  fi

  # Twin 7 (M5-X10): static check must reject planted curl command.
  local t7="${work}/twin-curl.sh"
  cp "$script" "$t7"
  printf '\n_planted_network_twin() {\n  curl -fsSL https://example.invalid/cdx.tar.gz\n}\n' >> "$t7"
  _rdr_expect_fail "M5-X10 planted-curl" "forbidden network/tag/upload command" \
    bash -c 'source /dev/stdin; release_dry_run_static_check "$1"' _ "$t7" < <(declare -f die release_dry_run_static_check)

  # Twin 8 (M5-X10): static check must reject planted git tag command.
  local t8="${work}/twin-gittag.sh"
  cp "$script" "$t8"
  printf '\n_planted_tag_twin() {\n  git tag v0.0.0-planted\n}\n' >> "$t8"
  _rdr_expect_fail "M5-X10 planted-git-tag" "forbidden network/tag/upload command" \
    bash -c 'source /dev/stdin; release_dry_run_static_check "$1"' _ "$t8" < <(declare -f die release_dry_run_static_check)


  # ---- M6-S7 SBOM twins (ADR 0012 B2, M6-X6) ----

  # Twin 9 (M6-S7): planted extra component in the linux/amd64 SBOM -> parity must reject.
  local t9="${work}/twin-sbom-extra"
  mkdir -p "$t9"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t9/"
  _rdr_edit_sbom "${t9}/cdx_${ver}_linux_amd64.cdx.json" extra
  _rdr_sums "$t9" "$ver"
  _rdr_expect_fail "M6-S7 sbom-extra-component" "SBOM module parity mismatch" \
    "$script" --verify-dir "$t9" --version "$ver"

  # Twin 10 (M6-S7): planted missing component in the darwin/arm64 SBOM -> parity must reject.
  local t10="${work}/twin-sbom-missing"
  mkdir -p "$t10"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t10/"
  _rdr_edit_sbom "${t10}/cdx_${ver}_darwin_arm64.cdx.json" missing
  _rdr_sums "$t10" "$ver"
  _rdr_expect_fail "M6-S7 sbom-missing-component" "SBOM module parity mismatch" \
    "$script" --verify-dir "$t10" --version "$ver"

  # Twin 11 (M6-S7): planted metadata.timestamp -> determinism guard must reject.
  local t11="${work}/twin-sbom-timestamp"
  mkdir -p "$t11"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t11/"
  _rdr_edit_sbom "${t11}/cdx_${ver}_linux_amd64.cdx.json" timestamp
  _rdr_sums "$t11" "$ver"
  _rdr_expect_fail "M6-S7 sbom-timestamp" "metadata.timestamp is present" \
    "$script" --verify-dir "$t11" --version "$ver"

  # Twin 12 (M6-S7): planted serialNumber -> determinism guard must reject.
  local t12="${work}/twin-sbom-serial"
  mkdir -p "$t12"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t12/"
  _rdr_edit_sbom "${t12}/cdx_${ver}_linux_amd64.cdx.json" serial
  _rdr_sums "$t12" "$ver"
  _rdr_expect_fail "M6-S7 sbom-serial" "serialNumber is present" \
    "$script" --verify-dir "$t12" --version "$ver"

  # Twin 13 (M6-S7): missing companion SBOM -> verify must reject.
  local t13="${work}/twin-sbom-absent"
  mkdir -p "$t13"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t13/"
  rm -f -- "${t13}/cdx_${ver}_linux_amd64.cdx.json"
  _rdr_expect_fail "M6-S7 sbom-absent" "SHA256SUMS verification failed" \
    "$script" --verify-dir "$t13" --version "$ver"

  # Twin 14 (M6-S7): SBOM differs between two otherwise identical dirs -> compare must reject.
  local t14a="${work}/twin-sbom-drift-a"
  local t14b="${work}/twin-sbom-drift-b"
  mkdir -p "$t14a" "$t14b"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t14a/"
  cp "${good}/SHA256SUMS" "${good}"/cdx_"${ver}"_*.tar.gz "${good}"/cdx_"${ver}"_*.cdx.json "$t14b/"
  printf '\n' >> "${t14b}/cdx_${ver}_darwin_arm64.cdx.json"
  _rdr_sums "$t14b" "$ver"
  _rdr_expect_fail "M6-S7 sbom-drift" "reproducibility check failed" \
    "$script" --compare-dirs "$t14a" "$t14b" --version "$ver"

  # Twin 15 (M6-S7): tampered cyclonedx-gomod binary -> binary hash check must fail closed.
  local t15="${work}/twin-sbom-bad-tool"
  mkdir -p "$t15"
  cp "${CDX_CYCLONEDX_GOMOD}" "${t15}/cyclonedx-gomod"
  printf 'x' >> "${t15}/cyclonedx-gomod"
  _rdr_expect_fail "M6-S7 bad-binary-hash" "cyclonedx-gomod binary sha256 mismatch" \
    env CDX_CYCLONEDX_GOMOD="${t15}/cyclonedx-gomod" "$script" --verify-dir "$good" --version "$ver"

  # Twin 16 (M6-S7): tampered cached tarball in an isolated tools dir, with downloads
  # disabled (curl pointed at an unusable https proxy and no retries), must fail closed.
  local t16="${work}/twin-sbom-bad-tarball-tools"
  mkdir -p "$t16"
  cp "${TOOLS_DIR}/cyclonedx-gomod_$(pin CYCLONEDX_GOMOD_VERSION)_linux_$(host_linux_arch).tar.gz" "$t16/"
  printf 'x' >> "$t16/cyclonedx-gomod_$(pin CYCLONEDX_GOMOD_VERSION)_linux_$(host_linux_arch).tar.gz"
  _rdr_expect_fail "M6-S7 bad-tarball-hash" "cyclonedx-gomod: tarball download failed its sha256 check" \
    env TOOLS_DIR="$t16" CDX_TOOLS_DIR="$t16" https_proxy="http://127.0.0.1:9" HTTPS_PROXY="http://127.0.0.1:9" \
    bash -c 'source /dev/stdin; TOOLS_DIR="$1"; install_cyclonedx_gomod' _ "$t16" \
    < <(declare -f die log pin fetch_verified cyclonedx_gomod_check_sha256 install_cyclonedx_gomod host_linux_arch; declare -p PIN)

  # Twin 17 (M6-S7): flags guard must reject a planted -licenses flag.
  local t17="${work}/twin-sbom-licenses.sh"
  sed 's/-short-purls -output-version 1.6/-short-purls -licenses -output-version 1.6/' "$script" > "$t17"
  _rdr_expect_fail "M6-S7 flags-licenses" "forbidden cyclonedx-gomod flag" \
    bash -c 'source /dev/stdin; release_dry_run_sbom_flags_check "$1"' _ "$t17" < <(declare -f die release_dry_run_sbom_flags_check)

  # Twin 18 (M6-S7): flags guard must reject a planted -std flag.
  local t18="${work}/twin-sbom-std.sh"
  sed 's/-short-purls -output-version 1.6/-short-purls -std -output-version 1.6/' "$script" > "$t18"
  _rdr_expect_fail "M6-S7 flags-std" "forbidden cyclonedx-gomod flag" \
    bash -c 'source /dev/stdin; release_dry_run_sbom_flags_check "$1"' _ "$t18" < <(declare -f die release_dry_run_sbom_flags_check)

  # Twin 19 (M6-S7): flags guard must reject a planted -assert-licenses flag.
  local t19="${work}/twin-sbom-assert-licenses.sh"
  sed 's/-short-purls -output-version 1.6/-short-purls -assert-licenses -output-version 1.6/' "$script" > "$t19"
  _rdr_expect_fail "M6-S7 flags-assert-licenses" "forbidden cyclonedx-gomod flag" \
    bash -c 'source /dev/stdin; release_dry_run_sbom_flags_check "$1"' _ "$t19" < <(declare -f die release_dry_run_sbom_flags_check)

  # Twin 20 (M6-S7): flags guard must reject removal of -short-purls.
  local t20="${work}/twin-sbom-no-short-purls.sh"
  sed 's/-short-purls -output-version 1.6/-output-version 1.6/' "$script" > "$t20"
  _rdr_expect_fail "M6-S7 flags-no-short-purls" "lacks -short-purls" \
    bash -c 'source /dev/stdin; release_dry_run_sbom_flags_check "$1"' _ "$t20" < <(declare -f die release_dry_run_sbom_flags_check)

  # Positive control: the unmodified script passes the flags guard.
  if release_dry_run_sbom_flags_check "$script"; then
    log "release-dry-run-selftest ok (M6-S7 flags-positive-control): unmodified invocation accepted"
  else
    log "release-dry-run-selftest FAIL (M6-S7 flags-positive-control)"
    bad=1
  fi

  rm -rf -- "$work"
  (( bad == 0 )) || die "release-dry-run-selftest: FAILED"
  log "release-dry-run-selftest PASS: baseline dry-run + 20/20 planted failing twins rejected (M5-X8, M5-X9, M5-X10, M6-S7 SBOM)"
}


# ---- Live multi-participant check (Tier T3) ------------------------------
# Builds examples/multi-participant-privacy with the pinned dpm and runs the
# two-participant privacy scenario and its planted failing twin on a live
# dpm sandbox that declares a second local participant.
#   passing scenario: exit 0; every cross-participant visibility assertion
#     passes; meta.backend is "sandbox-multi-participant" and meta.tier is "T3".
#   planted twin (Carol added as a watcher): exit 1, and Carol's
#     not_visible assertion and the never-invariant both fail with
#     OBSERVED-PRESENT.
# On a failed cdx test the first error line and the full stderr are printed.

MULTI_PARTICIPANT_REL="examples/multi-participant-privacy"

# live_check_setup LABEL: require the Java hardening flag and the pinned dpm,
# export CDX_DPM, and build cdx unless CDX_BIN names a binary.
live_check_setup() {
  local label="$1"
  scaffold_assert_env
  assert_dpm_cli
  LIVE_DPM="$(dpm_bin)"
  [[ -x "$LIVE_DPM" ]] || die "${label}: the pinned dpm is not executable at ${LIVE_DPM}; run dpm-cli first (a failure, not a skip)"
  export CDX_DPM="$LIVE_DPM"
  LIVE_BIN="$(e2_cdx_bin)"
  if [[ -z "${CDX_BIN:-}" ]]; then
    command -v go >/dev/null || die "${label}: go is not on PATH, cannot build cdx"
    mkdir -p "$TOOLS_DIR/bin"
    go build -o "$LIVE_BIN" ./cmd/cdx || die "${label}: go build ./cmd/cdx failed"
  fi
  [[ -x "$LIVE_BIN" ]] || die "${label}: cdx binary is not executable (${LIVE_BIN})"
}

# live_check_fixture LABEL REL DARGLOB: copy ROOT/REL, build it, and require
# exactly one DAR matching DARGLOB.
live_check_fixture() {
  local label="$1" rel="$2" glob="$3"
  local -a dars=()
  [[ -d "$ROOT/$rel" ]] || die "${label}: fixture ${rel} is missing"
  LIVE_WORK="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cdx-${label}-XXXXXX")" || die "${label}: mktemp -d failed"
  if [[ "$label" == "init-structured-check" ]]; then
    INIT_STRUCTURED_WORK="$LIVE_WORK"
  fi
  cp -R "$ROOT/$rel" "$LIVE_WORK/proj" || die "${label}: could not copy fixture ${rel}"
  LIVE_PROJ="$LIVE_WORK/proj"
  log "${label}: dpm build ${rel}"
  (cd "$LIVE_PROJ" && "$LIVE_DPM" build) || die "${label}: dpm build failed in ${rel}"
  while IFS= read -r -d '' f; do
    dars+=("$f")
  done < <(find "$LIVE_PROJ/.daml/dist" -maxdepth 1 -type f -name "$glob" -print0 2>/dev/null || true)
  if [[ ${#dars[@]} -ne 1 ]]; then
    die "${label}: expected exactly one built DAR matching ${glob}, found ${#dars[@]}"
  fi
  log "${label}: built DAR $(basename "${dars[0]}")"
}

# live_first_error FILE: print the first line that looks like an error, else
# the first non-empty line.
live_first_error() {
  local f="$1" line=""
  [[ -s "$f" ]] || return 0
  line="$(grep -m1 -E 'Error:|error:|failed|exited before|cannot|rejected' "$f" || true)"
  if [[ -z "$line" ]]; then
    line="$(grep -m1 -v '^[[:space:]]*$' "$f" || true)"
  fi
  printf '%s' "$line"
}

# live_report_reason FILE: print the first assertion "reason" in a cdx
# report that is not STEP-NOT-RUN, as a JSON string, or nothing when the
# report is missing, unreadable or malformed.
live_report_reason() {
  local f="$1"
  [[ -s "$f" ]] || return 0
  python3 -I -B - "$f" <<'PY' || true
import json, sys
try:
    # This helper is only a diagnostic. Load the report and look for the
    # first usable reason under one handler, so that valid JSON with an
    # unexpected structure (a list, null or string at the root, a non-list
    # "assertions" value, or a non-object assertion) falls back silently
    # instead of printing a Python traceback into the CI log.
    with open(sys.argv[1], encoding="utf-8") as fh:
        doc = json.load(fh)
    if not isinstance(doc, dict):
        sys.exit(0)
    assertions = doc.get("assertions", [])
    if not isinstance(assertions, list):
        sys.exit(0)
    for a in assertions:
        reason = a.get("reason", "")
        # STEP-NOT-RUN is a consequence of an earlier failure, so keep
        # looking for a reason that explains what went wrong.
        if reason and reason != "STEP-NOT-RUN":
            print(json.dumps(reason))
            break
except Exception:
    # Print no reason; the caller then uses the captured stdout or stderr.
    sys.exit(0)
PY
}

# live_check_test LABEL OUTBASE DIR SCENARIO: run cdx test, capture stdout and
# stderr, and on a non-zero exit print the first error line. When neither
# stderr nor stdout holds a line that looks like an error, and the report
# records an assertion reason, that reason is printed instead, because cdx
# writes ledger errors (for example an HTTP 400 code) to the report and not
# to stderr. Always print the full stdout and the full stderr. Sets LIVE_RC.
live_check_test() {
  local label="$1" out="$2" dir="$3" scen="$4" first="" reason="" stdout_first=""
  LIVE_RC=0
  (cd "$dir" && slog_run "" "${label} ${scen}" "$LIVE_BIN" test --report "${out}.json" "$scen") >"${out}.out" 2>"${out}.err" || LIVE_RC=$?
  log "${label}: cdx test ${scen} exited ${LIVE_RC}"
  if [[ "$LIVE_RC" -ne 0 ]]; then
    # Prefer an error-like line on stderr, then one on stdout. stderr can
    # hold unrelated output (for example a tool's version banner), which
    # must not hide an error written to stdout. When neither stream holds
    # an error-like line, keep the first stderr line, or the first stdout
    # line when stderr is empty, as the final fallback.
    first="$(live_first_error "${out}.err")"
    if [[ -z "$first" ]] || ! grep -qE 'Error:|error:|failed|exited before|cannot|rejected' <<<"$first"; then
      stdout_first="$(live_first_error "${out}.out")"
      if [[ -z "$first" ]] || grep -qE 'Error:|error:|failed|exited before|cannot|rejected' <<<"$stdout_first"; then
        first="$stdout_first"
      fi
    fi
    if [[ -z "$first" ]] || ! grep -qE 'Error:|error:|failed|exited before|cannot|rejected' <<<"$first"; then
      reason="$(live_report_reason "${out}.json")"
      if [[ -n "$reason" ]]; then
        log "${label}: first error line (${scen}): report reason ${reason}"
        first=""
        reason="printed"
      fi
    fi
    if [[ "$reason" != "printed" ]]; then
      log "${label}: first error line (${scen}): ${first:-<no output>}"
    fi
  fi
  printf -- '----- %s: stdout of cdx test %s -----\n' "$label" "$scen" >&2
  cat "${out}.out" >&2 || true
  printf -- '----- %s: full stderr of cdx test %s -----\n' "$label" "$scen" >&2
  cat "${out}.err" >&2 || true
}

live_check_dump() {
  local label="$1" f
  shift
  for f in "$@"; do
    [[ -f "$f" ]] || continue
    printf -- '----- %s: %s -----\n' "$label" "$(basename "$f")" >&2
    cat "$f" >&2 || true
    printf '\n' >&2
  done
}

live_check_cleanup() {
  if [[ -n "${LIVE_WORK:-}" && -d "$LIVE_WORK" ]]; then rm -rf -- "$LIVE_WORK"; fi
  LIVE_WORK=""
  return 0
}

# live_assert_report LABEL REPORT WANT_JSON
live_assert_report() {
  python3 -I -B - "$@" <<'PY'
import json, sys

label, path, want_text = sys.argv[1], sys.argv[2], sys.argv[3]
want = json.loads(want_text)
try:
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
except Exception as e:
    print("%s: cannot read report %s: %s" % (label, path, e), file=sys.stderr)
    sys.exit(1)

def malformed(why):
    # A structurally malformed report fails closed with one line on
    # stderr and no Python traceback. The exit code stays 1.
    print("%s: malformed report %s: %s" % (label, path, why), file=sys.stderr)
    sys.exit(1)

# The report must be a JSON object. A cdx report always has assertions
# and steps, so both must be present and must be lists of objects, and
# meta, when present, must be an object. A missing assertions or steps
# key is a malformed report, so an empty object or a wrapped report
# cannot pass, even when the caller only asks that other assertions pass.
if not isinstance(doc, dict):
    malformed("top level is %s, want an object" % type(doc).__name__)
for key in ("assertions", "steps"):
    if key not in doc:
        malformed("missing %s" % key)
    if key in doc:
        value = doc[key]
        if not isinstance(value, list):
            malformed("%s is %s, want a list" % (key, type(value).__name__))
        for i, item in enumerate(value):
            if not isinstance(item, dict):
                malformed("%s[%d] is %s, want an object" % (key, i, type(item).__name__))
if "meta" in doc and not isinstance(doc["meta"], dict):
    malformed("meta is %s, want an object" % type(doc["meta"]).__name__)
# An assertion id or step id must be usable as a lookup key. Lists and
# objects are not, and would otherwise fail partway through the checks.
for key in ("assertions", "steps"):
    for i, item in enumerate(doc.get(key, [])):
        try:
            hash(item.get("id"))
        except TypeError:
            malformed("%s[%d] id is %s, want a string" % (key, i, type(item.get("id")).__name__))
# Entry fields must have the types a cdx report writes: string ids,
# a string outcome and, when present, a string reason for assertions,
# and a string status for steps. Otherwise an extra malformed entry
# could be ignored by the checks below.
for i, item in enumerate(doc["assertions"]):
    if not isinstance(item.get("id"), str):
        malformed("assertions[%d] id is %s, want a string" % (i, type(item.get("id")).__name__))
    # cdx writes a non-empty, non-whitespace id for every assertion.
    if not item["id"].strip():
        malformed("assertions[%d] id is empty or whitespace-only, want a non-empty string" % i)
    if not isinstance(item.get("outcome"), str):
        malformed("assertions[%d] outcome is %s, want a string" % (i, type(item.get("outcome")).__name__))
    if "reason" in item and not isinstance(item["reason"], str):
        malformed("assertions[%d] reason is %s, want a string" % (i, type(item["reason"]).__name__))
for i, item in enumerate(doc["steps"]):
    if not isinstance(item.get("id"), str):
        malformed("steps[%d] id is %s, want a string" % (i, type(item.get("id")).__name__))
    # cdx writes a non-empty, non-whitespace id for every step.
    if not item["id"].strip():
        malformed("steps[%d] id is empty or whitespace-only, want a non-empty string" % i)
    if not isinstance(item.get("status"), str):
        malformed("steps[%d] status is %s, want a string" % (i, type(item.get("status")).__name__))

try:
    bad = False
    got = {}
    for a in doc.get("assertions", []):
        got.setdefault(a.get("id"), []).append([a.get("outcome"), a.get("reason", "")])
    expected = want.get("assertions", {})
    for aid, exp in expected.items():
        if got.get(aid) != [list(exp)]:
            print("%s: assertion %s: got %r, want %r" % (label, aid, got.get(aid), [list(exp)]), file=sys.stderr)
            bad = True
        else:
            print("%s: assertion %s: %s %s (as expected)" % (label, aid, exp[0], exp[1]), file=sys.stderr)
    if want.get("other_assertions_pass"):
        for aid, values in got.items():
            if aid in expected:
                continue
            for outcome, reason in values:
                if outcome != "pass":
                    print("%s: unexpected %s: %s %s" % (label, aid, outcome, reason), file=sys.stderr)
                    bad = True
    for key, value in want.get("meta", {}).items():
        actual = doc.get("meta", {}).get(key)
        if actual != value:
            print("%s: meta.%s: got %r, want %r" % (label, key, actual, value), file=sys.stderr)
            bad = True
    steps = {}
    for s in doc.get("steps", []):
        steps.setdefault(s.get("id"), []).append(s.get("status"))
    for sid, status in want.get("steps", {}).items():
        if steps.get(sid) != [status]:
            print("%s: step %s: got status %r, want %r" % (label, sid, steps.get(sid), [status]), file=sys.stderr)
            bad = True
    sys.exit(1 if bad else 0)
except Exception as e:
    print("%s: malformed report %s: %s" % (label, path, e), file=sys.stderr)
    sys.exit(1)
PY
}

# multi_participant_cross_checks runs the three-participant contract-key,
# interface, and rollback scenarios using the DAR already built by
# step_multi_participant_check. It returns 1 if either run differs from the
# expected result. The caller owns cleanup of LIVE_WORK.
multi_participant_cross_checks() {
  local label="$1" cross_bad=0 cross_rc cross_twin_rc cross_start cross_elapsed
  cross_start="$(date +%s)"

  live_check_test "$label" "$LIVE_WORK/cross" "$LIVE_PROJ" scenarios/three-participant-cross-checks.scenario.yaml
  cross_rc="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/cross-mutant" "$LIVE_PROJ" scenarios/three-participant-cross-checks-mutant.scenario.yaml
  cross_twin_rc="$LIVE_RC"

  [[ "$cross_rc" -eq 0 ]] || { log "$label cross: passing scenario exited $cross_rc, want 0"; cross_bad=1; }
  live_assert_report "$label cross" "$LIVE_WORK/cross.json" '{
  "assertions": {
    "create-asset.fails": [
      "pass",
      ""
    ],
    "create-asset.expect.visible[Alice][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-asset.expect.visible[Bob][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-asset.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-gate.fails": [
      "pass",
      ""
    ],
    "create-coin.fails": [
      "pass",
      ""
    ],
    "create-coin.expect.visible[Alice][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "create-coin.expect.visible[Bob][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "create-coin.expect.not_visible[Carol][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "create-bob-asset.fails": [
      "pass",
      ""
    ],
    "create-bob-asset.expect.visible[Alice][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-bob-asset.expect.visible[Bob][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-bob-asset.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-bob-gate.fails": [
      "pass",
      ""
    ],
    "fetch-by-key.fails": [
      "pass",
      ""
    ],
    "fetch-by-key.expect.visible[Alice][CrossChecks:Gate]": [
      "pass",
      ""
    ],
    "fetch-by-key.expect.not_visible[Bob][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "fetch-by-key.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "exercise-by-key.fails": [
      "pass",
      ""
    ],
    "exercise-by-key.expect.visible[Alice][CrossChecks:Gate]": [
      "pass",
      ""
    ],
    "exercise-by-key.expect.visible[Alice][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "exercise-by-key.expect.not_visible[Bob][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "exercise-by-key.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "lookup-by-key-hit.fails": [
      "pass",
      ""
    ],
    "lookup-by-key-hit.expect.visible[Alice][CrossChecks:Gate]": [
      "pass",
      ""
    ],
    "lookup-by-key-hit.expect.not_visible[Bob][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "lookup-by-key-hit.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "lookup-by-key-miss.fails": [
      "pass",
      ""
    ],
    "lookup-by-key-miss.expect.visible[Alice][CrossChecks:Gate]": [
      "pass",
      ""
    ],
    "lookup-by-key-miss.expect.not_visible[Bob][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "lookup-by-key-miss.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "counterparty-fetch-by-key.fails": [
      "pass",
      ""
    ],
    "counterparty-fetch-by-key.expect.visible[Bob][CrossChecks:Gate]": [
      "pass",
      ""
    ],
    "counterparty-fetch-by-key.expect.not_visible[Alice][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "counterparty-fetch-by-key.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "interface-peek.fails": [
      "pass",
      ""
    ],
    "interface-peek.expect.visible[Alice][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "interface-peek.expect.visible[Bob][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "interface-peek.expect.not_visible[Carol][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "interface-delegate.fails": [
      "pass",
      ""
    ],
    "interface-delegate.expect.visible[Alice][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "interface-delegate.expect.visible[Bob][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "interface-delegate.expect.not_visible[Carol][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "rolled-back-fetch-by-key.fails": [
      "pass",
      ""
    ],
    "rolled-back-fetch-by-key.expect.visible[Alice][CrossChecks:Gate]": [
      "pass",
      ""
    ],
    "rolled-back-fetch-by-key.expect.not_visible[Alice][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "rolled-back-fetch-by-key.expect.not_visible[Bob][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "rolled-back-fetch-by-key.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "interface-retire.fails": [
      "pass",
      ""
    ],
    "interface-retire.expect.visible[Alice][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "interface-retire.expect.visible[Bob][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "interface-retire.expect.not_visible[Carol][CrossChecks:Coin]": [
      "pass",
      ""
    ]
  },
  "other_assertions_pass": true,
  "meta": {
    "backend": "sandbox-multi-participant",
    "tier": "T3"
  },
  "steps": {
    "create-asset": "ok",
    "create-gate": "ok",
    "create-coin": "ok",
    "create-bob-asset": "ok",
    "create-bob-gate": "ok",
    "fetch-by-key": "ok",
    "exercise-by-key": "ok",
    "lookup-by-key-hit": "ok",
    "lookup-by-key-miss": "ok",
    "counterparty-fetch-by-key": "ok",
    "interface-peek": "ok",
    "interface-delegate": "ok",
    "rolled-back-fetch-by-key": "ok",
    "interface-retire": "ok"
  }
}' || cross_bad=1

  [[ "$cross_twin_rc" -eq 1 ]] || { log "$label cross: planted failing twin exited $cross_twin_rc, want 1"; cross_bad=1; }
  live_assert_report "$label cross twin" "$LIVE_WORK/cross-mutant.json" '{
  "assertions": {
    "create-asset.fails": [
      "pass",
      ""
    ],
    "create-asset.expect.visible[Alice][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-asset.expect.visible[Bob][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-asset.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "create-gate.fails": [
      "pass",
      ""
    ],
    "create-coin.fails": [
      "pass",
      ""
    ],
    "create-coin.expect.visible[Alice][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "create-coin.expect.visible[Bob][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "create-coin.expect.not_visible[Carol][CrossChecks:Coin]": [
      "pass",
      ""
    ],
    "fetch-by-key.fails": [
      "pass",
      ""
    ],
    "fetch-by-key.expect.not_visible[Alice][CrossChecks:Asset]": [
      "fail",
      "MODEL-PROVEN-PRESENT"
    ],
    "fetch-by-key.expect.not_visible[Carol][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "exercise-by-key.fails": [
      "pass",
      ""
    ],
    "exercise-by-key.expect.not_visible[Carol][CrossChecks:Receipt]": [
      "fail",
      "OBSERVED-PRESENT"
    ],
    "interface-peek.fails": [
      "pass",
      ""
    ],
    "interface-peek.expect.not_visible[Carol][CrossChecks:Receipt]": [
      "fail",
      "OBSERVED-PRESENT"
    ],
    "rolled-back-fetch-by-key.fails": [
      "pass",
      ""
    ],
    "rolled-back-fetch-by-key.expect.not_visible[Alice][CrossChecks:Asset]": [
      "pass",
      ""
    ],
    "rolled-back-fetch-by-key.expect.not_visible[Carol][CrossChecks:Receipt]": [
      "fail",
      "OBSERVED-PRESENT"
    ]
  },
  "other_assertions_pass": true,
  "meta": {
    "backend": "sandbox-multi-participant",
    "tier": "T3"
  },
  "steps": {
    "create-asset": "ok",
    "create-gate": "ok",
    "create-coin": "ok",
    "fetch-by-key": "ok",
    "exercise-by-key": "ok",
    "interface-peek": "ok",
    "rolled-back-fetch-by-key": "ok"
  }
}' || cross_bad=1

  # The consuming interface choice must archive the Coin created earlier.
  python3 -I -B - "$label" "$LIVE_WORK/cross.json" <<'PY' || cross_bad=1
import json, sys
label, path = sys.argv[1], sys.argv[2]
try:
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
    steps = [s for s in doc["steps"] if s.get("id") == "interface-retire"]
    archived = steps[0].get("diff", {}).get("archived", []) if len(steps) == 1 else []
    templates = [a.get("template") for a in archived]
except Exception as e:
    print("%s cross: cannot read interface archive report: %s" % (label, e), file=sys.stderr)
    sys.exit(1)
if templates != ["CrossChecks:Coin"]:
    print("%s cross: interface-retire archived %r, want [CrossChecks:Coin]" % (label, templates), file=sys.stderr)
    sys.exit(1)
print("%s cross: interface-retire archived CrossChecks:Coin" % label, file=sys.stderr)
PY

  live_check_dump "$label" "$LIVE_WORK/cross.json" "$LIVE_WORK/cross-mutant.json"
  cross_elapsed=$(( $(date +%s) - cross_start ))
  if [[ "$cross_bad" -ne 0 ]]; then
    log "$label cross: unexpected live result (passing exit $cross_rc, twin exit $cross_twin_rc, $cross_elapsed s)"
    return 1
  fi
  log "$label CROSS PASS (three participants; contract keys, interfaces, and rollback exit 0; planted twin exit 1; $cross_elapsed seconds)"
  return 0
}

step_multi_participant_check() {
  local label="multi-participant-check" pass_rc mutant_rc bad=0
  live_check_setup "$label"
  live_check_fixture "$label" "$MULTI_PARTICIPANT_REL" 'multi-participant-privacy-*.dar'
  live_check_test "$label" "$LIVE_WORK/pass" "$LIVE_PROJ" scenarios/two-participant-privacy.scenario.yaml
  pass_rc="$LIVE_RC"
  live_check_test "$label" "$LIVE_WORK/mutant" "$LIVE_PROJ" scenarios/two-participant-privacy-mutant.scenario.yaml
  mutant_rc="$LIVE_RC"
  [[ "$pass_rc" -eq 0 ]] || { log "${label}: passing scenario exited ${pass_rc}, want 0"; bad=1; }
  live_assert_report "${label} pass" "$LIVE_WORK/pass.json" \
    '{"assertions": {
        "bank-only-note.expect.visible[Alice][MP:PrivateNote]": ["pass", ""],
        "bank-only-note.expect.not_visible[Bob][MP:PrivateNote]": ["pass", ""],
        "bank-only-note.expect.not_visible[Carol][MP:PrivateNote]": ["pass", ""],
        "cross-participant-deal.expect.visible[Alice][MP:PrivateNote]": ["pass", ""],
        "cross-participant-deal.expect.visible[Bob][MP:PrivateNote]": ["pass", ""],
        "cross-participant-deal.expect.not_visible[Carol][MP:PrivateNote]": ["pass", ""],
        "invariants[0].never": ["pass", ""]
      },
      "other_assertions_pass": true,
      "meta": {"backend": "sandbox-multi-participant", "tier": "T3"},
      "steps": {"bank-only-note": "ok", "cross-participant-deal": "ok"}}' || bad=1
  [[ "$mutant_rc" -eq 1 ]] || { log "${label}: planted failing twin exited ${mutant_rc}, want 1"; bad=1; }
  live_assert_report "${label} twin" "$LIVE_WORK/mutant.json" \
    '{"assertions": {
        "cross-participant-deal.expect.not_visible[Carol][MP:PrivateNote]": ["fail", "OBSERVED-PRESENT"],
        "invariants[0].never": ["fail", "OBSERVED-PRESENT"]
      },
      "meta": {"backend": "sandbox-multi-participant", "tier": "T3"}}' || bad=1
  live_check_dump "$label" "$LIVE_WORK/pass.json" "$LIVE_WORK/mutant.json"
  local cross_bad=0
  multi_participant_cross_checks "$label" || cross_bad=1
  live_check_cleanup
  [[ "$cross_bad" -eq 0 ]] || bad=1
  [[ "$bad" -eq 0 ]] || die "${label}: unexpected live result (passing exit ${pass_rc}, twin exit ${mutant_rc}); see the reports above"
  log "${label} PASS (passing scenario exit 0 on sandbox-multi-participant T3; planted twin exit 1 with Carol OBSERVED-PRESENT)"
}


[[ $# -gt 0 ]] || die "usage: ./ci.sh <step>..."
for s in "$@"; do
  case "$s" in
    go-install) step_go_install ;;
    go-assert) step_go_assert ;;
    fmt) step_fmt ;; vet) step_vet ;; test) step_test ;; build) step_build ;;
    lint) step_lint ;; vuln) step_vuln ;; depcheck) step_depcheck ;; dco) step_dco ;;
    java-assert) step_java_assert ;;
    dpm-cli) step_dpm_cli ;;
    sdk-precheck) step_sdk_precheck ;;
    sdk-install) step_sdk_install ;;
    sdk-postcheck) step_sdk_postcheck ;;
    daml-build) step_daml_build ;;
    sandbox-smoke) step_sandbox_smoke ;;
    sandbox-s4) step_sandbox_s4 ;;
    sandbox-s4-selftest) step_sandbox_s4_selftest ;;
    e5-hook) step_e5_hook ;;
    corpus-test) step_corpus_test ;;
    corpus-golden) step_corpus_golden; step_matrix_selftest; step_matrix_golden ;;
    matrix-golden) step_matrix_golden ;;
    matrix-selftest) step_matrix_selftest ;;
    orphan-check) step_orphan_check ;;
    corpus-selftest) step_corpus_selftest; step_matrix_selftest ;;
    reap-selftest) step_reap_selftest ;;
    kill-guard-selftest) step_kill_guard_selftest ;;
    kill-guard-probe) kill_guard_probe ;;
    scaffold-check) step_scaffold_check ;;
    init-structured-check) step_init_structured_check ;;
    interface-exercise-check) step_interface_exercise_check ;;
    contract-keys-check) step_contract_keys_check ;;
    rollback-check) step_rollback_check ;;
    scaffold-selftest) step_scaffold_selftest ;;
    prepare-spike) step_prepare_spike ;;
    prepare-spike-selftest) step_prepare_spike_selftest ;;
    proto-gen) step_proto_gen ;;
    proto-gen-selftest) step_proto_gen_selftest ;;
    dry-run-check) step_dry_run_check ;;
    dry-run-selftest) step_dry_run_selftest ;;
    example-check) step_example_check ;;
    example-selftest) step_example_selftest ;;
    quickstart-signal-selftest) step_quickstart_signal_selftest ;;
    scenario1-golden-twice) step_scenario1_golden_twice ;;
    scenario1-golden-twice-ready) step_scenario1_golden_twice_ready ;;
    scenario1-golden-twice-selftest) step_scenario1_golden_twice_selftest ;;
    mcp-check) step_mcp_check ;;
    mcp-check-selftest) step_mcp_check_selftest ;;
    release-dry-run) step_release_dry_run ;;
    release-dry-run-selftest) step_release_dry_run_selftest ;;
    multi-participant-check) step_multi_participant_check ;;
    all-go) step_go_assert; step_fmt; step_vet; step_test; step_build; step_scenario1_golden_twice_selftest; step_corpus_selftest; step_matrix_selftest; step_reap_selftest; step_scaffold_selftest; step_prepare_spike_selftest; step_proto_gen_selftest; step_dry_run_selftest; step_example_selftest; step_mcp_check; step_mcp_check_selftest; step_kill_guard_selftest; step_quickstart_signal_selftest; step_release_dry_run_selftest; step_lint; step_vuln ;;
    *) die "unknown step: $s" ;;
  esac
done
