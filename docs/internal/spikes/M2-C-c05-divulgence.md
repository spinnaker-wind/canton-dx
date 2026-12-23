# M2 Spike C: C-05 divulgence reproducibility vs "inconclusive fails CI"

- Status: Resolved ("C-05 passes"). Live runs on 2026-12-12 (UTC); this note records the result in the repository.
- Issue: #286 (input to M2-X3).
- Pins: `dpm` 1.1.3, Daml SDK / Canton sandbox 3.7.4 (no authentication, as in M1).

## Question

Can C-05 (divulgence, with and without disclosure) be made to pass
reproducibly on the pinned SDK, where observed and derived agree? SPEC
section 15 allows divulgence assertions to ship as documented-inconclusive if
C-05 cannot pass, but section 5 rule 5 says inconclusive is exit 6 with no
warn or skip mode.

## Runs tried (live, pinned SDK)

A scratch model with `Secret` (signed by Alice only), `Gate` (Alice
signatory, Bob observer) whose consuming choice `Reveal` fetches the Secret,
and `Grant` (delegate Bob, controller of `UseSecret`, which fetches the
Secret with Alice's authority).

| Step | Result |
|---|---|
| Control before reveal: Bob `UseSecret` without disclosure | 404 `CONTRACT_NOT_FOUND` |
| Alice exercises consuming `Gate.Reveal` (nested fetch of Secret) | 200 |
| LEDGER_EFFECTS view of Bob in the reveal window | sees `Gate.Reveal`: Bob is an ancestor witness; no Fetch event appears |
| LEDGER_EFFECTS view of Carol | empty |
| ACS of Bob after reveal | Secret not in Bob's ACS |
| **C-05 without disclosure:** Bob `UseSecret` after witnessing | **404 `CONTRACT_NOT_FOUND`** (expected to fail: confirmed) |
| **C-05 with explicit disclosure:** Bob `UseSecret` with the Secret's `createdEventBlob` | **200** (expected to succeed: confirmed) |

An earlier run used a non-consuming `Reveal`; Bob did not witness it, because
contract observers are not informees of a non-consuming exercise. The
consuming choice fixed that.

## Conclusion

**C-05 passes.** On the pinned SDK, witnessing a contract via an ancestor
(divulgence) does not let a party use it later; later use needs explicit
disclosure, and the divulged contract is not in the witness's ACS. This is
the SPEC section 15 C-05 expectation. The documented-inconclusive fallback
(exit 6 with `UNVERIFIED-SEMANTICS:C-05`) was not needed.

## Expected observed/derived table for C-05 (from the spec, before any golden)

| Row | Step | Assertion | Expected |
|---|---|---|---|
| C05-1 | Alice exercises consuming `Gate.Reveal` | visible Bob: Gate | pass |
| C05-2 | Bob uses Secret without disclosure | fails category `not_found` | pass |
| C05-3 | Bob uses Secret with explicit disclosure | step commits | pass; exit 0 |

## Where it landed on `main`

- PR #307, commit `11e00719a0cf3aa49bc2ddb8eaa8fb17bb81c119` ("fix(evaluate):
  read reports strictly in CheckReport and carry Cause through the runner"):
  design note [docs/design/m2-test-runner-corpus.md](../design/m2-test-runner-corpus.md)
  with the C-05 oracle rows C05-1..C05-3 and decisions D-3 (fetch nodes) and
  D-4 (a 404 `CONTRACT_NOT_FOUND` is a `not_found` rejection).
- PR #309, commit `3e710f6a3b80b304d01df1cc3c4e26158c22d926`: the corpus case
  `corpus/c05-divulgence`, run twice and byte-compared in
  `./ci.sh corpus-golden`, exit 0 with the golden.
