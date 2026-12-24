# Tutorial 2: Catch a privacy leak

**Who this is for / You will need.** You have finished [Tutorial 1](01-first-privacy-scenario.md) and want to see a privacy check fail when the model leaks. You need the tools from the [installation guide](../installation.md) (dpm 1.1.3, Daml SDK 3.7.4, and JDK 21), `cdx` on Linux x86-64 (for example the [v0.2.0 release binary](../installation.md#install-from-the-v020-release), on your `PATH`), and a checkout of `canton-dx`, because the vault example is in the repository and not in the release archive. The repository is public, so the clone needs no GitHub account:

    git clone https://github.com/spinnaker-wind/canton-dx.git
    cd canton-dx
    git checkout v0.2.0

Start in the root of that checkout, with `cdx` on your `PATH`.

By the end of this tutorial you will have run a privacy test that passes, introduced a one-line leak into a copy of the model, and watched the same test fail and name exactly what leaked. That is the core loop `cdx` is built for: state who must never see what, then let CI tell you when a change breaks it.

You will use the `vault-starter-privacy` example, a deliberately tiny vault with one operator, one borrower, and one funder. It is not a lending protocol; it exists to show the privacy properties a vault needs.

## 1. Read the two privacy promises

Open `examples/vault-starter-privacy/scenarios/main.scenario.yaml`. The scenario walks through four steps: the operator creates the market, the funder deposits, the borrower borrows, and the borrower repays. At the end, it states two invariants, which are promises that must hold at every step:

```yaml
invariants:
  - never:
      party: Borrower
      sees: "Main:FunderDeposit"
  - never:
      party: Funder
      sees: "Main:BorrowPosition"
```

| Name | Report assertion id | What it promises |
|---|---|---|
| INV-1 | `invariants[0].never` | The borrower never sees a `FunderDeposit`. |
| INV-2 | `invariants[1].never` | The funder never sees any `BorrowPosition`. |

Notice that each invariant is named in reports by its position in this list, so keep the order as it is. INV-2 counts any way the funder could see a position, including being informed of the event that created it.

Two design details make INV-2 true today. First, `BorrowPosition` has the borrower and the operator as signatories and no observers, and the `funders` list it stores is only data: naming a party in a field does not let that party see the contract. Second, `Market.Borrow`, the choice that creates the position, is non-consuming. The funder is an observer of `Market`, and a consuming exercise would inform the market's observers and so let the funder witness the new position. Because `Borrow` is non-consuming, the funder is not informed.

## 2. Run the example as it ships

First, confirm that the example passes before anything changes. From the checkout root, run:

```sh illustrative
cd examples/vault-starter-privacy
mkdir -p out
cdx test --report out/main.json scenarios/main.scenario.yaml
echo "exit $?"
```

You should see the four steps pass and exit code `0`:

```text
cdx: test: step "create-market": pass
cdx: test: step "deposit": pass
cdx: test: step "borrow": pass
cdx: test: step "repay": pass
cdx: test: 4 step(s): 4 pass, 0 fail, 0 inconclusive, 0 skipped
exit 0
```

Notice that both invariants passed, too: `out/main.json` records `invariants[0].never` and `invariants[1].never` with outcome `pass`. The report is the place to check invariants, because an invariant belongs to the whole scenario rather than to one step.

## 3. Plant the leak in a copy

Now break INV-2 on purpose. The example ships `mutate.sh`, which copies the example into a new directory and adds one line, `observer funders`, to `BorrowPosition`. Your checkout is never changed. The destination's parent directory must exist, and the destination itself must not already exist.

```sh illustrative
work="$(mktemp -d)"
./mutate.sh "$work/mutant"
echo "exit $?"
```

The script reports where it wrote the copy and exits `0`:

```text
mutate.sh: wrote <path>
exit 0
```

In the copy, `BorrowPosition` now reads:

```text
    signatory borrower, operator
    observer funders
```

Notice the new second line. Every funder is now an observer, and so a stakeholder, of each `BorrowPosition`, which means the funder can see it. INV-2 must now fail.

## 4. Run the mutated copy

Run the same scenario inside the copy and ask for a report:

```sh illustrative
cd "$work/mutant"
mkdir -p out
cdx test --report out/mutant.json scenarios/main.scenario.yaml
echo "exit $?"
```

The run exits `1` and prints:

```text
cdx: test: step "create-market": pass
cdx: test: step "deposit": pass
cdx: test: step "borrow": pass
cdx: test: step "repay": pass
cdx: test: 4 step(s): 4 pass, 0 fail, 0 inconclusive, 0 skipped
exit 1
```

And the report shows why:

- `echo "exit $?"` prints exactly `1`.
- In `out/mutant.json`, the one failing assertion is `invariants[1].never`, with reason `OBSERVED-PRESENT`: the funder's read contained a `BorrowPosition` create.
- `invariants[0].never` still passes.

Notice what the step lines do not tell you. They still read `pass` for all four steps, and the count line still reads `4 step(s): 4 pass, 0 fail, 0 inconclusive, 0 skipped`, because an invariant belongs to no single step. The exit code and the report are what show the leak, and the assertion id in the report names it. If you also pass `--junit out/mutant.xml`, the JUnit file gets one test case per step, named by its step id, followed by one test case per assertion, named by its assertion id, so your CI can show the same failure.

Also notice the exit code itself. Exit `1` means an assertion failed, which is the leak being caught. Exit `2` means an environment problem, such as a missing Daml SDK, and exit `4` means invalid input or a failed `dpm build`, for example because the Daml does not compile. Neither counts as a catch.

## 5. Look at who saw what

When a run fails, `cdx matrix` helps you see the visibility behind it. It does not evaluate `expect` blocks or invariants; it prints one table per step showing which parties saw which templates.

```sh illustrative
cdx matrix scenarios/main.scenario.yaml
cdx matrix --derived scenarios/main.scenario.yaml
```

The first command shows the observed view, which is what each party actually read. The second shows the derived view, which is what the ledger model says each party should have been informed of. Compare the mutated copy with the original example in `examples/vault-starter-privacy`, and look for the funder's cell on `Main:BorrowPosition` at the `borrow` step. [Tutorial 3](03-debug-a-failing-run.md) walks through reading the two views side by side.

In the mutated copy, the observed matrix shows the funder's cell on `Main:BorrowPosition` at the `borrow` step as `visible`. This excerpt is the one captured in the [two-minute tour](../tour.md), which shows the full matrix of the same mutated copy:

```text
step "borrow": committed
  template             Operator  Borrower  Funder
  Main:BorrowPosition  visible   visible   visible
  Main:Market          visible   visible   not visible
```

In the original example, the same cell reads `not visible`.

## 6. A leak that needs no extra observer

A party can also see a contract without being one of its stakeholders. When a party is informed of an exercise, it also sees the contracts created inside that exercise. The example includes this case. Go back to the original example first, then run both scenarios:

```sh illustrative
cd -
cdx test scenarios/divulgence.scenario.yaml
echo "exit $?"
cdx test scenarios/divulgence-never-twin.scenario.yaml
echo "exit $?"
```

`scenarios/divulgence.scenario.yaml` exits `0` with both steps passing: it expects the funder to see the nested position, and the funder does:

```text
cdx: test: step "create-consuming-market": pass
cdx: test: step "consuming-borrow": pass
cdx: test: 2 step(s): 2 pass, 0 fail, 0 inconclusive, 0 skipped
exit 0
```

Its twin, `scenarios/divulgence-never-twin.scenario.yaml`, asserts the opposite and exits `1`, failing only on `invariants[0].never` with `OBSERVED-PRESENT`:

```text
cdx: test: step "create-consuming-market": pass
cdx: test: step "consuming-borrow": pass
cdx: test: 2 step(s): 2 pass, 0 fail, 0 inconclusive, 0 skipped
exit 1
```

Notice that nothing in the model gained an observer here. The leak comes from a consuming choice, which is exactly why `Market.Borrow` in the main model is non-consuming. The [example README](../../examples/vault-starter-privacy/README.md) explains the case in more detail.

## 7. Clean up

Remove the temporary copy when you are done:

```sh illustrative
cd "$HOME"
rm -rf "$work"
```

## What a passing run does not prove

A passing run is a regression test for the Daml model in the scenario you tested, not an audit. [What `cdx` does not claim](../what-cdx-does-not-claim.md) sets out the full scope.

## Where to go next

- **Debug a failure:** [Tutorial 3: debug a failing run](03-debug-a-failing-run.md)
- **Run this in CI:** [How to run `cdx test` in CI](../how-to/run-in-ci.md)
- **Understand visibility:** [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md)
