# M3 slice S11: examples/vault-starter-privacy

**Who this is for / You will need.** A maintainer reviewing or extending the
`examples/vault-starter-privacy/` example. You need
[the example's README](../../../examples/vault-starter-privacy/README.md) and
[scenario-format.md](../../scenario-format.md). Reading this page does not
contact a network.

**Status: design note, written spec-first.** Every expected outcome below was
written from SPEC section 5 (and section 23.1 for the example) **before** any
live run. Nothing on this page is an observed result. The first live run is
the `sdk` job step `example-check` added by the follow-up CI slice `S11-ci` (see [m3-s11-ci.md](m3-s11-ci.md)).

## 1. Scope

- **Does:** add `examples/vault-starter-privacy/`, built from the
  `multi-party` template of `cdx new` only; two invariants named by stable
  id; a mutation twin; the divulged nested-node case; Go tests that run in
  `./ci.sh all-go` without `dpm` or a JDK; this note and the README.
- **Does not:** touch `ci.sh`, `.github/`, `tooling/`, `schemas/`,
  `go.mod`, `go.sum`, `internal/safeio`, `docs/quickstart.md` or
  `tooling/quickstart-run.sh`. No new dependency, no new CI mechanism, no
  schema change. Wiring the example into the `sdk` job is the separate,
  flagged slice `S11-ci`.

## 2. Decisions

| ID | Decision | Reason |
|---|---|---|
| S11-D1 | `Market.Borrow` is **non-consuming**. `Market.Deposit` is non-consuming too. `BorrowPosition.Repay` is consuming. | The funders are contract observers of `Market`. A consuming exercise informs the stakeholders of the exercised contract (SPEC section 5, informees table), so a consuming `Borrow` makes every funder an informee and so a witness (witness closure) of the nested `BorrowPosition` create, which breaks INV-2. A non-consuming exercise informs signatories, actors and choice observers only. The borrower and `Deposit` are symmetric (INV-1). |
| S11-D2 | The two invariants are the two entries of the `invariants` list of `scenarios/main.scenario.yaml`: INV-1 is `invariants[0].never` and INV-2 is `invariants[1].never`. | `internal/evaluate` names an invariant assertion `invariants[<n>].never` (scenario-format.md, "What `cdx test` does with assertions today"), so the id is stable while the list order is. A Go test pins the order, party and template of both. |
| S11-D3 | Negative visibility is stated only in the invariants, never also as a step `not_visible`. | A mutation then fails exactly one assertion (`invariants[1].never`), so "naming invariant 2" is unambiguous. |
| S11-D4 | Positive visibility (`visible`) and `authorizers` are stated per step. | They give the invariants something to be true against: a model where nobody sees anything would also pass both invariants. |
| S11-D5 | The mutation is data (`mutations/*.recipe`) applied by `mutate.sh` and by the Go test to a temporary copy. | The checked-in example is never edited in place; two independent appliers must agree byte for byte. |
| S11-D6 | The #311 INFO-7 divulged nested-node case is shipped inside the example (`daml/Divulgence.daml`, two scenarios), not in `corpus/`. | A `corpus/` case must be listed in `ci.sh` (protected path) and carry a golden recorded from a live run. Neither is allowed in this slice. Promoting it to `corpus/` with a live-recorded golden is part of `S11-ci`. |
| S11-D7 | `BorrowPosition` carries a `funders : [Party]` data field that is not an observer. | The mutation then is exactly the single line `observer funders`, and the model teaches that naming a party in a field gives it no visibility. |

## 3. Expected-result oracle (spec-first)

"Outcome" is the assertion outcome; "exit" is the `cdx test` exit code. Rule
numbers are SPEC section 5.

| Row | Scenario | Assertion id | Expected | Basis |
|---|---|---|---|---|
| V1 | main | `create-market.expect.visible[Funder][Main:Market]` and `[Borrower]` | pass | A create informs signatories and observers (stakeholders). |
| V2 | main | `deposit.expect.visible[Funder][Main:FunderDeposit]`, `[Operator]` | pass | Create informees: signatories funder and operator. |
| V3 | main | `borrow.expect.visible[Borrower][Main:BorrowPosition]`, `[Operator]` | pass | Create informees: signatories borrower and operator. |
| V4 | main | `<step>.expect.authorizers` exactly the controller (Operator, Funder, Borrower, Borrower) | pass | Authorizers of a create are its signatories; of an exercise, its controllers (here the actor). |
| I1 | main | `invariants[0].never` (Borrower, `Main:FunderDeposit`) | pass | The non-consuming `Deposit` informs operator and funder only; the `FunderDeposit` create informs funder and operator. The borrower is a witness of no node. Observed absent and derived non-witness agree. |
| I2 | main | `invariants[1].never` (Funder, `Main:BorrowPosition`) | pass | The non-consuming `Borrow` informs operator and borrower only; the create informs borrower and operator; `Repay` informs its stakeholders (borrower, operator). The funder is a witness of no node. |
| M1 | main with the mutation | `invariants[1].never` | **fail**, `OBSERVED-PRESENT`, exit **1** | The funder becomes a stakeholder (observer) of every `BorrowPosition`, so it is an informee of the create. Observed present and derived witness agree. |
| M2 | main with the mutation | `invariants[0].never` | pass | The mutation does not touch `FunderDeposit`. |
| M3 | main with the mutation | any build failure | exit 2, **does not count** | A mutant that does not compile proves nothing. |
| D1 | divulgence | `consuming-borrow.expect.visible[Funder][Divulgence:DivulgedPosition]` | pass, derived `witness`, observed `present` | A consuming exercise informs the stakeholders of `ConsumingMarket`, funder included; witness closure carries that to the nested create; the funder is not a stakeholder of the position (divulgence). Decided, not inconclusive, because C-05 is verified. |
| D2 | divulgence | `create-consuming-market.expect.visible[Funder][Divulgence:ConsumingMarket]`, `consuming-borrow.expect.visible[Borrower][Divulgence:DivulgedPosition]`, `consuming-borrow.expect.authorizers` | pass | Stakeholder create, signatory create, controller of the root exercise. |
| D3 | divulgence twin | `invariants[0].never` (Funder, `Divulgence:DivulgedPosition`) | **fail**, `OBSERVED-PRESENT`, exit **1** | The same witness evidence as D1, asserted the other way. |

## 4. What is verified, and how

- **In `./ci.sh all-go` (this slice):** `examples/vault-starter-privacy/example_test.go`
  checks that every scenario loads with the strict loader and validates; that
  each template, choice and selector exists and points at an earlier step; the
  two invariants by position, party and template; the pinned polarity in Daml,
  README and this note; the mutation on a temporary copy (the checked-in tree is
  hashed before and after) and its equivalence with `mutate.sh`; the SDK pin
  against `tooling/versions.env`, `internal/version` and the `multi-party`
  template output; the layout against that template; and that no file holds a
  template placeholder, a secret-shaped string, an internal path or the owner's
  first name.
- **Not verified here:** that the Daml compiles and that rows V1 to D3 hold on a
  live sandbox. The box that wrote this slice had no `dpm` or JDK, and tools
  are not installed without review. `S11-ci` must run `dpm build`, `dpm test`,
  `cdx test` (rows V1 to I2 and D1, D2 exit 0), the mutation (M1 exit exactly 1
  naming `invariants[1].never`, with the unmutated example passing in the same
  step) and the twin (D3 exit 1), and may then record goldens from a reviewed run.

## 5. Follow-ups, each its own flagged slice

1. `S11-ci` (design note [m3-s11-ci.md](m3-s11-ci.md); the `example-check` step): run the example in the existing `sdk` job (touches `ci.sh` and
   `.github/`). Still open after it: optionally promote the divulged nested-node case to
   `corpus/` with a golden recorded from a reviewed live run.
2. If `Market.Borrow` ever has to become consuming, change the scenario, the
   README, the Daml comments and this note in one commit; the Go test fails
   until all of them agree.
