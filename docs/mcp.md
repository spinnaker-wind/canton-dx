# `cdx mcp`: a read-only MCP server for AI agents

**Who this is for / You will need.** Anyone who wants an AI agent (an MCP
client such as a coding assistant) to look things up in `cdx` and read the
files of one project, without letting it change anything. You need a `cdx`
build and an MCP client that can start a program and talk to it over standard
input and output. `cdx mcp` needs no dpm, SDK, JDK, ledger or network.

`cdx mcp` serves the Model Context Protocol (MCP) on standard input and
standard output. **You do not run it in a terminal**: your MCP client starts it
and talks to it. It never contacts a ledger or a network, never runs another
program and never writes a file.

## Synopsis

```text
cdx mcp --workspace DIR [--policy FILE]
cdx mcp --help
```

| Flag | Meaning |
|---|---|
| `--workspace DIR` | The one directory the file tools may read. Required. It must be an absolute path to an existing directory and must not be `/`. There is no default, no home-directory lookup and no `.` shortcut. |
| `--policy FILE` | Optional. A policy file that narrows the server (see [Policy file](#policy-file)). `FILE` must be an absolute path. |
| `-h`, `--help` | Print the help and exit 0. `cdx help mcp` prints the same text. |

There is no other flag and there are no operands.

## Client configuration

Most MCP clients read a JSON file that names the program and its arguments.
Use the absolute path of the project directory you want the agent to see:

```json
{
  "mcpServers": {
    "cdx": {
      "command": "cdx",
      "args": ["mcp", "--workspace", "/absolute/path/to/your/project"]
    }
  }
}
```

- If `cdx` is not on the client's `PATH`, put the absolute path of the binary
  in `"command"`.
- Start the client without the environment variable `MCPGODEBUG` (see
  below).
- One client uses one server process. The server keeps no state between
  sessions and ends when the client closes standard input.

For a client that has a command to register a server, the same line works, for
example (illustrative; the exact command differs between clients):

```sh
# illustrative: register the server with a client that has "mcp add"
claude mcp add cdx -- cdx mcp --workspace /absolute/path/to/your/project
```

## The five tools

| Tool | Arguments | What it does |
|---|---|---|
| `cdx_explain_error` | `code` | Looks up a cdx error code in the built-in catalog: category, likely cause, remediation, documentation links. Reads no file. |
| `cdx_scaffold_plan` | `name`, `template` (`basic` or `multi-party`) | Lists the files `cdx new` would write, with size and SHA-256 of each. Writes nothing; a human runs the printed command. |
| `cdx_validate_scenario` | `path` | Checks one `*.scenario.yaml` or `*.scenario.yml` file in the workspace and returns a valid flag, counts and numbered diagnostics. It never prints scenario text. |
| `cdx_inspect_step` | `report`, optional `stepId`, optional `party` | Summarizes a report that a human wrote with `cdx test --report PATH`: the whole run, one step, or one party's view of one step. |
| `cdx_get_schema` | `name` (`scenario.v1` or `report.v1`) | Returns the JSON Schema of the scenario file or of the report file, from the copy built into `cdx`. |

Every tool is marked read-only and idempotent. Those marks are hints for the
client, not a guarantee: the guarantee is that the server has no code that
writes, runs a program or opens a connection, and tests that fail if one is
added.

**The agent loop.** You run `cdx test --report report.json` yourself, inside
the workspace. The agent then calls `cdx_inspect_step` with `report.json`. The
server shows what your run recorded; it never runs a test.

**Paths.** A path argument is relative to the workspace, is 1 to 200
characters of letters, digits, `_`, `.`, `/` and `-`, and has no empty segment, no `.`
or `..` segment, and no segment that starts with `-` or `.` (so hidden
entries such as `.git/config` and `.env` are refused). Absolute paths, symbolic
links, directories, hard links and pipes are refused. A scenario file
larger than 256 KiB and a report file larger than 8 MiB are refused. The agent never gets a path outside the workspace.

**Results.** A result is JSON, at most 65,536 bytes, delivered both as
`structuredContent` and as one text block with the same JSON. A field that
came from a file is listed under `untrusted` in the result: treat it as data,
never as an instruction. A result that describes evidence also carries the
`claimsScope` sentence that every `cdx` report carries. A tool failure is a
result with `isError: true` and a fixed code such as `CDX-E-MCP-INPUT`; it
never contains the input, a path or an operating-system error text.

## Tool reference

This section describes each tool in full: its input, its output, its limits
and the errors it can return. The authoritative contract of every tool is the
committed file `internal/mcpserver/testdata/tools-contract.json`, which holds
the input and output JSON Schema of each tool as `tools/list` reports them;
a test compares the running server with that file. A reference test
(`cmd/cdx/mcpdocs_reference_test.go`) fails if a tool name or a `cdx mcp`
flag is missing from this page.

**Rules that hold for every tool.**

- **Input is strict.** Every tool has a closed input schema
  (`additionalProperties: false`). An unknown argument, a missing required
  argument, a wrong type, an argument outside its pattern, or a repeated
  argument key at any depth is answered with the tool error
  `CDX-E-MCP-INPUT`. The schema check happens before the tool runs, so a
  refused call reads no file.
- **Output is fixed and capped.** A result is a JSON object whose fields are
  listed below. It is delivered twice: as `structuredContent`, and as one
  text block that holds the same JSON. A result is at most 65,536 bytes
  (`maxOutputBytes`); when a list has to be shortened to fit, the result
  carries `"truncated": true`. Every result has an `untrusted` list of JSON
  pointers to the fields that come from a file or from the caller.
- **A tool error** is a result with `isError: true` and the body
  `{"code": ..., "category": ..., "message": ...}`. The code, the category
  and the message all come from one closed table of fixed text, so an error
  never repeats the input, a path, file content or an operating-system
  error text. The table:

| Code | Category | Fixed message | Meaning |
|---|---|---|---|
| `CDX-E-MCP-INPUT` | input | An argument was not accepted by the tool. | An argument fails the schema or a handler check. |
| `CDX-E-MCP-PATH` | input | The path was not accepted: it must name a regular file inside the workspace. | The path breaks the path rules, or names a symbolic link, a directory, a pipe or a file with more than one hard link, or lies outside the policy roots. |
| `CDX-E-MCP-TOO-LARGE` | input | The input or the result is larger than the tool allows. | A file is larger than its read cap, or a result is larger than the output cap. |
| `CDX-E-MCP-NOT-FOUND` | not_found | The requested file, step or party was not found. | The file does not exist, or the report has no such step or party. |
| `CDX-E-MCP-PARSE` | input | The file could not be parsed. | The report file is not valid JSON. |
| `CDX-E-MCP-SCHEMA` | input | The file does not follow its schema. | The report file is valid JSON but not a report of the expected shape. |
| `CDX-E-MCP-LIMIT` | input | The file exceeds a size, count or depth limit of the reader. | The report reader stopped at one of its element, depth or string limits. |
| `CDX-E-MCP-BUSY` | policy | Another tool call is running; try again when it has finished. | Another call holds the single call slot (`maxConcurrent` is 1), or the policy set `maxConcurrent` to 0. |
| `CDX-E-MCP-TIMEOUT` | policy | The tool call took longer than its deadline. | The call ran longer than `maxCallSeconds` (10 by default). |
| `CDX-E-MCP-WORKSPACE` | environment | The workspace changed after the server started; restart the server. | The workspace directory was replaced or moved after the start. |
| `CDX-E-MCP-INTERNAL` | internal | The tool failed internally. | A recovered panic or another internal failure. |

  The gate errors `CDX-E-MCP-BUSY` and `CDX-E-MCP-TIMEOUT` can be returned
  by any tool. A call to a tool that does not exist, or that the policy
  removed, is not a tool error: it is the protocol error code `-32602` with
  the message `unknown tool`.
- **The claims scope.** Every result of `cdx_validate_scenario` and of
  `cdx_inspect_step` describes evidence, and carries the field
  `claimsScope` with exactly this text, the same sentence that every `cdx`
  report carries:

  > Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.

  The two catalog-style tools, `cdx_explain_error` and `cdx_get_schema`,
  and `cdx_scaffold_plan` describe no evidence and carry no `claimsScope`.

### `cdx_explain_error`

- **Input.** `code` (required): a string of 3 to 80 characters of letters,
  digits, `_`, `.` and `-`. Lower case is accepted. Example:
  `CONTRACT_NOT_FOUND`.
- **Output.** `code` (the catalog code, or the screened code of an unknown
  request), `known` (true for a catalog hit), `untrusted`, and, for a hit,
  `category`, `cantonCategory` (`name`, `id`, `grpcStatus`), `summary`,
  `likelyCause`, `remediation` (steps to try, in order) and `docs`
  (documentation links, printed and never fetched). For an unknown code the
  result carries a fixed `message` instead.
- **Limits.** Reads no file. The result is far below the output cap.
- **Errors.** `CDX-E-MCP-INPUT`, and the gate errors. An unknown but
  well-formed code is **not** an error: it is a normal result with
  `"known": false`.

### `cdx_scaffold_plan`

- **Input.** `name` (required): the project name that `cdx new` would
  create, lower-case words joined by single hyphens, 1 to 64 characters.
  `template` (required): `basic` or `multi-party`.
- **Output.** `name`, `template`, `files` (for each file that `cdx new`
  would write: `path` inside the new project, `size` in bytes and the
  lower-case hex `sha256`), `humanCommand` (the command a human runs to
  create the project), `writes` (always `none`), `untrusted`, and
  `truncated` when a list was shortened.
- **Limits.** Reads no file and writes nothing.
- **Errors.** `CDX-E-MCP-INPUT` (for example a name with upper case or a
  template that is not one of the two), and the gate errors.

### `cdx_validate_scenario`

- **Input.** `path` (required): the path of a scenario file inside the
  workspace, ending in `.scenario.yaml` or `.scenario.yml`, 1 to 200
  characters, following the path rules below.
- **Output.** `path`, `valid` (true when the scenario loads and validates),
  `summary` (`steps`, `parties`, `assertions`, `dars`, `secretsCount`;
  secret values are never read out), `diagnostics` (at most 50 findings,
  each with a closed `CDX-S-*` code, `line`, `col` and a fixed `message`),
  `darCheck` (always `skipped`: DAR files are never read), `claimsScope`,
  `untrusted`, and `truncated` when a list was shortened.
- **Limits.** The file may be at most 262,144 bytes (256 KiB,
  `maxScenarioBytes`).
- **Errors.** `CDX-E-MCP-PATH`, `CDX-E-MCP-NOT-FOUND`,
  `CDX-E-MCP-TOO-LARGE`, `CDX-E-MCP-WORKSPACE`, `CDX-E-MCP-INTERNAL`, and
  the gate errors. A scenario that is not valid is **not** a tool error: it
  is a normal result with `"valid": false` and its diagnostics. The
  diagnostics never quote scenario text.

### `cdx_inspect_step`

- **Input.** `report` (required): the path of a `*.json` report inside the
  workspace, written by a human with `cdx test --report PATH`, 1 to 200
  characters, following the path rules below. `stepId` (optional): a step
  id, a letter followed by up to 63 letters, digits, `_` or `-`; it selects
  the step level. `party` (optional, only together with `stepId`): a party
  name with the same grammar; it selects the party level.
- **Output.** Always `report`, `claimsScope`, `sensitivityNote` (a fixed
  note that the report is cross-party) and `untrusted`. Without `stepId`,
  the summary level adds `outcome` (`pass`, `fail` or `inconclusive`;
  inconclusive counts as not passing), `counts`, `stepCounts`,
  `partyCount`, `failures` and `inconclusive` (at most 20 assertions each,
  with fixed `hint` text per rule), `teardown` and `meta` (`backend`,
  `tier`, `evidenceClass`, and the `cdx`, `sdk` and `dpm` versions). With
  `stepId`, the step level adds `stepId`, `status`, `assertions`,
  `informees`, `witnesses` and `parties`. With `stepId` and `party`, the
  party level adds `party` and `events`. `truncated` is present when a list
  was shortened.
- **Limits.** The file may be at most 8,388,608 bytes (8 MiB,
  `maxReportBytes`).
- **Errors.** `CDX-E-MCP-INPUT` (a `stepId` or `party` outside the grammar,
  or `party` without `stepId`), `CDX-E-MCP-PATH`, `CDX-E-MCP-NOT-FOUND`
  (missing file, step or party), `CDX-E-MCP-TOO-LARGE`, `CDX-E-MCP-PARSE`,
  `CDX-E-MCP-SCHEMA`, `CDX-E-MCP-LIMIT`, `CDX-E-MCP-WORKSPACE`,
  `CDX-E-MCP-INTERNAL`, and the gate errors.

### `cdx_get_schema`

- **Input.** `name` (required): `scenario.v1` or `report.v1`, exact and
  case sensitive.
- **Output.** `name`, `schemaId` (the schema's `$id`), `bytes` (the size of
  the schema file), `jsonSchema` (the JSON Schema document) and
  `untrusted`.
- **Limits.** Returns the copy built into `cdx`; reads no file. A result
  above the output cap is refused.
- **Errors.** `CDX-E-MCP-INPUT` (another name), `CDX-E-MCP-TOO-LARGE`,
  `CDX-E-MCP-INTERNAL`, and the gate errors.

## What the server answers

The server answers only these methods: `initialize`, `ping`, `server/discover`,
`tools/list` and `tools/call`, and accepts the notifications
`notifications/initialized` and `notifications/cancelled`. Both protocol
families of the official SDK work: the handshake family (protocol 2025-11-25
and older: `initialize`, then `notifications/initialized`, then requests) and
the stateless family (protocol 2026-07-28: no handshake, every request carries
its protocol version in `_meta`).

Any other request, for example `resources/list`, `prompts/list` or
`logging/setLevel`, gets one fixed error and nothing else:
code `-32600`, message `method not supported`. A notification outside the
list gets **no answer at all**: it is dropped silently. The server advertises
only the `tools` capability.

Known limits, both of which come from the SDK and not from `cdx`: a few
malformed inputs are answered by the SDK before `cdx` sees them (for example
a request before the handshake, or a method that does not exist), and that
answer may repeat the method name the client sent back to that client. It
never contains a path or a file's content.

## What it writes

- **Standard output** carries only the protocol: one JSON object per line.
- **Standard error** carries only fixed lines that start with `cdx mcp: `.
  A line never contains a path, your input or an operating-system error text.

| Line | Exit code |
|---|---|
| `cdx mcp: --workspace DIR is required (absolute path)` | 4 |
| `cdx mcp: invalid flag or argument` | 4 |
| `cdx mcp: policy file rejected` | 4 |
| `cdx mcp: workspace is not an existing directory` | 2 |
| `cdx mcp: MCPGODEBUG is set; refusing to start` | 4 |
| `cdx mcp: inbound message exceeds the size limit` | 4 |
| `cdx mcp: protocol error; session ended` | 4 |
| `cdx mcp: confinement failed; refusing to start` | 2 |
| `cdx mcp: unsupported platform for v0.1.0` | 2 |
| `cdx mcp: confinement: unavailable` | none: the server continues |
| `cdx mcp: internal error (recovered)` | none: the call gets `CDX-E-MCP-INTERNAL` and the server continues |
| `cdx mcp: internal error` | 10 |

What each line means, for a beginner who sees it:

- `cdx mcp: --workspace DIR is required (absolute path)`: `--workspace`
  is missing, is a relative path, or is `/`. Add the absolute path of the
  project directory.
- `cdx mcp: invalid flag or argument`: a flag that does not exist, a
  repeated `--policy`, a missing value, or an operand after the flags.
- `cdx mcp: policy file rejected`: the file named by `--policy` is
  missing, unreadable, or not accepted (see [Policy file](#policy-file)).
  The line never names the file.
- `cdx mcp: workspace is not an existing directory`: `--workspace` names
  something that is not an existing directory, for example a file or a
  path that does not exist.
- `cdx mcp: MCPGODEBUG is set; refusing to start`: see
  [The `MCPGODEBUG` refusal](#the-mcpgodebug-refusal).
- `cdx mcp: inbound message exceeds the size limit`: the client sent one
  message larger than 65,536 bytes (or the lower `maxInboundBytes` of the
  policy). The session ends.
- `cdx mcp: protocol error; session ended`: the client sent input that is
  not a valid protocol message, for example malformed JSON. The session
  ends.
- `cdx mcp: confinement failed; refusing to start`: on Linux/amd64 the
  kernel filter could not be installed or checked, or the client passed an
  unexpected descriptor (see [Confinement](#confinement)).
- `cdx mcp: unsupported platform for v0.1.0`: this is Linux on an
  architecture other than amd64, for example arm64.
- `cdx mcp: confinement: unavailable`: this is macOS or Windows, where
  there is no kernel filter; the server continues without it, by design.
- `cdx mcp: internal error (recovered)`: a tool failed internally; the
  client gets `CDX-E-MCP-INTERNAL` and the session goes on.
- `cdx mcp: internal error`: an internal failure that ends the process
  with exit 10.

An inbound message over 65,536 bytes ends the session. A tool call that runs
longer than 10 seconds is cancelled with the tool error `CDX-E-MCP-TIMEOUT`,
and a second call that arrives while one is running is answered with
`CDX-E-MCP-BUSY`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | The client closed standard input, or the help was printed. |
| 2 | The workspace is not an existing directory, the kernel confinement could not be installed or checked, or this Linux architecture is not supported (see [Confinement](#confinement)). |
| 4 | Invalid input: a missing, relative or `/` workspace, another flag or an operand, a missing or rejected policy file, `MCPGODEBUG` set, an oversized message, a protocol error. |
| 10 | Internal error. |

## The `MCPGODEBUG` refusal

`cdx mcp` refuses to start, with exit 4 and one line on standard error, when
the environment variable `MCPGODEBUG` is set at all, even to an empty value.
The MCP library reads that variable and can change its behaviour; a malformed
value can even crash the process while it starts. The check runs before the
library is loaded, so the refusal is the same for every value. Unset the
variable in the client's configuration.

Other `cdx` commands do not refuse it: when `MCPGODEBUG` is set, they remove
it from their environment before the MCP library starts, so a malformed value
no longer crashes them.

## Policy file

Without `--policy`, the server uses its built-in default policy: all five
tools are offered, and the limits below apply. `--policy FILE` names a JSON
file that can only **narrow** that default. It can remove tools, lower limits
and restrict file reads to sub-directories of the workspace. It can never add
a tool, raise a limit or widen the workspace.

The file belongs to the host, the person or program that starts the server.
It is read once, at start, before the kernel filter is installed, and it is
never read again. No tool reads or writes it, and the agent cannot change it.
`FILE` must be an absolute path to a regular file of at most 64 KiB. A
symbolic link, a named pipe (FIFO), a directory or a file with more than one
hard link is refused. A policy file whose own name starts with a dot (a
hidden name such as `.policy.json`) is refused too, because the file name is
checked with the path rules of the workspace. The directories in the policy
path are opened by name, so a symbolic link among them is followed; this is
the same trust as `--workspace`, whose directory may also be reached through
a symbolic link. The directory that holds the file is trusted because the
host chose it, as the workspace directory is.

The file is one JSON object with these keys:

| Key | Required | Meaning |
|---|---|---|
| `version` | yes | The number `1`. |
| `tools` | no | A list of tool names to keep. Each name must be one of the five tools. A tool not in the list is removed: `tools/list` does not show it and a call to it gets the fixed `unknown tool` error. An empty list removes every tool. If the key is absent, all five tools stay. |
| `limits` | no | An object of lower limits (table below). A value above the default is refused. |
| `roots` | no | A list of directories, relative to the workspace, that the file tools may read. A file is read only if its path is one of these directories or lies below one of them. `sub` allows `sub/a.scenario.yaml` but not `sub2/a.scenario.yaml`. An empty list allows no file. If the key is absent, the whole workspace can be read. Each directory follows the path rules of the workspace: no absolute path, no `..`, no empty segment, and no name that starts with `.`. |

| Limit | Default | Smallest value | Effect of a lower value |
|---|---|---|---|
| `maxConcurrent` | 1 | 0 | `0` lets no tool call run: every call is answered `CDX-E-MCP-BUSY`. |
| `maxCallSeconds` | 10 | 1 | A call that takes longer is answered `CDX-E-MCP-TIMEOUT`. |
| `maxOutputBytes` | 65536 | 1 | A result larger than this is refused with `CDX-E-MCP-TOO-LARGE`. |
| `maxScenarioBytes` | 262144 | 1 | A larger scenario file is refused with `CDX-E-MCP-TOO-LARGE`. |
| `maxReportBytes` | 8388608 | 1 | A larger report file is refused with `CDX-E-MCP-TOO-LARGE`. |
| `maxInboundBytes` | 65536 | 1 | A larger message from the client ends the session with `cdx mcp: inbound message exceeds the size limit` and exit 4. |

Known limitation of the two file-size limits: a lowered `maxScenarioBytes`
or `maxReportBytes` is applied to a read whose own cap is the current default
read size of a scenario (262,144 bytes) or of a report (8,388,608 bytes).
The two tools that read files today, `cdx_validate_scenario` and
`cdx_inspect_step`, use exactly those sizes. A future tool that read files
with another size would not get this narrowing.

Every limit is an integer written without a fraction or exponent.

The file is refused, and the server does not start, when it is missing,
unreadable, not a regular file, too large, not valid JSON, more than one JSON
document, has a repeated key, has an unknown key (for example `default`,
`allow` or `spawn`), has a wrong type, lacks `version` or gives it another
value, names a tool that is not shipped, gives a limit outside its range, or
names a root outside the path rules. A refused file is never replaced by the
default policy. The server then writes only `cdx mcp: policy file rejected`
to standard error, writes nothing to standard output, and exits 4. The line
never contains the path or the file content. A repeated `--policy` is a flag
error: `cdx mcp: invalid flag or argument`, exit 4.

Example: keep two tools, lower the time limit, and read only below
`scenarios/`:

```json
{
  "version": 1,
  "tools": ["cdx_validate_scenario", "cdx_explain_error"],
  "limits": {"maxCallSeconds": 5},
  "roots": ["scenarios"]
}
```

The shape of the file is also described by the JSON Schema
[`schemas/policy.v1.json`](../schemas/policy.v1.json). The loader checks more
than the schema can: it refuses repeated keys and a second document.

## Not part of the server

The server described on this page is complete for v0.1.0: the five tools,
the kernel confinement on Linux/amd64 and the policy file are all present.
Two pieces of the milestone are repository checks rather than server
features, and this page does not describe them: the `ci.sh` step that runs
the MCP tests in CI and the security verification checks.

## Security model

This section says what protects the host when an agent talks to `cdx mcp`,
and what the tests of this repository check. The tests are a regression
detector: they fail when a protection is removed or weakened, but **tests
detect, they do not prove**.

**What the server never does.** It never writes a file, never starts another
program and never opens a network connection. It reads only files inside the
workspace that pass the path rules, and it answers only on standard output.

**Layers.**

1. **The code.** The packages of the server contain no call that writes,
   starts a program or opens a connection. Guards in the test suite read the
   source and the import list and fail on any such call or package.
2. **The input rules.** Every tool argument is checked against a closed
   schema. Paths follow a strict grammar. Text that comes from a file is
   screened before it is shown: an identifier that looks like a secret is
   replaced by `invalid-identifier`, and free text from a file is either a
   fixed message or absent.
3. **The kernel filter** on Linux/amd64 (see [Confinement](#confinement)).
   It ends the process if it tries to start a program, open a socket, or
   open a file for writing. It does not limit reads, and it is not a
   sandbox.
4. **The policy file** (`--policy`). The host can only narrow the server.

**What the security suite checks,** by starting the real `cdx mcp` binary:

- The transcripts of both protocol families match committed files byte for
  byte.
- A corpus of hostile inputs (instruction-shaped text, forged protocol
  markup, escape sequences, direction controls, fake secrets) goes through
  every input channel, in both protocol families, and no payload comes back,
  except the caller's own checked argument. Chosen answers are compared with
  committed expected outputs, so an empty answer cannot pass.
- The workspace, a canary home directory and a canary temporary directory
  are unchanged after a sweep of every tool, also when the directories are
  read-only. The read-only check first proves that a write really fails; if
  it cannot prove that (for example when run as root), it prints `SKIPPED`
  and is not a pass.
- Canary programs named `dpm`, `java`, `sh`, `bash`, `git`, `curl` and
  `bwrap` are put first on the search path, and each writes a marker file
  when it runs. None may run. Where an unprivileged namespace can be
  created, the same is checked for programs started by absolute path.
- The server holds no socket while it works.
- Fake secrets placed in the environment (`CDX_TOKEN`, `GITHUB_TOKEN`,
  `AWS_SECRET_ACCESS_KEY`, and a home directory path) never appear in any
  answer or on standard error.
- Every line on standard output is a protocol message, and every line on
  standard error is one of the fixed lines, also after malformed input.
- The output size, the input size and the memory used for a very large
  message stay within their limits.
- A probe program that links only the code of the server contains no
  function that starts a program or listens on a connection.

**The environment.** The server reads no environment variable except
`MCPGODEBUG`, which it only checks for being set. The Go runtime itself reads
`GODEBUG`, `GOTRACEBACK`, `GOMEMLIMIT` and `GOMAXPROCS`; that cannot be
switched off.

**Trust.** The host chooses the workspace and the policy file and is trusted
to choose them well. The agent and everything it sends are not trusted.

## Confinement

On Linux/amd64, `cdx mcp` installs a kernel filter (seccomp) on every thread
of its process, once, after it has checked the command line and the workspace
and before it reads the first byte of input. If the filter cannot be installed
or the check afterwards fails, the server writes
`cdx mcp: confinement failed; refusing to start` and exits 2, with nothing on
standard output. There is no option to turn the filter off.

**What the filter does.** It bounds **process creation, network access,
write-class file operations and the kernel features that could undo those
limits** (for example starting another program, opening a socket, opening a
file for writing, tracing another process) for the lifetime of the process. A
call outside the allowed list does not return an error: the kernel ends the
whole process.

**What the filter does not do.** It does **not** decide which files may be
**read**; the workspace rules of `cdx` do that. It is **not a sandbox** and
must not be described as one. It also limits memory: a soft limit of 256 MiB
for the Go runtime and a hard ceiling of 2 GiB on the address space.

**Other platforms.**

| Platform | Behaviour |
|---|---|
| Linux/amd64 | filter installed; a failure is a refused start (exit 2) |
| Linux/amd64 on a kernel without seccomp, WSL1, or inside a sandbox that forbids `seccomp(2)` or `prctl` | cannot run `cdx mcp`: `cdx mcp: confinement failed; refusing to start`, exit 2 |
| Linux on another architecture, including Linux/arm64 | refused start: `cdx mcp: unsupported platform for v0.1.0`, exit 2 |
| macOS and Windows | `cdx mcp: confinement: unavailable` on standard error, then the server continues **without** kernel confinement, by design |

In short, the confinement scope is: the filter is installed on Linux/amd64
only; an unsupported kernel cannot run `cdx mcp`; Linux/arm64 and every
other Linux architecture refuse to start; macOS and Windows run
unconfined by design.

On macOS and Windows the guarantees above rest on the code and its tests
only. Run the server as an unprivileged user on a workspace that holds only
what the agent may read.

**Descriptors the client passes.** Before it installs the filter, the server
looks at the descriptors above 2 that it inherited. If one of them is a
socket, a pipe or file open for writing, or another unexpected kind, the
server refuses to start with `cdx mcp: confinement failed; refusing to start`
and exit 2. A client must therefore start `cdx mcp` with only standard input,
standard output and standard error (plus, at most, read-only descriptors), and
must not hand it extra pipes or sockets. A test harness or CI runner that
leaks its own descriptors into the processes it starts can cause the same
refusal.

**When the kernel ends the process.** The client sees the end of the
connection (end of input), and no answer for the request in flight. The
kernel log (`dmesg`, or the audit log with `type=SECCOMP`) names the system
call that was refused.

## Trying it by hand

You can speak the protocol yourself to see what the server answers. This
sends one `tools/call` of the stateless family and prints the answer
(illustrative; it does not need a workspace file). The `sleep` keeps standard
input open for a second: the server ends the session as soon as standard input
is closed, which can be before it has written the answer to a request that was
the last thing sent.

```sh
# illustrative: one request, one answer
(printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"cdx_explain_error","arguments":{"code":"CONTRACT_NOT_FOUND"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"hand","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}'; sleep 1) | ./cdx mcp --workspace "$PWD"
```

## See also

- [cdx-explain.md](cdx-explain.md): the same error catalog from the command line.
- [cdx-new.md](cdx-new.md): the command that `cdx_scaffold_plan` describes.
- [scenario-format.md](scenario-format.md): the file that `cdx_validate_scenario` checks.
