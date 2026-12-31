# cdx JSON Schema reference

<!-- Generated file. Do not edit by hand. See the note below. -->

**Who this is for / You will need.** Anyone who writes or edits a cdx
scenario file, a `cdx test` report, or an MCP policy file and wants one
page that lists the JSON Schemas under `schemas/` with every property,
its type, and its constraints. You need nothing installed to read this page.

Each schema's `$id` is a URI identifier, not a hosted web page.

The strict loaders in the Go code stay the authority: a file that passes
its schema can still be refused by rules that JSON Schema cannot express.
Each schema's description names them.

## Schemas

| File | Title | `$id` | Top-level properties |
|---|---|---|---|
| [`schemas/policy.v1.json`](#schemaspolicyv1json) | cdx mcp policy file v1 | `https://github.com/spinnaker-wind/canton-dx/schemas/policy.v1.json` | 4 |
| [`schemas/report.v1.json`](#schemasreportv1json) | cdx report v1 | `https://github.com/spinnaker-wind/canton-dx/schemas/report.v1.json` | 7 |
| [`schemas/scenario.v1.json`](#schemasscenariov1json) | cdx scenario v1 | `https://github.com/spinnaker-wind/canton-dx/schemas/scenario.v1.json` | 7 |

## schemas/policy.v1.json

| Field | Value |
|---|---|
| File | `schemas/policy.v1.json` |
| `$id` | `https://github.com/spinnaker-wind/canton-dx/schemas/policy.v1.json` |
| `$schema` | `https://json-schema.org/draft/2020-12/schema` |
| Title | cdx mcp policy file v1 |
| Root type | object |
| Additional properties | false |
| Required properties | `version` |

A policy file for cdx mcp --policy FILE, format version 1. It can only narrow the built-in default policy: remove tools, lower limits or restrict reads to sub-directories of the workspace. The strict loader in internal/mcppolicy is the authority; this schema lets an editor check the same shape. The loader also enforces rules that JSON Schema cannot express, and a file that passes this schema can still be refused, for example for duplicate keys, a second JSON document, a repeated tool or root, or a file that is missing, not a regular file, a symbolic link, a FIFO, hard-linked, or larger than 64 KiB. See [cdx mcp](../mcp.md).

### policy.v1.json: top-level properties

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `version` | yes | const | const: `1` | The format version: the number 1. |
| `tools` | no | array | uniqueItems: true; items: enum (enum: `"cdx_explain_error"`, `"cdx_scaffold_plan"`, `"cdx_validate_scenario"`, `"cdx_inspect_step"`, `"cdx_get_schema"`) | The tools to keep. Each must be one of the five shipped tools. An absent key keeps all five; an empty list keeps none. A tool that is not listed is removed and cannot be called or listed. |
| `limits` | no | object | additionalProperties: false | Lower limits. Each value must be an integer that is not above the built-in default; a larger value is refused. |
| `roots` | no | array | uniqueItems: true; items: string (pattern: `^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`; minLength: 1; maxLength: 200) | Workspace-relative directories the file tools may read. A file is read only when its path is one of these directories or lies below one. An absent key allows the whole workspace; an empty list allows no file. Absolute paths, .., empty segments and names that start with a dot are refused. |

### policy.v1.json: properties of `limits`

Lower limits. Each value must be an integer that is not above the built-in default; a larger value is refused.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `maxConcurrent` | no | integer | minimum: 0; maximum: 1 | Tool calls that may run at once. 1 is the default; 0 lets no tool call run (every call is answered BUSY). |
| `maxCallSeconds` | no | integer | minimum: 1; maximum: 10 | The deadline of one tool call, in seconds. Default 10. |
| `maxOutputBytes` | no | integer | minimum: 1; maximum: 65536 | The largest serialized tool result, in bytes. Default 65536. A larger result is refused with CDX-E-MCP-TOO-LARGE. |
| `maxScenarioBytes` | no | integer | minimum: 1; maximum: 262144 | The largest scenario file read, in bytes. Default 262144. |
| `maxReportBytes` | no | integer | minimum: 1; maximum: 8388608 | The largest report file read, in bytes. Default 8388608. |
| `maxInboundBytes` | no | integer | minimum: 1; maximum: 65536 | The largest JSON-RPC message accepted from the client, in bytes. Default 65536. |

## schemas/report.v1.json

| Field | Value |
|---|---|
| File | `schemas/report.v1.json` |
| `$id` | `https://github.com/spinnaker-wind/canton-dx/schemas/report.v1.json` |
| `$schema` | `https://json-schema.org/draft/2020-12/schema` |
| Title | cdx report v1 |
| Root type | object |
| Additional properties | false |
| Required properties | `schema`, `sensitivity`, `meta`, `parties`, `steps`, `assertions` |

Full cdx report: run metadata, the party table, each step's outcome with its derived and observed visibility, and each assertion's outcome. The normalized view used for goldens is the same document with volatile fields omitted (meta.timestamps, durations, tool versions, costEstimation) and with contract IDs, party IDs, update IDs, and offsets replaced by symbolic names. Those values differ on every run, so replacing them lets two equivalent runs compare byte for byte.

### report.v1.json: top-level properties

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `schema` | yes | const | const: `"cdx.report.v1"` | Report schema identifier; always cdx.report.v1. |
| `sensitivity` | yes | const | const: `"cross-party"` | Report sensitivity label; always cross-party because the report combines views from multiple parties. |
| `teardown` | no | string | enum: `"LOOPBACK-VIOLATION"` | Run-level reason code, present only when the sandbox did not stop cleanly after the run (the report is still written, and cdx test exits 2). Left out when teardown succeeded. A fixed code, never free text. LOOPBACK-VIOLATION: the loopback-only check made immediately before the sandbox was stopped found a socket that was not bound to loopback. Kept in the normalized view. |
| `meta` | yes | object | additionalProperties: false | Run metadata: backend, evidence tier, evidence class, read window, claims scope, and optional tool versions and timestamps. |
| `parties` | yes | object | additionalProperties: string | Maps each symbolic party name to a short hint of its ledger ID. |
| `steps` | yes | array | items: object (additionalProperties: false) | Ordered execution records for every scenario step. |
| `assertions` | yes | array | items: object (additionalProperties: false) | Evaluated outcomes for all step expect assertions and scenario invariants. |

### report.v1.json: properties of `meta`

Run metadata: backend, evidence tier, evidence class, read window, claims scope, and optional tool versions and timestamps.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `cdx` | no | string | - | Tool version. Omitted from the normalized view. |
| `sdk` | no | string | - | SDK version. Omitted from the normalized view. |
| `dpm` | no | string | - | dpm version. Omitted from the normalized view. |
| `backend` | yes | string | - | Execution backend that produced the report, such as sandbox. |
| `tier` | yes | string | enum: `"T1"`, `"T2"`, `"T3"` | Evidence tier: T1 (prepared transaction / dry-run, no commit), T2 (live local sandbox observed evidence; used by cdx test), or T3 (reserved for multi-participant topology). |
| `evidenceClass` | yes | string | - | Kind of visibility evidence in the report, such as observed, derived, or observed+derived. |
| `readInterval` | no | object | additionalProperties: false | Ledger offset window (before, after] queried for per-party observations. |
| `claimsScope` | yes | string | - | Fixed scope statement describing what a passing report does and does not prove. |
| `timestamps` | no | object | additionalProperties: false | UTC timestamps. Omitted from the normalized view. |

### report.v1.json: properties of `meta` / `readInterval`

Ledger offset window (before, after] queried for per-party observations.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `before` | no | string | - | Ledger offset recorded immediately before the scenario ran. |
| `after` | no | string | - | Ledger offset recorded immediately after the scenario ran. |

### report.v1.json: properties of `meta` / `timestamps`

UTC timestamps. Omitted from the normalized view.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `started` | no | string | - | RFC 3339 UTC timestamp when the run started. |
| `ended` | no | string | - | RFC 3339 UTC timestamp when the run finished. |

### report.v1.json: properties of `steps` items

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `id` | yes | string | - | Step identifier from the scenario file. |
| `status` | yes | string | - | Step outcome status, such as ok or failed. |
| `updateId` | no | string | - | Ledger update identifier produced by the step, when committed. |
| `normalizedTree` | no | - | - | Normalized transaction tree for the step, when captured. |
| `derived` | no | object | additionalProperties: false | Visibility derived from the transaction tree according to Daml ledger-model rules. |
| `observed` | no | object | additionalProperties: false | Visibility observed directly from per-party Ledger API queries. |
| `diff` | no | object | additionalProperties: false | Contracts created and archived by the step. |
| `costEstimation` | no | - | - | Participant cost estimate for the step, when available. Omitted from the normalized view. |
| `duration` | no | string | - | Wall-clock duration of the step. Omitted from the normalized view. |

### report.v1.json: properties of `steps` items / `derived`

Visibility derived from the transaction tree according to Daml ledger-model rules.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `informees` | no | array | items: string | Parties derived as informees of the step. |
| `witnesses` | no | array | items: string | Parties derived as witnesses of the step. |

### report.v1.json: properties of `steps` items / `observed`

Visibility observed directly from per-party Ledger API queries.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `byParty` | no | object | additionalProperties: object | Map from party identifier to that party's observed events and offset. |

### report.v1.json: properties of `steps` items / `observed` / `byParty` additionalProperties

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `events` | no | array | - | Ledger events visible to this party for the step. |
| `offset` | no | string | - | Ledger offset at which the party's view was read. |

### report.v1.json: properties of `steps` items / `diff`

Contracts created and archived by the step.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `created` | no | array | items: $ref `#/$defs/contractRef` | Contracts created by the step. |
| `archived` | no | array | items: $ref `#/$defs/contractRef` | Contracts archived by the step. |

### report.v1.json: properties of `assertions` items

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `id` | yes | string | - | Stable assertion identifier naming the step or invariant and target. |
| `outcome` | yes | string | enum: `"pass"`, `"fail"`, `"inconclusive"` | Evaluation outcome: pass, fail, or inconclusive. |
| `evidence` | no | - | - | Structured details supporting the assertion outcome, such as observed and derived party lists. |
| `reason` | no | string | - | Short reason code or explanation when an assertion fails or is inconclusive. |
| `location` | no | string | - | Source location of the assertion in the scenario file, when available. |

### report.v1.json: properties of definition `contractRef`

Reference to a contract created or archived in a step diff.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `contractId` | no | string | - | Contract identifier (or symbolic placeholder in the normalized view). |
| `template` | no | string | - | Template identifier of the contract. |

## schemas/scenario.v1.json

| Field | Value |
|---|---|
| File | `schemas/scenario.v1.json` |
| `$id` | `https://github.com/spinnaker-wind/canton-dx/schemas/scenario.v1.json` |
| `$schema` | `https://json-schema.org/draft/2020-12/schema` |
| Title | cdx scenario v1 |
| Root type | object |
| Additional properties | false |
| Required properties | `version`, `dars`, `parties`, `steps` |

A cdx scenario file (*.scenario.yaml), format version 1. The strict YAML loader in internal/scenario is the authority; this schema lets an editor check the same shape while the file is written. The loader also enforces rules that JSON Schema cannot express, and a file that passes this schema can still be refused: every party named in actAs, expect or invariants must be declared in parties; a selector must name an earlier step; DAR paths must stay inside the workspace; YAML anchors, aliases, merge keys, explicit tags and repeated keys are refused. See [Scenario file format](../scenario-format.md).

### scenario.v1.json: top-level properties

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `version` | yes | enum | enum: `1`, `"1"` | The format version: the number 1 or the string "1". |
| `name` | no | string | - | A title for the scenario. |
| `dars` | yes | array | minItems: 1; items: string (minLength: 1) | Relative paths to compiled Daml archives, starting at the Daml project directory. |
| `participants` | no | array | minItems: 2; maxItems: 4; items: $ref `#/$defs/participant` | Optional multi-participant topology (2 to 4 participants). When omitted, all parties run on one participant. When present, every declared party in parties must appear in exactly one participant, and all actAs parties of a step must share a participant. |
| `parties` | yes | array | minItems: 1; uniqueItems: true; items: $ref `#/$defs/partyName` | The party names the scenario uses. |
| `steps` | yes | array | minItems: 1; items: $ref `#/$defs/step` | - |
| `invariants` | no | array | minItems: 1; items: $ref `#/$defs/invariant` | Rules that hold over all steps. Read and checked by the loader, and evaluated by cdx test. |

### scenario.v1.json: properties of definition `participant`

One Canton participant and the scenario parties it hosts.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `name` | yes | string | pattern: `^[A-Za-z][A-Za-z0-9_-]*$`; minLength: 1; maxLength: 32 | Logical participant identifier, unique within participants. |
| `parties` | yes | $ref `#/$defs/partyList` | - | Declared scenario parties hosted on this participant. |

### scenario.v1.json: definition `partyName`

A party name as declared in parties, written without the $ that args use.

- Type: string
- Constraints: minLength: 1

### scenario.v1.json: definition `partyList`

- Type: array
- Constraints: minItems: 1; uniqueItems: true; items: $ref `#/$defs/partyName`

### scenario.v1.json: definition `templateRef`

A template reference: Module:Template, or #package-name:Module:Template. The module may be dotted.

- Type: string
- Constraints: pattern: `^(#[A-Za-z0-9_-]+:)?[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*$`; maxLength: 256

### scenario.v1.json: definition `partyTemplates`

A mapping from a declared party name to the templates the assertion names for it.

- Type: object
- Constraints: minProperties: 1; additionalProperties: array

### scenario.v1.json: properties of definition `step`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `id` | yes | string | pattern: `^[A-Za-z][A-Za-z0-9_-]*$`; maxLength: 128 | The step identifier, unique in the file. |
| `actAs` | yes | array | minItems: 1; items: $ref `#/$defs/partyName` | The party names this step acts as. |
| `create` | no | $ref `#/$defs/create` | - | - |
| `exercise` | no | $ref `#/$defs/exercise` | - | - |
| `disclose` | no | array | minItems: 1; items: string | Selectors of contracts to disclose to this step. Exercise steps only. |
| `expect` | no | $ref `#/$defs/expect` | - | - |

- oneOf: exactly one of: requires `create` and without `exercise`; or requires `exercise` and without `create`.
- not: `create` and `disclose` must not appear together.

### scenario.v1.json: properties of definition `create`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `template` | yes | string | minLength: 1 | - |
| `args` | no | object | - | - |

### scenario.v1.json: properties of definition `exercise`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `contract` | yes | string | minLength: 1 | - |
| `choice` | yes | string | minLength: 1 | - |
| `args` | no | object | - | - |
| `interface` | no | $ref `#/$defs/templateRef` | - | Optional interface identifier for a direct interface exercise, written like a template reference: Module:Interface or #package-name:Module:Interface. When present, the step exercises the choice on that interface, and the identifier is sent as the ExerciseCommand templateId. |

### scenario.v1.json: properties of definition `expect`

The assertions of one step. Read and checked by the loader, and evaluated by cdx test. A fails assertion must be the only key.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `visible` | no | $ref `#/$defs/partyTemplates` | - | - |
| `not_visible` | no | $ref `#/$defs/partyTemplates` | - | - |
| `authorizers` | no | $ref `#/$defs/authorizers` | - | - |
| `fails` | no | $ref `#/$defs/fails` | - | - |

- oneOf: exactly one of: requires `fails`; or without `fails`.

### scenario.v1.json: properties of definition `authorizers`

The parties whose authority the step's root action requires. Give exactly or includes, not both.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `exactly` | no | $ref `#/$defs/partyList` | - | - |
| `includes` | no | $ref `#/$defs/partyList` | - | - |
| `minimalActAs` | no | const | const: `false` | true is refused: not supported yet. false is a no-op. |

- oneOf: exactly one of: requires `exactly` and without `includes`; or requires `includes` and without `exactly`.

### scenario.v1.json: properties of definition `fails`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `category` | yes | enum | enum: `"authorization"`, `"contention"`, `"not_found"`, `"interpretation"` | The way the ledger is expected to reject the step. |

### scenario.v1.json: properties of definition `invariant`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `never` | yes | object | additionalProperties: false | - |

### scenario.v1.json: properties of definition `invariant` / `never`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `party` | yes | $ref `#/$defs/partyName` | - | - |
| `sees` | yes | $ref `#/$defs/templateRef` | - | - |
