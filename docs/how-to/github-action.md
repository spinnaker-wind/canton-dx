# How to use the `cdx` GitHub Action

**Who this is for / You will need.** Teams using GitHub Actions on `ubuntu-24.04` (Linux x86-64) who want to run `cdx test` in a few lines of YAML using the published GHCR container image, with inline pull-request annotations and optional SARIF 2.1.0 upload to GitHub code scanning.

## Pin by full commit SHA (and optional image digest)

Always pin the Action reference to a full 40-character commit SHA:

- Pin `spinnaker-wind/canton-dx@<40-char-commit-sha>` (never a floating branch or mutable tag).
- By default the Action runs `ghcr.io/spinnaker-wind/canton-dx:v0.4.0` and verifies that `cdx version` inside the container matches `0.4.0` exactly. For immutable image pinning, pass `digest` with the `sha256:...` index digest from the `v0.4.0` release notes. The Action refuses `:latest` and non-official registries.

## Host-user mode and permissions

The Action runs every container command in host-user mode (`docker --user "$(id -u):$(id -g)"`, refusing UID 0), stores the verified Daml SDK in a runner-owned private directory under `$RUNNER_TEMP/canton-dx-dpm` (created with mode `0700`; an existing `sdk-dir` is never chmodded and is refused with exit 4 unless it is a real directory owned by the runner user with no group or other permissions), and passes `docker -e HOME=/tmp` to `cdx test`. Because the container runs as the runner user, `.daml/dist/` and mode-`0600` JSON/JUnit/SARIF reports are owned by the runner user and readable by subsequent upload steps without changing checkout ownership.

## Minimal workflow (PR annotations + SARIF + JUnit)

```yaml
name: privacy-check
on:
  pull_request:

permissions:
  contents: read
  security-events: write

jobs:
  cdx-privacy:
    runs-on: ubuntu-24.04
    steps:
      - uses: actions/checkout@<full-commit-sha>

      - name: Run cdx privacy checks
        uses: spinnaker-wind/canton-dx@<full-commit-sha>
        with:
          scenario: scenarios/main.scenario.yaml
          # Optional: pin the GHCR image by index digest from the v0.4.0 release notes.
          # digest: sha256:...
          report: out/report.json
          junit: out/junit.xml
          sarif: out/results.sarif
          github-annotations: "true"

      - name: Upload SARIF to GitHub code scanning
        if: ${{ !cancelled() }}
        uses: github/codeql-action/upload-sarif@<full-commit-sha>
        with:
          sarif_file: out/results.sarif
```

The Action runs `canton-dx-sdk-setup` once into the runner-owned SDK directory, then executes `cdx test` inside the container with `docker --network none`. It exits with `cdx test`'s exact exit code (`1` on a failed assertion, `6` on an inconclusive result), so failed privacy checks fail the job automatically while the `if: ${{ !cancelled() }}` upload step still publishes the SARIF results.

## Composing with `peacefulstudio/canton-localnet`

If your repository already uses [`peacefulstudio/canton-localnet`](https://github.com/peacefulstudio/canton-localnet) to boot a Canton LocalNet for integration tests, keep the two checks focused on what each does best:

- Use `peacefulstudio/canton-localnet@<full-commit-sha>` (pinned by full commit SHA) for your LocalNet lifecycle and integration tests.
- Run `spinnaker-wind/canton-dx@<full-commit-sha>` as a separate job or step for deterministic per-party Daml visibility assertions, normalized JSON/JUnit/SARIF reports, and inline PR annotations. Because `cdx test` boots its own isolated loopback sandbox inside the container with `docker --network none`, it does not conflict with LocalNet ports or state.
