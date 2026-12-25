# How to run `cdx` in a container

**Who this is for / You will need.** Linux x86-64 users, and CI runners, who want to run `cdx test`, `cdx matrix` and `cdx dry-run` without installing the JDK, `dpm` or a repository checkout on the host. You need a container engine such as Docker, and network access to `europe-docker.pkg.dev` for the one-time SDK setup. `cdx new`, `cdx explain`, `cdx mcp` and `cdx version` do not need the SDK.

## Status

No container image is published yet. This page describes the linux/amd64 image prepared for v0.2.0. Until a digest is printed in the v0.2.0 release notes, use the release binary as described in [Installation](../installation.md). The commands below use the placeholder `sha256:<digest-from-v0.2.0-release-notes>`; replace it with that digest. Always pull by digest.

## What the image contains

The image `ghcr.io/spinnaker-wind/canton-dx` contains:

- `cdx`, the same linux/amd64 binary as the release archive;
- Eclipse Temurin JDK 21 (21.0.13.1+2);
- `dpm` 1.1.3;
- the unchanged `ci.sh`, `tooling/versions.env` and `tooling/daml-sdk.digests` of the same commit, used by the SDK setup.

It does **not** contain the Daml SDK 3.7.4. You install the SDK once into a named volume, directly from Digital Asset's registry, with the project's own digest checks. The image runs as the non-root user `cdx` (UID and GID 10001). It supports linux/amd64 only. It does not update itself and does not install other SDK versions.

Licence files are kept in the image under `/opt/canton-dx/licenses/`, and the Temurin licence texts stay under `/opt/java/temurin-21.0.13.1+2/`. The corresponding source of the Temurin binaries is named in `/opt/canton-dx/licenses/temurin/TEMURIN-SOURCE.txt`.

## Run it

```sh illustrative
# 1. Pull the image by the digest printed in the v0.2.0 release notes.
docker pull ghcr.io/spinnaker-wind/canton-dx@sha256:<digest-from-v0.2.0-release-notes>

# 2. One-time: create a volume for the SDK and install the pinned SDK 3.7.4 into it.
#    canton-dx-sdk-setup runs the unchanged ./ci.sh checks in order:
#    sdk-precheck, sdk-install, sdk-precheck, sdk-postcheck.
docker volume create canton-dx-dpm
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm \
  --entrypoint /usr/local/bin/canton-dx-sdk-setup \
  ghcr.io/spinnaker-wind/canton-dx@sha256:<digest-from-v0.2.0-release-notes>

# 3. Create a project and run its scenario, with the current directory mounted at /work.
#    No user override and no HOME override: the image user 10001 and the baked DPM_HOME are used.
mkdir -p "$HOME/cdx-work" && cd "$HOME/cdx-work"
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work \
  ghcr.io/spinnaker-wind/canton-dx@sha256:<digest-from-v0.2.0-release-notes> \
  new --template multi-party demo
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:<digest-from-v0.2.0-release-notes> \
  test scenarios/main.scenario.yaml
```

Step 2 needs network access to `europe-docker.pkg.dev`. Step 3 needs no network.

A convenience alias:

```sh illustrative
alias cdx='docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work ghcr.io/spinnaker-wind/canton-dx@sha256:<digest>'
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
  ghcr.io/spinnaker-wind/canton-dx@sha256:<digest-from-v0.2.0-release-notes>
docker run --rm --user "$(id -u):$(id -g)" -v "$HOME/.canton-dx-dpm":/var/lib/cdx/.dpm \
  -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:<digest-from-v0.2.0-release-notes> \
  test scenarios/main.scenario.yaml
```

In this mode the container runs as the host user. `/var/lib/cdx` is owned by 10001 with mode 0711, so the host user can pass through it to reach the mounted `/var/lib/cdx/.dpm`, but cannot list or read `/var/lib/cdx` itself. The mounted SDK directory stays owned by the host user with mode 0700. The SDK is found in the mounted directory because `DPM_HOME=/var/lib/cdx/.dpm` is baked into the image, so this mode does not need to change `HOME`.

## CI

Use a dedicated named volume, or a dedicated host directory created for this purpose, filled by `canton-dx-sdk-setup`. Do not bind-mount a host SDK directory that a host install may have filled: its provenance is unknown. If a CI system must reuse a host directory, run the verify-only mode first. It runs `sdk-precheck` and `sdk-postcheck` and installs nothing.

```yaml
- run: |
    docker volume create canton-dx-dpm
    docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm \
      --entrypoint /usr/local/bin/canton-dx-sdk-setup \
      ghcr.io/spinnaker-wind/canton-dx@sha256:<digest>
    docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work \
      ghcr.io/spinnaker-wind/canton-dx@sha256:<digest> test scenarios/main.scenario.yaml

# Only if a host SDK directory must be reused (bind mount): verify it before first use.
- run: |
    docker run --rm -v "$PWD/.ci-dpm-home":/var/lib/cdx/.dpm \
      --entrypoint /usr/local/bin/canton-dx-sdk-setup \
      ghcr.io/spinnaker-wind/canton-dx@sha256:<digest> --verify-only
```

## Platforms

| Platform | Support |
|---|---|
| Linux x86-64 | Supported. |
| macOS Apple Silicon | Can run the linux/amd64 image under a container tool that emulates x86-64. Not tested or claimed. |
| Windows | WSL 2 with a Linux x86-64 distribution and a container engine. Native Windows containers are not supported. |
| Linux arm64 | No image. |

See also [Distribution and the module path](../distribution.md).
