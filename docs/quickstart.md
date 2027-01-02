# Quickstart: run `cdx test`, `cdx matrix`, and `cdx dry-run`

<!-- REVIEW RULE (do not delete this comment). Every `sh` and `text` fence in this
file is EXECUTED, verbatim, by .github/workflows/quickstart-verify.yml through
tooling/quickstart-run.sh, in a GitHub Actions job. Editing a fence is therefore editing
code that runs in CI, even though this file is not a protected path. A pull request that
changes any fence needs the same review as a change to tooling/quickstart-run.sh (a full
review of the exact head commit, as for a protected path). Prose and tables outside the
fences are ordinary documentation. The script stops if the set of fences changes shape,
but it does not stop a fence from changing what it runs. -->

**Who this is for / You will need.** A developer who wants a first green run
of `cdx test`, `cdx matrix`, and `cdx dry-run`. You need `cdx` installed (for
example from the [v0.4.0 release](installation.md#install-from-the-v040-release))
and the Linux x86-64 or Linux ARM64 toolchain from [Installation](installation.md): JDK 21,
dpm 1.1.3, and Daml SDK 3.7.4. The toolchain install in
[Installation](installation.md#4-install-dpm-and-the-daml-sdk) needs a clone of
the repository, because it uses `./ci.sh`. After that, steps 1–3 run in any
empty directory without a repository checkout.

## 1. Create a starter project and run `cdx test`

From any empty directory, scaffold the `multi-party` starter project and run
its privacy scenario:

```sh
cdx new --template multi-party demo
cd demo
cdx test scenarios/main.scenario.yaml
echo $?
```

`cdx test` builds the Daml package, boots one throwaway local sandbox, runs
the steps (`create-proposal` and `accept`), checks every visibility and
authorizer assertion, and stops the sandbox. Progress goes to standard error:
one line per step (`pass`, `fail`, `inconclusive`, or `skipped`) and one
summary line with the counts:

```text
cdx: test: step "create-proposal": pass
cdx: test: step "accept": pass
cdx: test: 2 step(s): 2 pass, 0 fail, 0 inconclusive, 0 skipped
```

and `echo $?` prints `0`. One run takes about 30 seconds.

To save the structured JSON report, add `--report`:

```sh
mkdir -p out
cdx test --report out/demo.json scenarios/main.scenario.yaml
```

The directory of the report path must exist. For a JUnit XML report with one
test case per step followed by one test case per assertion, add
`--junit out/demo.xml`. It follows the same path rules as `--report` and
changes neither the exit code nor the JSON report.

## 2. Print the visibility matrix

`cdx matrix` runs the same scenario the same way, but instead of checking
assertions it prints who saw what: one table per step, one row per template,
one column per party. From inside `demo/`:

```sh
cdx matrix scenarios/main.scenario.yaml
echo $?
```

Standard output is:

```text
cdx matrix: "demo": observed view

step "create-proposal": committed
  template       Alice    Bob      Carol
  Main:Proposal  visible  visible  not visible

step "accept": committed
  template        Alice    Bob      Carol
  Main:Agreement  visible  visible  not visible
  Main:Proposal   visible  visible  not visible

cells: 9 (6 visible, 3 not visible, 0 inconclusive)
disagreements: none

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

and `echo $?` prints `0`. A cell is `visible`, `not visible`, or
`inconclusive (<reason>)`; an inconclusive cell is never shown as `not visible`.
A cell marked `*` is one where the observed read and the [derived ledger model](concepts/how-cdx-decides-visibility.md)
disagree (`CDX-W-DERIVED-MISMATCH`); an unexplained disagreement (one not accounted for by a documented ledger-model exception) makes the command exit 1.
Add `--derived` to see the derived view (`witness`, `non-witness`,
`unavailable`, `ambiguous`). See the [cdx matrix reference](cdx-matrix.md) for
every option.

## 3. Dry-run one step without committing it

You can ask the ledger what one step would do without committing it. From
inside `demo/`, run `cdx dry-run` with the scenario file and the step `id`:

```sh
cdx dry-run --step create-proposal scenarios/main.scenario.yaml
echo $?
```

`cdx` boots its own throwaway sandbox, runs any steps before that one, and
prepares `create-proposal` only: it prints the interpreted transaction tree,
the parties whose authority the step needs, and a cost estimate, then stops
the sandbox. Nothing is executed or submitted, and `cdx` checks the ledger's
latest offset ([ledger end](reference/glossary.md#ledger-end)) before and after
to confirm nothing was written. Exit 0 means the ledger answered, even if it rejected the
step. See the [cdx dry-run reference](cdx-dry-run.md) for every option and exit
code.

## 4. Run the conformance corpus (requires a repository checkout)

The conformance corpus cases live in the `canton-dx` repository and are not
included in the release archive. If you want to run the corpus cases and compare
against the expected-output ([golden](reference/glossary.md#golden-file)) files committed in the repository, clone the repository at the release tag first (no
GitHub account is needed):

    git clone https://github.com/spinnaker-wind/canton-dx.git
    cd canton-dx
    git checkout v0.4.0

From the root of that checkout with `cdx` on your `PATH`, run case C-01 and
compare with its committed normalized golden:

```sh
cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
echo $?
```

A match prints on standard error:

```text
cdx: test: step "create-note": pass
cdx: test: 1 step(s): 1 pass, 0 fail, 0 inconclusive, 0 skipped
cdx: test: the normalized report matches the golden file "corpus/c01-create-observers/c01-create-observers.normalized.golden.json"
```

and `echo $?` prints `0`. The same command, with the case name changed in both paths, works for the other eight corpus
cases: `c02-choice-observers`, `c03-nested-create`, `c04-fetch-visibility`,
`c05-divulgence`, `c09-multi-actas`, `c10-propose-accept`, `c11-mutation`,
and `c12-any-party-reader`.

To keep the C-01 report as a file:

```sh
mkdir -p out
cdx test --report out/c01.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

To print C-01's visibility matrix:

```sh
cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml
echo $?
```

Standard output is byte-identical to the committed golden
`corpus/c01-create-observers/c01-create-observers.matrix.golden.txt`:

```text
cdx matrix: "c01-create-observers": observed view

step "create-note": committed
  template          Alice    Bob      Carol
  C01:ObservedNote  visible  visible  not visible

cells: 3 (2 visible, 1 not visible, 0 inconclusive)
disagreements: none

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## 5. What the exit code means

| Exit code | Meaning |
|---|---|
| 0 | every assertion passed and, if `--golden` was given, the report matched |
| 1 | an assertion failed, or the report differs from the golden (`cdx matrix`: an unexplained observed/derived disagreement) |
| 2 | an environment problem: dpm, Java, or the pinned Daml SDK missing (`SDK_NOT_INSTALLED`; this is exit 2 in any directory), a `dpm build` that could not start, or a sandbox that did not stop cleanly |
| 4 | invalid input: the command line, the scenario file or a path, or a `dpm build` that failed, for example because your Daml does not compile |
| 5 | policy denied: a reader user holds more than `CanReadAs` for its own party (corpus C-12) |
| 6 | inconclusive: the ledger answer could not be trusted (`cdx matrix`: a cell is inconclusive) |
| 10 | internal error: a bug in `cdx` itself |

The full table, precedence, and check order are in
[cdx test exit codes](cdx-test-exit-codes.md).

## If it does not work

| You see | Cause and fix |
|---|---|
| `DPM_REGISTRY must be europe-docker.pkg.dev/da-images/public` | `DPM_REGISTRY` is set to a different value. Export it as in [Installation](installation.md#4-install-dpm-and-the-daml-sdk) step 4, or unset it. |
| `java` is not found, or dpm fails at start | [Installation](installation.md) step 3 or 5 is missing: check `java -version`, that `$JAVA_HOME/bin` is on `PATH`, and that `$CDX_TOOLS_DIR/dpm-1.1.3` is on `PATH`. |
| `cdx: test: scenario: unknown YAML key: "actAS"; allowed keys here: id, actAs, create, exercise, disclose, expect; line 7` | The scenario file has a key, here `actAS`, that the format does not allow at that position. The message names the key, lists the keys allowed there, and gives the line. See [Scenario file format](scenario-format.md). |
| The report does not match the golden (exit 1) | The message lists the changed lines, with `-` for the golden and `+` for this run. |

## Next

Continue to [Tutorial 1: Run your first scenario](tutorials/01-first-privacy-scenario.md) to add invariants and test a failing run.
