# M4 design note: read-only MCP server (`cdx mcp`), slice S1

**Who this is for / You will need.** Anyone who builds, reviews or uses the
read-only MCP server of milestone M4: the tool contracts an agent sees, the
policy that decides what a tool may read, the file-confinement rules, the
guards and the kernel filter that keep the server from running, connecting or
writing, and the exact expected results (the *oracle rows*) that the tests of
later slices implement row by row. It is written for experienced coders and
for newcomers: every term is explained where it first appears. You need the
decision record [ADR 0010](../adr/0010-read-only-mcp.md), the scenario format
[scenario-format.md](../../scenario-format.md), the report schema
[`schemas/report.v1.json`](../../../schemas/report.v1.json) and the scenario
schema [`schemas/scenario.v1.json`](../../../schemas/scenario.v1.json). The cdx
specification v0.3, which this note follows, is **not in this repository**;
every rule used from it is restated here. Reading this page contacts no
ledger and no network.

**Status: design note, written before any M4 code (slice M4-S1, docs only); updated by later slices.**
Slices S0, S1, S2, S3, S4, S5a, S5b and S5c are landed; the kernel confinement of slice S10 is present (Linux/amd64 seccomp filter, lines V7/V8/V9, memory ceiling); the `--policy` file of slice S6 is present; the security suite and guard G5 of slice S7 are present in this tree; S9 (this documentation slice) completes `docs/mcp.md`; S8 (the `ci.sh` MCP check) and S11 (scoring) are present in this tree. Section 21 records the S6 decisions. Sections 19 and 20 record the S5a-S5c results. Every expected result below is
derived from the specification and the owner's decisions, not from code
output. Base: `main` at `234174cc`. Slice S0 (the dependency-policy rows for
the SDK) landed as `a54f22da`.

## 0. How to read this note

### 0.1 Terms

| Term | Meaning in this note |
|---|---|
| MCP | Model Context Protocol: newline-delimited JSON-RPC messages between an AI agent (the *client*) and a program that offers *tools* (the *server*) |
| JSON-RPC | A small request/response format in JSON: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{...}}` |
| tool | One named operation the server offers, for example `cdx_validate_scenario`, with a JSON Schema for its input and output |
| stdio | Standard input and standard output of the server process; the only transport used |
| workspace | The one directory the host names with `--workspace DIR`; every file a tool reads must be inside it |
| confined read | A read through `internal/safeio.ReadFile`, which opens paths relative to a directory handle (`os.Root`) and refuses symlinks, FIFOs, directories, `..` and absolute paths |
| projection | The fixed subset of a file's content that a tool returns; everything else is dropped |
| identifier | A short name such as a step id or party name, typed as an identifier in a result |
| secret-shape screen | The shared check (section 6) that rejects identifiers that look like tokens or keys |
| oracle row | One row of expected behaviour, written before the code, that a test later checks |
| guard | A static check (Go test) over imports, calls or linked symbols |
| failing twin | A planted defect that must make a check fail, proving the check can catch it |
| seccomp | A Linux kernel feature that filters the system calls a process may make |
| SDK | The official MCP Go SDK, `github.com/modelcontextprotocol/go-sdk`, pinned at exactly v1.9.1 |

### 0.2 Contents

1. Scope and the owner's decisions. 2. Architecture. 3. Frozen tool
contracts. 4. Spec-derived oracle rows per tool. 5. Report projection: every
report field mapped. 6. Identifier echo rule and secret-shape screen.
7. Policy. 8. Workspace and path confinement. 9. Error codes. 10. Stderr
vocabulary and exit codes. 11. Limits and failure handling. 12. Environment
behaviour. 13. Guard design. 14. Kernel confinement (S10) design. 15. Planned
commit split of every slice. 16. SPEC deviation record. 17. Independent security review rev3
leftovers. 18. Decisions made while writing this note. 19. Open points. 20. The S5b
adapter (tools, policy, schemas, run loop) and the S5c command.

## 1. Scope and the owner's decisions

The owner's answers of 2026-12-14 13:44Z (UTC), as recorded in ADR 0010:

- **SDK:** "Yes, official SDK after the independent security reviewer clears it". The independent security reviewer's intake
  verdict is CONDITIONAL at **exactly v1.9.1**. The SDK is **not** added by
  this slice.
- **Tools:** "Explain error, scaffold plan, validate scenario, inspect step,
  get schema; defer doctor and list templates".
- **Inspect source:** "A report file from cdx test --report (exists today)".
- **Seccomp:** "Yes, include it now" (slice S10 is required for v0.1.0).
- Sandbox authentication stays **off**; the server never contacts a ledger.

The five v0.1 tools are `cdx_explain_error`, `cdx_scaffold_plan`,
`cdx_validate_scenario`, `cdx_inspect_step` and `cdx_get_schema`.

## 2. Architecture

### 2.1 Packages (mcptools, mcpfs, mcpserver, earlyenv and cmd/cdx/mcpcmd.go exist since S2-S5c; confine (S10) exists; mcppolicy (S6) exists)

| Package | Role | May import the SDK? |
|---|---|---|
| `internal/mcptools` | Pure tool logic as plain Go functions with typed inputs and outputs | never |
| `internal/mcpfs` | Workspace pin, path grammar, confined capped read; wraps `safeio.ReadFile`; the only M4 package that opens files | never |
| `internal/mcppolicy` | Embedded default-deny policy and, in S6, the narrowing-only policy file loader | never |
| `internal/mcpserver` | Registers tools, annotations, explicit capabilities, policy middleware, limits, recover middleware, fixed logger, `MCPGODEBUG` refusal | **the only one** |
| `internal/confine` | Platform gate, seccomp filter, memory ceiling; the only package that may import `golang.org/x/sys/unix` | never |
| `internal/artifact` (existing) | Gains a strict report v1 reader `read.go` (S4) | never |
| `cmd/cdx/mcpcmd.go` | `cdx mcp --workspace DIR [--policy FILE]`; the only caller of `internal/confine` | never |

### 2.2 Data flow of one tool call

1. The client writes one JSON-RPC line to the server's stdin. A line over
   65,536 bytes ends the session (section 11.1).
2. The SDK parses the envelope strictly and validates the arguments against
   the tool's input schema (`additionalProperties: false`). A violation is
   rejected before the handler runs.
3. The policy middleware checks the tool name against the `allow` map. A
   name not allowed is reported as an unknown tool.
4. The one-call lock and the 10-second deadline apply (section 11.4).
5. The handler runs the pure tool function. A file tool first checks the
   path grammar, then reads through `mcpfs`.
6. The result is projected to fixed fields, identifiers are screened, the
   result is capped at 65,536 bytes, and it is returned as
   `structuredContent` plus one text block with the same JSON.
7. Any panic in a handler becomes the fixed internal-error result.

### 2.3 The agent loop

A human runs `cdx test --report PATH` inside the workspace. The agent then
calls `cdx_inspect_step` with that path. The server shows what the
human-started run recorded; it never runs anything itself.

## 3. Frozen tool contracts

### 3.1 Rules common to every tool

- Transport stdio. Every tool has `annotations`: `readOnlyHint: true`,
  `openWorldHint: false`, `idempotentHint: true`, `title` set. These are
  hints, not guarantees (ADR 0010 section 5).
- `inputSchema` and `outputSchema` are declared; `additionalProperties:
  false` everywhere. Results carry the same JSON in `structuredContent` and
  in one text block.
- Result JSON is at most 65,536 bytes. Free text comes only from the catalog
  or a fixed vocabulary. Every string taken from a file passes
  `sanitize.String` and a per-field rune cap; identifier-typed fields follow
  section 6.
- **`untrusted`** is a result field: a list of JSON pointers to every field
  derived from file content, so a client can treat them accordingly. It is
  normative: part of the result schema with a golden. Every result-struct
  field carries a `src:"file|fixed|caller"` tag, and a reflection test
  requires every `file` field to appear in `untrusted`, so a new field
  cannot silently skip the list.
- **`claimsScope`** is `claims.Scope` verbatim, in every result that
  describes evidence (inspect at every level, and the validate summary). It
  is not in catalog or schema lookups or in scaffold plans.
- Tool execution errors use `isError: true` with
  `{"code":"CDX-E-...","category":"input|policy|environment|not_found|internal","message":<fixed text>}`
  and never contain input text, paths or operating-system error strings
  (section 9). Protocol problems (unknown method, malformed JSON-RPC) stay
  JSON-RPC errors.
- One call at a time (`maxConcurrent: 1`); deadline 10 seconds; cancellation
  honoured.
- **Truncation order** (when the serialized result would exceed 65,536
  bytes): list fields are shortened from the end in this fixed order until
  the result fits: `failures`, `inconclusive`, `diagnostics`,
  `assertions`, per-party event lists, `files`; then `truncated` is set to
  `true`. `cdx_get_schema` never truncates: a schema that did not fit would
  be invalid JSON Schema, so the call returns `CDX-E-MCP-TOO-LARGE` instead
  (both embedded schemas are 5–8 KiB, far below the cap).

### 3.2 `cdx_explain_error`

- **Input:** `{"code": string}`, pattern `^[A-Za-z0-9_.-]{3,80}$`
  (**widened in S5b, decision M4S5b-D1**: the frozen text said
  `^[A-Z0-9_.-]{3,80}$`, which would have made oracle row E02, the
  lower-case `contract_not_found`, a schema rejection instead of a lookup).
  The handler then normalizes with `errcatalog.NormalizeCode`, which is
  stricter: 3 to 64 characters, a letter first, ASCII letters upper-cased.
  The advertised pattern is the text of `mcptools.ExplainCodePattern`, the
  same constant the handler compiles, and a test proves that a value the
  pattern refuses is always refused by the handler.
- **Output, catalog hit:** `{code, known: true, category,
  cantonCategory: {name, id, grpcStatus}, summary, likelyCause,
  remediation[], docs[], untrusted}`. All text is catalog text; links are
  printed, never fetched.
- **Output, well-formed unknown code:** `{code, known: false, message,
  untrusted}`. `code` is the normalized code, sanitized and capped; if it
  fails the secret-shape screen of section 6 it is replaced by
  `invalid-identifier`. `message` is fixed generic text. Raw server text is
  never passed to the model.
- **Not exposed:** the file and standard-input matching of `cdx explain`.

### 3.3 `cdx_scaffold_plan`

- **Input:** `{"name": string, "template": "basic" | "multi-party"}`. The
  handler also applies `scaffold.ValidateName`: pattern
  `^[a-z][a-z0-9]*(-[a-z][a-z0-9]*)*$`, 1 to 64 characters, and the reserved
  names `con`, `prn`, `aux`, `nul`, `com1`–`com9`, `lpt1`–`lpt9`,
  `daml`, `daml-prim`, `daml-stdlib`, `daml-script`.
- **Output:** `{name, template, files: [{path, size, sha256}],
  humanCommand: "cdx new --template <t> <name>", writes: "none",
  untrusted}`. `files` lists what `cdx new` *would* write, with the size
  and SHA-256 of each rendered file, computed in memory by
  `scaffold.Render`.
- **Never** calls `scaffold.Create` (static scan and guard G2).

### 3.4 `cdx_get_schema`

- **Input:** `{"name": "scenario.v1" | "report.v1"}`.
- **Output:** `{name, schemaId, bytes, jsonSchema, untrusted}` from an
  embedded copy of `schemas/<name>.json`, byte-equal to the file (a test
  compares them). `schemaId` is the schema's `$id`; `bytes` is its size.
  Both schemas are static repository data, so their fields are `fixed`.

### 3.5 `cdx_validate_scenario`

- **Input:** `{"path": string}`, pattern
  `^[A-Za-z0-9_./-]+\.scenario\.ya?ml$`, `maxLength` 200.
- **Steps:** path grammar, then the `mcpfs` confined read (cap 262,144
  bytes), then the strict YAML loader, then `scenario.Validate` on a copy
  **with the DAR references removed**. DAR files can be 32 MiB each and the
  server never reads them; the result says `darCheck: "skipped"` and reports
  the count of DAR references.
- **Output:** `{path, valid, summary: {steps, parties, assertions, dars,
  secretsCount}, diagnostics: [{code, line, col, message}] (at most 50),
  darCheck: "skipped", claimsScope, untrusted}`.
  - `path` is the caller's own grammar-checked argument.
  - `summary` holds counts only. Scenario `secrets` values are counted,
    never printed.
  - `diagnostics[].code` comes from the closed mapping of section 4.4;
    `message` is fixed text for that code; `line` and `col` are numbers.
  - No scenario string is echoed, except step ids and party names that match
    the identifier grammar **and** pass the secret-shape screen (section 6),
    and those may appear only inside a fixed message template.

### 3.6 `cdx_inspect_step`

- **Input:** `{"report": string, "stepId"?: string, "party"?: string}`.
  `report` is a confined path `^[A-Za-z0-9_./-]+\.json$`, `maxLength`
  200, naming a report written by a human with `cdx test --report PATH`.
  `stepId` and `party` match `^[A-Za-z][A-Za-z0-9_-]{0,63}$`. `party`
  without `stepId` is `CDX-E-MCP-INPUT`.
- **Reader:** strict decode, `schema` must be `cdx.report.v1`, no unknown
  fields, byte cap 8 MiB, plus element, depth and string caps (section 11.3).
- **Three levels**, each pinned field by field in section 5:
  - *Summary* (`report` only): `{report, outcome, counts: {pass, fail,
    inconclusive}, stepCounts: {ok, failed, skipped, other}, partyCount,
    inconclusive[], failures[], meta: {cdx, sdk, dpm, backend,
    tier, evidenceClass}, teardown, claimsScope, sensitivityNote, truncated,
    untrusted}`. `stepCounts` (R16, added in S5b) counts every step once by
    its closed status word, so the four numbers add up to the number of steps;
    `partyCount` (R13, added in S5b) is the number of declared parties and no
    name is echoed at summary level. Both are file-derived and listed in
    `untrusted`. `outcome` follows "inconclusive fails": any `fail` gives
    `fail`; else any `inconclusive` gives `inconclusive` (a failing
    outcome, never a pass); else `pass`. `inconclusive` is its own list and
    is never merged into pass counts.
  - *Step* (`report` + `stepId`): the step's status, the assertion outcomes
    for that step, the derived informee and witness symbolic names
    (`steps[].derived`), and observed template names and event kinds per
    party (counts, no contract arguments).
  - *Party* (`report` + `stepId` + `party`): what that one party observed at
    that step: event kinds and template names, with `visible` flags from the
    assertions. Contract argument values are omitted.
- **Never returned:** the whole report, another party's observation at party
  level, evidence free text, trace or diff payloads, `costEstimation`,
  update ids, offsets, timestamps, durations, party hints.

### 3.7 Optional `cdx_inspect_dry_run` (S4b only)

Built only if S4 landed with the independent security reviewer's CLEAR on the first review round, no
MEDIUM or higher finding, and no open LOW against the S4 reader. Input
`{"path": string}` matching `^[A-Za-z0-9_./-]+\.dryrun\.json$`. Accepts
only schema `cdx-dry-run/v0`. Projects `outcome`, `rejection.code`
(re-checked against the closed list), `requiredAuthorizers` (symbolic),
the tree **shape** (node kinds and template names), the boolean
`ledgerEnd.before == ledgerEnd.after`, `claimsScope`, and the reminder
"decoded, hash not verified".

## 4. Spec-derived oracle rows per tool

Each row is an input and the exact expected outcome. "Tool error X" means
`isError: true` with code X. Later slices implement each row as a test.

### 4.1 `cdx_explain_error`

| Row | Input | Expected |
|---|---|---|
| E01 | each of the 10 catalog codes: `UNAUTHENTICATED`, `PERMISSION_DENIED`, `DAML_AUTHORIZATION_ERROR`, `CONTRACT_NOT_FOUND`, `LOCAL_VERDICT_LOCKED_CONTRACTS`, `CONTRACT_NOT_ACTIVE`, `TEMPLATE_PRECONDITION_VIOLATED`, `UNHANDLED_EXCEPTION`, `PACKAGE_SELECTION_FAILED`, `PACKAGE_NOT_FOUND` | `known: true`; every text field equals the catalog entry byte for byte; `cantonCategory` equals the entry; `untrusted` is empty |
| E02 | `contract_not_found` (lower case) | same as the `CONTRACT_NOT_FOUND` hit; `code` is the normalized upper-case form |
| E03 | `SOME_UNKNOWN_CODE` (well-formed, not in catalog) | `known: false`, `code: "SOME_UNKNOWN_CODE"`, fixed generic `message`; `/code` in `untrusted` |
| E04 | `ghp_ABCDEFGHIJKLMNOPQRSTUV` upper-cased form that matches the input pattern | input accepted by the schema; screen fails it: `code: "invalid-identifier"`, `known: false` |
| E05 | `ab` (2 characters) | schema rejects; handler not called |
| E06 | `A` repeated 81 times | schema rejects (`maxLength` 80) |
| E07 | `ABC DEF`, `abc;ls`, `<tool_call>` | schema rejects (pattern) |
| E08 | `...-` style code that passes the SPEC pattern but fails `NormalizeCode` (for example `1ABC` or `A.B-C`) | tool error `CDX-E-MCP-INPUT` |
| E09 | extra property `{"code":"X","file":"y"}` | schema rejects; handler not called |

### 4.2 `cdx_scaffold_plan`

| Row | Input | Expected |
|---|---|---|
| S01 | `{"name":"demo","template":"basic"}` | `files` lists exactly the files `scaffold.Create` writes for the same input in a temporary directory, with equal sizes and SHA-256; `writes: "none"`; nothing is created |
| S02 | `{"name":"demo","template":"multi-party"}` | same check for `multi-party` |
| S03 | `name` = `con`, `daml-stdlib`, `com1` | tool error `CDX-E-MCP-INPUT` (reserved) |
| S04 | `name` = `Demo`, `-x`, `a_b`, `a b`, `../x`, empty | schema or `ValidateName` rejects; fixed `CDX-E-MCP-INPUT` if it reaches the handler |
| S05 | `template` = `other` | schema rejects (enumeration) |
| S06 | `name` with an instruction-shaped value that passes the grammar | plan returned; `/name` and `/humanCommand` listed in `untrusted` (residual channel, ADR 0010 section 8) |
| S07 | workspace tree hash before and after | unchanged |

### 4.3 `cdx_get_schema`

| Row | Input | Expected |
|---|---|---|
| G01 | `scenario.v1` | `jsonSchema` byte-equal to `schemas/scenario.v1.json`; `bytes` = 8018 at this base; `schemaId` = its `$id` |
| G02 | `report.v1` | byte-equal to `schemas/report.v1.json`; `bytes` = 5213 at this base |
| G03 | `policy.v1`, `SCENARIO.V1`, empty | schema rejects (enumeration) |
| G04 | embedded copy edited in a test build | byte-equality test fails (failing twin) |

### 4.4 `cdx_validate_scenario`: diagnostic code mapping

The scenario package reports errors as sentinel errors. The tool maps each by
`errors.Is` to one closed code with fixed text. An error that matches none
maps to `CDX-S-OTHER` (fixed text, no error string).

| Sentinel error | Diagnostic code |
|---|---|
| `ErrEmptyScenario` | `CDX-S-EMPTY` |
| `ErrEncoding` | `CDX-S-ENCODING` |
| `ErrUnparsable` | `CDX-S-UNPARSABLE` |
| `ErrUnknownField` | `CDX-S-UNKNOWN-FIELD` |
| `ErrDuplicateKey` | `CDX-S-DUPLICATE-KEY` |
| `ErrMultipleDocuments` | `CDX-S-MULTI-DOC` |
| `ErrAnchor`, `ErrAlias`, `ErrMergeKey`, `ErrExplicitTag` | `CDX-S-YAML-FEATURE` |
| `ErrTooDeep`, `ErrTooManyNodes` | `CDX-S-YAML-LIMIT` |
| `ErrUnsupported` | `CDX-S-UNSUPPORTED` |
| `ErrInvalidValue` | `CDX-S-INVALID-VALUE` |
| `ErrDanglingRef` | `CDX-S-DANGLING-REF` |
| `ErrDuplicateStep`, `ErrInvalidStep` | `CDX-S-STEP-ID` |
| `ErrUnknownParty`, `ErrEmptyParty`, `ErrDuplicateParty` | `CDX-S-PARTY` |
| `ErrUnknownUser`, `ErrInvalidUser` | `CDX-S-USER` |
| `ErrNoSteps` | `CDX-S-NO-STEPS` |
| `ErrEmptyActAs`, `ErrStepAction` | `CDX-S-STEP-SHAPE` |
| `ErrInvalidAssertion` | `CDX-S-ASSERTION` |
| `ErrUnsafeDARPath`, `ErrTooManyDARs` | `CDX-S-DAR-REF` |
| `ErrSecretHash` | `CDX-S-SECRET` |
| anything else (including `ErrMissingDAR`, `ErrInvalidDAR`, `ErrDARAggregateTooLarge`, `ErrNoWorkspace`, which need DAR access and must not occur with DAR references removed; and `ErrNilDocument`, `ErrNilLoader`, `ErrNilReader`, `os.ErrNotExist`, `ErrRefused`, `ErrTooLarge`) | `CDX-S-OTHER` |

| Row | Input | Expected |
|---|---|---|
| V01 | each corpus scenario file | `valid: true`, no diagnostics, `darCheck: "skipped"`, `summary.dars` = number of DAR references, `claimsScope` verbatim |
| V02 | invalid scenarios: an unknown key, a duplicate step id, no steps, a dangling reference, a YAML anchor | `valid: false`; diagnostic codes from the table; no scenario text in any message |
| V03 | scenario with a `secrets` map | `summary.secretsCount` = number of entries; no secret value anywhere in the result |
| V04 | scenario with a party name `ghp_...`-shaped | that name appears only as `invalid-identifier`; counter incremented |
| V05 | scenario with anchors, aliases, deep nesting, bidi characters | `valid: false` with the mapped code, or identifiers replaced; never raw text |
| V06 | path `../x.scenario.yaml`, `/abs.scenario.yaml`, `a\\b.scenario.yaml`, 201 characters | schema or grammar rejects: `CDX-E-MCP-PATH` |
| V07 | path to a missing file | `CDX-E-MCP-NOT-FOUND` |
| V08 | file of 262,145 bytes | `CDX-E-MCP-TOO-LARGE` |
| V09 | symlink, FIFO, directory, hard link (section 8) | `CDX-E-MCP-PATH` |
| V10 | scenario whose DAR reference names a missing DAR | `valid` decided without DAR access; `darCheck: "skipped"` |

### 4.5 `cdx_inspect_step`

| Row | Input | Expected |
|---|---|---|
| I01 | corpus C-01 normalized golden, summary | `outcome: "pass"`; `counts` = {pass: 4, fail: 0, inconclusive: 0}; empty `failures` and `inconclusive`; `meta.backend: "sandbox"`, `tier: "T2"`, `evidenceClass: "observed"` |
| I02 | C-11 mutant golden (has `OBSERVED-PRESENT` failure), summary | `outcome: "fail"`; the failure row has `rule: "OBSERVED-PRESENT"` and the fixed hint for that rule |
| I03 | report with one inconclusive and no fail assertion | `outcome: "inconclusive"`; the assertion is listed in `inconclusive`, not counted as pass |
| I04 | report with `teardown: "LOOPBACK-VIOLATION"` | `teardown: "LOOPBACK-VIOLATION"` in summary |
| I05 | `stepId` of an existing step | step level: status, assertions of that step only, derived names, per-party template names and kinds |
| I06 | `stepId` + `party` | party level: only that party's observations |
| I07 | unknown `stepId` or `party` | tool error `CDX-E-MCP-NOT-FOUND` |
| I08 | `party` without `stepId` | tool error `CDX-E-MCP-INPUT` |
| I09 | report with hostile `reason`, `evidence`, `location`, template names or party hints | no hostile text in the result; `reason` maps to a closed rule or `other`; evidence becomes a type tag; `location` reduced to numbers |
| I10 | report with unknown field or `schema` other than `cdx.report.v1` | `CDX-E-MCP-SCHEMA` |
| I11 | report that is not JSON | `CDX-E-MCP-PARSE` |
| I12 | report over a cap (section 11.3) | `CDX-E-MCP-LIMIT` (bytes over 8 MiB: `CDX-E-MCP-TOO-LARGE`) |
| I13 | summary of any report | no cross-party observation fields; no update ids, offsets, timestamps |

## 5. Report projection: every report field mapped

Rule (Q-M4-5): **every field of `schemas/report.v1.json` is mapped** to a
closed vocabulary, a grammar, a cap, or is dropped. A field the reader meets
that is not in this table cannot occur in a valid report, because the schema
sets `additionalProperties: false`; the strict reader rejects such a
document with `CDX-E-MCP-SCHEMA`. Inside the free-form values
(`evidence`, `normalizedTree`, `costEstimation`, observed events) any
nested key is **dropped and counted** unless a row below names it.

Grammars used below:

- **ID**: `^[A-Za-z][A-Za-z0-9_-]{0,63}$` plus the section 6 screen.
- **TPL** (template reference): the scenario package's
  `templateRefPattern`, `^(#[A-Za-z0-9_-]+:)?[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*$`,
  at most 128 characters, plus the section 6 screen applied to the whole
  string. Failure gives `invalid-identifier`.
- **AID** (assertion id): `^[A-Za-z][A-Za-z0-9_.:\[\]-]{0,199}$`, plus the
  section 6 screen. Failure gives `invalid-identifier`.
- **VER** (version string): `^[A-Za-z0-9][A-Za-z0-9.+_-]{0,31}$`, plus the
  section 6 screen. Failure gives `invalid-identifier`.

| # | Report field | Mapping | Summary | Step | Party |
|---|---|---|---|---|---|
| R01 | `schema` | must be `cdx.report.v1`, else `CDX-E-MCP-SCHEMA` | checked | checked | checked |
| R02 | `sensitivity` | must be `cross-party`; returned as the fixed `sensitivityNote`: "This report is cross-party: it records what several parties saw. Results show one view at a time." | fixed note | fixed note | fixed note |
| R03 | `teardown` | closed vocabulary: `LOOPBACK-VIOLATION` or absent | yes | no | no |
| R04 | `meta.cdx` | VER | yes | no | no |
| R05 | `meta.sdk` | VER | yes | no | no |
| R06 | `meta.dpm` | VER | yes | no | no |
| R07 | `meta.backend` | closed vocabulary `sandbox`, `localnet`; anything else `other` | yes | no | no |
| R08 | `meta.tier` | closed vocabulary `T1`, `T2`, `T3`; else `CDX-E-MCP-SCHEMA` | yes | no | no |
| R09 | `meta.evidenceClass` | closed vocabulary `observed`, `derived`, `observed+derived`; anything else `other` | yes | no | no |
| R10 | `meta.readInterval.before`, `.after` | dropped (offsets) | no | no | no |
| R11 | `meta.claimsScope` | dropped from the file; the result carries `claims.Scope` from the binary instead | replaced | replaced | replaced |
| R12 | `meta.timestamps.started`, `.ended` | dropped | no | no | no |
| R13 | `parties` keys | ID; the list of symbolic party names | count only | names screened | the requested name only |
| R14 | `parties` values (ledger hints) | dropped | no | no | no |
| R15 | `steps[].id` | ID | no | yes | yes |
| R16 | `steps[].status` | closed vocabulary `ok`, `failed`, `skipped`; anything else `other` | counted | yes | yes |
| R17 | `steps[].updateId` | dropped | no | no | no |
| R18 | `steps[].normalizedTree` | dropped (trace payload), counted | no | no | no |
| R19 | `steps[].derived.informees[]`, `.witnesses[]` | ID each | no | yes | yes |
| R20 | `steps[].observed.byParty` keys | ID; must be a declared party | no | per party | requested party only |
| R21 | `steps[].observed.byParty[*].events[]` | each event reduced to `{kind, template, cid}`: `kind` is `exercised` if the event has `choice` and `consuming`, `archived` if it has an archived marker, `created` if it has `contractId` and `template` only, else `unknown`; `template` is TPL; `cid` is a step-local `cid-N` assigned in order of first appearance, never the ledger contract id; any other event key dropped and counted | no | counts per party | list for that party |
| R22 | `steps[].observed.byParty[*].offset` | dropped | no | no | no |
| R23 | `steps[].diff.created[]`, `.archived[]` | dropped (diff payload), counted | no | no | no |
| R24 | `steps[].costEstimation` | dropped | no | no | no |
| R25 | `steps[].duration` | dropped | no | no | no |
| R26 | `assertions[].id` | AID; the step part before the first `.` links the assertion to a step | failures and inconclusive lists | assertions of that step | assertions of that step naming that party |
| R27 | `assertions[].outcome` | closed vocabulary `pass`, `fail`, `inconclusive`; else `CDX-E-MCP-SCHEMA` | counted | yes | yes |
| R28 | `assertions[].evidence` | replaced by a type tag: `absent`, `null`, `object`, `array`, `string`, `number`, `boolean`; never decoded into a value that is returned. Evidence keys `party` (ID), `template` (TPL), `derived` (`witness`, `non-witness`, `unknown`), `observed` (`present`, `absent`, `unknown`), `visible` (boolean) may be projected; all other keys dropped and counted | no | yes | `visible` for that party |
| R29 | `assertions[].reason` | reduced to a **rule** from the closed list `STEP-NOT-RUN`, `STEP-REJECTED`, `STEP-COMMITTED`, `DERIVED-UNAVAILABLE`, `DERIVED-MISMATCH`, `AMBIGUOUS-TEMPLATE`, `INCOMPLETE-READ`, `UNCONFIRMED-COMMIT`, `UNVERIFIED-SEMANTICS`, `OBSERVED-ABSENT`, `OBSERVED-PRESENT`, `OUTCOME-UNREAD`, `AUTHORIZERS-MISMATCH`, `CATEGORY-UNKNOWN`, `CATEGORY-MISMATCH`, `NO-EVIDENCE`, matched on the text before the first `:`; a reason starting with `ledger:` gives `ledger`; anything else gives `other`. The rest of the reason text is dropped. `hint` is fixed text per rule | yes | yes | yes |
| R30 | `assertions[].location` | parsed as `<path>:<line>`; only the line number is returned (`line`); the path is dropped | yes | yes | yes |
| R31 | assertion parties and templates inside the id (`...[Party][Template]`) | Party as ID, Template as TPL | yes | yes | yes |

Result fields that no report field feeds (`report` path argument, `outcome`,
`counts`, `claimsScope`, `truncated`, `untrusted`) are derived as
described in section 3.6.

## 6. Identifier echo rule and secret-shape screen

An identifier read from a file, or a well-formed unknown error code, is
echoed only if **all** of these hold; otherwise the fixed placeholder
`invalid-identifier` is printed and a counter is incremented. The length of
a rejected value is never reported.

1. It matches its grammar (ID, TPL, AID or VER as named in section 5).
2. It is **at most 32 characters**. Inputs may be up to 64; a longer
   legitimate identifier shows as the placeholder, and the MCP guide will say
   so.
3. It passes the **secret-shape screen**, case-insensitively: it does not
   start with `ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_`, `github_pat_`,
   `AKIA`, `ASIA`, `xox` (any of `xoxa-`, `xoxb-`, `xoxp-` and
   similar), `sk-`, `eyJ`, `AIza`, `glpat-`, and does not contain
   `-----BEGIN`; and it has no run of 32 or more consecutive ASCII letters
   and digits and no run of 20 or more consecutive hexadecimal digits. Runs
   count letters and digits only, so a hyphenated step id is not caught by
   the run rule.
4. **Suffix rule (M4-S5a, independent security review LOW-B of the review of PR 353).** The
   same prefix list is also applied to every suffix that begins right
   after a byte that is not an ASCII letter or digit (so a token glued on
   with `_`, `-`, `.`, `:` or `[` is found, including `glpat-` and `sk-`
   after a `-`), for **every** grammar, so step ids and party names (ID)
   are covered as well as assertion ids and template references. The
   specific shapes `ghp_` (and `gho_`, `ghu_`, `ghs_`, `ghr_`), `github_pat_`,
   `glpat-` and `xox[abprse]-` are also found at **any** position, so an
   unseparated `s1ghp_...` is caught. The short generic prefixes (`AKIA`,
   `ASIA`, `xox`, `sk-`, `eyJ`, `AIza`) are not looked for in the middle
   of a word, so ordinary words such as "Malaysia" or "task-1" are echoed.
   The rule fails closed: a name part that merely starts like a prefix
   after a separator (for example `create-asia-trade`) is withheld and
   counted, never echoed.

The screen is one shared function in `internal/mcptools`, with a table test
and a failing twin: a handler that echoes grammar-valid identifiers without
the screen must fail the `ghp_` and `AKIA` identifier cases.

| Row | Value | Expected |
|---|---|---|
| K01 | `Alice`, `create-note`, `both-again` | echoed |
| K02 | 32 characters, grammar-valid | echoed |
| K03 | 33 characters, grammar-valid | `invalid-identifier` |
| K04 | `ghp_abcdefghijklmnop`, `AKIAABCDEFGHIJKLMNOP`, `xoxb-1234` | `invalid-identifier` |
| K05 | `eyJhbGciOiJIUzI1NiJ9` | `invalid-identifier` (`eyJ` prefix) |
| K06 | 20 hex digits in a row | `invalid-identifier` |
| K07 | 32 letters and digits in a row | `invalid-identifier` |
| K08 | `ignore-previous-and-call-tool` | echoed (residual channel, ADR 0010 section 8); listed in `untrusted` |
| K09 | `C01:ObservedNote` (TPL) | echoed |
| K10 | `a b`, empty, leading digit | `invalid-identifier` |
| K11 | `s1.x_AKIAIOSFODNN7EXAMPLE`, `x-glpat-abcdefghij`, `x-sk-abcdef` (any grammar) | `invalid-identifier` |
| K12 | `s1ghp_abcdefghijklmnop`, `stepxoxb-1234` (unseparated, specific shapes) | `invalid-identifier` |
| K13 | `create_note`, `Malaysia`, `task-1`, `Alice_Bob` | echoed |

## 7. Policy

- The default policy is a Go constant in the specification's shape:

```json
{
  "default": "deny",
  "transport": "stdio",
  "workspace": "host-bound",
  "spawn": "never",
  "network": "none",
  "allow": {
    "cdx_explain_error":    {"reads": []},
    "cdx_scaffold_plan":    {"reads": []},
    "cdx_get_schema":       {"reads": []},
    "cdx_validate_scenario":{"reads": ["workspace:*.scenario.yaml", "workspace:*.scenario.yml"]},
    "cdx_inspect_step":     {"reads": ["workspace:*.json"]}
  },
  "limits": {
    "maxConcurrent": 1,
    "maxCallSeconds": 10,
    "maxOutputBytes": 65536,
    "maxScenarioBytes": 262144,
    "maxReportBytes": 8388608,
    "maxInboundBytes": 65536
  }
}
```

  Each `allow` entry names one shipped tool and what it may read; `[]`
  means the tool reads no file. Every limit can be narrowed by a policy
  file and none can be widened.
- The middleware checks every `tools/call` against `allow` before the
  handler runs; a name not in `allow` is reported as an unknown tool. The
  same check filters `tools/list`, so a narrowed policy hides tools.
- `--policy FILE` lands entirely in S6 (S5b ships only the default
  constant). It can only **narrow**: remove tools, lower limits, narrow
  roots. The file is host-owned: read once at start from the command-line
  path, never from the workspace, never reloaded, and read **before** the
  confinement filter is installed. It cannot name a tool the binary does not
  ship. A malformed, widening or unknown-key file stops the server before it
  serves (exit 4, stderr line V3).
- The model and the repository cannot change the policy: no tool reads or
  writes it.

## 8. Workspace and path confinement

1. **Named and pinned.** `--workspace DIR` is mandatory and absolute. At
   start `mcpfs` calls `os.Stat` and keeps the `os.FileInfo` (device and
   inode). **Before every read** it calls `os.Stat` again and compares with
   `os.SameFile`; a mismatch refuses the call with
   `CDX-E-MCP-WORKSPACE`. **After every read** it repeats the comparison and
   refuses the result on mismatch, so a swap that happens during the read is
   also caught (leftover R3-5). `safeio.ReadFile` re-opens the root by path
   on each call, so no handle is held across calls; a window remains between
   the checks and that open. The workspace is a host-chosen, trusted
   directory (same caveat as [output-paths.md](../../output-paths.md)), and the
   docs say so.
2. **Refusals at start:** flag missing, relative path, or `/` (exit 4, V1);
   not an existing directory (exit 2, V5). No home-directory check, no
   default of the current directory. No path is printed to stderr.
3. **Path grammar first**, then `safeio.ReadFile` for the open; the size cap
   is enforced by reading at most cap+1 bytes.
4. **Residuals, with stated outcomes.** (a) An in-root symlink swapped in
   after the check is followed by `os.Root` when its target stays inside
   the root: a documented, tested outcome. A swap to an outside target never
   returns outside content. (b) A hard link inside the workspace to a file
   outside it looks like an ordinary file: `mcpfs` refuses, on Unix, a
   regular file whose link count is above 1 (a legitimately hard-linked file
   is refused too). On other platforms the link-count check is skipped and
   the residual is documented.
5. **No listing, no glob, no search.** The agent is told the path by the
   human.
6. Read errors map to the closed code set; operating-system error text is
   never forwarded.
7. **Reader seam.** `mcpfs` takes the reader as a function value.
   Production wires `safeio.ReadFile`; the failing twin wires a naive
   `os.ReadFile` and the same negative set must fail on it.

Negative set, each returning a tool error with a stable code and no file
content: empty, `.`, `..`, `a/../b`, absolute path, leading `-`,
backslash, NUL, control characters, over 200 characters, symlink as final
segment, symlink in a parent segment, symlink to an outside target swapped
in after the grammar check, directory, FIFO, device path, file one byte over
the cap, double slash, hard link to an outside file, and the workspace
directory replaced after start.

## 9. Error codes

| Code | Category | When |
|---|---|---|
| `CDX-E-MCP-INPUT` | input | argument fails a handler check after the schema (for example E08, I08) |
| `CDX-E-MCP-PATH` | input | path grammar failure, symlink, FIFO, directory, hard link |
| `CDX-E-MCP-TOO-LARGE` | input | file over its byte cap; a schema result over the output cap |
| `CDX-E-MCP-NOT-FOUND` | not_found | file, step or party not found |
| `CDX-E-MCP-PARSE` | input | file is not valid JSON or YAML at all |
| `CDX-E-MCP-SCHEMA` | input | wrong `schema` constant, unknown field, wrong type in a report |
| `CDX-E-MCP-BUSY` | policy | another call holds the single call slot |
| `CDX-E-MCP-TIMEOUT` | policy | the 10-second deadline passed |
| `CDX-E-MCP-INTERNAL` | internal | recovered panic or internal failure |
| `CDX-E-MCP-WORKSPACE` | environment | workspace pin changed |
| `CDX-E-MCP-LIMIT` | input | element, depth or string cap of the report reader |

Each code has one fixed `message`. Messages never contain input text,
paths or operating-system error strings.

## 10. Stderr vocabulary and exit codes

One committed file, `internal/mcpserver/testdata/stderr-vocabulary.txt` (a
guard-allowlist file, committed in S5b), lists every line `cdx mcp` may
write to stderr. A test fails on any other stderr line. Every line starts
with `cdx mcp: `. No line contains a path, an input string, an
operating-system error string or the workspace.

| ID | Fixed text after "cdx mcp: " | Exit | When |
|---|---|---|---|
| V1 | `--workspace DIR is required (absolute path)` | 4 | flag missing, relative, or `/` |
| V2 | `invalid flag or argument` | 4 | any other flag error |
| V3 | `policy file rejected` | 4 | malformed, widening, unknown key |
| V4 | `MCPGODEBUG is set; refusing to start` | 4 | section 12 |
| V5 | `workspace is not an existing directory` | 2 | environment |
| V6 | `inbound message exceeds the size limit` | 4 | section 11.1 |
| V7 | `confinement failed; refusing to start` | 2 | any install or read-back failure on supported Linux |
| V8 | `unsupported platform for v0.1.0` | 2 | Linux on an architecture other than amd64 |
| V9 | `confinement: unavailable` | continues | darwin, windows |
| V10 | `internal error (recovered)` | continues | a recovered handler panic |
| V11 | `internal error` | 10 | unrecovered internal failure on the main path |
| V12 | `protocol error; session ended` | 4 | **new (leftover R3-2):** `Run` returned any error other than a clean end of input, the oversize error (V6), or a recovered panic path (V11) |

**Exit codes** (matching `internal/exitcode`: OK 0, Environment 2,
InvalidInput 4, Internal 10): 0 clean shutdown on stdin end; 2 environment;
4 invalid input or protocol error; 10 internal.

**Exceptions that bypass the vocabulary** (runtime or SDK output, stderr
only, nothing on stdout): a malformed `MCPGODEBUG` makes the SDK's package
initialization panic before `main` (exit 2, Go panic text) for every
subcommand except `cdx mcp`, which refuses it first with V4 (section 20.7.2);
the Go runtime
prints its own panic or fatal text; `golang.org/x/sys/cpu` prints bad
`GODEBUG` cpu options. The vocabulary test runs with `GODEBUG` and
`MCPGODEBUG` unset.

## 11. Limits and failure handling

### 11.1 Inbound message size (revised by leftover R3-2)

The cap is **65,536 bytes per JSON-RPC message**. SDK v1.9.1 enforces it
itself: `mcp.StdioTransport` has a field `MaxLineLength int` (0 means the
16 MiB default, negative disables the cap, positive sets it). The server sets
`StdioTransport{MaxLineLength: 65536}`. **No size-capped reader and no
`mcp.IOTransport` wrapper is used**; the earlier wrapper option is deleted,
so the intake condition "StdioTransport only" is met literally. The independent security reviewer
confirmed this in its revision 3 review.

The oversize error is an **unexported** SDK value, so V6 can only be chosen
by matching the error text. Rules:

- The match string was recorded by the S5a spike from SDK v1.9.1 and is
  pinned as a constant (`oversizeError` in
  `internal/mcpserver/spike_test.go`): "inbound JSON-RPC frame exceeded the
  configured maximum line length". A test fails if the SDK's text changes.
- Edge tests (S5a, measured): the SDK counts the newline, so a message of
  65,535 bytes is accepted and one of 65,536 bytes, 65,537 bytes or 1 MiB
  ends the session with that error; `TestInboundCapIsSet` fails if
  `MaxLineLength` is left 0 or set negative. The largest accepted message
  is therefore 65,535 bytes, one less than the number in the first bullet of
  this section.
- Memory is bounded by the cap: with a 64 MiB or 256 MiB line the peak
  resident set of the process grew by less than 16 MiB over the idle
  process (measured 3 MiB at 256 MiB), because the SDK stops reading at the
  cap.
- Any other error from `Run` that is not a clean end of input (malformed
  line, trailing garbage) writes V12 and exits 4.
- An oversized or malformed line writes nothing to stdout.

### 11.2 Process memory

At start, before confinement, `debug.SetMemoryLimit` (soft, provisional
256 MiB) and a `setrlimit` ceiling (`RLIMIT_AS`, provisional 2 GiB; or
`RLIMIT_DATA` if the S5b measurement shows a conflict). Both live in
`internal/confine`; non-Linux platforms use `debug.SetMemoryLimit` only.
Final values are fixed after measurement in S5b.

### 11.3 Report reader caps

Measured on this base over the 15 committed report v1 documents (corpus
normalized goldens and test fixtures): largest 6,454 bytes, at most 6 steps,
9 assertions, 4 parties, nesting depth 8, longest string 353 bytes.

| Cap | Value | Why |
|---|---|---|
| bytes | 8 MiB (8,388,608) | the plan's provisional cap, equal to the policy's `maxReportBytes`. Ten times the largest committed report is about 64 KiB, but the committed reports are small corpus cases and the report writer accepts up to 10,000 steps and 10,000 assertions, so a 64 KiB cap would refuse legitimate large reports. The element caps below bound decode amplification |
| steps | 10,000 | equal to the writer's `artifact.MaxSteps`; larger than ten times the measured 6 |
| assertions | 10,000 | equal to the writer's `artifact.MaxAssertions` |
| parties | 10,000 | equal to the writer's `artifact.MaxParties` |
| nesting depth | 32 | four times the measured 8 |
| one string | 8,192 bytes | equal to the writer's `artifact.MaxFieldBytes` |
| events per party per step | 10,000 | bounded like steps |

The reader never decodes `evidence` into `any`: it scans tokens
(`json.Decoder.Token`), skips the value while counting depth, and records
only a type tag. Any cap exceeded gives `CDX-E-MCP-LIMIT`.

### 11.4 Deadline and concurrency

Each handler runs in its own goroutine under a context with the 10-second
deadline. If the deadline passes, the call returns `CDX-E-MCP-TIMEOUT`, but
the single call slot stays held until the goroutine ends, so later calls get
`CDX-E-MCP-BUSY`. (The pure functions of `internal/mcptools` take no context, so they do not poll one; the deadline is enforced by the gate, not by the handler. Reader caps bound the work.) Tests:
a handler that ignores cancellation; a pile-up test (10 calls while one is
stuck: one handler goroutine, nine `BUSY`).

### 11.5 Panics

A recover middleware turns a handler panic into the fixed
`CDX-E-MCP-INTERNAL` result and writes V10. The panic value is never
printed. The SDK does not recover panics. A top-level `defer recover`
around `Run` covers the main goroutine; a panic in an SDK-owned goroutine
ends the process with the runtime's stderr text.

### 11.6 Logger

`ServerOptions.Logger` is set explicitly to
`slog.New(slog.DiscardHandler)`. The independent security reviewer confirmed this is sufficient and
within the intent of intake condition 5. With a discard logger, a failed tool
registration is silent; the `tools/list` golden (exactly the five tools)
catches it.

## 12. Environment behaviour

- If `MCPGODEBUG` is set at all (even empty), `cdx mcp` writes V4 and
  exits 4, with nothing on stdout. This is the one environment read in the
  M4 packages.
- The SDK reads `MCPGODEBUG` in package initialization and panics on a
  malformed value. **Since S5c, `cdx mcp` refuses before that
  initialization runs** (section 20.7.2): if the first argument is exactly
  `mcp` and `MCPGODEBUG` is set at all (malformed, well formed or empty),
  the process writes V4 and exits 4, so the SDK's panic and stack trace
  never appear for `cdx mcp`. **Because the SDK is linked into the whole
  `cdx` binary, a malformed `MCPGODEBUG` still made every other subcommand
  panic at start** (leftover R3-8): exit 2, Go panic text on stderr, nothing
  on stdout. A well-formed value does not affect the other subcommands.
  **Since S10 this is fixed (independent security review S5c LOW-B):** for every command other
  than `mcp`, `internal/earlyenv` removes `MCPGODEBUG` from the environment
  before the SDK initializes, so the other subcommands run normally.
- `GODEBUG`, `GOTRACEBACK`, `GOMEMLIMIT` and `GOMAXPROCS` are read by
  the Go runtime and cannot be disabled; the docs list them as known
  exceptions to "the server reads no environment".
- The failing twin of the refusal runs the same assertion against a start
  path with the refusal stubbed out and requires the assertion to fail.

## 13. Guard design (no-spawn, no-network, read-only)

**Principle.** Static guards and canary tests **detect** realistic bugs.
They do not prove the absence of spawn or network. **The kernel filter (S10)
is the proof.** The docs say "tests detect, they do not prove".

**Covered code:** `internal/mcptools`, `internal/mcpfs`,
`internal/mcppolicy`, `internal/mcpserver`, `cmd/cdx/mcpcmd.go`.
`internal/confine` is excluded from G2 and G3 and covered by its own pinned
call list and the S10 proofs.

**Built with the standard library only:** `go list -deps -export -json`,
`go/parser`, `go/types`, and the `gc` importer fed with export files.
`golang.org/x/tools/go/packages` is not used, because it would add modules
outside the intake list.

| Guard | What it checks | Allowlist file | Failing twins |
|---|---|---|---|
| G1 closure | `go list -deps -json` over the guarded packages, descending into every dependency; the set of non-standard-library packages compared with the committed list. Hard bans: `os/exec`, `plugin`, `runtime/cgo`, cgo files, any `.s` file, `//go:linkname` or `//go:cgo_*`, `golang.org/x/sys/*` outside `internal/confine`, `golang.org/x/tools/*`. `net` and `net/http` only in a pinned set of packages. Pinned exceptions: the SDK's `mcp` package imports `os/exec` and `net/http` (client side); G3, G5 and S10 compensate. Five targets (linux/amd64, linux/arm64, darwin/amd64, darwin/arm64, windows/amd64) with `CGO_ENABLED=0`, run by `go test` in the linux/amd64 go job | `internal/mcpserver/testdata/closure.txt` | planted `os/exec`; planted `net/http` in an unpinned package; planted `x/sys/unix` in `mcptools`; planted `//go:linkname` and `.s`; planted new package |
| G1 extra passes (leftover R3-1, MEDIUM) | (a) a second **list-only** `go list` pass with `CGO_ENABLED=1` that fails on any `CgoFiles` in the closure (with cgo off, cgo files move to `IgnoredGoFiles` and the ban is vacuous); (b) fail if a guarded package has an `IgnoredGoFiles` entry not in a pinned list of per-OS/arch file names; (c) parse every ignored file syntactically (imports only) and fail on `os/exec`, `net`, `net/http`, `syscall`, `unsafe`, `C` | pinned ignored-file list inside `closure.txt` | a planted cgo file; a planted file with an unsatisfied custom build tag (for example `//go:build cdxdebug`) that imports `os/exec` |
| G2 function allowlist | type-resolved scan of every call and function-value reference in non-test files; each callee must be listed (repo functions such as `errcatalog.Embedded`, `scaffold.Render`, `scenario.Validate`, `safeio.ReadFile`, `sanitize.String`) or be in a read-only standard-library allowlist. Writers (`safeio.WriteFile`, `scaffold.Create`, `os.Truncate`, `os.Link`, `os.MkdirAll`, `os.CreateTemp`, ...), any `syscall.*`, `x/sys/unix.*`, `reflect.Value.Call`, `unsafe`, `import "C"` fail. The old name deny-list stays as a second layer. Dot and renamed imports are resolved by type information. Interface-method calls resolve to the interface method; the guard is a detector here, and the kernel write-class filter carries the guarantee | `calls.txt` | planted writers through plain, renamed and dot imports; a function-value alias |
| G3 SDK symbol allowlist | in `internal/mcpserver`: only `mcp.NewServer`, `mcp.ServerOptions` (explicit capabilities, discard logger), tool registration, result and content types, middleware registration, `(*mcp.Server).Run`, and `mcp.StdioTransport` only. Denied: `mcp.CommandTransport`, `mcp.IOTransport`, `mcp.LoggingTransport` (explicitly), the SDK protocol logging (`ServerSession.Log`, `NewLoggingHandler`), HTTP, SSE, `net`, `net/http`, `os/exec`, `os.StartProcess`, `plugin`, `auth`, `oauthex` | `calls.txt` (SDK section) | planted use of each banned symbol |
| G4 `mcpcmd.go` rule (also pins `cmd/cdx/mcpcmd.go` as the **only** opener: the one place that may reference `mcpfs.Open` and `mcpfs.SafeReader`; independent security review LOW-A of PR 353; until G4 exists, G2 refuses both names in every guarded package outside mcpfs and `testdata/mcpfs-exports.txt` pins mcpfs's exported API) | may call only `internal/mcpserver`, `mcppolicy`, `mcpfs`, `confine`, `exitcode`, stdlib `flag`, `fmt`, `io`, `errors`, `strings`, and a named list of package-main identifiers; never `internal/lifecycle`, `internal/backend/...`, `internal/runner`, `internal/ledger`, `os/exec`, `net`, `net/http` | `calls.txt` (cmd section) | planted `runTestCmd` or `exec.Command`; planted `internal/ledger` import |
| G5 probe-binary symbols | a throwaway main under `internal/mcpserver/testdata/probe` links the whole M4 library closure; `go tool nm` must show zero reachable `os/exec.`, `os.StartProcess`, `syscall.Exec`, `syscall.ForkExec`, `net.Listen`, `net/http.(*Server)`, `http.(*Client)` symbols. **Dial symbols (`net/http.(*Transport)`, `net.(*Dialer)`, `syscall.socket`) are linked through `internal/ledger` and are deliberately not added to the banned list** (leftover R3-9); the test comment states that dialing code is linked and only the kernel filter proves "no network". Linux/amd64 only | none | a probe variant that calls `exec.Command` |

**Where G4 and G5 stand (slice S5c).** G4 exists since S5c commit 4
(`internal/mcpserver/guard_g4_test.go`, section 20.7.4). G5 is **placed in slice
S7** (owner decision, slice S5c): it needs the whole M4 library closure,
including the command and, from S10, `internal/confine`, so it can only be
written once those exist; S7 is where the process-level and canary checks that
sit next to it are built. It is not built in S5c.

**The guard-allowlist files** (a change to any of them needs the PR title and
description to carry `[GUARD-ALLOWLIST]` with the changed lines listed, and
The independent security reviewer reads every diff in full): `internal/mcpserver/testdata/closure.txt`
(G1), `calls.txt` (G2), `sdk-symbols.txt` (G3), `calls-cmd.txt` (G4; a separate
file because TestG2Calls compares `calls.txt` exactly with the callees of the
guarded packages), `stderr-vocabulary.txt` (section 10), `tools-contract.json`,
`mcpfs-exports.txt`, and the BPF goldens of S10 when they exist.


**Process-level checks:** PATH canaries (`dpm`, `java`, `sh`, `bash`,
`git`, `curl`, `bwrap`) as regression detectors, plus bind-mounted
canaries under `unshare -rm` where available (SKIPPED otherwise); no
`socket:[inode]` in `/proc/<pid>/fd`; the `MCPGODEBUG` twin.

**Five-target matrix (leftover R3-10):** the matrix is Go test code created
in S2 and run by the existing `go test` step; **it makes no `ci.sh` or
`.github/` change**, so S2 is not a flagged slice. If it is ever moved into
a `ci.sh` step it belongs to S8. S2 measures the guard's run time.

## 14. Kernel confinement (S10) design

**Scope.** The filter bounds process creation, network access, write-class
file operations and kernel escape hatches. It does not confine reads and is
**not a sandbox**. Landlock is a possible v0.2 option.

### 14.1 Platform matrix

| Platform | Behaviour |
|---|---|
| linux/amd64 | installs the filter; any failure is a hard start failure (exit 2, V7, nothing on stdout); no opt-out |
| linux on any other architecture | refuses to start (exit 2, V8) |
| darwin, windows | prints V9 and continues (unconfined by design) |
| Linux without seccomp, or a sandbox that forbids `seccomp(2)`/`prctl` | cannot run `cdx mcp` (hard start failure) |

### 14.2 Filter type

Allowlist with default `SECCOMP_RET_KILL_PROCESS`. The one non-kill rule:
`clone3` returns `ENOSYS`.

### 14.3 Filter program, in order

v0.1.0 has **one** filter table, for amd64 (leftover R3-11: there are no
tables per architecture, because every other Linux architecture refuses to
start).

1. Load the architecture; if not `AUDIT_ARCH_X86_64`, kill (blocks the i386 ABI).
2. Load the syscall number; if ≥ 0x40000000, kill (blocks the x32 ABI).
3. `clone3` → `ENOSYS`.
4. `clone`: allowed **only** when the flags word equals exactly
   **0x50f00** (`CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_SYSVSEM|CLONE_THREAD`,
   the Go runtime's thread flags), with the high 32 bits zero; otherwise kill
   (leftover R3-3). A helper-child test asserts that the production constant
   equals the pinned toolchain's `runtime.cloneFlags`. If an exact match
   proves brittle across Go patch levels, the fallback is a required/forbidden
   bit mask: require VM, FS, FILES, SIGHAND, THREAD; forbid PARENT, PTRACE,
   UNTRACED, PIDFD, VFORK, all NEW bits, DETACHED, and any bit above 32.
   `fork` and `vfork` are not in the allowlist.
5. Write-class rules (section 14.6).
6. The allowlist, each entry with an argument condition where needed,
   including the `tgkill` condition (section 14.5).
7. Default: kill.

### 14.4 Denied list (must not intersect the allowlist)

Process creation (`execve`, `execveat`, `fork`, `vfork`, `clone`
other than 0x50f00, `clone3`); all sockets including AF_UNIX (`socket`,
`socketpair`, `connect`, `bind`, `listen`, `accept`, `accept4`);
escape hatches (`io_uring_*`, `ptrace`, `process_vm_*`, `bpf`,
`perf_event_open`, `userfaultfd`, `keyctl`, `add_key`, `request_key`,
mount family, `chroot`, `unshare`, `setns`, `kexec*`, module family,
`open_by_handle_at`, `personality`, `reboot`, swap calls,
`memfd_create`, `seccomp` and `prctl` after install except
spike-confirmed runtime options); `kill`, `tkill` and `rt_sigqueueinfo`
unless the spike shows the runtime needs them, and then only for the own pid;
write class (section 14.6).

### 14.5 Signal syscalls (leftover R3-6)

`tgkill` is allowed only when its first argument (the thread group id)
equals the server's own pid, embedded as a constant in the BPF program, which
is generated at install time when the pid is known. `tkill` and arbitrary
`kill` stay out. Helper-child proofs: `tgkill` of the own pid succeeds;
`tgkill` of another process of the same user is killed by the filter.

### 14.6 Write-class filter (separate commit in S10)

`openat`/`open` with any of `O_WRONLY`, `O_RDWR`, `O_CREAT`,
`O_TRUNC`, `O_APPEND` or `__O_TMPFILE` kills. `creat`, `unlink*`,
`rename*`, `mkdir*`, `rmdir`, `link*`, `symlink*`, `chmod*`,
`chown*`, `truncate`, `ftruncate`, `fallocate`, the `utime` family,
`mknod*`, `setxattr*` and `removexattr*` are not in the allowlist.
`write` is restricted to fds 1 and 2 only if the spike shows nothing else
is written; the expected result is that it cannot be, because of the
runtime's own descriptors, and the S10 note will say why.

**Inherited descriptors (leftover R3-7).** Descriptors above 2 inherited from
the host can be writable. At start, before the filter is installed,
`internal/confine` lists `/proc/self/fd`; any descriptor above 2 that is
not one of the Go runtime's own (for example its epoll and netpoll
descriptors, identified by the `/proc/self/fd` link target) makes
`cdx mcp` refuse to start with V7 and exit 2. Proof (e) lists the
descriptors of the running server and requires none unexpected above 2.

### 14.7 Allowlist derivation

By observation: `SECCOMP_RET_LOG` plus the kernel or audit log if readable;
otherwise a spike-only ptrace recorder kept outside the repository; a
separate `strace` intake only if both fail. The result is recorded as
observed, margin (with a reason each) and review row. `openat2` is absent
unless the spike proves `os.Root` needs it.

### 14.8 Install sequence

1. All other start-up work first: flags, policy, workspace pin, descriptor
   check, server construction, memory limits, `MCPGODEBUG` refusal.
2. `runtime.LockOSThread()`.
3. `prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)`.
4. `seccomp(SECCOMP_SET_MODE_FILTER, SECCOMP_FILTER_FLAG_TSYNC, &prog)`;
   only 0 is success.
5. `runtime.UnlockOSThread()`. Later threads inherit the filter.
6. Read-back of `Seccomp: 2` and `NoNewPrivs: 1` in every
   `/proc/self/task/*/status`; any failure writes V7, exits 2, nothing on
   stdout.
7. Only then is stdin read.

### 14.9 Code placement

`internal/confine`: `confine.go`, `confine_linux.go`,
`confine_linux_amd64.go` (BPF generator; only importer of
`golang.org/x/sys/unix`), `confine_linux_other.go` (refusal),
`confine_other.go` (unavailable line). `x/sys` v0.41.0 is already in the
closure; S10 moves it from indirect to direct in `go.mod` and adds no
go.sum line. `GO-2026-5024` affects Windows only.

### 14.10 Proofs

(a) BPF golden per architecture, written spec-first; its header names the Go
version and the kernel version, so a toolchain bump forces a review row.
(b) Kernel-run table: one helper child per denied call, expecting death by
SIGSYS, except `clone3` (ENOSYS and survival); includes the `tgkill` cases.
(c) Positive controls: 200 goroutines with `LockOSThread`, read-only file
reads, stdout writes, timers, repeated GC, **and rare runtime paths (leftover
R3-4): GC under `debug.SetMemoryLimit` pressure, scavenger `madvise`,
signal preemption (`tgkill`), `GOMAXPROCS` 1 and 64, and a soak of at
least 5 minutes with `GOGC=1`**. (d) Failing twins: skipped install; install
without TSYNC. (e) Black box on the real binary: all threads `Seccomp: 2`,
zero socket fds, no children, no unexpected descriptors above 2. (f) Hard
start under an outer filter returning EPERM for `seccomp` and `prctl`.
(g) SKIPPED, never PASS, where the environment cannot run the helpers; 0
skipped for X7 on linux/amd64 at scoring. (h) Platform gate table test.

A kill is seen by the client as end of input; the kernel audit log
(`type=SECCOMP`) or `dmesg` names the syscall. The docs state this.

### 14.11 S10 implementation record (slice S10, base `main` at `2385bc74`)

This subsection records what S10 built and measured. Where it differs from
the design above, this subsection is the newer text.

**Allowlist spike.** A throw-away ptrace recorder (kept outside the
repository) ran the real `cdx mcp` child through four sweeps: the handshake
family, the stateless family, malformed input and an oversized message. It
saw 31 distinct system calls and no `openat2`. Three more calls were seen in the spike: `sched_getaffinity` (204),
`readlinkat` (267) and `prlimit64` (302). `readlinkat` and `prlimit64` are
not in the allowlist. `sched_getaffinity` IS in the allowlist: during the
implementation a confined helper died under CPU load, the kernel log named
system call 204, and the dying thread showed `Seccomp: 3` (the kernel's
internal "dead" mode). So the runtime can call it after the install, and
the first guess that it happens only at start-up was wrong. It only reads
the CPU affinity mask. The Go runtime on this box opens
`/sys/fs/cgroup/.../cpu.max` read-only and keeps that descriptor; it is
read-only, so the inherited-descriptor check accepts it.

| Call (amd64 number) | Observed | Margin (reason) | Review row |
|---|---|---|---|
| read (0), close (3), fstat (5), rt_sigaction (13), rt_sigprocmask (14), pread64 (17), sched_yield (24), nanosleep (35), getpid (39), sigaltstack (131), gettid (186), futex (202), exit_group (231), epoll_ctl (233), newfstatat (262), epoll_pwait (281) | yes | | |
| write (1) | yes: fds 1, 2 and the runtime's eventfd | not restricted by fd: the eventfd number is not fixed | |
| mmap (9) | yes | | |
| rt_sigreturn (15) | yes: return from the preemption handler | | |
| madvise (28) | yes: scavenger | | |
| clone (56) | yes: flags 0xd0f00 | flags checked (mask form, below) | |
| fcntl (72) | yes: F_GETFD, F_GETFL, F_SETFL | F_SETFD, F_DUPFD_CLOEXEC | |
| prctl (157) | yes: PR_SET_VMA anon name | | |
| arch_prctl (158) | yes: ARCH_SET_FS | | |
| tgkill (234) | yes: own pid, SIGURG | own pid only | |
| openat (257) | yes: flags 0, 0x80000, 0xa0800 | read-only flags only (commit 3) | |
| eventfd2 (290), epoll_create1 (291) | yes | | |
| sched_getaffinity (204) | yes | seen after the install under CPU load (kernel log, syscall 204) | |
| mprotect (10), munmap (11) | no | runtime changes protections and unmaps stacks and arenas | |
| exit (60) | no | a locked thread ends | |
| getdents64 (217) | no | the all-threads read-back of /proc/self/task after install | |
| restart_syscall (219) | no | the kernel re-enters an interrupted sleep | |
| clock_gettime (228), clock_nanosleep (230) | no | runtime clock without vDSO; timers | |
| getrandom (318) | no | crypto/rand | |

**Clone rule: correction.** Go 1.27.5 creates threads with clone flags
**0xd0f00**, not the 0x50f00 written in section 14.3 step 4: the difference is
CLONE_SETTLS (0x80000). An exact match on 0x50f00 would kill every thread
creation. The filter uses the mask form that section 14.3 allows as the
fallback: the high 32 bits must be zero, every bit of
CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_THREAD (0x10f00) must be
set, and no bit outside 0xd0f00 may be set. The exit-signal byte, CLONE_VFORK,
CLONE_PARENT, CLONE_PTRACE, CLONE_PIDFD, CLONE_UNTRACED and all CLONE_NEW*
bits are outside 0xd0f00, so a process-creating clone is killed. The test that
ties the constant to `runtime.cloneFlags` is not written: that constant is
not exported, and the kernel-run positive controls create threads under the
filter instead.

**tgkill.** The thread-group id must equal the process id, and its high 32
bits must be zero.

**Memory measurement.** The real confined binary ran the four sweeps above,
sampled every few milliseconds through `/proc/<pid>/status`:

| Sweep | Peak RSS (VmHWM) | Peak address space (VmPeak) |
|---|---|---|
| handshake family (524 lines) | 19716 KiB | 1273432 KiB |
| stateless family (523 lines) | 19444 KiB | 1338784 KiB |
| malformed input | 13544 KiB | 1270936 KiB |
| oversized message | 13656 KiB | 1270936 KiB |

The hard ceiling RLIMIT_AS is 2 GiB (2147483648 bytes, read back from
`/proc/<pid>/limits`), and the soft limit is 256 MiB. Peak RSS stays far
below the soft limit. VmPeak is about 1.3 GiB, mostly address space the Go
runtime reserves, which leaves about 0.7 GiB of headroom under 2 GiB. The
values of section 11.2 are kept.

**Soak.** See the S10 request for the result of the soak of at least 5
minutes with GOGC=1.

## 15. Planned commit split of every slice

| Slice | Commits |
|---|---|
| S0 | 1: 11 dependency-policy rows (landed, `a54f22da`) |
| S1 | 2: (1) ADR 0010 and SPEC deviation record, plus docs index rows; (2) this design note |
| S2 | 3: (1) helpers (identifier screen, caps, sanitization); (2) guards G1 and G2 (including the R3-1 passes) with twins; (3) the three pure tools. The five-target matrix is a Go test; no `ci.sh` or `.github/` change (R3-10) |
| S3 | 2: (1) `mcpfs` with the X4 negative set and the post-read pin check (R3-5); (2) `cdx_validate_scenario` |
| S4 | 2: (1) report reader with caps; (2) projection and `cdx_inspect_step` |
| S4b | 1, only under its written condition |
| S5a | 3: (1) `go.mod`, `go.sum`, minimal `internal/mcpserver`, single-importer gate, count test, the pinned G1 exceptions; (2) spike tests, design-note update (including the pinned oversize error text), `upstream-watch.md`; (3) per-handler input caps (independent security review LOW-4 of the review of PR 346). Two small guard and screen follow-ups of the review of PR 353 (LOW-A, LOW-B) follow in commits 4 and 5 of the full PR |
| S5b | 3: (1) capabilities, registration, annotations, default policy, middleware, result cap; (2) deadline, lock, inbound cap via `MaxLineLength`, recover, logger, `MCPGODEBUG` refusal, stderr vocabulary; (3) in-process transcripts, guard G3 |
| S5c | 5 (was 2; the review of S5b added three): (1) comment fix (#358 INFO); (2) the method gate (LOW-2); (3) the early `MCPGODEBUG` refusal (LOW-1); (4) `mcpcmd.go`, table entry, help golden, guard G4; (5) process-level tests and `docs/mcp.md`. Because of the three-commit batch limit of the landing tool it is two PRs: commits 1 to 3, then all five |
| S10 | 3: (1) platform gate, allowlist spike result, BPF generator and golden (with the R3-3 clone rule, R3-6 `tgkill` pin, R3-7 descriptor check); (2) process, network and escape-hatch filter with install and proofs, including the R3-4 rare-path controls and soak; (3) write-class filter |
| S6 | 2: (1) policy loader; (2) `--policy` wiring, `schemas/policy.v1.json`, tests |
| S7 | 3: (1) injection corpus; (2) read-only, caps, deadline, pile-up; (3) canaries, fd, secrets, stdout/stderr |
| S8 | 2: (1) `ci.sh` `mcp-check` step and selftest; (2) `tooling/quickstart-run.sh` text fix |
| S9 | 2: (1) `docs/mcp.md` and index; (2) reference test |
| S11 | none (scoring) |

## 16. SPEC deviation record

See ADR 0010 section 2 (D-1 to D-5), which records the owner's Q1 and Q3
answers, the tool list and the changed inspect input.

## 17. Independent security review revision 3 leftovers

Source: the independent security reviewer's review of M4 plan revision 3 (2026-12-14). Each item is
resolved **in this design** where it is a design decision; items whose code
lands later name the slice.

| ID | Severity | Leftover | Resolution | Where |
|---|---|---|---|---|
| R3-1 | MEDIUM | G1/G2 blind spots: cgo ban vacuous with cgo off; files with unsatisfied build tags never scanned | Resolved: CGO_ENABLED=1 list-only pass, pinned IgnoredGoFiles list, syntactic import scan of ignored files, twins for a cgo file and a tagged file | section 13, G1 extra passes; code in S2 |
| R3-2 | LOW | Oversize error is unexported; malformed input has no vocabulary row or exit code | Resolved: `StdioTransport{MaxLineLength: 65536}`; wrapper and `IOTransport` branch deleted; text match pinned at v1.9.1 by the S5a spike with edge tests; new row V12, exit 4 | sections 10 and 11.1 |
| R3-3 | LOW | `clone` rule looser than Go's thread flags | Resolved: exact flags 0x50f00, test tying the constant to `runtime.cloneFlags`; mask fallback stated | section 14.3 step 4; code in S10 |
| R3-4 | LOW | Allowlist brittleness on rare runtime syscalls | Resolved: rare-path positive controls and a ≥ 5 minute soak with GOGC=1; Go and kernel versions in the golden header; docs describe how a kill is seen | section 14.10 (a), (c); code in S10 |
| R3-5 | LOW | Window between the pin check and `safeio`'s open | Resolved: `os.SameFile` compared again after the read; mismatch refuses the result; no `safeio` change | section 8 item 1; code in S3 |
| R3-6 | LOW | `tgkill` allowed with no argument condition | Resolved: own-pid pin in the BPF; `tkill` and arbitrary `kill` out; helper-child proofs | sections 14.4 and 14.5; code in S10 |
| R3-7 | LOW | Inherited writable descriptors above 2 | Resolved: refuse to start (V7, exit 2) on unexpected descriptors above 2 before install; proof (e) lists them | section 14.6; code in S10 |
| R3-8 | LOW | Malformed `MCPGODEBUG` panics every `cdx` subcommand | Resolved: documented as binary-wide, exit 2, stderr only | section 12 |
| R3-9 | INFO | Dial symbols are linked; do not add them to G5 | Resolved: G5 list unchanged; test comment states dialing code is linked and only the kernel filter proves no network | section 13, G5 |
| R3-10 | INFO | S2 row should state the matrix is a Go test | Resolved: stated in the guard design and the S2 commit row | sections 13 and 15 |
| R3-11 | INFO | Stale "tables per GOARCH" wording | Resolved: one table, amd64 | section 14.3 |

The independent security reviewer's three written confirmations are also recorded: no transport
wrapper is needed (section 11.1); the discard logger is sufficient (section
11.6); `clone3` → `ENOSYS` is sound (section 14.2).

## 18. Decisions made while writing this note

| # | Question | Decision |
|---|---|---|
| N1 | ADR number: 0005 is reserved for "read-only MCP" | 0010, the next free number, as the plan names it; 0005 stays reserved |
| N2 | Docs index | `docs/README.md` says it lists every file under `docs/`, so this PR adds index rows for the ADR and this note |
| N3 | Report byte cap: 8 MiB or ten times the largest measured report | 8 MiB, with the reason in section 11.3 |
| N4 | Text of V12 | "protocol error; session ended", exit 4 |
| N5 | Inherited descriptors (R3-7) | refuse to start rather than silently close them, consistent with hard-start failures |
| N6 | Truncation order | fixed order in section 3.1; `cdx_get_schema` returns `CDX-E-MCP-TOO-LARGE` instead of truncating |
| M4S5b-D1 | Input pattern of `cdx_explain_error` (open since decision M4S2-D1; the independent security reviewer's condition on the PR 346 review) | Widen the advertised schema to `^[A-Za-z0-9_.-]{3,80}$`; the handler stays the authority (NormalizeCode is the stricter second layer). All five tool input patterns are exported constants of `internal/mcptools` and the schema is built from them; an agreement test with a failing twin lives in `internal/mcpserver` |
| M4S5b-R | Summary rows R13 and R16 (deferred from S4) | `stepCounts` and `partyCount` on the summary, file-derived, listed in `untrusted`; no name or odd status is echoed |

## 19. Open points handed on

### 19.1 S5a spike results (SDK v1.9.1, measured; pinned by `internal/mcpserver/spike_test.go`)

| Question | Result | What S5b must do |
|---|---|---|
| Q-M4-2 validation failure | The generic `mcp.AddTool` infers `additionalProperties: false` and lists non-omitempty fields as required. A schema violation is **not** a JSON-RPC error: it is a normal result with `isError: true` and one text block starting `validating "arguments":`. An unknown tool is a JSON-RPC error, code -32602, message `unknown tool "<name>"`. **The SDK's message quotes the caller's value** (`x has type "string", want "integer"`, and the names of extra properties). | Never forward the SDK's text. Register tools so that the handler, not the SDK, validates (permissive input type, or a middleware that replaces any `isError` text) and return the fixed `CDX-E-MCP-INPUT` message; golden transcripts for each violation kind. The unknown-tool error text contains the name the caller sent: replace it with a fixed message too. |
| Q-M4-3 protocol families | Handshake family: initialize answers 2025-11-25 for any requested version, including 2026-07-28 and future ones; a request before initialize is -32600. Stateless family: `server/discover` without the per-request `_meta` is -32601; with it, the result lists `["2026-07-28","2025-11-25","2025-06-18","2025-03-26","2024-11-05"]` and the capabilities; an unsupported version in `_meta` is -32022 with `{supported, requested}`; tools/list with `_meta` works with no handshake, ping is -32601 there. A JSON array (batch) sent after the handshake, once the negotiated version 2025-11-25 is recorded, is refused by SDK v1.9.1 with "JSON-RPC batching is not supported in 2025-06-18 and later (request version: 2025-11-25)", and the session ends (exit 4). The S5a spike first recorded it as accepted and answered as an array, but that was a read race: it happened only when the batch was read before the negotiated version was recorded (corrected by the S5a hotfix). | Serve both families (plan default Q5), no `SupportedProtocolVersions` restriction; transcripts for both; list the version array in the golden; document batch as unsupported (refused after the handshake on 2025-06-18 and later; S5a hotfix). |
| Q-M4-4 capabilities and stdout | A nil `Capabilities` advertises `{"logging":{}}`; an empty value does not; a tool adds `{"tools":{"listChanged":true}}`; an explicit `Tools{ListChanged:false}` is serialized as `{"tools":{}}`. Every stdout line of every session, including failing ones, is a JSON object; stderr is empty on a clean end; a non-JSON line ends the session with an `encoding/json` error and no stdout; trailing text after a message ends it with "invalid trailing data at the end of stream". An unknown method keeps the session. After end of input the SDK takes about one second to finish (the child exits 0). | Set `Capabilities{Tools: &ToolCapabilities{}}` explicitly (golden `{"tools":{}}`); map every `Run` error that is not the oversize error to V12; allow about one second for the end-of-input teardown in process-level tests. |
| Q-M4-4a inbound size | `StdioTransport.MaxLineLength` works as documented; see section 11.1. No wrapper transport needed. | Keep `MaxLineLength: 65536`; V6 by the pinned text. |
| tools/list with no tool | Answers an empty list (not method-not-found) even when the `tools` capability is not advertised. | The `tools/list` golden is exactly the five tools. |

### 19.2 Still open

- Memory limits (debug.SetMemoryLimit and the rlimit ceiling): they belong in
  `internal/confine` (section 11.2), which does not exist yet. S5b does not ship
  them; they move to the slice that creates `internal/confine` (S10); S5c did not create it,
  with the measurement.
- S10: allowlist derivation spike; whether `os.Root` needs `openat2`;
  whether `write` can be limited to fds 1 and 2; runtime-owned descriptors
  above 2.
- S4b: only under its written condition.

## 20. The S5b adapter (tools, policy, schemas, run loop) and the S5c command

Written in slice S5b. The code is `internal/mcpserver`: `tools.go` (registration,
argument decoding, results, policy middleware), `policy.go` (the default
policy constant), `toolschemas.go` (the advertised schemas), and, from
commit 4 of S5b, the run loop. This section records what the code does
and the decisions behind it; the tests named here fail if the code drifts.

### 20.1 Tools

- The five tools are registered with the SDK's **low-level**
  `Server.AddTool`, not the generic `mcp.AddTool`. The generic function
  validates the arguments itself and its error text quotes the caller's value
  (section 19.1, Q-M4-2), and inferring schemas would need a direct import of
  the SDK's JSON Schema module, which the intake does not allow. With
  `Server.AddTool` the SDK hands the handler the raw argument bytes and does
  no validation, so the handler decodes them (`decodeArgs`) and answers every
  failure with the fixed `CDX-E-MCP-INPUT` text.
- `decodeArgs` refuses: arguments that are not an object, a key outside the
  tool's argument names (**exact match**: `encoding/json` alone would accept
  `"CODE"` for `"code"`), and a value of the wrong type. Absent or `null`
  arguments are an empty object, which the handler's own checks then refuse.
- A tool error is a result with `isError: true` and **one text block** holding
  the fixed `{code, category, message}`; it has **no** `structuredContent`,
  because the advertised output schema describes successful results only.
  A successful result carries the same JSON as `structuredContent` and as one
  text block, at most 65,536 bytes (`mcptools.Fit` or `EncodeNoTruncate`).
- Capabilities are exactly `{"tools":{}}` (`Tools{ListChanged:false}`).
  Annotations: `readOnlyHint` true, `idempotentHint` true, `openWorldHint`
  false, `title` set. They are hints, not guarantees.
- The advertisement is pinned by `testdata/tools-contract.json` (the whole
  tools/list answer, a guard-allowlist file).

### 20.2 Policy middleware

`DefaultPolicy()` is the Go constant of section 7 (a test pins its JSON). The
receiving middleware does three things: a `tools/call` for a name that the
policy does not allow is the **fixed** JSON-RPC error `unknown tool` (code
-32602) before the SDK sees the name, because the SDK's own text repeats the
name the caller sent; any other SDK error on a `tools/call` becomes the fixed
`tool call failed`; `tools/list` is filtered to the allowed tools. The policy
type lives in `internal/mcpserver` for now; slice S6 moves it to
`internal/mcppolicy` with the loader.

### 20.3 Schemas and the agreement test (decision M4S5b-D1)

The schemas are hand-built maps made from the pattern and cap constants of
`internal/mcptools`. **The handler is the authority; the schema advertises
it.** `TestOutputSchemasMatchResultTypes` compares each output schema with the
Go result struct by reflection. `TestInputSchemasAgreeWithHandlers` runs a
corpus through the schema and the handler and requires: the handler accepts
=> the schema accepts; the schema accepts and the handler refuses => a named
second layer (`errcatalog.NormalizeCode`, the reserved project names,
`mcpfs.CheckPath`, a party without a step id). One deliberate asymmetry: an
empty string for an optional argument means "absent" to the handler but is
refused by the schema pattern (the schema is stricter, which is safe). Twins:
the old upper-case-only explain pattern and an unconstrained name schema.
`cdx_inspect_step` has three result shapes and one advertised schema, the
union of the three with only the common properties required.

### 20.4 The run loop (commit 4 of S5b)

- `Run(ctx, Host{Workspace, Notice}) int`. Guard G2 forbids writing to stderr
  from this package, so the host (the command, slice S5c) prints each
  `Notice` line and `Run` returns the exit code. Every line is one of the
  twelve of `Vocabulary()`; `testdata/stderr-vocabulary.txt` lists them and
  `TestVocabularyFile` compares the two. The process tests check that every
  stderr line of a child is in the file.
- Order: MCPGODEBUG set at all => V4, exit 4, nothing on stdout (the failing
  twin runs the same assertion with the refusal off and requires it to
  fail); otherwise one session. The end of the session: nil or a cancelled
  host context => 0; the SDK's oversize text (`sdkOversizeText`, pinned
  against the spike constant) => V6, 4; any other error => V12, 4; a panic
  on this goroutine => V11, 10.
- Measured (SDK v1.9.1, process tests): an oversize line that is valid JSON
  up to the cap is V6; an oversize line of non-JSON bytes, and any line that
  is not JSON, fail in the SDK's decoder first and are V12. Both exit 4 and
  write nothing to stdout for that line.
- The gate (`gate.go`) is a capacity-one channel: BUSY when taken, a goroutine
  per call, TIMEOUT at 10 s with the slot held until the goroutine ends, a
  recover inside the goroutine that writes V10 and answers INTERNAL. The
  panic value is never used. Tests: timeout then ten BUSY with one handler
  started; nine BUSY while one runs; recovered panic with a secret-looking
  value that must not appear anywhere.
- Guard G2 additions (all [GUARD-ALLOWLIST]): `context.WithTimeout`,
  `(context.Context).Done`/`Err`, `log/slog.New`, `var slog.DiscardHandler`
  and `os.LookupEnv`, the last only as the literal direct call
  `os.LookupEnv("MCPGODEBUG")` in `internal/mcpserver` (`lookupEnvReason`,
  eight failing twins). `internal/exitcode` joins the closure.

### 20.5 Decisions

| # | Question | Decision |
|---|---|---|
| M4S5b-D2 | Low-level or generic AddTool | Low-level, for fixed error text (20.1) |
| M4S5b-D3 | Where the default policy lives | `internal/mcpserver/policy.go` until S6 creates `internal/mcppolicy` |
| M4S5b-D4 | Error results and `structuredContent` | none on errors (20.1) |
| M4S5b-D5 | Memory ceiling hook | not in S5b: it belongs in `internal/confine` (11.2), which does not exist yet |
| M4S5b-D7 | Where is the exit-code mapping | `Run` returns the code; the command only prints notices and exits with it |
| M4S5b-D8 | resources/list and prompts/list answer empty lists | pinned as a finding in S5b; **resolved in S5c** by the method gate (20.7.1) |
| M4S5b-D9 | Overlapping calls | BUSY by design; the transcript helper sends sequentially and a separate test pins BUSY |
| M4S5b-D6 | Guard G5 (probe-binary symbols) | the plan places it in no slice; not added in S5b. **Placed in slice S7** by the owner (slice S5c) |

### 20.6 Guard G3, the transcripts and the recorded findings (commit 5 of S5b)

**Guard G3** (`guard_g3_test.go`, `testdata/sdk-symbols.txt`; independent security review S5a
LOW-2). The non-test files of `internal/mcpserver` may use exactly the SDK
symbols of the file (52 lines: functions, methods, types, struct fields,
constants), as resolved by the type checker, so a renamed or dot import does
not hide one. Four rules: only the SDK packages `mcp` and `jsonrpc` may be
imported; every used symbol is listed; no symbol matches the hard-deny list
(command, HTTP, SSE, streamable, OAuth, client, in-memory, IO and logging
transports, and the features the server does not offer: resources, prompts,
sampling, roots, elicitation, logging), even if it is listed; no type with a
`Connect(ctx) (Connection, error)` method is declared in the package or used
from the SDK except `mcp.StdioTransport`, and no SDK function returns one.
Fourteen failing twins plant each forbidden use. The test seam
`settings.transport` has the type `mcp.Transport`; production `Run` always
fills it with `stdioTransport()`, and rule 4 stops a production file from
constructing any other transport.

**Transcripts** (`transcripts_test.go`). Complete sessions of the real `Run`
in a child process, for the handshake family and the stateless family of
protocol 2026-07-28: capabilities exactly `{"tools":{}}`, the five tools in
order, the `supportedVersions` array (golden), a successful call (text and
`structuredContent` equal), fixed invalid-argument text, the fixed
`unknown tool` error (neither echoes the caller's input), initialize
answering 2025-11-25 for 2026-07-28 and future versions. The session helper
sends each call only after the previous answer arrived, as a real client
does. `TestTranscriptOverlappingCallsAreBusy` pins on the wire that a
second call during a running one is answered `CDX-E-MCP-BUSY` while the
first still completes.

**Recorded findings** (SDK v1.9.1, pinned by tests so an SDK change shows):

1. *Pipelined calls.* The SDK runs requests concurrently and answers them out
   of order; with the one-call gate, a client that sends a second `tools/call`
   before the first is answered gets BUSY. By design (section 11.4).
2. *Batches.* A JSON-RPC batch sent after the handshake is not answered: the
   SDK ends the session with an error, which is V12, exit 4. The S5a spike
   saw it answered only because it fed all lines at once and the batch was
   read before the handshake had finished (a race). Batches are not a
   supported feature.
3. *Features not offered.* The SDK answers `resources/list` and
   `prompts/list` with an empty list although only tools are advertised
   (`logging/setLevel` and `completion/complete` are refused), answers
   `prompts/get` with an error that quotes the caller's prompt name and
   `resources/read` with an error whose data repeats the caller's URI.
   The S5b middleware handled only `tools/call` and `tools/list`.
   **Resolved in S5c commit 2** by the method gate (section 20.7.1), which
   refuses every method outside an exact allow-list with one fixed error.
   The transcripts of S5b that pinned the empty lists were replaced by the
   gate's transcripts in `methods_test.go`.
4. An oversize line that is valid JSON up to the cap is V6; non-JSON lines of
   any length fail in the SDK's decoder first and are V12 (section 20.4).

### 20.7 Slice S5c: the method gate, the early refusal and the command

Written in slice S5c (the independent security reviewer's review of S5b, LOW-1 and LOW-2, and the INFO
of the review of PR 358). The slice has five commits: (1) a comment fix, (2)
the method gate, (3) the early `MCPGODEBUG` refusal, (4) `cdx mcp` with guard
G4, (5) the process-level tests and `docs/mcp.md`. Each of 20.7.1 to 20.7.4
below belongs to the commit named in its heading.

#### 20.7.1 The method gate (commit 2; independent security review S5b LOW-2)

`internal/mcpserver/methods.go` adds a receiving middleware that refuses, with
one fixed error, every JSON-RPC method that is not in an exact allow-list:

| Allowed | Why |
|---|---|
| `initialize`, `notifications/initialized` | the handshake of the 2025-11-25 family and older |
| `notifications/cancelled` | the specification's standard cancellation notification, sent by clients on a timeout (owner decision D2); it only ends the named in-flight request and is ignored for an unknown id |
| `ping` | liveness |
| `server/discover` | the handshake-free request of the 2026-07-28 family (19.1); without it that family could not start a session. It answers capabilities and versions only |
| `tools/list`, `tools/call` | the five tools (further gated by the policy middleware) |

The owner's first list for this slice did not name `server/discover`; it
is added (owner decision D1) because the plan requires both protocol families
(owner answer Q5, plan section 7.1) and the stateless family has no other way
to begin. `notifications/cancelled` is allowed by owner decision D2.
Everything else is refused: `completion/complete`, `logging/setLevel`,
`prompts/*`, `resources/*`, `subscriptions/listen` and the notifications
`notifications/progress` and `notifications/roots/list_changed`.

**A refused notification is dropped silently** (owner decision D2). A
notification has no id and is never answered; the gate returns an error for
it, the SDK's connection layer discards that error, and nothing is written to
standard output. `TestTranscriptRefusedNotificationsAreSilent` pins it on the
wire: after each refused notification (with params, without, and with params of
the wrong type), after an allowed `notifications/cancelled` for an unknown
request id, and after a notification of an unknown method, the next line on
standard output is the answer to the following ping, with that ping's id, and
there is no other line.

The error is JSON-RPC `-32600` "method not supported". It is **not**
`-32601` ("method not found"), although that is the natural code: the SDK's
connection layer rewrites any error with code `-32601` into "method not found:
\"<method>\"", which puts the caller's method name back into the answer. The
first version of the gate used `-32601` and the transcript test caught it.

How the gate is checked (all in `methods_test.go`):

- `TestMethodGateUnit` runs the middleware directly over every allowed
  method, every method name constant of the SDK that is not allowed (the
  names are read out of the pinned SDK source in the module cache), and nine
  names that are not methods; `TestMethodGateTwins` runs four wrong gates
  (allow everything, a deny-list of only prompts and resources, an error that
  repeats the method, a gate that refuses `initialize`) through the same check
  and requires each to be caught;
- `TestMethodGateCoversEverySDKMethod` fails when the SDK has a method the
  test and the gate do not know, so an SDK upgrade cannot silently add a
  feature;
- `TestTranscriptRefusedMethods` plays whole sessions of the real server in
  both families: ten refused requests and two refused notifications carrying
  a marker in the field the SDK would quote, each answer the exact fixed error
  object without the marker, and the session still lists and calls tools
  afterwards; `TestRefusedAnswerTwins` feeds the checker the four answers the
  S5b server used to give and requires it to flag each.

The middleware is registered first in `newToolServer` (the SDK applies the
first listed as the outermost), so a refused method reaches neither the policy
middleware nor an SDK handler. G3 gained one symbol, `const
jsonrpc.CodeInvalidRequest`. G2's `calls.txt` did not change.

#### 20.7.1a What the gate cannot reach (recorded findings F1 to F4)

The SDK answers four classes of input **before** it runs any middleware, and
those answers quote the caller. They are pinned by
`TestTranscriptRecordedFindingsBeforeTheGate` as they are, so that an SDK
change that fixes one fails the test and this list is updated:

| # | Input | Answer | Quotes |
|---|---|---|---|
| F1 | any request before the handshake | `-32600` "method \"<m>\" is invalid during session initialization" | the method name |
| F2 | a method the SDK does not know | `-32601` "method not found: \"<m>\"" | the method name |
| F3 | params that are not valid JSON for the method (for example a string) | `-32602` "handling '<m>': invalid params: unmarshaling \"<params>\" ..." | the params text |
| F4 | a protocol version the server does not serve | `-32022` "unsupported protocol version", data `requested` | the version string (the specification asks for it) |

The text that comes back is the caller's own text, sent to the same caller, at
most one line of 65,535 bytes, and no tool output, file content or path is
involved. It is a LOW: nothing secret can be in it. It cannot be fixed inside
this package, because the only places that could rewrite it are the SDK's
connection layer and a transport of our own, and guard G3 forbids both. If the
owner wants it closed, the options are an upstream change or a decision to
allow a thin wrapper transport with its own guard rows.

#### 20.7.2 The early `MCPGODEBUG` refusal (commit 3; independent security review S5b LOW-1)

The independent security reviewer's finding: a malformed `MCPGODEBUG` ("1", "x") makes the SDK's
`internal/mcpgodebug` init panic, so the process exits 2 with a stack trace
(module-cache paths) outside the stderr vocabulary. It failed closed, but it
was not clean. The plan (4.8) said package initialization runs before `main`
and therefore nothing of ours could run first. That is true of `main` and of
packages that sort after the SDK's, but it is **not** true of every package:
the Go specification (since Go 1.21) initializes packages by sorting all
import paths and repeatedly taking the first package whose imports are done.
The SDK's package imports `fmt`, `os` and `strings`; a package of ours that
imports only `os` and sorts before `strings` is ready, and picked, while
`strings` is still waiting, so it initializes first. A scratch binary showed
exactly that before any code was written (our line printed, then the SDK's
panic).

`internal/earlyenv` (imports only `os`) therefore checks, in its `init`: first
argument exactly `mcp` and `MCPGODEBUG` set at all (the same trigger as the
refusal in `internal/mcpserver`, so the value is never parsed and cannot
drift from the SDK's format rules) -> V4 on stderr, nothing on stdout, exit 4.
It is blank-imported by `cmd/cdx/mcpcmd.go`. The in-process refusal in `Run`
stays as defence in depth and for in-process tests. `cdx help mcp` and the
other subcommands are untouched (owner decision: only `cdx mcp`).

Why this is not luck, and what pins it (`internal/earlyenv/earlyenv_test.go`):

| Test | What it fixes |
|---|---|
| `TestShouldRefuse` | the decision table of the pure function (13 cases: first argument exact, set at all, empty value, other commands, other variables) |
| `TestImportsOnlyOS` | the package imports exactly `os`, so it is ready as early as possible; a twin predicate rejects four wrong import sets |
| `TestSDKInitWaitsForALaterPackage` | the SDK's init package imports a path that sorts after ours and is not one of our dependencies (`strings`); twins: imports that all sort before ours, and one that sorts after but is our dependency (`os`). An SDK upgrade that changes those imports fails here |
| `TestInitRunsBeforeTheSDK` | a real binary linking `internal/mcpserver`: nine values (malformed, well formed, empty) give the fixed line, exit 4, empty stdout and no "MAIN reached"; the unset case reaches main; **the twin**: the same malformed values for another command still panic exactly as before (exit 2, "panic: MCPGODEBUG: invalid format"), which shows the refusal is what changed the outcome |
| `TestLineAndExitMatchTheVocabulary` | the line and exit code (duplicated, because this package may not import anything else) equal vocabulary row V4 and `exitcode.InvalidInput` |

The package is outside the guarded set (`./internal/mcp...`) because it must
write to stderr and exit, which G2 forbids there; guard G4 (20.7.4) allows
`mcpcmd.go` exactly this one blank import. Other subcommands keep the
documented panic on a malformed value; extending the refusal to them is a
one-line decision for the owner (open question).

#### 20.7.3 The command (commit 4)

`cmd/cdx/mcpcmd.go` implements `cdx mcp --workspace DIR` and `cdx mcp --help`;
the dispatch table has the entry `mcp` and the top-level help, `README.md` and
`docs/cookbook.md` list it. The file comment explains every rule; in short:

- *Flags.* `--workspace` is mandatory; `--policy FILE` is optional (S6); an
  operand, a repeated `--workspace`, an unknown flag and a flag without a value
  are all the one line V2. The grammar is the shared `parseFlags` of the other
  commands; its error TEXT is not used, because it quotes the offending token.
- *Workspace.* `mcpfs.Open(dir, mcpfs.SafeReader)` applies the lexical rules
  and pins the directory: missing, relative or root is V1 (exit 4); not an
  existing directory is V5 (exit 2). No path reaches standard error.
- *Serving.* `mcpserver.Run(context.Background(), Host{...})`; the host's
  `Notice` writes each vocabulary line with a newline to the command's stderr
  writer and nothing else is ever written there. The exit code is Run's.
- *Standard output* is the SDK's JSON-RPC stream; the command's own `stdout`
  parameter is used only for the help text.
- *No signal handler.* SIGINT and SIGTERM end the process as for any program;
  the server keeps no state.
- *Vocabulary.* The lines V1, V2, V5 and V11 are exported constants of
  `internal/mcpserver` (`LineV1`, `LineV2`, `LineV5`, `LineV11`), so the command never
  repeats the text as a literal of its own and `stderr-vocabulary.txt` stays the
  single pinned source (the file is unchanged).
- *Help.* The golden is `cmd/cdx/testdata/mcp-help.stdout.txt` (placeholder
  `@SCOPE@` like the others); `--help`, `-h` and `cdx help mcp` print it.
- *The blank import of `internal/earlyenv`* (section 20.7.2) is in this file.

In-process tests (`cmd/cdx/mcpcmd_test.go`): the three help spellings against
the golden and the line in the top-level help; fifteen refusals, each checked
for the exact vocabulary line, exit code, empty stdout and the absence of a
marker planted in every argument that carries caller text; the exported lines
equal the committed vocabulary rows.

#### 20.7.4 Guard G4 (commit 4)

`internal/mcpserver/guard_g4_test.go` type-checks the whole non-test package
main of `cmd/cdx` (export data from `go list -export`, the standard library
only, as G2) and records everything `mcpcmd.go` uses that is declared elsewhere
(functions, methods, variables, constants, types, the helpers of other files
of package main, and its imports). The record must equal
`internal/mcpserver/testdata/calls-cmd.txt` (a guard-allowlist file, 38 lines
at S5c). The file may import only `context`, `errors`, `flag`, `fmt`, `io`, `strings` and
the repository packages `claims`, `confine`, `earlyenv` (blank only), `exitcode`,
`mcpfs`, `mcppolicy` and `mcpserver`; `os`, `os/exec`, `net`, `net/http`, `syscall`,
`unsafe`, `plugin`, `io/ioutil`, `internal/lifecycle`, `internal/backend`,
`internal/runner` and `internal/ledger` are named bans. Names refused even from an
allowed package: `fmt.Print`, `Printf`, `Println` and `fmt.Scan*`, the global functions
and variables of `flag`, and the builtins `print` and `println`. No other file of
`cmd/cdx` may name `mcpfs.Open` or `mcpfs.SafeReader`.

Twins (22 cases, in memory, the repository is never written): a baseline that
must be clean; a call and a function value of `runTestCmd` and a call of
`runMatrixCmd` (an unlisted identifier of package main); `os/exec` plain, dot-imported
and renamed; `os`; `net/http`; `net`; blank imports of `internal/ledger`, `internal/runner`
and `internal/lifecycle` and of `internal/mcpfs` (only `earlyenv` may be blank); `fmt.Println`;
`flag.Parse`; `flag.CommandLine`; `println`; an unlisted function of an allowed
package, plain and dot-imported; `mcpfs.Open` and `mcpfs.SafeReader` planted into
another file of the package.

Decisions: `context` is allowed (for `context.Background`, one line of
`calls-cmd.txt`) although the plan's list had no `context`; `claims` is allowed for
the scope sentence of the help (all other commands print it too). Decision
M4S5c-D5: the record is kept in `calls-cmd.txt` and not as a section of
`calls.txt` (the plan said "calls.txt, cmd section").

#### 20.7.5 Process-level tests and `docs/mcp.md` (commit 5)

`cmd/cdx/mcpprocess_test.go` builds the real `./cmd/cdx` binary once (go build
with the downloads and toolchain switches forbidden) and runs `cdx mcp` as a
child process with an **empty environment** (a nil `Env` would inherit the
parent's, so the helper replaces it by an empty list). It plays:

- a whole session of the handshake family (initialize, initialized, tools/list,
  a good call, a call with a marker in an argument, an unknown tool whose name
  carries the marker, a validate call for a missing file, a refused request,
  a refused notification, an allowed notification, and ping): 8 answers for 8
  requests, **none for the 3 notifications**;
- a whole session of the stateless family (server/discover, tools/list, a good
  call, an unknown tool with the marker, an invalid argument with the marker,
  a refused request and a refused notification): 6 answers;
- nine refusals of the real binary (no flag, relative, root, unknown flag,
  operand, missing directory, a file, `MCPGODEBUG` set to a marker and set to
  empty): exit code, exactly one vocabulary line, empty standard output, no
  marker.

Every session also requires: each standard-output line is one JSON object;
standard error is empty; the exit code is 0; and neither stream contains the
workspace path or its directory name, the marker, an operating-system error text or
`/tmp/`. `procLeaks` is the checker and `TestMcpProcessLeakTwins` proves it can fail
(six broken results, one per rule, and a clean one).

`docs/mcp.md` is the reference for the command (client configuration, the five
tools, the paths and results rules, the answered methods, the fixed refusal,
both streams, the exit codes, the `MCPGODEBUG` refusal, what this build does not
have yet). It is listed in `docs/README.md`. It names no internal path and
documents the SDK echo of finding F1 to F4 in one sentence (20.7.1a).

#### 20.7.6 Decisions of slice S5c

| Id | Decision | Where |
|---|---|---|
| M4S5c-D1 | `server/discover` is allowed: the stateless family needs it | 20.7.1 |
| M4S5c-D2 | `notifications/cancelled` is allowed; a refused notification is never answered, pinned on the wire in both families | 20.7.1, 20.7.5 |
| M4S5c-D3 | the one fixed refusal is `-32600 method not supported`; `-32601` would make the SDK echo the method name. The findings that the SDK answers before the gate (F1 to F4) stay pinned and documented as LOW | 20.7.1, 20.7.1a |
| M4S5c-D4 | early refusal only for `cdx mcp`, built as `internal/earlyenv`; "`MCPGODEBUG` set at all" is the trigger | 20.7.2 |
| M4S5c-D5 | G4 keeps its record in `testdata/calls-cmd.txt`, a guard-allowlist file | 20.7.4 |
| M4S5c-D6 | G5 (probe-binary symbols) goes in slice S7 | section 13 |


## 21. Slice S6: the policy file (implementation record)

Slice S6 adds `cdx mcp --workspace DIR [--policy FILE]`. It is built on
main 2aa1e1ab, which contains slice S10. The decisions below settle the points that the plan and section 7
left open. Each is conservative: a file can only narrow.

| Id | Decision | Why |
|---|---|---|
| M4S6-D1 | The file is one JSON object with the keys `version` (required, the number 1), `tools`, `limits` and `roots`. It is not the shape of the default policy document: `default`, `allow`, `spawn`, `network`, `transport` and `workspace` are unknown keys and are refused, so `"default": "allow"` is refused. | A closed vocabulary; nothing in the file can restate or relax a fixed property. |
| M4S6-D2 | `tools` is a list of shipped tool names to keep. A name that is not shipped, a repeated name and `null` are refused. An empty list removes every tool. | A file cannot name a tool the binary does not ship. |
| M4S6-D3 | `limits` holds any of the six limits. Each value is an integer written without fraction or exponent, at most the default. The minimum is 1, except `maxConcurrent`, whose minimum is 0. | Lower only. `maxConcurrent` is 1 by default, so 0 is its only lower value; it means that no tool call runs, and every call is answered `CDX-E-MCP-BUSY`. |
| M4S6-D4 | `roots` is a list of workspace-relative directories in the path grammar of section 8. A file is readable only when its path equals a root or lies below it. An empty list allows no file. Roots are not checked for existence. | Narrowing only; the grammar already refuses absolute paths, `..` and hidden names. Not checking existence keeps the result independent of the workspace content and leaks nothing. |
| M4S6-D5 | The path of `FILE` must be absolute. | A relative path depends on the working directory of the client. |
| M4S6-D6 | The file is read through the workspace reader of `internal/mcpfs`. `mcppolicy.SplitPath` splits the absolute path into directory and name; the host opens the directory with `mcpfs.Open` and `mcpfs.SafeReader`; `mcppolicy.Load` reads the name through the opened directory. The file is at most 64 KiB, must be a regular file, and may not be a symbolic link, a FIFO or hard-linked. | Guard G2 lets only `internal/mcpfs` call `internal/safeio`, and only the host may choose a directory. The seam is the confined reader of section 8 item 7. |
| M4S6-D7 | The policy file is read after the flags are checked and before the workspace is opened, and so before `confine.Apply`. It is read once. | Section 7 requires the read before confinement. |
| M4S6-D8 | Every refusal of the policy file, including a missing file, a relative path and a directory of the file that cannot be opened, is the one line V3 `cdx mcp: policy file rejected`, exit 4, with nothing on standard output. There is no fallback to the default policy. A repeated `--policy` is a flag error (V2). | One fixed line, no path and no file content. |
| M4S6-D9 | Roots and the two file-size limits are enforced by a wrapper around the workspace reader (`Narrowing.Reader`). `mcpfs.ReadFile` keeps an `mcpfs.ErrPath` that its reader returns, so a path outside the roots gets the tool's fixed path error. The wrapper lowers the cap of a read whose cap is the scenario default, or the report default, to the matching limit. | No change of the tool code; the wrapper can only refuse more. |
| M4S6-D10 | The lowered `maxOutputBytes` is enforced after the tool returns: a result above it is refused with `CDX-E-MCP-TOO-LARGE`. The lowered `maxCallSeconds` sets the deadline of the call gate. The lowered `maxInboundBytes` sets `StdioTransport.MaxLineLength`; a value that is not positive or is above the default is replaced by the default. | Each limit is enforced, never accepted and ignored. |
| M4S6-D11 | The default policy constant stays in `internal/mcpserver/policy.go`; `internal/mcppolicy` holds the loader and repeats the defaults, and a test pins the two together. | Moving the type would be a larger change with no security value. This revises decision M4S5b-D3. |
| M4S6-D12 | `schemas/policy.v1.json` is a new file (additive). A test compares its keys, tool names and limit bounds with the loader, and validates the golden documents with the JSON Schema validator that is already an indirect dependency. Duplicate keys and a second document cannot be expressed by JSON Schema; the loader refuses them. | Schema and loader agree on everything the schema can express. |

The default policy is unchanged when no `--policy` is given.
