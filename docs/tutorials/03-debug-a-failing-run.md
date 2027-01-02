# Tutorial 3: Debug a failing run

**Who this is for / You will need.** You have a `cdx test` run that exited `1` or `6`, and you want to find out why. You need the tools from the [Installation guide](../installation.md) (`dpm` 1.1.3, Daml SDK 3.7.4, and JDK 21), `cdx` on Linux x86-64 or Linux ARM64 (for example the [v0.4.0 release binary](../installation.md#install-from-the-v040-release), on your `PATH`), and the mutated copy of the vault example from [Tutorial 2: Catch a privacy leak](02-catch-a-privacy-leak.md). If you no longer have that copy, make it again from `examples/vault-starter-privacy` with `./mutate.sh`, as Tutorial 2 describes, and work inside it.

By the end of this tutorial you will have read the exit code, found the failing assertion in the report, compared the observed and derived visibility views, previewed the step that created the leaked contract, and learned when `cdx explain` helps and when it does not.

## 1. Start from the exit code

The exit code tells you where to look first:

| Exit | Meaning for `cdx test` | Where to look |
|---|---|---|
| `1` | An assertion failed, or the normalized report differs from the `--golden` file. | The report's `assertions` list (step 2). |
| `6` | Nothing failed, but at least one assertion was `inconclusive`. | The `reason` of the inconclusive assertion. |
| `4` | Invalid input: the command line, the scenario file, or a path; or a `dpm build` that failed, for example because the Daml does not compile. | The message on standard error names the key and line, or shows the build output. |
| `2` | Environment: `dpm`, the JDK, or the sandbox, a `dpm build` that could not start, or a missing Daml SDK. | The [Installation guide](../installation.md). |

Precedence is `10 > 2 > 4 > 5 > 1 > 3 > 6 > 0`, so a failed assertion (`1`) is reported ahead of an inconclusive result (`6`) (`10`, `5`, and `3` are explained in [`cdx test` exit codes and precedence](../cdx-test-exit-codes.md)).

## 2. Find the failing assertion in the report

Run the failing scenario with a report. From inside the mutated copy:

```sh illustrative
mkdir -p out
cdx test --report out/mutant.json scenarios/main.scenario.yaml
echo "exit $?"
```

The run exits `1`, and the step lines look like this:

```text
cdx: test: step "create-market": pass
cdx: test: step "deposit": pass
cdx: test: step "borrow": pass
cdx: test: step "repay": pass
cdx: test: 4 step(s): 4 pass, 0 fail, 0 inconclusive, 0 skipped
exit 1
```

Notice that the step lines do not help here: all four read `pass`. Step lines reflect only each step's execution status and its two built-in runner assertions (`<id>.fails` and `<id>.observe`), not `expect.*` assertions or `invariants` (see [The step summary lines](../cdx-test-exit-codes.md#the-step-summary-lines)). That is why in the broken copy from Tutorial 1, `create-proposal.expect.visible[Carol][Main:Proposal]` fails while the `create-proposal` step line still reads `pass`. Either way, the exit code and the report are what show the failure, and the report names the assertion.

Open `out/mutant.json` and look at the `assertions` list. Each entry has an `id`, an `outcome` (`pass`, `fail`, or `inconclusive`), a `reason` when it is not `pass`, and `evidence`. In this run, `invariants[1].never` has outcome `fail` and reason `OBSERVED-PRESENT`, and its evidence names the party (`Funder`), the template (`Main:BorrowPosition`), and the step (`stepId` `borrow`). `invariants[0].never` still passes.

These are the reason codes you will meet most often:

| Reason | Meaning |
|---|---|
| `OBSERVED-PRESENT` | The party saw a template it must not see. |
| `OBSERVED-ABSENT` | The party did not see a template it must see, and the ledger model agrees. |
| `AUTHORIZERS-MISMATCH` | The parties that authorized the root action differ from the `exactly` list, or miss a party in the `includes` list. |
| `CATEGORY-MISMATCH` | A step with `expect.fails` was rejected for another category, or committed. |
| `CATEGORY-UNKNOWN` | A step with `expect.fails` was rejected with a ledger code that `cdx` does not map to a category. The result is inconclusive (exit `6`). |
| `DERIVED-MISMATCH` | The party's read and the ledger model disagree. |

The full list of outcomes and reasons is in [Scenario file format](../scenario-format.md).

## 3. Compare the observed and derived views

Now look at who saw what. Still inside the mutated copy, print both views of the matrix:

```sh illustrative
cdx matrix scenarios/main.scenario.yaml
echo "exit $?"
cdx matrix --derived scenarios/main.scenario.yaml
echo "exit $?"
```

The observed view (the default) shows what each party's read held: `visible`, `not visible`, or `inconclusive (<reason>)`. Here is the observed view of the mutated copy:

```text
cdx matrix: "vault-starter-privacy": observed view

step "create-market": committed
  template     Operator  Borrower  Funder
  Main:Market  visible   visible   visible

step "deposit": committed
  template            Operator  Borrower     Funder
  Main:FunderDeposit  visible   not visible  visible
  Main:Market         visible   not visible  visible

step "borrow": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  visible   visible   visible
  Main:Market          visible   visible   not visible

step "repay": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  visible   visible   visible

cells: 18 (15 visible, 3 not visible, 0 inconclusive)
disagreements: none
```

The derived view (`--derived`) shows what the ledger model says each party should have been informed of: `witness`, `non-witness`, `unavailable`, or `ambiguous`. Here is the derived view of the same mutated copy:

```text
cdx matrix: "vault-starter-privacy": derived view

step "create-market": committed
  template     Operator  Borrower  Funder
  Main:Market  witness   witness   witness

step "deposit": committed
  template            Operator  Borrower     Funder
  Main:FunderDeposit  witness   non-witness  witness
  Main:Market         witness   non-witness  witness

step "borrow": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  witness   witness   witness
  Main:Market          witness   witness   non-witness

step "repay": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  witness   witness   witness

cells: 18 (15 visible, 3 not visible, 0 inconclusive)
disagreements: none
```

Look at the Funder column on `Main:BorrowPosition` at the `borrow` and `repay` steps. The funder's cells read `visible` in the observed view and `witness` in the derived view. In the unmutated example, the same cells read `not visible` and `non-witness`. Both views agree that the funder sees the position, which is exactly what `invariants[1].never` forbids.

A cell where the two views disagree is marked `*` and listed after the table (`CDX-W-DERIVED-MISMATCH`). Here, `disagreements: none` tells you the leak is real in both views, not an artifact of one of them.

Notice that both matrix runs exit `0`. `cdx matrix` does not evaluate the scenario's `expect` blocks or invariants, so its exit code says whether the views are decided and agree, not whether the assertions passed:

| Exit | `cdx matrix` |
|---|---|
| `0` | Every cell is decided, and observed and derived agree. |
| `1` | An unexplained disagreement was flagged. |
| `6` | A cell is inconclusive. |

So a leak can show in a matrix that exits `0`: the cell is decided, and it says `visible` where the scenario says the party must not see the template. The matrix format is described in the [`cdx matrix` reference](../cdx-matrix.md).

## 4. Preview the step without committing it

`cdx dry-run` shows what one step would do without submitting it. `cdx dry-run SCENARIO --step ID` builds the project, starts a fresh sandbox, runs the steps before `ID` for real on that sandbox, and prepares `ID` without submitting it. It prints the interpreted transaction tree, the parties whose authority the root action needs, and a cost estimate.

Preview the `borrow` step, which creates the `BorrowPosition`:

```sh illustrative
cdx dry-run scenarios/main.scenario.yaml --step borrow
echo "exit $?"
```

The preview exits `0`. In the mutated copy it prints the following (captured from a live run on 2026-12-21 with `dpm` 1.1.3 and Daml SDK 3.7.4; the package id, contract ids, prepared-transaction hash, and cost-estimate timestamp differ between builds and runs):

```text
dry-run (scenario step borrow): interpretable
act as: [Borrower]
prepared transaction: decoded, hash not verified
required authorizers (root actions): [Borrower]
prepared transaction hash: 02e2ab84f2d660455e07375bfc352abe29a82ccfa03fe282e769fae59cfc5d6b (not verified)
tree:
  - exercise 0 template=86c03c5e05223fff98c26648b202f1e1c84b5dff19d1a157a6a7f186ea20eb1b:Main:Market choice=Borrow consuming=false contract=00bc503ffd8c4f146474268552ead3de54dcca85bccc881bdb1b0a80c00ec69c7fca12122030ff04f3bb1f0f8003f3d3764f85037821906ed0519268fd46f244174dada200
      signatories: [Operator]
      stakeholders: [Borrower, Funder, Operator]
      acting parties: [Borrower]
    - create 1 template=86c03c5e05223fff98c26648b202f1e1c84b5dff19d1a157a6a7f186ea20eb1b:Main:BorrowPosition contract=006982fc8ecf217e65fe8450b18b407f7b5c49739df357c6f7357cd73d12583508
        signatories: [Borrower, Operator]
        stakeholders: [Borrower, Funder, Operator]
cost estimation (volatile, not compared): {"confirmationRequestTrafficCostEstimation":0,"confirmationResponseTrafficCostEstimation":0,"estimationTimestamp":"2026-12-22T01:50:02.575015Z","reassignmentCosts":[],"totalTrafficCostEstimation":0}
ledger end: 26 before, 26 after (unchanged)
exit 0
```

Look at the `create 1` line for `Main:BorrowPosition`: its `stakeholders` are `[Borrower, Funder, Operator]`, so the funder is a stakeholder of the position. In the original example, before the mutation, the same create lists only `stakeholders: [Borrower, Operator]`:

```text
dry-run (scenario step borrow): interpretable
act as: [Borrower]
prepared transaction: decoded, hash not verified
required authorizers (root actions): [Borrower]
prepared transaction hash: 0b557bd171d11492295aeabd42ad1a1d5f3f140ec3480ffeb3c07bd9b8645970 (not verified)
tree:
  - exercise 0 template=a22bbcde212d577908bcf97a751a57827542036937bdf6feb29d7e80ca752e4b:Main:Market choice=Borrow consuming=false contract=002350c32227d631c9bb76d5f32d65c7648817cf7eda5e013b0b39e200e9358678ca121220ecf36c7229fc2cd2aeabb23c777d2c588452a2a7230482fb3e99c0de31ac3074
      signatories: [Operator]
      stakeholders: [Borrower, Funder, Operator]
      acting parties: [Borrower]
    - create 1 template=a22bbcde212d577908bcf97a751a57827542036937bdf6feb29d7e80ca752e4b:Main:BorrowPosition contract=007bb016c6a6684b6de461d939f2226a0709fcba65c892e13e67b33e91dc71dd85
        signatories: [Borrower, Operator]
        stakeholders: [Borrower, Operator]
cost estimation (volatile, not compared): {"confirmationRequestTrafficCostEstimation":0,"confirmationResponseTrafficCostEstimation":0,"estimationTimestamp":"2026-12-22T01:50:38.430468Z","reassignmentCosts":[],"totalTrafficCostEstimation":0}
ledger end: 26 before, 26 after (unchanged)
exit 0
```

The funder is now a stakeholder of the `BorrowPosition` create, which is why it sees the position in the mutated copy.

Keep these points in mind:

- If an earlier step fails its own expectation, the dry run stops, with exit `4` if the step failed or exit `2` if the ledger never answered. Choose a step whose earlier steps pass.
- Do not put an `expect.fails` step before the previewed step.
- Exit `0` means the ledger answered, even if it rejected the step. Add `--expect-success` to make it exit `3` on a rejection.

The JSON form, `--format json`, has a `normalized` object that replaces party ids and contract ids with stable names. Template ids in the JSON are written as the participant returns them, with the package id, so they change when the package is rebuilt. Compare the `normalized` view, and do not treat a dry-run JSON file as a golden across rebuilds.

See [How to dry-run one scenario step](../how-to/dry-run-a-step.md) and [`cdx dry-run`](../cdx-dry-run.md).

## 5. Use `cdx explain` for ledger error codes only

`cdx explain` explains Canton and Daml ledger error codes from the catalog built into `cdx`. It does not explain a failed `not_visible`, `visible`, or `never` assertion: those carry `cdx` reason codes such as `OBSERVED-PRESENT`, which you read in the report (step 2).

Use it when a step was rejected by the ledger, for example a step with `expect.fails`, or when `cdx dry-run` shows a rejection code:

```sh illustrative
cdx explain CONTRACT_NOT_FOUND
echo "exit $?"
```

This prints the catalog entry for `CONTRACT_NOT_FOUND`, with its summary, likely cause, and remediation steps, and exits `0`. A well-formed code that the catalog does not hold is reported as unknown, and the command still exits `0`. See [How to explain a ledger error](../how-to/explain-an-error.md).

`cdx explain` stays an offline catalog of Canton and Daml ledger error codes. It does not replay a transaction or show the values inside it. For witness explanations, use the separate `dpm trace` plugin; see [Using `dpm trace` next to `cdx`](../dpm-trace-interop.md). A value-level transaction debugger, `dpm debug`, is proposed in [Canton Dev Fund proposal 1387](https://github.com/canton-foundation/canton-dev-fund/pull/1387). It is not part of the pinned `dpm` 1.1.3 toolchain, and `cdx` does not include a value-level debugger.

## 6. Fix and run again

In this tutorial the failure was planted, so the fix is to go back to the unmutated example. In your own model, change the signatories, observers, or choice (consuming or non-consuming) that made the party a witness, or change the assertion if it stated the wrong property. Then run `cdx test` again and check that the exit code is `0` and every assertion in the report is `pass`.

For what a passing run does and does not prove, see [What `cdx` does not claim](../what-cdx-does-not-claim.md).

## Where to go next

- **Catch it in CI:** [How to run `cdx` in CI](../how-to/run-in-ci.md)
- **Test your own model:** [How to test Daml contract visibility before shipping](../how-to/test-daml-contract-visibility.md)
- **Understand visibility:** [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md)
