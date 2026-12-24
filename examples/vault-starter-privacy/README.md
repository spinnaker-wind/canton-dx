# vault-starter-privacy

**Clone note.** This example lives in the repository (not in the release archive). Clone the repository first: `git clone https://github.com/spinnaker-wind/canton-dx.git && cd canton-dx/examples/vault-starter-privacy`.

**Who this is for / You will need.** A Daml developer who wants to see, in a few hundred lines
of commented Daml and three scenario files, how `cdx test` checks who can see what
in a vault-shaped model, and how to prove that a check can fail. You need the
pinned Daml package manager (`dpm`) 1.1.3, Daml SDK 3.7.4, a JDK 21 and `cdx`
(see [docs/quickstart.md](../../docs/quickstart.md)). Reading this page needs
nothing installed. Nothing here contacts a network; `cdx test` runs a
throwaway local sandbox.

A **scenario file** is a YAML file that tells `cdx test` which parties exist
and which creates and exercises to run, in order, against a local sandbox, and
what each party must or must not see (format:
[docs/scenario-format.md](../../docs/scenario-format.md)). A **stakeholder** is
a signatory (it authorizes the contract) or a contract observer (it sees the
contract without authorizing it). An **informee** is a party the ledger
records as seeing one event. A **witness** is an informee of a node or of any
ancestor of that node, so a party that is informed of an exercise also sees
every contract created inside it.

This is **not** a lending protocol. It is a deliberately tiny model with one
market, one borrower and one funder. Interest is a fixed simple charge added
when a loan opens, and nothing is ever liquidated. It demonstrates, before a
full vault exists, the privacy properties a vault needs. It was built from the
`multi-party` template of `cdx new` (same layout, same `daml.yaml`, same SDK
pin) and adds only what is listed under "Files".

> **Status.** The Go tests in this directory run in `./ci.sh all-go` and check
> that the files agree with each other. The live run of the Daml, the scenarios,
> the mutation twin and the divulged case is the `example-check` step of the
> `sdk` job (see the
> [operator guide](../../docs/ci-process-hardening.md), section 10), which runs
> `dpm build`, `dpm test` and the four `cdx test` runs below and checks the
> results by report assertion id. The `sdk` job of `ci.yml` on `main` runs
> `example-check`, so the "expected" results below are checked by that live
> run on every push and pull request.

## Files

| File | What it is |
|---|---|
| `daml.yaml` | The package manifest, byte for byte what `cdx new --template multi-party` writes (SDK 3.7.4, Daml-LF 2.3). |
| `.gitignore` | Build output and local tool state, as generated. |
| `daml/Main.daml` | The model: `Market`, `FunderDeposit`, `BorrowPosition`. |
| `daml/MainTest.daml` | Daml Script tests that `dpm test` runs (business rules and ACS visibility). |
| `daml/Divulgence.daml` | The consuming variant used by the divulged nested-node case. Not used by `Main`. |
| `scenarios/main.scenario.yaml` | The scenario with the two invariants. |
| `scenarios/divulgence.scenario.yaml` | The divulged nested-node case (passes, exit 0). |
| `scenarios/divulgence-never-twin.scenario.yaml` | Its failing twin (fails by design, exit 1). |
| `mutations/inv2-borrowposition-funders-observer.recipe` | Data describing the mutation (file, anchor line, inserted line). |
| `mutate.sh` | Makes a **temporary mutated copy** of the example from the recipe. |
| `example_test.go` | Go tests that keep all of the above consistent. |

## The model

- `Market`: signatory `operator`; contract observers are the funders and the
  borrower. Fields: asset, `rateBps` (simple interest in basis points), and
  `lltvBps` (loan-to-value limit in basis points).
- `FunderDeposit`: signatories funder and operator. No observers.
- `BorrowPosition`: signatories borrower and operator. No observers. It holds
  collateral and debt, and a `funders` list that is **data only**: naming a
  party in a field gives it no visibility.
- Choices: `Market.Deposit` (controller: the depositing funder), `Market.Borrow`
  (controller: the borrower, fails above the loan-to-value limit) and
  `BorrowPosition.Repay` (controller: the borrower, archives the position and
  returns the debt).

## Pinned decision: `Market.Borrow` is non-consuming

`Market.Borrow` is a **non-consuming** choice, and so is `Market.Deposit`.
`BorrowPosition.Repay` is consuming. This is pinned in the Daml comments, in
this page and in
the maintainer design note for this example, and a Go
test fails if any of them changes alone.

Why it matters: the funders are contract observers of `Market`. The ledger
informs a **consuming** exercise's stakeholders, so a consuming `Borrow`
would make every funder an informee of the exercise and therefore a **witness**
of the `BorrowPosition` created inside it, even though no funder is a
stakeholder of that position. A **non-consuming** exercise informs only the
signatories, the actors and the choice observers, so no funder is informed. The
same reasoning keeps the borrower from witnessing a `FunderDeposit`.

## The two invariants, by stable id

The report names each invariant by its position in the `invariants` list of
`scenarios/main.scenario.yaml`, so the id is stable as long as the list order
is. Do not reorder, insert before or delete these two entries without
updating this page, the design note and `example_test.go`.

| Name | Report assertion id | Meaning | Expected |
|---|---|---|---|
| INV-1 | `invariants[0].never` | `Borrower` never sees a `FunderDeposit` at any step (and does see their own `BorrowPosition`: the `borrow` step asserts it visible). | pass, exit 0 |
| INV-2 | `invariants[1].never` | `Funder` never sees any `BorrowPosition` at any step. Defined over created-event visibility: no create event of a `BorrowPosition` reaches the funder, as stakeholder or as witness. | pass, exit 0 |

Negative visibility is stated only in the invariants, so a failure names
exactly one assertion.

## Run it

```sh
# illustrative: not run by the documentation snippet harness
cd examples/vault-starter-privacy
dpm build
dpm test
cdx test scenarios/main.scenario.yaml
cdx matrix scenarios/main.scenario.yaml
cdx test scenarios/divulgence.scenario.yaml
```

`cdx test` exits 0 when every assertion passes and 1 when one fails.

## The mutation twin: prove invariant 2 can fail

The twin adds one line, `observer funders`, to `BorrowPosition`. Every funder
then becomes a stakeholder and sees each position, so INV-2 must fail. The edit
is made on a **temporary copy**; the files in this directory are never changed.

```sh
# illustrative: not run by the documentation snippet harness
copy="$(mktemp -d)/mutant"
./mutate.sh "$copy"
cd "$copy"
cdx test scenarios/main.scenario.yaml   # must exit exactly 1 and name invariants[1].never
```

Exit 1 with `invariants[1].never` in the output is the pass condition. Exit 4
is a Daml compile error (and exit 2 is an environment error such as a missing `dpm` or Daml SDK), different failures that do **not** count: they would mean
the mutant does not compile. The unmutated example must pass in the same step.
`example_test.go` applies the same edit in Go to a temporary copy and checks
that exactly one line was added to `daml/Main.daml`, that the copy still loads
with the strict scenario loader, that the id in the recipe is the second
invariant, and that `mutate.sh` makes a byte-identical copy.

## The divulged nested-node case

This is the divulgence regression case: before it, no committed case asserted that a party can see a contract
that is nested under an exercise it is informed of, without being a stakeholder.
Divulgence here means exactly that: the contract is sent to the party in the
transaction, but it is not in the party's active contract set.

`daml/Divulgence.daml` defines `ConsumingMarket`, which is `Market` with a
**consuming** borrow (`ConsumingBorrow`), and the nested `DivulgedPosition`.
`scenarios/divulgence.scenario.yaml` runs it. Expected outcomes, written from
Canton witness closure before any live run:

| Assertion id | Expected | Why |
|---|---|---|
| `create-consuming-market.expect.visible[Funder][Divulgence:ConsumingMarket]` | pass | A create informs its signatories and observers. |
| `consuming-borrow.expect.visible[Borrower][Divulgence:DivulgedPosition]` | pass | The borrower is a signatory of the position. |
| `consuming-borrow.expect.visible[Funder][Divulgence:DivulgedPosition]` | pass, derived `witness`, observed `present` | The funder is an informee of the consuming exercise (contract observer), so it witnesses the nested create without being a stakeholder. This is the divulged nested-node assertion. |
| `consuming-borrow.expect.authorizers` | pass | The root exercise's controller is the borrower. |

Exit 0. C-05 (divulgence) is verified on the pinned SDK, so these assertions
are decided, not inconclusive. The twin
`scenarios/divulgence-never-twin.scenario.yaml` asserts the opposite
(`invariants[0].never` for the funder and `DivulgedPosition`) and must fail
with `invariants[0].never`, reason `OBSERVED-PRESENT`, exit 1. The Daml
Script test `divulgenceScript` shows that the funder's ACS query returns
nothing in the same situation, which is why a ledger-effects check is needed.

## What a pass does not prove

> Scope: ledger-model visibility for this scenario, party set, API query and
> read interval. Not evidence about which validators host or see data,
> synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends,
> logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing
> run is a regression test for the Daml model, not an audit.

## Where to go next

- [docs/scenario-format.md](../../docs/scenario-format.md): the scenario format and the assertion keys.
- [docs/cdx-new.md](../../docs/cdx-new.md): the `multi-party` template this example is built from.
