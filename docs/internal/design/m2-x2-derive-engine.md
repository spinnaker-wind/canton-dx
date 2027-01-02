# M2-X2 design note: the derive engine (derived informees and witnesses)

**Who this is for / You will need.** A reviewer or a maintainer of
`internal/derive` who wants to know which ledger-model rules the
derive engine applies, what it refuses, and which results the tests
demand, before reading the code. You need `SPEC-cdx-v0.3.md` section 5
("Derived projection rules (ledger model)" and rules 1, 2, 5 and 6) and
section 15 (corpus cases C-01 to C-10). Reading this page does not
contact a ledger or a network.

**Status.** Accepted for implementation on 2026-12-12 (UTC). Criterion
M2-X2, issue #288, tracker #72. The tables in this page were written
**before** the code, from the SPEC alone. The Go tests in
`internal/derive/derive_oracle_test.go` implement them row by row, and
`TestOracleTableMatchesDesignNote` fails if a row id exists on one side
only.

## 1. What this change does and does not do

It does:

1. Adds the package `internal/derive`: one **pure** function,
   `derive.Derive(tx)`, that takes a transaction tree (nodes with
   their kind, contract signatories and observers, actors, choice
   observers, consuming flag, key maintainers and children) and returns,
   for every node, its **informees**, its **witnesses**, the witnesses
   that see it **only via an ancestor**, and the SPEC section 5 rule 6
   cases (`C-06`, `C-07`, `C-08`) that make an assertion on it
   unverified. It starts no sandbox, reads no file and makes no network
   call.
2. Keeps the rules in **one table** (`rules` in `derive.go`), one row per
   ledger-model rule, plus a separate witness-closure stage. The
   mutation tests remove each table row in turn, and switch the closure
   stage off, and require at least one oracle row to fail every time.
3. Maps a result onto the Report v1 shape: `Result.ReportDerived()`
   returns the `artifact.Derived` value for `steps[].derived`
   (`informees` = the informees of the step's root nodes;
   `witnesses` = every party that witnesses any node of the step).
4. Refuses a malformed tree (fail closed): every refusal returns a
   sentinel error and no partial result.

It does not:

- **Wire the engine into `cdx test` yet.** The committed
  `LEDGER_EFFECTS` tree that the runner receives does not carry
  **choice observers** on an `ExercisedEvent`, and fetch nodes do not
  appear in it at all (Spike C confirmed both). Filling
  `steps[].derived` from that tree would under-report informees, and
  SPEC section 5 names under-reporting "the dangerous direction". So the
  runner keeps leaving `derived` empty, every corpus golden stays
  byte-identical, and the input source for choice observers is decided
  in M2-X3 (corpus observed + derived), which owns the corpus wiring.
- Evaluate assertions, compute `authorizers`, or emit
  `CDX-W-DERIVED-MISMATCH`; those are the evaluator and agreement issues.
- Decide the C-05 gate. It reports `viaAncestor` per node; whether an
  assertion on such a party is `UNVERIFIED-SEMANTICS:C-05` is the
  evaluator's call once the C-05 corpus case is committed (Spike C: GO).
- Add a dependency. Only the standard library and the existing
  `internal/artifact` package are used.

## 2. Sources of the rules

| Source | What it fixes |
|---|---|
| SPEC §5, derived projection rules, "Informees" | Create: signatories + observers. Consuming exercise: stakeholders (signatories + observers) + actors + choice observers. Non-consuming exercise: signatories + actors + choice observers. Fetch: signatories + actors; contract observers are not informed. Lookup by key: key maintainers. |
| SPEC §5, "Witnesses" | A party witnesses a node if it is an informee of that node or of any ancestor (witness closure). |
| SPEC §5, "Rollback nodes" | No informees of their own; assertions on nodes inside a rollback subtree are unverified (C-08). |
| SPEC §5, "Interface exercises" and rule 6 | Interface exercises are unverified (C-06), and so is everything beneath one, because its witnesses depend on it. Key lookups are unverified (C-07). |
| SPEC §5, "Divulgence" | Report "witnessed via ancestor": `viaAncestor` = witnesses that are not informees. |
| SPEC §8 | `steps[].derived.informees`, `steps[].derived.witnesses`. |
| SPEC §15 | C-01 create with observers, C-02 consuming vs non-consuming with a choice observer, C-03 nested child create, C-04 fetch by a non-stakeholder actor, C-09 multi-actAs, C-10 propose-accept: each has a row below. |

## 3. The rule table

| Rule name | Applies to | Adds to informees |
|---|---|---|
| `create.signatories` | create | signatories |
| `create.observers` | create | contract observers |
| `exercise.signatories` | exercise (consuming and non-consuming) | contract signatories |
| `exercise.actors` | exercise | actors (acting parties) |
| `exercise.choiceObservers` | exercise | choice observers |
| `exercise.consuming.observers` | consuming exercise only | contract observers |
| `fetch.signatories` | fetch | contract signatories |
| `fetch.actors` | fetch | actors |
| `lookupByKey.maintainers` | lookup by key | key maintainers |

A rollback node matches no rule, so it has no informees. **Witness
closure** is a separate stage: witnesses(node) = informees(node) ∪
witnesses(parent); a root's witnesses are its informees. Closure flows
down only, never up, and never across roots. Every party list in a
result is sorted and has no repeats.

## 4. Refusals (fail closed)

| Rule | Sentinel |
|---|---|
| No roots; a rollback at the root | `ErrInvalidTx` |
| Empty or repeated node id; unknown kind; a field the kind does not have (actors or choice observers on a create, children on a create, fetch or lookup, `consuming` or `interface` on a non-exercise, maintainers on anything but a lookup, parties on a rollback); a missing required field (signatories on create, exercise and fetch; actors on exercise and fetch; maintainers on a lookup; at least one child on a rollback) | `ErrInvalidNode` |
| An empty party, a party longer than 255 characters or outside the Daml-LF party grammar (including control and non-ASCII characters), or a whitespace-only party, a party repeated in one list | `ErrInvalidParty` |
| More than `MaxNodes` (10000) nodes, or deeper than `MaxDepth` (128) | `ErrTooLarge` |
| More than `MaxParties` (256) entries in one party list (checked before the entries are examined), or more than `MaxParties` distinct parties across the whole transaction (added in M2-X3, issue #289, from the PR #303 review) | `ErrTooLarge` |

An error names the node by its pre-order index (`node #3`), never by
text from the input, so no ledger-supplied string is echoed.

## 5. The expected-result oracle table

Written from the SPEC before any code. Parties: `Bank`, `Alice`, `Bob`, `Charlie`, `Dave`, `Eve`.
"sig" = contract signatories, "obs" = contract observers, "act" =
actors, "cobs" = choice observers. `I` = informees, `W` = witnesses,
`V` = via ancestor (only listed when not empty), `U` = unverified
cases. Rows D are derivations; rows R are refusals.

| ID | Tree | Expected per node | Step (informees / witnesses) | Spec basis |
|---|---|---|---|---|
| D01 | create sig Alice, obs Bob | I = W = {Alice, Bob} | {Alice, Bob} / {Alice, Bob} | §5 create; C-01 |
| D02 | create sig Alice, Bank; no obs | I = W = {Alice, Bank} | {Alice, Bank} / same | §5 create |
| D03 | consuming exercise: sig Alice, obs Bob, act Alice, cobs Charlie | I = W = {Alice, Bob, Charlie} | same / same | §5 consuming; C-02 Close |
| D04 | non-consuming exercise: sig Alice, obs Bob, act Alice, cobs Charlie | I = W = {Alice, Charlie}; Bob is not informed | same / same | §5 non-consuming; C-02 Ping |
| D05 | consuming exercise: sig Alice, obs Bob, act Dave | I = {Alice, Bob, Dave} | same / same | §5 consuming (actor outside the stakeholders) |
| D06 | non-consuming exercise: sig Alice, obs Bob, act Dave | I = {Alice, Dave} | same / same | §5 non-consuming |
| D07 | fetch: sig Alice, obs Bob, act Charlie | I = {Alice, Charlie}; Bob is not informed | same / same | §5 fetch |
| D08 | non-consuming exercise SpawnChild (sig Alice, act Alice, cobs Bob) → child create (sig Alice) | root I = W = {Alice, Bob}; child I = {Alice}, W = {Alice, Bob}, V = {Bob} | {Alice, Bob} / {Alice, Bob} | witness closure; C-03 |
| D09 | consuming exercise Transfer (sig Bank, obs Alice, act Alice) → child create (sig Bank, obs Bob) | root I = W = {Alice, Bank} (Bob does not witness the parent); child I = {Bank, Bob}, W = {Alice, Bank, Bob}, V = {Alice} | {Alice, Bank} / {Alice, Bank, Bob} | closure flows down only |
| D10 | exercise (sig Alice, act Alice, cobs Eve) → exercise (sig Alice, act Alice) → create (sig Alice) | grandchild create I = {Alice}, W = {Alice, Eve}, V = {Eve}; middle W = {Alice, Eve}, V = {Eve} | {Alice, Eve} / {Alice, Eve} | closure over any ancestor, not just the parent |
| D11 | exercise (sig Charlie, act Charlie) → fetch (sig Alice, obs Bob, act Charlie) | fetch I = W = {Alice, Charlie}; Bob witnesses nothing | {Charlie} / {Alice, Charlie} | §5 fetch; C-04 |
| D12 | consuming exercise Accept (sig Alice, obs Bob, act Bob) → child create (sig Alice, Bob) | root I = {Alice, Bob}; child I = W = {Alice, Bob} | {Alice, Bob} / {Alice, Bob} | C-10 propose-accept |
| D13 | exercise (sig Alice, act Alice) → rollback → create (sig Alice, obs Bob) | rollback I = {}, W = {Alice}, V = {Alice}, U = {C-08}; inner create I = W = {Alice, Bob}, U = {C-08} | {Alice} / {Alice, Bob} | §5 rollback; rule 6 |
| D14 | exercise (sig Alice, act Alice) → lookup by key (maintainers Bank) | lookup I = {Bank}, W = {Alice, Bank}, V = {Alice}, U = {C-07} | {Alice} / {Alice, Bank} | §5 lookup; rule 6 |
| D15 | interface exercise (sig Alice, act Alice, cobs Bob) → create (sig Alice) | root I = {Alice, Bob}, U = {C-06}; child W = {Alice, Bob}, V = {Bob}, U = {C-06} | {Alice, Bob} / {Alice, Bob} | §5 interface; rule 6 |
| D16 | two roots: create (sig Alice, obs Bob) and create (sig Charlie) | first I = W = {Alice, Bob}; second I = W = {Charlie} | {Alice, Bob, Charlie} / same | closure never crosses roots |
| D17 | consuming exercise: sig Alice, obs Bob, act Alice, cobs Alice, Bob (parties overlap) | I = {Alice, Bob}, no repeats | same / same | sets, sorted |
| D18 | consuming exercise: sig Alice, Bob, act Alice, Bob, cobs none | I = {Alice, Bob} | same / same | C-09 multi-actAs |
| R01 | no roots | `ErrInvalidTx` | — | fail closed |
| R02 | node with an empty id | `ErrInvalidNode` | — | fail closed |
| R03 | two nodes with the same id | `ErrInvalidNode` | — | fail closed |
| R04 | unknown kind | `ErrInvalidNode` | — | fail closed |
| R05 | create with no signatories | `ErrInvalidNode` | — | every contract has a signatory |
| R06 | create with a child | `ErrInvalidNode` | — | only exercises and rollbacks have children |
| R07 | create with actors or choice observers | `ErrInvalidNode` | — | a create has no actor |
| R08 | exercise with no actors | `ErrInvalidNode` | — | an exercise has a controller |
| R09 | exercise with no signatories | `ErrInvalidNode` | — | an exercised contract has a signatory |
| R10 | fetch with no actors | `ErrInvalidNode` | — | §5 fetch needs actors |
| R11 | fetch with a child | `ErrInvalidNode` | — | a fetch is a leaf |
| R12 | fetch with choice observers | `ErrInvalidNode` | — | only exercises have choice observers |
| R13 | lookup by key with no maintainers | `ErrInvalidNode` | — | §5 lookup |
| R14 | rollback with no children | `ErrInvalidNode` | — | fail closed |
| R15 | rollback at the root | `ErrInvalidTx` | — | a rollback only appears inside an exercise |
| R16 | rollback with a party field | `ErrInvalidNode` | — | a rollback has no informees |
| R17 | an empty party name | `ErrInvalidParty` | — | fail closed |
| R18 | a party repeated in one list | `ErrInvalidParty` | — | fail closed (ambiguous input) |
| R19 | a party outside the Daml-LF party grammar (including control and non-ASCII characters), a party longer than 255 characters (ASCII, so bytes equal characters), or a whitespace-only party | `ErrInvalidParty` | — | fail closed |
| R20 | a tree deeper than MaxDepth | `ErrTooLarge` | — | bounded work |
| R21 | more than MaxNodes nodes | `ErrTooLarge` | — | bounded work |
| R22 | `consuming` on a create | `ErrInvalidNode` | — | only exercises consume |
| R23 | `interface` on a fetch | `ErrInvalidNode` | — | only exercises go through an interface |
| R24 | key maintainers on a create | `ErrInvalidNode` | — | maintainers only on a lookup |
| R25 | an exercise with `MaxParties`+1 (257) choice observers | `ErrTooLarge` | — | bounded work: witness closure copies a node's witnesses into every descendant |
| R26 | two creates naming 129 and 128 distinct signatories (257 in the transaction) | `ErrTooLarge` | — | bounded work over the whole transaction |

## 6. Failing twins

- **Party cap (R25, R26; added by issue #289).** `TestMaxPartiesIsInclusive`
  is the passing twin (exactly 256 parties, in one list or over two
  nodes, are accepted). `TestMaxPartiesRefusesBeforeWork` refuses the
  PR #303 review input (400 choice observers on a root with 9,999
  children) and a 100,001-entry list whose last entry is empty, which
  proves the length is checked before the entries.
  `TestMaxPartiesBoundsWork` runs the worst case the caps allow (256
  choice observers on a root with 9,999 children) and requires at most
  128 MiB allocated per call; measured about 97 MB and 80 ms on the
  build box, against about 567 MB and 1.24 s before the cap. To get
  there the walk builds each node's sets as sorted slices with a
  linear merge instead of per-node maps.

- **Rule table mutation:** `TestEveryRuleIsNeeded` removes each row of
  `rules` in turn and requires at least one D row to fail;
  `TestWitnessClosureIsNeeded` switches the closure stage off and
  requires D08, D09 and D10 to fail (D11 holds without closure, because the fetch actor is already an informee). `TestMutatedRuleCanBeCaught`
  widens the fetch rule to inform contract observers and the
  non-consuming rule to inform observers, and requires D04 and D07 to
  fail, so a rule that is too wide is caught as well as one that is
  missing.
- **Every refusal:** the R rows, each a one-change twin of a valid tree,
  and `TestRefusalHasNoPartialResult` requires an empty result with each.
- **Oracle checker:** `TestOracleCheckerCanFail` feeds the checker a row
  with a wrong informee set, a wrong witness set, a wrong via-ancestor
  set, a wrong unverified list and a wrong step projection, and requires
  each to be reported.
- **Errors echo nothing:** `TestErrorsDoNotEchoInput` puts a marker in every
  id and party of each refused tree and requires it to be absent from
  the error text.

## 7. Open points handed on

> **Update (M3 S10, issue #313).** Point 1 is closed: `cdx test` now fills
> `steps[].derived` from the decoded prepared transaction; see
> [m3-s10-steps-derived.md](m3-s10-steps-derived.md).

1. **Input source for exercise choice observers (M2-X3).** The committed
   tree lacks them. Options: the T1 prepared transaction (needs the #68
   decoder), or a per-node witness read. Until one is chosen, the runner
   does not fill `steps[].derived`.
2. **Authorizers (evaluator slice).** Spike B derives root authorizers
   from the committed tree; that is not part of this engine.
3. **C-05 gate (evaluator slice).** Uses `viaAncestor`.
