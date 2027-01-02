# Installation

<!-- REVIEW RULE (do not delete this comment). Every `sh` and `text` fence in this
file is EXECUTED, verbatim, by .github/workflows/quickstart-verify.yml through
tooling/quickstart-run.sh, in a GitHub Actions job. Editing a fence is therefore editing
code that runs in CI, even though this file is not a protected path. A pull request that
changes any fence needs the same review as a change to tooling/quickstart-run.sh (a full
review of the exact head commit, as for a protected path). Prose and tables outside the
fences are ordinary documentation. The script stops if the set of fences changes shape,
but it does not stop a fence from changing what it runs. -->

**Who this is for / You will need.** Anyone who wants `cdx` on their machine.
The first section installs the v0.4.0 release binary. The rest of the
page is for developers who build `cdx` from source, or who need the pinned JDK,
`dpm` and Daml SDK toolchain for `cdx test`, `cdx matrix`, and `cdx dry-run`.
You need network access to GitHub and, for the SDK, to the Daml SDK registry.

<a id="install-from-the-v013-release"></a>
<a id="install-from-the-v020-release"></a>
<a id="install-from-the-v030-release"></a>

## Install from the v0.4.0 release

This is the quickest way to get `cdx`. The [v0.4.0 release](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.4.0)
has prebuilt binaries for Linux x86-64, Linux ARM64, and macOS Apple
Silicon. You do not need Go, and you do not need a GitHub account: the release
files download anonymously. The release archive holds the `cdx` binary, the
license files and `versions.env`. It does not hold the examples or the corpus,
so pages that use `examples/` or `corpus/` say how to get a checkout.

You need `curl` and `tar`, plus `sha256sum` (Linux) or `shasum` (macOS).

**1. Download the archive for your platform and `SHA256SUMS`.** On Linux x86-64:

    curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSLO https://github.com/spinnaker-wind/canton-dx/releases/download/v0.4.0/cdx_0.4.0_linux_amd64.tar.gz
    curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSLO https://github.com/spinnaker-wind/canton-dx/releases/download/v0.4.0/SHA256SUMS

On Linux ARM64, download `cdx_0.4.0_linux_arm64.tar.gz` instead of the
linux_amd64 archive, together with `SHA256SUMS`. On macOS Apple Silicon, download
`cdx_0.4.0_darwin_arm64.tar.gz` instead of the linux_amd64 archive, together with
`SHA256SUMS`.

**2. Check the download against `SHA256SUMS`.**

    sha256sum --check --ignore-missing SHA256SUMS

On macOS, use `shasum -a 256 --check --ignore-missing SHA256SUMS`. Every line
must end in `OK`. `--ignore-missing` skips the files you did not download. A
line that says `FAILED` means the file is not the released one: do not use it.
The release is not signed, so the checksum shows that the file matches
`SHA256SUMS`, not who built it.

**3. Unpack the archive and check the version.**

    tar -xzf cdx_0.4.0_linux_amd64.tar.gz
    ./cdx_0.4.0_linux_amd64/cdx version

The last command must print:

    cdx 0.4.0 (sdk pin 3.7.4, dpm pin 1.1.3)

To run `cdx` by name, put the unpacked directory on your `PATH`, or copy `cdx`
into a directory that is already on it, such as `$HOME/.local/bin`.

**4. For `cdx test`, `cdx matrix`, and `cdx dry-run`, also install the pinned
tools.** These commands build your Daml project and start a local
`dpm sandbox`, so they need the JDK, dpm, and the Daml SDK. `cdx new`, `cdx init`,
`cdx explain`, `cdx mcp`, and `cdx version` need none of them. The pinned
versions are JDK 21 (Eclipse Temurin 21.0.13.1+2), dpm 1.1.3, and Daml SDK 3.7.4.
First create the tools directory that `./ci.sh` installs into:

    export CDX_TOOLS_DIR="$HOME/tools/cdx-tools"
    mkdir -p -m 700 "$CDX_TOOLS_DIR"

Then clone the repository ([step 1](#1-get-the-code) below), because `./ci.sh` lives there, and
run steps 3 to 5 of [Build from source](#build-from-source) to install the pinned JDK, `dpm`, and
Daml SDK with checksum checks. Step 2 (Go) and step 6 (the source build) are not
needed when you use the release binary. Then continue with the [Quickstart](quickstart.md).

**macOS Apple Silicon.** The `darwin_arm64` binary runs `cdx new`, `cdx init`,
`cdx explain`, `cdx mcp`, and `cdx version`. It cannot run `cdx test`,
`cdx matrix`, or `cdx dry-run`, because the sandbox lifecycle is implemented
for Linux only and refuses to start a sandbox on other systems. For those
commands use Linux x86-64 or Linux ARM64, for example in a Linux virtual machine,
or use a Linux x86-64 container.

## Platform compatibility

| Platform | `cdx new`, `cdx init`, `cdx explain`, `cdx mcp`, `cdx version` | `cdx test`, `cdx matrix`, `cdx dry-run` | Notes |
|---|---|---|---|
| Linux x86-64 (`linux/amd64`) | Supported | Supported | Primary development and CI platform; full local Canton sandbox support. |
| macOS Apple Silicon (`darwin/arm64`) | Supported (release binary or build from source) | Not supported | Sandbox-backed commands require Linux (use a VM running Linux x86-64 or Linux ARM64, or a Linux x86-64 container). |
| Windows | Not supported | Not supported | Use WSL 2 with a Linux x86-64 distribution. |
| Linux ARM64 (`linux/arm64`) | Supported (release binary or build from source) | Supported | Included since `v0.4.0`; no `linux/arm64` release binary was published for `v0.3.0`. CI on native `linux/arm64` runners runs the Go tests and the live Daml SDK and sandbox checks. `cdx mcp` uses an `arm64` seccomp filter (`AUDIT_ARCH_AARCH64`). See the [Roadmap](roadmap.md#arm-architecture-support). |

## System prerequisites

You need these system tools on Linux x86-64 or Linux ARM64: `git`, `curl`, CA certificates for
HTTPS (`ca-certificates` on Debian and Ubuntu), and `python3`. A minimal Ubuntu
24.04, such as the official `ubuntu:24.04` container image or a minimal server
install, does not include `git`, `curl`, `ca-certificates`, or `python3`. On
Ubuntu or Debian, install them before step 1 with
`sudo apt-get update && sudo apt-get install -y git curl ca-certificates python3`.
`python3` is used by `./ci.sh sdk-postcheck` in step 4, which runs a short
Python program from the standard library (`json`) to read the SDK manifests.
`./ci.sh sdk-precheck` also uses `python3` when the registry answers with an
authentication challenge. The other commands below use tools that a minimal
Ubuntu 24.04 already has, such as `tar`, `gzip`, `sha256sum`, `awk`, `grep`,
`sed`, `find`, and `ps`.

## Pinned toolchain

You need these pinned tools. The pins and their download URLs and sha256
checksums are in [`tooling/versions.env`](../tooling/versions.env):

| Tool | Pin | Why |
|---|---|---|
| Go | 1.27.5 | builds the `cdx` command |
| Eclipse Temurin JDK | 21.0.13.1+2 | runs the Canton sandbox that `dpm` starts |
| dpm (Daml Package Manager) | 1.1.3 | builds the Daml package and starts the sandbox |
| Daml SDK | 3.7.4 | the compiler and sandbox version |

Step 2 installs exactly the pinned Go 1.27.5, even if another Go version is
installed. `GOTOOLCHAIN=local` stops Go from downloading a different version.
CI pins the same 1.27.5.

## Build from source

The steps below build `cdx` from a checkout of the repository. You need
them only if you want to build `cdx` yourself or work on it. If you installed
the release binary, you only need steps 3 to 5, for the JDK, dpm, and the SDK.

### 1. Get the code

```sh
git clone https://github.com/spinnaker-wind/canton-dx.git
cd canton-dx
git checkout v0.4.0
```

The repository is public, so the clone needs no GitHub account.

### 2. Choose a tools directory and install Go

`ci.sh` puts its downloads in `$CDX_TOOLS_DIR`. If you leave it unset, it uses
`$RUNNER_TEMP/cdx-tools`, then `$TMPDIR/cdx-tools`, then `/tmp/cdx-tools`. On a
shared host, another user can create `/tmp/cdx-tools` before you do and put
their own `dpm` in it, so choose a directory that only you can write to:

```sh
export CDX_TOOLS_DIR="$HOME/tools/cdx-tools"
mkdir -p -m 700 "$CDX_TOOLS_DIR"
```

Use the same `CDX_TOOLS_DIR` in every shell where you run `./ci.sh`
below.

Install the pinned Go 1.27.5, even if another Go version is installed on your machine.
`./ci.sh go-assert` and CI accept exactly 1.27.5, and the `PATH` line below puts
the pinned Go ahead of any other Go. Run:

```sh
export GOTOOLCHAIN=local
./ci.sh go-install
export PATH="$CDX_TOOLS_DIR/go/bin:$PATH"
go version
```

`./ci.sh go-install` downloads the pinned tarball from `go.dev` over HTTPS,
checks its sha256 and unpacks it into `$CDX_TOOLS_DIR/go`. `go version` must
print `go1.27.5`.

### 3. Install the JDK (Temurin 21)

`ci.sh` does not install a JDK. Download the pinned tarball, check its
checksum, and unpack it into a directory you choose (`$HOME/tools` below):

```sh
mkdir -p "$HOME/tools"
curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL -o "$HOME/tools/jdk.tgz" "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_linux_hotspot_21.0.13.1_2.tar.gz"
echo "bb8a93f9ae6e7a693b2b721e85dbeff26ae1a77447985a8d7afcdd9c7cf6222e  $HOME/tools/jdk.tgz" | sha256sum -c -
tar -xzf "$HOME/tools/jdk.tgz" -C "$HOME/tools"
```

The `sha256sum -c -` line must print `OK`. The unpacked directory is named
`jdk-21.0.13.1+2`. Put it on your `PATH` and let `ci.sh` check it:

```sh
export JAVA_HOME="$HOME/tools/jdk-21.0.13.1+2"
export PATH="$JAVA_HOME/bin:$PATH"
./ci.sh java-assert
```

`./ci.sh java-assert` must end with `JDK 21.0.13.1+2; UseBASE64Intrinsics=false`.

### 4. Install dpm and the Daml SDK

These are the same steps, in the same order, as the `sdk` job in CI.
`./ci.sh dpm-cli` downloads the pinned dpm release, checks its checksum and
checks its version. It puts dpm in `$CDX_TOOLS_DIR/dpm-1.1.3/`.
`./ci.sh sdk-precheck` compares the pinned SDK digests with the registry and
needs the registry variable below. `./ci.sh sdk-install` installs the pinned SDK
with that dpm, and `./ci.sh sdk-postcheck` checks the installed content. The
second `sdk-precheck` runs the check again after the install, because
`sdk-postcheck` needs a fresh result:

```sh
export DPM_REGISTRY=europe-docker.pkg.dev/da-images/public
export DPM_AUTO_INSTALL=false
./ci.sh dpm-cli
./ci.sh sdk-precheck
./ci.sh sdk-install
./ci.sh sdk-precheck
./ci.sh sdk-postcheck
```

If `DPM_REGISTRY` is unset, `ci.sh` uses the pinned registry and prints
`DPM_REGISTRY was unset; using the pinned europe-docker.pkg.dev/da-images/public`.
If `DPM_REGISTRY` is set to any other value, `ci.sh` stops with
`DPM_REGISTRY must be europe-docker.pkg.dev/da-images/public`. Exporting it as
above keeps your shell the same as CI's.
`DPM_AUTO_INSTALL=false` stops dpm from installing another SDK version on its
own.

### 5. Put dpm on your `PATH`

```sh
export PATH="$CDX_TOOLS_DIR/dpm-1.1.3:$PATH"
java -version
dpm --version
```

`java -version` must show `21.0.13.1`, and `dpm --version` must show
`version: 1.1.3`. If you open a new shell, set `JAVA_HOME`, `PATH` and
`CDX_TOOLS_DIR` again, and set `DPM_AUTO_INSTALL=false`.

### 6. Build `cdx`

```sh
GOTOOLCHAIN=local go build -o cdx ./cmd/cdx
export PATH="$PWD:$PATH"
cdx version
```

Expected output:

```text
cdx 0.0.0-dev (sdk pin 3.7.4, dpm pin 1.1.3)
```

Once `cdx version` prints that line, continue to the [Quickstart](quickstart.md) to run your first scenario, visibility matrix, and dry run.

## Troubleshooting

| You see | Cause and fix |
|---|---|
| `DPM_REGISTRY must be europe-docker.pkg.dev/da-images/public` | `DPM_REGISTRY` is set to a different value. Export it as in step 4, or unset it. |
| `java` is not found, or dpm fails at start | Step 3 or 5 is missing: check `java -version`, that `$JAVA_HOME/bin` is on `PATH`, and that `$CDX_TOOLS_DIR/dpm-1.1.3` is on `PATH`. |
| `ci.sh: JAVA_TOOL_OPTIONS with -XX:-UseBASE64Intrinsics was not picked up` from `./ci.sh java-assert` | Your shell already sets `JAVA_TOOL_OPTIONS`, which is common behind a proxy or with a custom trust store. `ci.sh` appends the flag after your existing options, but this check looks for the flag directly after `Picked up JAVA_TOOL_OPTIONS:`, so it fails even though the flag reached the JVM. Check that the JVM shows `UseBASE64Intrinsics` as `false` with `java -XX:+PrintFlagsFinal -version 2>/dev/null | grep UseBASE64Intrinsics`, or run the check once with the variable unset: `env -u JAVA_TOOL_OPTIONS ./ci.sh java-assert`. |

<details>
<summary>Earlier run (historical record)</summary>

This is a historical record of one earlier run. It is not a statement of the
current pins: the pinned Go is now 1.27.5 (see [Pinned toolchain](#pinned-toolchain)), and this
record predates that pin and has not been repeated on Go 1.27.5. The run used a
clean checkout of this repository, JDK 21.0.13.1, dpm 1.1.3, and SDK 3.7.4
already installed in a shared toolchain directory, and a Go 1.27.3 that was
already on the machine (the pinned Go was not installed for it). The build step ran as written, and all corpus cases of that time exited 0 with
`--golden`, each with the "matches the golden file" line. In step 3,
`./ci.sh java-assert` passed. In step 4, `./ci.sh sdk-precheck` and
`./ci.sh sdk-postcheck` passed against that toolchain, and, at that
time, `sdk-precheck` with `DPM_REGISTRY` unset stopped with the "must be" message
shown above; `ci.sh` now uses the pinned registry in that case. The pinned JDK and Go
download URLs answer over HTTPS with the strict `curl` flags. The downloads
themselves (the Go and JDK tarballs, `./ci.sh dpm-cli`, and `./ci.sh sdk-install`)
were not repeated in this run, because the toolchain was already installed.

</details>
