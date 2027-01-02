# How to run `cdx` in a container

**Who this is for / You will need.** Linux x86-64 users and CI runners who want to run `cdx test`, `cdx matrix`, and `cdx dry-run` without installing the JDK, `dpm`, or a repository checkout on the host. You need a container engine such as Docker, and network access to `europe-docker.pkg.dev` for the one-time SDK setup. `cdx new`, `cdx explain`, `cdx mcp`, and `cdx version` do not need the SDK.

## Status

The `v0.4.0` `linux/amd64` container image is published at `ghcr.io/spinnaker-wind/canton-dx:v0.4.0`. The `v0.4.0` index digest is `sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424` and the `linux/amd64` image digest is `sha256:33753c6318a7951ef1ac7b84cd94b46c845e58a542b99c3e85c7ca15cf52986f`; see the [v0.4.0 release notes](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.4.0). Always pull by digest. The `v0.4.0` image digest differs from the `v0.3.0` image digest (index digest `sha256:971972a44f7c6a33d5cddd0de7a3fd5dac70f75ffa007088a34ddc5afa6f6c96`, image digest `sha256:afe0289c692ddd8119066d3d66ed31d54ef284f0532a5ca7020dbec0575ed2f2`) because the Dockerfile and build process changed after `v0.3.0`. Reproducibility of the `linux/arm64` container image remains on the roadmap and is not checked. If you prefer a host binary, see [Installation](../installation.md).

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
# 1. Pull the v0.4.0 image (pin by the index digest from the v0.4.0 release notes in CI).
docker pull ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424

# 2. One-time: create a volume for the SDK and install the pinned SDK 3.7.4 into it.
#    canton-dx-sdk-setup runs the unchanged ./ci.sh checks in order:
#    sdk-precheck, sdk-install, sdk-precheck, sdk-postcheck.
docker volume create canton-dx-dpm
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm \
  --entrypoint /usr/local/bin/canton-dx-sdk-setup \
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424

# 3. Create a project and run its scenario, with the current directory mounted at /work.
#    No user override and no HOME override: the image user 10001 and the DPM_HOME set in the image are used.
mkdir -p "$HOME/cdx-work" && cd "$HOME/cdx-work"
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work \
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424 \
  new --template multi-party demo
docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424 \
  test scenarios/main.scenario.yaml
```

Step 2 needs network access to `europe-docker.pkg.dev`. Step 3 needs no network.

A convenience alias:

```sh illustrative
alias cdx='docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424'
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
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$HOME/.canton-dx-dpm":/var/lib/cdx/.dpm \
  -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424 \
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
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424
docker run --rm --read-only --tmpfs /tmp:rw,exec -v canton-dx-dpm:/var/lib/cdx/.dpm \
  --entrypoint /usr/local/bin/canton-dx-sdk-setup \
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424 --verify-only
```

`cdx test` also needs a writable `/var/lib/cdx`, because `damlc` writes `.cache` under `HOME`, which is `/var/lib/cdx`. A bare `docker --tmpfs /var/lib/cdx` is owned by root, so UID 10001 cannot write it. Mount it owned by UID and GID 10001 with mode 0700, and mount `/tmp` with `exec`:

```sh illustrative
docker run --rm --read-only --tmpfs /tmp:rw,exec \
  --tmpfs /var/lib/cdx:rw,uid=10001,gid=10001,mode=0700 \
  -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424 \
  test scenarios/main.scenario.yaml
```

This `cdx test` recipe also works with `docker --network none`, `docker --cap-drop ALL`, and `docker --security-opt no-new-privileges`, separately and together:

```sh illustrative
docker run --rm --read-only --tmpfs /tmp:rw,exec \
  --tmpfs /var/lib/cdx:rw,uid=10001,gid=10001,mode=0700 \
  --network none --cap-drop ALL --security-opt no-new-privileges \
  -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work/demo \
  ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424 \
  test scenarios/main.scenario.yaml
```

The temporary filesystem at `/var/lib/cdx` does not hide the SDK volume mounted at `/var/lib/cdx/.dpm`.

## Container vulnerability scan in CI

The [.github/workflows/container-scan.yml](../../.github/workflows/container-scan.yml)
workflow builds the `linux/amd64` image from the checked-out commit with the
release tooling and scans it with Trivy v0.77.0. It runs on pull requests to
`main`, on pushes to `main`, and when a maintainer starts it manually from the
repository's **Actions** tab by choosing **container-scan** and then **Run
workflow**. It publishes no image and uses no repository secrets.

The workflow downloads the official Trivy release archive and checks its
SHA-256 before using it. Trivy then downloads the current vulnerability
database and, for Java components, the Java vulnerability database. The
workflow records which database versions it used. The databases are refreshed
for each run so that newly published vulnerabilities are detected.

The check fails when:

- the `cdx` binary (`/usr/local/bin/cdx`), including the Go standard library
  and Go modules compiled into it, has a HIGH or CRITICAL finding;
- the Go modules declared in `go.mod` have a HIGH or CRITICAL finding; or
- a HIGH or CRITICAL finding is in an image component that the workflow does
  not recognize.

These findings fail the check whether or not a fixed version exists. Findings
in Debian packages, the bundled upstream `dpm`, and the bundled Eclipse
Temurin JDK are disclosed in the workflow summary and do not fail the check.
Debian findings are disclosed only when Trivy reports Class `os-pkgs` and Type `debian`
for the OS result of the scanned image archive, Debian 12.15, and the individual
finding's layer is either the pinned Debian base layer or the following layer that
installs Debian packages. A Debian finding elsewhere in the image, or one without
layer information, is unrecognized and fails the check if it is HIGH or CRITICAL.
Only results that Trivy identifies as Java archives (`Type: jar`) within the
bundled JDK directory are treated as JDK findings. A HIGH or CRITICAL finding
of any other or missing type in that directory, such as one in a Go binary,
fails the check as an unrecognized component.
MEDIUM, LOW, and UNKNOWN findings are counted and disclosed. The workflow also
fails if it cannot download or verify the scanner, fetch the database, or find
the expected image components in the scan report.

The workflow keeps its own copies of the pins in
[tooling/container-base.env](../../tooling/container-base.env). When you change
a base image digest or an apt pin (the Debian snapshot timestamps or the package
versions) in that file, update the workflow's copies in the same pull request:
the pairing between the base image digests and the base layer DiffID, and the
expected history of the package-install layer. If the copies do not match, the
scan fails by design.

To review a run, open it from the **Actions** tab. The scan job's summary lists
counts by origin and severity and lists every HIGH and CRITICAL finding. The
`canton-dx-scan-evidence-<run id>` artifact, kept for 7 days, contains the full
JSON reports (`trivy.json` and `trivy-gomod.json`), `summary.json`, database
metadata, and `SHA256SUMS`. These results describe that run only; a later scan
can report different findings when the vulnerability database changes. This
workflow scans candidates and does not itself publish or block publication of a
release; before publishing, review the latest scan and disclose its Debian and
upstream findings in the release notes.

## Known container CVEs (v0.4.0)

Container vulnerability scan: The v0.4.0 linux/amd64 container image was scanned on 2027-01-02 (UTC) with Trivy v0.77.0 in GitHub CI (workflow run https://github.com/spinnaker-wind/canton-dx/actions/runs/53315377556). The scan was of commit bcf55e1d8b7bf4d7e27ac172eaaecae77120372b. The scanned image config digest is sha256:790928c98c5be93d1eccbe39e474ac4b6f98a841497ebc1b3c2350a1ef860d96. The scan reported 2 CRITICAL, 108 HIGH, 288 MEDIUM, 205 LOW, and 24 UNKNOWN findings. In the cdx binary, it found 0 CRITICAL and 0 HIGH findings. Debian 12 packages have 2 CRITICAL and 103 HIGH findings; the bundled dpm 1.1.3 has 0 CRITICAL and 5 HIGH findings. 105 of the HIGH and CRITICAL findings have no reported fix. For dpm package golang.org/x/net, fixes are reported in 0.64.0 for CVE-2026-97044; these remain unfixed in this image and are disclosed here. For dpm package stdlib, fixes are reported in 1.26.12, 1.27.5 for CVE-2026-97044, CVE-2026-97048, CVE-2026-97049, CVE-2026-97053; these remain unfixed in this image and are disclosed here. The CRITICAL findings are CVE-2025-7458 in libsqlite3-0, CVE-2023-45853 in zlib1g. These findings will be re-evaluated when upstream releases a newer dpm that includes the fixes, when Debian publishes a fix, or if the base image changes.

## Known container CVEs (v0.3.0)

The v0.3.0 linux/amd64 container image was scanned on 2026-12-31 (UTC) with Trivy v0.77.0 in GitHub CI (workflow run https://github.com/spinnaker-wind/canton-dx/actions/runs/53035485067). The scan was of commit 4780c0b6950f30cdcd2d510c7c4041d49362129a, whose only difference from release commit 680ecf602e660bb10fc76e1fc1191aca99a98e2e is the scan workflow. The scanned image config digest is sha256:6ecd3d692e42578c186dbaf2b32ca05af8de234ed95f90e19f083b68e04504e5. The scan reported 2 CRITICAL, 108 HIGH, 288 MEDIUM, 205 LOW, and 24 UNKNOWN findings. In the cdx binary, it found 0 CRITICAL and 0 HIGH findings. The remaining 2 CRITICAL and 108 HIGH findings are 2 CRITICAL and 103 HIGH in Debian 12 packages, with no Debian 12 fix reported, and 5 HIGH in the bundled dpm 1.1.3. Fixes for those dpm findings exist in Go 1.26.12 and in golang.org/x/net 0.64.0, but released dpm 1.1.4 and 1.1.5 are still built with Go 1.26.10 and golang.org/x/net v0.62.0. The Debian CRITICAL findings are CVE-2025-7458 in libsqlite3-0 and CVE-2023-45853 in zlib1g. Among the dpm findings, CVE-2026-97044 could cause a client-side denial of service if dpm processes a crafted hostname during IDNA hostname conversion. These findings will be re-evaluated when upstream releases a newer dpm that includes the fixes, when Debian publishes a fix, or if the base image changes.

Each count is one row reported by Trivy for a vulnerability in one package. The same CVE reported for several packages is counted once per package. The only finding in the cdx binary is the LOW finding CVE-2026-39824 in golang.org/x/sys v0.41.0.

The published image is built from the release commit, so its revision label and configuration digest differ from those of the scanned image. The scanned image configuration digest above identifies the pre-release scan input only; use the index and image digests at the beginning of this guide to pull the published image.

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

Use a dedicated named volume, or a dedicated host directory created for this purpose, filled by `canton-dx-sdk-setup`. Do not bind-mount a host SDK directory that a host install may have filled: its provenance is unknown. If a CI system must reuse a host directory, run the verify-only mode first. It runs `sdk-precheck` and `sdk-postcheck` and installs nothing. Because `sdk-precheck` checks digests against the Daml SDK registry (`europe-docker.pkg.dev`), `canton-dx-sdk-setup --verify-only` requires outbound HTTPS access to that registry and fails under `docker --network none`.

```yaml
- run: |
    docker volume create canton-dx-dpm
    docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm \
      --entrypoint /usr/local/bin/canton-dx-sdk-setup \
      ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424
    docker run --rm -v canton-dx-dpm:/var/lib/cdx/.dpm -v "$PWD":/work -w /work \
      ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424 test scenarios/main.scenario.yaml

# Only if a host SDK directory must be reused (bind mount): verify it before first use.
- run: |
    docker run --rm -v "$PWD/.ci-dpm-home":/var/lib/cdx/.dpm \
      --entrypoint /usr/local/bin/canton-dx-sdk-setup \
      ghcr.io/spinnaker-wind/canton-dx@sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424 --verify-only
```

## Platforms

| Platform | Support |
|---|---|
| Linux x86-64 | Supported. |
| macOS Apple Silicon | Can run the `linux/amd64` image under a container tool that emulates x86-64. Not tested or claimed. |
| Windows | WSL 2 with a Linux x86-64 distribution and a container engine. Native Windows containers are not supported. |
| Linux ARM64 | No image. |

See also [Distribution and the module path](../distribution.md).
