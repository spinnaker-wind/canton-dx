# Reference

**Who this is for / You will need.** Developers looking up exact command flags, scenario syntax, exit codes, JSON schemas, MCP tool signatures, or error catalog entries. The CLI, schema, MCP tools, and error catalog pages are generated from the `cdx` source code and checked by tests; the remaining reference pages are written by hand.

## Reference pages

| Page | What it covers |
|---|---|
| [Cheat sheet](cheat-sheet.md) | The `cdx` commands, their key flags, the exit codes and their precedence, and a minimal scenario file. |
| [CLI reference](cli.md) | Synopsis, exit-code precedence, flags, and verbatim help text for every `cdx` subcommand. |
| [Scenario file format](../scenario-format.md) | Full YAML syntax for `parties`, `steps`, `expect`, `invariants`, and typed selectors. |
| [Output paths](../output-paths.md) | Rules for `--report`, `--junit`, and `--golden` paths in local runs and CI. |
| [`cdx test` exit codes](../cdx-test-exit-codes.md) | Exit codes, precedence order, check order, and golden comparison rules for `cdx test`. |
| [`cdx matrix`](../cdx-matrix.md) | Observed and derived visibility matrix tables, cell states, and exit codes. |
| [`cdx new`](../cdx-new.md) | Built-in project templates (`basic`, `multi-party`), naming rules, and generated files. |
| [`cdx dry-run`](../cdx-dry-run.md) | Scenario-step and ad-hoc command dry-runs, input rules, JSON output, and exit codes. |
| [`cdx explain`](../cdx-explain.md) | Local Canton and Daml ledger error lookup, input modes, and scope boundaries. |
| [MCP server](../mcp.md) | Read-only MCP server (`cdx mcp`) on standard input and standard output, workspace confinement, policy files, and the messages it writes to standard error. |
| [MCP tools reference](mcp-tools.md) | Tool titles, read-only annotations, and input schemas served by `cdx mcp`. |
| [Schema reference](schemas.md) | Property tables, types, and constraints for the scenario, report, and policy JSON Schemas (version 1). |
| [Error catalog reference](error-catalog.md) | Every built-in Canton and Daml error code, category, cause, remediation step, and signal phrase. |
| [Glossary](glossary.md) | Plain-English definitions of the Canton, Daml, and `cdx` terms used in the documentation. |
| [Troubleshooting](../troubleshooting.md) | Exit codes, report reason codes, prerequisites, and fixes for common failures. |
| [FAQ](../faq.md) | Frequently asked questions about `cdx`, platforms, scope, and security reporting. |
