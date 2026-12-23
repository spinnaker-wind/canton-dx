# ADR 0010: Read-only MCP server: scope, transport, protocol revisions, hints are not guarantees

- Status: Accepted (design decision for milestone M4). Implementation status: `cdx mcp` with the five tools landed in slice S5c (main 2385bc74); the kernel confinement (S10) is present; the `--policy` file (S6) is present; the security suite and guard G5 (S7) are present.
- Date: 2026-12-14
- Tags: mcp, read-only, security, design, M4

**Who this is for / You will need.** Anyone who wants to know what the
`cdx mcp` server of milestone M4 is allowed to do, what it must never do,
and why, before reading the design note
[docs/design/m4-mcp-readonly.md](../design/m4-mcp-readonly.md) or any code.
"MCP" (Model Context Protocol) is an open protocol through which an AI agent
(the *client*) talks to a small program (the *server*) that offers *tools*.
Nothing in this ADR contacts a ledger or a network. This ADR changes no code,
schema, dependency, workflow or CI file.

Numbered **0010**: ADRs 0001–0006 are reserved and not in this tree (see
[ADR 0007](0007-sandbox-backend.md)); 0007–0009 exist. The reserved 0005 was
set aside for "read-only MCP", but the numbering rule used by every ADR since
is "the next free number", and the M4 plan names this file
`docs/adr/0010-read-only-mcp.md`, so 0010 is used and 0005 stays reserved.

## Context and Problem Statement

The cdx specification v0.3 (**not in this repository**; ADRs 0007 and 0009
rely on it too) plans a read-only MCP server, `cdx mcp`, for milestone M4,
so that an AI agent can ask questions about scenarios and test reports
without being able to run, change or submit anything. Its section 10.1 names
six tools and says: "Transport is stdio only. HTTP is deferred."; "Every tool
has a strict JSON Schema (`additionalProperties: false`)."; "Results are
capped at 64 KiB and have a fixed schema. Free-text ledger content never
passes through."; "**The server never spawns a process.**"; "The docs say
plainly that the MCP never runs anything."

An MCP server is driven by a model, and a model can be steered by text it
reads (prompt injection). So the question is: **what exactly may the M4
server expose, over which transport and protocol revisions, and which
properties are guaranteed by structure and tests rather than by claims?**

Input to this decision: the owner's answers of 2026-12-14 13:44Z (UTC) on
the M4 decision card, the M4 implementation plan revision 3, and the independent security reviewer's
reviews of that plan and of the SDK dependency intake.

## Decision Drivers

- Nothing runs: no process is started, no ledger is contacted, nothing is
  written. Sandbox authentication stays off.
- An agent must not be able to turn file content into an instruction that
  the server follows or repeats.
- The dependency on the official MCP Go SDK is pinned exactly and was
  reviewed by the independent security reviewer before use.
- Claims must be honest: a tool annotation is a hint, and a test detects a
  bug but does not prove its absence.

## Considered Options

1. Ship the six SPEC 10.1 tools as written, including `cdx_doctor` and
   `cdx_list_templates`, and inspect runs by a `runId`.
2. Ship the tools the owner chose, read inspect input from a report file,
   stdio only, with kernel confinement (seccomp) on Linux amd64.
3. Build an in-house JSON-RPC server instead of using the official SDK.

## Decision Outcome

Option 2. The decisions below are the record; the design note turns each of
them into contracts, oracle rows and tests.

### 1. Scope: the tools of v0.1

| Tool | v0.1 status | Reads | Notes |
|---|---|---|---|
| `cdx_explain_error` | shipped | the embedded error catalog | catalog text only |
| `cdx_scaffold_plan` | shipped | embedded templates, rendered in memory | never writes a file |
| `cdx_validate_scenario` | shipped | one scenario file under the workspace | DAR contents are not read |
| `cdx_inspect_step` | shipped, **changed input** | one report file under the workspace | takes a report path, not a `runId` |
| `cdx_get_schema` | shipped, **added** | embedded copies of the two JSON Schemas | static data |
| `cdx_doctor` | **deferred** | would need `cdx doctor` | owner decision Q1 |
| `cdx_list_templates` | **deferred** | would need a DAR parser | owner decision Q1 |
| `cdx_inspect_dry_run` | optional, later slice S4b only under a written condition | a saved `cdx dry-run --format json` file | not in the shipped set (S4b was not built) |
| `cdx_test`, live `cdx_dry_run`, any write tool | **never in M4** | would run or write | earlier approvals for execution and write tools were not granted |

### 2. SPEC deviation record

The SPEC is not in this repository, so each deviation is restated here with
the owner's wording.

| # | SPEC text | v0.1 decision | Owner answer (2026-12-14 13:44Z UTC) |
|---|---|---|---|
| D-1 | Section 10.1 lists six tools, including `cdx_doctor` and `cdx_list_templates` | Five tools: the four kept SPEC tools plus `cdx_get_schema`; doctor and list templates deferred | Q1: "Explain error, scaffold plan, validate scenario, inspect step, get schema; defer doctor and list templates" |
| D-2 | `cdx_inspect_step` takes a run identifier | Takes the path of a report file written by `cdx test --report PATH`; there is no run directory in v0.1 | Q3: "A report file from cdx test --report (exists today)" |
| D-3 | Section 13 names "MCP Go SDK v1.8.0" | The official `github.com/modelcontextprotocol/go-sdk` at **exactly v1.9.1** | Q2: "Yes, official SDK after the independent security reviewer clears it". The independent security reviewer's intake gave a CONDITIONAL verdict for exactly v1.9.1; any other version or closure change needs a new intake |
| D-4 | Section 16 asks for a no-spawn test "under seccomp or strace" | Kernel seccomp confinement (slice S10) is part of v0.1.0, not deferred | Q4: "Yes, include it now" |
| D-5 | Section 19 M4 row says "The 6 tools of 10.1" | Same as D-1 | Q1, as above |

Not deviations, recorded for completeness: serving both protocol families
(section 4) and the optional dry-run viewer (S4b) were not put to the owner;
they are design choices with plan defaults.

### 3. Transport: stdio only

`cdx mcp` speaks newline-delimited JSON-RPC over its standard input and
standard output. There is no HTTP transport, no listener, no OAuth and no
token. Every line the server writes to stdout is a JSON-RPC message; logs go
to stderr as fixed lines only. The server is started by the client with a
mandatory `--workspace DIR` (absolute path) that bounds every file read.

### 4. Protocol revisions served

The server serves both revision families that the pinned SDK supports:

- the **handshake family** (revisions up to **2025-11-25**, which start with
  an `initialize` handshake);
- the **stateless family** (**2026-07-28**, which has no handshake and uses
  `server/discover`).

The golden transcripts pin one transcript per family. The exact wire details
of the stateless family in SDK v1.9.1 are confirmed by the S5a spike and
recorded in the design note.

### 5. Hints are not guarantees

Every tool sets the annotations `readOnlyHint: true`,
`openWorldHint: false`, `idempotentHint: true` and a `title`. The MCP
specification itself calls annotations hints that are "not guaranteed to
provide a faithful description". The read-only, no-spawn and no-network
properties of `cdx mcp` come from structure and are checked by guards, tests
and, on Linux amd64, a kernel seccomp filter. A client must not treat the
annotations as proof.

### 6. What the server never does

- It never starts a process (`dpm`, `java`, a shell, `git`), never opens a
  network connection or listener, and never contacts a ledger.
- It never writes, creates, renames or deletes a file.
- It never lists directories, globs, or searches for files.
- It never returns free text from a file, contract argument values, scenario
  secrets, environment values, or the workspace path.
- It never executes or writes on behalf of an agent.

### 7. Confinement scope (stated plainly)

On Linux amd64 the seccomp filter bounds **process creation, network access,
write-class file operations and kernel escape hatches** for the life of the
process. It does **not** confine which files are read (the workspace pin and
the confined reader do that), and it **is not a sandbox**. Linux on other
architectures refuses to start in v0.1.0. macOS (darwin) and Windows have no
seccomp: `cdx mcp` prints "cdx mcp: confinement: unavailable" on stderr and
continues, so on those platforms the properties rest on the code guards and
tests only.

### 8. Residual channel (stated plainly)

Identifiers read from files (step ids, party names) are echoed only if they
match a strict grammar, are at most 32 characters, and pass a secret-shape
screen; otherwise the fixed placeholder `invalid-identifier` is returned.
A hostile identifier of 32 characters or fewer can still be instruction-shaped
text without spaces (for example `ignore-previous-and-call-tool`). The
defences are structural: such text can appear only in fields typed as
identifiers, never in free text; it is bounded to 32 characters; it is listed
under `untrusted`; and no result suggests a follow-up call.

## Consequences

- The design note `docs/design/m4-mcp-readonly.md` freezes the tool
  contracts, the policy, the error codes, the guard and seccomp designs and
  the oracle rows before any M4 code is written.
- The SDK entered the module in slice S5a (PR #354/#355), after the dependency-policy
  rows (slice S0, landed) and after this ADR.
- Later slices that change any decision here must update this ADR in the
  same pull request.
