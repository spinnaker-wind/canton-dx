# How `cdx` decides visibility

`cdx` judges visibility from two independent views of every committed step: what each party actually read from the ledger, and what the ledger model says that party should have been informed of. This page explains those two views, the Daml and Canton terms behind them, and how each kind of assertion uses them. It helps you read a `cdx test` report or a `cdx matrix` table with confidence and write assertions that say what you mean.

## Two views of every step

**The observed view** is what each party's own read of the ledger held. `cdx` reads the ledger once for each party the scenario declares, using one read-only user per party, and it refuses to report a view it cannot prove is complete.

**The derived view** is what the ledger model says the party should see. Before `cdx` submits a step, it prepares the same command on the sandbox; a prepare never commits anything. From the prepared transaction, `cdx` works out who is informed of each event using only declared fields: signatories, stakeholders, acting parties, choice observers, and key maintainers. The derived view therefore does not depend on what any reader observed.

`cdx matrix` prints the observed view, and `cdx matrix --derived` prints the derived view. When the two views disagree about a cell, the cell is marked `*` and listed under the table. The [`cdx matrix` reference](../cdx-matrix.md) describes every cell value.

## Stakeholders, informees, and witnesses

These three words come up whenever visibility is discussed, and the vault example defines them as follows:

- A **stakeholder** is a signatory, who authorizes the contract, or a contract observer, who sees the contract without authorizing it.
- An **informee** is a party the ledger records as seeing one event.
- A **witness** is an informee of a node, or of any ancestor of that node in the transaction.

One rule is easy to miss: naming a party in a contract field gives that party no visibility. In the vault example, `BorrowPosition` carries a `funders` list, but that list is data only. The leak in [Tutorial 2](../tutorials/02-catch-a-privacy-leak.md) comes from adding the line `observer funders`, not from the list itself.

## Divulgence: seeing a contract without being a stakeholder

Because a witness includes the informees of ancestor nodes, a party can see a contract created inside an exercise it is informed of, even when it is not a stakeholder of that contract. This is called divulgence. The contract is sent to the party as part of the transaction, but it is not in the party's active contract set, so the party cannot use it later unless the contract is explicitly disclosed.

Whether a party is informed of an exercise depends on the choice:

- A **consuming** exercise informs the stakeholders of the exercised contract, as well as its actors and choice observers.
- A **non-consuming** exercise informs only the signatories, the actors, and the choice observers.

That difference is why the vault example pins `Market.Borrow` as non-consuming. The funders are contract observers of `Market`, so a consuming `Borrow` would make every funder a witness of the `BorrowPosition` created inside it.

| | Non-consuming `Market.Borrow` (the vault example) | Consuming `Market.Borrow` |
|---|---|---|
| The market after the exercise | Stays active | Is archived |
| Who is informed of the exercise | The operator (signatory) and the borrower (actor) | The operator, the borrower, and the funders (contract observers of `Market`) |
| Who sees the new `BorrowPosition` | The borrower and the operator | The borrower and the operator, plus every funder as a witness |
| Funder on `Main:BorrowPosition` | `not visible` | Visible through divulgence |

The example ships the consuming variant on purpose. In `scenarios/divulgence.scenario.yaml`, the funder is expected to see the nested position, and the run passes. Its twin, `scenarios/divulgence-never-twin.scenario.yaml`, asserts that the funder never sees it and fails on `invariants[0].never` with `OBSERVED-PRESENT`. [Tutorial 2](../tutorials/02-catch-a-privacy-leak.md) runs both.

**Explicit disclosure** is a separate mechanism. A step's `disclose` list names contracts that the acting party cannot see on its own, which must therefore be given to the ledger explicitly. It is allowed only on an exercise step. Corpus case C-04 uses it so that Charlie can fetch a contract of which he is not a stakeholder. Corpus case C-05 shows divulgence: Bob witnesses a fetch through an ancestor exercise; his later use of the contract without disclosure is rejected, and the same use with the contract disclosed commits.

## How an assertion uses the two views

| Assertion | Passes when |
|---|---|
| `visible` | The party's read shows the template. |
| `not_visible` and `never` | The template is absent from a complete read of a confirmed commit, **and** the ledger model says the party is not a witness. |
| `authorizers` | The root authorizer set (a create's signatories, or an exercise's acting parties) equals the list (`exactly`) or contains it (`includes`). |
| `fails` | The step was rejected with the named category. |

A negative assertion therefore needs both views to agree that the party did not see the template. If the read and the ledger model disagree, the result is inconclusive with reason `DERIVED-MISMATCH`, and an inconclusive result fails the run with exit `6`. `cdx` fails closed here on purpose: when the evidence cannot decide, it does not pass quietly.

`invariants[].never` is defined over created-event visibility, so a party who witnesses a create also breaks it. The rule is scoped to a template across the whole scenario: it is checked at every committed step, and it cannot be narrowed to one step or to one owner's contracts. Use `not_visible` when you mean one step, and `never` when the promise covers the whole scenario.

The full outcome table, the reason codes, and the derived report fields are in [Scenario file format](../scenario-format.md#what-cdx-test-does-with-assertions-today).

## What this does not show

A passing run is a regression test for the Daml model in the scenario you tested, not an audit. [What `cdx` does not claim](../what-cdx-does-not-claim.md) sets out the full scope.

## Where to go next

- **See a leak caught:** follow [Tutorial 2: catch a privacy leak](../tutorials/02-catch-a-privacy-leak.md).
- **Read the two views side by side:** [Tutorial 3: debug a failing run](../tutorials/03-debug-a-failing-run.md).
- **Add checks to your own model:** [How to test Daml contract visibility before shipping](../how-to/test-daml-contract-visibility.md).
- **Look up a term:** the [glossary](../reference/glossary.md).
