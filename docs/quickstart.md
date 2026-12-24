# Quickstart: run `cdx test` and `cdx matrix`

<!-- REVIEW RULE (do not delete this comment). Every `sh` and `text` fence in this
file is EXECUTED, verbatim, by .github/workflows/quickstart-verify.yml through
tooling/quickstart-run.sh, in a GitHub Actions job. Editing a fence is therefore editing
code that runs in CI, even though this file is not a protected path. A pull request that
changes any fence needs the same review as a change to tooling/quickstart-run.sh (a full
review of the exact head commit, as for a protected path). Prose and tables outside the
fences are ordinary documentation. The script stops if the set of fences changes shape,
but it does not stop a fence from changing what it runs. -->

**Who this is for / You will need.** A developer who has installed `cdx`,
for example from the [v0.1.3 release](installation.md#install-from-the-v013-release),
together with the pinned JDK 21, dpm 1.1.3 and Daml SDK 3.7.4 on Linux x86-64
([installation guide](installation.md)), and wants to run a scenario with
`cdx test`, compare the result with the committed golden file, and print the
visibility matrix with `cdx matrix`.

This quickstart uses the corpus cases, which are in the repository and not in
the release archive. Get a checkout first. The repository is public, so the
clone needs no GitHub account:

    git clone https://github.com/spinnaker-wind/canton-dx.git
    cd canton-dx
    git checkout v0.1.3

The commands below are run from the root of that checkout with `cdx` on your `PATH` (either from the release archive or from the source build in the [installation guide](installation.md)).

## 1. Run a scenario and compare it with the golden

Each directory under `corpus/` holds a small Daml package, a scenario file and
a normalized golden. Run C-01:

```sh
cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
echo $?
```

`cdx test` builds the Daml package, starts one local sandbox, runs the steps,
stops the sandbox, and compares the normalized report with the golden, byte for
byte. Progress goes to standard error: after the run, one line per step (`pass`,
`fail`, `inconclusive` or `skipped`) and one line with the counts. A match
prints:

```text
cdx: test: step "create-note": pass
cdx: test: 1 step(s): 1 pass, 0 fail, 0 inconclusive, 0 skipped
cdx: test: the normalized report matches the golden file "corpus/c01-create-observers/c01-create-observers.normalized.golden.json"
```

and `echo $?` prints `0`. One run takes about 30 seconds. The same command
works for the other eight cases: `c02-choice-observers`, `c03-nested-create`,
`c04-fetch-visibility`, `c05-divulgence`, `c09-multi-actas`,
`c10-propose-accept`, `c11-mutation` and `c12-any-party-reader`.

To keep the report as a file, add `--report`:

```sh
mkdir -p out
cdx test --report out/c01.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

The directory of the report path must exist. `out/` is not committed.

For a JUnit XML file with one test case per step, named by its step id, followed
by one test case per assertion, named by its assertion id, add
`--junit out/c01.xml`. It follows the same path rules as `--report` and changes
neither the exit code nor the report.

## 2. Print the visibility matrix

`cdx matrix` runs the same scenario the same way, but instead of checking the
assertions it prints who saw what: one table per step, one row per template, one
column per party. Run it on C-01:

```sh
cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml
echo $?
```

Standard output is exactly the committed golden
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

and `echo $?` prints `0`. A cell is `visible`, `not visible`, or
`inconclusive (<reason>)`; an inconclusive cell is never shown as `not visible`.
A cell marked `*` is one where the observed read and the derived ledger model
disagree (`CDX-W-DERIVED-MISMATCH`); an unexplained one makes the command exit 1.
Add `--derived` to see the derived view (`witness`, `non-witness`,
`unavailable`, `ambiguous`). The full reference is [cdx-matrix.md](cdx-matrix.md).

## 3. Optional: dry-run one step without committing it

Once step 1 works, you can ask the ledger what one step would do without committing it. Run `cdx dry-run` with the same scenario file and the id of one of its steps after `--step`, for example:

    cdx dry-run --step create-note corpus/c01-create-observers/c01-create-observers.scenario.yaml

 cdx boots its own throw-away sandbox, runs the steps before that one, and prepares that step only: it prints the interpreted transaction tree, the parties whose authority the step needs, and the cost estimation, then stops the sandbox. Nothing is executed or submitted, and the ledger end is checked before and after. Exit 0 means the ledger answered, even if it rejected the step. See [cdx-dry-run.md](cdx-dry-run.md) for every option and exit code.

## 4. What the exit code means

| Exit code | Meaning |
|---|---|
| 0 | every assertion passed and, if `--golden` was given, the report matched |
| 1 | an assertion failed, or the report differs from the golden (`cdx matrix`: an unexplained observed/derived disagreement) |
| 2 | an environment problem, such as dpm, Java or the pinned Daml SDK missing (`SDK_NOT_INSTALLED`, whatever the working directory), a `dpm build` that could not start, or a sandbox that did not stop cleanly |
| 4 | invalid input: the command line, the scenario file or a path, or a `dpm build` that failed, for example because your Daml does not compile |
| 5 | policy denied: a reader user holds more than `CanReadAs` for its own party (corpus C-12) |
| 6 | inconclusive: the ledger answer could not be trusted (`cdx matrix`: a cell is inconclusive) |
| 10 | internal error: a bug in `cdx` itself |

The full table, the precedence and the order of the checks are in
[cdx-test-exit-codes.md](cdx-test-exit-codes.md).

## If it does not work

| You see | Cause and fix |
|---|---|
| `DPM_REGISTRY must be europe-docker.pkg.dev/da-images/public` | `DPM_REGISTRY` is set to a different value. Export it as in [installation.md](installation.md) step 4, or unset it. |
| `java` is not found, or dpm fails at start | [installation.md](installation.md) step 3 or 5 is missing: check `java -version`, that `$JAVA_HOME/bin` is on `PATH`, and that `$CDX_TOOLS_DIR/dpm-1.1.3` is on `PATH`. |
| `cdx: test: scenario: unknown YAML key: "actAS"; allowed keys here: id, actAs, create, exercise, disclose, expect; line 7` | The scenario file has a key, here `actAS`, that the format does not allow at that position. The message names the key, lists the keys allowed there, and gives the line. See [scenario-format.md](scenario-format.md). |
| The report does not match the golden (exit 1) | The message lists the changed lines, with `-` for the golden and `+` for this run. |
