# What cdx does not claim

**Who this is for / You will need.** Anyone who reads a `cdx` result (a
passing `cdx test` run, a `cdx matrix` table, a `cdx dry-run` answer or an
MCP tool result) and wants to know what it does and does not prove.
Reading this page needs nothing installed and contacts no ledger or
network.

`cdx` is pre-alpha. Nothing here is stable or supported yet,
and there are no releases. This page collects the limits that the other
pages state one by one, so that a result is not read as more than it is.

## The claims-scope sentence

Every `cdx` help text and every report carries the same claims-scope
sentence, kept as the `Scope` constant in
[`internal/claims/claims.go`](../internal/claims/claims.go) and printed
verbatim:

```text
Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## What a passing run shows

A passing run shows that, for **this scenario**, **this party set**,
**this API query** and **this read interval**, the visibility and
authorizer assertions held on a fresh local sandbox running the pinned
Daml SDK. It is a regression test for the Daml model.

## What a passing run does not show

- **It is not an audit.** It checks the assertions written in the
  scenario, and nothing else.
- **It is not evidence about validators.** It says nothing about which
  validators host or see data.
- **It is not evidence about synchronizer metadata.** Routing, message
  sizes and timing are outside what it checks.
- **It is not evidence about off-ledger leaks.** Backends, logs, PQS,
  disclosure blobs and JWT scopes are outside what it checks.
- **It is not evidence about production privacy.** It runs on a local
  sandbox, not on a production deployment, and a different scenario,
  party set, query or read interval can give a different result.

## Limits of each command

| Command | Limit |
|---|---|
| `cdx matrix` | An inconclusive cell is never shown as `not visible`. The scenario's `expect` blocks are not evaluated; use `cdx test` for them. See [cdx-matrix.md](cdx-matrix.md). |
| `cdx dry-run` | It prepares one command and never executes, submits or signs it. The prepared-transaction hash is reported, not verified ("decoded, hash not verified"). It talks only to its own local sandbox. See [cdx-dry-run.md](cdx-dry-run.md). |
| `cdx explain` | It prints catalog text for the codes in its built-in catalog. An unknown code is reported as unknown, and remote lookup is not supported. See [cdx-explain.md](cdx-explain.md). |
| `cdx mcp` | It is read-only: no tool writes a file, runs a program or connects to a network. The kernel confinement applies on Linux/amd64; other Linux architectures refuse to start, and macOS and Windows run without that filter. See [mcp.md](mcp.md#confinement) and ADR 0010, the maintainer decision record on the read-only MCP server. |
| `cdx new` | It writes files only and never runs `git` or any other program. It does not build or test the project it writes. See [cdx-new.md](cdx-new.md). |

## Platforms

Only Linux runs `cdx test`: the sandbox lifecycle is implemented for
Linux only, and on any other operating system it refuses to start a
sandbox. CI builds and tests on linux/amd64 only. The release dry-run
builds linux/amd64 and darwin/arm64 archives; the darwin/arm64 binary is
built and checked, not run, in CI. See [distribution.md](distribution.md).

## Releases and stability

Nothing is published, tagged or uploaded by this repository's release
dry-run, which writes local archives only. There are no releases, and
interfaces will change without notice. Publication is a later milestone
and needs a separate decision for each channel. See
[distribution.md](distribution.md) and ADR 0011, the maintainer decision record on the documentation set and the release dry-run.

## Related

- [quickstart.md](quickstart.md): run `cdx test` and compare with the golden
- [reference/cli.md](reference/cli.md): every command, flag and exit code
- [README.md](../README.md): project status and documentation index
