# M2-X3 / M2-X5 design note: the assertion evaluators

**Who this is for / You will need.** A reviewer or a maintainer of
`internal/evaluate` who wants to know how each scenario assertion
(`visible`, `not_visible`, `authorizers`, `fails` and the `never`
invariant) is decided, which reason code each outcome carries, and which
results the tests demand, before reading the code. You need
`SPEC-cdx-v0.3.md` section 5 (rules 1, 2, 5 and 6), section 6 (the
assertion definitions) and section 8 (`assertions[]`), plus the derive
engine note [m2-x2-derive-engine.md](m2-x2-derive-engine.md) and the M2
Day-1 spike decisions (Spike B: `authorizers` from the committed tree,
`minimalActAs` refused; Spike C: C-05 reproducible, but gated until its
corpus case is committed). Reading this page does not contact a ledger
or a network.

**Status.** Accepted for implementation on 2026-12-12 (UTC). Criteria
M2-X3 and M2-X5, issue #289, tracker #72. The oracle table in section 5
was written **before** the code, from the SPEC alone. The Go tests in
`internal/evaluate/evaluate_oracle_test.go` implement it row by row, and
`TestOracleTableMatchesDesignNote` fails if a row id exists on one side
only.

## 1. What this change does and does not do

It does:

1. Adds the package `internal/evaluate`: one **pure** function,
   `evaluate.Evaluate(in)`, that takes the scenario's assertions
   (`scenario.Expect` per step and `scenario.Invariant`, exactly as the
   M2-X1 loader stores them) and, per step, the evidence the runner
   holds: the step status (committed, rejected with a category, not
   run), whether the commit was confirmed (rule 2 (b)), each party's read
   of the step window with its rule 2 status and the templates it
   returned, the committed root actions, and the derived projection from
   `internal/derive` with the template of each node. It returns one
   `Entry` per assertion: id, outcome (`pass`, `fail`, `inconclusive`),
   reason code and structured evidence. It starts no sandbox, reads no
   file and makes no network call.
2. Aggregates: `Result.Code()` is `exitcode.FromOutcomes` of every entry,
   so any fail is exit 1, otherwise any inconclusive is exit 6, and exit
   0 needs at least one entry and every entry a pass. No assertion at all
   is exit 6 (issue #139). There is no warn or skip mode (rule 5).
   `Result.Assertions()` gives the Report v1 `assertions[]` values with
   `evidence` and `reason`.
3. Applies SPEC rule 6 to every assertion: the C-06 (interface), C-07
   (key lookup) and C-08 (rollback) flags of the derive engine, and C-05
   (a party that witnesses the target only via an ancestor), make an
   assertion `inconclusive` with reason `UNVERIFIED-SEMANTICS:<case>` and
   list the cases under `evidence.unverified`. This is how the flags that
   `derive.Result.ReportDerived()` leaves out of `steps[].derived` reach
   the report (independent security review follow-up 2 from the PR #303 review).
4. Folds in independent security review follow-up 1 from the PR #303 review: the derive
   engine refuses more than `MaxParties` (256) parties in one list or in
   one transaction with `ErrTooLarge`, and builds witness sets as sorted
   slices instead of per-node maps. See the derive note (rows R25, R26
   and section 6).

It does not:

- **Wire the evaluator into `cdx test`.** The runner does not yet build
  the evidence: per-party read statuses for every rule 2 branch, the
  root actions, the category of a rejection (the ledger error code to
  category map is pinned per corpus case), and a derived tree with
  choice observers (the committed LEDGER_EFFECTS tree lacks them, see
  the derive note, section 7). Until that lands with the corpus cases
  (issue #292), `cdx test` keeps refusing a scenario with assertions
  (exit 4), so no assertion can pass unchecked. Because the evaluator
  answers `DERIVED-UNAVAILABLE` when no derived view is given, wiring it
  early could never turn a missing derived tree into a pass.
- Emit the `CDX-W-DERIVED-MISMATCH` diagnostic: that is issue #291, now
  done in [m2-x6-agreement.md](m2-x6-agreement.md). `authorizers` is
  decided on the committed tree alone (Spike B), so it has no observed
  versus derived comparison. The evaluator already gives the
  `DERIVED-MISMATCH` reason.
- Inject read faults: issue #290 drives each rule 2 branch from the read
  path; here each branch is an input value with its own oracle row.
- Evaluate `minimalActAs`: the loader refuses it (Spike B).
- Add a dependency. Only the standard library and existing internal
  packages are used.

## 2. Decision rules

**Matching a template.** An assertion names `Module:Entity` or
`#<package name>:Module:Entity`. An observed event or a derived node has
a ledger id (`<package id>:Module:Entity` or `#<package name>:...`) and,
when the ledger sent it, a package name. The `Module:Entity` parts must
be equal. A package-qualified assertion also needs the package name;
when it is not known, or the id cannot be parsed, the answer is
"unknown", which makes the assertion `AMBIGUOUS-TEMPLATE`
(inconclusive). An event of another package with the same
`Module:Entity` does not match.

**Derived view of (party, template).** Every non-rollback node of the
template is a target node. The party is a derived witness when it is in
the witnesses of a target node. The rule 6 cases are the union of the
targets' `Unverified` lists, plus C-05 when the party is in a target's
`ViaAncestor`. Only C-05 can be marked verified (`Input.VerifiedCases`);
C-06 to C-08 are deferred to product v0.2 and stay inconclusive, so
listing one is refused.

**`visible`** (rule 1, row 1), in order: step not run, inconclusive
`STEP-NOT-RUN`; step rejected, fail `STEP-REJECTED` (nothing committed,
so nothing can be seen); no derived view, inconclusive
`DERIVED-UNAVAILABLE` (rule 6 cannot be checked without it); ambiguous
derived template, `AMBIGUOUS-TEMPLATE`; an unverified case, inconclusive
`UNVERIFIED-SEMANTICS:<case>`; observed present, **pass** (visible gates
on observed alone); ambiguous observed event, `AMBIGUOUS-TEMPLATE`;
absence that is not trustworthy (no read, read status not `complete`,
commit not confirmed), inconclusive `INCOMPLETE-READ:<STATUS>` or
`UNCONFIRMED-COMMIT`; derived says witness, inconclusive
`DERIVED-MISMATCH`; otherwise **fail** `OBSERVED-ABSENT`.

**`not_visible`** (rules 1 and 2), in order: step not run,
`STEP-NOT-RUN`; step rejected, inconclusive `STEP-REJECTED` (a privacy
claim about a step that committed nothing proves nothing); observed
present, **fail** `OBSERVED-PRESENT` (a real leak; reported before rule
6 because a fail can never be mistaken for a pass, and it beats an
inconclusive in the exit code anyway); no derived view,
`DERIVED-UNAVAILABLE`; ambiguous derived template,
`AMBIGUOUS-TEMPLATE`; unverified case, `UNVERIFIED-SEMANTICS:<case>`;
ambiguous observed event, `AMBIGUOUS-TEMPLATE`; rule 2 failure,
`INCOMPLETE-READ:<STATUS>` or `UNCONFIRMED-COMMIT`; derived says
witness, `DERIVED-MISMATCH`; otherwise **pass**.

**`never`** is `not_visible` of (party, template) at every step:
rejected steps are skipped (they commit nothing), the first fail wins,
then the first inconclusive (a step not run is `STEP-NOT-RUN`); a pass
needs at least one committed step, otherwise `NO-EVIDENCE`. The
evidence names the deciding step under `stepId`.

**`authorizers`** (section 6, Spike B): step not run, `STEP-NOT-RUN`;
rejected, fail `STEP-REJECTED`; committed tree unread (`Roots` nil),
inconclusive `OUTCOME-UNREAD`; an interface root, inconclusive
`UNVERIFIED-SEMANTICS:C-06`. The root authorizer set is the union over
the root actions of a create's signatories and an exercise's acting
parties. `exactly` needs equality, `includes` a superset; otherwise fail
`AUTHORIZERS-MISMATCH`. The evidence lists the observed set.

**`fails`**: committed, fail `STEP-COMMITTED`; not run,
`STEP-NOT-RUN`; rejected with an unmapped category, inconclusive
`CATEGORY-UNKNOWN`; same category, **pass**; another category, fail
`CATEGORY-MISMATCH`.

## 3. Entry ids and evidence

| Assertion | Entry id |
|---|---|
| `visible` | `<step>.expect.visible[<party>][<template>]`, one per pair |
| `not_visible` | `<step>.expect.not_visible[<party>][<template>]`, one per pair |
| `authorizers` | `<step>.expect.authorizers` |
| `fails` | `<step>.expect.fails` |
| `never` | `invariants[<n>].never` |

Order: steps in file order and in each step visible, not_visible,
authorizers, fails; then invariants. Evidence holds only strings,
booleans and string lists: `party`, `template`, `step` (status),
`observed` (`present`, `absent`, `ambiguous`, `unread`), `read` (the
read status or `none`), `derived` (`witness`, `non-witness`,
`unavailable`, `ambiguous`), `unverified`, and for the other kinds
`observed` (authorizer set), `exactly` or `includes`, `category` and
`rejectedAs`.

## 4. Refusals (malformed evidence, `ErrInvalidEvidence`)

An empty or repeated step id; a step status other than `committed`,
`rejected`, `not_run`; a reject category on a step that was not
rejected, or one outside `scenario.FailCategories()`; a read with an
empty party or a status outside the seven rule 2 values; a root action
that is not a create or an exercise; a non-rollback derived node with no
parseable template; a verified case other than C-05. The error names a
step, root or node by position only and returns no partial result.

## 5. The expected-result oracle table

Written from the SPEC before any code. Fixture: parties Alice, Bob,
Charlie; template `Iou:Iou` (package name `iou`). "plain" = Alice
creates an Iou with observer Bob (derived witnesses Alice, Bob); a
committed step reads every party completely, Alice and Bob saw the Iou,
the commit is confirmed and the root is a create signed by Alice.
"rolled back" = a lookup by key of the Iou, maintained by Alice and
Bob, sits inside a non-effectful rollback (C-08); "divulged" =
Alice's exercise of another template with choice observer Bob creates
the Iou for Alice, so Bob witnesses it only via the ancestor (C-05);
"interface" = an interface exercise of the Iou with choice observer Bob
(C-06). P = pass, F = fail, I = inconclusive.

| ID | Assertion and evidence | Expected | Spec basis |
|---|---|---|---|
| V01 | visible Alice, plain | P | rule 1: observed present |
| V02 | visible Charlie, plain (absent, complete, derived non-witness) | F `OBSERVED-ABSENT` | rule 1: absent and derived agree |
| V03 | visible Bob, Bob's complete read has no Iou, derived witness | I `DERIVED-MISMATCH` | rule 1: possible read bug |
| V04 | visible Charlie, Charlie's read timed out | I `INCOMPLETE-READ:TIMEOUT` | absence needs a complete read |
| V05 | visible Alice, no derived view | I `DERIVED-UNAVAILABLE` | rule 6 needs the derived view |
| V06 | visible Bob, rolled back | P | observed present; rolled-back nodes are not committed effects |
| V07 | visible Bob, divulged | I `UNVERIFIED-SEMANTICS:C-05` | rule 6 |
| V08 | V07 with C-05 marked verified | P | rule 6: C-05 verified |
| V09 | visible Alice `#iou:Iou:Iou`, Alice's event has no package name | I `AMBIGUOUS-TEMPLATE` | no guess on templates |
| V10 | visible Alice, step rejected | F `STEP-REJECTED` | nothing committed |
| V11 | visible Alice, step not run | I `STEP-NOT-RUN` | outcome unread |
| V12 | visible Bob, interface | I `UNVERIFIED-SEMANTICS:C-06` | rule 6 |
| N01 | not_visible Charlie, plain | P | rules 1 and 2 all hold |
| N02 | not_visible Bob, plain (Bob saw it) | F `OBSERVED-PRESENT` | observed presence; C-11 shape |
| N03 | not_visible Bob, Bob's complete read has no Iou, derived witness | I `DERIVED-MISMATCH` | rule 1 |
| N04 | not_visible Charlie, read `permission_denied` | I `INCOMPLETE-READ:PERMISSION_DENIED` | rule 2 |
| N05 | not_visible Charlie, read `unauthenticated` | I `INCOMPLETE-READ:UNAUTHENTICATED` | rule 2 |
| N06 | not_visible Charlie, read `timeout` | I `INCOMPLETE-READ:TIMEOUT` | rule 2 |
| N07 | not_visible Charlie, read `stream_error` | I `INCOMPLETE-READ:STREAM_ERROR` | rule 2 |
| N08 | not_visible Charlie, read `pruned` | I `INCOMPLETE-READ:PRUNED` | rule 2 |
| N09 | not_visible Charlie, read `not_reached_after` | I `INCOMPLETE-READ:NOT_REACHED_AFTER` | rule 2 (d) |
| N10 | not_visible Charlie, Charlie not read | I `INCOMPLETE-READ:NO_READ` | rule 2 (c) |
| N11 | not_visible Charlie, commit not confirmed | I `UNCONFIRMED-COMMIT` | rule 2 (b) |
| N12 | not_visible Charlie, no derived view | I `DERIVED-UNAVAILABLE` | rule 1: absence needs both sources |
| N13 | not_visible Charlie, rolled back | P | rules 1 and 2; rolled-back nodes are not committed effects |
| N14 | not_visible Bob, interface (Bob saw it) | F `OBSERVED-PRESENT` | a leak is a fail even when unverified |
| N15 | not_visible Charlie, step rejected | I `STEP-REJECTED` | nothing committed, nothing proven |
| N16 | not_visible Charlie `#iou:Iou:Iou`, Charlie saw an `Iou:Iou` of package `other` | P | package names compared |
| N17 | not_visible Charlie `#iou:Iou:Iou`, Charlie saw `#iou:Iou:Iou` | F `OBSERVED-PRESENT` | twin of N16 |
| N18 | not_visible Charlie, Charlie's event id cannot be parsed | I `AMBIGUOUS-TEMPLATE` | no guess on templates |
| A01 | authorizers exactly Alice, root create signed by Alice | P | section 6: create = signatories |
| A02 | exactly Alice, root create signed by Alice and Bank | F `AUTHORIZERS-MISMATCH` | exactly is equality |
| A03 | includes Alice, root create signed by Alice and Bank | P | includes is a superset |
| A04 | includes Charlie, same root | F `AUTHORIZERS-MISMATCH` | twin of A03 |
| A05 | exactly Bob, Alice; root exercise acting Alice, Bob | P | C-09 multi-actAs; order free |
| A06 | exactly Alice; root exercise acting Alice on a contract signed by Bank | P | exercise = acting parties (Spike B) |
| A07 | exactly Alice; root interface exercise | I `UNVERIFIED-SEMANTICS:C-06` | rule 6 |
| A08 | exactly Alice; committed tree unread | I `OUTCOME-UNREAD` | rule 1, row 3 |
| A09 | exactly Alice; step rejected | F `STEP-REJECTED` | nothing was authorized |
| A10 | exactly Alice, Bob; roots: create signed by Alice and exercise acting Bob | P | union over root actions |
| A11 | exactly Alice; step not run | I `STEP-NOT-RUN` | outcome unread |
| F01 | fails authorization; rejected as authorization | P | section 6 |
| F02 | fails authorization; rejected as not_found | F `CATEGORY-MISMATCH` | twin of F01 |
| F03 | fails authorization; step committed | F `STEP-COMMITTED` | the rejection did not happen |
| F04 | fails authorization; rejected, category unmapped | I `CATEGORY-UNKNOWN` | no guess on categories |
| F05 | fails authorization; step not run | I `STEP-NOT-RUN` | outcome unread |
| I01 | never Charlie Iou; two plain steps | P | every step passes |
| I02 | never Charlie; step 2 Charlie saw the Iou | F `OBSERVED-PRESENT` | any step leaks |
| I03 | never Charlie; step 2 Charlie's read timed out | I `INCOMPLETE-READ:TIMEOUT` | rule 2 at any step |
| I04 | never Charlie; both steps rejected | I `NO-EVIDENCE` | nothing committed, rule 5 |
| I05 | never Charlie; step 2 not run | I `STEP-NOT-RUN` | a step was never checked |
| I06 | never Charlie; step 1 plain, step 2 rejected | P | a rejected step commits nothing |
| I07 | never Charlie; step 1 read timed out, step 2 Charlie saw it | F `OBSERVED-PRESENT` | a fail beats an earlier inconclusive |
| G01 | visible Alice and not_visible Charlie, plain | exit 0 | all pass |
| G02 | pass, fail and inconclusive entries | exit 1 | precedence: fail wins |
| G03 | pass and inconclusive entries | exit 6 | rule 5 |
| G04 | no assertion at all | exit 6 | issue #139 |
| X01 | a read status `partial` | `ErrInvalidEvidence` | closed vocabulary |
| X02 | C-06 marked verified | `ErrInvalidEvidence` | C-06..C-08 stay unverified in v0.1.0 |
| X03 | a derived node with no template | `ErrInvalidEvidence` | rule 6 needs every node |
| X04 | two steps with the same id | `ErrInvalidEvidence` | ids are unique |
| X05 | rejected with category `timeout` | `ErrInvalidEvidence` | closed vocabulary |
| X06 | step status `done` | `ErrInvalidEvidence` | closed vocabulary |
| X07 | a fetch as a root action | `ErrInvalidEvidence` | roots are creates or exercises |
| X08 | a reject category on a committed step | `ErrInvalidEvidence` | contradictory evidence |

## 6. Failing twins

- **Every kind can fail.** `TestEveryKindHasAFailingTwin` requires a
  pass row and a fail row for each of visible, not_visible,
  authorizers, fails and never, so a constant "pass" evaluator fails
  the suite.
- **Every guard is needed.** `TestEveryGuardIsNeeded` switches each
  fail-closed guard off in turn and requires named rows to fail: the
  rule 2 completeness guard (V04, N04 to N11, I03), the rule 1 derived
  agreement for absence (N03, N12), the rule 6 guard (V06, V07, V12,
  N13, A07) and the package-name comparison (V09, N16).
- **Unverified flags surface.** `TestUnverifiedCasesAreSurfaced` builds
  an interface exercise (C-06), a key lookup (C-07) and a rollback
  (C-08) and requires, for visible and not_visible, an inconclusive
  entry with the case as reason and in `evidence.unverified`, and an
  exit code other than 0.
- **Oracle checker.** `TestOracleCheckerCanFail` feeds the checker wrong
  outcomes, reasons, errors and codes and requires each to be reported.
- **Errors echo nothing.** `TestErrorsDoNotEchoInput` puts a marker in
  every refused id, status, category and party.
- **Ids and order.** `TestAssertionsAndOrder` pins the entry ids, their
  order and the Report v1 projection.

## 7. Open points handed on

1. **Runner wiring and corpus (issue #292):** build `StepEvidence` in
   `cdx test`, map ledger error codes to categories per corpus case,
   choose the choice-observer source for the derived tree, then remove
   the `noAssertions` refusal.
2. **Agreement rule and diagnostics (issue #291):** done, see
   [m2-x6-agreement.md](m2-x6-agreement.md).
3. **Fault injection on the read path (issue #290).**
