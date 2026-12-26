# `cdx` cheat sheet

This cheat sheet gathers the `cdx` commands, their key flags, the exit codes, and the shape of a scenario file on one page, so you can find what you need without reading the full references. Every flag and code below matches the [command-line reference](cli.md) and [`cdx test` exit codes and precedence](../cdx-test-exit-codes.md).

## Commands

| Command | What it does |
|---|---|
| `cdx version [--format text\|json]` | Prints the `cdx` version and the toolchain pins. |
| `cdx test [--report PATH] [--junit PATH] [--golden PATH] SCENARIO` | Runs a scenario on a fresh local sandbox and evaluates its assertions. |
| `cdx matrix [--derived] SCENARIO` | Prints the visibility matrix: one table per step, one row per template, one column per party. |
| `cdx dry-run SCENARIO --step ID`, or the ad-hoc form `cdx dry-run --dar <path.dar> --act-as <Party> --create '#pkg:Mod:Tmpl' --args '{...}'` | Prepares one scenario step, or one ad-hoc command, without committing it. |
| `cdx new [--template basic\|multi-party] NAME` | Creates a new Daml project from a built-in template. |
| `cdx explain <code\|file\|->` | Explains a Canton or Daml ledger error from the built-in catalog. |
| `cdx mcp --workspace DIR [--policy FILE]` | Starts the read-only MCP server for AI clients on standard input and standard output. |
| `cdx help` | Prints the command list and the exit codes. |
| `cdx help <command>` / `cdx <command> --help` | Prints the help for one command. |

## Key flags

| Flag | Command | What it does |
|---|---|---|
| `--report PATH` | `test` | Writes the normalized JSON report to `PATH`. |
| `--junit PATH` | `test` | Writes JUnit XML to `PATH`: one test case per step, named by its step id, followed by one test case per assertion, named by its assertion id. It changes no exit code. |
| `--golden PATH` | `test` | Compares the normalized report with a committed golden, byte for byte. A difference is exit `1`. The golden is never written. |
| `--derived` | `matrix` | Prints the derived view (`witness`, `non-witness`, `unavailable`, `ambiguous`) instead of the observed view. |
| `--step ID` | `dry-run` | The scenario step to prepare. The steps before it run for real on the throwaway sandbox. |
| `--expect-success` | `dry-run` | Exits `3` when the participant rejects the command. |
| `--format text\|json` | `version`, `dry-run` | Chooses the output format. |
| `--template basic\|multi-party` | `new` | Chooses the project template (default `basic`). |
| `--workspace DIR` | `mcp` | Required. An absolute path to an existing directory, not `/`. |
| `--policy FILE` | `mcp` | Optional. A policy file that can only narrow the server. |

For `--report` and `--junit`, the directory must exist, and the flags must name different files. See [Output paths](../output-paths.md).

## Exit codes

| Exit | Meaning |
|---|---|
| `0` | OK. For `cdx test`, every assertion passed and, if `--golden` was given, the report matched. |
| `1` | Assertion failed. For `cdx test`, an assertion failed or the report differs from the golden; for `cdx matrix`, an unexplained observed/derived disagreement. |
| `2` | Environment or prerequisite problem, such as a missing dpm or JDK, a sandbox failure, or a failed report write. |
| `3` | Ledger rejected when success was expected. Used only by `cdx dry-run --expect-success`; `cdx test` never returns `3`. |
| `4` | Invalid input: the command line, the scenario file, the Daml project, or a path. Daml that does not compile is also `4`. |
| `5` | Policy denied: a reader user holds more than `CanReadAs` for its own party. |
| `6` | Inconclusive: nothing failed, but at least one assertion was `inconclusive`. |
| `10` | Internal error in `cdx` itself. |

When more than one code applies, this order decides which one is returned:

```text
10 > 2 > 4 > 5 > 1 > 3 > 6 > 0
```

An unexpected ledger rejection on a step that is not marked as expected to fail is a failed assertion, exit `1`, not exit `3`.

## Minimal scenario

```yaml
version: "1"
name: my-app
dars:
  - .daml/dist/my-app-0.0.1.dar
parties:
  - Alice
  - Bob
  - Carol
steps:
  - id: create-proposal
    actAs: [Alice]
    create:
      template: "#my-app:Main:Proposal"
      args:
        proposer: $Alice
        accepter: $Bob
        terms: "first-terms"
    expect:
      visible:
        Alice: ["Main:Proposal"]
        Bob: ["Main:Proposal"]
      not_visible:
        Carol: ["Main:Proposal"]
      authorizers:
        exactly: [Alice]
invariants:
  - never:
      party: Carol
      sees: "Main:Proposal"
```

- **Required top-level keys:** `version` (the string `"1"` or the number 1), `dars`, `parties`, and `steps`. `name` and `invariants` are optional.
- **A step** has an `id`, an `actAs` list, and exactly one of `create` or `exercise`. An exercise step may add `disclose`, and any step may add `expect`.
- **`expect` keys:** `visible`, `not_visible`, `authorizers` (`exactly` or `includes`), and `fails` (`category`: `authorization`, `contention`, `not_found`, or `interpretation`). `fails` must be the only key in its `expect`.
- **Names:** parties in `args` start with `$` (`$Alice`); parties in `expect` and `invariants` do not (`Alice`). A create names its template `"#<package name>:Module:Template"`; assertions use `Module:Template`.
- **Strict loader:** an unknown or duplicate key, a YAML anchor (`&name`), or an undeclared party is refused with exit `4` before anything is built.

## Where to go next

- **Every flag in detail:** the [`cdx` command-line reference](cli.md).
- **Every scenario key:** [Scenario file format](../scenario-format.md).
- **Words you meet in reports:** the [Glossary](glossary.md).
