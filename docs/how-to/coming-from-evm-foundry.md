# Coming from EVM and Foundry

**Who this is for / You will need.** You write Solidity and test it with Foundry, and you are starting to write or review Daml on Canton. You need no tools to read this page. To run the examples, you need the tools from the [installation guide](../installation.md) and a `cdx` build on Linux x86-64 or Linux ARM64.

This guide maps the testing habits you already have onto `cdx`. Most of the shift is about one question that EVM tests rarely ask: not only *what happened*, but *who could see it*.

## The biggest difference: public state vs sub-transaction privacy

On the EVM, contract state is public. Anyone can read any storage slot, and privacy, where it exists, is added on top with encryption or zero-knowledge proofs. On Canton, privacy is part of the contract model. Each contract has signatories and observers, and each event in a transaction is sent only to the parties the ledger informs. Two parties in the same application can see different parts of the same ledger.

That means a Daml model can have a privacy bug that no outcome check catches. A transaction can commit, every balance can be right, and a party can still have received a contract it should never see. `cdx` exists to test exactly that.

## Concept map

| In Solidity / Foundry | On Canton / in `cdx` |
|---|---|
| `forge test` runs your test contracts | `cdx test SCENARIO` runs a YAML scenario on a fresh local sandbox |
| Global, publicly readable state | Per-party views: each party sees only the events it is informed of |
| `msg.sender`, the account that called | The step's `actAs` parties and the choice's controllers; `authorizers` asserts whose authority the root action needs |
| `address` | `Party`, declared by name in the scenario's `parties` list |
| A contract and its functions | A template and its choices |
| `require(...)` or a `revert` | A ledger rejection; `expect.fails` with a `category` asserts it |
| `vm.expectRevert(...)` | `expect: { fails: { category: authorization } }`, or `contention`, `not_found`, `interpretation` |
| No equivalent: everyone sees everything | `visible`, `not_visible`, and `invariants[].never` assert who sees which template |
| Gas snapshots or state diffs compared across runs | `--golden PATH` compares the normalized report with a committed file, byte for byte |
| `forge test` output for CI | `--junit PATH` writes JUnit XML, and the exit code fails the job |

## From `msg.sender` to `actAs` and authorizers

In Solidity, a function often checks `msg.sender` to decide who may call it. In Daml, authorization is declared: signatories authorize a contract, and a choice names its controllers. A scenario step says who acts with `actAs`, and an `authorizers` assertion checks whose authority the step's root action actually required.

This step, from the generated multi-party scenario, checks that exactly Bob authorized the accept:

```yaml
  - id: accept
    actAs:
      - Bob
    exercise:
      contract: "$create-proposal.created[Main:Proposal]"
      choice: Accept
      args: {}
    expect:
      authorizers:
        exactly:
          - Bob
```

## From reverts to expected failures

Foundry's `vm.expectRevert` says a call must fail. In `cdx`, a step that must be rejected by the ledger carries `expect.fails`:

```yaml
    expect:
      fails: { category: authorization }
```

The category is one of `authorization`, `contention`, `not_found`, or `interpretation`. `fails` must be the only key in its `expect`, because a rejected step commits nothing, so there is nothing whose visibility or authorization could be asserted.

## The new habit: assert who sees what

This is the part with no EVM counterpart. After a step, `visible` lists the templates each party must see, and `not_visible` lists the templates it must not see:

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
```

For a promise that must hold throughout the scenario, add an invariant at the top level. The [vault example](../../examples/vault-starter-privacy/README.md) states two:

```yaml
invariants:
  - never:
      party: Borrower
      sees: "Main:FunderDeposit"
  - never:
      party: Funder
      sees: "Main:BorrowPosition"
```

A `not_visible` or `never` assertion passes only when the template is absent from the party's complete read **and** the ledger model agrees that the party is not a witness. If the two disagree, the result is inconclusive, and the run fails with exit `6` rather than passing quietly.

## Watch for consuming choices

On the EVM, a function call does not change who can read state. On Canton, whether a choice is consuming changes who is informed. A consuming exercise informs the stakeholders of the exercised contract, including its contract observers, and those parties witness contracts created inside it. A non-consuming exercise informs only the signatories, the actors, and the choice observers.

The vault example makes `Market.Borrow` non-consuming so that the funder, a contract observer of `Market`, never witnesses the `BorrowPosition` created inside `Borrow`. [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md) explains this with the consuming variant side by side.

## Run it the way you run `forge test`

From the project directory, run a scenario and ask for reports your CI can read:

```sh illustrative
mkdir -p out
cdx test --report out/main.json --junit out/main.xml scenarios/main.scenario.yaml
echo "exit $?"
```

As with `forge test`, the exit code decides whether the job passes. Exit `0` means every assertion passed, exit `1` means an assertion failed, and exit `6` means a result was inconclusive. Notice that the step lines alone are not enough: an invariant belongs to no single step, so a broken invariant can leave every step line reading `pass`. Trust the exit code and the report.

## Where to go next

- **Write your first scenario:** [Tutorial 1: Run your first scenario](../tutorials/01-first-privacy-scenario.md).
- **See a privacy leak caught:** [Tutorial 2: Catch a privacy leak](../tutorials/02-catch-a-privacy-leak.md).
- **Add it to CI:** [How to run `cdx` in CI](run-in-ci.md).
- **Look up a term:** the [Glossary](../reference/glossary.md).
