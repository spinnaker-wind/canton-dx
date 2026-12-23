# M2-X1 design note: `schemas/scenario.v1.json` and the assertion keys of the scenario loader

**Who this is for / You will need.** A reviewer or a maintainer of
`internal/scenario` and `cmd/cdx/testrun.go` who wants to know what the
M2-X1 change accepts and refuses, and why, before reading the code. You
need [scenario-format.md](../../scenario-format.md) and, for the sources of
each rule, `SPEC-cdx-v0.3.md` section 6 and the M2 Day-1 Spike B ruling
(summarized below). Reading this page does not contact a ledger or a
network.

**Status.** Accepted for implementation on 2026-12-12 (UTC). Criterion
M2-X1, issue #287, tracker #72. The table in this page was written
**before** the code. The Go tests in
`internal/scenario/expect_oracle_test.go` implement it row by row, and
`TestOracleTableMatchesDesignNote` fails if a row id exists on one side
only.

## 1. What this change does and does not do

It does:

1. Publishes [`schemas/scenario.v1.json`](../../../schemas/scenario.v1.json),
   a JSON Schema (draft 2020-12) for the whole of scenario format
   version 1, including the new assertion keys, so that editors can
   check a file while it is written.
2. Teaches the strict YAML loader to **read and check** the assertion
   keys of SPEC section 6: a step's `expect` block (`visible`,
   `not_visible`, `authorizers`, `fails` with a `category`) and the
   top-level `invariants` list (`never`). Before this change the loader
   refused `expect` and `invariants` with "not supported yet".
3. Keeps the loader fail-closed: an unknown key, a malformed or empty
   assertion, a party that is not declared, a template that is not a
   legal reference and a category that is not on the list are all
   refused, and so is `authorizers.minimalActAs: true`. All of these are
   refused when the file is loaded, which is before `dpm build` and so
   before any JVM starts. `cdx test` maps each to **exit 4**.

It does not:

- **Evaluate any assertion.** Evaluation needs the per-party observed
  view and the derive engine and belongs to the evaluator issues that
  follow. The loader stores what it read in new fields
  (`Step.Expect`, `Document.Invariants`); `Document.ToRunner` does not
  copy them, so the runner is untouched.
- **Let `cdx test` run a scenario that holds an assertion.** Running one
  would exit 0 with every assertion unchecked: a false pass, which is
  what the rule "inconclusive fails CI" (SPEC section 5, rule 5) exists
  to prevent. So `cdx test` refuses such a file with exit 4, before the
  build, with the line "step `x` has an expect block, which cdx test
  reads and checks but does not evaluate yet, so it would pass
  unchecked. Remove it from the scenario file; this build cannot evaluate
  assertions yet." The refusal (`noAssertions` in `cmd/cdx/testrun.go`) is
  deleted by the evaluator change that makes the assertions real.
- Set `Step.Fails`. The runner's existing expected-failure flag stays
  unreachable from a file until the evaluator work decides how a
  `fails` assertion maps onto it.
- Add a dependency. Only the standard library and the existing
  `go.yaml.in/yaml/v3` are used.

## 2. Sources of the rules

| Source | What it fixes |
|---|---|
| SPEC section 6, the example | The key names and shapes: `expect: { visible: { Party: [Template] }, not_visible: {...}, authorizers: { exactly: [..] }, fails: { category: .. } }` and `invariants: [ { never: { party: .., sees: .. } } ]`. |
| SPEC section 6, "Rules" | `authorizers` has `exactly` (set equals the list) and `includes` (superset). Unknown keys, dangling `$step` references, duplicate ids are validation errors **before the sandbox boots**. |
| SPEC section 5, rule 1 | `authorizers` and `fails` are decided "on the observed outcome". A rejected step has no committed outcome, so `fails` cannot share a step with the others. |
| SPEC section 9, the error model | The category vocabulary: `input|environment|authorization|contention|not_found|interpretation|policy|internal`. A step can only be rejected **by the ledger**, so the four ledger ones are allowed (`authorization`, `contention`, `not_found`, `interpretation`); the four cdx-level ones are refused. |
| SPEC section 7, exit codes | Exit 4 is "invalid input". |
| M2 Spike B ruling (`SPIKE-REPORT.md`, 2026-12-12) | `authorizers.exactly` and `includes` are supported in M2 (no `PrepareSubmission` needed). `authorizers.minimalActAs: true` cannot be decided from committed data, so it **must be refused at load time with exit 4, "not supported yet"**. |
| Issue #287 | Keep fail-closed behaviour; update `docs/scenario-format.md` in the same PR; no new YAML dependency; negative tests for an unknown key, a bad party name, a dangling selector and a bad category word, each exit 4; a schema-versus-loader conformance test. |

## 3. The JSON Schema, exactly

The file is `schemas/scenario.v1.json`. Its `$id` is
`https://github.com/spinnaker-wind/canton-dx/schemas/scenario.v1.json`
(the same pattern as `report.v1.json`). Every object below has
`additionalProperties: false`, which is the schema form of the loader's
default-deny key lists.

| Definition | Shape |
|---|---|
| root | `type: object`; required `version`, `dars`, `parties`, `steps`; properties `version` (`enum: [1, "1"]`), `name` (string), `dars` (array, `minItems: 1`, strings), `parties` (array, `minItems: 1`, `uniqueItems`, party names), `steps` (array, `minItems: 1`, `$ref step`), `invariants` (array, `minItems: 1`, `$ref invariant`). |
| `partyName` | `type: string`, `minLength: 1`. Written without the `$` that `args` use. |
| `partyList` | array, `minItems: 1`, `uniqueItems`, items `partyName`. |
| `templateRef` | `type: string`, `maxLength: 256`, `pattern` = `^(#[A-Za-z0-9_-]+:)?[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*$`. The same string as `templateRefPattern` in `expect.go`. |
| `partyTemplates` | `type: object`, `minProperties: 1`; every value is an array, `minItems: 1`, `uniqueItems`, items `templateRef`. |
| `step` | required `id` (pattern `^[A-Za-z][A-Za-z0-9_-]*$`, `maxLength: 128`) and `actAs` (array, `minItems: 1`); optional `create`, `exercise`, `disclose`, `expect`; `oneOf` exactly one of `create` and `exercise`; `not` both `create` and `disclose`. |
| `create` | required `template`; optional `args` (object). |
| `exercise` | required `contract`, `choice`; optional `args` (object). |
| `expect` | `type: object`, `minProperties: 1`; properties `visible` and `not_visible` (`partyTemplates`), `authorizers`, `fails`; `oneOf`: either `fails` is present and it is the only property (`maxProperties: 1`), or `fails` is absent. |
| `authorizers` | `type: object`, `minProperties: 1`; properties `exactly` and `includes` (`partyList`) and `minimalActAs` (`const: false`); `oneOf`: `exactly` without `includes`, or `includes` without `exactly`. |
| `fails` | required `category` (`enum: [authorization, contention, not_found, interpretation]`). |
| `invariant` | required `never`: an object with required `party` (`partyName`) and `sees` (`templateRef`). |

The schema is stricter than the loader in a few places that the loader
leaves to `Validate` or to the runner (for example `create.template`
must be present). It is never looser: `TestSchemaConformsToOracle` and
`TestSchemaAcceptsCorpus` require the schema to accept every document
the loader accepts.

**Rules only the loader enforces** (JSON Schema cannot express them, and
the oracle rows that test them carry the flag "loader" or "yaml"): a
party named in `actAs`, `expect`, `authorizers` or `never` must be in
`parties`; a typed selector must name an earlier step; the same party and
template may not be both `visible` and `not_visible`; `disclose` is for
exercise steps; DAR paths must stay inside the workspace; YAML anchors,
aliases, merge keys, explicit tags and repeated keys are refused; the size
and depth limits.

## 4. The loader rules

Where the check lives, and which sentinel it returns:

| Stage | Rule | Sentinel |
|---|---|---|
| Node pass (`yamlWalk`) | Only the keys of `yamlKeys` for the context: root adds `invariants`, a step adds `expect`, and `expect`, `authorizers`, `fails`, an invariant entry and `never` have their own key lists. A repeated key, an anchor, an alias, a merge key, a tag, or a null outside `args` is refused as before. | `ErrUnknownField`, `ErrDuplicateKey`, `ErrAnchor`, `ErrInvalidValue` ... |
| Typed decode (`yamlExpect` and helpers) | Shape: `expect`, `visible`, `not_visible`, `authorizers`, `fails`, `invariants` and each `never` must be non-empty mappings or lists; every list entry a plain string; `category`, `party`, `sees` plain strings; `never` has both `party` and `sees`; `minimalActAs` is a bool. | `ErrInvalidValue` |
| Typed decode | `authorizers.minimalActAs: true` | `ErrUnsupported` ("authorizers.minimalActAs is not supported yet; use exactly or includes") |
| Assertion check (`checkAssertions`, run by the loader and by `Validate`) | An `expect` that holds no assertion; `fails` with another assertion; a category not on `FailCategories()`; a party that is not declared; a party listed twice; a template that does not match `templateRefPattern` or exceeds 256 bytes; a template repeated for a party; a party and template both `visible` and `not_visible`; `authorizers` with neither or both of `exactly` and `includes`; a party repeated in an authorizers list; an invariant with no rule. | `ErrInvalidAssertion`, or `ErrUnknownParty` for an undeclared party |
| `Validate` (existing, unchanged) | A selector that names a step that is not an earlier step; an `actAs` party that is not declared. | `ErrDanglingRef`, `ErrUnknownParty` |

A loader refusal never echoes text from the file. Its detail is empty,
`line N`, or (for an unknown key only) the cleaned key and the list of
allowed keys. That is the rule `FuzzYAMLLoader` already enforces, and
the oracle checker applies it to every loader refusal.

## 5. Exit-code mapping

Every error above comes out of `scenario.LoadFile` or `scenario.Validate`.
`runTest` turns a load error into exit **4** before the build
(`testFail(stderr, 4, scenarioErr(err))`) and a `Validate` error into
exit **4** after the build. The assertion-aware refusal `noAssertions`
is also exit **4**, before the build. No assertion error can produce
another code: exit 2 (environment) still wins by precedence when the
environment is broken, because dpm is probed first. The tests in
`cmd/cdx` (`TestRunTestAssertionRefusals`) pin the codes and that no
step (no build, no sandbox) ran for a load-stage refusal.

## 6. The expected-result oracle table

Written from the sources in section 2 before any code. `%V%` stands for
each text in the list after it; the base document has parties `Alice`,
`Bob`, `Charlie`, a create step `issue` and an exercise step `transfer`
(see `oracleBase` in the test). "Reject, exit 4" means the document is
refused by the loader (or at `Validate`, where marked) and `cdx test` exits
4. Rows A are accepted; rows R are refused.

| ID | What the input does | Fragment | Result | Spec basis |
|---|---|---|---|---|
| A01 | The SPEC section 6 example shape: visible and not_visible on the create, authorizers and visible on the exercise, one never invariant | step `issue`: `expect: {visible: {Alice: [Iou:Iou]}, not_visible: {Bob: [Iou:Iou], Charlie: [Iou:Iou]}}`<br>step `transfer`: `expect: {authorizers: {exactly: [Alice]}, visible: {Bob: [Iou:Iou]}}`<br>top level: `invariants: [{never: {party: Charlie, sees: Iou:Iou}}]` | accept | §6 example |
| A02 | visible with one party and one template | step `issue`: `expect: {visible: {Alice: [Iou:Iou]}}` | accept | §6 rules, §5 rule 1 |
| A03 | not_visible with two parties and two templates each | step `issue`: `expect: {not_visible: {Bob: [Iou:Iou, Iou:Receipt], Charlie: [Iou:Iou, Iou:Receipt]}}` | accept | §6, §5 rule 2 |
| A04 | authorizers.exactly | step `transfer`: `expect: {authorizers: {exactly: [Alice, Bob]}}` | accept | §6 rules |
| A05 | authorizers.includes | step `transfer`: `expect: {authorizers: {includes: [Alice]}}` | accept | §6 rules |
| A06 | authorizers.exactly with minimalActAs: false (an explicit no-op) | step `transfer`: `expect: {authorizers: {exactly: [Alice], minimalActAs: false}}` | accept | §6 rules; Spike B |
| A07 | fails with each allowed category word | step `transfer`: `expect: {fails: {category: %V%}}`<br>`%V%` ∈ `authorization`, `contention`, `not_found`, `interpretation` | accept | §6 example, §9 |
| A08 | invariants with one never rule | top level: `invariants: [{never: {party: Charlie, sees: Iou:Iou}}]` | accept | §6 example |
| A09 | invariants with two never rules | top level: `invariants: [{never: {party: Charlie, sees: Iou:Iou}}, {never: {party: Bob, sees: Iou:Receipt}}]` | accept | §6 rules |
| A10 | template reference forms: package-qualified, dotted module, underscores and digits | step `issue`: `expect: {visible: {Alice: [%V%]}}`<br>`%V%` ∈ `"#c01-create-observers:C01:ObservedNote"`, `Finance.Iou:Iou`, `"#pkg_1:A.B.C:T_1"` | accept | §6 template line |
| A11 | no expect and no invariants (every M1 scenario) | no assertion keys | accept | M1 compatibility |
| R01 | unknown key in expect (visibel) | step `issue`: `expect: {visibel: {Alice: [Iou:Iou]}}` | reject, exit 4 (`ErrUnknownField`) | §6: unknown keys are validation errors |
| R02 | unknown key in authorizers (exactely) | step `transfer`: `expect: {authorizers: {exactely: [Alice]}}` | reject, exit 4 (`ErrUnknownField`) | §6 |
| R03 | unknown key in fails (code) | step `transfer`: `expect: {fails: {code: authorization}}` | reject, exit 4 (`ErrUnknownField`) | §6 |
| R04 | unknown key in an invariants entry (always) | top level: `invariants: [{always: {party: Charlie, sees: Iou:Iou}}]` | reject, exit 4 (`ErrUnknownField`) | §6 |
| R05 | unknown key in never (who) | top level: `invariants: [{never: {who: Charlie, sees: Iou:Iou}}]` | reject, exit 4 (`ErrUnknownField`) | §6 |
| R06 | authorizers.minimalActAs: true next to exactly | step `transfer`: `expect: {authorizers: {exactly: [Alice], minimalActAs: true}}` | reject, exit 4 (`ErrUnsupported`) | Spike B ruling: not supported yet |
| R07 | authorizers.minimalActAs: true alone | step `transfer`: `expect: {authorizers: {minimalActAs: true}}` | reject, exit 4 (`ErrUnsupported`) | Spike B ruling |
| R08 | authorizers.minimalActAs that is not a bool | step `transfer`: `expect: {authorizers: {exactly: [Alice], minimalActAs: %V%}}`<br>`%V%` ∈ `"true"`, `yes`, `1`, `~`, `[true]` | reject, exit 4 (`ErrInvalidValue`) | fail closed |
| R09 | fails.category word that is not on the list | step `transfer`: `expect: {fails: {category: %V%}}`<br>`%V%` ∈ `auth`, `Authorization`, `"authorization "`, `input`, `environment`, `policy`, `internal`, `""` | reject, exit 4 (`ErrInvalidAssertion`) | §9 categories; ledger rejections only |
| R10 | fails.category that is not a string | step `transfer`: `expect: {fails: {category: %V%}}`<br>`%V%` ∈ `7`, `true`, `[authorization]`, `{a: b}` | reject, exit 4 (`ErrInvalidValue`) | fail closed |
| R11 | fails that is not a mapping, or is an empty mapping | step `transfer`: `expect: {fails: %V%}`<br>`%V%` ∈ `authorization`, `true`, `[authorization]`, `{}` | reject, exit 4 (`ErrInvalidValue`) | §6 fails: { category } |
| R12 | fails together with another assertion on the same step | step `transfer`: `expect: {fails: {category: authorization}, visible: {Bob: [Iou:Iou]}}` | reject, exit 4 (`ErrInvalidAssertion`) | §5 rule 1: authorizers and visible are read from the observed outcome; a rejected step has none |
| R13 | expect that is empty, null, a list or a scalar | step `issue`: `expect: %V%`<br>`%V%` ∈ `{}`, `~`, `[]`, `[visible]`, `visible` | reject, exit 4 (`ErrInvalidValue`) | fail closed |
| R14 | visible or not_visible that is not a non-empty mapping | step `issue`: `expect: {%V%}`<br>`%V%` ∈ `visible: {}`, `not_visible: {}`, `visible: [Iou:Iou]`, `not_visible: Iou:Iou` | reject, exit 4 (`ErrInvalidValue`) | §6 shape: { Party: [Template] } |
| R15 | a party with an empty template list, a scalar instead of a list, or a non-string template | step `issue`: `expect: {visible: {Alice: %V%}}`<br>`%V%` ∈ `[]`, `Iou:Iou`, `[7]`, `[true]`, `[~]`, `[[Iou:Iou]]` | reject, exit 4 (`ErrInvalidValue`) | §6 shape |
| R16 | template reference that is not Module:Template or #package:Module:Template | step `issue`: `expect: {visible: {Alice: [%V%]}}`<br>`%V%` ∈ `Iou`, `":Iou"`, `"Iou:"`, `Iou:Iou:Iou`, `"I ou:Iou"`, `"Iou:Iou;x"`, `"1Iou:Iou"`, `"#:Iou:Iou"`, `"#pkg:Iou"`, `"(300 letters):T"` | reject, exit 4 (`ErrInvalidAssertion`) | §6 template line |
| R17 | the same template listed twice for one party | step `issue`: `expect: {not_visible: {Bob: [Iou:Iou, Iou:Iou]}}` | reject, exit 4 (`ErrInvalidAssertion`) | fail closed (ambiguous) |
| R18 | authorizers that is empty or has an empty or non-string list | step `transfer`: `expect: {authorizers: %V%}`<br>`%V%` ∈ `{}`, `{exactly: []}`, `{includes: []}`, `{exactly: Alice}`, `{exactly: [7]}`, `~` | reject, exit 4 (`ErrInvalidValue`) | §6 shape |
| R19 | authorizers with both exactly and includes (exclusive in M2) | step `transfer`: `expect: {authorizers: {exactly: [Alice], includes: [Alice]}}` | reject, exit 4 (`ErrInvalidAssertion`) | §6 defines them separately; M2 is conservative |
| R20 | authorizers with neither exactly nor includes | step `transfer`: `expect: {authorizers: {minimalActAs: false}}` | reject, exit 4 (`ErrInvalidAssertion`) | fail closed (checks nothing) |
| R21 | the same party twice in an authorizers list | step `transfer`: `expect: {authorizers: {exactly: [Alice, Alice]}}` | reject, exit 4 (`ErrInvalidAssertion`) | fail closed (ambiguous) |
| R22 | invariants that is empty, a mapping, or a scalar | top level: `invariants: %V%`<br>`%V%` ∈ `[]`, `{}`, `{never: {party: Charlie, sees: Iou:Iou}}`, `never`, `~` | reject, exit 4 (`ErrInvalidValue`) | §6: a list |
| R23 | an invariants entry that is empty or not a mapping | top level: `invariants: [%V%]`<br>`%V%` ∈ `{}`, `never`, `[never]`, `~` | reject, exit 4 (`ErrInvalidValue`) | §6 |
| R24 | never without party, without sees, or with a non-string value | top level: `invariants: [{never: %V%}]`<br>`%V%` ∈ `{party: Charlie}`, `{sees: Iou:Iou}`, `{}`, `{party: 7, sees: Iou:Iou}`, `{party: Charlie, sees: [Iou:Iou]}`, `Charlie` | reject, exit 4 (`ErrInvalidValue`) | §6 never: { party, sees } |
| R25 | never.sees that is not a template reference | top level: `invariants: [{never: {party: Charlie, sees: "%V%"}}]`<br>`%V%` ∈ `Iou`, `Iou:`, `a b:C` | reject, exit 4 (`ErrInvalidAssertion`) | §6 template line |
| R26 | a key repeated inside expect | step `issue`: `expect: {visible: {Alice: [Iou:Iou]}, visible: {Bob: [Iou:Iou]}}` | reject, exit 4 (`ErrDuplicateKey`) | loader rule: duplicate keys |
| R27 | an anchor inside expect | step `issue`: `expect: {visible: &v {Alice: [Iou:Iou]}}` | reject, exit 4 (`ErrAnchor`) | loader rule: no anchors |
| R30 | visible names a party that is not declared | step `issue`: `expect: {visible: {Dave: [Iou:Iou]}}` | reject, exit 4 (`ErrUnknownParty`) | §6: validation errors before the sandbox boots |
| R31 | not_visible names a party that is not declared | step `issue`: `expect: {not_visible: {Dave: [Iou:Iou]}}` | reject, exit 4 (`ErrUnknownParty`) | §6 |
| R32 | a party written with the args form $Alice | step `issue`: `expect: {visible: {$Alice: [Iou:Iou]}}` | reject, exit 4 (`ErrUnknownParty`) | §6 example writes plain names |
| R33 | authorizers names a party that is not declared | step `transfer`: `expect: {authorizers: {includes: [Dave]}}` | reject, exit 4 (`ErrUnknownParty`) | §6 |
| R34 | never.party is not declared | top level: `invariants: [{never: {party: Dave, sees: Iou:Iou}}]` | reject, exit 4 (`ErrUnknownParty`) | §6 |
| R35 | the same party and template both visible and not_visible | step `issue`: `expect: {visible: {Bob: [Iou:Iou]}, not_visible: {Bob: [Iou:Iou]}}` | reject, exit 4 (`ErrInvalidAssertion`) | contradiction; no ledger can satisfy it |
| R36 | a dangling selector: the step uses a contract of a later step (Validate stage) | whole file, see the test row | reject, exit 4 (`ErrDanglingRef`, at Validate) | §6: dangling $step references are validation errors |
| R37 | a bad party name in actAs (Validate stage) | whole file, see the test row | reject, exit 4 (`ErrUnknownParty`, at Validate) | §6 |

## 7. Failing twins

Every new check ships with a test that shows it can fail:

- **Oracle checker:** `TestOracleHarnessCanFail` gives the checker five rows with a wrong
  verdict (an invalid input claimed accepted, a valid input claimed
  refused, `minimalActAs: true` claimed accepted, a wrong sentinel, a
  wrong stage) and requires each to be reported.
- **Every refusal class:** the R rows above, each a failing twin of the A row it
  differs from by one change.
- **Schema validator:** `TestSchemaValidatorCanFail` exercises each
  keyword the schema relies on with an input that must fail.
- **Schema versus loader:** `TestSchemaKeyCheckCanFail` changes a copy of the
  schema (a property removed or added, an open object, a shorter category list,
  another pattern, another length, `minimalActAs` allowed, another version) or
  the loader's key table, and requires every change to be reported.
- **CLI gate:** `TestRunTestAssertionRefusals` runs a valid assertion
  scenario and requires the refusal, and runs each refusal class and
  requires exit 4 with nothing run.
- **M1 compatibility:** `TestM1CorpusScenariosHaveNoAssertions` and
  `TestSchemaAcceptsCorpus` load every committed corpus scenario.

## 8. Open points handed to the evaluator issues

1. The ledger code behind each category word is pinned in the corpus
   when the evaluator is built (SPEC section 6 comment); this change
   fixes only the vocabulary.
2. `authorizers.minimalActAs: true` stays refused until the dry-run
   (`PrepareSubmission`) work lands; that decision belongs to the
   milestone that schedules `cdx dry-run`.
3. `exactly` together with `includes` is refused in M2 as ambiguous.
   SPEC section 6 defines them separately and does not say what both
   mean; relax this only with a spec change.
4. `dars: auto`, `@file` includes and per-step `user` remain "not
   supported yet", as in M1.
