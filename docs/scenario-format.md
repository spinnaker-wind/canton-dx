# Scenario file format (version 1)

**Who this is for / You will need.** A developer who writes a scenario file for
`cdx test`, or reads one in `corpus/`, and has not seen the format before. You
need only this page and one example file. A scenario file is a YAML file that
tells `cdx test` which parties exist and which creates and exercises to run, in
order, against a local sandbox. This page describes format version 1 as the
strict YAML loader accepts it.

The loader is strict: it accepts only the keys listed below, and it refuses
every other key. It never guesses.

An editor can check the same shape while you type, with the JSON Schema
[`schemas/scenario.v1.json`](../schemas/scenario.v1.json). Point your editor at
it with a first line such as
`# yaml-language-server: $schema=../../schemas/scenario.v1.json` (the path is
relative to the scenario file). The schema checks the file's shape. The
loader also enforces rules a schema cannot express, such as "every party
you name is declared in `parties`" and "a selector names an earlier
step", so a file that passes the schema can still be refused by the
loader. In a few places the schema is stricter than the loader (for
example, a `create` must have a `template`); every committed corpus
scenario passes both.

**Assertions are evaluated.** The loader reads and checks the `expect` and
`invariants` keys described below, so that a mistake in one is reported at once,
and `cdx test` evaluates every one of them after the
run (pass, fail, or inconclusive; inconclusive fails CI). See
[What `cdx test` does with assertions today](#what-cdx-test-does-with-assertions-today).

## A complete example

This is the C-01 scenario, without its comment header:

```yaml
version: "1"
name: c01-create-observers
dars:
  - .daml/dist/c01-create-observers-0.0.1.dar
parties:
  - Alice
  - Bob
  - Carol
steps:
  - id: create-note
    actAs:
      - Alice
    create:
      template: "#c01-create-observers:C01:ObservedNote"
      args:
        owner: $Alice
        reader: $Bob
        label: "c01-note"
    expect:
      visible:
        Alice:
          - "C01:ObservedNote"
        Bob:
          - "C01:ObservedNote"
      not_visible:
        Carol:
          - "C01:ObservedNote"
```

The `expect` block holds the assertions of the step: Alice and Bob must see
`C01:ObservedNote`, and Carol must not. See [`expect`](#expect),
[`invariants`](#invariants), and
[How an assertion is decided](#how-an-assertion-is-decided).

## Top-level keys

| Key | Required | Value |
|---|---|---|
| `version` | yes | The format version: the string `"1"` or the number 1. |
| `name` | no | A title for the scenario, for example `c01-create-observers`. |
| `dars` | yes | A non-empty list of relative paths to compiled Daml archives (`.dar`). The path starts at the Daml project directory (the directory with `daml.yaml`), for example `.daml/dist/<name>-<version>.dar`. Absolute paths, `..`, backslashes, and Windows drive letters are refused. |
| `participants` | no | Optional multi-participant topology (v0.4.0): 2 to 4 local Canton participants (`name` and `parties`). When omitted, all parties run on one sandbox participant. See [`participants`](#participants). |
| `parties` | yes | The list of party names the scenario uses, for example `Alice`. Names are capitalized in the corpus. Each name must be unique. |
| `steps` | yes | A non-empty list of steps, run in file order. |
| `invariants` | no | A non-empty list of rules that hold over all steps. See [`invariants`](#invariants). |

## `participants`

*Included in `v0.4.0`.*

When `participants` is omitted, `cdx test` runs all parties on one local
sandbox participant (Tier `T2`). To test cross-participant privacy across
distinct local Canton participants connected to one local synchronizer
(Tier `T3`), add a top-level `participants` list with 2 to 4 entries:

```yaml
participants:
  - name: bank
    parties:
      - Alice
  - name: counterparty
    parties:
      - Bob
      - Carol
parties:
  - Alice
  - Bob
  - Carol
```

Rules enforced by the strict loader and validator:

- **Count:** Between 2 and 4 participants.
- **Names:** Each `name` must start with an ASCII letter, contain only ASCII letters, digits, underscores, or hyphens (1 to 32 characters), and be unique.
- **Exact partition:** Every party in `parties` must appear in **exactly one** participant's `parties` list, and every participant must host at least one party.
- **Single-participant `actAs`:** All parties in a step's `actAs` list must be hosted on the same participant.

## A step

Each step has an `id`, an `actAs` list, and exactly one of `create` or
`exercise`. An exercise step may also have `disclose`. Any step may have
`expect`.

| Key | Required | Value |
|---|---|---|
| `id` | yes | The step identifier, unique in the file. It starts with a letter and is used in selectors and in the report. |
| `actAs` | yes | The list of party names this step acts as. Each must be in `parties`. |
| `create` | one of the two | A mapping with `template` and `args`. |
| `exercise` | one of the two | A mapping with `contract`, `choice`, and `args`. |
| `disclose` | no, exercise steps only | A non-empty list of selectors of contracts to disclose to this step (see below). |
| `expect` | no | The assertions about this step: a non-empty mapping (see [`expect`](#expect)). |

### `create`

| Key | Value |
|---|---|
| `template` | The template to create, written `"#<package name>:<Module>:<Template>"`. The package name is the `name:` in `daml.yaml`. |
| `args` | A mapping of the template's fields to values. |

### `exercise`

| Key | Value |
|---|---|
| `contract` | The contract to exercise, usually a selector such as `"$create-note.created[C01:ObservedNote]"`. |
| `choice` | The choice name: a template choice, or, when `interface` is set, a choice of that interface. Without `interface`, an interface choice can still be reached by calling a template choice that exercises it inside its body. Either way, in `v0.4.0`, interface exercises are decided by the same informee rules as template exercises, because the prepared node records signatories, stakeholders, acting parties, choice observers and whether the exercise is consuming, and those rules do not depend on the interface. The live scenario `examples/interface-exercise/c06.scenario.yaml` checks these shapes on the local sandbox: a non-consuming interface choice, a consuming interface choice, a delegated non-consuming interface choice whose actor is not a signatory, a create under a non-consuming interface choice, an interface choice reached from a template choice, and a fetch of an interface contract id. A fetch through an interface contract id is an ordinary fetch. An interface exercise that is also an undecided contract-key node stays inconclusive (`UNVERIFIED-SEMANTICS:C-07`). |
| `interface` | Optional, included in `v0.4.0`. The interface identifier for a direct interface exercise, written like a template reference: `Module:Interface` or `#package-name:Module:Interface`. When present, `cdx` sends it as the `templateId` of the JSON Ledger API v2 `ExerciseCommand`, which is how that API exercises a choice on an interface. The value must follow the template reference grammar (at most 256 bytes); a malformed value is refused before the sandbox starts, and the error names the step. Whether the interface exists, is implemented by the contract, and declares the choice is decided by the participant when the command is submitted. Steps without `interface` are unchanged. |
| `args` | A mapping of the choice's arguments to values. Use `{}` when there are none. |

### `disclose`

`disclose` lists contracts that the acting party cannot see on its own and
that the ledger must be given explicitly. Each entry is a selector of the form
`$<step id>.created[<Module>:<Template>]` naming a contract an earlier step
created. It is allowed only on an exercise step. C-04 uses it:

```yaml
  - id: read-target
    actAs:
      - Charlie
    disclose:
      - "$create-target.created[C04:Target]"
    exercise:
      contract: "$create-gate.created[C04:FetchGate]"
      choice: ReadTarget
      args:
        targetCid: "$create-target.created[C04:Target]"
```

## `expect`

`expect` states what must be true after the step. It is a non-empty mapping with
any of these keys:

| Key | Value | Meaning |
|---|---|---|
| `visible` | A non-empty mapping from a party name to a non-empty list of templates | Each party must see a contract of each listed template after this step. |
| `not_visible` | The same shape | Each party must **not** see a contract of each listed template after this step. |
| `authorizers` | A mapping with `exactly` or `includes`: a non-empty list of party names | The parties whose authority the step's root action requires: for a create, its signatories; for an exercise, its acting parties. `exactly` means the set equals the list; `includes` means the set contains the list. Give one of the two, not both. |
| `fails` | A mapping with `category` | The step must be rejected by the ledger. The schema accepts `authorization`, `contention`, `not_found`, and `interpretation`; see [Troubleshooting: Ledger error codes](troubleshooting.md#5-ledger-error-codes) for the mapped ledger rejection codes. |

Party names are written as in `parties` (`Alice`), not as in `args`
(`$Alice`). A template is written `Module:Template` or
`#<package name>:Module:Template`; the module may be dotted, as in
`Finance.Iou:Iou`. Example:

```yaml
steps:
  - id: issue
    actAs: [Bank]
    create:
      template: "#iou:Iou:Iou"
      args: { issuer: $Bank, owner: $Alice }
    expect:
      visible: { Alice: [Iou:Iou] }
      not_visible: { Bob: [Iou:Iou], Charlie: [Iou:Iou] }
  - id: charlie-steals
    actAs: [Charlie]
    exercise: { contract: "$issue.created[Iou:Iou]", choice: Transfer, args: { newOwner: $Charlie } }
    expect:
      fails: { category: authorization }
```

Rules the loader enforces:

- Every party named must be declared in `parties`. A repeated party, a repeated
  template for a party, or a party and template that are both `visible` and
  `not_visible` are refused.
- `fails` must be the only key of its `expect`: a rejected step commits
  nothing, so there is nothing to be visible or to authorize. The category
  words are the ledger-rejection categories of the error model; the `cdx`-only
  categories (`input`, `environment`, `policy`, `internal`) are refused.
- `authorizers.minimalActAs: false` is accepted and does nothing;
  `minimalActAs: true` is refused (see [What is refused](#what-is-refused)).
- An empty `expect`, an empty list, or an empty mapping is refused: it would
  check nothing.

## `invariants`

`invariants` is a non-empty list of rules about the whole scenario. The one rule
today is `never`: a party must not see a template at any step.

```yaml
invariants:
  - never: { party: Charlie, sees: "Iou:Iou" }
```

`party` must be declared in `parties`; `sees` is a template written as above.

## What `cdx test` does with assertions today

The loader reads and checks `expect` and `invariants`. After the run, `cdx test`
builds per-step evidence from what the runner recorded (the committed
LEDGER_EFFECTS tree, each party's observed read, and the rejection code) and
evaluates every assertion. Each result is one report assertion with the id
`<step>.expect.visible[<party>][<template>]`,
`<step>.expect.not_visible[<party>][<template>]`, `<step>.expect.authorizers`,
`<step>.expect.fails`, or `invariants[<n>].never`, an outcome, a reason code, and
evidence. Any fail is exit 1; otherwise any inconclusive is exit 6.

A step with a `fails` assertion is run as an expected failure, and its ledger
error code is mapped to a category using `cdx test`'s built-in mapping:
`DAML_AUTHORIZATION_ERROR` maps to `authorization`;
`LOCAL_VERDICT_LOCKED_CONTRACTS` maps to `contention` (because `cdx test` submits steps sequentially and waits for each step to commit or reject before the next, a sequential scenario cannot normally trigger `LOCAL_VERDICT_LOCKED_CONTRACTS` on its own; the mapping exists for parity with `cdx explain` and concurrent contention rejections);
`CONTRACT_NOT_FOUND` maps to `not_found`; and `CONTRACT_NOT_ACTIVE`,
`DAML_INTERPRETATION_ERROR`, `UNHANDLED_EXCEPTION`,
`INTERPRETATION_USER_ERROR`, and `TEMPLATE_PRECONDITION_VIOLATED` map to
`interpretation`. Every rejection code in the built-in `cdx explain` catalog
maps to the same category in `expect.fails`. Any unmapped rejection code
produces an inconclusive result (`CATEGORY-UNKNOWN`, exit 6). See
[Troubleshooting: Ledger error codes](troubleshooting.md#5-ledger-error-codes)
for both tables side by side.

Every executed step automatically produces a `<step>.fails` step-outcome
assertion (asserting commit unless `expect.fails` is set). A scenario without
`expect` or `invariants` therefore still asserts that every step commits, and
exits `0` when all steps commit. See
[`cdx test` exit codes and precedence](cdx-test-exit-codes.md) for the full
exit-code rules.

### How an assertion is decided

The assertion evaluator decides every
assertion. Each assertion ends as one of:

| Outcome | Exit code | When |
|---|---|---|
| `pass` | 0 (only if every assertion passes) | `visible`: the party's read shows the template. `not_visible` and `never`: the template is absent from a complete read of a confirmed commit **and** the ledger model says the party is not a witness. `authorizers`: the root authorizer set (a create's signatories, an exercise's acting parties) equals (`exactly`) or contains (`includes`) the list. `fails`: the step was rejected with that category. |
| `fail` | 1 | The opposite was observed: the party saw a template it must not see (`OBSERVED-PRESENT`), did not see one it must see while both sources agree (`OBSERVED-ABSENT`), the authorizer set differs (`AUTHORIZERS-MISMATCH`), or the step committed or was rejected for another reason (`STEP-COMMITTED`, `CATEGORY-MISMATCH`). A `not_visible` or `never` claim also fails when the prepared transaction tree proves that the party witnesses a committed fetch of that template (`MODEL-PROVEN-PRESENT`). That reason does not say that the party's read held an event. |
| `inconclusive` | 6 | The evidence cannot decide: a read that did not complete (`INCOMPLETE-READ:<why>`), an unconfirmed commit, observed and ledger model disagree (`DERIVED-MISMATCH`), the ledger-model view or the outcome is missing, a template that cannot be told apart, or a Daml feature that `cdx` has not verified yet (`UNVERIFIED-SEMANTICS`): undecided key lookups (C-07). Interface exercises are decided by the ordinary exercise rules; see the `choice` row above. Divulgence (C-05) is verified and decided like any other assertion. A non-effectful rollback (C-08) no longer makes an assertion inconclusive; see below. |

**Rollbacks (v0.4.0).** Rollback verdicts cover non-effectful rollbacks only: a `try` block that fetches a contract or looks one up by key, throws, and is caught. A node inside such a rollback is not a committed effect, and the prepared transaction marks it as such. These nodes no longer count toward the ledger-model view of a template: they do not make a party a witness, and they no longer add `UNVERIFIED-SEMANTICS:C-08` or the `UNVERIFIED-SEMANTICS:C-07` of a rolled-back lookup. `visible`, `not_visible`, `never`, and `cdx matrix` cells are then decided by the usual rules on the committed nodes only. The other guards are unchanged: an absence still needs a complete read, a confirmed commit, and agreement with the ledger model, and a party that read an event it must not see still fails (`OBSERVED-PRESENT`). Because a rolled-back node no longer holds the verdict at inconclusive, a `visible` assertion can now **fail** (`OBSERVED-ABSENT`) where it used to be inconclusive: this happens when the party was read completely, saw no event of the template, and witnesses the template only through rolled-back nodes. Key lookups (C-07) on committed nodes stay inconclusive unless they are one of the decided contract-key cases. Interface exercises on committed nodes are decided by the ordinary exercise rules.

**Rolled-back creates are rejected by the ledger.** The Canton ledger rejects a transaction whose rollback undoes a create or an exercise, with HTTP 400 and the code `DAML_EFFECTFUL_ROLLBACK_ERROR`. `cdx` then marks that step as failed, records its `<step>.fails` assertion as `inconclusive` with the ledger error (including `code=DAML_EFFECTFUL_ROLLBACK_ERROR`) as the reason, records the step's other assertions as `inconclusive` (`STEP-NOT-RUN`), and exits `6`. Such a scenario therefore gets no rollback verdict; rewrite it so that the `try` block only fetches or looks up contracts.

**Fetches and absence claims (v0.4.0).** A committed `Fetch` node, by contract id or by key, produces no `LEDGER_EFFECTS` event, so it is not compared with any observation. It still informs the fetched contract's signatories and the fetch's acting parties, and parties that witness it through an ancestor. A `not_visible` assertion, a `never` invariant, or a `cdx matrix` cell on the fetched template for such a party therefore never passes because of the fetch. When the prepared tree proves that the party witnesses the committed fetch, and the party's complete read holds no event of the template, a `not_visible` or `never` claim fails `MODEL-PROVEN-PRESENT` (exit `1`). The reason does not say that the read held an event. A `cdx matrix` cell for that party is `inconclusive (MODEL-PROVEN-PRESENT)`, not `not visible` and not `visible`, because the matrix reports what the read held and a fetch produces no event. When the tree proof is incomplete, for example when the fetch is still an undecided contract-key node (C-07), or when the fetch is under one, when the witness list or the template cannot be read, or when the party witnesses the fetch only through an ancestor and divulgence (C-05) is not verified, the claim stays inconclusive: `UNVERIFIED-SEMANTICS` when that open case applies, otherwise `DERIVED-MISMATCH`. An incomplete carried fetch affects only the parties it cannot decide. When the fetch's only outstanding reason is that its template cannot be matched, or every recorded reason is a verified case (C-05), and its witness list was read, a party that list does not name is not made inconclusive by that fetch. A missing or empty witness list, a C-07 fetch, or an incomplete fetch with another unverified or unknown reason still leaves every party on the template inconclusive, without relying on an earlier check. The claim fails `OBSERVED-PRESENT` (exit `1`) when the party read an event it must not see, and that observation is reported before the fetch-witness rule. An open C-05, C-06, or C-07 case is reported before the fetch-witness rule. Contract observers of the fetched contract are not informees of a fetch and are unaffected, as are non-stakeholders. A fetch inside a non-effectful rollback is not committed and has no effect. `visible` assertions are unchanged.

**Contract-key lookups (v0.4.0).** Committed `fetchByKey` and `exerciseByKey` nodes are decided with the same ledger-model witness and informee rules as by-id nodes when the prepared node carries non-empty key maintainers that are a subset of the contract's signatories. Committed exhaustive negative `lookupByKey` (`QueryByKey` with `exhaustive: true` and empty result) is decided with the key's maintainers as the sole informees (non-maintainers pass `not_visible` on a complete empty read; maintainers cannot pass `not_visible`). Positive `QueryByKey` lookups (non-empty result) are decided the same way, including a positive lookup whose prepared node is not exhaustive. `lookupByKey` asks for one contract, so a hit is not exhaustive. The live scenario `examples/contract-key-flags/keys-inconclusive.scenario.yaml` checks a positive `lookupByKey` and an exhaustive positive `lookupNByKey`: Bob, the contract observer, and Carol, a non-stakeholder, pass `not_visible` on the looked-up template, and the run exits `0`. A non-exhaustive `QueryByKey` with an empty result, and any keyed `Fetch` or `Exercise` with missing maintainers or a maintainer outside the contract's signatories (even when `by_key` is unset), remain inconclusive `UNVERIFIED-SEMANTICS:C-07`. **An inconclusive C-07 result is not a pass:** unless another assertion fails (exit `1`), `cdx test` exits `6`. `not_visible` and `never` still fail (`OBSERVED-PRESENT`, exit `1`) when the party read an event it must not see. A fetch or lookup by key inside a non-effectful rollback is not a committed effect and adds no C-07.

**Remaining contract-key cases (C-07).** The following committed node shapes remain inconclusive `UNVERIFIED-SEMANTICS:C-07` (exit `6`):

- A `QueryByKey` with `exhaustive: false` and an empty result. In Canton 3.7.4 the query builtin that records a `QueryByKey` node rejects a limit below one, and Canton refuses to record an empty non-exhaustive query result. A `lookupByKey` miss is recorded as exhaustive.
- A `Fetch` or `Exercise` with `by_key` set and no key. Canton fails when a fetch or exercise by key reaches a contract that has no key.
- A `Fetch` or `Exercise`, with or without `by_key`, whose key names a maintainer that is not a signatory of the contract. Canton rejects the creation of a contract when its key maintainers are not among its signatories.

According to the source of Canton 3.7.4, these shapes are unreachable from a conforming Canton 3.7.4 participant. A hand-built or nonconforming payload can still pass the `cdx` decoder with them, so `cdx` keeps them fail-closed. Separately, the decoder rejects a `Create`, `Fetch`, `Exercise` or `QueryByKey` whose key is present but whose list of maintainers is empty or contains an empty or whitespace-only party name, and it rejects a `QueryByKey` with no key.

The test `TestInvalidKeyShapesFromWireStayFailClosed` in [cmd/cdx/invalid_shape_evidence_test.go](../cmd/cdx/invalid_shape_evidence_test.go) starts from synthetic serialized prepared transactions under both hashing schemes and runs the production prepare step, decoder and evaluator. It checks that each of the shapes above gives inconclusive `UNVERIFIED-SEMANTICS:C-07` for `not_visible`, `never` and `cdx matrix`, and that payloads the decoder rejects give inconclusive `DERIVED-UNAVAILABLE`. A key whose maintainer list contains an empty party name, or a party name consisting only of Unicode whitespace, is rejected by the decoder, alone or beside a non-empty party name, and also gives inconclusive `DERIVED-UNAVAILABLE`. This test proves only how `cdx` handles these payloads; the statement about which shapes Canton produces rests on the Canton 3.7.4 source.

**`lookupNByKey` with a limit of zero.** In the Daml standard library shipped with SDK 3.7.4 (daml-stdlib 3.7.3, `DA.Internal.Template.Functions.daml`, lines 231–239, re-exported by `DA.ContractKeys`), `lookupNByKey` with `n = 0` returns `[]` without calling Canton's query builtin. It does not query the ledger, and Canton 3.7.4 records no `QueryByKey` node for that call. A positive limit calls the builtin, which records a `QueryByKey` node (Canton 3.7.4 `SBuiltinFun.scala`); the builtin rejects a limit below one, and the library function fails for a negative limit. `lookupByKey` calls `lookupNByKey` with `n = 1`.

This missing node cannot make a verdict more confident than it should be. The zero-limit call returns the same empty list whether or not a matching contract exists, so it tells no party anything about the queried template, and no disclosure is hidden. `cdx` evaluates the transaction from its remaining nodes, as it would if that call were absent. Ledger actions used to compute the call's arguments are still recorded as their own nodes. A passing `not_visible` or `never` claim says only that the party does not see the template; it does not say that the key is absent from the ledger. If the party actually read the template, the claim still fails `OBSERVED-PRESENT`. If a prepared transaction does contain a non-exhaustive `QueryByKey` with an empty result, `cdx` still reports inconclusive `UNVERIFIED-SEMANTICS:C-07`.

For any C-07 `Fetch` or `Exercise` that stays inconclusive, `cdx` still compares the party's read with the ledger model and records `CDX-W-DERIVED-MISMATCH` when they disagree. An inconclusive `query_by_key` node, or another open unverified case on the same template, still excludes that comparison.

The live check `./ci.sh contract-keys-check` runs [`examples/contract-key-flags`](../examples/contract-key-flags/) on the single-participant sandbox, on `linux/amd64` and `linux/arm64`: `keys.scenario.yaml` exits `0` with passing verdicts for `fetch-by-id`, `rolled-back-fetch-by-key`, `fetch-by-key`, non-consuming `exercise-by-key` (Alice `visible`, Bob and Carol `not_visible`), and `lookup-by-key-miss` (Bob and Carol `not_visible`); `keys-inconclusive.scenario.yaml` exits `0` with decided verdicts for a positive `lookupByKey` and an exhaustive positive `lookupNByKey`; `keys-fetch-informee.scenario.yaml` exits `1` with Alice's `not_visible` on `Keys:Asset` failing `MODEL-PROVEN-PRESENT` after a committed fetch by contract id and after a committed fetch by key, while Bob, Carol, and Alice after the rolled-back fetch by key pass; and `keys-mutant.scenario.yaml` exits `1` with `OBSERVED-PRESENT` for Carol across all three by-key operations and her `never` invariant. Duplicate keys, disclosed contracts, and multi-participant key lookups are not part of this live check. The separate multi-participant live check runs the [three-participant scenarios](../examples/multi-participant-privacy/README.md#contract-keys-interfaces-and-rollbacks).

**Explicit choice authorizers (unsupported limit).** Canton counts explicit choice authorizers as informees of both template and interface exercises, but the prepared-transaction format does not carry them. According to the source of Canton 3.7.4, that version refuses to hash, and therefore refuses to prepare, any transaction containing an exercise with explicit choice authorizers. The feature exists only in the Daml-LF development version (2.dev), and the Daml compiler for SDK 3.7.x could not compile a choice that declares explicit authorizers. Therefore `cdx` does not expect to see them. If a future Canton version or a nonconforming preparer returned such a transaction with the authorizers dropped and otherwise accepted fields and versions, `cdx` would not detect that they were dropped, and a `not_visible` assertion for one of those parties could pass. The decoder does reject version labels outside 2.1, 2.2, and 2 under hashing scheme V3, and it rejects unknown protobuf fields on a prepared Exercise, which covers an upstream preparer that adds an authorizers field that this decoder does not know.

There is no option to downgrade `inconclusive`.

Whenever the party's read and the ledger model disagree about a template, the
assertion also carries a `CDX-W-DERIVED-MISMATCH` diagnostic in its
`evidence.diagnostics`. The diagnostic does not change the outcome
above. A disagreement is accepted only when a committed list of known
divergences explains it with its corpus case, step, party, template, and an
explanation; that list is empty today, and the report check fails a report
with any unexplained disagreement.

### The derived view and `steps[].derived`

`cdx test` prepares every step's command on the sandbox right before it
submits it (a prepare never commits; `cdx` stops with exit 2 if the ledger end
moves across one). The decoded prepared transaction gives the ledger-model
view of the step from its declared fields only (signatories, stakeholders,
acting parties, choice observers, and key maintainers), so the derived view does
not depend on what any reader observed. It is written to the report as
`steps[].derived.informees` and `steps[].derived.witnesses`, and it is what the
evaluator compares with the observed reads. Before it is used, the prepared
tree must match the committed events of the step node by node. If it does
not, or the prepare was refused or failed while the submit committed, the step
has no `derived` and the report gets an inconclusive assertion
`<step>.derived` with reason `DERIVED-UNMAPPED` or `DERIVED-UNAVAILABLE`, so the run
exits 6, never 0. `meta.evidenceClass` stays `observed`: observed reads are still
the evidence that decides an assertion.

`steps[].derived.informees` and `steps[].derived.witnesses` describe different
sets. `informees` holds the informees of the root nodes of the step only.
`witnesses` holds every witness of every node, including nested nodes; a node's
witnesses are its own informees plus the witnesses of its ancestors. The two
lists are equal when every party that witnesses a nested node also informs a
root, as they are for a top-level create. They differ when a nested node
informs another party. In `examples/rollback-committed/rollback-mutant.scenario.yaml`,
Alice exercises the root choice on `Rollback:Gate`, which only Alice informs,
and that choice creates a `Rollback:Receipt` observed by Bob. The step
`try-lookup-then-share` therefore reports `informees` as Alice only and
`witnesses` as Alice and Bob. This difference is intended. Bob still reads the
Receipt from the ledger, so his `not_visible` assertion fails with
`OBSERVED-PRESENT`. `./ci.sh rollback-check` asserts both lists for that
scenario and for `examples/rollback-committed/rollback.scenario.yaml`, where
the Receipt has no observers and both lists hold Alice only.

## Values in `args`

| Kind | How to write it |
|---|---|
| Text | `"c01-note"` |
| Party | `$Alice`, the party name after `$`, from `parties` |
| Contract made earlier | `$<step id>.created[<Module>:<Template>]` |
| Integer | `7` or `-7` (base 10). `cdx test` sends it to the ledger as a decimal JSON string, which is how the JSON Ledger API v2 takes a Daml `Int` |
| Boolean | `true` or `false` |
| Null | `null` |
| Decimal | a quoted string, for example `"1.5"` (an unquoted decimal gives `decimals are strings; quote the value`) |
| List | `[a, b]` |
| Mapping | `{k: v}` |

A selector names a step that appears **above** the step that uses it. A
selector that names the step itself, a later step, or a missing step is refused
before the sandbox starts.

## What is refused

| You wrote | The loader says |
|---|---|
| A key that is not allowed at that position, for example `actAS` | `scenario: unknown YAML key: "actAS"; allowed keys here: id, actAs, create, exercise, disclose; line 7` |
| A key that is not allowed in `expect`, `authorizers`, `fails`, an `invariants` entry, or `never`, for example `visibel` | `scenario: unknown YAML key: "visibel"; allowed keys here: visible, not_visible, authorizers, fails; line 9` |
| `authorizers: { exactly: [Alice], minimalActAs: true }` | `scenario: unsupported feature: authorizers.minimalActAs is not supported yet; use exactly or includes: line 9` |
| A `fails` category that is not on the list, a template that is not `Module:Template`, an empty `expect`, `fails` together with another assertion, `exactly` together with `includes` | `scenario: invalid assertion: line 9` (or `scenario: invalid YAML value: line 9` when the shape is wrong, for example an empty list) |
| A party in `expect` or `invariants` that is not in `parties` | `scenario: unknown party: line 9` |
| A key repeated in one mapping | `scenario: duplicate YAML key` |
| Anchors, aliases, merge keys, explicit tags | `scenario: YAML anchors are not allowed: line 8` (aliases, merge keys, and tags have their own messages) |
| A malformed `disclose` (empty list, not a list, `$step.result`) | `scenario: invalid value`, naming the step and the line |

The key in the unknown-key message is cleaned before it is printed, so a key
with hidden control characters cannot change your terminal. Every one of these
refusals makes `cdx test` exit 4 (invalid input) before it builds anything.

## Limits

The loader refuses a file that is larger than 256 KiB, too deeply nested
(more than 64 levels), or has more than 20,000 nodes.

## Where to go next

- **Run your first scenario:** [Quickstart](quickstart.md) walks through installing the tools and running a scenario.
- **Editor validation:** [`schemas/scenario.v1.json`](../schemas/scenario.v1.json) is the JSON Schema for this format.
- **Add a corpus case:** [How to add a corpus case](how-to/corpus-cases.md) covers adding a scenario file and golden.
- **Exit codes:** [`cdx test` exit codes and precedence](cdx-test-exit-codes.md) explains exit codes and their precedence.
