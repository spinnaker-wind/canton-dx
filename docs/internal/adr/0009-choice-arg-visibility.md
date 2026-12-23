# ADR 0009: Choice-argument visibility assertion

- Status: Proposed
- Date: 2026-11-24
- Tags: assertions, visibility, ledger-api, design, v0.2

**Nothing here has shipped**: a `cdx` assertion for v0.2; no code, schema
or dependency changes; every step is **Planned** and needs maintainer
approval. 0001–0006: reserved ([ADR 0007](0007-sandbox-backend.md)); 0008: issue #1.

## Context and Problem Statement

Issue #2 asks for syntax, Ledger API evidence, worked/negative examples, bounded
errors and a test plan; no implementation. In forum thread 9505 (below) an auditor
promised to learn nothing about an action was sent it and a secret salt as **choice
arguments**, while Daml Script tests passed. **How does a scenario state "P is (or is
not) sent the arguments of choice C", what evidence decides it, and how does it fail safe?**

Input: the *cdx specification v0.3*, **not in this repository** (ADR 0007
relies on it too). This ADR does not cite its sections. Each rule it uses
is restated here under a short name, and the rest of the ADR uses those
names:

- **Agreement rule:** observed reads are the oracle, and absence needs
  agreement. `visible` passes on observed presence; `not_visible` needs
  observed absence and derived non-witness to agree; else `inconclusive`.
  A false "visible" is the safe direction, so only absence claims need
  both sources.
- **Completeness rule:** (a) record ledger end before and after the step;
  (b) confirm the target committed by `updateId`; (c) read each party with
  ledger effects and its own read-only user over (before, after]; (d)
  the read must reach `after`, either through an event or through an
  offset checkpoint, so no extra ledger events are needed. Auth errors,
  timeout, stream errors, pruning or falling short give `inconclusive`.
- **Unverified-semantics rule:** until its corpus case passes on the
  pinned SDK, an assertion on a node that is divulged, or that a party
  witnesses only through an ancestor (C-05), inside a rollback (C-08), on
  an interface exercise (C-06) or on a key lookup (C-07) is `inconclusive`
  (`UNVERIFIED-SEMANTICS:<case>`). Each case ID names the conformance
  corpus case that exercises that kind of node on a real sandbox.
- **Observation users:** each scenario party is read through its own
  Ledger API user that holds only `CanReadAs` for that party; a separate
  acting user submits, and admin or any-party users never observe.
- **Scenario format:** YAML scenarios (`parties`, `steps` with `expect`,
  `invariants`); an ambiguous short template name is a validation error,
  reported before the sandbox starts. **Error codes:** `CDX-E-<AREA>-<NAME>`
  with a `category`. **Exit codes** (the `Code` constants in
  `internal/exitcode`): 0 pass, 1 assertion failed, 4 invalid input,
  6 inconclusive.

### Terms used in this ADR

- **Signatory**: authorizes and sees a contract; **contract observer**:
  sees it only; **stakeholder**: either. A **choice** is exercised by its
  **controller** (the **actor**) and may name **choice observers**.
  **Consuming** choices archive the contract; `preconsuming` and
  `postconsuming` ones compile to a nonconsuming exercise plus `Archive`.
- **Exercise node**: holds **choice argument** and **result**; nested nodes are
  **descendants**, enclosing ones **ancestors**. **Interface exercise**: a choice
  called through a Daml interface. **Rollback**: a subtree undone by `try`/`catch`.
- **Informee**: entitled to be told of a node; **witness**: informee of it or an ancestor; **projection**: what parties are shown.
- **Divulgence**: seeing a contract one is no stakeholder of through a
  projection (`LM:privacy.mdx:252-281`). **Explicit disclosure**: a
  stakeholder shares `created_event_blob`; the submitter attaches it.
- **Participant** hosts parties and serves Ledger API (**sandbox**: 1; **LocalNet**: >1).
  **Read-only user**: `CanReadAs` one party. **Prepare**: interpret without committing.
- **Update**: committed tx at an **offset**; **shape**: returned event set;
  **selector**: `cdx` template/result name; **package id** (hash) vs **package name**
  (stable across versions); **derived** (should see) vs **observed** (served).
- **Marker**: synthetic text in an argument; **control**: must receive it; **canary**: a marker sent on purpose to listed parties.

### Verified facts (pinned)

<https://github.com/digital-asset/canton> tag `v3.7.4`
(`53625856fac791672754f4bbe308f799172d695c`, Apache-2.0): `PROTO:file:line` =
`community/ledger-api-proto/src/main/protobuf/com/daml/ledger/api/v2/<file>`,
`NODE:line` = `community/daml-lf/transaction/src/main/scala/com/digitalasset/daml/lf/transaction/Node.scala`,
`OPENAPI:line` = `community/ledger/ledger-json-api/src/test/resources/json-api-docs/openapi.yaml`
(header `3.8.0-SNAPSHOT`). `LM:file:line` = `docs-main/overview/reference/ledger-model/<file>`
in <https://github.com/canton-network/cf-docs> at `d5537a5fdb18ec6c05995c3352b66b474380480e` (unversioned, latest release; step 3 checks 3.7.4).

- **Exercise nodes hold argument and result** (`LM:structure.mdx:170`,
  `:183-184`, `:193`). **Informees** (`LM:privacy.mdx:40-46`): consuming exercise = signatories,
  contract observers, actors, choice observers; nonconsuming = the same
  minus contract observers (`:50`); create = stakeholders; fetch =
  signatories, actors. Contract observers see only the `Archive` step of a
  pre- or postconsuming choice (`:56-58`). LF code agrees (`NODE:269-273`).
- **Projection.** Every informee is a witness (`:88`); a projection keeps
  an action "as-is, including its consequences" (`:160`), so it holds a
  node iff the parties include one of its witnesses (`:168`).
- **Shapes** (`PROTO:transaction_filter.proto:141-153`): ACS delta gives
  create and archive events; ledger effects gives create, consuming- and
  nonconsuming-exercise events (no archives), `witness_parties` being
  cumulative informees, filtered to what the party witnesses (`:118-119`).
- **Events** (`PROTO:event.proto:26-35`): created, archived or exercised (fetches are
  not events), keyed by `(offset, node_id)` on one participant (`:30`). `ExercisedEvent`
  has `template_id` (package-id form, may differ after an upgrade, `:284-291`),
  `interface_id` (`:293-297`), `choice`, `choice_argument` (`:308`), `acting_parties`
  (`:314`), `consuming` (`:319`), `witness_parties` "limited to the querying parties",
  whose comment omits choice observers (`:321-339`; Unknown 1), and `exercise_result`
  (`:352`); no stakeholders or choice observers. JSON requires argument and both party
  lists (`OPENAPI:4041-4053`).
- **Prepared nodes** (`PREP:line` = `PROTO:interactive/transaction/v1/interactive_submission_data.proto`):
  `Fetch` (`PREP:50-66`) and `Exercise` (`:82-116`) carry `signatories` and
  `stakeholders` (`:66`, `:98`); `Exercise` adds acting parties, choice observers,
  `interface_id` (`:104`), `by_key` (`:124`); `Rollback` and `QueryByKey` (`:163`, `:168`, `:191-200`).
- **Paged reads.** `POST /v2/updates/get-updates-page` (`OPENAPI:1467-1489`;
  `PROTO:update_service.proto:53-59`) takes `beginOffsetExclusive`,
  `endOffsetInclusive`, `maxPageSize` (over its limit the server "may
  reject"), `updateFormat`, `pageToken` (`:159-205`); a page returns
  `lowestPageOffsetExclusive`, `highestPageOffsetInclusive`, `nextPageToken`
  ("if the value is not populated, this is the last page", `:207-232`) and
  updates; proto pages have no checkpoint variant (`:148-157`), JSON
  `Update` may be an `OffsetCheckpoint` (`OPENAPI:8280-8288`). `POST /v2/updates`'s
  `limit` is "ignored if bigger than server setting"; big results fail `413` (`OPENAPI:1300-1323`).
- **This repository** (base `80c4f538`; the symbols named here are as of that commit).
  `internal/ledger` uses ledger effects (`SubmitAndWait` and the `effectsFormat` helper
  in `api.go`), refuses legacy paths (`rejectLegacy` in `transport.go`) and has
  `UpdateByID` (`api.go`, `POST /v2/updates/update-by-id`), lacking a paged
  `POST /v2/updates/get-updates-page` read over a recorded offset window. **Leak path:** `transport.go` quotes up to 256 bytes of an HTTP error
  body, redacting only the token (`bodyQuoteLimit` and the HTTP error branch of `Client.do`);
  `fail` in `internal/runner/runner.go` stores that text as the step's `Reason`, and `Run`
  copies it into the JUnit case, whose failure message `Write` in `internal/junit/junit.go`
  fills from it. Templates: `Module:Entity`,
  `#name:Module:Entity` (bare `name:…` normalised), `<64-hex>:Module:Entity`; short-form
  ambiguity comes from created events (the "Template ids" section of `internal/selector/doc.go`);
  echoes stop at 64 bytes (`maxEcho` in `internal/selector/selector.go`); `expect:` is unbuilt
  (the "What this package does not do" section of `internal/runner/doc.go`);
  report fields: the `assertions[]` items in `schemas/report.v1.json`.

### Context (forum thread; its claims are not verified here)

<https://forum.canton.network/t/9505> (`discuss.daml.com/t/9505` redirects), "My auditor
could read what I said it couldn't. Fixed, and you can test it", 2026-11-15;
read 2026-11-24, posts 26318 (v2), 26395, 26407 (v1). Post 1: tests "could not catch it, because the Daml Script cannot
see what a call is given". Its linked script (pinned at `b4a5f601`, MIT
per repository metadata) first sends a choice documented to leak markers,
which the **auditor itself** and the owner must see, or it refuses to
report. Replies move the secret out of the auditor's view (worked example).

## Decision Drivers

- Catch 9505; fail safe (no absence pass on an empty, mis-aimed or
  incomplete read); keep v0.1 meanings; bounded, value-free errors.

## Considered Options

1. **`choice_args` (event level) plus `marker_not_received` (value level,
   control and canary), read with `get-updates-page`.** (Chosen.)
2. **Choices in `visible` / `not_visible`.** Rejected: changes v0.1 meaning.
3. **Field-level checks** (`Open.salt`). Rejected: misses copies into children.
4. **Daml Script only.** Rejected: the thread says (unverified) it can't see this.
5. **ACS reads.** Rejected: no exercise events.
6. **Derived only.** Rejected: absence needs observed agreement (agreement rule).
7. **Raw-JSON grep or uncontrolled markers.** Rejected: a broken read passes.
8. **`POST /v2/updates`.** Rejected: no last-page signal; caps cut it silently.

## Decision Outcome

Chosen: **1**. Both forms are **Proposed**.

### Syntax (Proposed)

```yaml
expect:   # at most 32 entries; template: any selector form
  choice_args: [ { template: Journal:Journal, choice: Open, received: [Owner], not_received: [Auditor] } ]
markers: { salt: cdx-marker-salt-0001, canary: cdx-marker-canary-0001 }
invariants:
  - marker_not_received: { marker: salt, canary: canary, parties: [Auditor], control: [Owner] }
```

**Validation** before sandbox boot (exit 4): **V1** `choice_args` only on `exercise` without `fails`.
**V2** `template` follows selector rules; a short form names templates of one
**package name** in the DARs built/named before boot (scenario format; id and name count as one),
listed via pinned Daml SDK tooling in CI (e.g. `damlc inspect-dar`; no new Go module);
`choice` ≤ 128 bytes. Unlistable DAR (Unknown 9): exit 2 before boot (`exitcode.Environment`); never skipped.
**V3** each entry names a party; all are declared; none twice. **V4** a
marker name follows the step-id rules; its value is 16–64 ASCII bytes of
`[A-Za-z0-9-]` starting `cdx-marker-`. **V5** marker values are distinct;
none contains another. **V6** each marker is in some step's `args`, and in
no party, step id or template name. **V7** `marker_not_received` names two
different declared markers, non-empty `parties` and `control`, none in both.

**Author guidance.** Each `not_received` and listed marker party must witness at least
one run event (e.g. `setup` create), ideally at/after the target; else `inconclusive` (`LISTED-READ-EMPTY`).

### Ledger API evidence (Proposed)

Each named party P is paged with P's own read-only user (observation users):

```json
{"beginOffsetExclusive": 41, "endOffsetInclusive": 44, "maxPageSize": 100,
 "updateFormat": {"includeTransactions": {"eventFormat": {"verbose": true,
  "filtersByParty": {"<P>": {"cumulative": [{"identifierFilter":
   {"WildcardFilter": {"value": {"includeCreatedEventBlob": false}}}}]}}},
  "transactionShape": "TRANSACTION_SHAPE_LEDGER_EFFECTS"}}}
```

No template is hidden, no interface filter set, blobs off; never ACS delta.

- **Offsets** (acting user): `before` = ledger end; the completion gives `updateId` and
  offset; after commit `after` = ledger end (completeness (a)); the target must lie in (before,
  after] (completeness (b)). `choice_args` reads span (run start, `after`] for liveness but match
  only at the target; marker reads span the run.
- **Complete read.** Pages repeat with `pageToken`, at most 64 of 100. Complete only if
  every page succeeds; the first `lowestPageOffsetExclusive` is the recorded begin (no
  pruning gap); the last has no `nextPageToken` and a `highestPageOffsetInclusive`
  reaching the recorded end (replacing completeness (d)'s checkpoint, a departure; JSON
  checkpoints are ignored; Unknown 2); every event's offset is in (begin, end]; and the
  submitter's read holds the target (completeness (d), by an event). Else `INCOMPLETE-READ`. Target
  coverage rests on this bound alone.
- **Live read.** For absence forms P's read must hold an event derived says P witnesses,
  else `LISTED-READ-EMPTY`. Every event's `witness_parties` must equal `[P]` exactly
  (one-party filter, `PROTO:event.proto:22-25`), else `WRONG-PARTY-READ`.
- **Matching.** Equal `choice`; template matched as a selector would
  (64-hex: that package; `#name:…`: across upgrades). Events pair by
  `(offset, node_id)`, derived nodes by position; "has a match" uses the acting
  user's committed tree, cross-checked with the prepared. A prepared vs committed
  shape difference is inconclusive (Unknown 8; agreed under Unknown 6).
- **Marker search.** Every JSON string served to P in arguments, results
  and keys, object keys (`TextMap`) included, is checked for the marker.

### Evaluation (Proposed)

An entry covers **every** matching node in the step (nested too); with none, it **fails** `TARGET-ABSENT` and never passes vacuously.

| Form | Pass | Fail | Inconclusive |
|---|---|---|---|
| `received: [P]` | every matching node is in P's events | complete read, a node absent, derived non-witness (`ARGS-NOT-RECEIVED`) | absent but derived witness (`DERIVED-MISMATCH`); incomplete read |
| `not_received: [P]` | complete, live read; no matching node in P's events; derived non-witness | a matching node in P's events (`ARGS-RECEIVED`) | derived witness; incomplete, empty or mis-aimed read; no prepared tree (`NO-DERIVED`) |
| `marker_not_received` | complete reads; each control's events hold `marker`; each listed party's hold `canary`, not `marker` | a listed party's events hold `marker` (`MARKER-RECEIVED`) | a control lacks `marker` (`CONTROL-NOT-SEEN`); a listed party lacks `canary` (`CANARY-NOT-SEEN`); incomplete or mis-aimed read |

- `received` passes on presence alone, as `visible` does (agreement rule).
- **Unverified-semantics gates** (every Fetch, Exercise and `QueryByKey` in the prepared tree, not
  only the YAML target): `interface_id` (`PREP:104`) → `UNVERIFIED-SEMANTICS:C-06`;
  a `Rollback` ancestor (`:163`) → `:C-08` (a missing rolled-back node is never
  `DERIVED-MISMATCH`); `by_key` (`:124`) or a `QueryByKey` anywhere in the step (`:168`) → `:C-07`;
  P a derived witness but not an informee (ancestor only) → `:C-05`. **Divulged-contract
  gate:** if any Fetch or Exercise lacks stakeholder data (fail closed) or has no
  stakeholder (`signatory` or `observer`) among `actAs ∪ readAs` (a stakeholder in
  `readAs` is legitimate visibility, not divulgence), comparison still runs: an
  observed fail (exit 1) beats the gate (precedence 1 > 6 > 0, `exitcode.Precedence`);
  otherwise `inconclusive` (`UNVERIFIED-SEMANTICS:C-05-DIVULGE`, exit 6)—never pass,
  never silently skip. Key lookups have no stakeholder field and stay under already-
  gated C-07 (also inconclusive), so every input node lands under C-05-DIVULGE or
  C-07 and none passes ungated. The gate is deliberately coarse (over-reports) and
  is accepted (Unknown 4). Each gate lifts when its case passes. Gates do not apply
  to `marker_not_received` (no target node; fails only on observed presence; agreed
  under Unknown 6).
- **Derived witnesses**: informees of the node and its ancestors, from the
  prepared tree and its consuming flag; contract observers only for
  consuming choices, never nonconsuming, pre- or postconsuming; choice
  authorizers (LF dev) out of scope. No `prepare` (Unknown 5): `NO-DERIVED`.
- **Markers have no derived side**: control proves the search finds the marker, canary
  each listed party's read; a departure from the agreement rule accepted for `marker_not_received`
  only (never `choice_args` or `visible`/`not_visible`; Unknown 6).
- `evidence`: derived flag, presence, interval, pages, node; never values.

### Bounded errors (Proposed)

`CDX-E-SCENARIO-<NAME>: <fixed text> (file:line)`, category `input`, exit
4, ≤ 256 bytes (as `maxReason` in `internal/runner`); names escaped and cut to 64 bytes plus
`…` (as `maxEcho` and `clip` in `internal/selector`). **Marker and argument values are never
echoed**: a name holding a declared marker prints as `<marker:NAME>`,
`MARKER-COLLIDES` wins for that input, YAML errors give line and column only.

| Code | Rule | Text |
|---|---|---|
| `CHOICE-ARGS-NOT-EXERCISE` / `-ON-FAILS` | V1 | `choice_args needs an exercise step` / `… not allowed with fails` |
| `CHOICE-ARGS-BAD-TEMPLATE` / `-BAD-CHOICE` / `-AMBIGUOUS-TEMPLATE` | V2 | `invalid template "<name>"` / `invalid choice name "<name>"` / `short template "<name>" matches more than one package` |
| `CHOICE-ARGS-EMPTY` / `-UNKNOWN-PARTY` / `-PARTY-CONFLICT` / `-TOO-MANY` | V3 | `entry names no party` / `unknown party "<name>"` / `party "<name>" listed twice` / `more than 32 entries` |
| `MARKER-BAD-VALUE` / `-OVERLAP` | V4, V5 | `marker "<name>": value must be cdx-marker-…, 16-64 bytes` / `markers "<a>" and "<b>" overlap` |
| `MARKER-UNUSED` / `-COLLIDES` / `-UNKNOWN` / `-NO-CONTROL` / `-CANARY-SAME` / `-PARTY-CONFLICT` | V6, V7 | `marker "<name>" is in no step args` / `… is in a party, step or template name` / `unknown marker "<name>"` / `needs marker, canary, parties and control` / `canary must differ from marker` / `party "<name>" in parties and control` |

**Runtime.** Assertion results, `Reason` and JUnit failure messages carry no HTTP error
body—only status, fixed text and ledger error id (marker step transport error: `ledger
request failed: HTTP <status>`). **Ship blocker:** at base `80c4f538` the path
(`Client.do` in `internal/ledger` quotes the error body → `fail` in `internal/runner`
stores it as `Reason` → `Run` copies `Reason` into the JUnit case → `junit.Write` puts it
in the failure message) leaks; these assertions must not
ship until maintainer-owned redaction lands and `runtime_no_leak` passes. `recover` prints no values.

### Trust boundaries (Proposed)

- **The participant is trusted** to filter; results say nothing of others.
- **Rights.** Reads use per-party read-only users (observation users); `prepare`
  runs as the acting user only; without sandbox auth the report says so.
- **Scenarios**: untrusted to parser, trusted for intent. **Reports, `--trace-artifacts`
  and sandbox log are cross-party** and may hold args (log is not party-filtered; tail quoted
  only on pre-step start-up error, which CI may print); markers are synthetic (V4); never put real secrets.
- **Not covered:** off-ledger leaks, synchronizer metadata, inference;
  markers find verbatim copies only. The claims scope prints as today.

### Worked example (`illustrative`, not executed)

Before the fix (Daml outline, not compiled):

```daml
template Journal with owner : Party; auditor : Party; note : Text
  where
    signatory owner, auditor
    nonconsuming choice Open : () with salt : Text; action : Text
      controller owner
      do pure ()
```

`Auditor` signs `Journal`, so is an informee of `Open` and is sent `salt`; `note` is the canary:

```yaml
version: 1
name: auditor-blind
parties: [Owner, Auditor]
markers: { salt: cdx-marker-salt-0001, canary: cdx-marker-canary-0001 }
steps:
  - { id: setup, actAs: [Owner, Auditor], create: { template: Journal:Journal,
      args: { owner: $Owner, auditor: $Auditor, note: cdx-marker-canary-0001 } } }
  - { id: open, actAs: [Owner], exercise: { contract: $setup.created[Journal:Journal], choice: Open,
      args: { salt: cdx-marker-salt-0001, action: pay-100 } }, expect: { choice_args: [
      { template: Journal:Journal, choice: Open, received: [Owner], not_received: [Auditor] } ] } }
invariants:
  - marker_not_received: { marker: salt, canary: canary, parties: [Auditor], control: [Owner] }
```

Expected: `open` **fails** `ARGS-RECEIVED`; the invariant `MARKER-RECEIVED`; exit 1.

After the fix `Open` takes only `commitment : Text` (say, SHA-256 of salt
and action, off-ledger). `PrivateAction` (signatory `owner`; fields
`auditor`, `commitment`; no observers) has `Execute` (`salt`, `action`;
controller `owner`), creating `ExecutionResult` (signatory `owner`,
observer `auditor`) with the commitment. Same header, `setup`, invariant:

```yaml
  - { id: commit, actAs: [Owner], exercise: { contract: $setup.created[Journal:Journal],
      choice: Open, args: { commitment: 9f86d081 } } }
  - { id: private, actAs: [Owner], create: { template: Journal:PrivateAction,
      args: { owner: $Owner, auditor: $Auditor, commitment: 9f86d081 } } }
  - { id: execute, actAs: [Owner], exercise: { contract: $private.created[Journal:PrivateAction],
      choice: Execute, args: { salt: cdx-marker-salt-0001, action: pay-100 } }, expect: { choice_args: [
      { template: Journal:PrivateAction, choice: Execute, received: [Owner], not_received: [Auditor] } ] } }
```

`Auditor` is no informee of `Execute`, a root, so no witness; it sees only
the child create (no marker) and `setup`, so its read is live. Expected:
both **pass** (`Owner` sees `salt`, `Auditor` sees `canary`); exit 0.

Third, a leak by copy into a child: the fix, but `ExecutionResult` gains
`salt : Text`, which `Execute` fills (outline, not compiled); the after-fix
scenario (test `marker_child_create_leak`):

```daml
    choice Execute : ContractId ExecutionResult with salt : Text; action : Text
      controller owner
      do create ExecutionResult with owner; auditor; commitment; salt
```

Expected: the `execute` entry **passes** (`Auditor` is still no witness of `Execute`),
but the invariant **fails** `MARKER-RECEIVED`: `Auditor` observes the child create,
whose `salt` holds the marker; exit 1. `Auditor` is a stakeholder of the child, so an
informee of its create (`LM:privacy.mdx:42`), not a C-05 ancestor-only witness.

### Consequences

- 9505 is testable in CI (child copies included); until C-05 passes, ancestor-only leaks
  and no-submitter-stakeholder inputs are `inconclusive` (stop CI). Maintainer-owned
  implementation: scenario schema (no schema file in this docs PR), paged
  `get-updates-page` in `internal/ledger`, `prepare`, and the redaction above; DAR listing
  uses pinned Daml SDK tooling in CI.

### Unknowns (not verified)

1. Whether `witness_parties` has choice observers; its comment omits them
   (`PROTO:event.proto:321-330`). LF informees include them; API unverified.
2. Whether a last page's `highestPageOffsetInclusive` ≥ the recorded end
   proves coverage, also with no updates in range (`:207-232`; untested).
3. Whether rolled-back subtrees are left out of streams (spec: unverified).
4. Exact C-05 divulgence detection (replacing the coarse `C-05-DIVULGE` gate), C-06, C-07.
5. Per-party sandbox auth and `prepare` for local parties (implementation gate).
6. Settled with maintainers: `choice_args`/`markers`/`marker_not_received` (`control`,
   `canary`) and `CDX-E-SCENARIO-…` accepted; agreement rule departure accepted for
   `marker_not_received` only; completeness (d) page bound Proposed, gated on `json_page_endpoint`
   and Unknown 2; un-gated divulgence rejected (replaced by `C-05-DIVULGE`, coarse
   over-reporting accepted); unverified-semantics gates do not apply to `marker_not_received`; `prepare`
   derived witnesses accepted (gated on Unknown 5), and a prepared vs committed
   shape difference is inconclusive (Unknown 8); schema, paged read and redaction
   maintainer-owned; SDK 3.7.4 unknowns (1–5, 7–8, 10) are implementation gates.
7. LocalNet: witnesses limited to those "this participant knows about".
8. Whether prepared and committed trees match node for node; a shape difference is inconclusive (agreed under Unknown 6).
9. Resolved: list DAR templates via pinned Daml SDK tooling in CI (e.g. `damlc inspect-dar`), no new Go module; exit 2 before boot if listing fails.
10. Whether 3.7.4 sandbox serves `get-updates-page` (`openapi.yaml` says `3.8.0-SNAPSHOT`); else `INCOMPLETE-READ`.

### v0.2 implementation and test plan (Planned)

Order: parser, errors and evaluator on fake reads (unit); sandbox cases on 3.7.4 ("step 3"),
`json_page_endpoint` first (SDK unknowns are implementation gates). F = fail, I = inconclusive, 4/2 = exit code.

| Test | Rule | Setup | Expect |
|---|---|---|---|
| `json_page_endpoint` | Unknown 10 | `get-updates-page` on the 3.7.4 sandbox | served; else every absence I |
| `consuming_observer_received` / `nonconsuming_observer_not_received` / `preconsuming_observer_not_received` / `postconsuming_observer_not_received` | informees | contract observer; consuming, nonconsuming, pre-, postconsuming choice | pass each |
| `choice_observer_received` / `flexible_controller_received` | informees, Unknown 1 | choice observer, both choice kinds; flexible controller that is no stakeholder, with a contract stakeholder in `readAs` | pass (an I `DERIVED-MISMATCH` closes Unknown 1 as "API omits them"); pass |
| `flexible_controller_alone` | C-05 divulge | flexible controller is not a stakeholder and submits alone, nobody in `readAs`, attaching the contract via `disclosed_contracts` (`created_event_blob`) | I `C-05-DIVULGE` (exit 6) |
| `ancestor_informee_received` / `nested_partial` | C-05 | signatory of an outer choice only, on the inner choice; two matching nodes, P informee of one, ancestor-only of the other | I `C-05`, pass once C-05 passes; I `C-05` |
| `c05_divulge` / `c05_divulge_observer` | C-05 divulge | Bob (not a stakeholder) exercises Alice's contract as input, attaching it via `disclosed_contracts` (`created_event_blob`). Control: Bob is already an observer of the input (a stakeholder) and is in `actAs` or `readAs` | I `C-05-DIVULGE` (exit 6); gate does not fire |
| `c07_by_key` / `interface_choice` / `rollback_node` | unverified-semantics | exercise by key; interface choice; `try`/`catch` rollback | I `C-07`; I `C-06`; I `C-08` (each passes once its case does) |
| `not_received_violated` / `received_violated` | evaluation | signatory asserted `not_received`; non-witness asserted `received` | F `ARGS-RECEIVED`; F `ARGS-NOT-RECEIVED` |
| `derived_mismatch` / `target_absent` / `other_template_same_choice` / `same_template_other_choice` | agreement rule, matching | fake read hides a witnessed node (unit); step never exercises the choice; only another template's `Open`; only another choice | I `DERIVED-MISMATCH`; F `TARGET-ABSENT` ×3 |
| `listed_party_empty_read` / `wrong_party_read` / `event_outside_window` | live read (unit) | complete but empty read for P; events whose `witness_parties` omit P, or are `[P, Q]`; an event offset outside (begin, end] | I `LISTED-READ-EMPTY`; I `WRONG-PARTY-READ` (both); I `INCOMPLETE-READ` |
| `incomplete_read` | completeness rule (unit) | `nextPageToken` on page 64; end below `after`; pruning gap; target missing; 413; `PERMISSION_DENIED`; `UNAUTHENTICATED`; timeout; stream error | I `INCOMPLETE-READ` each |
| `no_prepare` / `request_shape` | Unknown 5; shape (unit) | `prepare` refused; every read request | I `NO-DERIVED`; ledger effects, wildcard, blobs off, never ACS delta |
| `forum_9505_before` / `forum_9505_after` | worked example | both scenarios above | F, F; pass, pass |
| `marker_child_create_leak` / `marker_control_not_seen` / `marker_canary_not_seen` | value level, controls | argument copied into a contract P observes; control receives nothing; canary not sent to P | `choice_args` pass, marker F; I `CONTROL-NOT-SEEN`; I `CANARY-NOT-SEEN` |
| `marker_in_result` / `marker_textmap_key` / `marker_hashed_copy` | search, limit | marker returned as a witnessed result; as a `TextMap` key P sees; only a hash reaches P | F; F; pass (documents the limit) |
| `parser_rules` / `ambiguous_short_template` | V1–V7 (unit) | V1 create step, `fails`; V2 `Open!`, 129-byte choice; V3 none, undeclared, twice; V4 `abc`, 65 bytes; V5 equal, contained; V6 unused, in a party name; V7 unknown, same marker as canary, no control, overlap; short form in two package names; in two versions of one name; unlistable DAR | 4 with that code, before boot; ambiguity only across names; exit 2 |
| `bounded_errors` / `parser_fuzz` | errors (unit) | 1 MiB names, ANSI bytes, marker in a party name; fuzzed keys | ≤ 256 bytes, `<marker:NAME>`, no value; no panic |
| `runtime_no_leak` | runtime errors, ship blocker (unit) | fake transport returns 4xx and 5xx bodies holding the marker; YAML error on a marker line; forced panic | no marker in step `Reason`, the JUnit `<failure message>`, stderr, report `reason`/`evidence` or logs cdx itself writes |

### Confirmation

Accepted when (a) maintainers approve this revision; (b) every step 3 test passes in CI on SDK 3.7.4, settling Unknowns 1, 2, 5 and 10; (c) the 9505 pair gives fail, then pass.
Shipping also requires the maintainer-owned redaction above to have landed.
