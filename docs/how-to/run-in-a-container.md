# How to run `cdx` in a container

**Who this is for / You will need.** Linux x86-64 users and CI runners who want to run `cdx test`, `cdx matrix`, and `cdx dry-run` without installing the JDK, `dpm`, or a repository checkout on the host. You need a container engine such as Docker, and network access to `europe-docker.pkg.dev` for the one-time SDK setup. `cdx new`, `cdx explain`, `cdx mcp`, and `cdx version` do not need the SDK.

## Status

The `v0.2.0` `linux/amd64` container image is published at `ghcr.io/spinnaker-wind/canton-dx:v0.2.0` (index digest `sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96`, image digest `sha256:af274f5c88c53ac637de90b17e875c93c8e27aa4ac9b89025e13aa3e687b540d`). Always pull by digest. If you prefer a host binary, see [Installation](../installation.md).

## What the image contains

The image `ghcr.io/spinnaker-wind/canton-dx` contains:

- `cdx`, the same `linux/amd64` binary as the release archive;
- Eclipse Temurin JDK 21 (21.0.13.1+2);
- `dpm` 1.1.3;
- `ci.sh`, `tooling/versions.env`, and `tooling/daml-sdk.digests`, copied as-is from the same commit and used by the SDK setup.

It does **not** contain the Daml SDK 3.7.4. You install the SDK once into a named volume, directly from Digital Asset's registry, with the project's own digest checks. The image runs as the non-root user `cdx` (UID and GID 10001). It supports `linux/amd64` only. It does not update itself and does not install other SDK versions.

License files are kept in the image under `/opt/canton-dx/licenses/`, and the Temurin license texts stay under `/opt/java/temurin-21.0.13.1+2/`. The corresponding source of the Temurin binaries is named in `/opt/canton-dx/licenses/temurin/TEMURIN-SOURCE.txt`.

## Run it

```sh illustrative
# 1. Pull the v0.2.0 image by digest.
docker pull ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96

# 2. One-time: create a volume for the SDK and install the pinned SDK 3.7.4 into it.
#    canton-dx-sdk-setup runs the unchanged ./ci.sh checks in order:
#    sdk-precheck, sdk-install, sdk-precheck, sdk-postcheck.
docker volume create canton-dx-dpm
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm \
  --entrypoint /usr/local/bin/canton-dx-sdk-setup \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96

# 3. Create a project and run its scenario, with the current directory mounted at /work.
#    No user override and no HOME override: the image user 10001 and the DPM_HOME set in the image are used.
mkdir -p "$HOME/cdx-work" && cd "$HOME/cdx-work"
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96 \
  new --template multi-party demo
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96 \
  test scenarios/main.scenario.yaml
```

Step 2 needs network access to `europe-docker.pkg.dev`. Step 3 needs no network.

A convenience alias:

```sh illustrative
alias cdx='docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96'
```

Running setup again on a volume that already holds a verified SDK reports that it is already installed and verified, and exits 0. If the volume holds a partial or failed install, setup refuses and tells you to remove the volume and start again. It does not install over a partial install.

## Files written into the project

Files the container writes into the mounted project, such as `.daml/dist/` and reports, are owned by UID 10001 on Linux hosts. On Docker Desktop for macOS and Windows the file-sharing layer maps ownership to the host user. Linux users who need those files owned by themselves can change the owner afterwards, or use the optional host-user mode below.

## Optional host-user mode (advanced, Linux)

Use a host directory instead of a named volume, create it as the host user with mode 0700, and pass the same user to setup and to every later run. Never mix this mode with the default mode on the same SDK directory. The setup refuses to run if `/var/lib/cdx/.dpm` is not owned by the user running the container.

```sh illustrative
# Optional host-user mode. Same user for setup and runs; directory owned by the host user, mode 0700.
mkdir -p -m 700 "$HOME/.canton-dx-dpm"
docker run --rm --user "$(id -u):$(id -g)" -v "$HOME/.canton-dx-dpm":/var/lib/cdx/.dpm \
  --entrypoint /usr/local/bin/canton-dx-sdk-setup \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$HOME/.canton-dx-dpm":/var/lib/cdx/.dpm \
  -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96 \
  test scenarios/main.scenario.yaml
```

### Who owns what

In this mode the container runs as the host user. `/var/lib/cdx` is owned by 10001 with mode 0711, so the host user can pass through it to reach the mounted `/var/lib/cdx/.dpm` for setup, verify-only mode (`canton-dx-sdk-setup --verify-only`, which checks an installed SDK and installs nothing), and `cdx new`, but cannot list or write `/var/lib/cdx` itself. The mounted SDK directory stays owned by the host user with mode 0700.

### Why `cdx test` needs `HOME=/tmp`

The SDK is found in the mounted directory because `DPM_HOME=/var/lib/cdx/.dpm` is set in the image, so setup, verify-only mode, and `cdx new` do not need to change `HOME`. `cdx test` is different: it runs `dpm build`, and `damlc` writes its `.cache` directory under `HOME`. With the `HOME=/var/lib/cdx` set in the image, that write fails for the host user, so the host-user `cdx test` command above passes `docker -e HOME=/tmp` to set `HOME` to `/tmp`. `/tmp` is writable by the host user, and the `DPM_HOME` set in the image still points at the mounted SDK directory.

## Read-only root filesystem

The commands above use the container's normal writable root filesystem. To run with a read-only root filesystem (the `docker --read-only` option), add the temporary filesystems below. A temporary filesystem added with `docker --tmpfs` is mounted `noexec` by default, so mount `/tmp` with `exec`.

SDK setup copies the pinned `dpm` into a temporary directory under `/tmp` (for example a directory named `/tmp/cdx-tools.` followed by random characters) and runs it from there. With a read-only root, run `canton-dx-sdk-setup`, and its verify-only mode, with `docker --read-only` and `docker --tmpfs /tmp:rw,exec`:

```sh illustrative
docker volume create canton-dx-dpm
docker run --rm --read-only --tmpfs /tmp:rw,exec -v canton-dx-dpm:/var/lib/cdx/.dpm \
  --entrypoint /usr/local/bin/canton-dx-sdk-setup \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96
docker run --rm --read-only --tmpfs /tmp:rw,exec -v canton-dx-dpm:/var/lib/cdx/.dpm \
  --entrypoint /usr/local/bin/canton-dx-sdk-setup \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96 --verify-only
```

`cdx test` also needs a writable `/var/lib/cdx`, because `damlc` writes `.cache` under `HOME`, which is `/var/lib/cdx`. A bare `docker --tmpfs /var/lib/cdx` is owned by root, so UID 10001 cannot write it. Mount it owned by UID and GID 10001 with mode 0700, and mount `/tmp` with `exec`:

```sh illustrative
docker run --rm --read-only --tmpfs /tmp:rw,exec \
  --tmpfs /var/lib/cdx:rw,uid=10001,gid=10001,mode=0700 \
  -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96 \
  test scenarios/main.scenario.yaml
```

This `cdx test` recipe also works with `docker --network none`, `docker --cap-drop ALL`, and `docker --security-opt no-new-privileges`, separately and together:

```sh illustrative
docker run --rm --read-only --tmpfs /tmp:rw,exec \
  --tmpfs /var/lib/cdx:rw,uid=10001,gid=10001,mode=0700 \
  --network none --cap-drop ALL --security-opt no-new-privileges \
  -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96 \
  test scenarios/main.scenario.yaml
```

The temporary filesystem at `/var/lib/cdx` does not hide the SDK volume mounted at `/var/lib/cdx/.dpm`.

## Known container CVEs (v0.2.0)

The `linux/amd64` container image prepared for v0.2.0 was scanned on 2026-12-25 with Trivy v0.77.0. The image is built from `debian:bookworm-slim` at the pinned digest, with Debian packages from the 2026-12-24 snapshots. The scan reported 2 CRITICAL and 107 HIGH findings. Every HIGH and CRITICAL finding is covered below.

- **`cdx` binary (built with Go 1.27.5):** 0 CRITICAL, 0 HIGH, and 1 LOW finding. The LOW finding is `CVE-2026-39824` in `golang.org/x/sys` v0.41.0. It affects `golang.org/x/sys/windows` only, so it is not applicable to this Linux image. No action is needed for v0.2.0.
- **Upstream `dpm` 1.1.3 binary:** the upstream prebuilt binary, built with Go 1.26.10 and `golang.org/x/net` v0.62.0. It has 5 HIGH findings across 4 CVEs in the Go standard library and `golang.org/x/net`:
  - `CVE-2026-97044` (GO-2026-7051), reported twice: once for the Go standard library 1.26.10 and once for `golang.org/x/net` v0.62.0;
  - `CVE-2026-97048` (GO-2026-7037);
  - `CVE-2026-97049` (GO-2026-7039);
  - `CVE-2026-97053` (GO-2026-7049).

  Fixes exist in Go 1.26.12 and 1.27.5, and in `golang.org/x/net` 0.64.0, but they need a new upstream `dpm` build. `dpm` is a client: it makes outbound downloads of SDK components and does not listen for inbound connections. `dpm` is pinned to the upstream release 1.1.3. These findings are accepted for v0.2.0, and upstream `dpm` updates will be tracked after v0.2.0.
- **Debian 12.15 (`bookworm-slim`) OS packages:** 2 findings rated CRITICAL by NVD and 102 HIGH findings.
  - `CVE-2023-45853` in `zlib1g` (`1:1.2.13.dfsg-1+deb12u1`) is **not applicable**. It is a MiniZip issue, and the Debian tracker marks it `ignored` for bookworm because MiniZip is not built from the `zlib` source in bookworm. It is not an accepted exposure. It is still counted in the scan total of 2 CRITICAL.
  - `CVE-2025-7458` in `libsqlite3-0` (`3.40.1-2+deb12u2`) has no Debian 12 fix. The Debian tracker lists the bookworm status as `no-dsa` (minor issue). Neither `cdx` nor `dpm` links `libsqlite3-0`; both are built with CGO disabled. This finding is accepted for v0.2.0.
  - 102 HIGH findings across base and dependency packages have no Debian 12 fix available at the pinned snapshot. They are accepted for v0.2.0 under the hardened runtime posture: the image runs as the non-root user 10001, setuid and setgid binaries are removed, the image runs no inbound network service, and it supports `docker --cap-drop ALL`, `docker --security-opt no-new-privileges`, and a read-only root filesystem with the temporary-filesystem recipe above.

The upstream `dpm` findings, `CVE-2025-7458`, and the 102 Debian HIGH findings are documented and accepted for v0.2.0. `CVE-2023-45853` is documented as not applicable. These findings will be re-evaluated when upstream releases a newer `dpm`, when Debian publishes a fix, or if the base image changes.

## CI

Use a dedicated named volume, or a dedicated host directory created for this purpose, filled by `canton-dx-sdk-setup`. Do not bind-mount a host SDK directory that a host install may have filled: its provenance is unknown. If a CI system must reuse a host directory, run the verify-only mode first. It runs `sdk-precheck` and `sdk-postcheck` and installs nothing.

```yaml
- run: |
    docker volume create canton-dx-dpm
    docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm \
      --entrypoint /usr/local/bin/canton-dx-sdk-setup \
      ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96
    docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work \
      ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96 test scenarios/main.scenario.yaml

# Only if a host SDK directory must be reused (bind mount): verify it before first use.
- run: |
    docker run --rm -v "$PWD/.ci-dpm-home":/var/lib/cdx/.dpm \
      --entrypoint /usr/local/bin/canton-dx-sdk-setup \
      ghcr.io/spinnaker-wind/canton-dx@sha256:0062cbe37114611d96b9a42483a2661427d7a66224a0ffff1ceedcbcf8573b96 --verify-only
```

## Platforms

| Platform | Support |
|---|---|
| Linux x86-64 | Supported. |
| macOS Apple Silicon | Can run the `linux/amd64` image under a container tool that emulates x86-64. Not tested or claimed. |
| Windows | WSL 2 with a Linux x86-64 distribution and a container engine. Native Windows containers are not supported. |
| Linux arm64 | No image. |

See also [Distribution and the module path](../distribution.md).
