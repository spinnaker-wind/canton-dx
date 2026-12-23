# M2 Spike B: does the `authorizers` assertion need #61 PrepareSubmission?

- Status: Resolved (GO-WITH-ADAPTATION). Desk analysis on 2026-12-12 (UTC); this note records the result in the repository.
- Issue: #285 (input to M2-X1 and M2-X3).
- Pins: Daml SDK / Canton 3.7.4 protos shipped in `canton-open-source-3.7.4.jar`.

## Question

Can `expect.authorizers` (`exactly` / `includes`) be evaluated in M2 from the
observed transaction tree and the derive engine, without T1
`PrepareSubmission` (#61)? And does `authorizers.minimalActAs`, which the
spec defines by re-running a T1 prepare with each party removed, have to stay
unsupported?

## Evidence (per `authorizers` form)

SPEC section 6 defines `authorizers` over the root action(s) of the step: a
create's signatories, or an exercise's controllers plus signatories as the
ledger model requires.

| Form | Evidence source needed | Result |
|---|---|---|
| `exactly` | Committed LEDGER_EFFECTS root node plus the derive engine | No prepare needed. The root create's `signatories`, or the root exercise's `acting_parties`, give the root authorizer set; `cdx` also knows the declared `actAs`. |
| `includes` | Same as `exactly` | No prepare needed. |
| `minimalActAs` | A counterfactual: would the command still be authorized without one listed party? | Cannot be decided from committed or prepared data. The prepared-transaction `Exercise` node carries only `signatories`, `stakeholders`, `acting_parties` and `choice_observers`, with no separate authorizers field, so a prepared tree gives no more root-authorizer information than the committed tree. The SPEC defines the check through repeated T1 `prepare` calls. Re-submitting with a party removed would commit extra transactions and break rule 2 read windows. |

## Recommendation and decision

`PrepareSubmission` is **not** needed for M2. `exactly` and `includes`
proceed from the committed tree plus derive. `minimalActAs: true` is rejected
as "not supported yet" with exit 4 before the sandbox starts (fail closed).
No part of #61 was pulled into M2, and `cdx dry-run` stays in M3.

## Where it landed on `main`

- PR #297, commit `332f17abba514d810b27e78100c9cebc1654e623` ("scenario:
  publish schemas/scenario.v1.json and load the M2 assertion keys"): the
  loader accepts `authorizers.exactly` and `authorizers.includes` and refuses
  `authorizers.minimalActAs: true` (`internal/scenario/expect.go`, exit 4);
  documented in [docs/scenario-format.md](../../scenario-format.md).
- PR #304, commit `8630b6c54f115228a3a6f2b7b1d40a7ef22ec5ee`: the
  `authorizers` evaluator.
- PR #309, commit `3e710f6a3b80b304d01df1cc3c4e26158c22d926`: the C-09
  multi-actAs corpus case `corpus/c09-multi-actas` (rows C09-1 and C09-2 of
  [docs/design/m2-test-runner-corpus.md](../design/m2-test-runner-corpus.md)),
  which checks `exactly [Alice, Bob]` on a create with two signatories and
  `includes [Alice]` / `exactly [Alice, Bob]` on a two-controller exercise.
  Decision D-6 of the same note records that `minimalActAs` stays refused.
