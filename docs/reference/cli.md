# cdx command-line reference

<!-- Generated file. Do not edit by hand. See the note below. -->

**Who this is for / You will need.** Anyone who runs `cdx` and wants one
page that lists every command, its usage, its flags and the exit codes.
You need a `cdx` build. Reading this page does not contact a ledger or a
network.

This page is **generated** from the `cdx` binary built from this tree:
from the output of `cdx help` (the command list and the exit-code table)
and of `cdx help <command>` for every command (the same text as
`cdx <command> --help`). It is generated, so edits made here are overwritten. The test
`TestCLIReferenceNoDrift` in `internal/docscheck/cli_ref_test.go`
regenerates it in memory and fails when the committed page differs. After
a deliberate change to the CLI help, regenerate it with
`CDX_UPDATE_CLI_REF=1 go test ./internal/docscheck -run TestCLIReferenceNoDrift`
and commit the result.

## Synopsis

```text
usage: cdx <command> [flags]
```

## Commands

| Command | Summary |
|---|---|
| [`version`](#cdx-version) | print cdx version and toolchain pins (--format text\|json) |
| [`test`](#cdx-test) | run a scenario file against a fresh local sandbox (--report PATH) |
| [`matrix`](#cdx-matrix) | print a scenario's visibility matrix, party x step x template (--derived) |
| [`new`](#cdx-new) | create a new Daml project from a template (--template basic\|multi-party) |
| [`explain`](#cdx-explain) | explain a Canton or Daml ledger error from the built-in catalog |
| [`dry-run`](#cdx-dry-run) | prepare one command on a fresh local sandbox, without committing it (--step ID) |
| [`mcp`](#cdx-mcp) | serve a read-only MCP server for AI agents on stdin and stdout (--workspace DIR) |
| [`help`](#cdx-help) | print this command list and the exit codes, or the help of one command (`cdx help <command>`) |

## Exit codes

`cdx help` prints this table.

| Code | Meaning |
|---|---|
| 0 | ok |
| 1 | assertion failed |
| 2 | environment/prerequisite |
| 3 | ledger rejected when success was expected |
| 4 | invalid input |
| 5 | policy denied |
| 6 | inconclusive |
| 10 | internal error |

precedence (highest wins): 10 > 2 > 4 > 5 > 1 > 3 > 6 > 0

## cdx version

### Usage

```text
usage: cdx version [--format text|json]
```

### Description

```text
Print the cdx version and the Daml SDK and dpm versions it targets.

Examples:
  cdx version
  cdx version --format json
```

### Flags

| Flag | Shorthand | Type or value | Default | Description |
|---|---|---|---|---|
| `--format` | - | `string` | `"text"` | output format: text or json (default "text") |
| `--help` | `-h` | - | - | show this help |

### Help text

The output of `cdx help version`, verbatim:

```text
usage: cdx version [--format text|json]

Print the cdx version and the Daml SDK and dpm versions it targets.

Examples:
  cdx version
  cdx version --format json

Flags:
  --format string   output format: text or json (default "text")
  -h, --help        show this help

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## cdx test

### Usage

```text
usage: cdx test [--report PATH] [--junit PATH] [--golden PATH] SCENARIO
```

### Description

```text
Build the Daml project that holds SCENARIO, start one local sandbox, run
the scenario against it, and exit with the result (0 ok, 1 an assertion
failed, 2 environment, 4 invalid input, 5 policy denied, 6 inconclusive,
10 internal).
Progress goes to standard error. SCENARIO is a scenario YAML file inside
a Daml project (a directory tree with a daml.yaml).

Examples:
  cdx test corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --report out.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --junit out.xml corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

### Flags

| Flag | Shorthand | Type or value | Default | Description |
|---|---|---|---|---|
| `--report` | - | `string` | - | write the normalized report (JSON) to this path |
| `--junit` | - | `string` | - | write the JUnit XML to this path |
| `--golden` | - | `string` | - | compare the normalized report with this golden file |
| `--help` | `-h` | - | - | show this help |

### Notes

```text
--report PATH must name a file in an existing directory; a file already
at PATH is replaced. PATH cannot be "." or ".."; contain a ".." element;
end in a separator or in ".scenario.yaml" in any letter case; or name a
directory, a symbolic link, another non-regular file, or SCENARIO itself
(exit 4). If the directory that holds PATH is missing or cannot be
opened, that is exit 2.

--junit PATH follows the same rules as --report and cannot be the
--report or --golden file. The XML has one test case per step, named by
its step id, followed by one test case per assertion, named by its
assertion id. The flag adds a file only: exit codes and the report are
the same.

--golden PATH names a committed normalized golden. After the run, the
normalized report (the bytes --report writes) is compared with it byte
for byte; any difference is a failed assertion (exit 1), and the first
changed lines are printed. A golden that is missing, empty, not a
regular file, too large, or the same file as --report is exit 4,
before anything runs. The golden file is never written.
```

### Help text

The output of `cdx help test`, verbatim:

```text
usage: cdx test [--report PATH] [--junit PATH] [--golden PATH] SCENARIO

Build the Daml project that holds SCENARIO, start one local sandbox, run
the scenario against it, and exit with the result (0 ok, 1 an assertion
failed, 2 environment, 4 invalid input, 5 policy denied, 6 inconclusive,
10 internal).
Progress goes to standard error. SCENARIO is a scenario YAML file inside
a Daml project (a directory tree with a daml.yaml).

Examples:
  cdx test corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --report out.json corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --junit out.xml corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json corpus/c01-create-observers/c01-create-observers.scenario.yaml

Flags:
  --report string   write the normalized report (JSON) to this path
  --junit string    write the JUnit XML to this path
  --golden string   compare the normalized report with this golden file
  -h, --help        show this help

--report PATH must name a file in an existing directory; a file already
at PATH is replaced. PATH cannot be "." or ".."; contain a ".." element;
end in a separator or in ".scenario.yaml" in any letter case; or name a
directory, a symbolic link, another non-regular file, or SCENARIO itself
(exit 4). If the directory that holds PATH is missing or cannot be
opened, that is exit 2.

--junit PATH follows the same rules as --report and cannot be the
--report or --golden file. The XML has one test case per step, named by
its step id, followed by one test case per assertion, named by its
assertion id. The flag adds a file only: exit codes and the report are
the same.

--golden PATH names a committed normalized golden. After the run, the
normalized report (the bytes --report writes) is compared with it byte
for byte; any difference is a failed assertion (exit 1), and the first
changed lines are printed. A golden that is missing, empty, not a
regular file, too large, or the same file as --report is exit 4,
before anything runs. The golden file is never written.

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## cdx matrix

### Usage

```text
usage: cdx matrix [--derived] SCENARIO
```

### Description

```text
Build the Daml project that holds SCENARIO, start one local sandbox, run
the scenario against it, and print the visibility matrix (party x step x
template) to standard output. The observed view is the default: each
cell is "visible" (the party's stream held an event of the template),
"not visible" (a complete read of a confirmed commit held none, and the
derived ledger model agrees), or "inconclusive (<reason>)". An
inconclusive cell is never shown as "not visible". A cell where observed
and derived disagree is marked "*" and listed after the table
(CDX-W-DERIVED-MISMATCH).

Exit codes: 0 every cell decided, observed and derived agree; 1 an
unexplained disagreement was flagged; 6 a cell is inconclusive; 2
environment; 4 invalid input; 5 policy denied; 10 internal error.
Progress goes to standard error. The scenario's expect blocks are not
evaluated; use "cdx test" for them.

Examples:
  cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx matrix --derived corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

### Flags

| Flag | Shorthand | Type or value | Default | Description |
|---|---|---|---|---|
| `--derived` | - | - | - | print the derived view (witness, non-witness, unavailable, ambiguous) instead of the observed view; disagreements are flagged and the exit code is the same |
| `--help` | `-h` | - | - | show this help |

### Help text

The output of `cdx help matrix`, verbatim:

```text
usage: cdx matrix [--derived] SCENARIO

Build the Daml project that holds SCENARIO, start one local sandbox, run
the scenario against it, and print the visibility matrix (party x step x
template) to standard output. The observed view is the default: each
cell is "visible" (the party's stream held an event of the template),
"not visible" (a complete read of a confirmed commit held none, and the
derived ledger model agrees), or "inconclusive (<reason>)". An
inconclusive cell is never shown as "not visible". A cell where observed
and derived disagree is marked "*" and listed after the table
(CDX-W-DERIVED-MISMATCH).

Exit codes: 0 every cell decided, observed and derived agree; 1 an
unexplained disagreement was flagged; 6 a cell is inconclusive; 2
environment; 4 invalid input; 5 policy denied; 10 internal error.
Progress goes to standard error. The scenario's expect blocks are not
evaluated; use "cdx test" for them.

Examples:
  cdx matrix corpus/c01-create-observers/c01-create-observers.scenario.yaml
  cdx matrix --derived corpus/c01-create-observers/c01-create-observers.scenario.yaml

Flags:
  --derived    print the derived view (witness, non-witness, unavailable,
               ambiguous) instead of the observed view; disagreements are
               flagged and the exit code is the same
  -h, --help   show this help

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## cdx new

### Usage

```text
usage: cdx new [--template basic|multi-party] [--no-git] NAME
```

### Description

```text
Create the directory NAME in the current directory and write a new Daml
project into it from a template built into cdx: daml.yaml (pinned to the
Daml SDK this cdx targets), a Daml model, a Daml Script test, a scenario
with visibility and authorizer assertions, a README and a .gitignore.

NAME is 1 to 64 characters: lowercase letters, digits and single
hyphens, starting with a letter, and every part after a hyphen starting
with a letter (for example "my-project"). It is also the Daml package
name. cdx new never writes into anything that already exists: if NAME
exists as a file, a directory (even an empty one) or a symbolic link, it
exits 4 and changes nothing. If writing fails part way, everything this
run created is removed again.

cdx new runs no other program and never runs git.

Exit codes: 0 created; 4 invalid input (bad or taken name, unknown
template or option); 2 environment (the directory cannot be written); 10
internal error.

Examples:
  cdx new my-project
  cdx new --template multi-party my-workflow
```

### Flags

| Flag | Shorthand | Type or value | Default | Description |
|---|---|---|---|---|
| `--template` | - | `string` | `"basic"` | project template: basic or multi-party (default "basic") |
| `--no-git` | - | - | - | accepted and ignored: cdx new never runs git init |
| `--help` | `-h` | - | - | show this help |

### Help text

The output of `cdx help new`, verbatim:

```text
usage: cdx new [--template basic|multi-party] [--no-git] NAME

Create the directory NAME in the current directory and write a new Daml
project into it from a template built into cdx: daml.yaml (pinned to the
Daml SDK this cdx targets), a Daml model, a Daml Script test, a scenario
with visibility and authorizer assertions, a README and a .gitignore.

NAME is 1 to 64 characters: lowercase letters, digits and single
hyphens, starting with a letter, and every part after a hyphen starting
with a letter (for example "my-project"). It is also the Daml package
name. cdx new never writes into anything that already exists: if NAME
exists as a file, a directory (even an empty one) or a symbolic link, it
exits 4 and changes nothing. If writing fails part way, everything this
run created is removed again.

cdx new runs no other program and never runs git.

Exit codes: 0 created; 4 invalid input (bad or taken name, unknown
template or option); 2 environment (the directory cannot be written); 10
internal error.

Examples:
  cdx new my-project
  cdx new --template multi-party my-workflow

Flags:
  --template string   project template: basic or multi-party (default "basic")
  --no-git            accepted and ignored: cdx new never runs git init
  -h, --help          show this help

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## cdx explain

### Usage

```text
usage: cdx explain <code|file|->
```

### Description

```text
Explain a Canton or Daml ledger error from the error catalog built into
cdx.

The one argument is one of:
  code   a Canton error id, for example CONTRACT_NOT_FOUND (case and
         surrounding spaces do not matter)
  file   a file in the current directory holding a saved JSON Ledger API
         error body (JsCantonError), a bare code, or raw error text such
         as a log line; at most 256 KiB. The path is relative to the
         current directory; absolute paths, "..", symbolic links and
         non-regular files are refused
  -      read the same content from standard input, at most 256 KiB

An argument that is a well-formed code (letters, digits and "_", 3 to 64
characters, starting with a letter) is looked up as a code; any other
argument is read as a file. To read a file whose name is a well-formed
code, write it with "./", for example "./CONTRACT_NOT_FOUND".

The output is catalog text only. The server's own message text is never
repeated. A code the catalog does not hold is shown sanitized, capped
and quoted, with a generic message, and the command still exits 0.

cdx explain reads the catalog built into the binary, a local file or
standard input. It contacts no ledger or network and runs no other
program. The remote lookup flags --endpoint and --command-id are not
supported and are refused with exit 4.

Exit codes: 0 explained, unknown code reported, or help printed; 4
invalid input (missing or extra argument, unknown flag, remote flag,
malformed, oversized, unreadable or refused file or standard input,
malformed JSON); 2 standard output cannot be written; 10 the built-in
catalog is broken.

Examples:
  cdx explain CONTRACT_NOT_FOUND
  cdx explain error.json
  cdx explain - < error.log
```

### Flags

| Flag | Shorthand | Type or value | Default | Description |
|---|---|---|---|---|
| `--help` | `-h` | - | - | show this help |

### Help text

The output of `cdx help explain`, verbatim:

```text
usage: cdx explain <code|file|->

Explain a Canton or Daml ledger error from the error catalog built into
cdx.

The one argument is one of:
  code   a Canton error id, for example CONTRACT_NOT_FOUND (case and
         surrounding spaces do not matter)
  file   a file in the current directory holding a saved JSON Ledger API
         error body (JsCantonError), a bare code, or raw error text such
         as a log line; at most 256 KiB. The path is relative to the
         current directory; absolute paths, "..", symbolic links and
         non-regular files are refused
  -      read the same content from standard input, at most 256 KiB

An argument that is a well-formed code (letters, digits and "_", 3 to 64
characters, starting with a letter) is looked up as a code; any other
argument is read as a file. To read a file whose name is a well-formed
code, write it with "./", for example "./CONTRACT_NOT_FOUND".

The output is catalog text only. The server's own message text is never
repeated. A code the catalog does not hold is shown sanitized, capped
and quoted, with a generic message, and the command still exits 0.

cdx explain reads the catalog built into the binary, a local file or
standard input. It contacts no ledger or network and runs no other
program. The remote lookup flags --endpoint and --command-id are not
supported and are refused with exit 4.

Exit codes: 0 explained, unknown code reported, or help printed; 4
invalid input (missing or extra argument, unknown flag, remote flag,
malformed, oversized, unreadable or refused file or standard input,
malformed JSON); 2 standard output cannot be written; 10 the built-in
catalog is broken.

Examples:
  cdx explain CONTRACT_NOT_FOUND
  cdx explain error.json
  cdx explain - < error.log

Flags:
  -h, --help   show this help

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## cdx dry-run

### Usage

```text
usage: cdx dry-run SCENARIO --step ID [--expect-success] [--format text|json]
       cdx dry-run --dar PATH --act-as PARTY [--party PARTY] --create TEMPLATE [--args JSON|@FILE] [flags]
       cdx dry-run --dar PATH --act-as PARTY [--party PARTY] --exercise CONTRACT_ID --choice CHOICE [--template TEMPLATE] [--args JSON|@FILE] [flags]
```

### Description

```text
Prepare one Daml command on a throw-away local sandbox and show what the
ledger would do, without committing it: the interpreted transaction tree,
the parties whose authority the root action needs, and the participant's
cost estimation. Nothing is executed or submitted. The ledger end is read
before and after the prepare call and must not change.

Scenario form: the steps before --step ID run for real on the throw-away
sandbox (so the step can use their contracts); step ID is prepared, not
submitted, and no later step runs.

Ad-hoc form: the parties named by --act-as and --party are allocated, the
DAR is uploaded, and one create or exercise is prepared. In --args, a
string "$Name" is replaced by the ledger id of party Name.

Examples:
  cdx dry-run scenarios/note.scenario.yaml --step create
  cdx dry-run --dar .daml/dist/app-0.1.0.dar --act-as Alice --party Bob --create '#app:Main:Note' --args '{"owner":"$Alice","reader":"$Bob"}'
```

### Flags

| Flag | Shorthand | Type or value | Default | Description |
|---|---|---|---|---|
| `--step` | - | `string` | - | scenario step to prepare (scenario form) |
| `--dar` | - | `string` | - | DAR to upload, relative to the project (ad-hoc form) |
| `--project` | - | `string` | the nearest directory with daml.yaml at or above the current one | Daml project directory (ad-hoc form; default: the nearest directory with daml.yaml at or above the current one) |
| `--act-as` | - | `string` | - | acting party name; repeat or comma-separate for several (ad-hoc form) |
| `--party` | - | `string` | - | extra party to allocate, for example an observer; repeatable (ad-hoc form) |
| `--create` | - | `string` | - | template to create: #package-name:Module:Template or &lt;package-id&gt;:Module:Template |
| `--exercise` | - | `string` | - | contract id to exercise (lowercase hex) |
| `--choice` | - | `string` | - | choice to exercise (with --exercise) |
| `--template` | - | `string` | - | template of the exercised contract (optional, with --exercise) |
| `--args` | - | `string` | - | arguments as a JSON object, or @FILE to read them from FILE under the current directory |
| `--expect-success` | - | - | - | exit 3 when the participant rejects the command |
| `--format` | - | `string` | `"text"` | output format: text or json (default "text") |
| `--help` | `-h` | - | - | show this help |

### Notes

```text
Exit codes: 0 answered (interpretable, or rejected without --expect-success),
3 rejected with --expect-success, 2 environment, 4 invalid input, 10 internal.
Exit 5 is not used in this version. --endpoint is refused (exit 4): this
version talks only to its own local sandbox; remote endpoints are planned
for a future release.
```

### Help text

The output of `cdx help dry-run`, verbatim:

```text
usage: cdx dry-run SCENARIO --step ID [--expect-success] [--format text|json]
       cdx dry-run --dar PATH --act-as PARTY [--party PARTY] --create TEMPLATE [--args JSON|@FILE] [flags]
       cdx dry-run --dar PATH --act-as PARTY [--party PARTY] --exercise CONTRACT_ID --choice CHOICE [--template TEMPLATE] [--args JSON|@FILE] [flags]

Prepare one Daml command on a throw-away local sandbox and show what the
ledger would do, without committing it: the interpreted transaction tree,
the parties whose authority the root action needs, and the participant's
cost estimation. Nothing is executed or submitted. The ledger end is read
before and after the prepare call and must not change.

Scenario form: the steps before --step ID run for real on the throw-away
sandbox (so the step can use their contracts); step ID is prepared, not
submitted, and no later step runs.

Ad-hoc form: the parties named by --act-as and --party are allocated, the
DAR is uploaded, and one create or exercise is prepared. In --args, a
string "$Name" is replaced by the ledger id of party Name.

Examples:
  cdx dry-run scenarios/note.scenario.yaml --step create
  cdx dry-run --dar .daml/dist/app-0.1.0.dar --act-as Alice --party Bob --create '#app:Main:Note' --args '{"owner":"$Alice","reader":"$Bob"}'

Flags:
  --step string         scenario step to prepare (scenario form)
  --dar string          DAR to upload, relative to the project (ad-hoc form)
  --project string      Daml project directory (ad-hoc form; default: the nearest directory with daml.yaml at or above the current one)
  --act-as string       acting party name; repeat or comma-separate for several (ad-hoc form)
  --party string        extra party to allocate, for example an observer; repeatable (ad-hoc form)
  --create string       template to create: #package-name:Module:Template or <package-id>:Module:Template
  --exercise string     contract id to exercise (lowercase hex)
  --choice string       choice to exercise (with --exercise)
  --template string     template of the exercised contract (optional, with --exercise)
  --args string         arguments as a JSON object, or @FILE to read them from FILE under the current directory
  --expect-success      exit 3 when the participant rejects the command
  --format string       output format: text or json (default "text")
  -h, --help            show this help

Exit codes: 0 answered (interpretable, or rejected without --expect-success),
3 rejected with --expect-success, 2 environment, 4 invalid input, 10 internal.
Exit 5 is not used in this version. --endpoint is refused (exit 4): this
version talks only to its own local sandbox; remote endpoints are planned
for a future release.

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## cdx mcp

### Usage

```text
usage: cdx mcp --workspace DIR [--policy FILE]
```

### Description

```text
Serve a read-only Model Context Protocol (MCP) server on standard input and
standard output, so that an AI agent (an MCP client) can ask cdx for help. You
do not run this command in a terminal: an MCP client starts it and talks to it.

The server offers five tools and nothing else:
  cdx_explain_error       explain a cdx error code from the built-in catalog
  cdx_scaffold_plan       list the files "cdx new" would create (creates none)
  cdx_validate_scenario   check a scenario file in the workspace
  cdx_inspect_step        summarize one step of a "cdx test --report" file
  cdx_get_schema          print a JSON schema that ships with cdx
It has no tool that writes a file, runs a program or connects to a network.
The agent never gets a path outside the workspace. Run "cdx test" yourself,
then let the agent inspect the report it wrote.
```

### Flags

| Flag | Shorthand | Type or value | Default | Description |
|---|---|---|---|---|
| `--workspace` | - | `DIR` | - | the directory the tools may read. Required. It must be an absolute path to an existing directory and must not be "/". There is no default. |
| `--policy` | - | `FILE` | - | a policy file that narrows the server: it can remove tools, lower limits or restrict reads to sub-directories of the workspace, and can never widen anything. Optional. FILE must be an absolute path to a regular file. A missing or rejected file stops the server (exit 4). |
| `--help` | `-h` | - | - | show this help |

### Notes

```text
The environment variable MCPGODEBUG must not be set: cdx mcp refuses to start
with it (exit 4), because it can change the behaviour of the MCP library.

Standard error carries only fixed lines that start with "cdx mcp: " and never
a path or your input. Standard output carries only the protocol.

Exit codes: 0 the client closed standard input; 2 the workspace is not an
existing directory, or the process could not be confined (see below);
4 invalid input (missing, relative or "/" workspace, another flag or an
operand, a missing or rejected policy file, MCPGODEBUG set, an oversized
message, a protocol error); 10 internal error.

Confinement: on Linux/amd64 the server limits itself with an operating-system
filter (seccomp) before it reads any input, and refuses to start (exit 2) if
it cannot. On other Linux architectures it refuses to start (exit 2). On
macOS and Windows there is no such filter: it says so on standard error
("cdx mcp: confinement: unavailable") and continues.

Example client configuration (the JSON format most MCP clients use):
  {"mcpServers": {"cdx": {"command": "cdx",
    "args": ["mcp", "--workspace", "/absolute/path/to/your/project"]}}}
```

### Help text

The output of `cdx help mcp`, verbatim:

```text
usage: cdx mcp --workspace DIR [--policy FILE]

Serve a read-only Model Context Protocol (MCP) server on standard input and
standard output, so that an AI agent (an MCP client) can ask cdx for help. You
do not run this command in a terminal: an MCP client starts it and talks to it.

The server offers five tools and nothing else:
  cdx_explain_error       explain a cdx error code from the built-in catalog
  cdx_scaffold_plan       list the files "cdx new" would create (creates none)
  cdx_validate_scenario   check a scenario file in the workspace
  cdx_inspect_step        summarize one step of a "cdx test --report" file
  cdx_get_schema          print a JSON schema that ships with cdx
It has no tool that writes a file, runs a program or connects to a network.
The agent never gets a path outside the workspace. Run "cdx test" yourself,
then let the agent inspect the report it wrote.

Flags:
  --workspace DIR   the directory the tools may read. Required. It must be an
                    absolute path to an existing directory and must not be
                    "/". There is no default.
  --policy FILE     a policy file that narrows the server: it can remove
                    tools, lower limits or restrict reads to sub-directories
                    of the workspace, and can never widen anything. Optional.
                    FILE must be an absolute path to a regular file. A
                    missing or rejected file stops the server (exit 4).
  -h, --help        show this help

The environment variable MCPGODEBUG must not be set: cdx mcp refuses to start
with it (exit 4), because it can change the behaviour of the MCP library.

Standard error carries only fixed lines that start with "cdx mcp: " and never
a path or your input. Standard output carries only the protocol.

Exit codes: 0 the client closed standard input; 2 the workspace is not an
existing directory, or the process could not be confined (see below);
4 invalid input (missing, relative or "/" workspace, another flag or an
operand, a missing or rejected policy file, MCPGODEBUG set, an oversized
message, a protocol error); 10 internal error.

Confinement: on Linux/amd64 the server limits itself with an operating-system
filter (seccomp) before it reads any input, and refuses to start (exit 2) if
it cannot. On other Linux architectures it refuses to start (exit 2). On
macOS and Windows there is no such filter: it says so on standard error
("cdx mcp: confinement: unavailable") and continues.

Example client configuration (the JSON format most MCP clients use):
  {"mcpServers": {"cdx": {"command": "cdx",
    "args": ["mcp", "--workspace", "/absolute/path/to/your/project"]}}}

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## cdx help

### Usage

```text
usage: cdx <command> [flags]
```

### Description

```text
commands:
  version   print cdx version and toolchain pins (--format text|json)
  test      run a scenario file against a fresh local sandbox (--report PATH)
  matrix    print a scenario's visibility matrix, party x step x template (--derived)
  new       create a new Daml project from a template (--template basic|multi-party)
  explain   explain a Canton or Daml ledger error from the built-in catalog
  dry-run   prepare one command on a fresh local sandbox, without committing it (--step ID)
  mcp       serve a read-only MCP server for AI agents on stdin and stdout (--workspace DIR)

exit codes:
  0   ok
  1   assertion failed
  2   environment/prerequisite
  3   ledger rejected when success was expected
  4   invalid input
  5   policy denied
  6   inconclusive
  10  internal error

precedence (highest wins): 10 > 2 > 4 > 5 > 1 > 3 > 6 > 0
```

### Flags

This command has no flags of its own.


### Help text

The output of `cdx help help`, verbatim:

```text
usage: cdx <command> [flags]

commands:
  version   print cdx version and toolchain pins (--format text|json)
  test      run a scenario file against a fresh local sandbox (--report PATH)
  matrix    print a scenario's visibility matrix, party x step x template (--derived)
  new       create a new Daml project from a template (--template basic|multi-party)
  explain   explain a Canton or Daml ledger error from the built-in catalog
  dry-run   prepare one command on a fresh local sandbox, without committing it (--step ID)
  mcp       serve a read-only MCP server for AI agents on stdin and stdout (--workspace DIR)

exit codes:
  0   ok
  1   assertion failed
  2   environment/prerequisite
  3   ledger rejected when success was expected
  4   invalid input
  5   policy denied
  6   inconclusive
  10  internal error

precedence (highest wins): 10 > 2 > 4 > 5 > 1 > 3 > 6 > 0

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## Scope

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
