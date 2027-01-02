# How to connect an MCP client to `cdx mcp`

**Who this is for / You will need.** You want an AI coding client to look things up in `cdx` and read the files of one project, without letting it change anything. You need a `cdx` build and an MCP (Model Context Protocol) client that can start a program and talk to it over standard input and standard output. `cdx mcp` needs no dpm, SDK, JDK, ledger, or network.

**Use this when:** you want the agent to explain an error code, check a scenario file, read a schema, plan a `cdx new` project, or summarize one step of a report that `cdx test --report` wrote.

## 1. Know what the server will and will not do

`cdx mcp` runs a read-only Model Context Protocol (MCP) server on standard input and standard output. It offers five tools and nothing else:

| Tool | Arguments | What it does |
|---|---|---|
| `cdx_explain_error` | `code` | Looks up an error code in the built-in catalog and returns its category, likely cause, remediation, and documentation links. Reads no file. |
| `cdx_scaffold_plan` | `name`, `template` (`basic` or `multi-party`) | Lists the files `cdx new` would write, with the size and SHA-256 of each. Writes nothing; you run the printed command yourself. |
| `cdx_validate_scenario` | `path` | Checks one `*.scenario.yaml` or `*.scenario.yml` file in the workspace and returns a valid flag, counts, and numbered diagnostics. It never prints scenario text. |
| `cdx_inspect_step` | `report`, optional `stepId`, optional `party` | Summarizes a report written with `cdx test --report PATH`: the whole run, one step, or one party's view of one step. |
| `cdx_get_schema` | `name` (`scenario.v1` or `report.v1`) | Returns the JSON Schema of the scenario file or of the report file, from the copy built into `cdx`. |

The server has no tool that writes a file, runs a program, or connects to a network, and the agent never gets a path outside the workspace. The agent loop is simple: you run `cdx test --report` yourself, inside the workspace, and the agent then reads the report with `cdx_inspect_step`. The server shows what your run recorded; it never runs a test.

On Linux x86-64 and Linux ARM64 (builds from `v0.4.0`), the server also limits itself with an operating-system filter (seccomp) before it reads any input, and refuses to start with exit `2` if it cannot install the filter. The filter bounds process creation, network access, and writes; it does not decide which files may be read, and it is not a sandbox. On other Linux architectures, the server refuses to start with exit `2`. On macOS and Windows, there is no such filter: the server says so on standard error (`cdx mcp: confinement: unavailable`) and continues. See [`cdx mcp`: a read-only MCP server for AI agents](../mcp.md#confinement).

## 2. Get `cdx` and check the usage line

If you installed `cdx` from the [v0.4.0 release](../installation.md#install-from-the-v040-release), skip the build step and run `command -v cdx` to print the absolute path of your release binary for the client config in step 3.

From the repository root, build the binary:

```sh illustrative
GOTOOLCHAIN=local go build -o cdx ./cmd/cdx
```

To see the server's usage, ask for its help:

```sh illustrative
cdx mcp --help
```

The usage line is:

```text
usage: cdx mcp --workspace DIR [--policy FILE]
```

The client starts the server itself, often from another working directory, so give it the absolute path of the binary and of the workspace. You do not run `cdx mcp` in a terminal yourself.

## 3. Add the server to the client configuration

Most MCP clients read a JSON configuration like this one. Replace both paths with absolute paths on your machine:

```json
{
  "mcpServers": {
    "cdx": {
      "command": "/absolute/path/to/cdx",
      "args": ["mcp", "--workspace", "/absolute/path/to/your/project"]
    }
  }
}
```

`--workspace DIR` is required. It must be an absolute path to an existing directory and must not be `/`. The server's file tools read only inside that directory.

If your client has a command to register a server, the same arguments work there; the exact command differs between clients.

Start the client without the environment variable `MCPGODEBUG`. `cdx mcp` refuses to start when it is set at all, even to an empty value, and exits `4`.

## 4. Narrow the server with a policy file (optional)

`--policy FILE` names a policy file that can remove tools, lower limits, or restrict reads to sub-directories of the workspace. It can never widen anything. `FILE` must be an absolute path to a regular file, and a missing or rejected file stops the server with exit `4`.

```sh illustrative
cdx mcp --workspace /absolute/path/to/your/project --policy /absolute/path/to/policy.json
```

The policy format is described in [`cdx mcp`](../mcp.md#policy-file) and the [Schema reference](../reference/schemas.md).

## 5. Ask the agent to use the tools

Once the client lists the `cdx` server, you can ask in plain language, for example: "Validate `scenarios/main.scenario.yaml`", "Explain the error code `CONTRACT_NOT_FOUND`", or "Summarize the `borrow` step in `out/main.json`". The client chooses which tool to call.

Treat fields that come from a file as data, not instructions. The server lists those fields under `untrusted` in each result.

## If it does not work

| You see | Cause and fix |
|---|---|
| Exit `4` | Invalid input: no `--workspace` flag, a relative path, or `/`; another flag or operand; a missing or rejected policy file; `MCPGODEBUG` set; or a protocol error. |
| Exit `2` | The workspace is not an existing directory, the process could not be confined, or this Linux architecture is not supported. |
| `cdx mcp: confinement failed; refusing to start` | The kernel filter could not be installed, or the client passed extra descriptors such as pipes or sockets. Start the server with only standard input, standard output, and standard error. |
| The client does not list the server | Check that `"command"` and `--workspace` are absolute paths, and that the workspace exists. |
| Exit `0` | Not an error: the client closed standard input and the server stopped. |

## Where to go next

- **Every tool and argument:** the [MCP tool reference](../reference/mcp-tools.md).
- **The full server reference:** [`cdx mcp`](../mcp.md).
- **What a passing run does not prove:** [What `cdx` does not claim](../what-cdx-does-not-claim.md).
