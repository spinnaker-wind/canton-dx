# M3 S10 design note: `steps[].derived` from the prepared transaction

**Who this is for / You will need.** A reviewer or maintainer of `cdx test`
who wants to know where the derived ledger-model projection of each step now
comes from, how the prepared tree is matched with the committed tree, and which
results the tests demand, before reading the code. You need `SPEC-cdx-v0.3.md`
section 5 (derived projection rules, rules 1, 2 and 6) and section 8
(`steps[].derived`), the derive engine note
[m2-x2-derive-engine.md](m2-x2-derive-engine.md), decisions D-1 to D-3 of
[m2-test-runner-corpus.md](m2-test-runner-corpus.md), and the decoder in
`internal/prepared` (M3 S5, #68). Reading this page contacts no ledger.

**Status.** Written 2026-12-14 (UTC) **before** the code, from the SPEC alone.
M3 plan slice **S10**, issue **#313** (the dedicated tracker, plan M-5), plan
criterion **M3-X8**, independent security review M2 finding **F1**, plan open question **Q-M3-5**.
The oracle tables in sections 6 and 7 are implemented row by row by the Go
tests named in section 8.

## 1. What changes and what does not

It does:

1. **One prepare per step, before its submit (`internal/runner`).** A new
   optional seam `runner.Deps.Preparer` is called with the **exact**
   `ledger.SubmitRequest` the step is about to submit (same act-as parties,
   same encoded command, same disclosed contracts). The production seam in
   `cmd/cdx` (`sandboxPreparer`) re-validates the command with
   `dryrun.Reencode`, builds the prepare request with `dryrun.BuildRequest`
   (command id `<runId>-<stepId>-derive`, or `derive-<sha256 hex of the submit id>`
   when the first form would pass the ledger's 255-byte command id limit;
   never the submit's own id) and calls
   `dryrun.Prepare`, which brackets the call with two ledger-end reads and
   decodes the answer fail-closed with `internal/prepared`. The result is kept
   on the step's `runner.StepRecord.Prepare`; it is never written to a file.
2. **The derived tree is built from the prepared tree only
   (`internal/derive/fromprepared`, new).** Every party set comes from a
   declared proto field of the decoded node: `signatories`, `stakeholders`
   (contract observers = stakeholders minus signatories), `acting_parties`,
   `choice_observers`, and key `maintainers` for a key query, plus the
   `consuming` flag and the presence of `interface_id`. Nothing is taken from
   the committed events' participant-computed lists (`witnessParties`) or from
   what the readers observed. This **replaces decision D-1** (choice observers
   inferred from observation) and **retires D-2** (stakeholders of an
   exercised contract learnt from an earlier created event): the prepared
   exercise node carries both.
3. **A deterministic prepared-to-committed mapping (section 4).** Before a
   derived view is used, the prepared tree and the committed LEDGER_EFFECTS
   events of the same step are matched node by node. Any unmapped, extra or
   disagreeing node gives the step **no derived view** and adds the
   assertion `<step>.derived` with outcome `inconclusive` and reason
   `DERIVED-UNMAPPED`, so the run exits **6**, never 0.
4. **`steps[].derived` is filled** for every committed step whose mapping
   holds: `informees` = the informees of the step's root nodes, `witnesses` =
   every party that witnesses any node of the step (`derive.Result.ReportDerived`,
   unchanged since M2-X2). The report holds ledger party ids;
   `artifact.Normalize` maps them to the symbolic names, as for `observed`.
5. **The normalized corpus goldens** gain a `derived` object on every
   committed step, written by hand from the SPEC (section 6), not copied from
   a run.

It does not:

- Change `schemas/report.v1.json`, `ci.sh`, `.github/`, `tooling/`, `go.mod`,
  `go.sum` or `internal/safeio` (protected paths; plan section 4.0). The
  `derived` object is already in the schema.
- Change `meta.evidenceClass` (Q-M3-5). The value stays `observed`: the
  observed reads are still the evidence that decides assertions, and
  `steps[].derived` is by its name the derived projection. A new value such as
  `observed+derived` is a report contract change and is left to a separate
  flagged **S10-schema** slice if the owner wants it (section 9).
- Change the evaluator (`internal/evaluate`) or the derive engine's rules.
- Change `cdx dry-run` (it sets no Preparer) or the authorizer evidence
  (root actions still come from the committed tree, Spike B).
- Own the #311 INFO-7 divulged nested-node corpus case (S11, independent security review N-1).

## 2. Which tree feeds `steps[].derived` (Q-M3-5, answered)

| Question (Q-M3-5) | Decision |
|---|---|
| Which tree? | The decoded **prepared** transaction of the step, from one `PrepareSubmission` of the same command made right before the submit on the same sandbox, by the same user, for the same act-as parties, with the same disclosed contracts. |
| Must not commit | `dryrun.Prepare` reads the ledger end before and after every prepare call. If the two differ the run **stops** (`runner.ErrPrepareMovedLedger`, exit 2 environment) and nothing is reported as derived. Interpretation never commits (S0 spike rows, M3-X3), so this is a tripwire, not a path. |
| Nested nodes roll up to a step how? | Exactly as in M2-X2: step informees = union of the root nodes' informees; step witnesses = union of every node's witnesses (witness closure flows down only). |
| Party ids to symbolic names? | The derived tree is built twice from the same prepared tree: once with ledger ids for the report (`Normalize` symbolizes them later, as for `observed`), once with the scenario's symbolic names for the evaluator (the inverse of `report.parties`; an id that is not a scenario party is kept as is, and it can never equal a symbolic name because it holds `::`). |
| `meta.evidenceClass` "observed+derived"? | Not in S10 (a report contract change; S10-schema, section 9). |

**Which prepare outcomes give a derived view.** Only an interpretable,
decoded prepared tree of a step that then **committed**, and whose mapping
(section 4) holds. In every other case the step has no derived view
(`derived` absent, absence claims `DERIVED-UNAVAILABLE` as before):

| Prepare | Submit | Derived view | Extra assertion |
|---|---|---|---|
| tree | committed | yes, if the mapping holds | `<step>.derived` inconclusive `DERIVED-UNMAPPED` if it does not |
| rejected (ledger decision) | rejected | none (nothing committed) | none |
| rejected | committed | none | `<step>.derived` inconclusive `DERIVED-UNMAPPED` (the two answers disagree) |
| environment failure, or the decoder refused the tree | committed | none | `<step>.derived` inconclusive `DERIVED-UNAVAILABLE` |
| tree or anything | rejected / not run | none | none |
| ledger end moved across the prepare | (not submitted) | run stops, exit 2 | (no report) |
| not attempted (no Preparer: `cdx dry-run`'s setup steps, unit tests) | any | none | none |

The production pipeline always sets the Preparer (pinned by
`TestOSPipelineSetsPreparer`), so in `cdx test` and `cdx matrix` every
committed step either has a mapped derived view or an inconclusive
`<step>.derived` assertion.

## 3. Building the derive tree from the prepared tree (declared fields only)

| Prepared node kind | `derive.Node` | Fields read (all declared proto fields) |
|---|---|---|
| `create` | `KindCreate` | signatories; observers = stakeholders minus signatories |
| `exercise` | `KindExercise` | signatories; observers = stakeholders minus signatories; actors = acting_parties; choice observers = choice_observers; consuming; interface = interface_id present |
| `fetch` | `KindFetch` | signatories; observers = stakeholders minus signatories; actors = acting_parties |
| `query_by_key` | `KindLookupByKey` | key maintainers |
| `rollback` | `KindRollback` | children only |

Two trees are built from it:

- **Report tree**: every node above. It is the full ledger-model projection
  of SPEC section 5, so `steps[].derived` includes, for example, the
  signatories of a fetched contract.
- **Comparison tree** (the evaluator's `evaluate.Derived`): the report tree
  **without fetch nodes**, and without a rollback node that is left with no
  children once its fetches are removed. Reason (D-3, kept): the observed
  source, LEDGER_EFFECTS, never carries fetch events, so a fetch node can
  never be compared with an observation; keeping it would report every
  fetching actor and fetched-contract signatory as "observed absent, derived
  witness" (a `CDX-W-DERIVED-MISMATCH` the API, not the model, causes). A
  fetch is always a leaf, so dropping it changes no other node's witnesses.
  A committed fetch by key is also omitted from the comparison tree, but its template is carried beside it (evaluate.Derived.KeyFetches), where it adds C-07 to the assertions on that template and a row to the matrix, without making any party a witness. Rollback and key-query nodes stay: the derive engine marks them and every
  node beneath a rollback as unverified (C-07, C-08), which only ever makes
  an assertion inconclusive.

Node ids: a mapped node takes the committed event's `nodeId` (decimal), so
the evaluator's template map and any diagnostic refer to the committed node;
fetch, key-query and rollback nodes, which have no committed counterpart,
take `p<pre-order index>`, which cannot collide with a decimal id. The
templates of the comparison tree come from the prepared node's
`template_id` (`package_id:Module:Entity`).

## 4. The mapping rule (deterministic ordering, M-7)

**Prepared side, P.** Walk the prepared tree in pre-order: roots in
transaction order, then each node's children in transaction order (the
decoder keeps both orders). Keep a node only if it is a committed effect:
kind `create` or `exercise` and **not** inside a rollback subtree. Fetch,
key-query and rollback nodes, and every node under a rollback, are skipped.
For each kept node record the index (in P) of its nearest kept ancestor, or
-1 for none.

**Committed side, C.** The step's LEDGER_EFFECTS `CreatedEvent` and
`ExercisedEvent` elements, sorted by `nodeId` (pre-order on the ledger). The
parent of an event is the nearest earlier exercise whose
`[nodeId, lastDescendantNodeId]` range holds it, or -1.

**Match.** `len(P) == len(C)`, and for every index i, P[i] and C[i] agree on:

1. kind (create with `CreatedEvent`, exercise with `ExercisedEvent`);
2. template: the `Module:Entity` part of both template ids is equal, and the
   package name is equal when the committed event carries one;
3. parent index;
4. for an exercise: `choice`, `consuming`, interface presence, and the
   acting-party set;
5. for a create: the signatory set and the observer set (= prepared
   stakeholders minus signatories) must equal the committed event's lists.
   A committed create that does not carry both lists cannot be compared and
   is refused too (fail closed, the independent security review of PR #308 LOW-2 stance).

Contract ids are **not** compared: a contract created in the same
transaction has a local (unsuffixed) id in the prepared tree and a suffixed
id once committed. Party ids are compared as ledger ids, before any symbolic
mapping. Any failure gives `fromprepared.ErrUnmapped` with the index of the
first disagreeing node and the rule number (no ledger text is echoed).

The rule depends only on the order of the two lists, never on prepared
`node_id` strings, map iteration or time: two runs over the same inputs give
byte-identical reports (`TestDerivedIsDeterministic`).

## 5. Removal of D-1 and D-2 from `cmd/cdx/testevaluate.go`

`inferChoiceObservers`, `learnStakeholders`, the `known` stakeholder map and
the `evidenceConfig` switches `stakeholders`, `choiceObservers` and
`closureOnly` are deleted. Their guard tests are replaced by the S10 tests of
section 8. `evidenceConfig` keeps one mutation switch, `preparedChoiceObservers`
(production: on); off, the comparison tree is built with every exercise's
choice observers dropped, which is the "remove the prepared-tree
choice-observer source" twin required by #313. Root actions for
`authorizers` and the committed-events malformation check (PR #308 LOW-1)
are unchanged.

## 6. Spec-derived oracle: corpus `steps[].derived` (normalized, symbolic)

Written from the Daml templates in `corpus/*/daml` and SPEC section 5 only.
`I` = informees of the step's roots, `W` = witnesses of any node. Steps that
are rejected (expected `fails`) have no `derived`.

| Row | Case / step | Prepared tree (SPEC reading) | Expected `derived` |
|---|---|---|---|
| G01 | C-01 create-note | create ObservedNote sig Alice, obs Bob | I = {Alice, Bob}, W = {Alice, Bob} |
| G02 | C-02 create-watchable | create Watchable sig Alice, obs Bob | I = W = {Alice, Bob} |
| G03 | C-02 ping | non-consuming Ping: sig Alice, obs Bob, act Alice, cobs Charlie | I = W = {Alice, Charlie} (Bob not informed) |
| G04 | C-02 close | consuming Close: sig Alice, obs Bob, act Alice, cobs Charlie | I = W = {Alice, Bob, Charlie} |
| G05 | C-03 create-parent | create Parent sig Alice | I = W = {Alice} |
| G06 | C-03 spawn-child | non-consuming SpawnChild (sig Alice, act Alice, cobs Bob) -> create Child (sig Alice) | I = {Alice, Bob}, W = {Alice, Bob} |
| G07 | C-04 create-target | create Target sig Alice, obs Bob | I = W = {Alice, Bob} |
| G08 | C-04 create-gate | create FetchGate sig Alice, obs Charlie | I = W = {Alice, Charlie} |
| G09 | C-04 read-target | non-consuming ReadTarget (sig Alice, obs Charlie, act Charlie) -> fetch Target (sig Alice, obs Bob, act Charlie) | I = {Alice, Charlie}, W = {Alice, Charlie} (Bob, the Target observer, is not informed of a fetch) |
| G10 | C-05 create-secret | create Secret sig Alice | I = W = {Alice} |
| G11 | C-05 create-gate | create Gate sig Alice, obs Bob | I = W = {Alice, Bob} |
| G12 | C-05 create-grant | create Grant sig Alice, obs Bob | I = W = {Alice, Bob} |
| G13 | C-05 reveal | consuming Reveal (sig Alice, obs Bob, act Alice) -> fetch Secret (sig Alice, act Alice) | I = {Alice, Bob}, W = {Alice, Bob} (Bob witnesses the fetch only via the ancestor) |
| G14 | C-05 use-without-disclosure | rejected (not_found) | no `derived` |
| G15 | C-05 use-with-disclosure | non-consuming UseSecret (sig Alice, obs Bob, act Bob) -> fetch Secret (sig Alice, act Bob) | I = {Alice, Bob}, W = {Alice, Bob} |
| G16 | C-09 create-joint | create Joint sig Alice, Bob | I = W = {Alice, Bob} |
| G17 | C-09 both, both-again | non-consuming Both: sig Alice, Bob, act Alice, Bob | I = W = {Alice, Bob} |
| G18 | C-10 create-proposal | create Proposal sig Alice, obs Bob | I = W = {Alice, Bob} |
| G19 | C-10 accept | consuming Accept (sig Alice, obs Bob, act Bob) -> create Agreement (sig Alice, Bob) | I = {Alice, Bob}, W = {Alice, Bob} |
| G20 | C-11 create-guarded | create Guarded sig Alice, obs [Bob] | I = W = {Alice, Bob} |
| G21 | C-11 mutant create-guarded | create Guarded sig Alice, obs [Bob, Carol] | I = W = {Alice, Bob, Carol} |
| G22 | C-12 create-note | create Note sig Alice, obs Bob | I = W = {Alice, Bob} |

No assertion outcome of any corpus case changes: the evaluator's derived
view of every asserted (party, template) pair is the same as under D-1/D-2
(checked row by row against section 3 of m2-test-runner-corpus.md).

## 7. Oracle: mapping, F1 and failure rows (unit tests, no sandbox)

| Row | Input | Expected |
|---|---|---|
| M01 | C-02 ping: prepared cobs [Charlie]; committed one ExercisedEvent; Charlie observed it | mapped; derived I = W = {Alice, Charlie}; every assertion passes; no diagnostic |
| M02 (F1) | same, but the planted prepared node has cobs [] while Charlie observed the exercise | not absorbed: `visible[Charlie]` carries an unlisted `CDX-W-DERIVED-MISMATCH` (observed present, derived non-witness); `evaluate.CheckReport` on the written report returns `ErrUnlistedMismatch` and the `checkreport` command exits **1**; `cdx matrix` on the same evidence exits **1** |
| M03 (F1 twin) | same, but prepared cobs [Bob, Charlie] (Bob planted) and Bob did not observe | `not_visible[Bob]` is inconclusive `DERIVED-MISMATCH` with the unlisted diagnostic (observed absent, derived witness); CheckReport exit 1 |
| M04 (#313 mutation) | M01 evidence with `preparedChoiceObservers` off | the mismatch of M02 appears: the prepared choice-observer source is needed |
| M05 | committed events carry a planted `witnessParties` list naming Dave, and Dave's projection holds the event | derived is unchanged ({Alice, Charlie}): no participant-computed list and no observation feeds the derive tree |
| M06 | committed has an extra CreatedEvent the prepared tree lacks | `<step>.derived` inconclusive `DERIVED-UNMAPPED`; no `derived` on the step; `cdx test` exits **6** |
| M07 | prepared has an extra create the committed events lack | same as M06 |
| M08 | template, choice, consuming, acting parties, signatories, observers or parent differs on one node | same as M06, one row per rule of section 4 |
| M09 | prepared tree holds a fetch (C-04 read-target) and a rollback with a create inside | mapping skips them; report tree includes the fetch; comparison tree has no fetch; the rolled-back create is C-08 unverified |
| M10 | prepare rejected, submit committed | `<step>.derived` inconclusive `DERIVED-UNMAPPED`, exit 6 |
| M11 | prepare environment failure, submit committed | `<step>.derived` inconclusive `DERIVED-UNAVAILABLE`, exit 6 |
| M12 | prepare rejected, submit rejected (expected fails) | no `derived`, no extra assertion |
| M13 | ledger end moves across a prepare | runner returns `ErrPrepareMovedLedger`, the step is not submitted, `cdx test` exits 2 |
| M14 | the same records built and written twice; and once with prepared `node_id`s renamed | byte-identical normalized reports |
| M15 | the Preparer receives the step's exact SubmitRequest | same command id base, act-as, command bytes, disclosed contracts; the Preparer runs before SubmitAndWait |
| M16 | source scan of `internal/derive/fromprepared` | it reads only the allowed `prepared.Node` fields (a go/ast test fails on any other selector) |

## 8. Tests that implement the tables

- `internal/derive/fromprepared`: `TestOracleMapping` (M06-M08 rule rows),
  `TestRollbackAndFetchAreSkipped` (M09), `TestContractIDsAreNotCompared`,
  `TestDeclaredFieldsOnly` (M16, go/ast), `TestBuildTrees` (section 3),
  `TestMappingIgnoresPreparedNodeIDs` (M14 second half).
- `internal/runner`: `TestPreparerGetsExactSubmit` (M15),
  `TestPrepareMovedLedgerStopsRun` (M13), `TestPrepareRecorded` (M10-M12 records).
- `cmd/cdx`: `TestDerivedC02Fixture` (M01), `TestF1PlantedChoiceObserverMismatch`
  (M02, M03, including CheckReport and the checkreport exit code),
  `TestMatrixF1PlantedMismatchExits1` (M02, `cdx matrix`),
  `TestPreparedChoiceObserverSourceIsNeeded` (M04),
  `TestDerivedIgnoresParticipantLists` (M05),
  `TestUnmappedNodeExits6` (M06, M07, M10, M11 through the `cdx test`
  pipeline), `TestDerivedIsDeterministic` (M14),
  `TestSandboxPreparer` (prepare never commits: only ledger-end reads,
  the synchronizer lookup and the prepare call reach the ledger, and a moved
  ledger end is an error), `TestPrepareCommandID` (the 255-byte fix),
  `TestOSPipelineSetsPreparer`, and `TestCorpusGoldensDerivedOracle`, which
  reads every committed corpus golden and checks its `steps[].derived`
  against the section 6 table (so a golden edited away from the SPEC fails
  offline, before the live `sdk` job compares it with a run).

## 8a. How a planted disagreement exits 1

`cdx test` keeps its existing contract (docs/scenario-format.md): a
`CDX-W-DERIVED-MISMATCH` diagnostic rides in the assertion's evidence and does
not change that assertion's outcome by itself. The commands that turn an
unexplained one into **exit 1** are the two existing gates: `cdx matrix`
(`matrixExit`: an unexplained disagreement is 1) and `evaluate.CheckReport`
(the `checkreport` command of the `corpus-golden` CI step; `ErrUnlistedMismatch`).
S10 changes neither; it makes the disagreement reachable on the exercise node,
which the D-1 inference made impossible.

## 9. Open points handed on

1. **S10-schema (optional, owner decision).** A `meta.evidenceClass` value
   such as `observed+derived`, if wanted, is an additive report-contract
   change in its own flagged slice. S10 needs no schema change.
2. The live `sdk` job is the first place the new goldens meet a real
   sandbox; a mapping refusal there shows up as `<step>.derived`
   inconclusive (exit 6) on the corpus case, never as a silent pass.
3. #311 INFO-7 divulged nested-node corpus case: S11.
