# How to test Daml contract visibility before shipping

**Who this is for / You will need.** You have a Daml model and want CI to fail when a party can see a contract it should not see. You need the tools from the [installation guide](../installation.md) (dpm 1.1.3, Daml SDK 3.7.4, and JDK 21), a `cdx` build on Linux x86-64 or Linux ARM64, and a scenario file for your model. If you have not written a scenario yet, [Tutorial 1](../tutorials/01-first-privacy-scenario.md) shows how.

**Use this when:** you want to state who must and must not see each contract, check that those promises hold at every step, inspect who saw what, and run the checks in CI.

## 1. State what each party must see after a step

Add an `expect` block to each step whose visibility matters. `visible` lists, for each party, the templates it must see after the step. `not_visible` lists the templates it must not see. This step from the generated multi-party scenario checks both:

```yaml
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
```

Party names in `expect` are written as in `parties` (`Carol`), not as in `args` (`$Carol`). A template is written `Module:Template`. Every party you name must be declared in `parties`.

A `not_visible` assertion passes only when the template is absent from a complete read for that party **and** the ledger model agrees that the party is not a witness. If the two disagree, the result is inconclusive, and an inconclusive result fails the run with exit `6`.

## 2. State promises that must hold at every step

A step's `not_visible` checks one step. For a privacy promise that must hold throughout the scenario, add an `invariants` block at the top level, at the end of the file. The vault example uses two:

```yaml
invariants:
  - never:
      party: Borrower
      sees: "Main:FunderDeposit"
  - never:
      party: Funder
      sees: "Main:BorrowPosition"
```

Reports name invariants by position, so these are `invariants[0].never` and `invariants[1].never`. Keep the list order stable once your CI or documentation refers to those ids.

A `never` rule names one party and one template, and it is checked at every committed step. It cannot be narrowed to one step. Use `not_visible` when you mean one step, and `never` when the promise covers the whole scenario.

## 3. Run the scenario and read the result

From the project directory, run the scenario with a report:

```sh illustrative
mkdir -p out
cdx test --report out/main.json scenarios/main.scenario.yaml
echo "exit $?"
```

On the [vault example](../../examples/vault-starter-privacy/README.md) as it ships, the run exits `0`. (The example is in the repository; clone it as described in [Tutorial 2](../tutorials/02-catch-a-privacy-leak.md).)

```text
cdx: test: step "create-market": pass
cdx: test: step "deposit": pass
cdx: test: step "borrow": pass
cdx: test: step "repay": pass
cdx: test: 4 step(s): 4 pass, 0 fail, 0 inconclusive, 0 skipped
exit 0
```

When a change breaks a promise, the exit code is `1`, and the report names the assertion. In the mutated vault copy, where one line, `observer funders`, was added to `BorrowPosition`, only `invariants[1].never` fails, with reason `OBSERVED-PRESENT`. Notice that the step lines can still all read `pass` in that case, because an invariant belongs to no single step. Trust the exit code and the report, not the step lines alone.

| Exit | Meaning |
|---|---|
| `0` | Every assertion passed. |
| `1` | An assertion failed, or the normalized report differs from the `--golden` file. |
| `6` | Nothing failed, but a result was inconclusive. |
| `2` | Environment problem: dpm, the JDK, the sandbox, or a report write failed; a `dpm build` could not start; or the Daml SDK is missing. |
| `4` | Invalid input, or a `dpm build` that failed, for example because the Daml does not compile. |
| `5` | Policy denied: a reader user holds more than `CanReadAs` for its own party. |
| `10` | Internal error: a bug in `cdx` itself. |

## 4. Inspect who saw what with `cdx matrix`

`cdx matrix` prints one table per step, with one row per template and one column per party. It does not evaluate `expect` blocks or invariants, so use it to understand visibility, and `cdx test` to judge it.

```sh illustrative
cdx matrix scenarios/main.scenario.yaml
cdx matrix --derived scenarios/main.scenario.yaml
```

The first command shows the observed view, what each party's read held: `visible`, `not visible`, or `inconclusive (<reason>)`. The second shows the derived view, what the ledger model says: `witness`, `non-witness`, `unavailable`, or `ambiguous`.

Here are the `borrow` and `repay` steps of the vault example, before and after the `observer funders` edit:

```text
# Before
step "borrow": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  visible   visible   not visible
  Main:Market          visible   visible   not visible

step "repay": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  visible   visible   not visible

# After
step "borrow": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  visible   visible   visible
  Main:Market          visible   visible   not visible

step "repay": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  visible   visible   visible
```

Look at the Funder column on `Main:BorrowPosition`: it flips from `not visible` to `visible`. In the derived view, the same cells flip from `non-witness` to `witness`. When the two views disagree about a cell, the cell is marked `*` and listed under the table, and the line `disagreements:` tells you whether any were found.

A matrix can exit `0` and still show a leak, because its exit code says whether the views are decided and agree, not whether your assertions passed.

## 5. Wire `cdx test --junit` into CI

`--junit PATH` writes a JUnit XML file that CI systems can display as test results. It only adds a file; the exit code and the report stay the same. In your CI job, after the pinned tools are installed and `cdx` is built, run:

```sh illustrative
mkdir -p out
cdx test --report out/main.json --junit out/main.xml scenarios/main.scenario.yaml
```

The JUnit file gets one test case per step, named by its step id, followed by one test case per assertion, named by its assertion id. In the mutated vault copy, it records `tests="16" failures="1"`, and the failing case is:

```text
  <testcase classname="vault-starter-privacy" name="invariants[1].never">
    <failure type="fail" message="OBSERVED-PRESENT">OBSERVED-PRESENT</failure>
  </testcase>
```

`cdx test` exits non-zero on a failed assertion (`1`) and on an inconclusive result (`6`), so the job fails on its own. In GitHub Actions, do not add `|| true` or `continue-on-error` to the step. Upload `out/` as a build artifact with `if: always()` so the report is kept when the run fails, and keep `out/` out of version control.

Path rules for `--report` and `--junit`: the directory must exist, and the two flags must name different files. See [Output paths](../output-paths.md) and [How to run `cdx` in CI](run-in-ci.md).

## 6. Prove your checks can fail

A visibility check is only useful if it fails when the model leaks. Before you rely on a new assertion, break the promise on purpose in a copy of the project, for example by adding an observer, and confirm that `cdx test` exits exactly `1` and names the assertion you expect. [Tutorial 2: Catch a privacy leak](../tutorials/02-catch-a-privacy-leak.md) does this with the vault example.

For what a passing run does and does not show, see [What `cdx` does not claim](../what-cdx-does-not-claim.md).

## Test contract keys, interfaces, and rollbacks across participants

Use the [multi-participant example](../../examples/multi-participant-privacy/README.md#contract-keys-interfaces-and-rollbacks) to check visibility when each party is hosted on a separate logical participant. The example does not require any command-line option beyond those already available for `cdx test`.

1. Clone this repository and, from its root, build the example with the pinned Daml SDK:

```sh illustrative
cd examples/multi-participant-privacy
dpm build
```

2. Open `scenarios/three-participant-cross-checks.scenario.yaml`. Its `participants` list maps logical participant names to the parties they host. The steps stay the ordinary `create` and `exercise` steps; each step submits as one party.

```yaml
participants:
  - name: issuer
    parties:
      - Alice
  - name: counterparty
    parties:
      - Bob
  - name: outsider
    parties:
      - Carol
```

3. Read the steps and their `expect` blocks. The following steps show the three kinds of operation:

   - `fetch-by-key`: Alice fetches a keyed contract with `fetchByKey`. The scenario also runs `exerciseByKey` and positive and negative `lookupByKey`, and Bob submits a `fetchByKey` from `counterparty` for his own keyed contract.
   - `interface-delegate`: Bob, hosted on `counterparty`, directly exercises an interface choice on Alice's contract, which the `interface` field names. Alice also exercises a nonconsuming interface choice and then archives the contract through a consuming interface choice.
   - `rolled-back-fetch-by-key`: Alice fetches by key inside a `try` block, throws, and catches the exception. No party should read an `Asset` event from this step.

```yaml
steps:
  - id: fetch-by-key
    actAs:
      - Alice
    exercise:
      contract: "$create-gate.created[CrossChecks:Gate]"
      choice: FetchAsset
      args:
        assetId: asset-1
        shareWith: []
    expect:
      visible:
        Alice:
          - "CrossChecks:Gate"
      not_visible:
        Bob:
          - "CrossChecks:Asset"
        Carol:
          - "CrossChecks:Asset"
```

```yaml
steps:
  - id: interface-delegate
    actAs:
      - Bob
    exercise:
      contract: "$create-coin.created[CrossChecks:Coin]"
      choice: DelegatePeek
      interface: "#multi-participant-privacy:CrossChecks:Token"
      args:
        actor: "$Bob"
    expect:
      visible:
        Alice:
          - "CrossChecks:Coin"
        Bob:
          - "CrossChecks:Coin"
      not_visible:
        Carol:
          - "CrossChecks:Coin"
```

```yaml
steps:
  - id: rolled-back-fetch-by-key
    actAs:
      - Alice
    exercise:
      contract: "$create-gate.created[CrossChecks:Gate]"
      choice: TryFetchAsset
      args:
        assetId: asset-1
        shareWith: []
    expect:
      visible:
        Alice:
          - "CrossChecks:Gate"
      not_visible:
        Alice:
          - "CrossChecks:Asset"
        Bob:
          - "CrossChecks:Asset"
        Carol:
          - "CrossChecks:Asset"
```

4. Run the scenario from `examples/multi-participant-privacy` and write a report:

```sh illustrative
mkdir -p out
cdx test --report out/three-participant-cross-checks.json scenarios/three-participant-cross-checks.scenario.yaml
echo "exit $?"
```

The scenario exits `0`. Its report has `meta.backend` set to `sandbox-multi-participant` and `meta.tier` set to `T3`.

5. Run the planted failing twin to confirm that the same check detects false assertions:

```sh illustrative
cdx test --report out/three-participant-cross-checks-mutant.json scenarios/three-participant-cross-checks-mutant.scenario.yaml
echo "exit $?"
```

It exits `1`. Alice's claim that she does not see the contract fetched by key fails with `MODEL-PROVEN-PRESENT`. Carol's claims that she does not see receipts deliberately shared with her fail with `OBSERVED-PRESENT`, once after a contract-key exercise, once after a direct interface exercise, and once after a rolled-back fetch.

To adapt this to your own model, copy the `participants` mapping, replace the party names, and write steps against your own templates, interfaces, and contract keys. Each step's `actAs` parties must be hosted on the same participant. This live coverage does not include duplicate keys, disclosed contracts, or multiple synchronizers; see [What `cdx` does not claim](../what-cdx-does-not-claim.md).

## Where to go next

- **Debug a failure:** [Tutorial 3: Debug a failing run](../tutorials/03-debug-a-failing-run.md)
- **Full CI setup:** [How to run `cdx` in CI](run-in-ci.md)
- **Look up a key:** [Scenario file format](../scenario-format.md) and the [`cdx` command-line reference](../reference/cli.md)
