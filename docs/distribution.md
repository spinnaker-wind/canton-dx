# Distribution and the module path

**Who this is for / You will need.** Anyone who wants to get a `cdx`
binary, and maintainers who publish releases. To install the published
release, start with
[Install from the v0.2.0 release](installation.md#install-from-the-v020-release). It also explains how
to check the release archives that the release dry-run builds. Reading
this page does not contact a network. To follow the source build you
need Go (see [`tooling/versions.env`](../tooling/versions.env)) and a
checkout of this repository. To check archives you need `sha256sum` (or
`shasum`) and `tar`.

## Status

- The repository is at <https://github.com/spinnaker-wind/canton-dx>. It is
  public, so a checkout needs no GitHub account.
- The current release is
  [v0.2.0](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.2.0).
  It has prebuilt binaries for linux/amd64 and
  darwin/arm64, a CycloneDX SBOM for each, and `SHA256SUMS`. The release
  files are not signed. There are no published packages or container
  images. A linux/amd64 container image with `cdx`, the JDK and `dpm` is
  prepared for v0.2.0 and is not published; see
  [How to run cdx in a container](how-to/run-in-a-container.md).
- You can get `cdx` from the release, as described in
  [Install from the v0.2.0 release](installation.md#install-from-the-v020-release),
  or **build it from a checkout of the source**, as described next.
- The Go module path in [`go.mod`](../go.mod) is
  `github.com/spinnaker-wind/canton-dx`. It matches the repository
  path `spinnaker-wind/canton-dx`. See [The module path](#the-module-path).

## Build from source

1. Get a checkout of the repository. It is public, so this needs no
   GitHub account.
2. Use Go as pinned: `GO_VERSION` in `tooling/versions.env` (1.27.5).
   `go.mod` declares `go 1.27` and `toolchain go1.27.5`. Set
   `GOTOOLCHAIN=local` so Go does not download another toolchain.
3. Build and check the version:

```sh
GOTOOLCHAIN=local go build -o cdx ./cmd/cdx
export PATH="$PWD:$PATH"
cdx version
```

The output of a plain build is `cdx 0.0.0-dev (sdk pin 3.7.4, dpm pin 1.1.3)`.
The `cdx` binary links eleven third-party modules (checked with
`go version -m` on a `CGO_ENABLED=0` build of `./cmd/cdx` at `4a7392ed`,
Go 1.27.5, linux/amd64; the same eleven are the requirements of
[`go.mod`](../go.mod), pinned by `go.sum`):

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

The first build therefore needs these modules in the Go module cache or
reachable through the Go module proxy; after that the build is offline.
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
tests on linux/amd64 only. The pinned dpm and JDK are those of
`tooling/versions.env`; `cdx` does not install them, and
[Quickstart](quickstart.md) says how to.

The source cross-compiles with `CGO_ENABLED=0` for linux/amd64,
linux/arm64, darwin/amd64, darwin/arm64 and windows/amd64 (checked
with `go build` on 2026-12-10 UTC; the resulting binaries were not run).
Only the Linux builds can run `cdx test`.

## Release dry-run: archive layout

[`tooling/release-dry-run.sh`](../tooling/release-dry-run.sh)
builds release archives of `cdx` and checks them. It is a **dry-run** script: it writes and verifies archives locally without tagging, uploading, or publishing anything (published binaries are uploaded separately on GitHub Releases). It also checks `go version -m` against `GO_VERSION` in `tooling/versions.env` so a binary built with the wrong Go toolchain fails closed.

Two ways to start it, from the repository root:

```sh illustrative
./ci.sh release-dry-run
tooling/release-dry-run.sh --version 0.0.0-dryrun --out-dir /tmp/cdx-release-out
```

The first form runs a static check on the script (syntax, and that it
contains no network, tag or upload command) and then runs the script. It
builds and checks the archives in a temporary directory outside the
repository and removes it afterwards. The second form calls the script
directly, without the static check, and also copies the results into the
directory given with the output-directory option of the script
(`tooling/release-dry-run.sh --out-dir <dir>`), which must be outside the
repository; a directory inside the repository is refused before it is
created. `./ci.sh` reads every argument as a step name, so the script's
options are given to `tooling/release-dry-run.sh` itself.
`./ci.sh release-dry-run-selftest`, which is part of `./ci.sh all-go`,
runs the dry-run and then plants
defects (an extra file in an archive, a wrong version, a changed
`SHA256SUMS`, an output directory inside the repository, a changed
timestamp, a missing licence file, and forbidden commands in the script)
and requires each one to be rejected.

The version in the archive names and in `cdx version` comes from
`--version` and defaults to `0.0.0-dryrun`. The script never reads,
creates or pushes a git tag.

### Targets and file names

One archive per operating system and architecture, named
`cdx_<version>_<os>_<arch>.tar.gz`. The targets are `linux/amd64` and
`darwin/arm64`:

```text
cdx_<version>_linux_amd64.tar.gz
cdx_<version>_darwin_arm64.tar.gz
```

Only Linux runs `cdx test` (see
[What the build gives you, by operating system](#what-the-build-gives-you-by-operating-system)).
The darwin/arm64 binary is built and its contents are checked, but it is
not run by CI. Other targets (linux/arm64, Windows) are not built.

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
    ├── MANIFEST.txt         one line per bundled licence file
    └── <module>@<version>/  the LICENSE, NOTICE and PATENTS files of
                             each Go module linked into the binary
```

`THIRD_PARTY_LICENSES/` holds the `LICENSE`, `LICENCE`, `COPYING`,
`NOTICE` and `PATENTS` files found at the top of each linked module's
directory in the local Go module cache, at the pinned version. The
modules are those listed by `go version -m` on the binary, which are the
eleven modules in the table above. Every linked module must contribute at
least one non-empty licence file, or the dry-run fails.
`MANIFEST.txt` has one tab-separated line per bundled file: the module
path, the module version and the path of the file inside the archive.

The archive holds no JDK, dpm or Daml SDK. Those stay pinned and
verified by the steps in the quickstart.

### Files next to the archives

When the results are kept (`tooling/release-dry-run.sh --out-dir <dir>`,
or `tooling/release-dry-run.sh --keep-out`), the output directory holds,
next to the two archives:

```text
SHA256SUMS                          one line per archive and per SBOM, as written by sha256sum
cdx_<version>_linux_amd64.cdx.json  CycloneDX SBOM of the linux/amd64 binary
cdx_<version>_darwin_arm64.cdx.json CycloneDX SBOM of the darwin/arm64 binary
modules_linux_amd64.txt             the go version -m output of the linux/amd64 binary
modules_darwin_arm64.txt            the go version -m output of the darwin/arm64 binary
```

Each archive has a companion
**CycloneDX 1.6 JSON SBOM** (software bill of materials), named like the
archive with `.tar.gz` replaced by `.cdx.json`. It is generated from the
staged binary by the pinned `cyclonedx-gomod` tool, lists the Go modules
linked into that binary, and is listed in `SHA256SUMS` together with the
archives.

The `modules_*.txt` files are the module list of each binary in Go's own
format. They are not part of the archives and not listed in
`SHA256SUMS`.

How to check these files is described in
[Verifying release archives](#verifying-release-archives).

A user would check and unpack an archive with:

```sh illustrative
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf cdx_<version>_linux_amd64.tar.gz
./cdx_<version>_linux_amd64/cdx version
```

### What the dry-run checks

- **Archive contents.** Each archive is listed before it is unpacked.
  Only regular files and directories are allowed; symbolic links, hard
  links and device files are refused, and so are hidden paths, paths with
  `..`, and any file outside the layout above.
- **Version and build metadata.** On the host platform, `cdx version`
  and `cdx version --format json` of the unpacked binary must report the
  same `<version>` as the archive name, set with the `-X` flag
  above. `go version -m` on both binaries must show the module path of
  `go.mod`, no `replace` directive, no VCS
  metadata, `-trimpath`, `CGO_ENABLED=0` and the expected `GOOS` and
  `GOARCH`, and every dependency must match `go.mod`.
- **Checksums.** `SHA256SUMS` must list exactly the two archives and
  their two SBOMs, and match them.
- **SBOMs.** Each SBOM must be a regular file, must be CycloneDX JSON,
  and its components (module name and version) must be exactly the
  dependencies that `go version -m` lists for the binary in the matching
  archive.
- **Reproducibility.** The script builds both targets twice, into two
  different directories, and compares the archives, the SBOMs and `SHA256SUMS`
  byte for byte. Any difference fails the dry-run. The builds use the
  pinned Go with `GOPROXY=off`, `GOTOOLCHAIN=local`, `GOWORK=off`,
  `CGO_ENABLED=0`, `go build -mod=readonly`, `go build -trimpath`,
  `go build -buildvcs=false` and the linker flags
  `go build -ldflags "-s -w -buildid= ..."`, and the archives use a fixed
  file order, a fixed timestamp, owner 0 and `gzip -n`. This shows that two
  builds on the same machine and toolchain give the same bytes; builds
  on other machines or with other toolchains have not been compared.
- **Nothing changed, nothing published.** The script records
  `git status` and the local tags before and after the run and fails if
  either changed.

The dry-run is strictly offline: it uses only the pinned Go toolchain and
the local Go module cache, so the modules must already be in the cache.
It has no step that creates a tag, creates a GitHub release, uploads,
or contacts a network.

### Still deferred

The dry-run archives are **unsigned**. The release dry-run includes CycloneDX
SBOM (see [Files next to the archives](#files-next-to-the-archives)).
These items stay deferred, each needing its own approval:

- signing the archives and `SHA256SUMS` with keyless cosign signing;
- OpenSSF Scorecard results;
- other release channels, such as packages;
- publishing the container image described in
  [How to run cdx in a container](how-to/run-in-a-container.md).

## Verifying release archives

**Who this is for / You will need.** Anyone who has a set of release
files built by the release dry-run, or who will later download a release,
and wants to check that the files are the ones that were built and to see
which Go modules the binary contains. You need the two archives, the two
SBOMs and `SHA256SUMS` in one directory, plus `sha256sum` (from GNU
coreutils, on most Linux systems) or `shasum` (on macOS), and `tar`.
You can download these files from the
[v0.2.0 release](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.2.0)
without a GitHub account, or build them yourself from a checkout with the
release dry-run (see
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
SBOM. Every line must end in `OK`. The command
`sha256sum --check --ignore-missing SHA256SUMS` skips entries for
files you did not download, for example the darwin/arm64 archive when you
only use linux/amd64. A line that says `FAILED` means the file differs
from the one that was built: do not use it.

A checksum only proves that a file matches the `SHA256SUMS` file you
have. It does not prove who built the files. Signed checksums are
deferred; see [Still deferred](#still-deferred).

### 2. Unpack an archive and check the version

```sh illustrative
tar -xzf cdx_<version>_linux_amd64.tar.gz
./cdx_<version>_linux_amd64/cdx version
```

Replace `<version>` with the version in the file names. `cdx version`
prints that same version, for example `cdx 0.1.0 (sdk pin 3.7.4, dpm pin 1.1.3)`
for archives built with version `0.1.0`.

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

### 4. Maintainers: re-run the dry-run checks on a directory

From a checkout of this repository, the release dry-run can repeat its
checks (archive contents, version, checksums and SBOM parity) on a
directory of release files:

```sh illustrative
tooling/release-dry-run.sh --verify-dir <dir> --version <version>
```

To reproduce a named release (for example `v0.2.0`) from its tag with the pinned Go 1.27.5 and `cyclonedx-gomod` 1.12.0 tools:

```sh illustrative
set -e
git clone https://github.com/spinnaker-wind/canton-dx.git
cd canton-dx
git checkout v0.2.0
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
CDX_CYCLONEDX_GOMOD="$CDX_TOOLS_DIR/cyclonedx-gomod" tooling/release-dry-run.sh --version 0.2.0 --out-dir "$CDX_TOOLS_DIR/repro-0.2.0" --keep-out
```

This needs the pinned `cyclonedx-gomod` tool, whose absolute path is
passed in `CDX_CYCLONEDX_GOMOD`. It prints `VERIFY PASS` and exits 0 when
every check passes. Users who only want to check checksums do not need
it; step 1 is enough for that.

### Signatures and Scorecard

The release files are **not signed**, and there is no signature to check.
Keyless `cosign` signing and OpenSSF Scorecard are deferred (see
[Still deferred](#still-deferred)). If signing is approved
later, this page will describe how to verify a signature.

## The module path

**Current module path: the Go module path matches the repository. The
module path was aligned to match the repository path, before any tag.**

| Where | Value |
|---|---|
| `module` line in `go.mod` | `github.com/spinnaker-wind/canton-dx` |
| Git remote `origin` | `https://github.com/spinnaker-wind/canton-dx.git` |
| Repository visibility | public |
| Releases | [v0.1.0](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.0), [v0.1.1](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.1), [v0.1.2](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.2), [v0.1.3](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.1.3), [v0.2.0](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.2.0) |

The facts that follow from this:

- Go resolves a module by its path. A module whose `go.mod` declares
  `github.com/spinnaker-wind/canton-dx` is meant to be served from that
  address, which is the address of this repository. No fetch by module
  path was run for this page.
- Building from a checkout is not affected: the path is only a name
  inside the module, and all the imports match it.
- `go install github.com/spinnaker-wind/canton-dx/cmd/cdx@<version>`
  is not supported. Use the release binary or build from source.

The supported routes are the release install and the source build above.
