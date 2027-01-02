# Distribution and the module path

**Who this is for / You will need.** Anyone who wants to get a `cdx`
binary, and maintainers who publish releases. To install the published
release, start with
[Install from the v0.4.0 release](installation.md#install-from-the-v040-release).
This page covers building from source and checking release archives. None
of the steps on this page need network access, except the reproduce
recipe in step 5. To follow the source build you need Go (see
[`tooling/versions.env`](../tooling/versions.env)) and a checkout of this
repository. To check archives you need `sha256sum` (or `shasum`) and
`tar`.

## Status

- The repository is at <https://github.com/spinnaker-wind/canton-dx>. It is
  public, so a checkout needs no GitHub account.
- The current release is
  [v0.4.0](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.4.0).
  It has prebuilt binaries for `linux/amd64`, `linux/arm64`, and `darwin/arm64`, a
  CycloneDX software bill of materials (SBOM) for each, and
  `SHA256SUMS`. The `v0.3.0` release had no `linux/arm64` archive;
  `linux/arm64` archives are included in `v0.4.0`. The release files are not signed. There are no published
  OS packages, but a `linux/amd64` container image with `cdx`, the JDK,
  and `dpm` is published for `v0.4.0` at
  `ghcr.io/spinnaker-wind/canton-dx:v0.4.0` (index digest
  `sha256:2d387ecb1f49ec552de123ea1f26c8b41cec16763c6a32b88e899b9027793424`,
  image digest
  `sha256:33753c6318a7951ef1ac7b84cd94b46c845e58a542b99c3e85c7ca15cf52986f`).
  The `v0.4.0` image digest differs from the `v0.3.0` image digest
  (index digest
  `sha256:971972a44f7c6a33d5cddd0de7a3fd5dac70f75ffa007088a34ddc5afa6f6c96`,
  image digest
  `sha256:afe0289c692ddd8119066d3d66ed31d54ef284f0532a5ca7020dbec0575ed2f2`)
  because the Dockerfile and build process changed after `v0.3.0`;
  see [How to run cdx in a container](how-to/run-in-a-container.md).
- You can get `cdx` from the release, as described in
  [Install from the v0.4.0 release](installation.md#install-from-the-v040-release),
  or **build it from a checkout of the source**, as described next.
- The Go module path in [`go.mod`](../go.mod) is
  `github.com/spinnaker-wind/canton-dx`. It matches the repository
  path `spinnaker-wind/canton-dx`. See [The module path](#the-module-path).

## Build from source

1. Clone the repository.
2. Use the Go version pinned as `GO_VERSION` in `tooling/versions.env`
   (1.27.5). `go.mod` declares `go 1.27` and `toolchain go1.27.5`. Set
   `GOTOOLCHAIN=local` so Go does not download another toolchain.
3. Build and check the version:

```sh
GOTOOLCHAIN=local go build -o cdx ./cmd/cdx
export PATH="$PWD:$PATH"
cdx version
```

On a plain build, `cdx version` prints
`cdx 0.0.0-dev (sdk pin 3.7.4, dpm pin 1.1.3)`.
The `cdx` binary includes eleven third-party modules, listed below. They
are the requirements in [`go.mod`](../go.mod), pinned by `go.sum`.
(Checked with `go version -m` on a `CGO_ENABLED=0` `linux/amd64` build at
commit `4a7392ed` with Go 1.27.5.)

| Module | Version | In `go.mod` |
|---|---|---|
| `github.com/modelcontextprotocol/go-sdk` | v1.9.1 | direct |
| `go.yaml.in/yaml/v3` | v3.0.6 | direct |
| `golang.org/x/sys` | v0.41.0 | direct |
| `google.golang.org/protobuf` | v1.36.12 | direct |
| `github.com/google/jsonschema-go` | v0.4.3 | indirect |
| `github.com/segmentio/asm` | v1.1.3 | indirect |
| `github.com/segmentio/encoding` | v0.5.4 | indirect |
| `github.com/yosida95/uritemplate/v3` | v3.0.2 | indirect |
| `golang.org/x/oauth2` | v0.35.0 | indirect |
| `golang.org/x/sync` | v0.20.0 | indirect |
| `golang.org/x/time` | v0.15.0 | indirect |

The first build needs these modules in the Go module cache or from the
Go module proxy. After that, builds work offline.
The binary is pure Go and builds with `CGO_ENABLED=0`.

To stamp a version into a build, set `internal/version.Version` at link
time; this is the hook the code documents for release builds:

```sh
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X github.com/spinnaker-wind/canton-dx/internal/version.Version=0.0.0-test" \
  -o cdx ./cmd/cdx
```

`go install github.com/spinnaker-wind/canton-dx/cmd/cdx@<version>` is
**not supported**. Use the release binary or build from source.

### What the build gives you, by operating system

`cdx version` and `cdx help` work wherever the binary runs. `cdx test`
boots a local `dpm sandbox`, and the sandbox lifecycle is implemented
for Linux only: on any other operating system the lifecycle code refuses
to start a sandbox (`internal/lifecycle/start_other.go`). CI builds and
tests on `linux/amd64`, and a separate CI job on GitHub-hosted
`ubuntu-24.04-arm` runners builds and tests on `linux/arm64`, including
the live Daml SDK and sandbox checks. `tooling/versions.env` pins the `dpm` and
JDK versions. `cdx` does not install them; the
[Quickstart](quickstart.md) explains how.

The source cross-compiles with `CGO_ENABLED=0` for `linux/amd64`,
`linux/arm64`, `darwin/amd64`, `darwin/arm64`, and `windows/amd64`
(checked with `go build` on 2026-12-10 UTC; the resulting binaries were
not run). Only the Linux builds can run `cdx test`.

## Release dry-run: archive layout

[`tooling/release-dry-run.sh`](../tooling/release-dry-run.sh)
builds release archives of `cdx` and checks them. It is strictly offline
and writes and verifies archives locally without tagging, uploading, or
publishing anything (published binaries are uploaded separately on GitHub
Releases). It also checks `go version -m` against `GO_VERSION` in
`tooling/versions.env` so a binary built with the wrong Go toolchain
fails closed.

Two ways to start it, from the repository root:

```sh illustrative
./ci.sh release-dry-run
tooling/release-dry-run.sh --version 0.0.0-dryrun --out-dir /tmp/cdx-release-out
```

The first form runs a static check on the script (syntax, and that it
contains no network, tag, or upload command) and then runs the script. It
builds and checks the archives in a temporary directory outside the
repository and removes it afterwards. The second form calls the script
directly, without the static check, and also copies the results into the
directory you pass with `tooling/release-dry-run.sh --out-dir <dir>` (which must be outside the
repository; a directory inside the repository is refused before it is
created). Pass `tooling/release-dry-run.sh --keep-out` to keep the temporary output directory
instead of deleting it. `./ci.sh` reads every argument as a step name,
so the script's options are given to `tooling/release-dry-run.sh` itself.

`./ci.sh release-dry-run-selftest`, which is part of `./ci.sh all-go`,
runs the dry-run and then plants defects (an extra file in an archive, a
wrong version, a changed `SHA256SUMS`, an output directory inside the
repository, a changed timestamp, a missing license file, and forbidden
commands in the script) and requires each one to be rejected.

The version in the archive names and in `cdx version` comes from
`--version` and defaults to `0.0.0-dryrun`.

### Targets and file names

One archive per operating system and architecture, named
`cdx_<version>_<os>_<arch>.tar.gz`. The targets are `linux/amd64`,
`linux/arm64`, and `darwin/arm64`:

```text
cdx_<version>_linux_amd64.tar.gz
cdx_<version>_linux_arm64.tar.gz
cdx_<version>_darwin_arm64.tar.gz
```

Only Linux runs `cdx test` (see
[What the build gives you, by operating system](#what-the-build-gives-you-by-operating-system)).
The `darwin/arm64` binary is built and its contents are checked, but it
is not run by CI. The `linux/arm64` binary is built and checked the same
way, and the `linux/arm64` CI job runs it on a native `linux/arm64`
runner. Other targets, such as `darwin/amd64` and `windows/amd64`, are
not built.

The `v0.3.0` release publishes only the `linux/amd64` and `darwin/arm64`
archives. The `linux/arm64` archive is included in `v0.4.0`.

### Archive contents

Each archive holds one top-level directory with the same name as the
archive without `.tar.gz`:

```text
cdx_<version>_linux_amd64/
├── cdx                      the binary, mode 0755
├── LICENSE                  Apache-2.0, from the repository root
├── NOTICE                   from the repository root
├── versions.env             the toolchain pins, from tooling/versions.env
└── THIRD_PARTY_LICENSES/
    ├── MANIFEST.txt         one line per bundled license file
    └── <module>@<version>/  the license files (see below) of
                             each Go module linked into the binary
```

`THIRD_PARTY_LICENSES/` holds the `LICENSE`, `LICENCE`, `COPYING`,
`NOTICE`, and `PATENTS` files found at the top of each linked module's
directory in the local Go module cache, at the pinned version. The
modules are those listed by `go version -m` on the binary, which are the
eleven modules in the table above. Every linked module must contribute at
least one non-empty license file, or the dry-run fails.
`MANIFEST.txt` has one tab-separated line per bundled file: the module
path, the module version, and the path of the file inside the archive.

The archive holds no JDK, `dpm`, or Daml SDK. You install those at their
pinned versions, and check them, with the steps in the
[Quickstart](quickstart.md).

### Files next to the archives

When the results are kept (`tooling/release-dry-run.sh --out-dir <dir>`,
or `tooling/release-dry-run.sh --keep-out`), the output directory holds,
next to the three archives:

```text
SHA256SUMS                          one line per archive and per SBOM, as written by sha256sum
cdx_<version>_linux_amd64.cdx.json  CycloneDX SBOM of the linux/amd64 binary
cdx_<version>_linux_arm64.cdx.json  CycloneDX SBOM of the linux/arm64 binary
cdx_<version>_darwin_arm64.cdx.json CycloneDX SBOM of the darwin/arm64 binary
modules_linux_amd64.txt             the go version -m output of the linux/amd64 binary
modules_linux_arm64.txt             the go version -m output of the linux/arm64 binary
modules_darwin_arm64.txt            the go version -m output of the darwin/arm64 binary
```

Each archive has a companion **CycloneDX 1.6 JSON SBOM**, named like the
archive with `.tar.gz` replaced by `.cdx.json`. It is generated from the
staged binary by the pinned `cyclonedx-gomod` tool, lists the Go modules
linked into that binary, and is listed in `SHA256SUMS` together with the
archives.

The `modules_*.txt` files are the module list of each binary in Go's own
format. They are not part of the archives and not listed in
`SHA256SUMS`.

How to check and unpack these files is described in
[Verifying release archives](#verifying-release-archives).

### What the dry-run checks

- **Archive contents.** Each archive is listed before it is unpacked.
  Only regular files and directories are allowed; symbolic links, hard
  links, and device files are refused, and so are hidden paths, paths with
  `..`, and any file outside the layout above.
- **Version and build metadata.** On the host platform, `cdx version`
  and `cdx version --format json` of the unpacked binary must report the
  version in the archive name (the one set with the `-X` flag above).
  `go version -m` on each binary must show the module path of
  `go.mod`, no `replace` directive, no VCS metadata, `-trimpath`,
  `CGO_ENABLED=0`, and the expected `GOOS` and `GOARCH`, and every
  dependency must match `go.mod`.
- **Checksums.** `SHA256SUMS` must list exactly the three archives and
  their three SBOMs, and match them.
- **SBOMs.** Each SBOM must be a regular file, must be CycloneDX JSON,
  and its components (module name and version) must be exactly the
  dependencies that `go version -m` lists for the binary in the matching
  archive.
- **Reproducibility.** The script builds all three targets twice, into two
  different directories, and compares the archives, the SBOMs, and
  `SHA256SUMS` byte for byte. Any difference fails the dry-run. The
  builds use the pinned Go with `GOPROXY=off`, `GOTOOLCHAIN=local`,
  `GOWORK=off`, `CGO_ENABLED=0`, and `go build -mod=readonly -trimpath -buildvcs=false -ldflags "-s -w -buildid= ..."`,
  and the archives use a fixed file order, a fixed timestamp, owner 0,
  and `gzip -n`. This shows that two builds on the same machine and
  toolchain give the same bytes; builds on other machines or with other
  toolchains have not been compared.
- **Nothing changed, nothing published.** The script records
  `git status` and the local tags before and after the run and fails if
  either changed.

The dry-run uses only the pinned Go toolchain and the local Go module
cache, so the modules must already be in the cache.

### Still deferred

The dry-run archives are **unsigned**. The release dry-run already
produces a CycloneDX SBOM for each archive (see
[Files next to the archives](#files-next-to-the-archives)).
These items stay deferred, each needing maintainer approval:

- keyless `cosign` signing of the archives and `SHA256SUMS`;
- OpenSSF Scorecard results;
- other release channels, such as OS packages.

## Verifying release archives

**Who this is for / You will need.** Anyone who has downloaded release
files, or built them with the release dry-run, and wants to check them.
You will need the archives, the SBOMs, and `SHA256SUMS` in one
directory (the `v0.4.0` release has three archives and three SBOMs,
and a dry-run from this checkout builds three of each; the `v0.3.0`
release has two archives and two SBOMs), plus `sha256sum` (from GNU coreutils, on most Linux systems)
or `shasum` (on macOS), and `tar`. You can download these files from
the [v0.4.0 release](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.4.0),
or build them yourself from a checkout with the release dry-run (see
[Release dry-run: archive layout](#release-dry-run-archive-layout)).
The steps below also apply to files of a later release.

### 1. Check the checksums

Change into the directory that holds the files and run:

```sh illustrative
sha256sum --check --ignore-missing SHA256SUMS
```

On macOS, which has no `sha256sum`, use:

```sh illustrative
shasum -a 256 --check --ignore-missing SHA256SUMS
```

`SHA256SUMS` lists the SHA-256 checksum of each archive and of each
SBOM. Every line must end in `OK`. The `sha256sum --ignore-missing` option skips
entries for files you did not download, for example the `darwin/arm64`
archive when you only use `linux/amd64`. A line that says `FAILED`
means the file differs from the one that was built: do not use it.

A checksum only proves that a file matches the `SHA256SUMS` file you
have. It does not prove who built the files. Signed checksums are
deferred; see [Still deferred](#still-deferred).

### 2. Unpack an archive and check the version

```sh illustrative
tar -xzf cdx_<version>_linux_amd64.tar.gz
./cdx_<version>_linux_amd64/cdx version
```

Replace `<version>` with the version in the file names. `cdx version`
prints that same version, for example
`cdx 0.4.0 (sdk pin 3.7.4, dpm pin 1.1.3)` for archives built with
version `0.4.0`.

### 3. Inspect the SBOM

Each `*.cdx.json` file is a CycloneDX 1.6 JSON document. It is plain
text, so you can open it in any text editor. To check that it is valid
JSON and to list the modules it contains, with Python 3:

```sh illustrative
python3 -m json.tool cdx_<version>_linux_amd64.cdx.json > /dev/null
python3 -c 'import json, sys; [print(c["name"], c.get("version", "")) for c in json.load(open(sys.argv[1]))["components"]]' cdx_<version>_linux_amd64.cdx.json
```

The first command prints nothing when the file is valid JSON. The second
prints one line per linked Go module, with its version. The top-level
fields `bomFormat` (`CycloneDX`) and `specVersion` (`1.6`) name the
format, `metadata.component` names the module
`github.com/spinnaker-wind/canton-dx` and the version, and
`metadata.tools` names the `cyclonedx-gomod` version that generated the
SBOM. The modules listed are the same ones that `go version -m` reports
for the binary in the matching archive, and the same eleven modules as
in the table under [Build from source](#build-from-source).

### 4. Re-run the checks on a directory

From a checkout of this repository, the release dry-run can repeat its
checks (archive contents, version, checksums, and SBOM parity) on a
directory of release files:

```sh illustrative
tooling/release-dry-run.sh --verify-dir <dir> --version <version>
```

### 5. Reproduce a release from its tag

The recipe is for a Linux x86-64 machine. `CDX_TOOLS_DIR` is a scratch
folder for the tools it downloads. To reproduce a named release (for
example `v0.4.0`) from its tag with the pinned Go 1.27.5 and
`cyclonedx-gomod` 1.12.0 tools:

```sh illustrative
set -e
git clone https://github.com/spinnaker-wind/canton-dx.git
cd canton-dx
git checkout v0.4.0
export CDX_TOOLS_DIR="$HOME/tools/cdx-tools"
mkdir -p -m 700 "$CDX_TOOLS_DIR"
export GOTOOLCHAIN=local
./ci.sh go-install
export PATH="$CDX_TOOLS_DIR/go/bin:$PATH"
curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL -o "$CDX_TOOLS_DIR/cyclonedx-gomod_1.12.0_linux_amd64.tar.gz" \
  https://github.com/CycloneDX/cyclonedx-gomod/releases/download/v1.12.0/cyclonedx-gomod_1.12.0_linux_amd64.tar.gz
echo "004b9f5cc595b797fb5423e2ae4c97bcf0f18c712ed2faee1640b09e5efd6d15  $CDX_TOOLS_DIR/cyclonedx-gomod_1.12.0_linux_amd64.tar.gz" | sha256sum -c -
tar -xzf "$CDX_TOOLS_DIR/cyclonedx-gomod_1.12.0_linux_amd64.tar.gz" -C "$CDX_TOOLS_DIR" cyclonedx-gomod
echo "2238adac4b5e36926d388461e72ef1ae8caaf4ac11c221ac5fab4e76d7a29861  $CDX_TOOLS_DIR/cyclonedx-gomod" | sha256sum -c -
go mod download
CDX_CYCLONEDX_GOMOD="$CDX_TOOLS_DIR/cyclonedx-gomod" tooling/release-dry-run.sh --version 0.4.0 --out-dir "$CDX_TOOLS_DIR/repro-0.4.0" --keep-out
```

The reproduce recipe needs the pinned `cyclonedx-gomod` tool, whose
absolute path is passed in `CDX_CYCLONEDX_GOMOD`.
`tooling/release-dry-run.sh` prints `VERIFY PASS` and exits 0 when every
check passes. Users who only want to check checksums do not need it;
step 1 is enough for that.

### Signatures and Scorecard

The release files are **not signed**, and there is no signature to check.
Keyless `cosign` signing and OpenSSF Scorecard are deferred (see
[Still deferred](#still-deferred)). If signing is approved
later, this page will describe how to verify a signature.

## Container image build reproducibility

`tooling/container-build.sh` builds the candidate image and exports it as a docker image tar. It never pushes.

The build already pins the base image by digest, the Debian snapshot timestamps and apt package versions, and the Temurin and dpm downloads by URL and sha256. The cdx archive placed in the build context comes from the release dry-run, which checks its own archives byte for byte. The script sets `SOURCE_DATE_EPOCH` from the created-time argument, which the container workflows set to the commit time. Buildx passes that value to the Dockerfile frontend. BuildKit uses it for the image config `created` time. File timestamps inside the image are rewritten to that value only when the exporter option `rewrite-timestamp=true` is set.

This change adds five hardening steps:

- The docker exporter is called with `rewrite-timestamp=true`.
- The Dockerfile removes `/var/log/apt`, `/var/log/dpkg.log`, and `/var/log/alternatives.log` after each apt install. apt and dpkg write the build time into those logs, and that text is file content, so rewriting timestamps does not make it stable.
- After `useradd`, the Dockerfile sets the cdx password-change day in `/etc/shadow` to 0. `useradd` records the day the account was created, which changes with the build date.
- The Dockerfile removes `/var/cache/ldconfig/aux-cache` after each apt install. That cache records inode numbers, change times and device ids, which differ between builds.
- The Dockerfile copies `ci.sh`, `tooling/versions.env`, `tooling/daml-sdk.digests`, `tooling/canton-dx-sdk-setup` and `container/TEMURIN-SOURCE.txt` into a separate `ctx-normalize` stage, sets the modification time of every file and directory there to `SOURCE_DATE_EPOCH`, and copies them from that stage into the final image. Files copied straight from the build context kept the modification time they had on the build host. `rewrite-timestamp=true` lowers a modification time that is later than `SOURCE_DATE_EPOCH` to `SOURCE_DATE_EPOCH`, but it keeps a modification time that is earlier. Without this step, a context file older than the commit time made the image depend on that file's modification time. The `ctx-normalize` stage is not part of the final image, and the final image has the same number of layers as before.

`tooling/container-build.sh` also accepts a no-cache option, which passes the matching no-cache option to buildx. The container-repro workflow passes it through `tooling/container-repro-check.sh`; the other container workflows do not pass it.

### Local double-build check

```sh illustrative
bash tooling/container-repro-check.sh --version 0.4.0 --release-dir DIR
```

`DIR` must contain `cdx_0.4.0_linux_amd64.tar.gz` and `SHA256SUMS`, or the matching arm64 archive when the arm64 platform is selected. The script builds the image twice with the no-cache option, gives the copied context files a different modification time before each build, 2001-01-01 before the first and 2002-02-02 before the second, both earlier than the commit time, and compares the config digest and the ordered layer digests inside the two exported tars. If they differ, it lists the files in the differing layers whose metadata or content differ. It prints the sha256 of each outer tar, but that checksum is not the pass condition.

The check needs Docker and Buildx, with a builder that can export `type=docker,dest=PATH`. If either is missing, the script exits 2 and builds nothing. It does not install anything, log in, or push.

This check has not been run on the machine that prepared this change, because Docker and Buildx were not installed there.

### Observed CI comparison

Two independent linux/amd64 CI builds of the same commit, `d688073386faac512c71b5467710034449b4e838`, in the container-smoke and container-scan workflows, produced byte-identical image tars. The manifest digest, the config digest, and all layer digests were identical. Both builds used the four hardening steps above: `rewrite-timestamp=true`, removal of the apt and dpkg logs, the cdx password-change day in `/etc/shadow` set to 0, and removal of `/var/cache/ldconfig/aux-cache`. On the preceding commit, before the aux-cache removal, two such builds differed only in `/var/cache/ldconfig/aux-cache`.

This result covers those two linux/amd64 builds. The same comparison was repeated at later commits of that change, including `d40e03fa4ad4333c999609c5e3a0a3e48e024692`, which is on `main`.

### CI reproducibility gate

The `container-repro` workflow runs on pushes to `main`, on pull requests targeting `main`, and on manual dispatch. One job checks out one commit: the pull-request head commit, or the pushed commit. It builds the release archives once, then runs `tooling/container-repro-check.sh` for `linux/amd64`. That script builds the candidate image twice with the no-cache option and gives the copied context files a different modification time before each build, 2001-01-01 before the first and 2002-02-02 before the second, both earlier than the commit time,. The job passes only when all of the following hold:

- both builds succeed;
- both exported image tars and the comparison report exist and are not empty;
- the config digest and the ordered layer digests of the two images are identical;
- the comparison report contains the pass line;
- `tooling/container-build.sh --verify` passes on both exported images.

A build error, a missing output, or a digest mismatch fails the job. The job uses read-only repository permissions, no secrets, and the BuildKit image `moby/buildkit@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c`. The container-smoke, container-multiarch-smoke and publish-ghcr workflows use the same pinned BuildKit image.

The first run of this gate, at `4f66fd4d4997216bec48c8e88bafd90fb8aaf703`, failed. The two builds differed only in the modification times of the five files copied from the build context, and those modification times were the two stamps set by the check script. That showed the gap described above. The `ctx-normalize` stage was added to close it. The check script was not changed.

Limits of the gate:

- It covers `linux/amd64` only. arm64 is out of scope for this gate: the gate does not build or compare arm64 images. The container-multiarch-smoke workflow checks out the pull-request merge commit, so its images are not compared with images built from the head commit.
- Both builds run on the same runner, one after the other, from the same checkout. The gate does not compare builds on different runners or on different days.
- It compares the config digest and the layer digests. It does not require the outer tar checksums to match, although they are printed.
- It checks that two builds of one commit match each other. It does not check that the image matches a separately published reference digest.

## The module path

**The Go module path matches the repository path.** It was changed to
match before the first release was tagged.

| Where | Value |
|---|---|
| `module` line in `go.mod` | `github.com/spinnaker-wind/canton-dx` |
| Git remote `origin` | `https://github.com/spinnaker-wind/canton-dx.git` |
| Repository visibility | public |
| Releases | [v0.1.0](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.0), [v0.1.1](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.1), [v0.1.2](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.2), [v0.1.3](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.3), [v0.2.0](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.2.0), [v0.2.1](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.2.1), [v0.3.0](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.3.0), [v0.4.0](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.4.0) |

Go uses the module path in `go.mod` to resolve imports and identify the
repository. This means:

- Go resolves a module by its path. A module whose `go.mod` declares
  `github.com/spinnaker-wind/canton-dx` is meant to be served from that
  address, which is the address of this repository. No fetch by module
  path was run for this page.
- Building from a checkout does not depend on fetching the module by
  path: the path is only a name inside the module, and all the imports
  match it.
- Installing with `go install` is not supported; see
  [Build from source](#build-from-source).

The supported routes are the release install and the source build above.
