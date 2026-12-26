# Two-minute read-only tour

**Catch Daml privacy bugs before your contracts ship.**

This tour shows how `canton-dx` (the `cdx` command) catches a privacy leak from start to finish, with nothing to install. Every output below (except the last before-and-after table) was captured from the `vault-starter-privacy` example in the `canton-dx` repository, so you can read through in about two minutes. If you want to run it yourself later, [Tutorial 2: Catch a privacy leak](tutorials/02-catch-a-privacy-leak.md) walks through the same steps hands-on. (The release archive holds only the `cdx` binary, `versions.env`, and its licenses.)

## 1. A scenario says who should see what

A scenario is a YAML file. It names the parties, lists the Daml `create` and `exercise` commands to run, in order, and states what each party should and should not see. The vault example is a deliberately tiny model with one operator, one borrower, and one funder. Its scenario ends with two invariants, which are promises that must hold at every step:

```yaml
invariants:
  - never:
      party: Borrower
      sees: "Main:FunderDeposit"
  - never:
      party: Funder
      sees: "Main:BorrowPosition"
```

The second promise, `invariants[1].never` (numbering starts at 0), says the funder never sees any `BorrowPosition`. Notice that the promise is written down as data, not buried in test code, so anyone reading the scenario can see exactly what privacy means for this model.

## 2. The clean model passes

Here is the command that runs the scenario, from the example directory:

```sh illustrative
cdx test --report out/main.json scenarios/main.scenario.yaml
```

On the model as it ships, all four steps pass and the run exits `0`:

```text
cdx: test: step "create-market": pass
cdx: test: step "deposit": pass
cdx: test: step "borrow": pass
cdx: test: step "repay": pass
cdx: test: 4 step(s): 4 pass, 0 fail, 0 inconclusive, 0 skipped
```

The visibility matrix shows the same healthy picture. This command prints one table per step:

```sh illustrative
cdx matrix scenarios/main.scenario.yaml
```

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
  Main:BorrowPosition  visible   visible   not visible
  Main:Market          visible   visible   not visible

step "repay": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  visible   visible   not visible

cells: 18 (13 visible, 5 not visible, 0 inconclusive)
disagreements: none
```

Look at the `Main:BorrowPosition` rows at the `borrow` and `repay` steps: the Funder column reads `not visible`. The borrower and the operator see the position, and the funder does not, just as the invariant promises.

## 3. One edit plants a leak

Now comes the change. The example ships `mutate.sh`, which copies the example into a new directory and adds one line, `observer funders`, to `BorrowPosition`. In the copy, the template reads:

```text
    signatory borrower, operator
    observer funders
```

That one line makes the funder an observer of every `BorrowPosition`, so the funder can now see it. The transactions themselves still succeed: deposits, borrows, and repayments all commit exactly as before.

## 4. The test fails and names the leak

Run the same scenario inside the mutated copy, this time asking for a JUnit report as well:

```sh illustrative
cdx test --report out/mutant.json --junit out/mutant.xml scenarios/main.scenario.yaml
echo "exit $?"
```

The step lines look unchanged:

```text
cdx: test: step "create-market": pass
cdx: test: step "deposit": pass
cdx: test: step "borrow": pass
cdx: test: step "repay": pass
cdx: test: 4 step(s): 4 pass, 0 fail, 0 inconclusive, 0 skipped
exit 1
```

Notice the exit code: `1`, even though every step line reads `pass`. Step summary lines reflect only step execution and built-in runner assertions (`<id>.fails` and `<id>.observe`), not `expect.*` assertions or `invariants` (see [The step summary lines](cdx-test-exit-codes.md#the-step-summary-lines)). Both the JSON report (`out/mutant.json`) and the JUnit XML report (`out/mutant.xml`) record the failure; the JUnit file makes it plain:

```text
<testsuite name="vault-starter-privacy" tests="16" failures="1">
  ...
  <testcase classname="vault-starter-privacy" name="invariants[0].never"></testcase>
  <testcase classname="vault-starter-privacy" name="invariants[1].never">
    <failure type="fail" message="OBSERVED-PRESENT">OBSERVED-PRESENT</failure>
  </testcase>
</testsuite>
```

The `...` stands for the step and step-assertion test cases, all of which passed. One test case failed: `invariants[1].never`, with the reason `OBSERVED-PRESENT`, which means the funder's read contained a `BorrowPosition`. Exit `1` is exactly what a CI job needs to stop the change from shipping.

## 5. The matrix shows the flip

The matrix makes the same leak visible at a glance. When you run it in the mutated copy, `cdx matrix scenarios/main.scenario.yaml` prints:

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

Compare the two matrices. On `Main:BorrowPosition`, at both the `borrow` and `repay` steps, the Funder cell has flipped from `not visible` to `visible`. The count line tells the same story: 13 visible cells before, 15 after. The matrix itself exits `0`, because it reports what each party saw rather than judging it; `cdx test` is what turns the broken promise into a failing run.

The same kind of flip appears in a smaller example. One edit adds Carol to a contract's watchers in the scenario, and `cdx matrix` shows Carol's column change:

```text
# Before
  template     Alice    Bob      Carol
  C11:Guarded  visible  visible  not visible

# After
  template     Alice    Bob      Carol
  C11:Guarded  visible  visible  visible
```

## What a passing run does not prove

A passing run is a regression test for the Daml model in the scenario you tested, not an audit. [What `cdx` does not claim](what-cdx-does-not-claim.md) sets out the full scope.

## Where to go next

- **Ready to run it yourself?** [Install and run your first scenario](quickstart.md).
- **Want to catch this leak hands-on?** Follow [Tutorial 2: Catch a privacy leak](tutorials/02-catch-a-privacy-leak.md).
- **Adding visibility checks to your own model?** Read [How to test Daml contract visibility before shipping](how-to/test-daml-contract-visibility.md).
- **Curious about the name?** Read [About canton-dx](about.md).
