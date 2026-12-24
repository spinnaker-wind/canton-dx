# Tutorial 1: Run your first scenario

**Who this is for / You will need.** You have finished the [quickstart](../quickstart.md) and want to write privacy assertions for a project of your own. You need the tools from the [installation guide](../installation.md) (dpm 1.1.3, Daml SDK 3.7.4, and JDK 21) and a `cdx` build on Linux x86-64. The commands below assume `cdx` is on your `PATH`.

By the end of this tutorial you will have created a small multi-party project, read the scenario it generates, run it, and added your own visibility assertions, including a rule that must hold at every step. You will finish by breaking one assertion on purpose, to see that it can fail. Seeing a check fail on purpose is the best way to trust it later.

## 1. Create the project

`cdx new` writes a new Daml project from a template built into `cdx`. Work outside any checkout, in a directory of your own:

```sh illustrative
mkdir -p "$HOME/cdx-tutorials"
cd "$HOME/cdx-tutorials"
cdx new --template multi-party my-app
echo "exit $?"
cd my-app
```

`cdx new` creates `my-app/`, lists the files it wrote, and prints the next steps:

```text
Created my-app/ from template "multi-party":
  my-app/.gitignore
  my-app/README.md
  my-app/daml.yaml
  my-app/daml/Main.daml
  my-app/daml/MainTest.daml
  my-app/scenarios/main.scenario.yaml

Next steps:
  cd my-app
  dpm build
  dpm test
  cdx test scenarios/main.scenario.yaml
```

`echo "exit $?"` prints `0`. Notice that `cdx new` only writes files: it does not contact a ledger or a network. If `my-app` already exists, it changes nothing and exits `4`. The name rules are in [`cdx new`: scaffold a Daml project](../cdx-new.md).

## 2. Read the model and the generated scenario

The model, `daml/Main.daml`, is a small propose-accept workflow:

- `Proposal`: signatory `proposer`, with `accepter` as a contract observer.
- `Proposal.Accept`: controller `accepter`, consuming. It archives the `Proposal` and creates an `Agreement`.
- `Agreement`: signatories `proposer` and `accepter`, with no observers.

Open `scenarios/main.scenario.yaml`. The generated file starts with a 10-line comment header explaining the keys, which is omitted below. The rest of the generated scenario is:

```yaml
version: "1"
name: my-app
dars:
  - .daml/dist/my-app-0.0.1.dar
parties:
  - Alice
  - Bob
  - Carol
steps:
  - id: create-proposal
    actAs:
      - Alice
    create:
      template: "#my-app:Main:Proposal"
      args:
        proposer: $Alice
        accepter: $Bob
        terms: "first-terms"
    expect:
      visible:
        Alice:
          - "Main:Proposal"
        Bob:
          - "Main:Proposal"
      not_visible:
        Carol:
          - "Main:Proposal"
      authorizers:
        exactly:
          - Alice
  - id: accept
    actAs:
      - Bob
    exercise:
      contract: "$create-proposal.created[Main:Proposal]"
      choice: Accept
      args: {}
    expect:
      visible:
        Alice:
          - "Main:Agreement"
        Bob:
          - "Main:Agreement"
      not_visible:
        Carol:
          - "Main:Agreement"
      authorizers:
        exactly:
          - Bob
```

Read it as follows:

- `parties` declares the three parties. Alice proposes, Bob accepts, and Carol is the outsider who should see nothing.
- In `create-proposal`, Alice creates the `Proposal`. The `expect` block says Alice and Bob see it, Carol does not, and the root action needs the authority of exactly Alice, the signatory.
- In `accept`, Bob exercises `Accept` on the `Proposal` that `create-proposal` created. The selector `"$create-proposal.created[Main:Proposal]"` names that contract. The `expect` block says Alice and Bob see the `Agreement`, Carol does not, and the root action needs the authority of exactly Bob, the controller.

Notice two naming rules. Party names in `args` start with `$` (`$Alice`), while party names in `expect` do not (`Alice`). A template is written `"#<package name>:Module:Template"` in a `create`, and `Module:Template` in an assertion. [Scenario file format](../scenario-format.md) describes every key.

## 3. Run the generated scenario

From the `my-app` directory, run the scenario:

```sh illustrative
cdx test scenarios/main.scenario.yaml
echo "exit $?"
```

`cdx test` builds the project with `dpm build`, starts a fresh local sandbox, runs the two steps, checks every assertion, and stops the sandbox. It prints one line per step and then a count line:

```text
cdx: test: step "create-proposal": pass
cdx: test: step "accept": pass
cdx: test: 2 step(s): 2 pass, 0 fail, 0 inconclusive, 0 skipped
exit 0
```

Both steps pass, and `echo "exit $?"` prints `0`. Notice that a step line reports the step as a whole; it does not name single assertions. To see each assertion by its id, write a report:

```sh illustrative
mkdir -p out
cdx test --report out/main.json scenarios/main.scenario.yaml
```

The report is JSON. Its `assertions` list holds one entry per assertion, with an `id`, an `outcome`, and, when the outcome is not `pass`, a `reason`. Step assertion ids have the form `<step>.expect.visible[<party>][<template>]` and `<step>.expect.not_visible[<party>][<template>]`. The directory named in the report path must already exist.

## 4. Add your own assertions

Now make the scenario your own by editing `scenarios/main.scenario.yaml`.

### 4a. A positive assertion

The generated file already asserts that Alice and Bob see the `Proposal` and the `Agreement`. Bob is a contract observer of the `Proposal`, so he sees it right after it is created, and `create-proposal` already checks that under `expect.visible`. When your own model adds a party that must see a contract, add that party and template in the same shape: one party, then the templates it must see after the step.

### 4b. A negative assertion for one step

Carol is not a stakeholder of either contract. The generated file already asserts that Carol does not see the `Agreement` after the `accept` step:

```yaml
      not_visible:
        Carol:
          - "Main:Agreement"
```

A `not_visible` assertion passes only when the template is absent from a complete read for that party **and** the ledger model agrees that the party is not a witness. If the read and the model disagree, the result is inconclusive, and an inconclusive result fails the run with exit `6`.

### 4c. A rule for the whole scenario

A step's `not_visible` checks one step. An invariant checks every step. Add this block at the end of the file, at the top level:

```yaml
invariants:
  - never:
      party: Carol
      sees: "Main:Proposal"
  - never:
      party: Carol
      sees: "Main:Agreement"
```

Reports name invariants by position, so these two are `invariants[0].never` and `invariants[1].never`. Keep the order stable once other pages or tests refer to those ids.

One limit is worth knowing: a `never` rule names one party and one template, and it is checked at every committed step of the scenario. It cannot be narrowed to one step, and it cannot single out some contracts of a template and not others. Use `not_visible` when you mean one step.

Run the edited scenario again:

```sh illustrative
cdx test --report out/main.json scenarios/main.scenario.yaml
echo "exit $?"
```

The run should exit `0`, and `out/main.json` should list `invariants[0].never` and `invariants[1].never` with outcome `pass`. Notice that the invariants passed without changing the model: they state a promise the model already keeps, and they will fail the run if a later change breaks it.

## 5. Break one assertion on purpose

To see a failure, change an expectation rather than the model. Make a copy of the project first, so your working project stays intact:

```sh illustrative
cd "$HOME/cdx-tutorials"
cp -R my-app my-app-broken
cd my-app-broken
```

In the copy, change Carol's expectation on `create-proposal` from `not_visible` to `visible`, so the step's `expect` block reads:

```yaml
    expect:
      visible:
        Alice:
          - "Main:Proposal"
        Bob:
          - "Main:Proposal"
        Carol:
          - "Main:Proposal"
      authorizers:
        exactly:
          - Alice
```

Run the copy and keep the report:

```sh illustrative
mkdir -p out
cdx test --report out/broken.json scenarios/main.scenario.yaml
echo "exit $?"
```

The run should exit `1`, which means an assertion failed. In this run the step line for `create-proposal` still reads `pass`, and the report entry `create-proposal.expect.visible[Carol][Main:Proposal]` should have outcome `fail`. A step line never names the assertion, so read the report to find the id.

The generated `README.md` suggests a similar check: in a copy, move `Bob` from a `visible` block to the matching `not_visible` block.

Keep the copy for now. [Tutorial 3](03-debug-a-failing-run.md) shows how to debug a failing run like this one.

## If it does not work

| You see | Cause and fix |
|---|---|
| Exit `4` and `scenario: unknown YAML key` | A key is misspelled or in the wrong place. The message lists the keys allowed there and the line. See [Scenario file format](../scenario-format.md). |
| Exit `4` and `"my-app" already exists` | `cdx new` never writes into an existing name. Choose another name. |
| Exit `2` | An environment problem with dpm, the JDK, or the sandbox, a `dpm build` that could not start, or a missing Daml SDK. Check the [installation guide](../installation.md). |
| Exit `4` | Invalid input, or a `dpm build` that failed, for example because your Daml does not compile. |
| Exit `6` | At least one assertion was `inconclusive`. Read the report for the reason code. |
| The report was not written | The directory of the `--report` path must exist. Create it with `mkdir -p out`. |

The exit codes and their precedence are in [`cdx test` exit codes and precedence](../cdx-test-exit-codes.md).

## What a passing run does not prove

A passing run is a regression test for the Daml model in the scenario you tested, not an audit. [What `cdx` does not claim](../what-cdx-does-not-claim.md) sets out the full scope.

## Where to go next

- **Catch a real leak:** [Tutorial 2: catch a privacy leak](02-catch-a-privacy-leak.md)
- **Debug a failure:** [Tutorial 3: debug a failing run](03-debug-a-failing-run.md)
- **Understand visibility:** [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md)
