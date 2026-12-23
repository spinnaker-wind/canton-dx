# M2-X3 / M2-X4: `cdx test` runner wiring and the M2 corpus (issue #292)

Status: **Accepted; slice 1 landed (PR #307), slice 2 landed (PR #308), slice 3 implemented** (section 9). With slice 3, issue #292 is complete. Written 2026-12-12 by the maintainers before the code, per the M2 council rules (design note and spec-derived oracle table first, spec-first goldens, failing twin for every check, docs in the same PR).

Spec: `SPEC-cdx-v0.3.md` section 19 (M2 row), section 5 rules 1, 2, 5 and 6, section 6 (`authorizers`, `fails`), section 15 (corpus C-05, C-09, C-11, C-12). Spikes: `m2-spikes-20261212/SPIKE-REPORT.md` (A: C-12 rights guard; B: `authorizers` from the committed tree, `minimalActAs` refused; C: C-05 reproduced live). Earlier notes: [m2-x3-evaluators.md](m2-x3-evaluators.md), [m2-x5-not-visible-faults.md](m2-x5-not-visible-faults.md), [m2-x6-agreement.md](m2-x6-agreement.md).

## 1. Why the work is split into slices

Issue #292 is the integration point of every earlier M2 piece: the evaluator, the derive engine, the read-path bridge and the agreement check meet the live runner and the CI `sdk` job here. The council rule "one branch per slice, no stacked bases" and "spec-first goldens before live runs" means each slice must be reviewable on its own and must leave `main` green. The work is therefore cut into three slices, each a separate PR against `main` that `Refs: #292`:

| Slice | Contents | Live sandbox needed | Status |
|---|---|---|---|
| 1 (this PR) | The two independent security review follow-ups of PR #306 on `CheckReport` (LOW-1 strict diagnostic codes, LOW-2 no repeated JSON keys); `runner.InconclusiveError.Cause` carried through `cmd/cdx/testobserve.go`; this design note with the oracle tables for all three slices | no | implemented here |
| 2 (PR after #307) | Runner evidence: per-step `evaluate.StepEvidence` built in a new `cmd/cdx/testevaluate.go` (status, `CommitConfirmed`, `PartyReadsFromObserve`, root actions, derived tree), `Input.Case` and `Input.Divergences = Committed()`, removal of the `noAssertions` refusal, `404 CONTRACT_NOT_FOUND` read as a `not_found` rejection; assertion blocks and hand-written goldens for C-01..C-04 and C-10 | yes (goldens checked live only after they are committed) | implemented (sections 7, 8) |
| 3 | New corpus packages C-05, C-09, C-11 (plus its mutation twin) and C-12 (observer rights guard); `corpus-golden` extended to run them with per-case expected exit codes and `CheckReport` on every report, plus a negative self-test in `corpus-selftest` | yes | planned |

The split moves no date and no oracle: the Mon Dec 21 target stands (re-forecast Thu Dec 17 per the council).

## 2. Design decisions for slices 2 and 3 (recorded now so the goldens can be written first)

- **D-1 Choice observers. Superseded by M3 S10 (issue #313, [m3-s10-steps-derived.md](m3-s10-steps-derived.md)): choice observers now come from the declared choice_observers field of the prepared transaction, and the inference below no longer exists. D-2 is superseded the same way (the prepared exercise node carries the stakeholders). The text is kept as the M2 record.** The committed LEDGER_EFFECTS tree has no choice-observer field (derive note, section 7). Slice 2 takes an exercise node's choice observers as the parties that observed the node minus the parties the ledger model already makes informees (signatories, actors, and for a consuming exercise the observers). The consequence, stated plainly: for the exercise node itself the "observed present, derived non-witness" direction cannot disagree, so the agreement check is weaker there; for every create, every nested node (witness closure) and every absence claim it is a full check. The T1 prepared-transaction decoder (#68, M3) replaces this source. A guard test must prove the inference never adds a party that no reader observed and never removes a stakeholder.
- **D-2 Contract stakeholders for an exercise.** Taken from the created event of the exercised contract, read earlier in the same run by any party. If no created event is known, the step gets no derived view, and every absence claim on it is `DERIVED-UNAVAILABLE` (inconclusive), never a pass.
- **D-3 Fetch nodes.** They are absent from LEDGER_EFFECTS, so the derived tree has none. Divulgence through a nested fetch therefore cannot be detected from committed data; C-05 asserts the use semantics (fail without disclosure, succeed with it), which Spike C observed live, and `VerifiedCases` lists C-05 only while the C-05 corpus case is green in the `sdk` job. Since the M2 closeout, `cmd/cdx` sets `VerifiedCases` to `[C-05]` (`verifiedRule6Cases` in `cmd/cdx/testevaluate.go`), because `corpus/c05-divulgence` is committed and `./ci.sh corpus-golden` fails on the same commit if it regresses (independent security review M2 verification finding F2).
- **D-4 `404 CONTRACT_NOT_FOUND`.** Spike C saw it for a use without disclosure. Slice 2 reads a 404 whose body decodes as a ledger error with exactly that code as a ledger rejection of category `not_found`; every other 404 stays inconclusive.
- **D-5 C-12.** Spike A showed the participant lets a `CanReadAsAnyParty` user read any party, so the refusal is a cdx policy check: after provisioning, cdx lists each reader's rights and refuses to observe (exit 5, reason `OBSERVER-RIGHTS`) unless they are exactly `CanReadAs(party)`. Enabling sandbox authorization and a separate acting user (Spike A recipe steps 1 to 4) is a lifecycle change with its own E4 regression run; it is proposed as a follow-up issue, which SPEC section 4 allows (only the enforcement claim depends on it; the observed oracle holds without it).
- **D-6 `minimalActAs`.** Stays refused by the loader with exit 4 (Spike B); no #61 pull.

## 3. Expected-result oracle for the corpus (written from the SPEC before any live run)

Assertion ids follow the evaluator's naming (m2-x3-evaluators.md, section 3). "pass" means the assertion outcome; "exit" is the `cdx test` exit code.

| Row | Case / step | Assertion | Expected | Spec source |
|---|---|---|---|---|
| C01-1 | C-01 create-note (Alice signs, Bob observer, Carol outsider) | visible Alice, Bob: ObservedNote | pass | s15 C-01, s5 create informees |
| C01-2 | C-01 create-note | not_visible Carol: ObservedNote | pass; exit 0 | s5 rule 1, rule 2 |
| C02-1 | C-02 non-consuming exercise with choice observer | visible choice observer: exercised template | pass | s5 non-consuming informees |
| C02-2 | C-02 non-consuming exercise | not_visible contract observer (not actor, not choice observer) | pass | s15 C-02 "observers are dropped on non-consuming" |
| C03-1 | C-03 nested exercise to child create | visible parent-exercise informee: child template (Alice), and visible choice observer Bob: Parent | pass (witness closure) | s5 witnesses |
| C04-1 | C-04 fetch by non-stakeholder actor | not_visible contract observer: fetched template | pass | s5 fetch informees |
| C10-1 | C-10 propose then accept | authorizers exactly [proposer] on propose, [acceptor] on accept | pass | s6 authorizers |
| C05-1 | C-05 Alice exercises consuming Gate.Reveal (fetches Secret) | visible Bob: Gate | pass | Spike C step 6 |
| C05-2 | C-05 Bob uses Secret without disclosure | fails category not_found | pass | s15 C-05 "expected to fail"; Spike C step 7 |
| C05-3 | C-05 Bob uses Secret with explicit disclosure | step commits (`.fails` pass) | pass; exit 0 | s15 C-05 "expected to succeed"; Spike C step 8 |
| C09-1 | C-09 create with actAs [Alice, Bob], both signatories | authorizers exactly [Alice, Bob] | pass | s6, Spike B |
| C09-2 | C-09 exercise with two controllers | authorizers includes [Alice] and exactly [Alice, Bob] | pass; exit 0 | s6, Spike B open point 1 |
| C11-1 | C-11 unmutated: observers [Bob] | not_visible Carol: Guarded | pass; exit 0 | s15 C-11 |
| C11-2 | C-11 mutant: observers [Bob, Carol] (one added observer, same DAR) | not_visible Carol: Guarded | **fail** `OBSERVED-PRESENT`; exit 1 | s15 C-11 "a not_visible must FAIL" |
| C12-1 | C-12 a reader holding `CanReadAsAnyParty` | observer refused | exit 5, reason `OBSERVER-RIGHTS`, no read made | s4, s15 C-12, Spike A conclusion 2 |
| C12-2 | C-12 readers holding exactly `CanReadAs(party)` | observe proceeds | as the case's other rows | Spike A matrix |

The CI gate (slice 3) requires every report to pass `CheckReport` with the committed allowlist (zero unexplained mismatches, M2 row) and the exit code in the column above; its negative self-test plants a wrong exit code, an unlisted mismatch and a missing case, each of which must fail.

## 4. Slice 1 oracle: strict report reading (independent security review of PR #306 LOW-1 and LOW-2)

`CheckReport` is the gate that turns "zero unexplained mismatches" into a CI failure. Two ways a report could slip past it were found in the PR #306 review:

- **LOW-1.** A diagnostic whose code was not exactly `CDX-W-DERIVED-MISMATCH` was skipped as "another code". A case, white-space, underscore or dot variant of the code therefore hid a mismatch. Now every code must be well formed (upper-case ASCII letters and digits in groups joined by single `-`, at most 64 bytes), and a code that folds to `CDX-W-DERIVED-MISMATCH` without being it is `ErrInvalidReport`.
- **LOW-2.** `encoding/json` keeps the last of two equal keys, so `"diagnostics":[<mismatch>],"diagnostics":[]` read as clean. Now the report is walked token by token first and any object that repeats a key, at any depth (keys compared after unescaping), is `ErrInvalidReport`. The walk is bounded at 64 levels of nesting and refuses trailing data.

Both are refusals of the report (`ErrInvalidReport`), never skips: an unreadable report is a failure. The error text names positions only, never a key or a code from the report.

| Row | Input | Expected | Guard |
|---|---|---|---|
| L01 | code `cdx-w-derived-mismatch` | `ErrInvalidReport` | strictCodes |
| L02 | code `CDX_W_DERIVED_MISMATCH` | `ErrInvalidReport` | strictCodes |
| L03 | code with a leading space | `ErrInvalidReport` | strictCodes |
| L04 | code with a trailing tab (JSON escape) | `ErrInvalidReport` | strictCodes |
| L05 | code `CDX-W-DERIVED.MISMATCH` | `ErrInvalidReport` | strictCodes |
| L06 | code `Cdx-W-Derived--Mismatch` | `ErrInvalidReport` | strictCodes |
| L07 | malformed other code `cdx-w-other` | `ErrInvalidReport` | strictCodes |
| L08 | code with a trailing no-break space | `ErrInvalidReport` | strictCodes |
| L09 | `diagnostics` holding a mismatch, then a trailing `"diagnostics":[]` | `ErrInvalidReport` | uniqueKeys |
| L10 | the same, the second key written `\u0064iagnostics` | `ErrInvalidReport` | uniqueKeys |
| L11 | a second top-level `assertions` list that is empty | `ErrInvalidReport` | uniqueKeys |
| L12 | one diagnostic object with two `code` keys | `ErrInvalidReport` | uniqueKeys |
| L13 | nesting deeper than 64 levels | `ErrInvalidReport` | uniqueKeys (the walk's bound) |
| L14 | trailing data after the report | `ErrInvalidReport` | (decoder) |
| L15 | a well-formed other code `CDX-W-OTHER` | clean (ignored, as before) | none: no false refusal |
| L16 | the same key in sibling objects | clean | none: no false refusal |
| L17 | the exact mismatch code, not allowlisted | `ErrUnlistedMismatch` | unchanged behaviour |
| L18 | `testdata/report-clean.json` | clean | unchanged behaviour |

Failing twins and guard mutation tests (`internal/evaluate/strict_report_oracle_test.go`):

- `TestStrictReportOracle` runs every row through the guarded checker and through `CheckReport`.
- `TestStrictReportGuardsAreNeeded` switches `strictCodes` and then `uniqueKeys` off. Every row that names the guard must then stop being refused, which proves that guard is what refuses it; rows that name no guard must keep their result.
- `TestStrictReportShadowingIsCaught` edits the committed planted-mismatch report by hand to add a trailing empty `diagnostics` list: it must fail, and with `uniqueKeys` off (the twin) it reads as clean, which is exactly the hole LOW-2 described.
- `TestValidDiagnosticCode` pins the code shape and the near-match fold.
- `TestStrictReportTableMatchesDesignNote` fails if a row id is in this section and not in the tests, or the other way round.

## 5. Slice 1: `Cause` through the runner

`observe.InconclusiveError` names the SPEC rule 2 branch of an untrusted read in `Cause` (issue #290). `runner.InconclusiveError` now has a `Cause` field, and the adapter in `cmd/cdx/testobserve.go` copies it, so slice 2 can hand the exact branch to `evaluate.PartyReadsFromObserve`. The field is not part of `Error()` and is not written to the report, so every existing report and golden is byte-identical. An empty or unknown cause is never read as a complete read (the bridge maps it to `stream_error`). Test: `TestRunnerObserverMapsInconclusive` now also requires the mapped error to carry the observe component's cause.

## 6. What this slice does not do

Slice 1 did not change `ci.sh`, `.github/`, `tooling/`, `schemas/`, `go.mod` or `go.sum`, add a dependency, or change any report or golden. `cdx test` still refuses a scenario with assertions (exit 4) until slice 2, so no assertion can pass unchecked in the meantime.

## 7. Slice 2: runner evidence and the evaluator in `cdx test`

`cmd/cdx/testevaluate.go` builds one `evaluate.StepEvidence` per scenario step from the new `runner.Report.Records` (one `runner.StepRecord` per executed step: committed or rejected, update id, Canton reject code, the submit response's LEDGER_EFFECTS events, the observed projections or the inconclusive read error), runs `evaluate.Evaluate` with `Input.Case` (read from the scenario name, `c03-...` is `C-03`) and `Input.Divergences = Committed()`, and appends one report assertion and one JUnit case per entry, after the runner's own `<step>.fails` entries. A scenario without assertions is not touched, so its report is byte-identical. The `noAssertions` refusal is removed. An evaluator refusal of cdx's own evidence is exit 10.

- **Status.** committed (the submit returned an update), rejected (`runner.isRejection`), else not_run (no record, or a failure without a ledger decision). `CommitConfirmed` is `evaluate.CommitConfirmed(updateId)`.
- **Reads.** `evaluate.PartyReadsFromObserve` over the projections, or over the inconclusive read (its `Cause` comes through `runner.InconclusiveError.Cause`, slice 1).
- **Roots (Spike B).** Each root of the committed tree: a create's signatories, an exercise's acting parties and interface flag; `authorizers` `exactly`/`includes` compare their union. `minimalActAs: true` stays exit 4 (D-6).
- **Derived tree.** Nodes are nested by `nodeId`/`lastDescendantNodeId`. An exercise's stakeholders come from the exercised contract's created event seen earlier in the run, in a submit response or any observed view, or earlier in the same transaction (D-2); when none is known, or a template id cannot be read, or the derive engine refuses the tree, the step has no derived view (every absence claim is `DERIVED-UNAVAILABLE`). Choice observers are inferred (D-1): the parties that observed the exercise node, minus its signatories and actors (and observers when consuming), minus the parent's witnesses (so a party that already sees the node through an ancestor stays "via ancestor", C-05, rule 6; the inference can never hide a divulgence). Fetch nodes do not exist in LEDGER_EFFECTS (D-3).
- **Rejections.** A 404 whose body decodes as a ledger error with exactly `CONTRACT_NOT_FOUND` is a rejection (D-4); every other 404 stays inconclusive. Codes map to categories: `DAML_AUTHORIZATION_ERROR` authorization; `CONTRACT_NOT_FOUND`, `CONTRACT_NOT_ACTIVE` not_found; `DAML_INTERPRETATION_ERROR`, `UNHANDLED_EXCEPTION`, `INTERPRETATION_USER_ERROR`, `TEMPLATE_PRECONDITION_VIOLATED` interpretation; any other code is "" (`CATEGORY-UNKNOWN`, inconclusive). A step with a `fails` assertion is marked `Fails` for the runner so its rejection is expected.

Corpus assertions (spec-first goldens; every one is expected to pass, exit 0): C-01 `create-note` visible Alice, Bob and not_visible Carol (C01-1, C01-2); C-02 `ping` visible Charlie, not_visible Bob and Dave (C02-1, C02-2), `close` visible Bob and Charlie, not_visible Dave; C-03 `spawn-child` visible Alice: Child, visible Bob: Parent, not_visible Carol: Parent and Child (C03-1; Bob: Child is a divulgence, rule 6, until C-05 is verified in slice 3); C-04 `create-target` visible Bob: Target, `read-target` visible Charlie: FetchGate, not_visible Bob: Target and FetchGate (C04-1); C-10 authorizers exactly [Alice] on `create-proposal` and exactly [Bob] on `accept` (C10-1), plus visible Alice and not_visible Carol: Agreement on `accept`.

Tests (`cmd/cdx/testevaluate_test.go`): a C-02 fixture passes with no unexplained diagnostic; failing twins switch each evidence rule off: without the D-1 inference a `CDX-W-DERIVED-MISMATCH` appears; without the D-2 guard a not_visible claim passes on guessed stakeholders; without the closure rule a parent witness is inferred as a choice observer; plus the guard that the inference returns only observed parties and never a stakeholder, the category table, the 404 row, the Fails marking and `hasAssertions`. `internal/runner` pins the 404 `CONTRACT_NOT_FOUND` row as a rejection.

## 8. Slice 2 oracle: independent security review of PR #307 LOW-1 and LOW-2

- **LOW-1 (case-insensitive struct fields).** `encoding/json` matches a key to a struct field without regard to case (and with the Unicode special folds), keeping the last; so a trailing `"Assertions":[]` or `"Evidence":{}` shadowed the real field. `noDuplicateKeys` now compares keys after `foldKey` (smallest rune of each simple-folding orbit) in every object. Consequence, accepted: a report whose party names differ only by case is refused (fail closed); no corpus case has such names.
- **LOW-2 (renamed map keys).** Evidence holding a key that folds to `diagnostics` without being it, or a diagnostic holding a key that folds to one of its fields without being it, is `ErrInvalidReport`.

| Row | Input | Expected | Guard |
|---|---|---|---|
| L19 | mismatch report, then a trailing top-level `"Assertions":[]` | `ErrInvalidReport` | foldKeys |
| L20 | mismatch assertion, then a trailing `"Evidence":{}` | `ErrInvalidReport` | foldKeys |
| L21 | the same with `"EVIDENCE":null` | `ErrInvalidReport` | foldKeys |
| L22 | the same with the escaped `"Evidence":{}` | `ErrInvalidReport` | foldKeys |
| L23 | trailing top-level key written with U+017F long s for "ss" | `ErrInvalidReport` | foldKeys |
| L24 | evidence list under `"Diagnostics"` | `ErrInvalidReport` | strictKeys |
| L25 | evidence list under `"DIAGNOSTICS"` | `ErrInvalidReport` | strictKeys |
| L26 | a diagnostic with `"Divergence"` instead of `"divergence"` | `ErrInvalidReport` | strictKeys |
| L27 | evidence keys `"Diagnostic"` and `"diagnosticsNote"` | clean | none: no false refusal |

`TestStrictReportGuardsAreNeeded` now also switches `foldKeys` and `strictKeys` off; `TestPR307ShadowingTwin` shows both holes reopen with the guard off; `TestFoldKey` pins the fold.

## 9. Slice 3: C-05, C-09, C-11 (and its mutant), C-12, the CheckReport CI gate, independent security review of PR #308 LOW-1 and LOW-2

**Corpus packages** (each with a Daml model, a Daml Script test run by `corpus-test`, a scenario with expect blocks from section 3, and a normalized golden):

- `corpus/c05-divulgence` (rows C05-1..C05-3): Alice exercises the consuming `Gate.Reveal`, which fetches her `Secret`, so Bob witnesses the fetch via an ancestor. `reveal` asserts visible Bob: Gate; `use-without-disclosure` asserts `fails: { category: not_found }` (the 404 `CONTRACT_NOT_FOUND` of Spike C, D-4); `use-with-disclosure` discloses the Secret and commits (its `.fails` entry passes). Expected exit 0, as section 3 says. Note: the slice 3 brief mentioned exit 6 for C-05; the oracle table of this note is the authority and says exit 0, because none of the three assertions is on a divulged node (rule 6 would make such an assertion inconclusive). `VerifiedCases` is not changed in this slice.
- `corpus/c09-multi-actas` (C09-1, C09-2): a `Joint` signed by Alice and Bob is created with actAs [Alice, Bob] (authorizers exactly [Alice, Bob]); its two-controller non-consuming choice `Both` is exercised twice, once with `includes: [Alice]` and once with `exactly: [Alice, Bob]`, because one authorizers block holds one of the two keys. Expected exit 0.
- `corpus/c11-mutation` (C11-1, C11-2): `Guarded` takes its observers as an argument, so the mutant scenario `c11-mutation-mutant.scenario.yaml` adds Carol with the same DAR. Unmutated: not_visible Carol passes, exit 0. Mutant (the failing twin): the same not_visible Carol **fails** with `OBSERVED-PRESENT`, exit 1, and its golden records that failure.
- `corpus/c12-any-party-reader` (C12-1, C12-2): run as is, every reader holds exactly `CanReadAs(party)` and the run passes (C12-2, exit 0). Run with the corpus-only fault-injection flag `--plant-any-party-reader Carol`, Carol's reader is granted `CanReadAsAnyParty` after provisioning, and cdx refuses (exit 5, a stderr line starting `OBSERVER-RIGHTS: observer refused`, no report, no read made) (C12-1).

**Observer rights guard (D-5).** `observe.Observer.CheckRights` lists each reader's rights with the reader's own token (`GET /v2/users/{id}/rights`, `ledger.Client.ListUserRights`) and requires exactly one right, `CanReadAs` for the reader's own party. Anything else (no right, two rights, `CanReadAsAnyParty`, `CanActAs`, `ParticipantAdmin`, `CanReadAs` for another party, an unknown kind) is a `*observe.RightsError` (`errors.Is ErrObserverRights`). It runs after Provision (in the cmd/cdx adapter, before any step) and again before every `Observe`, so a right granted mid-run is refused before the read it would widen. A rights listing that fails is an inconclusive read (INCOMPLETE-READ), never a pass. `cdx test` maps the refusal to exit 5 (`exitcode.PolicyDenied`). Sandbox authorization and a separate acting user stay a follow-up (D-5).

| Row | Reader rights | Expected | Test |
|---|---|---|---|
| G01 | exactly CanReadAs(own party) | proceeds | `TestRightsGuardOracle` |
| G02 | CanReadAsAnyParty | refused, no read | same |
| G03 | own CanReadAs plus CanReadAsAnyParty | refused | same |
| G04 | ParticipantAdmin | refused | same |
| G05 | CanActAs(own party) | refused | same |
| G06 | CanReadAs(another party) | refused | same |
| G07 | two CanReadAs rights | refused | same |
| G08 | no right | refused | same |
| G09 | unknown kind | refused | same |

Failing twin: `TestRightsGuardFailingTwin` (the same Observer is refused with the planted right and proceeds without it); `TestRightsListingFailureIsInconclusive`; cmd/cdx `TestC12ExactReadersProceed`, `TestC12AnyPartyReaderRefused` (no read, exit 5 line), `TestC12PlantNeedsOneParty`.

**CI gate (`ci.sh`, a protected path).** `CORPUS_CASES` now lists nine packages (`corpus-test` builds and tests each). `CORPUS_RUNS` lists eleven runs with their expected exit codes (0, 1 for the C-11 mutant, 5 for planted C-12). `corpus-golden` runs each exit 0 or 1 case twice and requires that exit code and run1 == run2 == golden; the planted C-12 run must exit 5 with the `OBSERVER-RIGHTS` line and no report. Then `internal/evaluate/checkreport` (a small standard-library-only main over `evaluate.CheckReport` and `evaluate.Committed()`) checks every report: an unexplained `CDX-W-DERIVED-MISMATCH` or an invalid report fails CI. `corpus-selftest` adds negative self-tests: a planted C-12 run that is not refused, a wrong per-case exit code, a CheckReport refusal, and the real gate on the committed planted-mismatch report must all fail; the clean report must pass.

**Independent security review of PR #308 LOW-1.** A committed step whose submit response events do not decode (a field of the wrong JSON type) is now `errMalformedEvents`, an error of the run's evidence (exit 10), not a silent "no derived view" (exit 6). Absent events (`null`, `[]`) stay accepted. Test: `TestLow308MalformedCommittedEventsAreAnError`.

**Independent security review of PR #308 LOW-2.** Stakeholders are recorded from a created event (observed view or submit response) only when its body holds both a `signatories` and an `observers` JSON list; otherwise nothing is recorded, so D-2 leaves an exercise of that contract underived (DERIVED-UNAVAILABLE) instead of deriving from an empty stakeholder set. Test: `TestLow308StakeholdersNeedTheirFields`.

**Goldens.** The expect blocks and expected outcomes were written from section 3 before any live run. The normalized goldens were then recorded from a live local run on the pinned SDK 3.7.4 sandbox and checked against the section 3 outcomes and exit codes (every assertion pass, exit 0, except the C-11 mutant's not_visible fail, exit 1). The `sdk` CI job is the authority (run1 == run2 == golden).

**Rejection reason determinism (C-05).** The ledger client's status error text ends in a sha256 prefix of the response body, and the 404 CONTRACT_NOT_FOUND body of C-05 holds per-run ids, so the digest differed on every run and the report could not be a byte-identical golden. `internal/runner` now removes the `; sha256=<hex>` part from the reason of a step that the ledger rejected (`stripBodyDigest`); status, content-type, length and the allowlisted Canton code stay. Non-rejection failures keep their digest. Test: `TestRejectionReasonHasNoBodyDigest` (two different bodies, same status and code, same reason; twin: a 500 keeps its digest). C-05 was re-recorded and two live runs plus a golden compare were byte-identical.
