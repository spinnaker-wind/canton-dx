# How to run `cdx` in CI

**Who this is for / You will need.** You want your CI to run `cdx` scenarios and fail the build when a privacy assertion fails, a result is inconclusive, or the normalized report changes. You need a Linux x86-64 or Linux ARM64 runner, the pinned toolchain from the [installation guide](../installation.md) (dpm 1.1.3, Daml SDK 3.7.4, and JDK 21), and `cdx`, for example from the [v0.4.0 release](../installation.md#install-from-the-v040-release). Go is only needed to build `cdx` from source.

**Use this when:** you want the JSON report, the JUnit XML, and an optional golden comparison in one CI run, with the report kept as a build artifact even when the run fails.

## 1. Choose the output flags

`cdx test` accepts output flags that you can combine:

```text
usage: cdx test [FLAGS] SCENARIO
```

| Flag | What it does |
|---|---|
| `--report PATH` | Writes the normalized report (JSON) to `PATH`. A file already at `PATH` is replaced. |
| `--junit PATH` | Writes JUnit XML to `PATH`. It only adds a file: the exit code and the report stay the same. |
| `--sarif PATH` | Writes a SARIF 2.1.0 log (JSON) to `PATH` for GitHub code scanning. Passing runs emit zero results; the exit code and report stay the same. |
| `--github-annotations` | Emits escaped GitHub Actions `::error` / `::warning` workflow commands on stderr for failed or inconclusive assertions. |
| `--golden PATH` | Compares the normalized report with the committed golden at `PATH`, byte for byte. It never writes the golden. A difference is exit `1`, and the first changed lines are printed. |

The path rules are the same for `--report` and `--junit`:

- `PATH` must name a file in a directory that exists. A missing directory is exit `2`.
- `PATH` cannot contain a `..`, name a directory or a symbolic link, or be the scenario itself (exit `4`).
- `--junit` cannot be the `--report` or `--golden` file, and `--golden` cannot be the `--report` file (exit `4`).
- The output directory must be one that only you (or your CI job) can write to. Never take output paths from a scenario file. See [Output paths](../output-paths.md).

A scenario with `expect` blocks or invariants does not need a golden, because the assertions decide the exit code. A golden suits a scenario whose expected result is recorded as a whole report, as the corpus cases do.

## 2. Run a scenario with reports

From your project directory, create the output directory and run the scenario with both reports:

```sh illustrative
mkdir -p out
cdx test --report out/main.json --junit out/main.xml scenarios/main.scenario.yaml
echo "exit $?"
```

On the [vault example](../../examples/vault-starter-privacy/README.md) as it ships, the run exits `0`, and both files are written.

To also compare the run with a golden, add `--golden`. In a checkout of this repository, corpus case C-01 runs like this from the repository root:

```sh illustrative
cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

A match prints this line and exits `0`:

```text
cdx: test: the normalized report matches the golden file "corpus/c01-create-observers/c01-create-observers.normalized.golden.json"
```

If the report differs, the message lists the changed lines, with `-` for the golden and `+` for this run, and the command exits `1`. Review the difference before you update a golden: a changed report can be the privacy change your checks exist to catch.

## 3. Read the JUnit file

The JUnit XML has one test case per step, named by its step id, followed by one test case per assertion, named by its assertion id, such as `invariants[1].never`. A failed case carries `<failure type="fail">`, and an inconclusive case carries `<failure type="inconclusive">`.

In the mutated vault copy, where the line `observer funders` was added to `BorrowPosition`, the file records `tests="16" failures="1"`, and the failing case is:

```text
  <testcase classname="vault-starter-privacy" name="invariants[1].never">
    <failure type="fail" message="OBSERVED-PRESENT">OBSERVED-PRESENT</failure>
  </testcase>
```

Notice that the step lines of that run all still read `pass`. An invariant belongs to no single step, so the exit code and the report are what show the failure.

## 4. Let the exit code fail the job

`cdx test` already exits non-zero when something is wrong. Do not add `|| true` or `continue-on-error` to the step.

| Exit | Meaning | CI result |
|---|---|---|
| `0` | Every assertion passed and, if given, the golden matched. | pass |
| `1` | An assertion failed, or the golden differs. | fail |
| `2` | Environment problem: dpm, the JDK, the sandbox, or a report write failed; a `dpm build` could not start; or the Daml SDK is missing. | fail |
| `4` | Invalid input, including a bad output or golden path; or a `dpm build` that failed, for example because the Daml does not compile. | fail |
| `5` | Policy denied: a reader user holds more than `CanReadAs` for its own party. | fail |
| `6` | Inconclusive: at least one assertion was `inconclusive`. | fail |
| `10` | Internal error in `cdx`. | fail |

**SARIF and annotations do not replace the exit code.** `--sarif` and `--github-annotations` describe failed and inconclusive assertions, teardown failures, and a `--golden` mismatch (rule `cdx/GOLDEN-MISMATCH`). Other failures, such as an environment error before a report exists, may leave no SARIF result. Always fail the job on a non-zero exit code.

SARIF `artifactLocation.uri` values percent-encode each path segment, so a scenario file name with a space, `#`, `?`, or `%` stays unambiguous. Annotation `file=` paths are not percent-encoded.

Results point at the scenario line of the step, `expect` entry, or invariant named by the assertion id when `cdx` can find it by scanning the scenario text. `cdx` uses the scenario text it loaded at the start of the run, so editing the file during the run does not change these lines. A template matches only as a complete name. When it cannot, for example for `run.ledger-end`, a golden mismatch, or an unusual layout, the result points at line 1.

Exit `3` is not returned by `cdx test`. An unexpected ledger rejection is a failed assertion, exit `1`. There is no option to downgrade an inconclusive result. See [`cdx test` exit codes and precedence](../cdx-test-exit-codes.md).

## 5. A GitHub Actions workflow

This workflow runs on `ubuntu-24.04`, the runner this repository's own workflows use, and pins `actions/checkout` and `actions/upload-artifact` by commit. It installs `cdx` from the v0.4.0 release, so it needs no Go. It installs JDK 21 and checks its checksum. It then clones `canton-dx` at `v0.4.0` to run the `./ci.sh` steps that install and check dpm 1.1.3 and Daml SDK 3.7.4. Replace `path/to/your-daml-project` and the scenario path with your own project.

```yaml
name: cdx scenarios

on:
  push:
  pull_request:

jobs:
  scenarios:
    runs-on: ubuntu-24.04
    env:
      DPM_AUTO_INSTALL: "false"
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1

      - name: Install cdx 0.4.0 from the release
        run: |
          set -euo pipefail
          cd "$RUNNER_TEMP"
          base=https://github.com/spinnaker-wind/canton-dx/releases/download/v0.4.0
          curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSLO "$base/cdx_0.4.0_linux_amd64.tar.gz"
          curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSLO "$base/SHA256SUMS"
          sha256sum --check --ignore-missing SHA256SUMS
          tar -xzf cdx_0.4.0_linux_amd64.tar.gz
          mkdir -p "$HOME/.local/bin"
          cp cdx_0.4.0_linux_amd64/cdx "$HOME/.local/bin/cdx"
          echo "$HOME/.local/bin" >> "$GITHUB_PATH"
          ./cdx_0.4.0_linux_amd64/cdx version

      - name: Install JDK 21 (Eclipse Temurin 21.0.13.1+2)
        run: |
          set -euo pipefail
          cd "$RUNNER_TEMP"
          curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL -o jdk.tgz "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_linux_hotspot_21.0.13.1_2.tar.gz"
          echo "bb8a93f9ae6e7a693b2b721e85dbeff26ae1a77447985a8d7afcdd9c7cf6222e  jdk.tgz" | sha256sum -c -
          tar -xzf jdk.tgz
          echo "JAVA_HOME=$RUNNER_TEMP/jdk-21.0.13.1+2" >> "$GITHUB_ENV"
          echo "$RUNNER_TEMP/jdk-21.0.13.1+2/bin" >> "$GITHUB_PATH"

      - name: Install dpm 1.1.3 and Daml SDK 3.7.4 (digest-checked)
        run: |
          set -euo pipefail
          export CDX_TOOLS_DIR="$RUNNER_TEMP/cdx-tools"
          mkdir -p -m 700 "$CDX_TOOLS_DIR"
          git clone --depth 1 --branch v0.4.0 https://github.com/spinnaker-wind/canton-dx.git "$RUNNER_TEMP/canton-dx"
          cd "$RUNNER_TEMP/canton-dx"
          ./ci.sh dpm-cli
          export PATH="$CDX_TOOLS_DIR/dpm-1.1.3:$PATH"
          echo "$CDX_TOOLS_DIR/dpm-1.1.3" >> "$GITHUB_PATH"
          ./ci.sh sdk-precheck
          ./ci.sh sdk-install
          ./ci.sh sdk-precheck
          ./ci.sh sdk-postcheck

      - name: Run the scenario
        working-directory: path/to/your-daml-project
        run: |
          mkdir -p out
          cdx test --report out/main.json --junit out/main.xml scenarios/main.scenario.yaml

      - name: Upload the report and JUnit XML
        if: always()
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: cdx-report
          path: path/to/your-daml-project/out/
```

The `if: always()` keeps the files when the run fails, so you can read the report of a failing build. Keep `out/` out of version control.

## If it does not work

| You see | Cause and fix |
|---|---|
| Exit `2` and a report write message | The directory of `--report` or `--junit` does not exist. Add `mkdir -p out`. |
| Exit `4` naming the `--junit` path | It is the same file as `--report` or `--golden`, or it breaks a path rule. Use different files. |
| Exit `4` naming the golden | The golden is missing, empty, not a regular file, too large, or the same file as `--report`. |
| Exit `1` with changed lines | The normalized report differs from the golden. Write the report with `--report` and compare it with the golden. |
| Exit `2` mentioning dpm or Java | The pinned toolchain is missing or not on `PATH`. Check the [Installation guide](../installation.md). |

## Where to go next

- **Use fewer workflow steps:** [How to use the `cdx` GitHub Action](github-action.md).
- **Write the checks:** [How to test Daml contract visibility before shipping](test-daml-contract-visibility.md).
- **Debug a failing run:** [Tutorial 3: Debug a failing run](../tutorials/03-debug-a-failing-run.md).
- **Commands at a glance:** the [`cdx` cheat sheet](../reference/cheat-sheet.md).
