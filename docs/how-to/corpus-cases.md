# How to add a corpus case

**Who this is for:** a contributor adding a case to the conformance corpus.
**You will need:** a clone of this repository, `git`, `sed`, and the Go
toolchain pinned in [`tooling/versions.env`](../../tooling/versions.env). To
compile and test the Daml you also need the Daml package manager (`dpm`), the
Daml SDK and a JDK at the versions pinned in the same file.

**Use this when:** you want a new, small Daml model of one privacy situation
(who may see what) that the toolkit can check.

**Status of the build this page describes.** An item marked **Planned** depends
on work that has not landed. It is not true of the current build. Read it as a
plan, not as an instruction. No item on this page is marked Planned at the
moment. Numbers such as #89 are issue or pull request numbers in this
repository.

## Terms

- **Corpus case:** a directory under `corpus/` that holds one small Daml
  package, a Daml Script test for it, and a README. It models one situation,
  such as "a contract observer sees a create".
- **Daml Script:** Daml code that allocates parties and submits commands to a
  ledger, used here as a test.
- **Signatory:** a party that authorizes creating a contract. A signatory is
  informed when the contract is created and when it is archived.
- **Observer:** a party that may see a contract without authorizing it.
- **ACS (active contract set):** the contracts that exist and are not
  archived, as one party sees them.
- **Informee:** a party the ledger records as seeing one event. Daml Script
  can read the ACS but cannot read informees.
- **Scenario file:** a YAML file that tells `cdx test` which parties and steps
  to run against the compiled package.
- **DAR (Daml archive):** the compiled package, a `.dar` file that the build
  writes and the ledger loads.
- **Golden file:** a file holding the result a check must produce, compared
  byte for byte.

## Directory layout

The layout below shows every file a case can have. The first four files
are in every case. The three files marked optional are in every case today: all nine
cases (`c01`, `c02`, `c03`, `c04`, `c05`, `c09`, `c10`, `c11` and `c12`) have a scenario file and a golden. `<case>` is the directory name,
for example `c01-create-observers`: a lowercase case number, a dash, and a short
name.

```text
corpus/<case>/
  README.md                      what the case models and what each party sees
  daml.yaml                      package manifest read by dpm
  daml/<Module>.daml             the model: one or more templates
  daml/<Module>Test.daml         the Daml Script test
  <case>.scenario.yaml           the scenario file (optional; see below)
  <case>.normalized.golden.json  the expected report (optional; see below)
  <case>.golden.md               how the golden was written (optional)
```

The case README, `daml.yaml`, the model and the test are required. The
scenario file and the golden are optional; `c01-create-observers` is the model
for both.

The `name:` line in `daml.yaml` must equal the directory name. Check every case
at once:

```sh
for d in corpus/*/; do n=$(basename "$d"); w=$(sed -n 's/^name: *//p' "$d/daml.yaml"); [ "$n" = "$w" ] && echo "ok $n" || echo "MISMATCH $n $w"; done
```

Expected output: one `ok <case>` line per case and no `MISMATCH` line.

## Steps

Pick the case id and name first, then set a shell variable you can reuse:

```sh
# illustrative: not yet executed by the documentation snippet harness
CASE=c11-example-name
mkdir -p corpus/$CASE/daml
```

### 1. Write `daml.yaml`

Copy the manifest of an existing case, such as
[`corpus/c01-create-observers/daml.yaml`](../../corpus/c01-create-observers/daml.yaml),
and change the `name:` value and the comment on the first line. Keep
`sdk-version` equal to `SDK_VERSION` in
[`tooling/versions.env`](../../tooling/versions.env). The file today is:

```yaml
# Package manifest read by `dpm build` and `dpm test` for corpus case C-01.
sdk-version: 3.7.4
name: c01-create-observers
source: daml
version: 0.0.1
dependencies:
  - daml-prim
  - daml-stdlib
  - daml-script
build-options:
  - --target=2.3 # Pins Daml-LF 2.3 output for Canton 3.7.4.
```

The `name` and `version` lines decide the name of the DAR the build writes
(see "Scenario file and the `dars` entry").

### 2. Write the model

Put the template in `corpus/$CASE/daml/<Module>.daml`. Use
[`C01.daml`](../../corpus/c01-create-observers/daml/C01.daml) as the model. Each
file has:

- the licence header (two lines, copied from any existing file);
- a module comment with the case, its role, and the terms it uses;
- a comment on each template that names its signatories, its observers and who
  sees it on create, each with the reason;
- a `-- ^` comment on every field that gives its format, an example and its
  rule, in the way the existing fields do.

Keep each template as small as the situation allows. A case models one
visibility fact.

### 3. Write the Daml Script test

Put it in `corpus/$CASE/daml/<Module>Test.daml`. Use
[`C01Test.daml`](../../corpus/c01-create-observers/daml/C01Test.daml) as the model.
The test:

- allocates one party per role with `allocateParty`;
- runs the happy path and then checks, with `queryContractId` and `query`, which
  parties see the contract;
- checks one refusal for each rule the model is meant to enforce, with
  `submitMustFail`;
- has a comment on every variable, and a header that says what the test cannot
  check. Daml Script reads the ACS only, so the header of each test says that
  informee checks run elsewhere.

### 4. Write the case README

Put it in `corpus/$CASE/README.md`. Use
[`corpus/c01-create-observers/README.md`](../../corpus/c01-create-observers/README.md)
as the model. It has, in order:

1. a title, `# Corpus C-NN: <name>`;
2. one line saying what the case models and which SDK and Daml-LF target it
   uses;
3. a `Status:` line saying whether the package builds and its Daml Script test
   passes, and which CI steps check it. Today every README says that the
   package passes `dpm test` locally, that the `corpus-test` step runs
   `dpm build` and `dpm test` on it, and that the `corpus-golden` step runs
   `cdx test --golden` on it twice;
4. an "Expected Observed Visibility" table with one row per step and one column
   per party, and a last column that says which check covers each cell and
   which cells Daml Script cannot check;
5. a "Boundary and Negative Behavior" list with one bullet per refusal the test
   checks.

Pick the existing case whose situation is closest to yours and copy its README
table shape:

| Your case has | Copy | What to look at |
|---|---|---|
| a create that an observer can see | [C-01](../../corpus/c01-create-observers/README.md) | one row per step, one column per party |
| a choice that an observer can see | [C-02](../../corpus/c02-choice-observers/README.md) | one row for each of a consuming and a non-consuming choice |
| a choice that creates a contract inside itself | [C-03](../../corpus/c03-nested-create/README.md) | one row for the outer exercise and the nested create |
| a choice that archives one contract and creates another | [C-10](../../corpus/c10-propose-accept/README.md) | one row for the create and one for the consuming choice |
| a fetch by a party that is not a stakeholder | [C-04](../../corpus/c04-fetch-visibility/README.md), whose scenario file uses the `disclose` step key | the bold row 3: what Daml Script cannot check is marked "NOT tested in Script" |

In every table, a cell that only the ledger's informee records can confirm goes
in the last column as "checked later", never as a Daml Script result.

### 5. Write the scenario file (optional)

A scenario file lets `cdx test` run the case against a sandbox. Name it
`corpus/$CASE/$CASE.scenario.yaml` and keep it in the same directory as
`daml.yaml`. Use
[`c01-create-observers.scenario.yaml`](../../corpus/c01-create-observers/c01-create-observers.scenario.yaml)
as the model.

The loader accepts only these keys. It refuses everything else, including
`users`, `secrets` and a step's `user`, as unknown keys. It also reads `expect`
and `invariants` (see [scenario-format.md](../scenario-format.md)); since
`cdx test` evaluates them, and every corpus case carries
the expect blocks of the oracle table in
the maintainer design note on the `cdx test` runner and the corpus
(kept under `docs/internal/`), section 3. Each
evaluated assertion is one more entry in the golden's `assertions` list, after
the `<step>.fails` entries, written by hand from that table before any live run:

- at the top: `version` (the string `"1"` or the number 1), `name`, `dars`
  (a list, required), `parties`, `steps`, and `invariants` (not for a corpus
  scenario, see above);
- in a step: `id`, `actAs`, exactly one of `create` (`template`, `args`) or
  `exercise` (`contract`, `choice`, `args`), and, on an exercise step only, an
  optional `disclose` list (see "The C-04 `disclose` step key" below), and
  `expect` (not for a corpus scenario, see above).

How to name things in a step:

- A template is `"#<package name>:<Module>:<Template>"`, where the package name
  is the `name:` from `daml.yaml`. Example: `"#c01-create-observers:C01:ObservedNote"`.
- `$Alice` stands for the party declared as `Alice`.
- `$<step id>.created[<Module>:<Template>]` names the contract an earlier step
  created.

Because `cdx test` refuses `expect`, and with it `fails`, a case keeps its
negative checks in the Daml Script test. The scenario file runs the happy path
only.

### 6. Scenario file and the `dars` entry

The `dars` list holds the DAR the scenario needs. Three rules decide how the
entry works.

1. **The path starts at the project directory.** `cdx test` finds the project
   directory by starting in the scenario file's directory and walking up to the
   nearest directory that holds a `daml.yaml`. Every `dars` path is read from
   that directory, not from the scenario file's own directory and not from the
   repository root. In the corpus the scenario file sits next to `daml.yaml`, so
   the two are the same directory. On Unix the project directory and its
   `daml.yaml` must be owned by you and not writable by group or others, or
   `cdx test` refuses to use them.
2. **The DAR is a build output and is never committed.** `dpm build` writes it
   to `.daml/dist/<name>-<version>.dar`, using the `name` and `version` from
   `daml.yaml`. For C-01 that is `.daml/dist/c01-create-observers-0.0.1.dar`.
   The repository ignores `.daml/`. Check that your DAR path is ignored:

   ```sh
   git check-ignore -v corpus/$CASE/.daml/dist/$CASE-0.0.1.dar
   ```

   Expected output: one line that names the `.daml/` rule in `.gitignore`.
3. **`cdx test` builds first, then looks for the DAR.** It runs `dpm build` in
   the project directory, then checks that every `dars` path exists. If the
   build did not write the file, the command exits 4 and prints a line that
   starts `cdx: test: DAR "<path>" is missing after dpm build.` and tells you to
   check the path in the scenario file.

The C-01 scenario file carries a six-line comment about this, directly
above `version:`. Copy it unchanged:

```yaml
# The dars path is a dpm build output and is not committed.
# This scenario can be run only after a dpm build in this
# directory produces the archive at that path. If the archive
# is missing after the build, cdx reports that the DAR is
# missing after dpm build and tells you to check the path
# in this file.
```

Above that comment, add a short header that says what the scenario does, which
party is the outsider, and that the expected results live in the golden, which a
live run must match byte for byte (`cdx test --golden`).

### 7. Golden file (optional)

The golden is the expected normalized report for the scenario. Write the
expected per-party visibility down first, from the Daml model and the visibility
table in the case README. Then run `cdx test --report` once against a live
sandbox and compare that report with your expectation, line by line. Commit the
report as the golden only when it matches what you wrote down, and say in the
case's `<case>.golden.md` how you made it. C-03, C-04 and C-10 were recorded this
way; C-01 and C-02 were written by hand and are byte-matched by a live run. Never
record a golden from a run without that check, and never regenerate a golden to
make a failing run pass. No generator and no update flag is committed.
`cdx test --golden` is the compare, and a mismatch is exit 1.
[`c01-create-observers.golden.md`](../../corpus/c01-create-observers/c01-create-observers.golden.md)
records the method and the known gaps for C-01. Write the same note for a new
golden.

The corpus tests in `internal/scenario/corpus_test.go` read the layout in this
step: a `<case>.scenario.yaml` and a `<case>.normalized.golden.json` beside it,
for each case listed in `corpusCases` (today all five cases:
`c01-create-observers`, `c02-choice-observers`, `c03-nested-create`,
`c04-fetch-visibility` and `c10-propose-accept`). They check that the golden is a fixed point of
`WriteNormalized`, that its parties and step ids match the scenario file, and
that `daml.yaml` and the `dars` entry agree. When you add a case with these
files, add the case directory name to `corpusCases`.

## Check the result

1. Run the name check from "Directory layout". Every case prints `ok`.
2. Run the `git check-ignore` command from step 6. It names the `.daml/` rule.
3. Compile and test the package by hand:

   ```sh
   # illustrative: not yet executed by the documentation snippet harness
   cd corpus/$CASE && dpm build && dpm test
   ```

   Expected: both commands exit 0. CI runs `dpm build` and `dpm test` on each
   of the nine existing corpus packages in the `corpus-test` step
   (`./ci.sh corpus-test`, #89; see "How cases are run today"). That step runs
   only the nine cases named in `CORPUS_CASES` in `ci.sh`, so a new case is
   checked there only after it is added to that list. The exact output and the
   exit code of a failing Daml Script are not recorded on this page. Report
   what you see in the pull request.
4. If the case has a scenario file, run it. Build `cdx`, then run it from the
   repository root:

   ```sh
   # illustrative: not yet executed by the documentation snippet harness
   GOTOOLCHAIN=local go build -o cdx ./cmd/cdx
   ./cdx test corpus/$CASE/$CASE.scenario.yaml
   ```

   This needs Linux, `dpm` on your `PATH` (or `CDX_DPM` set to it) at a 1.1.x
   version, and a JDK. It builds the package, starts one local sandbox, runs
   the steps and stops the sandbox. Progress goes to standard error. Exit 0
   means every assertion passed and, when a report was asked for with
   `--report`, that the report was written. A report that cannot be
   written makes the command exit 2, or exit 4 when the report is over the
   size cap, even if every assertion passed. Add `--report out.json` to
   write the normalized report.

## If it does not work

| You see | Cause and fix |
|---|---|
| `cdx: test: DAR "<path>" is missing after dpm build. Check the DAR path in the scenario file; if the DAR belongs to another package, build that package first.` | The `dars` entry does not match what the build wrote. Compare it with `name` and `version` in `daml.yaml`; the file name is `<name>-<version>.dar` under `.daml/dist/`. The command exits 4. |
| `cdx: test: no daml.yaml found in "<dir>" or any directory above it. Run cdx test on a scenario inside a Daml project.` | The scenario file is outside a Daml project. Move it next to the case's `daml.yaml`. The command exits 4. |
| `cdx: test: dpm not found: it is not on PATH and CDX_DPM is not set. Install dpm 1.1.3, or set CDX_DPM to its path.` | `dpm` is not on your `PATH`, and `CDX_DPM` is not set. Install dpm 1.1.3, or set `CDX_DPM` to its path. The command exits 2. |
| `cdx: test: dpm version is not usable: "<path>" reports version "<version>"; cdx needs dpm 1.1.x. Install dpm 1.1.3, or set CDX_DPM to a 1.1.x dpm.` | The `dpm` that was found reports a version outside 1.1.x. Install dpm 1.1.3, or set `CDX_DPM` to a 1.1.x dpm. The command exits 2. |

Each row quotes one error line. After a line that exits 4, `cdx test` also
prints a blank line and the claims-scope footer, a paragraph that begins
`Scope:`. The lines that exit 2 have no footer.

## How cases are run today

| Way to run a case | Today |
|---|---|
| `dpm build` and `dpm test` in the case directory | You can run them by hand. CI runs them on every `corpus/*/` package in the `corpus-test` step (`./ci.sh corpus-test`, #89) and fails if a package does not build or has no passing test. |
| `cdx test <scenario file>` | The command exists and runs a scenario against a fresh local sandbox. CI runs it in two steps. The `scenario1-golden-twice` step runs C-01 twice, each time in a fresh sandbox, and checks that the two normalized reports are byte-identical; it runs only when its preconditions hold (`cdx test` is a command, `cdx test --help` lists `--report`, and the C-01 scenario file and golden exist), and otherwise it is skipped. That step compares its first report with the committed C-01 golden and prints the result, but it fails on a mismatch only when `CDX_E2_CMP_GOLDEN=1` is set, and CI does not set it. The `corpus-golden` step (`./ci.sh corpus-golden`) runs `cdx test --golden` twice for each of the nine cases, each run in a fresh sandbox, and fails if a run exits non-zero (exit 1 is a golden mismatch), if the two normalized reports differ, or if the report is not byte-equal to the case's golden. It then checks that no `dpm`, `canton` or `java` process was left running. |
| `go test ./...` | Runs the corpus tests in `internal/scenario/corpus_test.go`. They load the scenario files of all five cases (C-01, C-02, C-03, C-04 and C-10) and check their goldens. |
| A scenario file for C-04 | Built: `corpus/c04-fetch-visibility` and the `disclose` step key it uses. See "The C-04 `disclose` step key". |
| Per-party visibility in a `cdx test` report | `cdx test` observes every declared party and fills the report's `observed` and `diff` data. All nine corpus goldens are byte-matched by a live run with `cdx test --golden`, locally and in the `corpus-golden` CI step (the sandbox starts without authentication, see #151). |

The Daml Script test checks only the ACS part of the "Expected Observed
Visibility" tables in the case READMEs. The per-party events of a live run are
in the golden next to each scenario file.

## The C-04 `disclose` step key

**Loader: built.** `disclose` is a step key next to `id`, `actAs` and
`exercise`. It is optional and is allowed only on an exercise step. Its value is
a non-empty list of `$<step id>.created[<Module>:<Template>]` selectors, each
naming a contract an earlier step created:

```yaml
- id: read-target
  actAs: [Charlie]
  disclose:
    - $create-target.created[C04:Target]
  exercise:
    contract: $create-gate.created[C04:FetchGate]
    choice: ReadTarget
    args:
      targetCid: $create-target.created[C04:Target]
```

A malformed value (not a list, an empty list, a non-string entry, a selector
that does not parse, `$step.result`, or the key on a create step) fails to load
with a message that names the step and the line, and `cdx test` exits 4 before
it runs `dpm build`. A selector that names the step itself or a later step is
refused before boot as a dangling reference (exit 4). `disclose` is scenario
input only and never appears in the report.

**Runner: built.** The runner asks the ledger for the created-event blob of
each contract a later step discloses, keeps it in a run-private store, and sends
it as a disclosed contract on the exercise step. The blob is opaque: it is never
decoded, printed, or written to the report. A disclosed contract with no
captured blob stops the step before it is submitted. The caps below apply. The
rules below summarize the report schema contract.

- **The key** (comment 7532030133): "`disclose`, a step-level key next to `id`,
  `actAs` and `exercise`."
- **Which references it accepts** (comment 7533397761): "`disclose` accepts
  only `$step.created[...]`. `$step.result` is an exercise result string, not a
  contract id, so the loader refuses it with exit 4."
- **The caps** (comment 7533397761): "The caps (16 contracts per step, 256 KiB
  per blob, 512 KiB per step, 4 MiB per run) are acceptable. Over a cap is a
  hard failure, never truncation."

## Additional conformance cases

| Case | Directory | Runs in `corpus-golden` (expected exit) |
|---|---|---|
| C-05 divulgence | `corpus/c05-divulgence` | `c05-divulgence` (0) |
| C-09 multi-actAs | `corpus/c09-multi-actas` | `c09-multi-actas` (0) |
| C-11 mutation | `corpus/c11-mutation` | `c11-mutation` (0) and the failing twin `c11-mutation-mutant` (1) |
| C-12 any-party reader | `corpus/c12-any-party-reader` | `c12-any-party-reader` (0) and the same scenario with `--plant-any-party-reader Carol` (5, `OBSERVER-RIGHTS`, no report) |

A new run is added to `CORPUS_RUNS` in `ci.sh` as `<case dir>|<scenario name>|<expected exit>|<plant party>`. Every report of an exit 0 or 1 run is also checked by `go run ./internal/evaluate/checkreport <report>` (zero unexplained `CDX-W-DERIVED-MISMATCH`). `--plant-any-party-reader` is corpus fault injection only; see section 9 of the maintainer design note on the `cdx test` runner and the corpus, kept under `docs/internal/`.
