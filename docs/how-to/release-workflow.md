# How to build release files with the release workflow

**Who this is for / You will need.** Maintainers who want to build the
release files of `cdx` on GitHub Actions, and anyone who wants to know
what that build produces. You need maintainer access to the repository's
Actions page, because only a maintainer can start the workflow. Reading
this page needs nothing installed.

**Use this when:** you want the three release archives, their CycloneDX
SBOMs (software bills of materials), and `SHA256SUMS` built on a GitHub
runner, instead of building them locally with the release dry-run.

The workflow is `.github/workflows/release.yml`. It is a build-only
workflow. It creates no tag and no GitHub release, publishes nothing, and
signs nothing.

## What the workflow does

A maintainer starts it by hand. It has no other trigger: no push, pull
request, or schedule starts it.

1. It checks out the repository without keeping credentials.
2. It checks the version input. The version must look like `0.1.0` or
   `0.1.0-rc.1` and must not contain `..`. The maintainer types the
   version to build, for example `0.3.0`; the workflow form offers
   `0.1.0` as its default value, so it must be changed to the version
   being built. When `tooling/release-dry-run.sh` is run locally without
   `--version`, it uses `0.0.0-dryrun`.
3. It installs the pinned Go toolchain and downloads the Go modules, which
   `go.sum` verifies.
4. It installs the pinned SBOM tool, `cyclonedx-gomod`, and checks its
   hash.
5. It builds the release files with
   [`tooling/release-dry-run.sh`](../../tooling/release-dry-run.sh), the
   same offline, reproducible script as the release dry-run, with the
   version input. Every release archive must be built with the exact Go
   version pinned in `tooling/versions.env` (Go 1.27.5 for v0.3.0);
   `release-dry-run.sh` checks the first line of `go version -m` of each
   built binary against `GO_VERSION` and fails without writing release files
   if any other Go version was used (added after v0.1.1, whose published
   binary was built with Go 1.27.3 and therefore does not reproduce from its
   tag).
6. It checks the result with `--verify-dir`, copies only the seven release
   files into a staging directory, and checks that directory again with
   `--verify-dir` and `sha256sum -c SHA256SUMS`.
7. A hygiene check fails the run if the staging directory holds anything
   other than the seven expected files.
8. It uploads the seven files as one artifact of that workflow run.

The workflow's token can only read the repository contents
(`permissions: contents: read`). The workflow reads no secret.

## The files it uploads

The artifact is named `canton-dx-release-<commit>`, where
`<commit>` is the commit the run built. It is kept for 7 days. It holds:

```text
cdx_<version>_linux_amd64.tar.gz
cdx_<version>_linux_arm64.tar.gz
cdx_<version>_darwin_arm64.tar.gz
cdx_<version>_linux_amd64.cdx.json
cdx_<version>_linux_arm64.cdx.json
cdx_<version>_darwin_arm64.cdx.json
SHA256SUMS
```

The `linux/arm64` archive and SBOM are built by the workflow in this
source tree. They are not part of the `v0.3.0` release; `linux/arm64`
archives are planned for the next release after `v0.3.0`.

The `modules_*.txt` files that the release dry-run also writes are not
uploaded.

## Start a build

1. Open the repository's **Actions** tab and select the **release**
   workflow.
2. Choose **Run workflow**, enter the version, and start the run.
3. When the run finishes, download the artifact from the run's summary
   page.

These steps are done in the GitHub web interface, so this page shows no
command for them.

## Check the downloaded files

Unpack the artifact into an empty directory and check it as described in
[Verifying release archives](../distribution.md#verifying-release-archives):
the checksum check, unpacking an archive, and reading an SBOM. With a
checkout of this repository, maintainers can also run the full
`--verify-dir` check.

The release files are not signed. To install the current release, see [Install from the v0.3.0 release](../installation.md#install-from-the-v030-release).

## Related

- [Distribution and the module path](../distribution.md)
