# Cookbook

The cookbook is a set of short recipes for common `cdx` tasks. Each recipe gives the command or YAML to use, the result to expect, and the one caveat that matters, so you can find an answer without reading a whole guide.

Recipes that run a scenario need `cdx` on Linux x86-64 or Linux ARM64 (for example the [v0.4.0 release binary](installation.md#install-from-the-v040-release)) and the pinned tools from the [Installation guide](installation.md) (`dpm` 1.1.3, Daml SDK 3.7.4, and JDK 21). CI on native `linux/arm64` runners runs the Go tests, a smoke test of the release binary, and live sandbox checks.

Several recipes use the `corpus/` and `examples/` directories, which are in the repository and not in the release archive. Unless a recipe says otherwise, the commands assume you are in the root of a checkout of the repository and that `cdx` is on your `PATH`:

```sh illustrative
git clone https://github.com/spinnaker-wind/canton-dx.git
cd canton-dx
git checkout v0.4.0
```

## Contents

| Category | Recipe |
|---|---|
| [1. Starting and running scenarios](#1-starting-and-running-scenarios) | [Build `cdx` and print the version](#build-cdx-and-print-the-version) · [Scaffold a project with `cdx new`](#scaffold-a-project-with-cdx-new) · [Run a scenario and read the per-step result](#run-a-scenario-and-read-the-per-step-result) · [Check a scenario file in your editor](#check-a-scenario-file-in-your-editor) · [Add a corpus case](#add-a-corpus-case) |
| [2. Checking visibility and invariants](#2-checking-visibility-and-invariants) | [Print the observed visibility matrix](#print-the-observed-visibility-matrix) · [Print the derived visibility matrix](#print-the-derived-visibility-matrix) · [Assert that a party does not see a template at one step](#assert-that-a-party-does-not-see-a-template-at-one-step) · [Assert that a party never sees a template](#assert-that-a-party-never-sees-a-template) · [Check authorizers with `exactly` or `includes`](#check-authorizers-with-exactly-or-includes) · [Expect a step to fail with a category](#expect-a-step-to-fail-with-a-category) · [Disclose a contract explicitly](#disclose-a-contract-explicitly) · [Check divulgence through a consuming choice](#check-divulgence-through-a-consuming-choice) · [Prove a check can fail with a mutation twin](#prove-a-check-can-fail-with-a-mutation-twin) |
| [3. Debugging, dry-runs, and error lookup](#3-debugging-dry-runs-and-error-lookup) | [Explain a ledger error code](#explain-a-ledger-error-code) · [Preview one scenario step](#preview-one-scenario-step) · [Prepare one command without a scenario](#prepare-one-command-without-a-scenario) |
| [4. CI, reports, goldens, and MCP](#4-ci-reports-goldens-and-mcp) | [Save the JSON report with `--report`](#save-the-json-report-with---report) · [Compare a run with a golden](#compare-a-run-with-a-golden) · [Write JUnit XML with `--junit`](#write-junit-xml-with---junit) · [Use exit codes in CI](#use-exit-codes-in-ci) · [Read a report safely](#read-a-report-safely) · [Connect an agent to `cdx mcp`](#connect-an-agent-to-cdx-mcp) · [Restrict `cdx mcp` with a policy file](#restrict-cdx-mcp-with-a-policy-file) |

## 1. Starting and running scenarios

### Build `cdx` and print the version

If you installed `cdx` from the [v0.4.0 release](installation.md#install-from-the-v040-release), skip the build: `cdx version` prints `cdx 0.4.0 (sdk pin 3.7.4, dpm pin 1.1.3)`, and the JSON output shows `"0.4.0"`. To build from source, go to the repository root and run:

```sh illustrative
GOTOOLCHAIN=local go build -o cdx ./cmd/cdx
cdx version
cdx version --format json
```

`cdx version` prints one line, and `--format json` prints the same fields as JSON:

```text
cdx 0.0.0-dev (sdk pin 3.7.4, dpm pin 1.1.3)
```

```json
{
  "cdx": "0.0.0-dev",
  "sdkPinned": "3.7.4",
  "dpmPinned": "1.1.3"
}
```

Notice that the SDK and `dpm` values are the pins this build targets, not a check that those tools are installed. `cdx help` lists every command with the exit-code table, and `cdx help <command>` prints the help for one command.

### Scaffold a project with `cdx new`

`cdx new` writes a new Daml project from a template built into `cdx`:

```sh illustrative
cdx new my-project
cdx new --template multi-party my-workflow
```

`basic` is the default template. `multi-party` writes a propose-accept workflow with a third party that must see nothing. The command exits `0` when the project is created, and `4` when the name is invalid or already exists; in that case it changes nothing.

The name is also the Daml package name. It is 1 to 64 characters of lowercase letters, digits, and single hyphens; it starts with a letter, and every part after a hyphen must start with a letter. `--no-git` is accepted and ignored, because `cdx new` never runs git. [Tutorial 1](tutorials/01-first-privacy-scenario.md) walks through the generated project, and [How to start a Daml project with `cdx new`](how-to/new-project.md) has the details.

### Run a scenario and read the per-step result

`cdx test` builds the Daml project that holds the scenario, starts a fresh local sandbox, runs the steps, and exits with the result:

```sh illustrative
cdx test corpus/c01-create-observers/c01-create-observers.scenario.yaml
echo "exit $?"
```

Standard error shows one line per step (`pass`, `fail`, `inconclusive`, or `skipped`) and a count line. For corpus case C-01, the run exits `0`:

```text
cdx: test: step "create-note": pass
cdx: test: 1 step(s): 1 pass, 0 fail, 0 inconclusive, 0 skipped
```

A step line reflects only the step's execution status and its two built-in runner assertions (`<id>.fails` and `<id>.observe`). Step `expect.*` assertions and top-level `invariants` are not folded into step lines, so every step line can still read `pass` while the run exits `1` or `6`. Read the exit code, and save the report ([Save the JSON report](#save-the-json-report-with---report)) to see the assertion ids. See [The step summary lines](cdx-test-exit-codes.md#the-step-summary-lines).

### Check a scenario file in your editor

Put this line first in the scenario file, with the path pointing to the schema relative to the file:

```yaml
# yaml-language-server: $schema=../../schemas/scenario.v1.json
```

An editor that supports the YAML language server can then flag unknown keys and wrong shapes while you type. The strict loader in `cdx` is still the authority, because it enforces rules the schema cannot express, such as selectors that name a later step. See [Scenario file format](scenario-format.md).

### Add a corpus case

The corpus under `corpus/` holds small Daml projects, each with a scenario and a golden file, that pin down one visibility behavior. To add a case, follow [How to add a corpus case](how-to/corpus-cases.md), which covers the directory layout, `daml.yaml`, the model, the Daml Script test, the scenario and its `dars` entry, and the golden.

`./ci.sh corpus-golden` runs the cases named in `CORPUS_CASES` in `ci.sh`, so a new case also has to be added there.

## 2. Checking visibility and invariants

### Print the observed visibility matrix

`cdx matrix` runs the scenario and prints, for each step, which parties saw which templates:

```sh illustrative
cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

The output goes to standard output and matches the committed golden `corpus/c01-create-observers/c01-create-observers.matrix.golden.txt`:

```text
cdx matrix: "c01-create-observers": observed view

step "create-note": committed
  template          Alice    Bob      Carol
  C01:ObservedNote  visible  visible  not visible

cells: 3 (2 visible, 1 not visible, 0 inconclusive)
disagreements: none
```

(The output ends with the scope sentence that `cdx` prints after every matrix.) Notice Carol's column: she is not an observer of the note, so her cell reads `not visible`. `cdx matrix` does not evaluate `expect` blocks or invariants; use `cdx test` for assertions.

### Print the derived visibility matrix

`--derived` prints the ledger-model view instead, with `witness` and `non-witness` in place of `visible` and `not visible`:

```sh illustrative
cdx matrix --derived corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

The output matches the committed golden `corpus/c01-create-observers/c01-create-observers.matrix-derived.golden.txt`:

```text
cdx matrix: "c01-create-observers": derived view

step "create-note": committed
  template          Alice    Bob      Carol
  C01:ObservedNote  witness  witness  non-witness

cells: 3 (2 visible, 1 not visible, 0 inconclusive)
disagreements: none
```

(The output ends with the scope sentence that `cdx` prints after every matrix.)

The exit code means the same as for the observed view. A cell marked `*` is a disagreement between the two views. [How `cdx` decides visibility](concepts/how-cdx-decides-visibility.md) explains both views.

### Assert that a party does not see a template at one step

In a step's `expect`, list the templates a party must not see after that step:

```yaml
    expect:
      not_visible:
        Carol:
          - "C01:ObservedNote"
```

The assertion id is `<step>.expect.not_visible[Carol][C01:ObservedNote]`. It passes only when the template is absent from a complete read of the party's stream and the ledger model says the party is not a witness. If the read and the model disagree, the result is inconclusive and the run exits `6`. Corpus case C-01 asserts `not_visible` for Carol and exits `0`. See [Scenario file format](scenario-format.md#expect).

### Assert that a party never sees a template

At the top level of the scenario, add an invariant:

```yaml
invariants:
  - never:
      party: Funder
      sees: "Main:BorrowPosition"
```

The report names the rule `invariants[<n>].never`, by its position in the list, starting at `0`. The `vault-starter-privacy` main scenario has two such rules, and both pass when the example runs as it ships.

`never` is scoped to a template across the whole scenario. It is checked at every committed step, and it cannot be narrowed to one step or to one owner's contracts of that template. Use `not_visible` on a step when you mean one step.

### Check authorizers with `exactly` or `includes`

An `authorizers` block checks whose authority the step's root action requires:

```yaml
      authorizers:
        exactly:
          - Alice
```

`exactly` requires the root authorizer set to equal the list, and `includes` requires it to contain the list. For a create, the set is its signatories; for an exercise, its acting parties. Corpus case `c09-multi-actas` uses both. Give one of the two, not both. (Note: `authorizers.minimalActAs: true` is refused with exit `4`, so use `exactly` or `includes`.)

### Expect a step to fail with a category

To check that the ledger rejects a step, give the step `fails` with the category you expect:

```yaml
    expect:
      fails:
        category: not_found
```

This is the `use-without-disclosure` step of corpus case `c05-divulgence`. The schema accepts `authorization`, `contention`, `not_found`, or `interpretation`, and `fails` must be the only key of its `expect`.

`cdx test` maps the ledger rejection code to a category using a fixed table (see [Troubleshooting: Ledger error codes](troubleshooting.md#5-ledger-error-codes)), including `LOCAL_VERDICT_LOCKED_CONTRACTS` (`contention`), `CONTRACT_NOT_FOUND` (`not_found`), `CONTRACT_NOT_ACTIVE` (`interpretation`), and `DAML_AUTHORIZATION_ERROR` (`authorization`). Some failures, such as `DAML_FAILURE` from a failed `assertMsg`, are not counted as ledger rejections at all: the report then marks the runner's `<step>.fails` assertion inconclusive (quoting `code=DAML_FAILURE`), marks your `<step>.expect.fails` assertion inconclusive with `STEP-NOT-RUN`, and exits `6`. Use `expect.fails` for rejections whose code maps, such as `CONTRACT_NOT_FOUND` (`not_found`) or `DAML_AUTHORIZATION_ERROR` (`authorization`).

### Disclose a contract explicitly

An exercise step can hand the acting party a contract it cannot see on its own:

```yaml
  - id: read-target
    actAs:
      - Charlie
    disclose:
      - "$create-target.created[C04:Target]"
    exercise:
      contract: "$create-gate.created[C04:FetchGate]"
      choice: ReadTarget
      args:
        targetCid: "$create-target.created[C04:Target]"
```

Corpus case `c04-fetch-visibility` uses this step and exits `0` with its three steps `pass`. `disclose` is allowed only on an exercise step, and each entry must name a contract an earlier step created. When one step creates several contracts of the same template, `$<step>.created[<Module>:<Template>]#N` picks one of them by index. A malformed `disclose` is exit `4`. See [the C-04 `disclose` step key](how-to/corpus-cases.md#the-c-04-disclose-step-key).

### Check divulgence through a consuming choice

The vault example includes a scenario where the funder is informed of a consuming exercise, and so witnesses a nested create without being a stakeholder. From the example directory, run it:

```sh illustrative
cd examples/vault-starter-privacy
cdx test scenarios/divulgence.scenario.yaml
echo "exit $?"
```

`divulgence.scenario.yaml` exits `0` with both steps `pass`. Its twin, `scenarios/divulgence-never-twin.scenario.yaml`, asserts that the funder never sees the nested `Divulgence:DivulgedPosition`, and exits `1`. In the twin, both step lines still read `pass`, because the failing assertion is the invariant `invariants[0].never`, with reason `OBSERVED-PRESENT`, which you find in the report.

### Prove a check can fail with a mutation twin

A mutation twin is a copy of a project with one privacy-breaking edit, used to show that a check really fails when it should. From the repository root, change into `examples/vault-starter-privacy`, make the copy, and run it:

```sh illustrative
cd examples/vault-starter-privacy
work="$(mktemp -d)"
./mutate.sh "$work/mutant"
(cd "$work/mutant" && cdx test scenarios/main.scenario.yaml; echo "exit $?")
```

Here `cdx` must be on your `PATH`, because `mktemp -d` puts the copy in a temporary directory; otherwise call the binary by its absolute path. `mutate.sh` exits `0` and prints `mutate.sh: wrote` followed by the path. The mutated run exits exactly `1`, and its report names `invariants[1].never` as the one failure, with `OBSERVED-PRESENT` at step `borrow`. All four step lines still read `pass`.

Exit `4` is a Daml compile error (and exit `2` is an environment error such as a missing `dpm` or Daml SDK); neither counts as the mutation being caught. Corpus case `c11-mutation` has a second kind of twin: a mutant scenario that adds Carol to the `watchers` list. [Tutorial 2: Catch a privacy leak](tutorials/02-catch-a-privacy-leak.md) walks through the vault mutation.

## 3. Debugging, dry-runs, and error lookup

### Explain a ledger error code

`cdx explain` looks up a Canton or Daml ledger error code in the catalog built into `cdx`, without contacting a ledger or a network:

```sh illustrative
cdx explain CONTRACT_NOT_FOUND
echo "exit $?"
```

The argument can be a code, a file with a saved error body or a log line, or `-` for standard input. A well-formed code that the catalog does not hold, such as `NOT_A_REAL_CODE`, is reported as unknown, and the command still exits `0`. `cdx explain` explains ledger error codes only, not failed privacy assertions; those carry a `cdx` reason code, such as `OBSERVED-PRESENT`, in the report. See [How to explain a ledger error](how-to/explain-an-error.md).

`cdx explain` stays an offline catalog of Canton and Daml ledger error codes. It does not replay a transaction or show the values inside it. For witness explanations, use the separate `dpm trace` plugin; see [Using `dpm trace` next to `cdx`](dpm-trace-interop.md). A value-level transaction debugger, `dpm debug`, is proposed in [Canton Dev Fund proposal 1387](https://github.com/canton-foundation/canton-dev-fund/pull/1387). It is not part of the pinned `dpm` 1.1.3 toolchain, and `cdx` does not include a value-level debugger.

### Preview one scenario step

`cdx dry-run` prepares one scenario step without committing it. The steps before it run for real on a throwaway sandbox:

```sh illustrative
cdx dry-run corpus/c02-choice-observers/c02-choice-observers.scenario.yaml --step ping
echo "exit $?"
```

The output starts like this:

```text
dry-run (scenario step ping): interpretable
act as: [Alice]
prepared transaction: decoded, hash not verified
required authorizers (root actions): [Alice]
```

If an earlier step fails, the dry run stops with exit `4` (exit `2` when the ledger never answered). An earlier step that is expected to fail, with `expect.fails`, still counts as a failed setup step, so do not preview a step that comes after an `expect.fails` step. See [How to dry-run one scenario step](how-to/dry-run-a-step.md).

### Prepare one command without a scenario

The ad-hoc form prepares one command against a built project. From a built `basic` template project named `app` (`cdx new --template basic app && cd app && dpm build`, which writes `.daml/dist/app-0.0.1.dar`):

```sh illustrative
cdx dry-run --dar .daml/dist/app-0.0.1.dar --act-as Alice --party Bob \
  --create '#app:Main:Note' --args '{"owner":"$Alice","reader":"$Bob","label":"hi"}'
```

In `--args`, a string `"$Name"` is replaced by the ledger id of party `Name`. On a fresh sandbox no contract exists, so an ad-hoc `--exercise` normally gets a rejection, which is still an answer and exits `0`. With `--expect-success`, a rejection exits `3` instead.

The JSON output (`--format json`) writes each `templateId` with the package id, so it changes when the package is rebuilt. Compare the `normalized` view between runs rather than keeping a JSON golden, and when the compiled package (the `.dar` file) changes, check whether only package ids differ.

## 4. CI, reports, goldens, and MCP

### Save the JSON report with `--report`

`--report` writes the normalized report, in which ledger ids become stable symbols:

```sh illustrative
mkdir -p out
cdx test --report out/c01.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

The report's `assertions` list names each assertion by id, with `outcome` and, when the outcome is not `pass`, `reason`. The directory of the path must exist; a missing one is exit `2`. It must also be trusted. See [Output paths](output-paths.md).

### Compare a run with a golden

`--golden` runs the scenario and compares the normalized report with a committed golden, byte for byte:

```sh illustrative
cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json \
  corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

A match prints this line and exits `0`:

```text
cdx: test: step "create-note": pass
cdx: test: 1 step(s): 1 pass, 0 fail, 0 inconclusive, 0 skipped
cdx: test: the normalized report matches the golden file "corpus/c01-create-observers/c01-create-observers.normalized.golden.json"
```

The golden is never written. A difference is exit `1`, and the first changed lines are printed. A golden file that does not exist is refused before the run, with exit `4`.

### Write JUnit XML with `--junit`

`--junit` adds a JUnit XML file that CI systems can show as test results:

```sh illustrative
mkdir -p out
cdx test --junit out/c01.xml corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

The XML has one test case per step, named by its step id, followed by one test case per assertion, named by its assertion id. For C-01, that is the step `create-note`, followed by `create-note.expect.visible[Alice][C01:ObservedNote]`, `create-note.expect.visible[Bob][C01:ObservedNote]`, and `create-note.expect.not_visible[Carol][C01:ObservedNote]`. An inconclusive case is a `<failure type="inconclusive">`, never skipped. `--junit` cannot write to the same file as `--report` or `--golden`; giving the same file to both exits `4`.

### Use exit codes in CI

`cdx test` exits non-zero whenever something is wrong, so CI can fail the job on the exit code alone:

| Exit | `cdx test` | CI |
|---|---|---|
| `0` | Every assertion passed, and the golden matched if one was given. | pass |
| `1` | An assertion failed, or the golden differs. | fail |
| `2` | Environment or prerequisite. | fail |
| `4` | Invalid input. | fail |
| `5` | Policy denied (`OBSERVER-RIGHTS`). | fail |
| `6` | Inconclusive. | fail |
| `10` | Internal error (a bug in `cdx` itself). | fail |

`cdx test` never returns exit `3` (exit `3` is returned only by `cdx dry-run --expect-success`). Exit `6` is a failure, not a warning or a skip, and there is no option to downgrade it. When more than one code applies, the highest in this order wins: `10 > 2 > 4 > 5 > 1 > 3 > 6 > 0`. See [`cdx test` exit codes and precedence](cdx-test-exit-codes.md) and [How to run `cdx` in CI](how-to/run-in-ci.md).

### Read a report safely

A report can hold party names, contract ids, and failure reasons from the ledger. `cdx` sanitizes report, JUnit, and tool output: terminal control sequences, bidirectional marks, and invisible characters are removed.

Output files are written with mode `0600`, into a directory that must be trusted. A path containing `..`, or a path that is a symbolic link, is refused with exit `4`, and a missing directory is exit `2`. Do not take a report path from untrusted input. See [Output paths](output-paths.md).

### Connect an agent to `cdx mcp`

The MCP client starts the server, so give it absolute paths:

```json
{
  "mcpServers": {
    "cdx": {
      "command": "/absolute/path/to/cdx",
      "args": ["mcp", "--workspace", "/absolute/path/to/your/project"]
    }
  }
}
```

The server offers five read-only tools: `cdx_explain_error`, `cdx_get_schema`, `cdx_inspect_step`, `cdx_scaffold_plan`, and `cdx_validate_scenario`. It has no tool that writes a file, runs a program, or connects to a network. Run `cdx test --report` yourself, then let the agent read the report with `cdx_inspect_step`. `MCPGODEBUG` must not be set. See [How to connect an MCP client](how-to/mcp-client.md).

### Restrict `cdx mcp` with a policy file

`--policy` names a policy file that can only narrow the default: remove tools, lower limits, or restrict reads to sub-directories.

```sh illustrative
cdx mcp --workspace /absolute/path/to/your/project --policy /absolute/path/to/policy.json
```

The policy file must be an absolute path to a regular file. A missing or rejected file, such as one that names an unknown tool, stops the server with exit `4` and `cdx mcp: policy file rejected`. The format is [`schemas/policy.v1.json`](../schemas/policy.v1.json).

For what a passing run does and does not prove, see [What `cdx` does not claim](what-cdx-does-not-claim.md).

## Where to go next

- **Something went wrong?** [Troubleshooting](troubleshooting.md) starts from the exit code.
- **One short question?** See the [FAQ](faq.md).
- **Commands at a glance:** the [`cdx` cheat sheet](reference/cheat-sheet.md).
