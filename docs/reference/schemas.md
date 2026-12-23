# cdx JSON Schema reference

<!-- Generated file. Do not edit by hand. See the note below. -->

**Who this is for / You will need.** Anyone who writes or edits a cdx
scenario file, a `cdx test` report or an MCP policy file and wants one
page that lists the JSON Schemas under `schemas/` with every property,
its type and its constraints. You need nothing but a text editor.
Reading this page does not contact a ledger or a network.

This page is **generated** from the files `schemas/*.json` of this tree.
It is generated, so edits made here are overwritten. The test
`TestSchemasReferenceNoDrift` in `internal/docscheck/schemas_ref_test.go`
regenerates it in memory and fails when the committed page differs. After
a deliberate change to a schema, regenerate it with
`CDX_UPDATE_SCHEMAS_REF=1 go test ./internal/docscheck -run TestSchemasReferenceNoDrift`
and commit the result.

The strict loaders in the Go code stay the authority: a file that passes
its schema can still be refused by rules that JSON Schema cannot express.
Each schema's description names them.

## Schemas

| File | Title | `$id` | Top-level properties |
|---|---|---|---|
| [`schemas/policy.v1.json`](#schemaspolicyv1json) | cdx mcp policy file v1 | `https://github.com/spinnaker-wind/canton-dx/schemas/policy.v1.json` | 4 |
| [`schemas/report.v1.json`](#schemasreportv1json) | cdx report v1 | `https://github.com/spinnaker-wind/canton-dx/schemas/report.v1.json` | 7 |
| [`schemas/scenario.v1.json`](#schemasscenariov1json) | cdx scenario v1 | `https://github.com/spinnaker-wind/canton-dx/schemas/scenario.v1.json` | 6 |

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

A policy file for cdx mcp --policy FILE, format version 1. It can only narrow the built-in default policy: remove tools, lower limits or restrict reads to sub-directories of the workspace. The strict loader in internal/mcppolicy is the authority; this schema lets an editor check the same shape. The loader also enforces rules that JSON Schema cannot express, and a file that passes this schema can still be refused: duplicate keys, a second JSON document, a repeated tool or root, and a file that is missing, not a regular file, a symbolic link, a FIFO, hard-linked or larger than 64 KiB are refused. See docs/mcp.md.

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

Full cdx report: run metadata, the party table, each step's outcome with its derived and observed visibility, and each assertion's outcome. The normalized view used for goldens is the same document with volatile fields omitted (meta.timestamps, durations, tool versions, costEstimation) and with contract IDs, party IDs, update IDs and offsets replaced by symbolic names. Those values differ on every run, so replacing them lets two equivalent runs compare byte for byte.

### report.v1.json: top-level properties

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `schema` | yes | const | const: `"cdx.report.v1"` | - |
| `sensitivity` | yes | const | const: `"cross-party"` | - |
| `teardown` | no | string | enum: `"LOOPBACK-VIOLATION"` | Run-level reason code, present only when the sandbox did not stop cleanly after the run (the report is still written, and cdx test exits 2). Left out when teardown succeeded. A fixed code, never free text. LOOPBACK-VIOLATION: the loopback-only check made immediately before the sandbox was stopped found a socket that was not bound to loopback. Kept in the normalized view. A new code requires updating the schema contract first. |
| `meta` | yes | object | additionalProperties: false | - |
| `parties` | yes | object | additionalProperties: string | Symbolic party name to ledger hint. |
| `steps` | yes | array | items: object (additionalProperties: false) | - |
| `assertions` | yes | array | items: object (additionalProperties: false) | - |

### report.v1.json: properties of `meta`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `cdx` | no | string | - | Tool version. Omitted from the normalized view. |
| `sdk` | no | string | - | SDK version. Omitted from the normalized view. |
| `dpm` | no | string | - | dpm version. Omitted from the normalized view. |
| `backend` | yes | string | - | - |
| `tier` | yes | string | enum: `"T1"`, `"T2"`, `"T3"` | - |
| `evidenceClass` | yes | string | - | - |
| `readInterval` | no | object | additionalProperties: false | - |
| `claimsScope` | yes | string | - | - |
| `timestamps` | no | object | additionalProperties: false | UTC timestamps. Omitted from the normalized view. |

### report.v1.json: properties of `meta` / `readInterval`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `before` | no | string | - | - |
| `after` | no | string | - | - |

### report.v1.json: properties of `meta` / `timestamps`

UTC timestamps. Omitted from the normalized view.

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `started` | no | string | - | - |
| `ended` | no | string | - | - |

### report.v1.json: properties of `steps` items

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `id` | yes | string | - | - |
| `status` | yes | string | - | - |
| `updateId` | no | string | - | - |
| `normalizedTree` | no | any | - | - |
| `derived` | no | object | additionalProperties: false | - |
| `observed` | no | object | additionalProperties: false | - |
| `diff` | no | object | additionalProperties: false | - |
| `costEstimation` | no | - | - | Omitted from the normalized view. |
| `duration` | no | string | - | Omitted from the normalized view. |

### report.v1.json: properties of `steps` items / `derived`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `informees` | no | array | items: string | - |
| `witnesses` | no | array | items: string | - |

### report.v1.json: properties of `steps` items / `observed`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `byParty` | no | object | additionalProperties: object | - |

### report.v1.json: properties of `steps` items / `observed` / `byParty` additionalProperties

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `events` | no | array | - | - |
| `offset` | no | string | - | - |

### report.v1.json: properties of `steps` items / `diff`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `created` | no | array | items: $ref `#/$defs/contractRef` | - |
| `archived` | no | array | items: $ref `#/$defs/contractRef` | - |

### report.v1.json: properties of `assertions` items

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `id` | yes | string | - | - |
| `outcome` | yes | string | enum: `"pass"`, `"fail"`, `"inconclusive"` | - |
| `evidence` | no | any | - | - |
| `reason` | no | string | - | - |
| `location` | no | string | - | - |

### report.v1.json: properties of definition `contractRef`

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `contractId` | no | string | - | - |
| `template` | no | string | - | - |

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

A cdx scenario file (*.scenario.yaml), format version 1. The strict YAML loader in internal/scenario is the authority; this schema lets an editor check the same shape while the file is written. The loader also enforces rules that JSON Schema cannot express, and a file that passes this schema can still be refused: every party named in actAs, expect or invariants must be declared in parties; a selector must name an earlier step; DAR paths must stay inside the workspace; YAML anchors, aliases, merge keys, explicit tags and repeated keys are refused. See docs/scenario-format.md.

### scenario.v1.json: top-level properties

| Property | Required | Type | Constraints | Description |
|---|---|---|---|---|
| `version` | yes | enum | enum: `1`, `"1"` | The format version: the number 1 or the string "1". |
| `name` | no | string | - | A title for the scenario. |
| `dars` | yes | array | minItems: 1; items: string (minLength: 1) | Relative paths to compiled Daml archives, starting at the Daml project directory. dars: auto is not supported yet. |
| `parties` | yes | array | minItems: 1; uniqueItems: true; items: $ref `#/$defs/partyName` | The party names the scenario uses. |
| `steps` | yes | array | minItems: 1; items: $ref `#/$defs/step` | - |
| `invariants` | no | array | minItems: 1; items: $ref `#/$defs/invariant` | Rules that hold over all steps. Read and checked by the loader, and evaluated by cdx test. |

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
