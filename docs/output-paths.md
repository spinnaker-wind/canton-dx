# Output paths

**Who this is for / You will need.** Contributors and operators working with report output paths in `cdx`.

The `cdx` Command-Line Interface (`CLI`, `cmd/cdx`) currently implements `version`, `help`, `test`, `matrix`, `new`, `explain`, `dry-run` and `mcp`. `cdx test --report PATH` writes the normalized report to PATH. `cdx test --golden PATH` only reads PATH (the committed normalized golden it compares the report with) and never writes it; it is refused when it is the same file as `--report`, so a run cannot overwrite its own golden. Like an output path, it comes only from the operator's command line, never from a scenario file. `cdx test --junit PATH` writes the JUnit XML to PATH, with one test case per step, named by its step id, followed by one test case per assertion, named by its assertion id. It follows the same path rules as `--report`, is refused when it is the same file as `--report` or `--golden`, and changes no exit code and no report byte. A failed JUnit write is exit 2, or exit 4 over the size cap, like a failed report write.

The underlying output writers (`internal/artifact`, `internal/junit`, and `internal/safeio`) write JUnit Extensible Markup Language (`XML`) and report JavaScript Object Notation (`JSON`) through `os.Root`, using a same-directory temporary file (mode `0600`), `fsync`, and rename. Paths that contain `..`, name a symlink or other non-regular file, or escape with an absolute leaf are refused. These requirements apply to `--report`, `--junit` and current library callers.

The **output directory must be trusted**. `os.Root` confines the leaf name, but the directory itself is opened by following any symlinks in the parent path. Do not point `--report`, `--junit`, the library writers, or other future output flags at a directory an untrusted process can replace.

**Never take output paths from scenario files**, or from any other untrusted input (pull request titles, artifact names, ledger fields). For `--report`, `--junit` and current library callers, output paths come only from a repository-controlled workflow or the operator's own command line.
