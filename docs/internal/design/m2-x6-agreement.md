# M2-X6 design note: the observed-versus-derived agreement rule and the unverified-semantics rules

**Who this is for / You will need.** A reviewer or maintainer of
`internal/evaluate` who wants to know when observed and derived views
"disagree", what the `CDX-W-DERIVED-MISMATCH` diagnostic holds, how an
explained divergence is committed, how the sdk job fails on an unlisted
one, and which result every case must give, before reading the code. You
need `SPEC-cdx-v0.3.md` section 5 (rules 1, 5 and 6), section 8
(`assertions[]`) and section 15 (corpus cases C-05 to C-08), plus the
evaluator note [m2-x3-evaluators.md](m2-x3-evaluators.md) and the derive
note [m2-x2-derive-engine.md](m2-x2-derive-engine.md). Reading this page
does not contact a ledger or a network, and the code it describes needs
no new dependency.

**Status.** Accepted for implementation on 2026-12-12 (UTC). Criterion
M2-X6, issue #291, tracker #72. The oracle tables in section 9 were
written **before** the code, from the SPEC alone. The Go tests in
`internal/evaluate/agreement_oracle_test.go`,
`matrix_oracle_test.go` and `rule6_oracle_test.go` implement them row by
row, and `TestM2X6TableMatchesDesignNote` fails if a row id exists on
one side only. Committed entries: 0.

## 1. What this change does and does not do

It does:

1. **Records the agreement rule.** SPEC section 5, rule 1: "Every
   disagreement records a `CDX-W-DERIVED-MISMATCH` diagnostic." Evaluate
   now returns, on the assertion that looked at the party and template,
   one structured `Diagnostic` per disagreement (section 2), written
   into the assertion's `evidence.diagnostics` so it travels in Report
   v1 without a schema change (section 3).
2. **Commits a fail-closed allowlist of explained divergences**
   (`internal/evaluate/divergences.json`, section 4). It is empty: M2
   requires zero unexplained mismatches. An entry needs a corpus case, a
   step, a party, a template, the observed and derived state, and an
   explanation, and matches nothing else.
3. **Adds the report check** `evaluate.CheckReport` (section 6): it reads
   a finished Report v1 document and fails with `ErrUnlistedMismatch` on
   any `CDX-W-DERIVED-MISMATCH` that the allowlist does not explain, and
   with `ErrInvalidReport` on a report it cannot read. This is the sdk
   job's PASS evidence ("reports contain no unlisted
   `CDX-W-DERIVED-MISMATCH`") and its negative self-test (a planted
   mismatch must fail the check).
4. **Completes the unverified-semantics rules** (SPEC rule 6, section 8):
   a single catalog of C-05 to C-08 that the docs and tests read, and
   oracle rows for the cases the first evaluator left implicit
   (several open cases at once, C-05 verified, a divulged node under
   `not_visible` and `never`).
5. **Applies issue #139** at the aggregation level: an evaluation that
   checked nothing exits 6, never 0 (section 9, rows E).
6. **Adds the matrix cell rule** `evaluate.VisibilityCell` (section 7),
   the single place that decides what a cell of the future `cdx matrix`
   may say, so an inconclusive result can never be drawn as "not
   visible".
7. **Folds in four independent security review follow-ups** (section 5): from the PR #304
   review, assertion-shape re-validation and the empty derived view;
   from the PR #305 review, the typed-nil read verdict and whitespace-only
   party symbols.

It does not:

- Change `schemas/report.v1.json`, `artifact.Report`, `ci.sh`, a
  workflow or a dependency. Diagnostics live inside the free-form
  `assertions[].evidence` object that the schema already allows. The sdk
  job calls `CheckReport` from the runner wiring and the corpus cases
  (issue #292); until a report with assertions exists the check has no
  input in CI, and its own tests are what prove it can fail.
- Wire the evaluator into `cdx test` or add the `cdx matrix` command.
  `cdx test` still refuses a scenario with assertions (exit 4), so no
  assertion can pass unchecked. Issue #292 builds the evidence.
- Change an assertion's outcome because of a diagnostic. SPEC rule 1
  already gives each outcome from the two sources; the diagnostic is the
  report of the disagreement, not a new verdict (decision D-1, below).
- Compare observed and derived for `authorizers` or `fails`. Those two
  are decided on the committed root actions and the rejection category
  alone (Spike B), so there is no second source to disagree with.
- Mark C-06, C-07 or C-08 verified. They are deferred to product v0.2 and
  stay inconclusive; only C-05 can be verified.

## 2. The agreement rule

For every assertion that names a party and a template (`visible`,
`not_visible`, and each step of a `never` invariant), Evaluate asks
whether the **observed** view (the party's own stream in the step's
window) and the **derived** view (the derive engine's witnesses) agree.

**Comparable.** The two are compared only when all of these hold; any
other case gives no diagnostic, because there is nothing definite to
disagree about:

| Condition | Why |
|---|---|
| the step committed | a rejected or unrun step has no stream to compare |
| the derived view is a definite witness or non-witness | "unavailable" and "ambiguous" are already inconclusive reasons |
| no unverified case (C-05 to C-08) that is still open affects a target node | SPEC: derived and observed are compared only outside rollback scopes; divulged and interface nodes are unverified until their case passes, and the assertion is already inconclusive by rule 6 |
| observed is **present**, or observed is **absent** from a complete read of a confirmed commit | an event that was returned was seen, whatever the read status; an absence from a broken, partial or unconfirmed read is not evidence (rule 2) |

**Disagreement.** When comparable, exactly two combinations disagree:

| Observed | Derived | Meaning |
|---|---|---|
| absent | witness | a possible read bug, or a derive engine that over-reports (SPEC: "may be a `cdx` read bug") |
| present | non-witness | the derive engine under-reports (the dangerous direction), or a ledger behaviour the model does not predict |

Agreeing pairs (present with witness, absent with non-witness) give no
diagnostic.

**Outcomes do not change** (decision D-1). SPEC rule 1 decides each
assertion from the two sources: absence needs both (so absent with
witness is `inconclusive` `DERIVED-MISMATCH` for `visible` and
`not_visible`), `visible` gates on observed alone (so present with
non-witness still passes it), and observed presence fails a
`not_visible`. The diagnostic is recorded next to that outcome. The
reason this is a decision and not a detail: making a silent pass fail
because of a diagnostic would contradict the SPEC table. Instead the
disagreement must be explained or the sdk check fails (section 6), and
`Result.Unexplained()` lists what is open.

## 3. The diagnostic in the report

`evaluate.Diagnostic` has the fields `Code`, `Entry`, `Step`, `Party`,
`Template`, `Observed`, `Derived`, `Case` and `Divergence`. In the report
it is one element of `assertions[].evidence.diagnostics`, an array of
objects with only string values:

```json
{"code": "CDX-W-DERIVED-MISMATCH", "step": "s1", "party": "Bob",
 "template": "Iou:Iou", "observed": "absent", "derived": "witness",
 "case": "C-03", "divergence": "DV-001"}
```

`case` is omitted when the run has no corpus case, and `divergence` when
the diagnostic is unexplained. The assertion id already names the
assertion, so the object does not repeat it. A run with no disagreement
has exactly the evidence it had before this change (no
`diagnostics` key). A `never` entry carries one diagnostic per
disagreeing step, each with its own `step`; the entry's own
`evidence.stepId` still names the step that decided it.

Aggregation does not change (exit codes by the outcomes only): any fail
is exit 1, otherwise any inconclusive is exit 6, and exit 0 needs at
least one entry and every entry a pass (rule 5, issue #139).

## 4. The allowlist of explained divergences

File: `internal/evaluate/divergences.json`, compiled into the package
with `go:embed` and read by `evaluate.Committed()`. Format:

```json
{"version": 1,
 "divergences": [
   {"id": "DV-001", "case": "C-03", "step": "s1", "party": "Bob",
    "template": "Iou:Iou", "observed": "absent", "derived": "witness",
    "explanation": "Why this divergence is by design, in plain words."}
 ]}
```

A diagnostic is explained only when **all six** of case, step, party,
template, observed and derived equal an entry's. A run with no `Case`
can never be explained. `ParseAllowlist` refuses (`ErrInvalidAllowlist`,
naming an entry by position only, never echoing the file): a file over 1
MiB; malformed JSON, an unknown field or data after the document; a
version other than 1; a missing `divergences` key; more than 1000
entries; an id that is not `DV-nnn` or is repeated; a case that is not
`C-nn`; an empty, over-long, control-character or padded step or party,
or a template that is not a template reference; an observed or derived
word outside the vocabulary; an entry whose observed and derived agree
(it would explain nothing); an explanation shorter than 20 bytes after
trimming or longer than 2000; and two entries with the same match key.
An invalid committed file is an error from `Committed()`, so a broken
list stops the run instead of explaining nothing silently.

Committed entries: 0. A test pins that number to this page, so adding an
entry means editing the page and giving its explanation in review.

## 5. Refusals of malformed evidence (follow-ups from #304 and #305)

`ErrInvalidEvidence` (no partial result, no echoed input) now also covers:

| Follow-up | Refused | Reviewer |
|---|---|---|
| #304 LOW-1 | an `authorizers` assertion with neither `exactly` nor `includes`, or with both; a `visible` or `not_visible` entry or a `never` invariant with an empty party; a template reference that is empty, has white space or control characters, or lacks a part (`#:Iou`, `#iou`, `Iou`); a `fails` category outside `scenario.FailCategories()` | the independent security reviewer, PR #304 |
| #304 LOW-2 | a **committed** step whose derived view has no nodes (every party would be a non-witness, so a `not_visible` could pass on an empty view). A rejected or unrun step may carry any derived view: it is never read | the independent security reviewer, PR #304 |
| #305 LOW-1 | `PartyReadsFromObserve` given a typed-nil `*observe.InconclusiveError` (`errors.As` succeeds on it and reading its party would panic) | the independent security reviewer, PR #305 |
| #305 LOW-2 | a party symbol made only of white space (a tab, spaces) in the `symbols` map | the independent security reviewer, PR #305 |

The scenario loader already guarantees the assertion shapes for a loaded
document; the re-check is for a library caller that builds an `Input` by
hand. Template references are checked for shape only (`validRef`), not
against the full loader pattern, because the loader's pattern is private
to its package and a stricter private copy here could drift from it; a
reference that cannot be matched is `AMBIGUOUS-TEMPLATE` already.

## 6. The report check

`CheckReport(data, allowlist)` reads one Report v1 JSON document. It
refuses with `ErrInvalidReport`: data over the report size cap, not
JSON, a `schema` other than `cdx.report.v1`, no `assertions` list, an
`evidence.diagnostics` that is not a list, and a diagnostic that is not
an object with a string `code` (or, for the mismatch code, one missing
a non-empty `step`, `party`, `template`, `observed` or `derived`, or
with a non-string `case` or `divergence`). Every other diagnostic code is
ignored but must decode. For each `CDX-W-DERIVED-MISMATCH` it counts the
diagnostic, and it counts it explained only if the diagnostic names a
`divergence` id that is in the allowlist **and** every match field of
that entry equals the diagnostic's own: a report cannot explain itself
by claiming an id. Any other diagnostic is a `Finding`, and the call
returns `ErrUnlistedMismatch` together with the `CheckResult`.

## 7. The matrix cell

`evaluate.VisibilityCell(evidence, party, template, verified)` returns
the state of one cell of the party-by-template table of the planned
`cdx matrix`: `visible`, `not visible` or `inconclusive` with a reason.
It runs the `not_visible` decision itself: observed presence is
`visible` (the observed oracle; a false "visible" is the safe
direction); a pass of the `not_visible` rules is `not visible`; every
other result, including a rejected or unrun step, an incomplete read, an
unconfirmed commit, a missing derived view, a witness the read does not
show, an ambiguous template and an open unverified case, is
`inconclusive`. Because the cell and the assertion share one code path,
the matrix can never be more optimistic than an assertion. A test walks
the full grid of step status, read status, commit confirmation and
derived state and requires "not visible" exactly when a `not_visible`
assertion would pass.

## 8. The unverified-semantics rules

SPEC rule 6 was applied by the first evaluator; this change completes it:

- `evaluate.UnverifiedCases()` is the one catalog: C-05 (a node a party
  witnesses only through an ancestor; the only case that can be marked
  verified, through `Input.VerifiedCases`), C-06 (interface exercise),
  C-07 (key lookup) and C-08 (rollback subtree). The docs
  ([scenario-format.md](../../scenario-format.md) and this page) must name
  every case in it; a test fails when one is missing.
- With several open cases on the target nodes the reason names the
  smallest id and `evidence.unverified` lists all of them, so no case is
  hidden. Verifying C-05 never hides C-06 to C-08.
- A C-07 mark that comes only from a committed Fetch or Exercise resolved
  by key (after `v0.3.0`) does not exclude the agreement comparison. These
  nodes were compared before they were marked C-07, and their diagnostics
  are kept, while the assertion itself is inconclusive C-07. A committed
  `query_by_key` node on the same template, or any other open unverified
  case, still excludes the comparison as before.
- An unverified assertion is `inconclusive`, so the evaluation exits 6
  and never 0. The one exception is the existing SPEC order for
  `not_visible`: observed presence is a real leak and fails.
- A node that is still unverified is excluded from the agreement
  comparison (section 2), so a rollback or interface node can never raise
  a `CDX-W-DERIVED-MISMATCH`. C-05, once marked verified, is compared
  like any other node.
- A node a party witnesses only via an ancestor and that is **not
  verified** can never pass `not_visible` or `never` for that party, and
  **verified**, it still cannot pass, because the party is a derived
  witness (`DERIVED-MISMATCH` when the read shows nothing).

## 9. The expected-result oracle tables

Written from the SPEC before any code. Fixture (as in the evaluator
note): parties Alice, Bob, Charlie; template `Iou:Iou` (package name
`iou`). "plain": Alice creates an Iou with observer Bob (derived
witnesses Alice, Bob); a committed step reads every party completely,
Alice and Bob saw the Iou, the commit is confirmed. "rolled back": a
lookup by key of the Iou, maintained by Alice and Bob, sits inside a
non-effectful rollback (C-08). "divulged": Alice's exercise of
another template with choice observer Bob creates the Iou for Alice, so
Bob witnesses it only via the ancestor (C-05). "interface": an
interface exercise of the Iou (C-06). "Bob absent": Bob's complete read
holds no Iou. P = pass, F = fail, I = inconclusive; "diag" = the
diagnostics of the entry as observed/derived pairs.

### 9.1 Agreement diagnostics (rows D)

| ID | Assertion and evidence | Expected | Spec basis |
|---|---|---|---|
| D01 | visible Alice, plain | P, no diag | present and witness agree |
| D02 | visible Charlie, plain | F `OBSERVED-ABSENT`, no diag | absent and non-witness agree |
| D03 | visible Bob, Bob absent, derived witness | I `DERIVED-MISMATCH`, diag absent/witness | rule 1: every disagreement |
| D04 | not_visible Bob, Bob absent, derived witness | I `DERIVED-MISMATCH`, diag absent/witness | rule 1 |
| D05 | visible Charlie, Charlie saw the Iou, derived non-witness | P, diag present/non-witness | visible gates on observed alone; the disagreement is still recorded |
| D06 | not_visible Charlie, Charlie saw the Iou, derived non-witness | F `OBSERVED-PRESENT`, diag present/non-witness | observed presence fails; derived under-reports |
| D07 | not_visible Charlie, plain | P, no diag | all agree |
| D08 | not_visible Bob, plain (Bob saw it) | F `OBSERVED-PRESENT`, no diag | a leak that derived predicted |
| D09 | not_visible Bob, Bob's read timed out, derived witness | I `INCOMPLETE-READ:TIMEOUT`, no diag | an absence from a broken read is not compared |
| D10 | not_visible Bob, Bob not read, derived witness | I `INCOMPLETE-READ:NO_READ`, no diag | no read, nothing to compare |
| D11 | not_visible Bob, Bob absent, commit not confirmed, derived witness | I `UNCONFIRMED-COMMIT`, no diag | rule 2 (b) |
| D12 | visible Charlie, Charlie's read timed out but returned the Iou, derived non-witness | P, diag present/non-witness | an event that was returned was seen |
| D13 | not_visible Charlie, rolled back, Charlie saw the Iou | F `OBSERVED-PRESENT`, diag Charlie present/non-witness | rolled-back nodes are not committed effects, so Charlie is a derived non-witness |
| D14 | visible Bob, rolled back, Bob absent | F `OBSERVED-ABSENT`, no diag | rolled-back nodes are not committed effects; Bob witnesses no committed Iou node |
| D15 | visible Bob, divulged, Bob saw it | I `UNVERIFIED-SEMANTICS:C-05`, no diag | rule 6 |
| D16 | D15 with C-05 verified | P, no diag | verified C-05 is compared like any node: present and witness agree |
| D17 | visible Bob, divulged, C-05 verified, Bob absent | I `DERIVED-MISMATCH`, diag absent/witness | divulgence that the ledger does not show is a mismatch |
| D18 | visible Alice, no derived view | I `DERIVED-UNAVAILABLE`, no diag | one source only |
| D19 | not_visible Bob, Bob's event has an unparseable template id, derived witness | I `AMBIGUOUS-TEMPLATE`, no diag | no guess on templates |
| D20 | visible Alice, step rejected | F `STEP-REJECTED`, no diag | nothing committed |
| D21 | never Charlie; step 1 plain, step 2 Charlie saw the Iou (derived non-witness) | F `OBSERVED-PRESENT`, one diag at step s2 present/non-witness | each step is compared |
| D22 | never Charlie; both steps Charlie saw the Iou (derived non-witness) | F `OBSERVED-PRESENT`, two diags (s1, s2) | every disagreement, not only the deciding one |
| D23 | D03 with case C-03 and an allowlist entry DV-001 for (C-03, s1, Bob, Iou:Iou, absent, witness) | I `DERIVED-MISMATCH`, one diag explained by DV-001, none unexplained | an explained divergence |
| D24 | D23 with the entry's party Charlie | the diag is unexplained | all six fields must match |
| D25 | D23 with no case on the run | the diag is unexplained | no case, no explanation |
| D26 | D23 with the entry's observed present, derived non-witness | the diag is unexplained | direction must match |
| D27 | D23: the entry's `evidence.diagnostics` encoding | exactly the JSON of section 3 with case and divergence | stable report format |

### 9.2 The allowlist file (rows K)

| ID | Input | Expected | Spec basis |
|---|---|---|---|
| K01 | `{"version":1,"divergences":[]}` | valid, 0 entries | zero unexplained divergences |
| K02 | one complete valid entry | valid, 1 entry | |
| K03 | an unknown field in an entry | `ErrInvalidAllowlist` | strict format |
| K04 | version 2 | `ErrInvalidAllowlist` | closed version |
| K05 | two entries with the same id | `ErrInvalidAllowlist` | ids are unique |
| K06 | two entries with the same match key | `ErrInvalidAllowlist` | one explanation per divergence |
| K07 | an empty explanation | `ErrInvalidAllowlist` | an entry must say why |
| K08 | an explanation shorter than 20 bytes | `ErrInvalidAllowlist` | same |
| K09 | observed `both` | `ErrInvalidAllowlist` | closed vocabulary |
| K10 | id `D-1` | `ErrInvalidAllowlist` | id format |
| K11 | a second JSON document after the first | `ErrInvalidAllowlist` | no trailing data |
| K12 | an empty case | `ErrInvalidAllowlist` | every field is part of the key |
| K13 | 1001 entries | `ErrInvalidAllowlist` | bounded work |
| K14 | a file over 1 MiB | `ErrInvalidAllowlist` | bounded work |
| K15 | the committed file | valid, with the entry count of "Committed entries" above | the shipped list is sound |
| K16 | an entry whose observed and derived agree | `ErrInvalidAllowlist` | it would explain nothing |
| K17 | a missing `divergences` key | `ErrInvalidAllowlist` | fail closed |

### 9.3 The report check (rows R)

| ID | Report | Expected | Spec basis |
|---|---|---|---|
| R01 | assertions with no diagnostics | ok, 0 diagnostics | PASS evidence: no unlisted mismatch |
| R02 | the committed planted-mismatch report (`testdata/report-planted-mismatch.json`) | `ErrUnlistedMismatch`, 1 finding naming the assertion | negative self-test: a planted mismatch fails |
| R03 | the same diagnostic with `divergence` DV-001 and an allowlist that holds it | ok, 1 explained | explained divergence |
| R04 | the diagnostic claims DV-002, which is not in the allowlist | `ErrUnlistedMismatch` | a report cannot explain itself |
| R05 | claims DV-001 but its party differs from the entry's | `ErrUnlistedMismatch` | all fields must match |
| R06 | `diagnostics` is a string | `ErrInvalidReport` | unreadable is a failure, not a skip |
| R07 | a mismatch diagnostic without `party` | `ErrInvalidReport` | same |
| R08 | not JSON | `ErrInvalidReport` | same |
| R09 | `schema` is `cdx.report.v2` | `ErrInvalidReport` | same |
| R10 | a diagnostic with another code | ok, 0 diagnostics | other codes are not this rule's |
| R11 | no `assertions` key | `ErrInvalidReport` | same |
| R12 | the report written by `artifact.Write` from Evaluate's result for D04 | the same findings as R02, and equal to R02's assertions | end to end through the real writer |
| R13 | a diagnostic whose `case` is empty but names DV-001 | `ErrUnlistedMismatch` | no case, no explanation |

### 9.4 The matrix cell (rows M)

| ID | Evidence | Expected cell | Spec basis |
|---|---|---|---|
| M01 | Charlie, plain | not visible | not_visible passes |
| M02 | Alice, plain | visible | observed presence |
| M03 | Bob absent, derived witness | inconclusive `DERIVED-MISMATCH` | rule 1 |
| M04 | Charlie, read timed out | inconclusive `INCOMPLETE-READ:TIMEOUT` | rule 2 |
| M05 | Charlie, commit not confirmed | inconclusive `UNCONFIRMED-COMMIT` | rule 2 (b) |
| M06 | Charlie, step rejected | inconclusive `STEP-REJECTED` | nothing committed |
| M07 | Charlie, step not run | inconclusive `STEP-NOT-RUN` | outcome unread |
| M08 | Charlie, no derived view | inconclusive `DERIVED-UNAVAILABLE` | absence needs both sources |
| M09 | Charlie, rolled back | inconclusive `UNVERIFIED-SEMANTICS:C-08` | rule 6 |
| M10 | Bob saw it, interface | visible | a leak is shown as visible even when unverified |
| M11 | Charlie, event with an unparseable template id | inconclusive `AMBIGUOUS-TEMPLATE` | no guess |
| M12 | read status `partial` | `ErrInvalidEvidence` | closed vocabulary |
| M13 | every combination of step status, read status, commit confirmation and derived state | "not visible" exactly when a not_visible assertion passes | the matrix is never more optimistic |
| M14 | an empty party | `ErrInvalidEvidence` | shape |
| M15 | Charlie, interface exercise, Charlie absent | I `UNVERIFIED-SEMANTICS:C-06` | rule 6 |
| D28 | not_visible Charlie, interface exercise, Charlie saw the Iou | F `OBSERVED-PRESENT`, no diag | unverified nodes are not compared (C-06) |

### 9.5 Unverified semantics (rows U) and empty evaluations (rows E)

| ID | Input | Expected | Spec basis |
|---|---|---|---|
| U01 | the catalog | C-05, C-06, C-07, C-08 in order, each with a subject, only C-05 verifiable | rule 6 list |
| U02 | the catalog result is changed by the caller | the next call is unchanged | no shared state |
| U03 | the docs | `scenario-format.md` and this page name every catalog case | "the docs list them" (rule 6) |
| U04 | visible Bob, one tree with an interface exercise and a rollback inside it | I `UNVERIFIED-SEMANTICS:C-06` with `evidence.unverified` [C-06, C-08] | every open case is listed |
| U05 | U04 with C-05 verified | the same | verifying C-05 hides nothing |
| U06 | not_visible Bob, divulged, Bob absent | I `UNVERIFIED-SEMANTICS:C-05` | rule 6 |
| U07 | U06 with C-05 verified | I `DERIVED-MISMATCH` | a derived witness never passes not_visible |
| U08 | visible Bob, divulged, Bob saw it | exit code 6 | rule 5: inconclusive fails CI |
| U09 | C-07 marked verified | `ErrInvalidEvidence` | deferred to product v0.2 |
| U10 | C-08 marked verified | `ErrInvalidEvidence` | same |
| U11 | never Bob over a divulged step, Bob absent | I `UNVERIFIED-SEMANTICS:C-05` | rule 6 for invariants |
| E01 | no steps and no invariants | exit 6 | issue #139 |
| E02 | two steps, no assertion | exit 6 | issue #139 |
| E03 | the zero `Result` | exit 6 | issue #139 |
| E04 | never Charlie, every step rejected | exit 6 | nothing committed |
| E05 | one passing assertion | exit 0 | the twin: a real pass is exit 0 |
| E06 | a pass with an unexplained diagnostic (D05) | exit 0 and one unexplained diagnostic | decision D-1: the outcome is not changed; the check is the gate |

### 9.6 Refusals (rows S) and the read bridge (rows B)

| ID | Input | Expected | Spec basis |
|---|---|---|---|
| S01 | authorizers with neither list | `ErrInvalidEvidence` | fail closed (#304 LOW-1) |
| S02 | authorizers with both lists | `ErrInvalidEvidence` | exactly one |
| S03 | not_visible with an empty template | `ErrInvalidEvidence` | would pass for any party |
| S04 | not_visible with `#:Iou` | `ErrInvalidEvidence` | empty package name |
| S05 | not_visible with `#iou` | `ErrInvalidEvidence` | no colon |
| S06 | visible with `Iou` | `ErrInvalidEvidence` | no module part |
| S07 | visible with an empty party | `ErrInvalidEvidence` | shape |
| S08 | never with an empty template | `ErrInvalidEvidence` | shape |
| S09 | never with an empty party | `ErrInvalidEvidence` | shape |
| S10 | never with `#:Iou:Iou` | `ErrInvalidEvidence` | empty package name |
| S11 | fails with category `timeout` | `ErrInvalidEvidence` | closed vocabulary |
| S12 | a committed step whose derived view has no nodes | `ErrInvalidEvidence` | #304 LOW-2 |
| S13 | twin: a rejected step with an empty derived view, visible Alice | F `STEP-REJECTED` | an unread view is harmless |
| S14 | twin: not_visible Charlie `Finance.Iou:Iou` on a plain step | P | well-formed references still work |
| S15 | a marker in every refused field | no error text holds the marker | errors echo nothing |
| B01 | a typed-nil `*observe.InconclusiveError` | `ErrInvalidEvidence`, no panic | #305 LOW-1 |
| B02 | a symbol `""` | `ErrInvalidEvidence` | existing rule |
| B03 | a symbol of spaces | `ErrInvalidEvidence` | #305 LOW-2 |
| B04 | a symbol `"\t\n"` | `ErrInvalidEvidence` | same |
| B05 | twin: a symbol with spaces around a name | accepted unchanged | only blank names are refused |
| B06 | twin: a real `*observe.InconclusiveError` | the named party gets its cause | the bridge still works |

## 10. Failing twins and guard mutation tests

- **Every rule has a passing and a failing twin.** The tables above pair
  each refusal and each diagnostic with a clean row (D01/D02 and D07/D08
  against D03 to D06, S13 and S14 against S01 to S12, B05 and B06 against
  B01 to B04, K01 and K02 against K03 to K17, R01 and R03 against R02).
- **Every guard is needed.** `TestAgreementGuardsAreNeeded` switches
  each guard off in turn and requires named rows to fail: the agreement
  recording (D03 to D06, D12, D17, D21, D22), the exclusion of unverified
  nodes (D13 and D14), the rule 2 trust condition for absence (D09 to
  D11), the allowlist lookup (D03 to D06, D21, D22, D24 to D26), the shape
  re-check (S01 to S12 and M14), the report check's allowlist (R02, R04,
  R05, R13), and, for the matrix, the completeness guard (M04, M05) and the
  derived guard (M03, M08).
- **Oracle checkers can fail.** The row checkers are fed wrong
  expectations and must report each.
- **The tables match this page.** `TestM2X6TableMatchesDesignNote` fails
  if a row id exists here and not in the tests, or the other way round.

## 11. Open points handed on

1. **Runner wiring and corpus (issue #292):** build the evidence, set
   `Input.Case` and `Input.Divergences` (`Committed()`), write the report
   with `Result.Assertions()`, and call `CheckReport` from the sdk job on
   every corpus report. Populate `Derived` only from a successful derive of
   a non-empty tree.
2. **The `cdx matrix` command:** render every cell through
   `VisibilityCell` and nothing else.
3. **Report footer:** print `UnverifiedCases()` with the claims scope, so
   every report lists the documented-inconclusive semantics (v0.1.0
   release gate, item 5).
