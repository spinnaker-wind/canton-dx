# Installation

<!-- REVIEW RULE (do not delete this comment). Every `sh` and `text` fence in this
file is EXECUTED, verbatim, by .github/workflows/quickstart-verify.yml through
tooling/quickstart-run.sh, in a GitHub Actions job. Editing a fence is therefore editing
code that runs in CI, even though this file is not a protected path. A pull request that
changes any fence needs the same review as a change to tooling/quickstart-run.sh (a full
review of the exact head commit, as for a protected path). Prose and tables outside the
fences are ordinary documentation. The script stops if the set of fences changes shape,
but it does not stop a fence from changing what it runs. -->

**Who this is for / You will need.** Developers setting up a clean checkout of
`canton-dx` with the pinned Go, JDK, `dpm`, and Daml SDK toolchain, and
building the `cdx` binary from source. You need network access to GitHub and
to the Daml SDK registry.

## Platform compatibility

| Platform | `cdx new`, `cdx explain`, `cdx mcp`, `cdx version` | `cdx test`, `cdx matrix`, `cdx dry-run` | Notes |
|---|---|---|---|
| Linux x86-64 (`linux/amd64`) | Supported | Supported | Primary development and CI platform; full local Canton sandbox support. |
| macOS Apple Silicon (`darwin/arm64`) | Supported (build from source) | Not supported | Sandbox-backed commands require Linux x86-64 (use a Linux x86-64 VM or container). |
| Windows | Not supported | Not supported | Use WSL 2 with a Linux x86-64 distribution. |

## System prerequisites

You need these system tools on Linux x86-64: `git`, `curl`, CA certificates for
HTTPS (`ca-certificates` on Debian and Ubuntu), and `python3`. A minimal Ubuntu
24.04, such as the official `ubuntu:24.04` container image or a minimal server
install, does not include `git`, `curl`, `ca-certificates` or `python3`. On
Ubuntu or Debian, install them before step 1 with
`sudo apt-get update && sudo apt-get install -y git curl ca-certificates python3`.
`python3` is used by `./ci.sh sdk-postcheck` in step 4, which runs a short
Python program from the standard library (`json`) to read the SDK manifests.
`./ci.sh sdk-precheck` also uses `python3` when the registry answers with an
authentication challenge. The other commands below use tools that a minimal
Ubuntu 24.04 already has, such as `tar`, `gzip`, `sha256sum`, `awk`, `grep`,
`sed`, `find` and `ps`.

## Pinned toolchain

You need these pinned tools. The pins and their download URLs and sha256
checksums are in [`tooling/versions.env`](../tooling/versions.env):

| Tool | Pin | Why |
|---|---|---|
| Go | 1.27.5 | builds the `cdx` command |
| Eclipse Temurin JDK | 21.0.13.1+2 | runs the Canton sandbox that `dpm` starts |
| dpm (Daml Package Manager) | 1.1.3 | builds the Daml package and starts the sandbox |
| Daml SDK | 3.7.4 | the compiler and sandbox version |

Step 2 installs exactly the pinned Go 1.27.5, even if you already have another
Go. `GOTOOLCHAIN=local` stops Go from downloading a different version. CI pins
the same 1.27.5. The earlier run note at the end of this page predates the
1.27.5 pin; it is a historical record, not a statement of the current pin.

## 1. Get the code

```sh
git clone https://github.com/spinnaker-wind/canton-dx.git
cd canton-dx
```

If the repository is private, the clone needs access to it.

## 2. Choose a tools directory and install Go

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

Install the pinned Go 1.27.5, even if you already have a Go on your machine.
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

## 3. Install the JDK (Temurin 21)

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

## 4. Install dpm 1.1.3 and the Daml SDK 3.7.4

These are the same steps, in the same order, as the `sdk` job in CI.
`./ci.sh dpm-cli` downloads the pinned dpm release, checks its checksum and
checks its version. It puts dpm in `$CDX_TOOLS_DIR/dpm-1.1.3/`.
`./ci.sh sdk-precheck` compares the pinned SDK digests with the registry and
needs the registry variable below. `./ci.sh sdk-install` installs the pinned SDK
with that dpm, and `./ci.sh sdk-postcheck` checks the installed content. The
second `sdk-precheck` refreshes the check after the install, because
`sdk-postcheck` relies on it:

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

## 5. Put dpm on your `PATH`

```sh
export PATH="$CDX_TOOLS_DIR/dpm-1.1.3:$PATH"
java -version
dpm --version
```

`java -version` must show `21.0.13.1`, and `dpm --version` must show
`version: 1.1.3`. If you open a new shell, set `JAVA_HOME`, `PATH` and
`CDX_TOOLS_DIR` again, and set `DPM_AUTO_INSTALL=false`.

## 6. Build `cdx`

```sh
GOTOOLCHAIN=local go build -o cdx ./cmd/cdx
./cdx version
```

Expected output:

```text
cdx 0.0.0-dev (sdk pin 3.7.4, dpm pin 1.1.3)
```

Once `./cdx version` prints that line, continue to the [quickstart](quickstart.md) to run your first scenario and visibility matrix.

## Troubleshooting

| You see | Cause and fix |
|---|---|
| `DPM_REGISTRY must be europe-docker.pkg.dev/da-images/public` | `DPM_REGISTRY` is set to a different value. Export it as in step 4, or unset it. |
| `java` is not found, or dpm fails at start | Step 3 or 5 is missing: check `java -version`, that `$JAVA_HOME/bin` is on `PATH`, and that `$CDX_TOOLS_DIR/dpm-1.1.3` is on `PATH`. |

## Earlier run

This is a historical record of one earlier run. It is not a statement of the
current pins: the pinned Go is now 1.27.5 (see the table at the top), and this
record predates that pin and has not been repeated on Go 1.27.5. The run used a
clean checkout of this repository, JDK 21.0.13.1, dpm 1.1.3 and SDK 3.7.4
already installed in a shared toolchain directory, and a Go 1.27.3 that was
already on the machine (the pinned Go was not installed for it). Steps 6 and 7
ran as written, and all five corpus cases exited 0 with
`--golden`, each with the "matches the golden file" line. In step 3,
`./ci.sh java-assert` passed. In step 4, `./ci.sh sdk-precheck` and
`./ci.sh sdk-postcheck` passed against that toolchain, and, at that
time, `sdk-precheck` with `DPM_REGISTRY` unset stopped with the "must be" message
shown above; `ci.sh` now uses the pinned registry in that case. The pinned JDK and Go
download URLs answer over HTTPS with the strict `curl` flags. The downloads
themselves (the Go and JDK tarballs, `./ci.sh dpm-cli` and `./ci.sh sdk-install`)
were not repeated in this run, because the toolchain was already installed.
